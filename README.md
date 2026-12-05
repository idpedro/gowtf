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

**M0 · Fundação** concluído: layout do monólito modular, fronteiras verificadas no CI, Postgres com um schema por módulo e o admin conversando com a API. **M1 · Núcleo puro** concluído: `Kernel.Advance` decide o próximo passo sem banco, rede nem relógio, com predicados registrados para as condições. **M2 · Registro de nós e compilação** concluído: tipos de nó como plug-ins (`trigger`, `condition` com AST, `end`) e um compilador que valida o grafo e aponta o nó de cada erro. **M3 · Persistência, fila e workers** concluído: execuções no Postgres, claim com `SKIP LOCKED`, lease com heartbeat e fencing token, commit atômico do passo com o próximo job, e desligamento que drena sem perder jobs. **M4 · Efeitos colaterais** concluído: nós `http` e `send_mail`, retries com backoff e dead letter, tentativas registradas com a regra de cada tipo de nó para o efeito incerto, e o redrive; um worker que morre depois de enviar um e-mail não gera um segundo no Mailpit. Próximo: **M5**, tempo e paralelismo. Plano completo em [08 · Milestones](docs/08-milestones.md).

## Rodar

Requisitos: Go 1.27, Node 24, pnpm e Docker. As ferramentas de desenvolvimento (task, golangci-lint, goose, sqlc) rodam com `go tool` e têm a versão travada em `tools/go.mod`, então nada é instalado globalmente. Para não digitar o comando inteiro, crie um alias (vale para a sessão do terminal; ponha no `~/.zshrc` ou `~/.bashrc` para ficar):

```bash
alias task='go tool -modfile=tools/go.mod task'
task             # lista as tasks
```

### Primeira vez

```bash
task setup       # copia .env.example para .env (sem sobrescrever) e instala o admin
task dev         # Postgres + Mailpit, migrations, e então API, worker e admin juntos
```

| Serviço | Endereço |
|---|---|
| API | http://127.0.0.1:8080 (`/healthz`, `/readyz`) |
| Admin | http://127.0.0.1:3000 (chama a API por `/api`) |
| Mailpit | http://127.0.0.1:58025 (web), `127.0.0.1:51025` (SMTP) |
| Postgres | `127.0.0.1:56432`, usuário, senha e banco `gowtf` |

As portas fogem do padrão para rodar ao lado de outros projetos, e só escutam em `127.0.0.1`.

### Peça por peça

```bash
task infra:up            # Postgres e Mailpit, esperando os healthchecks
task migrate             # migrations de todos os módulos (cada um no próprio schema)
task api                 # só a API
task worker              # só o worker
task web                 # só o admin
task infra:down          # para a infra; task infra:down -- -v apaga o banco
```

### Ver a engine funcionando

Até o M6 não há endpoint nem gatilho que inicie uma execução: o worker sobe e espera jobs. O caminho para ver a engine rodar são os testes de integração, que publicam um workflow, iniciam execuções e passam por condição, effect, fencing com dois workers e desligamento:

```bash
task infra:up
task test                                  # tudo, com -race

set -a; . ./.env; set +a                   # fora do task, carregue o .env antes
go test -v ./internal/modules/engine/      # só a engine, mostrando cada teste
```

Os testes que precisam do banco são pulados quando `DATABASE_URL` não está definido. Cada um migra um schema próprio, com nome aleatório, e o apaga no fim. Os do `send_mail` contra o Mailpit precisam também de `MAILPIT_URL` e `NODES_SMTP_ADDR` (estão no `.env.example`), e no CI (com a variável `CI` definida) falham em vez de pular sem elas; cada teste procura só as mensagens com o `Message-ID` da sua execução e não apaga a caixa. Os e-mails ficam em http://127.0.0.1:58025.

### Reabrir uma execução que falhou (redrive)

