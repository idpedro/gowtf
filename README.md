# gowtf

> **gowtf** — *go with the flow.* A typed, event-driven workflow engine in Go.

O nome vem de "Go With the Flow", do Queens of the Stone Age: **Go** é a linguagem e **with the flow** é o workflow. Os épicos do projeto também levam nomes de músicas da banda.

## O que é

O gowtf é uma engine de workflow orientada a eventos, em que **o contrato do evento é o centro de tudo**:

1. Um produto registra os **tipos de evento** que emite, cada um com um **schema** (JSON Schema) versionado.
2. O produto publica eventos pelo **SDK** ou por **webhook**, no envelope **CloudEvents**.
3. A engine valida cada evento contra o schema registrado, e cada tipo de evento vira um **gatilho** disponível no editor.
4. Os **workflows**, montados num editor visual, reagem aos eventos e executam passos (condições, esperas, chamadas HTTP, e-mails...) com **execução durável**. Nada se perde se um processo cair.

O mesmo schema alimenta a validação na entrada, o autocomplete no editor e a checagem de tipos do workflow inteiro na publicação.

## Status

**M0 · Fundação** concluído: layout do monólito modular, fronteiras verificadas no CI, Postgres com um schema por módulo e o admin conversando com a API. **M1 · Núcleo puro** concluído: `Kernel.Advance` decide o próximo passo sem banco, rede nem relógio, com predicados registrados para as condições. **M2 · Registro de nós e compilação** concluído: tipos de nó como plug-ins (`trigger`, `condition` com AST, `end`) e um compilador que valida o grafo e aponta o nó de cada erro. Próximo: **M3**, persistência, fila e workers. Plano completo em [08 · Milestones](docs/08-milestones.md).

## Rodar

Requisitos: Go 1.27, Node 24, pnpm e Docker. As ferramentas de desenvolvimento (task, golangci-lint, goose, sqlc) são `go tool` com versão travada em `tools/go.mod`, então nada é instalado globalmente.

```bash
alias task='go tool -modfile=tools/go.mod task'

task setup     # cria o .env e instala o admin
task dev       # Postgres + Mailpit, migrations, API (:8080), worker e admin (:3000)
task check     # o que o CI roda: lint, testes, arch:verify, build e o admin
```

`task --list` mostra o resto. Convenções para quem vai mexer no código: [AGENTS.md](AGENTS.md).

## Documentação

| Documento | Conteúdo |
|---|---|
| [01 · PRD](docs/01-prd.md) | Problema, visão, público, requisitos, escopo, métricas e riscos |
| [02 · Arquitetura](docs/02-architecture.md) | Monólito modular, módulos, dependências, papéis de deploy e layout em Go |
| [03 · Eventos e schemas](docs/03-events-and-schemas.md) | *No One Knows*: CloudEvents, registro de schemas, versionamento e ingestão |
| [04 · Engine](docs/04-engine.md) | *Go With the Flow*: contexto da execução, workers, leases, fencing, retries, join e shutdown |
| [05 · Nós e sistema de tipos](docs/05-nodes-and-type-system.md) | *Little Sister*: registro de nós, condições, expressões e propagação de schema |
| [06 · Concorrência no Postgres](docs/06-postgres-concurrency.md) | `SKIP LOCKED`, níveis de isolamento, *lost update*, *write skew* |
| [07 · Confiabilidade e caos](docs/07-reliability-and-chaos.md) | Garantias, invariantes, experimentos de caos e game days |
| [08 · Milestones](docs/08-milestones.md) | Épicos, milestones, entregas e critérios de pronto |
| [09 · Guia de leitura](docs/09-reading-guide.md) | Como aplicar cada livro no projeto, com foco na evolução para staff |
| [10 · Notas de aprendizado](docs/10-learning-notes.md) | Armadilhas e conceitos que valem revisão |
| [Glossário](docs/glossary.md) | Termos usados na documentação |
| [Convenções](docs/conventions/) | Como o código é organizado: módulos, ambiente, admin |
| [ADRs](docs/adr/) | Registro das decisões de arquitetura |

## Épicos

| Épico | Música | Escopo |
|---|---|---|
| **No One Knows** · Event schema registry | *No One Knows* | Ninguém sabe o formato do payload em tempo de compilação |
| **Go With the Flow** · Engine | *Go With the Flow* | O coração do projeto |
| **Little Sister** · Nodes | *Little Sister* | As peças pequenas que vivem dentro do fluxo |
| **First It Giveth** · Queue & workers | *First It Giveth* | A fila entrega o job e, se o lease expira, tira de volta |
| **...Like Clockwork** · Wait & scheduling | *...Like Clockwork* | Timers e `run_at` |
| **Sick, Sick, Sick** · Retries & dead letter | *Sick, Sick, Sick* | Jobs doentes, backoff e quarentena |
| **The Way You Used to Do** · Versioning | *The Way You Used to Do* | Execuções seguem a versão em que começaram |
| **Make It wit Chu** · SDK & ingest | *Make It wit Chu* | O cliente constrói junto com a engine |
| **The Lost Art of Keeping a Secret** · Auth | *The Lost Art of Keeping a Secret* | API keys e assinatura de webhooks |
| **In the Fade** · Graceful shutdown | *In the Fade* | Workers terminam o que estão fazendo antes de sair |

## Stack

- **Go** (biblioteca padrão para HTTP, `log/slog`, `context`)
- **PostgreSQL** com **pgx/v5** e **sqlc**, migrations com **goose**
- Fila própria no Postgres com `FOR UPDATE SKIP LOCKED`
- **santhosh-tekuri/jsonschema** para validação, **cloudevents/sdk-go** para o envelope
- **TanStack Start + React + Tailwind v4 + Vite** no admin, com **React Flow** no editor (com tempo limitado: a engine é a estrela)
- **Mailpit** e **Toxiproxy** no ambiente local e nos experimentos de caos
