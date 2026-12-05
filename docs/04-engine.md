# Engine · *Go With the Flow*

> O coração do projeto: executar grafos de nós com execução durável. Nenhum passo perdido, nenhum efeito duplicado, nenhuma execução presa.

## Princípios

1. **O banco é a fonte da verdade.** O estado de uma execução nunca mora em memória entre passos.
2. **Workers não têm estado.** Qualquer worker continua qualquer execução.
3. **O núcleo é puro.** A lógica de "o que fazer em seguida" não acessa banco, fila nem rede.
4. **Correção não depende de desligamento gracioso.** Lease, fencing token e idempotência garantem a correção; o graceful shutdown só reduz desperdício.
5. **A engine pode ser lenta e correta, nunca rápida e errada.**

## Definição contra execução

```
workflows            → o documento editável (rascunho)
workflows.versions   → snapshot imutável e compilado do grafo, criado na publicação
runs                 → uma execução, presa a uma versão
step_executions      → um registro por passo: entrada, saída, erro (um a mais por nó a cada redrive)
```

Editar um workflow nunca afeta execuções em andamento. Migrar uma execução para uma versão nova só com um **mapeamento explícito de nós**, validado antes (é assim no Camunda e no Temporal). Opções para o usuário quando publica uma versão nova: manter as execuções na versão antiga (padrão) ou cancelar e disparar de novo na nova.

## O núcleo puro

```go
type Command interface{ isCommand() }

type RunAction struct {
	NodeID         string
	Action         ActionSpec
	IdempotencyKey string // run_id:node_id
}
type Schedule struct {
	NodeID string
	At     time.Time
}
type Complete struct{}
type Fail struct{ Reason string }

func (RunAction) isCommand() {}
func (Schedule) isCommand()  {}
func (Complete) isCommand()  {}
func (Fail) isCommand()      {}

// Advance recebe o estado e devolve o novo estado e os comandos a executar.
// Não acessa banco, fila, rede nem relógio: o "agora" entra como parâmetro.
func Advance(g Graph, run RunState, in StepResult, now time.Time) (RunState, []Command)
```

- A interface fechada (`isCommand`) é a forma idiomática de representar um tipo soma em Go.
- Padrão *functional core, imperative shell*: uma camada externa executa os comandos e persiste o resultado.
- Ramificações, condições, esperas e retries são testados com testes de tabela comuns, sem mocks.

### O kernel como microkernel (M1, M2)

O kernel conhece só o **`Kind`** de cada nó, nunca a semântica de um tipo concreto. Os tipos (`condition`, `http`, `send_mail`...) são plug-ins do módulo `nodes`, como em [05 · Nós e sistema de tipos](05-nodes-and-type-system.md).

```go
type Predicate interface {
	Check(n Node, run RunState) (bool, error)
}

k := plugins.Kernel(registry)        // engine/internal/plugins
g, err := plugins.Prepare(registry, raw)
run, cmds := k.Advance(g, run, in, now)
```

- **`compute`:** resolvido na hora (inline) pelo `Predicate` registrado para o `Type` do nó. Não vira job: é a otimização de "executar em sequência os nós compute" (ver Performance) desde o começo.
- **O predicado só confere; quem roteia é o kernel.** A condição responde `true` ou `false` ("o status é 200?") e não conhece ramo, aresta nem próximo nó. O kernel transforma a resposta em ramo, grava em `StepResult.Branch` (é dali que a timeline lê) e segue pela aresta. Predicado não tem saída: nada de montar JSON para guardar um booleano. `error` não é "deu falso": é "não dá para responder" (comparar texto com número, documento que não decodifica), e falha a execução.
- **Nós compute que produzem dados** (`set`, `transform`) ainda não existem. Entram junto com as expressões `{{ }}`, trazendo a interface deles: devolvem saída e seguem pela aresta única, sem escolher ramo.
- **`effect`:** devolve `RunAction` com `Type` e `Config`. Quem executa é o shell, não o kernel.
- **`end`:** devolve `Complete`.
- **Inversão de controle:** o kernel declara a interface e recebe as implementações no `New`. O kernel não importa nenhum módulo, e o `nodes` é folha: quem liga os dois é o `engine/internal/plugins`, que embrulha os `nodes.Predicate` do registro na interface do kernel e converte o `RunState` na visão `nodes.Run` (gatilho + status e saída de cada passo).
- **A config é decodificada uma vez por grafo, não a cada checagem.** `Node.Config` continua cru (é o que vai no `RunAction` para o executor do efeito); `Node.Parsed` guarda a config dos nós compute e effect já decodificada pelo `ParseConfig` da `Spec`: o predicado a recebe no `Check`, o executor no `Execute`. O `plugins.Prepare` preenche o `Parsed` quando o engine carrega uma versão; o compilador já chamou o mesmo `ParseConfig` na publicação, então o erro aparece lá, não aqui. `Parsed` não vai para o JSON porque é um valor Go qualquer: a versão guardada no banco tem a config crua, e o `Prepare` roda de novo a cada carga (e a versão é imutável, então o resultado é cacheável).
- **A assinatura do ADR 0003 continua**, como método de um `Kernel` montado com as dependências: o ADR decide sobre pureza, não sobre função solta.
- **A pureza dos plug-ins também é verificada.** O depguard e o forbidigo cobrem `internal/modules/nodes/**` com as mesmas regras do kernel, porque os nós compute rodam dentro do `Advance`. Um nó effect (M4) entra como exceção explícita na regra `compute-nodes`; esquecer a exceção quebra o lint, em vez de deixar um nó compute ler o relógio sem ninguém perceber.
- O `Kind` está no grafo porque o `Graph` do kernel é a versão **compilada**: o compilador preenche o `Kind` a partir da `Spec` registrada.

### Comportamento do `Advance`