Uma execução que esgotou as tentativas, parou por efeito incerto ou bateu no limite de crashes fica `failed`, com o job na dead letter. Depois de corrigir a causa, o redrive a continua do passo que falhou, sem repetir os passos que já deram certo:

```bash
go run ./cmd/gowtf redrive --workspace acme <run-id>
```

O comando só precisa do `DATABASE_URL`; o worker que estiver rodando pega o passo. Ele devolve um erro, sem mudar nada, quando a execução não existe no workspace, não falhou, ou falhou por outro motivo (erro definitivo, versão que não roda). Detalhes em [04 · Engine](docs/04-engine.md#redrive-reabrir-uma-execução-que-desistiu).

### Antes de commitar

```bash
task check       # o que o CI roda: lint (com fronteiras e sqlc diff), testes, arch:verify, build e o admin
task fmt         # formata o código Go
task db:new MODULE=engine NAME=create_x    # migration nova num módulo
task db:generate                           # regenera o código do sqlc
```

### Variáveis de ambiente

Um `.env` na raiz alimenta o Docker Compose, o Taskfile e o admin. Pelo `task`, o `.env` é carregado; o binário rodando sozinho (`go run ./cmd/gowtf api`) só enxerga o ambiente do processo. O processo valida tudo na subida e lista todas as variáveis inválidas de uma vez.

| Variável | Padrão | Para que serve |
|---|---|---|
| `DATABASE_URL` | obrigatória | Conexão do Postgres. Cada módulo abre o próprio pool, com `search_path` no seu schema |
| `HTTP_ADDR` | `:8080` | Endereço da API |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn` ou `error` |
| `LOG_FORMAT` | `json` | `json` ou `text` |
| `DB_MAX_CONNS_PER_MODULE` | `4` | Conexões por módulo; a soma de módulos e processos precisa caber no limite do Postgres |
| `WORKER_CONCURRENCY` | `4` | Passos em paralelo por worker |
| `WORKER_BATCH_SIZE` | `10` | Máximo de jobs por claim; o claim nunca pega mais que as vagas livres |
| `SHUTDOWN_TIMEOUT` | `25s` | Prazo para a API e o worker terminarem o que estão fazendo depois de um SIGTERM; abaixo dos 30s do Kubernetes |
| `NODES_HTTP_ALLOW_PRIVATE_NETWORKS` | `false` | `true` deixa o nó `http` chamar loopback, redes privadas e link-local (um serviço em `localhost`). Só para dev: em produção, um workflow alcançaria a rede interna (SSRF) |
| `NODES_SMTP_ADDR` | `127.0.0.1:51025` | Servidor SMTP (`host:porta`) do nó `send_mail`; o padrão é o Mailpit do Compose. Sem autenticação nem TLS por enquanto: em produção, só um relay numa rede confiável |
| `PG_PORT` | `56432` | Porta do Postgres no host (Compose) |
| `MAILPIT_SMTP_PORT` / `MAILPIT_WEB_PORT` | `51025` / `58025` | Portas do Mailpit no host (Compose) |
| `MAILPIT_URL` | sem padrão | Só para os testes: a API do Mailpit, onde os testes do `send_mail` contam as mensagens. Sem ela (ou sem `NODES_SMTP_ADDR`), esses testes são pulados, menos no CI, onde falham |
| `GOWTF_API_URL` | `http://127.0.0.1:8080` | Para onde o admin encaminha `/api` em dev |

O `.env.example` traz os valores de dev (logs em texto e em `debug`, API só em `127.0.0.1`). Como as variáveis são lidas e como criar uma nova: [Ambiente](docs/conventions/environment.md).

Convenções para quem vai mexer no código: [AGENTS.md](AGENTS.md).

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
| [Glossário](docs/glossary.md) | Termos usados na documentação |
| [Convenções](docs/conventions/) | Como o código é organizado e como os cards são escritos: módulos, ambiente, admin, cards |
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
