# ADR 0006: Transações curtas com lease, heartbeat e fencing token

- **Status:** Proposto
- **Data:** 2026-10-27

## Contexto
Um nó pode demorar (chamadas HTTP) e um worker pode ser pausado ou morrer. Outro worker precisa assumir sem que o primeiro grave um resultado duplicado ao voltar.

## Decisão
Claim, processamento e commit em momentos separados. O claim incrementa um `lease_token` e define `locked_until` com o relógio do banco. Um heartbeat em outra goroutine renova o prazo, conferindo o token. O commit só grava se o token ainda for o atual. Efeitos externos usam chave de idempotência `run_id:node_id`.

## Alternativas consideradas
| Alternativa | Por que não |
|---|---|
| Segurar o lock durante o processamento | Prende conexões; transações longas impedem o vacuum |
| Lease sem fencing token | Um worker pausado faz commit depois de outro assumir |
| Conferir o lease antes de gravar | *Check-then-act*: a pausa pode acontecer entre a conferência e a escrita |

## Consequências
- **Positivas:** correção mesmo com pausas, crashes e SIGKILL.
- **Negativas:** mais código (heartbeat, liberação); o fencing não protege efeitos externos, só o estado interno.
- **Como verificar:** teste de integração forçando a expiração do lease; experimento de caos com `SIGSTOP`.