- **Início:** uma execução `pending` começa no `Graph.Start`; a entrada é ignorada.
- **Resultado fora de hora não faz nada.** Resultado para um nó que a execução não está esperando (`Current`), ou para uma execução já terminada, devolve a execução igual e nenhum comando. A entrega é pelo menos uma vez, e um resultado repetido não pode avançar a execução duas vezes.
- **Grafo malformado vira `Fail`** com o motivo: nó inexistente, aresta faltando, ramo faltando, kind desconhecido, nó compute sem plug-in registrado, nós compute em ciclo. A validação de verdade fica no compilador do `workflows`; aqui é a última barreira.
- **Passo com falha falha a execução.** Retries entram depois.
- **As transições moram no `RunState`** (`start`, `record`, `await`, `complete`, `fail`), num lugar só. O estado de entrada não é alterado: `Steps` é copiado antes de receber um passo novo, porque map em Go é referência.
- A condição está descrita em [05 · Nós e sistema de tipos](05-nodes-and-type-system.md#tipos-de-nó-do-m2).
- `Schedule` ainda não existe: entra junto com o nó de espera.

## Contexto da execução

Dois "contextos" diferentes coexistem e não devem ser confundidos:

| | `context.Context` do Go | `RunContext` |
|---|---|---|
| Vive onde | Na memória, durante uma chamada | No Postgres |
| Dura quanto | Um job (milissegundos a minutos) | A execução inteira (dias) |
| Serve para | Cancelamento, timeout, trace id, logger | O gatilho e as saídas de cada passo |
| Sobrevive a crash | Não | Sim |

```go
type RunContext struct {
	RunID    string
	Workflow WorkflowRef           // id + versão fixada
	Trigger  cloudevents.Event     // o evento de entrada, imutável
	Steps    map[string]StepResult // saída de cada nó, por node_id; só recebe adições
	Meta     RunMeta               // tentativa, causalidade (raiz, profundidade), trace
}

type StepResult struct {
	Status   StepStatus      // completed | skipped | failed
	Output   json.RawMessage // validado contra o output schema do nó
	Error    *StepError
	Started  time.Time
	Finished time.Time
}
```

- Cada nó declara **o que lê** com expressões (`{{ trigger.data.customer.email }}`, `{{ steps.fetch_order.output.status }}`).
- Nenhum dado se perde no caminho, ao contrário de um pipeline em que cada nó só vê a saída do anterior.
- O `RunContext` vai como **argumento explícito**. O `context.Context` carrega só metadados da chamada, nunca dados de negócio.
- **Snapshot contra valor atual:** o `trigger` é o snapshot do momento do disparo. Quando um passo precisa do valor atual de uma entidade (o responsável pode ter mudado durante uma espera de 2 dias), ele relê explicitamente. Cada passo declara se usa `trigger.*` ou o valor atual.
- **Limite de tamanho por saída** (por exemplo, 256 KB). Acima disso, o dado vai para outro lugar e o contexto guarda só a referência (*claim check*).
- **Tudo serializável em JSON.** O contexto é reidratado a cada passo, inclusive depois de um crash.

## Armazenamento

```sql
engine.runs            (id, workspace_id, workflow_version_id, status, current_node, failure, trigger_event jsonb, created_at, started_at, finished_at)
engine.step_executions (workspace_id, run_id, node_id, redrive, status, branch, output jsonb, error jsonb, started_at, finished_at)
engine.jobs            (id, workspace_id, run_id, node_id, status, run_at, lease_token, locked_until, attempt, last_error, released, redrive, redrive_token)
engine.step_attempts   (workspace_id, run_id, node_id, attempt, lease_token, redrive, started_at, finished_at, outcome, error)
engine.join_state      (run_id, node_id, arrived, expected)   -- M5, com os ramos paralelos
```

Cada tabela entra no milestone que a usa: o `attempt` e o `last_error` dos jobs chegaram com os retries no M4, o `step_attempts` e o `released` dos jobs com o efeito incerto e o limite de crashes, também no M4, as colunas `redrive` com o [redrive](#redrive-reabrir-uma-execução-que-desistiu), também no M4, e o `join_state` chega com os ramos paralelos no M5. O `step_executions` não tem `attempt`: as tentativas que falharam passageiramente não viram passo, então o histórico tem um passo por nó em cada série de tentativas, com o resultado final da série. Cada tentativa, com o início e o desfecho, fica no `step_attempts` ([Tentativas e efeito incerto](#tentativas-e-efeito-incerto)). Um redrive abre uma série nova no mesmo nó, e o passo dela entra numa linha nova, com o `redrive` seguinte; o passo falho continua lá.

**Um registro por passo, só com inserções**, em vez de um JSONB único por execução:
- Ramos paralelos gravam em linhas diferentes, sem sobrescrever um ao outro.
- Não há reescrita de um blob que cresce a cada passo.
- O histórico completo sai de graça para a timeline.

O `RunContext` é **montado na leitura**: o `trigger_event` mais as saídas dos passos concluídos. A lista de dependências de cada nó, gerada na compilação, permite carregar **só as saídas que o nó lê**.

## Workers

- Um binário `gowtf worker` sobe um **pool de goroutines**. Escalar = rodar mais instâncias.
- Processo filho só faria sentido para isolar código não confiável, fora do escopo.
- **O job carrega só referências:**

```go
type Job struct {
	ID     string
	RunID  string
	NodeID string
	RunAt  time.Time
}
```

- O primeiro job de uma execução é o de início: quem dispara a execução grava a run `pending` e esse job na mesma transação, e é o worker que chama o `Advance`. Toda a lógica roda nos workers; quem dispara só insere.
- O job de início é o único sem `node_id`. O worker carrega a run e a versão, chama o `Advance` com um resultado vazio e grava o que ele devolveu.
- **A versão vem do `workflows`** pela facade, filtrada pelo workspace do job, e vira `kernel.Graph` com o `plugins.Prepare`. Como a versão é imutável, o grafo preparado fica em cache no worker, sem invalidação.
- **Versão que não roda falha a execução.** Se a versão não existe no workspace ou o `Prepare` recusa a config, o worker falha a run com o motivo (`RunState.Abort`) em vez de deixar o job voltar à fila para sempre. Erro de infraestrutura (banco fora) não falha a run: o worker devolve o job à fila, e outro claim tenta de novo ([O job que derruba o worker](#o-job-que-derruba-o-worker)).
- **Um passo por nó em cada redrive:** `step_executions` tem chave `(run_id, node_id, redrive)`, e a leitura da run pega o passo da série atual de cada nó (o `redrive` do job do nó; [O histórico de passos com redrive](#o-histórico-de-passos-com-redrive)). O commit grava só os passos que o `Advance` acrescentou ao estado carregado; o passo do nó do job leva o `redrive` do job, e os outros (compute e fim, que rodam pela primeira vez) levam 0.

### Ciclo de um passo

```
goroutine do job      │ tx1: claim → commit │ registra a tentativa │ ── executa o nó (sem tx aberta) ── │ tx3: commit do resultado │
goroutine heartbeat   │                     │                      │  update ··· update ··· update │ (encerrada antes da tx3)
```

São transações curtas e independentes; a tentativa de um effect é registrada num `INSERT` próprio, logo antes de executar ([Tentativas e efeito incerto](#tentativas-e-efeito-incerto)). **O nó executa sem transação aberta**, porque:
1. Uma `pgx.Tx` está presa a uma conexão e não pode ser usada por duas goroutines ao mesmo tempo.
2. Transação longa prende uma conexão do pool e impede o vacuum de limpar linhas mortas.
3. Um heartbeat dentro de uma transação não confirmada é invisível para os outros workers: o prazo continuaria vencendo para eles.

### 1. Claim

```sql
WITH next AS (
  SELECT id
  FROM engine.jobs
  WHERE (status = 'pending' AND run_at <= now())
     OR (status = 'running' AND locked_until < now())   -- recupera leases expirados
  ORDER BY run_at
  LIMIT 10                                               -- pega em lote
  FOR UPDATE SKIP LOCKED
)
UPDATE engine.jobs j
SET status       = 'running',
    locked_until = now() + interval '30 seconds',
    lease_token  = j.lease_token + 1                     -- o fencing token: só o claim incrementa
FROM next
WHERE j.id = next.id
RETURNING j.id, j.run_id, j.node_id, j.lease_token;
```

Commit imediato. Detalhes do `SKIP LOCKED` em [06 · Concorrência no Postgres](06-postgres-concurrency.md).

- **O claim não conta tentativa.** Lease perdido (worker morto, pausado ou desligado) é falha da fila, não do passo. O `lease_token` já conta os claims; a tentativa (`attempt`) só anda quando o passo falha de verdade ([Retries](#retries-sick-sick-sick)). É o que fazem o Inngest, o Zeebe e o Hatchet ([ADR 0006](adr/0006-leases-and-fencing.md)).
- **O lote nunca é maior que as vagas livres.** Um job pego já está com o prazo correndo; se ficasse esperando atrás de outro numa fila local, sem heartbeat, o lease venceria e outro worker o pegaria. Por isso o `LIMIT` é `min(lote, goroutines livres)`, e cada job pego começa a rodar na hora.

### 2. Processamento com heartbeat

```go
func (w *Worker) handle(parent context.Context, job ClaimedJob) error {
	ctx, cancel := context.WithCancel(parent)

	hbDone := make(chan struct{})
	go func() {
		defer close(hbDone)
		w.heartbeat(ctx, cancel, job) // renova o prazo; se perder o lease, chama cancel()
	}()

	out, runErr := w.runNode(ctx, job) // executa o nó na goroutine atual

	cancel() // encerra o heartbeat...
	<-hbDone // ...e espera ele sair de fato

	if runErr != nil {
		return w.handleFailure(parent, job, runErr) // inclui lease perdido e parada forçada
	}
	return w.store.Commit(parent, job, out) // usa o parent: o ctx acabou de ser cancelado
}
```

```go
func (w *Worker) heartbeat(ctx context.Context, cancel context.CancelFunc, job ClaimedJob) {
	ticker := time.NewTicker(w.leaseDuration / 3)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			ok, err := w.store.ExtendLease(ctx, job.ID, job.LeaseToken, w.leaseDuration)
			if err != nil {
				continue // erro do banco não prova que o lease acabou: tenta de novo no próximo tique
			}
			if !ok {
				cancel() // perdeu o lease: interrompe o nó
				return
			}
		}
	}
}
```

```sql
-- ExtendLease: só o prazo anda; o token é só conferido
UPDATE engine.jobs SET locked_until = now() + $3
WHERE id = $1 AND lease_token = $2 AND status = 'running';
```

- **Só o `!ok` cancela o nó.** Um erro do banco no heartbeat não diz que outro worker assumiu; com três tiques por lease, sobram duas chances antes do prazo vencer. Se vencer e ninguém pegar o job, o próximo heartbeat bem-sucedido renova normalmente, porque o token ainda é o dele.
- **Job de effect que a run não espera não executa.** Antes de chamar o executor, o worker confere se a run está parada naquele nó (`RunState.Awaits`). Um job repetido ou atrasado só é marcado `done`, sem efeito duplicado.
- **O executor recebe um `nodes.Call`:** a config decodificada, a chave de idempotência e o número da tentativa. O `input` entra no `Call` com as expressões `{{ }}`; até lá, o executor trabalha só com a config.
- O heartbeat usa o `pgxpool.Pool`, que é seguro para várias goroutines.
- O prazo é calculado com o **relógio do banco** (`now()`), nunca com o do worker. Relógios de máquinas divergem.
- A maioria dos passos termina antes do primeiro heartbeat. O custo só aparece nos passos longos, e é pequeno.

### 3. Commit com fencing token

```go
var ErrLeaseLost = errors.New("lease lost: another worker owns this job")

func (s *Store) Commit(ctx context.Context, job ClaimedJob, out StepOutcome) error {
	return pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE engine.jobs SET status = 'done'
			WHERE id = $1 AND lease_token = $2 AND status = 'running'`,
			job.ID, job.LeaseToken)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrLeaseLost // rollback: nada abaixo é gravado
		}
		if err := insertStepExecution(ctx, tx, job, out); err != nil {
			return err
		}
		return enqueueNext(ctx, tx, job.RunID, out.Next)
	})
}
```

Gravar o resultado e enfileirar o próximo passo é **atômico**, porque a fila está no mesmo Postgres.

### Os três momentos do token

| Operação | Quando | `lease_token` | `locked_until` |
|---|---|---|---|
| **Claim** | Uma vez, ao pegar o job | **Incrementa** | agora + 30s |
| **Início da tentativa** | Antes de executar um effect | Só confere | — |
| **Heartbeat** | A cada ~10s, durante o nó | Só confere | agora + 30s |
| **Commit** | Uma vez, no final | Só confere | — (job vira `done`) |
| **Reagendar / dead letter** | No lugar do commit, se o effect falhou | Só confere | — (job vira `pending` ou `dead`) |
| **Redrive** | Uma pessoa reabre a run de um job `dead` | Não mexe; o valor vira o `redrive_token` | — (job vira `pending`) |
| **Devolução** | No desligamento, ou quando o banco falha antes ou depois do passo | Só confere | — (job vira `pending` e soma 1 no `released`) |

Analogia: o cartão do quarto de hotel. O check-in dá o cartão 8; pedir mais tempo na recepção muda o horário de saída, não o cartão; se você não pedir e o horário passar, o próximo hóspede recebe o cartão 9 e o seu não abre mais a porta.

## Fencing tokens

**O problema:** um worker com lease pode ser pausado (throttling de CPU do container, VM suspensa, swap, partição de rede, ou simplesmente um passo que dura mais que o lease). Ele não percebe que foi pausado. O lease expira, outro worker pega o job, e quando o primeiro volta, faz o commit também.

```
10:00:00  worker A pega o job 42           lease_token = 7, prazo 10:00:30
10:00:05  A começa o passo... e congela (pausa de 40s)
10:00:30  o prazo vence (A não renovou)
10:00:31  worker B pega o job 42           lease_token = 8
10:00:35  B grava o resultado              UPDATE ... WHERE lease_token = 8  → ok
10:00:45  A acorda e tenta gravar          UPDATE ... WHERE lease_token = 7  → 0 linhas, rollback
```

**Por que "conferir antes de gravar" não resolve:** é *check-then-act*. A pausa pode acontecer entre a conferência e a gravação. **Quem confere tem que ser o recurso que recebe a escrita.**

**A solução:** um número que só cresce, concedido a cada claim. O recurso (o Postgres, no `WHERE lease_token = $2`) rejeita escritas com token antigo.

**Por que um número, e não o id do worker:** o mesmo processo pode pegar de novo, em outra goroutine, um job que ele mesmo perdeu. O id seria igual; o token não.

**O limite:** o fencing protege o **estado interno**, não o mundo externo. Se o worker pausado já tinha enviado o e-mail antes de pausar, o e-mail saiu. Para efeitos externos, a proteção é a **chave de idempotência**:

| Técnica | Protege | Chave |
|---|---|---|
| Fencing token | Estado interno: passos, fila, contexto | `lease_token`, **diferente** a cada claim |
| Chave de idempotência | Efeitos externos: e-mail, webhook | `run_id:node_id`, **igual** entre as tentativas |

Referência: DDIA, capítulo "Os problemas dos sistemas distribuídos"; e o artigo do Kleppmann "How to do distributed locking" (2016), sobre o Redlock não ter fencing tokens.

## Duplicação: quatro riscos, quatro proteções

"Idempotência" não é um mecanismo só. Cada forma de duplicar tem a sua proteção, e o `SKIP LOCKED` cobre só a primeira.

| Risco | Proteção | Quando |
|---|---|---|
| Dois workers pegam o mesmo job no mesmo instante | `FOR UPDATE SKIP LOCKED` no claim; depois do commit, o lease (o claim só pega `running` com prazo vencido) | M3 |
| Um worker lento ou pausado perde o job e depois volta e grava | Fencing token no `WHERE` do heartbeat e do commit | M3 |
| O efeito externo acontece duas vezes (o e-mail sai duas vezes) | Chave de idempotência `run_id:node_id`, igual entre tentativas, e a tentativa registrada antes de executar, com a regra do tipo de nó para o efeito incerto | M4 |
| O mesmo evento chega duas vezes e dispara duas execuções | Chave única do evento na ingestão (`workspace_id`, `source`, `id`) e do par evento + gatilho na criação da execução | M6 |

E uma quinta, no kernel, desde o M1: resultado para um nó que a execução não está esperando não faz nada, então um resultado repetido não avança a execução duas vezes.

Enquanto os grafos forem lineares, cada execução tem um job de cada vez: dois workers só disputam a mesma execução no caso do worker pausado, que o fencing cobre. Com ramos paralelos (M5), dois jobs da mesma execução rodam juntos, e entram o contador do join e o lock na linha da run.

## Idempotência e efeitos colaterais

**Entrega exatamente uma vez não existe entre sistemas.** O que existe é "pelo menos uma vez" com o destino descartando duplicados.

O caso difícil: o provedor aceitou o e-mail e o processo morreu antes de registrar. No retry:
- **Destino aceita chave de idempotência** (o Stripe aceita): manda a mesma chave, o destino descarta o repetido. Fica efetivamente uma vez.
- **Destino não aceita** (o SMTP, a API de envio do SendGrid): a tentativa é registrada antes de enviar. Se outro worker encontrar uma tentativa sem resultado, o efeito pode ter acontecido, e o tipo de nó decide: repetir (aceitar o risco de duplicar) ou parar e avisar (aceitar o risco de perder, com a falha visível). Consultar o provedor por um campo com a chave fica para quando um nó precisar. Como funciona: [Tentativas e efeito incerto](#tentativas-e-efeito-incerto); a decisão está no [ADR 0011](adr/0011-uncertain-effect-per-node-type.md).

O caso concreto é o `send_mail`, que declara `nodes.Fail`. O que ele garante, por momento da falha:

| Quando a falha acontece | O que a engine sabe | Desfecho |
|---|---|---|
| Antes do ponto final do `DATA` (conexão recusada, 4xx no `MAIL FROM`, `RCPT TO` ou `DATA`, queda antes de mandar a mensagem) | O servidor não tem a mensagem | Erro passageiro: o job volta à fila, com as [regras de retry](#retries-sick-sick-sick) |
| O servidor responde 5xx (endereço inexistente, mensagem recusada) | Recusou e vai recusar de novo | Erro definitivo: a execução falha na hora |
| O servidor responde 4xx ao ponto final | Não aceitou a mensagem | Erro passageiro. É o único reenvio automático depois de mandar a mensagem inteira, e a RFC 5321 o garante: 4xx quer dizer que o servidor não ficou com ela ([ADR 0011](adr/0011-uncertain-effect-per-node-type.md)) |
| Depois do ponto final, sem resposta 4xx ou 5xx (queda, timeout), ou com uma resposta que chegou antes do ponto final (servidor fora do padrão) | O servidor pode ter aceitado | Erro incerto, `nodes.Uncertain` com `sendmail.ErrUncertainDelivery`: a execução falha com o motivo de efeito incerto, sem reenviar, e o job vai para a dead letter |
| O worker morre no meio | Há uma tentativa sem resultado | A regra `Fail`: o próximo claim falha o passo sem chamar o executor, com o motivo de efeito incerto, e o job vai para a dead letter |

As duas últimas linhas terminam igual: mesmo motivo (`worker.UncertainEffect`), job na dead letter, tentativa `uncertain`, e o redrive reabre.

O `Message-ID` de cada e-mail vem da chave de idempotência e é o mesmo em todas as tentativas e no redrive. O servidor não deduplica por ele, mas é por ele que se acha a mensagem e se contam as duplicatas (os testes contam no Mailpit).

Armadilhas descartadas:
- Colocar o envio e o update na mesma transação do banco: efeitos externos não participam da transação.
- Marcar como concluído antes de enviar: vira "no máximo uma vez", com perda.
- Lock distribuído: não resolve o crash.

## Espera (*...Like Clockwork*)

Esperar é só não existir um job pronto. Nada fica em memória.

```
dia 0, 10:00  worker A pega o job (run=r1, node=wait_2d)
              núcleo devolve: Schedule{node: notify, at: dia 2 às 10:00}
              transação: grava step_executions(wait_2d, completed)
                         run.status = WAITING
                         INSERT INTO jobs (r1, notify, run_at = dia 2 às 10:00)
              worker A esquece tudo

              ... 2 dias sem nada em memória; deploys e crashes não importam ...

dia 2, 10:00  o job fica disponível; o worker C (talvez em outra máquina) pega
              carrega do banco o gatilho e as saídas que o notify lê
              executa o notify e grava o resultado
```

O Wait só lê o contexto se a duração depender de um dado ("espera até `{{ trigger.data.due_date }}`"). Sem `setTimeout`, sem cron varrendo execuções, sem job falhando de propósito.

## Retries (*Sick, Sick, Sick*)

| Erro | Exemplos | Tratamento |
|---|---|---|
| Transitório | Timeout, HTTP 5xx, 429, SMTP 4xx, servidor fora do ar | O job volta à fila com espera crescente, até o limite de tentativas |
| Permanente | HTTP 400, 401, 404, SMTP 5xx, endereço inválido | Falha o passo na hora; execução `failed` com o erro visível |
| Incerto | A conexão cai depois de o `send_mail` mandar a mensagem inteira | Depende do `OnUncertain` do nó: `Resend` trata como transitório; `Fail` falha o passo com "uncertain effect" e manda o job para a dead letter |
| Esgotou as tentativas | — | Job na *dead letter* com o último erro; execução `failed` com o número de tentativas no motivo |

**Todo erro é transitório, a menos que o tipo de nó diga o contrário.** Tentar de novo por engano custa um atraso; desistir por engano perde o efeito. O executor marca o erro definitivo com `nodes.Permanent(err)` e o erro depois do qual o efeito pode ter acontecido com `nodes.Uncertain(err)`; o worker classifica com `errors.As` (os dois podem estar embrulhados em outros erros).

**Um erro com as duas marcas é incerto**, nas duas ordens: `nodes.Permanent(nodes.Uncertain(err))` e `nodes.Uncertain(nodes.Permanent(err))`. `Permanent` afirma que o efeito não aconteceu, e a marca de incerto diz que ninguém sabe; a afirmação mais fraca é a única verdadeira. Num nó `Fail`, incerto é o que mantém a garantia de no máximo uma vez visível: o job vai para a dead letter com o motivo de efeito incerto, em vez de o passo falhar como definitivo, com o job `done` e uma falha que diz que nada saiu, convidando alguém a disparar uma execução nova, com outra chave. Num nó `Resend`, incerto é passageiro, e repetir é seguro por definição. Uma função só no worker lê o erro (`classify`) e devolve um dos desfechos da tentativa: concluída, passageira, definitiva ou incerta.

**O erro incerto é o executor dizendo "o efeito pode ter acontecido, e eu não tenho como saber".** A engine o trata como a tentativa sem resultado que ela mesma detecta quando o worker morre, pela regra do nó ([Tentativas e efeito incerto](#tentativas-e-efeito-incerto)):
- **`Resend`:** é transitório, porque repetir é seguro por definição. O job volta à fila com as regras de retry.
- **`Fail`:** o passo falha com o motivo `worker.UncertainEffect`, a tentativa fecha como `uncertain` e o job vai para a dead letter (`BuryUncertain`). É o mesmo desfecho do worker que morreu, e o redrive o reabre. A causa que o executor devolveu fica no `error` da tentativa e no log.

Um nó `Fail` não pode devolver erro passageiro depois de o efeito poder ter acontecido, senão o retry repete o efeito. O `send_mail` devolve `nodes.Uncertain` para a queda ou o timeout depois de mandar a mensagem inteira; só o que acontece antes de o servidor ter a mensagem é passageiro.

**Tentar de novo é assunto da fila, não do kernel.** O worker transforma o resultado do effect num de três desfechos, e cada um tem a sua escrita, sempre com o `lease_token` no `WHERE`:

| Desfecho | Quando | Escrita |
|---|---|---|
| Avançou | Sucesso ou erro permanente | `Commit`: job `done`, passo, run e próximo job, numa transação |
| Reagendar | Erro transitório e ainda há tentativas | `Retry`: job volta a `pending` com `run_at = now() + espera`, `attempt + 1` e o `last_error`; nenhum passo gravado |
| Dead letter | Erro transitório na última tentativa (e também o efeito incerto num nó `Fail` e o limite de crashes) | `Bury`: job `dead` com o `last_error`, mais o passo falho e a run `failed`, na mesma transação. O efeito incerto usa o `BuryUncertain`, que fecha a tentativa como `uncertain` em vez de `failed` |

O kernel só vê o resultado final: o passo concluído, ou o passo falho (na dead letter, com "gave up after 5 attempts: ..." na mensagem). Um reagendamento não passa pelo `Advance`, e a run continua `running`, esperando o mesmo nó.

**A espera cresce a cada tentativa, com sorteio (*full jitter*):** o teto da tentativa N é `min(base × 2^(N-1), teto)`, e a espera é sorteada entre 0 e esse valor. Com base 1s e teto 5 min: até 1s, 2s, 4s, 8s... Sem o sorteio, mil execuções que falharam juntas voltariam todas no mesmo segundo e derrubariam o serviço de novo. O `run_at` usa o relógio do banco, como o lease.

**Padrões:** 5 tentativas, base 1s, teto 5 min, iguais para todos os nós (`worker.DefaultRetry`). O sorteio é injetável (`Retry.Draw`) para os testes fixarem a espera. Configuração por nó fica para quando alguém precisar.

**A dead letter é um status do job, não outra tabela.** O job `dead` guarda o `last_error` e as referências da run e do nó, e o claim não o pega mais. Ela guarda o que a engine desistiu de repetir sozinha e deixou para uma pessoa decidir; quem decide reabre a execução com o [redrive](#redrive-reabrir-uma-execução-que-desistiu).

**Só falha do passo conta tentativa.** Desligamento (`Release`) e lease perdido não mexem no `attempt` ([ADR 0006](adr/0006-leases-and-fencing.md)): o próximo worker repete a mesma tentativa, com o mesmo número. Um worker que perdeu o job e tenta reagendá-lo ou enterrá-lo recebe `ErrLeaseLost`, e o job fica como o dono atual deixou.

**A chave de idempotência é calculada, nunca gravada.** `kernel.IdempotencyKey(run_id, node_id)` é a única que monta a chave; o kernel a põe no `RunAction` e o worker a obtém do job (`Job.IdempotencyKey`). Toda tentativa manda a mesma chave e o seu número (`Call.Attempt`, a partir de 1), para o serviço externo reconhecer a repetição.

## Tentativas e efeito incerto

O worker envia o e-mail e a máquina cai antes de gravar que enviou. O lease vence, outro worker pega o job e não tem como saber se o e-mail saiu. A pista é uma tentativa registrada **antes** do efeito e sem resultado **depois**: não há outro jeito de saber que o worker morreu no meio.

**Cada tentativa de um effect é uma linha em `engine.step_attempts`**, com o número da tentativa (`attempt`) e o `lease_token` do claim que a fez. A tabela só recebe o `INSERT` do início e o `UPDATE` que fecha o resultado (sempre com `finished_at IS NULL` no `WHERE`). Ela é a fonte das tentativas na timeline de cada execução (HI-1, no `history`); essa leitura chega com a timeline e ainda não existe.

| Momento | Escrita | Transação |
|---|---|---|
| Antes do `Execute` | `INSERT` da tentativa, aberta (`outcome` nulo) | Própria; um `INSERT ... SELECT` do job com o `lease_token` no `WHERE` e `FOR SHARE`. Zero linhas = `ErrLeaseLost`, e o executor não é chamado |
| Passo concluído ou com erro permanente | `outcome = completed` ou `failed` | A do `Commit` |
| Erro passageiro | `outcome = retry`, com o erro | A do `Retry` |
| Tentativas esgotadas | `outcome = failed`, com o último erro | A do `Bury` |
| Erro incerto (`nodes.Uncertain`) num nó `Fail` | `outcome = uncertain`, com o erro do executor | A do `BuryUncertain` |
| Resultado que o banco recusa por erro de dado | `outcome = failed`, com o erro do banco | A do `Commit` que grava o passo falho no lugar ([Resultado que o banco recusa](#resultado-que-o-banco-recusa)) |
| Claim de um job que tem tentativa aberta de um claim anterior | `outcome = uncertain` | Comando próprio, logo depois do claim |

- **O resultado vai na mesma transação do passo ou do reagendamento.** Se o desfecho não pode ser gravado, nada é: o job continua `running`, sem passo e sem reagendamento. O `Commit` tira o desfecho do passo que o kernel acrescentou para o nó do job (concluído ou falho, com a mensagem); um job sem tentativa (o de início, um effect que a run não espera, o passo falho pelo efeito incerto que o claim encontrou) não fecha nada.
- **O `FOR SHARE` serializa o início da tentativa com o claim.** Um worker que perdeu o job ou já não registra (o token mudou), ou registra antes de o próximo claim travar a linha do job, e esse claim enxerga a tentativa e a fecha como `uncertain`.
- **O claim é um comando só, sem transação.** Um poll vazio custa esse `UPDATE` e mais nada. Só quando ele pega jobs vêm dois comandos, cada um na própria transação: o que fecha como `uncertain` as tentativas abertas de claims anteriores e o resumo (quantas tentativas tiveram resultado, se alguma é `uncertain`). Não precisam da transação do claim porque o fechamento depende só do `lease_token` atual: depois que o claim confirma, nenhum worker antigo consegue mais registrar tentativa, e um comando novo enxerga todas as que foram registradas. Se o worker morrer entre o claim e o fechamento, o próximo claim fecha as mesmas tentativas, porque o token só cresce. Se o fechamento ou o resumo falhar, o `Claim` devolve os jobs (sem contar crash) e retorna o erro.
- **Os horários de uma tentativa são os do passo.** O `started_at` e o `finished_at` vêm do relógio do worker, o mesmo do `step_executions`: o início é o `Started` do passo, e o fim é o `Finished` do passo (ou a hora em que o claim fechou a tentativa como `uncertain`). O banco só dá a hora do lease e do `run_at`.
- **Um worker atrasado não registra tentativa.** Ele recebe `ErrLeaseLost` e não executa o effect.

### O tipo de nó decide

Quem decide entre repetir e parar é o tipo de nó, não quem monta o workflow, porque é o tipo que sabe se o destino reconhece a repetição. A `Spec` de todo effect declara `OnUncertain` ([05 · Nós](05-nodes-and-type-system.md#registro-em-tempo-de-compilação)):

| Regra | Garante | Quando há tentativa incerta | Exemplo |
|---|---|---|---|
| `nodes.Resend` | Pelo menos uma vez | Executa de novo, com a mesma chave de idempotência e o mesmo `Attempt` | `http` com chave de idempotência |
| `nodes.Fail` | No máximo uma vez | Não chama o executor: o kernel recebe o passo falho "uncertain effect", a execução termina `failed` e o job vai para a dead letter | `send_mail` (SMTP não tem chave de idempotência) |

- **`Fail` cobre a tentativa sem resultado e o erro incerto.** Ele não impede o retry: um erro comum devolvido pelo `Execute` continua passageiro, e o job volta à fila e executa de novo. O executor de um nó `Fail` que pode ter agido antes de um erro (o timeout depois de enviar, por exemplo) tem que devolver `nodes.Uncertain(err)`; senão o retry repete o efeito.
- **As duas incertezas terminam igual.** A que a engine vê (o worker morreu, a tentativa ficou aberta) e a que o executor vê (a conexão caiu depois de enviar, `nodes.Uncertain`) falham o passo com o mesmo motivo, fecham a tentativa como `uncertain` e mandam o job para a dead letter, onde o redrive a reabre. O motivo está no [ADR 0011](adr/0011-uncertain-effect-per-node-type.md).
- O claim devolve no job se ele tem alguma tentativa `uncertain` (`Job.Uncertain`), contando as fechadas em claims anteriores. Assim, um worker que fechou a tentativa e morreu antes de gravar a falha não deixa o próximo executar um nó `Fail`.
- A falha por efeito incerto fica visível para alguém decidir. Por isso o job vai para a dead letter (`BuryUncertain`, com o `last_error` "uncertain effect"), como as tentativas esgotadas: quem decide que o efeito pode ser repetido faz o [redrive](#redrive-reabrir-uma-execução-que-desistiu).
- Um effect sem `OnUncertain` não sobe: o `Spec.Validate` recusa (`SpecReasonNoUncertainRule`), e o registro entra em pânico na subida apontando o tipo.
- Desligamento gracioso que interrompe um effect no fim do prazo também deixa a tentativa aberta: o nó pode ter agido antes do cancelamento. O próximo claim a trata como incerta, e a regra do nó vale igual.

### O job que derruba o worker

Um job que mata o worker toda vez (memória demais, por exemplo) voltaria à fila para sempre, porque lease perdido não conta tentativa ([ADR 0006](adr/0006-leases-and-fencing.md)). O limite usa o `lease_token`, que conta os claims, e desconta os claims que terminaram de outro jeito:

```
claims sem resultado = lease_token − released − tentativas com resultado
```

Esse número inclui o claim atual. Acima do limite (`engine.WorkerOptions.CrashLimit`, padrão 5, sem variável de ambiente), o worker manda o job para a dead letter **sem chamar o executor**, com o motivo (`node "notify" was claimed 6 times without a result; it may be crashing the worker`): o passo do nó é gravado como falho com esse motivo e a run termina `failed`, igual ao caminho das tentativas esgotadas. No job de início, que não tem nó, a run falha com o motivo e nenhum passo.

**Conta como crash** o claim que termina sem resultado e sem devolução: o worker morreu (`kill -9`, falta de memória), ficou pausado além do lease, ou tentou devolver o job e não conseguiu (banco fora). Nos três casos o lease vence sozinho.

**Não conta:**
- **Tentativa com resultado:** a que terminou `completed`, `failed` ou `retry`. As `uncertain` não contam como resultado.
- **Devolução no desligamento** (o `released`): o job pego que não chegou a começar e o effect interrompido no fim do prazo de graça. Um rolling deploy com muitas réplicas e um effect mais longo que o prazo não enterra o job. A tentativa interrompida continua aberta e vira `uncertain` no próximo claim, porque o effect pode ter acontecido; a regra do nó decide.
- **Falha de infraestrutura antes ou depois do passo:** erro ao carregar a run, ao buscar a versão, ao registrar o início da tentativa (que não seja `ErrLeaseLost`) ou ao gravar o resultado (`Commit`, `Retry`, `Bury`). O worker devolve o job em vez de deixar o lease vencer, com `run_at` adiado em um `PollInterval` para não girar em falso contra um banco indisponível. Uma tentativa já iniciada continua aberta e vira `uncertain`. Se a própria devolução falhar, o lease vence e o claim conta; numa queda longa do banco, um job pode chegar ao limite assim.

**A conta é ao longo da vida do job, não seguida.** O `lease_token`, o `released` e as tentativas só crescem, e só o [redrive](#redrive-reabrir-uma-execução-que-desistiu) zera a diferença: cinco crashes espalhados entre retries de um mesmo job somam. Um erro que se repete sempre e não é de dado (uma run que sumiu, por exemplo) também não chega ao limite: o job volta à fila a cada `PollInterval`, e o log mostra o erro.

- O cálculo é feito depois de carregar a run e o grafo e, num job de nó, depois de conferir que a run ainda espera o nó; sempre antes do executor.

### Resultado que o banco recusa

Um resultado pode ser inválido para o banco: a saída de um effect com `\u0000`, que o `jsonb` recusa (SQLSTATE 22P05), ou uma mensagem de erro com um byte nulo, que o `text` recusa (22021). Repetir não adianta: devolver o job ou esperar o lease vencer faria um nó `Resend` executar de novo sem fim, ou um nó `Fail` falhar com "uncertain effect", um motivo errado.

- O repositório reconhece a classe `22` do SQLSTATE (*data exception*) no `*pgconn.PgError` e devolve `run.RejectedError`, com o erro do banco. O worker não conhece o `pgconn`.
- Quando a gravação do resultado de um nó (`Commit`, `Retry` ou `Bury`) volta com `RejectedError`, nada foi gravado, porque tudo estava na mesma transação. O worker troca o resultado por um passo falho com `the database rejected the step result: ` e o erro do banco, e grava com um `Commit`. A run termina `failed` com esse motivo, a tentativa fecha `failed` com a mesma mensagem, o job fica `done`, e o executor não é chamado de novo, qualquer que seja o `OnUncertain`. Um erro passageiro recusado pelo banco também não é reagendado.

## Redrive: reabrir uma execução que desistiu

O serviço de e-mail fica fora do ar por duas horas, e trezentas execuções de boas-vindas esgotam as tentativas. O serviço volta. Disparar os eventos de novo repetiria os passos que já deram certo (criar o usuário no CRM). O redrive continua cada execução **do passo que falhou**:

```bash
gowtf redrive --workspace acme <run-id>
```

O `--workspace` pode vir antes ou depois do `<run-id>`. O pacote `flag` para no primeiro argumento posicional, então o comando separa o id e continua lendo flags no resto. Falta de `--workspace`, falta de id ou mais de um id é erro de uso (código 2).

O comando só precisa do banco: abre o pool do `engine`, sem worker, e chama `Operator.Redrive(ctx, workspaceID, runID)`, que devolve o nó reaberto. O `engine.Operator` é a superfície das operações de operador, construída só com o pool e o logger (`engine.NewOperator`); ele não tem `RunWorkers`, então o CLI não consegue montar um runtime pela metade ([Módulos](conventions/modules.md#operações-de-operador)). A tela do admin, quando chegar, chama a mesma função.

### O que reabre

Só reabre uma run `failed` cujo job do nó que falhou está na **dead letter**. É o que a engine desistiu de repetir sozinha:

| Falha | Job | Redrive |
|---|---|---|
| Tentativas esgotadas | `dead` | Sim |
| Efeito incerto num nó `Fail`, visto pela engine (worker morto) ou pelo executor (`nodes.Uncertain`) | `dead` | Sim: a regra "não repetir" impede a repetição automática; a repetição decidida por uma pessoa é o caminho previsto. No `send_mail`, o e-mail sai de novo com o mesmo `Message-ID` |
| Limite de crashes | `dead` | Sim |
| Limite de crashes no job de início | `dead`, sem nó | Não: a run não falhou num nó |
| Erro definitivo (`nodes.Permanent`) | `done` | Não |
| Resultado que o banco recusa | `done` | Não |
| Versão que não roda | `done` | Não: a run falhou sem passo |

**O erro definitivo não reabre.** Um erro definitivo (`nodes.Permanent`: um 400, um 404, um endereço inválido) pode não se resolver sem mudar a configuração do nó, e a versão do workflow é imutável: nesse caso o redrive repetiria a mesma config e o mesmo erro. Há casos em que o lado remoto resolve sozinho, como um certificado TLS expirado que foi renovado ou uma rota que passou a existir; neles, o caminho hoje é reenviar o evento ou publicar uma versão nova e disparar de novo. O redrive cobre só o que a engine desistiu de repetir: tentativas esgotadas, efeito incerto e limite de crashes. O resultado recusado pelo banco também fica de fora, porque repetir dá o mesmo dado.

O job é a fonte da decisão: `dead` é o que pode reabrir. Por isso o efeito incerto num nó `Fail` passou a enterrar o job (`BuryUncertain`) em vez de fechá-lo (`done`); a run, o passo falho e as tentativas ficam como antes, e só o status do job muda.

### Como reabre

Uma transação, com tudo validado antes da primeira escrita:

1. Lê a run (filtrada pelo workspace; outro workspace e id inexistente dão `ErrRunNotFound`) e o job `dead` dela.
2. Sem job na dead letter, recusa: run que não falhou dá `ErrRunNotFailed`, e run `failed` sem job `dead` (erro definitivo, resultado recusado, versão que não roda) dá `ErrNotRedrivable`. A busca do job devolve se achou (`deadJob` → `(Job, bool, error)`), e o "não achou" vira `run.ErrNotDead`, sem depender de o kernel recusar um nó vazio.
3. O kernel decide: `RunState.Reopen(nodeID)` só reabre run `failed` que tem o passo daquele nó falho. O passo falho é a estrutura que diz qual nó causou a falha; o texto do `Failure` não é lido. Run que não falhou dá `ErrRunNotFailed`; run que falhou em outro nó dá `ErrNotRedrivable`. O estado reaberto volta a `running`, esperando o nó, sem o `Failure`, sem o `FinishedAt` e sem o passo falho no mapa `Steps`.

   O `ErrNotRedrivable` embrulha a causa (`run.ErrNotDead` ou `kernel.ErrNotFailedOnNode`), para que quem usa o comando saiba se faltou o job na dead letter ou se o job enterrado é o de início, que não tem nó. Os outros dois erros têm uma causa só e voltam sem embrulho.
4. Grava a run reaberta com `UPDATE ... WHERE status = 'failed'`.
5. Devolve o job a `pending`, para agora, com `WHERE status = 'dead'`: `attempt = 1`, `released = 0`, `last_error` vazio, `redrive + 1` e `redrive_token = lease_token`. O `last_error` é da série anterior; o da série nova chega com o primeiro erro dela.

**Uma run tem no máximo um job `dead`.** Só o job do nó que a run espera chega à dead letter (o de um nó que a run não espera termina sem rodar), e a run falha na mesma transação, então nenhum outro job dela anda depois disso. O índice único parcial `jobs_one_dead_per_run (run_id) WHERE status = 'dead'` impõe isso, e o `GetDeadJob :one` depende dele. Um `Bury` que o violasse receberia o erro do banco e devolveria o job à fila, em vez de criar uma segunda entrada ambígua. Com os ramos paralelos (M5), dois ramos podem desistir na mesma run, e o índice e o redrive precisam ser revistos juntos.

**Dois redrives ao mesmo tempo disputam a linha da run.** Os dois leem a run `failed`, e o segundo `UPDATE` espera o primeiro confirmar; o Postgres reavalia o `WHERE` com a linha nova, que já está `running`, e o segundo recebe zero linhas e `ErrRunNotFailed`. O `WHERE status = 'dead'` do job é a segunda barreira.

### Uma série nova no mesmo job

O redrive reusa o job em vez de criar outro, porque o `lease_token` não pode voltar atrás: as tentativas antigas e as novas convivem no `step_attempts`, com chave `(run_id, node_id, lease_token)`. O que o redrive zera é a conta de cada série:

- **Tentativas:** `attempt` volta a 1, e o executor recebe `Call.Attempt` a partir de 1 de novo, com a mesma chave de idempotência (`run_id:node_id`).
- **Limite de crashes:** `claims sem resultado = (lease_token − redrive_token) − released − tentativas com resultado desde o redrive`. Sem o `redrive_token`, um job enterrado pelo limite seria enterrado de novo no primeiro claim, sem rodar.
- **Efeito incerto:** o `Job.Uncertain` só olha as tentativas do redrive atual. Sem isso, o nó `Fail` falharia de novo com "uncertain effect" sem chamar o executor.

Zerar a conta não desliga a proteção: a série nova conta e detecta como a primeira. Um crash depois do redrive deixa a tentativa da série nova aberta, e o claim seguinte a fecha como `uncertain`; num nó `Fail`, o passo volta a falhar com "uncertain effect" sem chamar o executor, e o job volta à dead letter. Mais `CrashLimit` crashes depois do redrive enterram o job de novo.

Cada tentativa guarda o `redrive` do job em que começou: 0 é a série automática, e de 1 em diante é uma **reexecução manual**. A timeline (HI-1) lê daí.

### O histórico de passos com redrive

Antes do redrive, `step_executions` tinha um passo por nó e só recebia inserções. Depois dele, o nó tem o passo falho e o passo da série nova. A decisão foi aceitar mais de um passo por nó: a coluna `redrive` entrou na chave (`run_id, node_id, redrive`), o passo da série nova entra numa linha nova, e a leitura do estado pega o passo da série atual de cada nó. A tabela continua só com inserções, e a falha continua no histórico.

A alternativa, guardar só o resultado final e deixar a falha apenas como tentativa, obrigaria a apagar ou a deixar de gravar o passo falho que os retries e o efeito incerto já gravam, e a falha sumiria do `step_executions`.

**Vale o passo da série atual.** A série de um nó é o `redrive` do job dele, e a leitura do estado (`ListSteps`) só traz o passo cujo `redrive` é o do job do nó; um nó sem job (compute, fim, que rodam dentro do `Advance`) só tem a série 0. Assim, enquanto a run reaberta espera o nó, o passo falho da série antiga não aparece, e o estado lido bate com o que o `Reopen` montou.

**Um job por nó em cada run.** O grafo é um DAG (validado na publicação), então o `Advance` pede cada nó uma vez só por run, e o retry, o release e o redrive atualizam o mesmo job em vez de criar outro; o job de início é o único sem `node_id`. O índice único `jobs_one_per_node (run_id, node_id) NULLS NOT DISTINCT` impõe isso, também para o job de início, e é por ele que o `ListSteps` acha o job de cada nó. A leitura do estado roda em todo job pego da fila, e sem o índice cada passo da run varreria a tabela `jobs` inteira, que guarda também os jobs terminados. Um `enqueue` que violasse o índice receberia o erro do banco, e a transação do commit voltaria inteira. Os ramos paralelos (M5) não mudam isso: num DAG, cada nó continua sendo pedido uma vez por run.

A regra fica na query, e não no kernel ou no repositório, porque a série é um dado da tabela `jobs`: o kernel não conhece jobs, e um filtro em Go sobre o estado (a versão anterior descartava o passo do nó que a run espera) não cobre a run que sai do `running` sem passo novo. O caso concreto é a run reaberta que aborta enquanto espera o nó, por exemplo porque um deploy tirou o tipo do nó do registro e a versão não roda mais: ela termina `failed` com o motivo da versão, sem passo do nó. Com o filtro pelo `current_node`, o passo falho da série antiga voltaria a aparecer como se fosse a causa; com o filtro pela série, ele fica só no histórico.

**Reverter a migration.** O down da `00005_add_redrive` recusa (`RAISE EXCEPTION`) enquanto existir passo, job ou tentativa com `redrive > 0`: sem a coluna, os passos de séries diferentes do mesmo nó colidiriam na chave antiga, e as tentativas das séries se misturariam na conta. Sem dado de redrive, o down reverte limpo.

### Riscos que a pessoa assume

- **Worker vivo no meio do effect.** Um worker congelado (pausa longa do processo, rede presa) pode estar vivo, no meio do effect, quando a pessoa reabre a run. O fencing protege o estado: o resultado dele volta com `ErrLeaseLost` e não é gravado. O effect, porém, pode acontecer duas vezes, uma pelo worker antigo e outra pela série nova. Esse é o risco da decisão humana: quem reabre afirma que o efeito pode ser repetido.
- **E-mail repetido.** Reabrir um `send_mail` que parou por efeito incerto reenvia o e-mail. Se o primeiro tinha saído, o cliente recebe dois, com o mesmo `Message-ID`. É o risco que a pessoa assume ([ADR 0011](adr/0011-uncertain-effect-per-node-type.md)).
- **Mesma chave de idempotência.** A série nova manda a mesma chave (`run_id:node_id`). É de propósito: no efeito incerto, o destino que reconhece a chave descarta a repetição, e é isso que torna o redrive seguro nesse caso. O efeito colateral é que um destino que guarda a resposta de erro por chave devolveria a falha antiga para a série nova; nesse destino, o redrive não resolve sem trocar a chave, e trocar a chave fica fora do redrive.
- **Um único nó esperado (M5).** O `Reopen` e a leitura pela série assumem um único `Current` e no máximo um job `dead` por run. Os ramos paralelos (M5) quebram as duas coisas e precisam rever o redrive.

### Fora do redrive

Redrive em lote, reabrir de outro passo que não o que falhou e o endpoint HTTP ficam para quando alguém precisar; o botão do admin chega com a visão de execuções.

## Ramos paralelos e join

**O problema é de concorrência, não de backtracking.** O grafo é um DAG (validado na publicação). Dois workers terminam os dois ramos no mesmo milissegundo: cada um lê "1 de 2" e ninguém segue, ou os dois leem "2 de 2" e o passo seguinte roda duas vezes.

**A solução é um contador atômico no banco:**

```sql
UPDATE engine.join_state
SET arrived = arrived + 1
WHERE run_id = $1 AND node_id = $2
RETURNING arrived, expected;
-- só quem receber arrived = expected segue para o próximo nó
```

O `UPDATE` trava a linha e reavalia a expressão com o valor mais recente, então o `arrived + 1` **dentro do SQL** é seguro em READ COMMITTED. O mesmo cálculo feito no Go (ler, somar, gravar) perderia atualizações.

**Dead path elimination:** se uma `Condition` desliga um ramo, o ramo descartado precisa avisar o join que foi pulado. Sem isso, o join espera para sempre. O passo pulado fica `skipped`, e o sistema de tipos trata suas saídas como opcionais depois do join.

## Loops entre workflows

Exemplo: o workflow A cria uma entidade quando um status muda; o workflow B muda o status quando uma entidade é criada.

- Detectar ciclos no grafo não pega o caso, porque o loop passa pelos dados, entre dois grafos.
- Filtrar eventos do próprio workflow também não pega: nenhum dos dois dispara a si mesmo.
- **A solução:** todo evento gerado por uma ação carrega a causalidade (`gowtfroot`, `gowtfdepth`), e a cadeia é interrompida acima de uma profundidade máxima.
- Um rate limit por workspace serve como rede de segurança adicional, não como solução.

## Ordem dos eventos

Dois updates seguidos na mesma entidade (`STARTED` e depois `DONE`) podem ser processados fora de ordem. Um gatilho "mudou de STARTED para DONE" funciona corretamente se **cada evento carregar `previous` e `current`**, capturados no momento da escrita (na outbox). Ler o estado atual no banco ao processar daria o resultado errado.

## Desligamento gracioso (*In the Fade*)

```
SIGTERM
  ├─ 1. para de pegar jobs novos (imediato)
  ├─ 2. libera um job pego que não chegou a começar (só na corrida entre o claim e o sinal)
  ├─ 3. deixa os jobs em andamento terminarem, COM os heartbeats rodando (prazo de graça)
  ├─ 4a. todos terminaram → commit normal → sai
  └─ 4b. o prazo acabou → cancela os nós restantes → libera os leases → sai
```

**O sinal e o cancelamento do processamento são contextos diferentes:**

| Contexto | Cancelado quando | Usado por |
|---|---|---|
| `sigCtx` | Chega o SIGTERM | O laço de claim |
| `procCtx` | Acaba o prazo de graça | Os nós e os heartbeats |
| contexto de limpeza | Só por timeout curto | Liberar o lease depois de uma parada forçada |

```go
func main() {
	sigCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	// ... monta pool, store e worker
	if err := worker.Run(sigCtx); err != nil {
		slog.Error("worker stopped with error", "err", err)
		os.Exit(1)
	}
}

func (w *Worker) Run(sigCtx context.Context) error {
	// processamento: ignora o sinal, só é cancelado no fim do prazo de graça
	procCtx, hardStop := context.WithCancel(context.WithoutCancel(sigCtx))
	defer hardStop()

	slots := make(chan struct{}, w.concurrency) // uma vaga por goroutine
	var wg sync.WaitGroup

	for sigCtx.Err() == nil {
		free := w.concurrency - len(slots)
		jobs, err := w.store.Claim(sigCtx, min(w.batchSize, free))
		if err != nil || len(jobs) == 0 {
			w.waitForWork(sigCtx) // ticker (NOTIFY no M5) ou uma vaga liberada; acorda com o sinal
			continue
		}
		for _, job := range jobs {
			slots <- struct{}{} // nunca bloqueia: o lote cabe nas vagas
			wg.Add(1)
			go func() {
				defer func() { <-slots; wg.Done() }()
				w.handle(procCtx, job)
			}()
		}
	}

	slog.Info("shutdown: draining in-flight jobs", "grace", w.grace)
	drained := make(chan struct{})
	go func() { wg.Wait(); close(drained) }()

	select {
	case <-drained:
		slog.Info("shutdown: all jobs finished")
	case <-time.After(w.grace):
		slog.Warn("shutdown: grace period expired, interrupting jobs")
		hardStop()
		<-drained
	}
	return nil
}
```

- Uma goroutine só faz o claim e entrega cada job a uma vaga livre. Nenhum job pego fica parado esperando: todos começam na hora, com heartbeat.
- **O claim roda com o `procCtx`, e o sinal é conferido depois.** Se o sinal cancelasse a query no meio, o `UPDATE` poderia ser confirmado sem as linhas chegarem ao worker, e esses jobs ficariam presos até o lease vencer. Assim, todo job pego chega ao worker: ou começa, ou é devolvido.
- **Qualquer falha depois da parada forçada devolve o job**, não só o nó interrompido: um commit cancelado no meio também libera o lease, com o contexto de limpeza.
- O prazo de graça do worker é o `SHUTDOWN_TIMEOUT`, o mesmo da API (25s por padrão).
- Se o `Claim` voltar com jobs depois que o sinal chegou (a corrida entre o claim e o SIGTERM), eles são liberados na hora em vez de começar.

Na parada forçada, o `handle` libera o lease com um contexto que não foi cancelado:

```go
if errors.Is(runErr, context.Canceled) && procCtx.Err() != nil {
	cleanup, done := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer done()
	return w.store.Release(cleanup, job, 0)
}
```

```sql
-- Release: devolve o job; não é tentativa nem crash, e o released entra no desconto do limite de crashes
UPDATE engine.jobs
SET status = 'pending', locked_until = NULL,
    run_at = greatest(run_at, now() + $4 * interval '1 millisecond'),
    released = released + 1
WHERE id = $1 AND workspace_id = $2 AND lease_token = $3 AND status = 'running';
```

Detalhes práticos:
- **Kubernetes:** o `terminationGracePeriodSeconds` padrão é 30s. Configure o prazo de graça do worker abaixo disso (25s).
- **Nós longos:** ou o timeout dos nós fica abaixo do prazo de graça, ou a interrupção é aceita e o retry com idempotência resolve.
- **API:** `http.Server.Shutdown(ctx)` para de aceitar conexões e espera as requisições em andamento.

**A conclusão mais importante:** se o processo levar `SIGKILL`, nada disso roda e mesmo assim nada se perde. Se o graceful shutdown for necessário para a correção, o design tem um problema.

## Performance

**O padrão de carga:** por passo, uma ou duas leituras (baratas, por índice; a versão compilada vem do cache) contra três ou quatro escritas. A engine é dominada por escritas. O lado da interface (histórico, dashboards) é dominado por leituras.

**A métrica que importa é commits por passo**, não comandos. O custo dominante é o `fsync` do WAL no commit.

**O que NÃO fazer:**
- **Write-behind** (gravar no cache e depois no banco): perde passos num crash, duplica efeitos colaterais e quebra a atomicidade entre resultado e próximo job. É o antipadrão *dual write*.
- **`synchronous_commit = off`** para o estado das execuções: mesmo problema, pelo outro lado.

**O que fazer:**

| Otimização | Ganho |
|---|---|
| **Executar em sequência os nós compute** (`condition` e, quando chegarem, `set` e `transform`) no mesmo worker e na mesma transação. Só efeitos colaterais e esperas viram fronteiras de job | O maior ganho: corta a maior parte das idas ao banco, sem perder garantias |
| Cache em memória das versões compiladas e dos schemas (imutáveis, sem invalidação) | Tira do banco a leitura mais pesada |
| Claim em lote (`LIMIT 10 ... SKIP LOCKED`) | Menos idas ao banco |
| `LISTEN/NOTIFY` para acordar os workers | Menos latência e menos polling |
| `pgxpool`, prepared statements (sqlc), índice parcial na fila | O básico bem feito |
| Autovacuum ajustado na tabela de jobs | O inchaço da fila é o custo real de uma fila no Postgres |
| (Depois) Particionar `step_executions` por data e arquivar | Controle de crescimento |
| (Depois) Réplica de leitura para o `history` | Separa a carga de leitura da interface |

**Meça antes de otimizar:** `go test -bench` e `pg_stat_statements`. O gargalo provável é o trabalho externo dos nós (uma chamada HTTP de centenas de milissegundos), não o Postgres.
