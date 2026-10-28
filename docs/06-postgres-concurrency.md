# Concorrência no Postgres

> O `SKIP LOCKED` **evita** o conflito pulando o que está ocupado. O `SERIALIZABLE` **detecta** o conflito e aborta uma das transações. São ferramentas para problemas diferentes.

## Parte 1: `SKIP LOCKED`

### O problema: dois workers, um job

```sql
SELECT id FROM engine.jobs WHERE status = 'pending' ORDER BY run_at LIMIT 1;
UPDATE engine.jobs SET status = 'running' WHERE id = 42;
```

```
worker A: SELECT → id 42
worker B: SELECT → id 42      (o A ainda não fez o UPDATE)
worker A: UPDATE id 42 → running
worker B: UPDATE id 42 → running
→ os dois executam o job 42
```

### `FOR UPDATE`: resolve a duplicação, cria uma fila de espera
Todos os workers disputam a primeira linha. O A trava, o B espera o A, o C espera o B. Vinte workers trabalham como um só.

### `FOR UPDATE SKIP LOCKED`: cada um pega uma linha livre

```
worker A: trava o job 42
worker B: o 42 está travado, pula → trava o 43
worker C: pula o 42 e o 43 → trava o 44
```

Ninguém espera, ninguém duplica. Disponível desde o Postgres 9.5; é a base de filas como River e graphile-worker.

**Cuidado:** o `SKIP LOCKED` dá de propósito uma visão **inconsistente** da tabela. Para distribuir trabalho, é o que se quer. Para relatórios, contagens ou validações, seria um bug.

### Transação curta contra transação longa

| | A) Segurar o lock durante o processamento | B) Transação curta + lease + fencing token |
|---|---|---|
| Crash do worker | O Postgres libera o lock sozinho | O lease expira e outro worker assume |
| Conexões | Uma presa por job em andamento | Emprestadas por milissegundos |
| Vacuum | Transações longas o impedem | Sem impacto |
| Complexidade | Menor | Maior (lease, heartbeat, token) |

**O gowtf usa a B.** A query completa de claim está em [04 · Engine](04-engine.md#1-claim).

### Detalhes
- **Índice parcial:** `CREATE INDEX ON engine.jobs (run_at) WHERE status = 'pending';` continua pequeno com milhões de jobs concluídos.
- **A ordem é aproximada.** Com workers pulando linhas, o `ORDER BY run_at` não garante FIFO estrito. Para workflows, a ordem que importa é a do grafo, garantida pelo núcleo.
- **Inchaço:** cada job é inserido, atualizado e concluído, gerando linhas mortas. Ajuste o autovacuum dessa tabela.

## Parte 2: níveis de isolamento e `SERIALIZABLE`

| Nível | O que cada transação enxerga | O que pode dar errado |
|---|---|---|
| **READ COMMITTED** (padrão) | Cada *comando* vê os dados confirmados até o início dele | *Lost update*, *write skew* |
| **REPEATABLE READ** | Um *snapshot* fixo para a transação inteira | *Write skew* |
| **SERIALIZABLE** | Como se as transações rodassem em fila | Nada, mas transações são **abortadas** (`40001`) e precisam ser repetidas |

No Postgres, o `SERIALIZABLE` é **SSI** (*Serializable Snapshot Isolation*): as transações rodam em paralelo, o banco observa as dependências entre leituras e escritas e aborta uma delas quando detecta um padrão que não seria possível em fila.

### Anomalia 1: *lost update* (o join)

```go
arrived := selectArrived(tx, runID, nodeID)  // os dois workers leem 1
updateArrived(tx, runID, nodeID, arrived+1)  // os dois escrevem 2 → o join nunca fecha
```

Não precisa de SERIALIZABLE. Basta a operação atômica no banco:

```sql
UPDATE engine.join_state SET arrived = arrived + 1
WHERE run_id = $1 AND node_id = $2
RETURNING arrived, expected;
```

O `UPDATE` trava a linha e, se outro worker a alterou, reavalia a expressão com o valor novo. O `arrived + 1` no SQL é seguro em READ COMMITTED; o mesmo cálculo no Go não é.

### Anomalia 2: *write skew* (o que o SERIALIZABLE resolve de verdade)

Regra: no máximo 5 execuções simultâneas por workflow.

```sql
-- transações A e B, ao mesmo tempo:
SELECT count(*) FROM engine.runs WHERE workflow_id = $1 AND status = 'running';  -- as duas veem 4
INSERT INTO engine.runs (...) VALUES (...);                                      -- as duas inserem
-- resultado: 6
```

Nenhuma atualizou a mesma linha: cada uma leu um conjunto e escreveu uma linha **nova**. Não há linha em comum para travar, então nem o REPEATABLE READ pega. No SERIALIZABLE, uma das duas é abortada.

### Por que não usar SERIALIZABLE em tudo
1. Na tabela de jobs a contenção é máxima: abortos constantes, workers repetindo transações. A fila roda em READ COMMITTED com `SKIP LOCKED`.
2. Toda transação precisa de laço de retry; esquecer em um lugar vira erro intermitente.
3. Custo extra (*SIRead locks*) e falsos positivos.

### Alternativas para *write skew* em READ COMMITTED

| Técnica | Exemplo |
|---|---|
| Travar uma linha pai | `SELECT ... FROM workflows.workflows WHERE id = $1 FOR UPDATE` antes de contar |
| Constraint no banco | "Uma versão ativa por workflow": `CREATE UNIQUE INDEX ... ON versions (workflow_id) WHERE active` |
| Advisory lock | `pg_advisory_xact_lock(hashtext($workflow_id))` |
| "Materializar o conflito" (DDIA) | Criar uma linha que represente o recurso disputado, para ter o que travar |
| SERIALIZABLE pontual | Regras com pouca contenção que envolvem várias linhas |

### Retry de SERIALIZABLE com pgx

```go
func withSerializable(ctx context.Context, pool *pgxpool.Pool, fn func(pgx.Tx) error) error {
	for attempt := 0; attempt < 5; attempt++ {
		err := pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{IsoLevel: pgx.Serializable}, fn)

		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && (pgErr.Code == "40001" || pgErr.Code == "40P01") {
			time.Sleep(time.Duration(attempt+1) * 10 * time.Millisecond)
			continue
		}
		return err
	}
	return errors.New("serialization retries exhausted")
}
```

A função `fn` precisa poder rodar de novo do zero: **nada de efeitos colaterais dentro dela.**

## Resumo

| Situação | Ferramenta |
|---|---|
| Workers pegando jobs | `FOR UPDATE SKIP LOCKED` em READ COMMITTED; transação curta, lease e fencing token |
| Contador do join | `UPDATE ... SET x = x + 1 RETURNING` |
| Uma versão ativa por workflow | Índice único parcial |
| No máximo N execuções simultâneas | Lock na linha do workflow, ou SERIALIZABLE com retry |
| Todo o resto | READ COMMITTED |

**Regra geral:** fique no READ COMMITTED e resolva cada problema com a ferramenta específica. O SERIALIZABLE é a rede de segurança para regras entre várias linhas sem solução mais simples.

## Leitura
- **DDIA**, capítulo "Transações": níveis de isolamento, *lost update*, *write skew*, fantasmas, materialização de conflitos, SSI.
- **Documentação do Postgres**, capítulo "Concurrency Control" e a seção "The Locking Clause" do `SELECT`.
- **"What is SKIP LOCKED for in PostgreSQL 9.5?"**, Craig Ringer (2ndQuadrant).
- **"Serializable Snapshot Isolation in PostgreSQL"**, Ports e Grittner (VLDB 2012), para o funcionamento interno.
