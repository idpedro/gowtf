# Módulos

Como um módulo de negócio é construído. O porquê de cada regra está em [02 · Arquitetura](../02-architecture.md) e nos ADRs 0001, 0003 e 0007. A estrutura é a mesma ideia de módulos do Volta, traduzida para Go.

## Anatomia

```
internal/modules/engine/
├── module.go              # Schema, Migrations(), Deps, New(), Health(), Routes()
├── engine.go              # Facade e os tipos que cruzam a fronteira, quando outro módulo precisar
├── migrations/            # goose; tudo roda dentro do schema "engine"
├── queries/               # *.sql de entrada do sqlc
└── internal/              # privado: o compilador barra import de outro módulo
    ├── run/               # um agregado = um pacote
    │   ├── run.go         # tipos do agregado
    │   ├── repository.go  # única camada que fala SQL (usa store/)
    │   ├── service.go     # regras e transações
    │   ├── handler.go     # HTTP: decodifica, chama o service, codifica
    │   └── service_test.go
    ├── kernel/            # núcleo puro (só no engine)
    └── store/             # gerado pelo sqlc; não editar
```

- **Um agregado, um pacote**, com o nome do conceito (`run`, `eventtype`, `draft`). Nada de pacotes por camada (`services/`, `repositories/`, `models/`, `utils/`).
- **Profundidade:** `internal/<agregado>/<arquivo>.go`. Subpacote dentro de agregado só quando ele passar de ~15 arquivos, e aí vale reavaliar se não são dois agregados.
- **Testes** ficam ao lado do código (`_test.go`), que é a convenção do Go. Teste de unidade usa `package x`; teste que exercita só a API pública usa `package x_test`.

## A API pública do módulo

O pacote raiz é tudo que outro módulo enxerga. Ele tem duas partes com donos diferentes:

- `module.go` é para o `internal/app`: construir, montar rotas, migrar, checar saúde.
- A `Facade` é para os outros módulos. Ela só nasce quando o primeiro consumidor precisa de algo; módulo sem consumidor não tem facade.

- `Facade` só delega para services e devolve tipos declarados no pacote raiz. Ela não guarda pool nem faz SQL, e não devolve linha de tabela nem tipo do `store`.
- Quem consome declara a **própria interface pequena** com só os métodos que usa, e a `Facade` do outro módulo a satisfaz:

  ```go
  // internal/modules/engine/internal/run/service.go
  type versionLoader interface {
      Load(ctx context.Context, id string) (workflows.CompiledVersion, error)
  }
  ```

  Isso mantém o teste do consumidor sem dependência do outro módulo: um fake de três linhas basta.
