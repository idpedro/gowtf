# Milestones

> Pequeno e bem acabado vale mais que grande e pela metade. Cada milestone termina com testes, documentação e algo demonstrável.

## Épicos

| Épico | Escopo |
|---|---|
| **No One Knows** · Event schema registry | Tipos de evento, schemas versionados, ingestão CloudEvents |
| **Go With the Flow** · Engine | Núcleo puro, execuções, contexto, commit |
| **Little Sister** · Nodes | Registro de nós, condições, compilador e tipos |
| **First It Giveth** · Queue & workers | Fila com `SKIP LOCKED`, leases, heartbeat, fencing |
| **...Like Clockwork** · Wait & scheduling | Esperas e agendamento |
| **Sick, Sick, Sick** · Retries & dead letter | Classificação de erros, backoff, quarentena |
| **The Way You Used to Do** · Versioning | Versões imutáveis de workflow e de schema |
| **Make It wit Chu** · SDK & ingest | SDK em Go e endpoint de ingestão |
| **The Lost Art of Keeping a Secret** · Auth | API keys, HMAC em webhooks |
| **In the Fade** · Graceful shutdown | Drenagem e liberação de leases |

No board e nas issues, sempre o nome descritivo junto do nome da música.

---

## M0 · Fundação

**Status:** concluído em 2026-12-03.

**Entregas**
- Repositório com o layout de [02 · Arquitetura](02-architecture.md), `go.mod`, Makefile ou Taskfile.
- CI: `go vet`, golangci-lint com **depguard** (regras de dependência entre módulos) e **forbidigo** (o núcleo não chama `time.Now`), `go test -race`.
- `docker compose` com Postgres e Mailpit.
- Documentação desta pasta revisada e os primeiros ADRs aceitos.

**Pronto quando:** o CI roda verde num `hello world` por módulo e uma importação proibida entre módulos quebra o build.

**Ler junto:** *Fundamentos*, características de arquitetura e funções de aptidão.

---

## M1 · Go With the Flow I: núcleo puro

**Entregas**
- Tipos do grafo (`Graph`, `Node`, `Edge`), `RunState`, `StepResult`, `Command`.
- `Advance(graph, run, input, now) → (run, commands)`, com o "agora" como parâmetro.
- Grafos lineares, condições com dois ramos, fim.
- Testes de tabela cobrindo os caminhos.

**Pronto quando:** dado um JSON de grafo e um payload fictício, um teste percorre a execução inteira só chamando `Advance`, sem banco.

