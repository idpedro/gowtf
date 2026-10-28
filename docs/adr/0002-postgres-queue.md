# ADR 0002: Fila no Postgres com `SKIP LOCKED`

- **Status:** Proposto
- **Data:** 2026-10-27

## Contexto
Os passos de uma execução são distribuídos entre workers. O enfileiramento do próximo passo precisa ser atômico com a gravação do resultado do passo atual.

## Decisão
Fila própria numa tabela do Postgres, com claim por `FOR UPDATE SKIP LOCKED` em lote, em READ COMMITTED, e `LISTEN/NOTIFY` para acordar os workers.

## Alternativas consideradas
| Alternativa | Por que não |
|---|---|
| Redis / NATS / Kafka | Dois sistemas sem commit comum (*dual write*); exigiria outbox também para a fila |
| Biblioteca pronta (River) | Válida e mais rápida de entregar; a fila própria foi escolhida como parte do objetivo de portfólio. River fica como referência de implementação |
| `FOR UPDATE` sem `SKIP LOCKED` | Workers esperam uns pelos outros na primeira linha |

## Consequências
- **Positivas:** atomicidade; um sistema a menos para operar.
- **Negativas:** inchaço da tabela (linhas mortas); ordem aproximada, não FIFO estrito.
- **Como verificar:** índice parcial em `status = 'pending'`; autovacuum ajustado; benchmark de throughput no CI.