- `module.go` expõe `Schema`, `Migrations()`, `Deps`, `New(Deps) *Module`, `Health(ctx)`, `Routes(*http.ServeMux)` e, quando existir, `Facade()`. O `internal/app` é o único que chama `New` (e o construtor de [operações de operador](#operações-de-operador), quando o módulo tiver).

## Operações de operador

Uma operação que uma pessoa pede pelo CLI (como o `gowtf redrive`) mora num tipo próprio no pacote raiz do módulo, com o construtor dele: `engine.Operator`, `engine.NewOperator(engine.OperatorDeps{DB, Logger})`. As `Deps` dele têm só o que as operações usam, e o tipo só tem os métodos de operador. O `internal/app` constrói o operador num comando próprio (`internal/app/<comando>.go`), que valida os argumentos antes de ler o ambiente.

- **Por que não o `Module`:** o `Module` é o runtime completo (workers, rotas), e a construção dele exige as facades de que o runtime precisa (o `engine` precisa de `Nodes` e `Versions`). Montá-lo pela metade para um comando deixaria `RunWorkers` à mão com dependências nulas; abrir todos os pools e facades só para uma transação é custo sem uso. Com um tipo separado, o uso errado não compila.
- **Pool de uma conexão:** um comando que faz uma transação e termina abre o pool do módulo com `MaxConns: 1`, em vez do `DB_MAX_CONNS_PER_MODULE`. Um comando que fizer trabalho concorrente ou em lote abre o que precisar.
- Quando uma tela do admin chamar a mesma operação, a rota do módulo usa o mesmo tipo, construído com o pool do módulo; a regra continua num lugar só.

## Dependências entre módulos

```
nodes  <-  workflows  ->  events
  ^            ^            ^
  +---------  engine  ------+
                ^
             history

identity: fora do grafo (ADR 0010)
```

- Seta nova entre módulos exige ADR e uma regra nova no `depguard` (`.golangci.yml`).
- Se um módulo precisa avisar um módulo "acima" dele, a mensagem vai por evento na outbox, nunca por import.
- A ordem de `New` no `internal/app/app.go` segue o grafo: um módulo é construído depois das facades que ele recebe.

## Persistência

- **Um schema por módulo.** O pool do módulo já abre com `search_path` no próprio schema, então SQL sem prefixo cai no lugar certo.
- **Nunca** faça query, join ou foreign key em tabela de outro schema. Referência a outro módulo é um ID simples. Dado de outro módulo chega pela facade dele ou no payload de um evento.
- **Migrations:** `task db:new MODULE=engine NAME=create_runs`. A tabela de versão do goose fica no schema do módulo (`engine.goose_db_version`), então cada módulo versiona sozinho.
- **sqlc:** cada módulo com SQL tem uma entrada no `sqlc.yaml` da raiz, com as `migrations/` como schema, as `queries/` como entrada e o código gerado em `internal/store`. `task db:generate` gera; o `task lint` roda `sqlc diff`, então código gerado desatualizado quebra o CI. `uuid` vira `string` e `timestamptz` vira `time.Time`, para que tipos do `pgtype` não vazem do repositório.
- **Toda query nova tem um índice que a atenda.** Cada `WHERE`, `JOIN` ou subquery correlacionada nova sai do lugar com o índice que ela usa, criado na mesma migration, e o PR mostra o `EXPLAIN (ANALYZE, BUFFERS)` contra um schema descartável com dados semeados em volume (centenas de milhares de linhas). Leitura da tabela inteira só passa com o motivo escrito no PR. Quando o desenho garante uma linha por chave, o índice é `UNIQUE` e leva o nome da regra (`jobs_one_per_node`). Motivo: no PED-19 a subquery do redrive lia `jobs` inteira a cada passo (123 ms com 400 mil jobs, 0,2 ms com o índice), e nem o implementador nem a revisão olharam o plano.
- **Transações** pertencem ao service. Repositórios aceitam um executor (`pgx.Tx` ou o pool) para participar dela. Uma transação nunca cruza módulos: cada um tem o próprio pool.
- **Pool:** `DB_MAX_CONNS_PER_MODULE` por módulo. A soma de todos os módulos e processos precisa caber no limite do Postgres.
- **`search_path` é parâmetro de conexão**, então não funciona atrás de um PgBouncer em modo transação. Se um pooler entrar, o caminho é modo sessão ou SQL com o schema explícito.
- **Teste de integração** usa `databasetest.Schema(t, <m>.Migrations())`, que migra um schema descartável com nome aleatório e o apaga no fim. O `go test ./...` roda pacotes em paralelo, e um schema por teste evita que dois pacotes disputem as mesmas tabelas. Sem `DATABASE_URL`, o teste é pulado. Do mesmo jeito, `mailpittest.New(t)` dá o Mailpit de dev e pula sem `MAILPIT_URL` (no CI, falha); o teste busca as mensagens pelo `Message-ID` da própria execução e nunca apaga a caixa, porque os pacotes rodam em paralelo. `Arrived` volta assim que chegam as mensagens esperadas; quem afirma que não houve outro envio usa `Exactly`, que depois disso observa a contagem por 1s, senão uma duplicata atrasada passaria.
- **Migração concorrente é segura.** O `database.Migrate` segura um advisory lock por schema durante a criação do schema e o goose, então duas réplicas rodando `migrate` ao mesmo tempo se enfileiram. Por isso o pool de migração precisa de 2 conexões: uma segura o lock.

## Workspace e quem está chamando

- Ninguém importa o `identity`. Quem chama e de qual workspace vem de `auth.FromContext(ctx)`, preenchido pelo `auth.Require` nas rotas. O `Authenticator` devolve um erro que embrulha `auth.ErrUnauthenticated` para credencial ruim (vira 401); qualquer outro erro é falha de infraestrutura e vira 500.
- Tabela que pertence a um workspace tem `workspace_id` (ID simples, sem foreign key), e o repositório recebe o `workspaceID` em **todo** método e filtra por ele. Não existe método de repositório que liste "tudo".
- Teste de integração de repositório sempre grava dados de dois workspaces e confere que um não enxerga o outro.
- **Exceção: o claim da fila do engine.** O worker pega o próximo job de qualquer workspace, porque a fila é uma só e escolher o workspace antes seria uma consulta a mais por claim (todas as engines comparadas no [ADR 0006](../adr/0006-leases-and-fencing.md) fazem assim). O job carrega o `workspace_id`, e daí em diante toda leitura e escrita da execução filtra por ele. Justiça entre workspaces, quando vier, é uma regra no claim, não um filtro por chamador.

## O núcleo puro (`engine/internal/kernel`)

`Advance(graph, run, input, now) -> (run, []Command)`. Sem banco, rede, sistema de arquivos, aleatoriedade ou relógio. O "agora" entra como parâmetro e os efeitos saem como comandos. O lint barra I/O, log, outros módulos e o `time.Now`: o kernel tem os próprios tipos, e o engine converte os dados dos módulos para eles; se você precisa de algo que ele barra, o lugar é o engine em volta do kernel.

## Nós (`nodes`)

Cada tipo de nó é um subpacote público (`nodes/condition`, `nodes/http`, `nodes/sendmail`) com `Spec` e executor, registrado explicitamente no `internal/app`, nunca em `init()` (ADR 0007). `nodes` é folha: não importa nenhum módulo, nem o kernel; o engine adapta o registro ao kernel em `engine/internal/plugins`.

Todo `internal/modules/nodes/**` segue as regras de pureza do kernel (depguard `compute-nodes` e forbidigo), porque os nós compute rodam dentro do `Advance`. Um nó effect entra como exceção explícita nessa regra, para que esquecer a exceção quebre o lint em vez de liberar I/O num nó compute. Hoje são o `http` e o `sendmail`; o `arch:verify` prova que outro pacote de `nodes` com I/O de rede é recusado e que os dois continuam folha. A exceção é só do depguard: o forbidigo continua valendo, então o effect que precisa do relógio o recebe injetado (`sendmail.Options.Now`). O servidor falso de um effect para os testes fica num subpacote `<tipo>test` (`sendmail/sendmailtest`), coberto pela mesma exceção.

## Checklist de um módulo novo

- [ ] `internal/modules/<m>/` com `module.go` e `migrations/` (o `<m>.go` com a facade só nasce quando outro módulo precisar dele)
- [ ] Tabelas com `workspace_id` quando o dado pertence a um workspace
- [ ] `Schema` com o nome do módulo; pool aberto no `internal/app/app.go` e checado no `/readyz`
- [ ] Migrations registradas em `internal/app/migrate.go`
- [ ] Entrada no `sqlc.yaml` quando o módulo tiver queries
- [ ] Regra no `depguard` dizendo o que o módulo **não** pode importar, e uma sonda em `scripts/verify-boundaries.sh`
- [ ] Linha nova no diagrama de dependências deste arquivo e do `02-architecture.md`
- [ ] `task check` verde
