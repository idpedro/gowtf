# ADR 0006: Transações curtas com lease, heartbeat e fencing token

- **Status:** Aceito
- **Data:** 2026-10-27 (revisto em 2026-12-04, com a comparação com outras engines; aceito em 2026-12-04, com o M3)

## Contexto
Um nó pode demorar (chamadas HTTP) e um worker pode ser pausado ou morrer. Outro worker precisa assumir sem que o primeiro grave um resultado duplicado ao voltar.

## Decisão
Claim, processamento e commit em momentos separados. O claim incrementa um `lease_token` e define `locked_until` com o relógio do banco. Um heartbeat em outra goroutine renova o prazo, conferindo o token. O commit só grava se o token ainda for o atual. Efeitos externos usam chave de idempotência `run_id:node_id`.

- **Lease perdido não é tentativa.** O claim não mexe no contador de tentativas; o `lease_token` já conta os claims. A tentativa só anda quando o passo falha de verdade (M4), e o limite contra o job que derruba o worker a cada execução usa o `lease_token`.
- **Nenhum job pego fica parado.** O claim pega no máximo o número de goroutines livres, e cada job começa na hora, com heartbeat. Um job esperando numa fila local teria o prazo correndo sem renovação.
- **Desligamento:** para de pegar, deixa os passos em andamento terminarem dentro do prazo de graça e, no fim do prazo, cancela e devolve os jobs. Devolver não conta tentativa.

## Como outras engines fazem
Levantado no código de cada projeto em 2026-12-04 (o Camunda pela documentação).

| Engine | Fila e estado | Resultado + próximo passo atômicos | Fencing no resultado | Lease perdido conta tentativa |
|---|---|---|---|---|
| [Temporal](https://github.com/temporalio/temporal/blob/d5554bc2e52067199eea34995df29ba44149aff1/service/history/api/activity_util.go#L57-L79) | Banco próprio + outbox de tarefas na mesma escrita | Sim | Sim: o token da tarefa leva attempt, event id e versão | Vira nova tentativa |
| [Kestra](https://github.com/kestra-io/kestra/blob/a08126a4/core/src/main/java/io/kestra/core/models/executions/Execution.java#L901-L940) | Tabela no Postgres com `SKIP LOCKED` | Sim, sob lock da execução | Não: vale o primeiro resultado terminal; o worker sem heartbeat se derruba | — |
| [Hatchet](https://github.com/hatchet-dev/hatchet/blob/e4af5137d7f76ed9584f17be081f2d6a59097518/pkg/repository/sqlcv1/tasks-overwrite.go#L849-L905) | Postgres, com scheduler central que empurra | Não (evento depois do commit) | Sim: `retry_count` | Não: contador interno separado |
| [Inngest](https://github.com/inngest/inngest/blob/a2ca52a8a3afb4581eec6c155147e76d403138a1/pkg/execution/queue/process.go#L128-L183) | Redis | Não (salvar e enfileirar separados) | Sim: o id do lease muda a cada renovação | Não: "falha da fila, não tentativa" |
| [Zeebe](https://docs.camunda.io/docs/components/concepts/job-workers/) (Camunda 8) | Stream por partição | Sim | Sim: rejeita a ativação substituída | Não |
| [Windmill](https://github.com/windmill-labs/windmill/blob/9eda2e1c0c44fb92dd1bcede4d225ae69a6ef96c/backend/src/monitor.rs#L7095-L7123) | Postgres com `SKIP LOCKED`, `LIMIT 1` | Não; uma varredura repara | Não: "não distingue worker lento de morto" | Contador de reinícios |
| [River](https://github.com/riverqueue/river/blob/1f19003d1b65e32206f18bd73b222d61b1773972/riverdriver/riverpgxv5/internal/dbsqlc/river_job.sql#L643-L705) | Postgres com `SKIP LOCKED` em lote | Sim (`JobCompleteTx`) | Não: confere só `state = 'running'` | Sim, conta no claim |
| [n8n v1](https://github.com/n8n-io/n8n/blob/2acb6cce/packages/cli/src/scaling/scaling.service.ts#L911-L935) | Bull (Redis) + Postgres; um job = a execução inteira | Não; o que se perde vira `crashed` | Não | Não roda de novo |
| [n8n v2](https://github.com/n8n-io/n8n/blob/2acb6cce/packages/@n8n/engine/src/execution/step-store.ts#L255-L268) (em desenvolvimento) | Redis + reconciliação | Não, de propósito | Sim: CAS de `attempt` | Só roda de novo nó marcado idempotente |

O desenho fica do lado de quem trata a correção no banco (Temporal, Zeebe, Hatchet, Inngest): fencing no resultado e lease perdido fora da contagem de tentativas, com a atomicidade do Kestra e do River entre o resultado e o próximo job. Ninguém guarda jobs pegos sem trabalhar neles: o Windmill pega um por vez e o River só até as vagas livres.

## Alternativas consideradas
| Alternativa | Por que não |
|---|---|
| Segurar o lock durante o processamento | Prende conexões; transações longas impedem o vacuum |
| Lease sem fencing token (River, Windmill) | Um worker pausado faz commit depois de outro assumir |
| Conferir o lease antes de gravar | *Check-then-act*: a pausa pode acontecer entre a conferência e a escrita |
| Deduplicar pelo estado, primeiro resultado terminal vence (Kestra) | Funciona com um passo por vez, mas depende de o resultado chegar ao mesmo lugar que decide; o token no `WHERE` é a mesma garantia numa linha de SQL |
| Contar tentativa no claim (River) | Desligamento e pausa gastam tentativas; o `Release` teria que desfazer a conta |
| Cada goroutine pega um lote e processa em sequência | Os jobs do fim do lote ficam com o prazo correndo sem heartbeat e são tomados por outro worker |

## Consequências
- **Positivas:** correção mesmo com pausas, crashes e SIGKILL; desligamento e pausa não gastam tentativas.
- **Negativas:** mais código (heartbeat, liberação, o claim ligado às vagas livres); o fencing não protege efeitos externos, só o estado interno.
- **Como verificar:** teste de integração com dois workers forçando a expiração do lease (o commit do primeiro recebe `ErrLeaseLost` e não grava nada); teste de drenagem; experimento de caos com `SIGSTOP` (M10).