**Status:** concluído em 2026-12-04. O kernel virou um microkernel: conhece só o `Kind` dos nós e recebe as condições como `Predicate` registrados ([04 · Engine](04-engine.md#o-kernel-como-microkernel-m1-m2)).

**Por que primeiro:** é onde se aprende Go num terreno controlado, sem infraestrutura.

---

## M2 · Little Sister I: registro de nós e compilação básica

**Entregas**
- Registro em tempo de compilação, `Spec` + `Executor`.
- Nós `condition` (AST), `set`, `end`.
- Compilador: validação do grafo (DAG, um gatilho, nós alcançáveis, ramos ligados) e parse das configs.

**Herdado do M1**
- A condição sai de `engine/internal/kernel/condition` para o módulo `nodes`, e o engine liga o registro de nós ao `kernel.Predicate`.
- A config de cada nó é decodificada uma vez, no `ParseConfig` da publicação; hoje a condição faz `json.Unmarshal` a cada checagem.
- A regra de pureza do lint (forbidigo, depguard) passa a cobrir os pacotes dos nós puros, não só `kernel/`.
- O compilador preenche o `Kind` de cada nó a partir da `Spec`.

**Pronto quando:** um grafo inválido falha na compilação com erros apontando o nó.

**Status:** concluído em 2026-12-04.
- `nodes` tem a `Spec`, os executores por `Kind` (`Predicate`, `Executor`) e o registro; os nós `trigger`, `condition` (AST com `and`/`or` e nove operadores) e `end` são subpacotes ([05 · Nós](05-nodes-and-type-system.md)).
- O kind `pure` virou `compute` (ao lado de `effect`), no `nodes` e no kernel. O kernel ganhou o `Node.Parsed`; o `engine/internal/plugins` liga o registro ao kernel e decodifica a config uma vez por grafo ([04 · Engine](04-engine.md#o-kernel-como-microkernel-m1-m2)).
- O compilador (`workflows/internal/compiler`) junta todos os problemas e aponta o nó de cada um ([05 · Compilação](05-nodes-and-type-system.md#compilação-do-grafo-m2)).
- O lint de pureza cobre `internal/modules/nodes/**`, com sondas no `verify-boundaries.sh`.

**Saiu do M2:** o nó `set`. Sem as expressões `{{ }}`, a config dele seria provisória e nenhum passo a aproveitaria; ele entra junto com as expressões.

**Fica para o M3:** montar o registro no `internal/app` e passá-lo ao engine e ao `workflows`, quando o worker e a publicação existirem; e o tipo público da versão compilada (`workflows.CompiledVersion`), que o engine converte em `kernel.Graph`.

**Ler junto:** *Fundamentos*, capítulo de microkernel.

---

## M3 · First It Giveth + In the Fade: persistência, fila e workers

**Entregas**
- Schema SQL (`runs`, `step_executions`, `jobs`) com goose e sqlc, todas com `workspace_id`.
- Claim com `SKIP LOCKED` em lote do tamanho das vagas livres, lease, heartbeat e fencing token.
- Commit atômico (resultado + próximo job).
- Pool de workers com `errgroup` ou `WaitGroup`.
- Execução em sequência dos nós compute na mesma transação.
- Desligamento gracioso com os três contextos e liberação de leases.

**Decisões (2026-12-04)**
- **A versão vem do `workflows`:** tabela mínima de versões imutáveis (id, `workspace_id`, grafo compilado, data), com `Publish` e `Version` na facade. O tipo da fronteira é o `workflows.CompiledVersion`, que o engine converte em `kernel.Graph` e guarda em cache. O rascunho e os gatilhos chegam no M6.
- **Uma execução começa por uma função interna do engine**, que grava a run e o job de início na mesma transação. Sem endpoint: até o despachante do M6, quem chama são os testes.
- **O caminho dos effects é real; o effect é de teste.** O worker executa nós effect pelo `nodes.Executor`; os testes registram um effect falso que bloqueia, para exercitar heartbeat, fencing e drenagem. O M4 só pluga `http` e `send_mail`.
- **Lease perdido não é tentativa, e nenhum job pego fica parado** ([ADR 0006](adr/0006-leases-and-fencing.md)). O `attempt` chega com os retries no M4. Até lá, falha de effect falha a execução, e um job que derruba o worker volta à fila a cada lease vencido.
- **O `join_state` foi para o M5**, que é quem o usa.
- **O claim pega jobs de qualquer workspace**, como em todas as engines comparadas; a exceção está em [Módulos](conventions/modules.md#workspace-e-quem-está-chamando).
- O `LISTEN/NOTIFY` continua no M5; até lá, polling com ticker.

**Pronto quando:** o teste de fencing (dois workers, lease forçado a expirar) passa, e um SIGTERM drena sem perder jobs. Fecha com o ADR 0006 aceito.

**Status:** concluído em 2026-12-04. Planejado e acompanhado em quatro tickets no Linear (projeto gowtf, milestone M3).
- `workflows.versions` guarda versões imutáveis; a facade tem `Publish` e `Version`, sempre por workspace. O sqlc ficou configurado por módulo, com `sqlc diff` no lint ([Módulos](conventions/modules.md#persistência)).
- `engine.runs`, `step_executions` e `jobs`; a run começa com o job de início na mesma transação. O worker carrega a versão pela facade, prepara o grafo uma vez e o guarda em cache; versão que não roda falha a run ([04 · Engine](04-engine.md#workers)).
- Claim de `min(lote, vagas livres)` com `SKIP LOCKED`; commit do passo, do estado da run e do próximo job numa transação, com o `lease_token` no `WHERE`. Effects rodam pelo `nodes.Executor` fora de transação, com heartbeat; o teste com dois workers e o lease vencido prova que o worker pausado recebe `ErrLeaseLost` e não grava nada.
- Desligamento com os três contextos: o sinal para o claim, os passos terminam dentro do `SHUTDOWN_TIMEOUT`, e no fim do prazo os jobs voltam a `pending` sem contar tentativa. `WORKER_BATCH_SIZE` entrou no `platform/config`.

**Fica para o M4:** a chave de idempotência (`run_id:node_id`) e o `input` chegarem ao `Executor`, que hoje recebe só a config; o `attempt` e o limite pelo `lease_token` contra o job que derruba o worker a cada execução.

**Ler junto:** DDIA, "Transações" e "Os problemas dos sistemas distribuídos".

---

## M4 · Sick, Sick, Sick: efeitos colaterais

**Entregas**
- Nós `http` e `send_mail` (contra o Mailpit).
- Chaves de idempotência, registro das tentativas (`step_attempts`) e a regra de cada tipo de nó para o efeito incerto.
- Classificação de erros, backoff exponencial com jitter, limite de tentativas, dead letter e o redrive (`gowtf redrive`), que reabre uma execução da dead letter do passo que falhou.

**Pronto quando:** um `kill -9` no meio de um `send_mail` não gera e-mail duplicado no Mailpit (ou, quando o risco é aceito, isso está documentado).

**Status:** concluído em 2026-12-05. Planejado e acompanhado em cinco tickets no Linear (projeto gowtf, milestone M4). Fecha com o [ADR 0011](adr/0011-uncertain-effect-per-node-type.md) aceito.
- Retries: todo erro de effect é passageiro, a menos que o executor o marque com `nodes.Permanent` (definitivo) ou `nodes.Uncertain` (o efeito pode ter acontecido; segue a regra do nó para o efeito incerto); backoff exponencial com *full jitter* (base 1s, teto 5 min, 5 tentativas) e dead letter como status do job ([04 · Engine](04-engine.md#retries-sick-sick-sick)).
- Tentativas: cada uma é uma linha em `engine.step_attempts`, registrada antes do executor e fechada na transação do desfecho. A tentativa aberta de um claim anterior vira `uncertain`, e a `Spec` de todo effect declara o que fazer com ela (`nodes.Resend` ou `nodes.Fail`). O job que derruba o worker vai para a dead letter depois de `CrashLimit` claims sem resultado ([04 · Engine](04-engine.md#tentativas-e-efeito-incerto)).
- Nó `http`: `Idempotency-Key` em toda chamada, `Resend`, classificação de 4xx e 5xx, resposta até 1 MiB e proteção contra SSRF ligada por padrão ([05 · Nós](05-nodes-and-type-system.md#tipos-de-nó-do-m4)).
- Redrive: `gowtf redrive --workspace <ws> <run-id>` reabre uma execução da dead letter do passo que falhou, com uma série nova de tentativas no mesmo job ([04 · Engine](04-engine.md#redrive-reabrir-uma-execução-que-desistiu)).
- Nó `send_mail`: SMTP pelo `net/smtp` para `NODES_SMTP_ADDR` (o Mailpit em dev), `Fail`, `Message-ID` derivado da chave de idempotência, 5xx definitivo e 4xx passageiro, e o erro depois do ponto final do `DATA` tratado como entrega incerta (`nodes.Uncertain`), que vai para a dead letter como o worker que morre e pode ser reaberta pelo redrive. A prova roda contra o Mailpit: o worker que morre depois de enviar não gera um segundo e-mail, e o redrive reenvia com o mesmo `Message-ID` ([05 · Nós](05-nodes-and-type-system.md#tipos-de-nó-do-m4)). O CI sobe o Mailpit; os testes que dependem dele pulam sem `MAILPIT_URL` na máquina de quem desenvolve e falham no CI.

**Fica para depois:** `AUTH` e `STARTTLS` no `send_mail` antes de produção; configuração de retry por nó; o experimento de latência e queda no SMTP com Toxiproxy (M10); a leitura das tentativas na timeline (HI-1).

---

## M5 · ...Like Clockwork: tempo e paralelismo

**Entregas**
- Nó `wait` (duração e data a partir de expressão).
- Ramos paralelos, `join` com contador atômico (tabela `join_state`) e *dead path elimination*.
- `LISTEN/NOTIFY` para acordar workers.

**Pronto quando:** o teste de join com muitas goroutines passa com `-race` em laço, e uma espera sobrevive a um reinício dos workers.

---

## M6 · No One Knows + The Way You Used to Do: eventos e versões

**Entregas**
- Registro de tipos de evento com JSON Schema, versionamento e classificação de mudanças.
- Endpoint `POST /events` (CloudEvents estruturado e binário), validação, deduplicação, outbox.
- Despachante: outbox → gatilhos publicados (por workspace, tipo e versão).
- Versões imutáveis de workflow; execuções presas à versão.
- Causalidade nos eventos gerados por ações (`gowtfroot`, `gowtfdepth`).

**Pronto quando:** um evento publicado via HTTP dispara uma execução, e um evento repetido não dispara outra.

**Ler junto:** DDIA, "Codificação e evolução" e "Processamento de streams"; *As Partes Difíceis*, contratos.

---

## M7 · Little Sister II: sistema de tipos

**Entregas**
- Conversão de JSON Schema para o modelo de tipos próprio.
- Propagação pelo grafo com dominância (obrigatório contra opcional).
- Checagem das expressões e condições na publicação.
- Artefato compilado com ambiente por nó e lista de dependências.
- Endpoint de autocomplete; carregamento seletivo no runtime.

**Pronto quando:** uma referência a um passo de ramo condicional, usada depois do join sem tratamento, falha na publicação.

---

## M8 · Make It wit Chu + The Lost Art of Keeping a Secret: SDK e auth

**Entregas**
- SDK em Go (`Publish` com retry e `id` estável).
- `identity`: workspaces, membros, API keys por ambiente ([ADR 0010](adr/0010-identity-module.md)). As tabelas de `events`, `workflows` e `engine` já nascem com `workspace_id` desde o M3.
- HMAC em webhooks.
- Login do admin (e-mail e senha com cookie, ou magic link): decidir aqui, junto com o `identity`.

**Pronto quando:** um programa de exemplo usando só o SDK publica eventos e dispara workflows.

---

## M9 · Editor e histórico (com tempo limitado)

**Entregas**
- Editor em React Flow com autocomplete vindo do artefato compilado.
- Timeline de execuções: entrada, saída, erro, tentativas e duração por passo.
- API REST com *sideloading* por `include` fechado.
- O módulo `history`: facade do engine ou projeção da outbox. Decidir com ADR no começo do milestone.

**Pronto quando:** é possível montar, publicar e acompanhar um workflow sem tocar na API diretamente.

**Limite de tempo:** a engine e o histórico vendem o projeto. O editor não pode consumir o cronograma.

---

## M10 · Prova

**Entregas**
- Suíte de caos com verificador de invariantes ([07 · Confiabilidade e caos](07-reliability-and-chaos.md)).
- Relatório de game day e, se um bug aparecer, um postmortem.
- Benchmarks publicados (passos por segundo, overhead p99 entre passos, commits por passo).
- Análise de trade-offs no formato do *As Partes Difíceis* para uma decisão difícil.
- README final e demo gravada.

**Ler junto:** *Chaos Engineering*.

---

## Depois do MVP

- Nós de compensação (sagas orquestradas).
- Expressões em CEL.
- Inferência de schema a partir de exemplo.
- SDK em TypeScript e codegen de tipos no cliente.
- Webhooks de terceiros com dead letter completa.
- Migração explícita de execuções entre versões.
- Plug-ins de terceiros como processos separados (`hashicorp/go-plugin`).
- Particionamento de `step_executions` e arquivamento.
