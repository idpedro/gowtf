# ADR 0002: Fila no Postgres com `SKIP LOCKED`

- **Status:** Aceito
- **Data:** 2026-10-27 (aceito em 2026-12-04)

## Contexto
Os passos de uma execução são distribuídos entre workers. O enfileiramento do próximo passo precisa ser atômico com a gravação do resultado do passo atual.

A plataforma recebe eventos de muitos tipos e origens, de vários clientes, e isso sugere um broker com tópicos. Mas os jobs desta fila não são os eventos dos clientes: são **passos de execução**. Um tipo de evento é um valor de coluna (`workspace_id`, `type`), e o roteamento é o casamento com os gatilhos publicados, uma consulta indexada. Mil tipos de evento não viram mil filas.

O gargalo de uma engine de workflows é gravar o estado da execução de forma durável (resultado, próximo nó, idempotência), e esse estado fica no Postgres de qualquer jeito. Um broker não o tira do caminho, só soma uma etapa: com a fila no banco, cada passo é um commit; com um broker, é um commit (resultado + outbox), a publicação e a confirmação do relay.

## Decisão
Fila própria numa tabela do Postgres, com claim por `FOR UPDATE SKIP LOCKED` em lote, em READ COMMITTED, e `LISTEN/NOTIFY` para acordar os workers.

A engine fala com a fila por uma interface pequena (enfileirar, pegar, confirmar), para que o transporte possa mudar sem mexer na engine.

## Alternativas consideradas
| Alternativa | Por que não |
|---|---|
| Redis / NATS / Kafka | Dois sistemas sem commit comum (*dual write*); exigiria outbox também para a fila |
| SQS | *Dual write* (precisa de outbox); o fencing continua no Postgres, porque o visibility timeout devolve a mensagem enquanto o worker antigo ainda pode gravar; atraso máximo de 15 minutos por mensagem, então esperas e agendamentos longos precisariam do banco mesmo assim; mais um sistema (e a AWS) para operar e simular localmente |
| RabbitMQ | *Dual write* (precisa de outbox); o fencing continua no Postgres, pelo mesmo motivo do timeout de ack; resolve bem a entrega e, desde a 4.4, o atraso nativo em quorum queues, mas o estado, a outbox e o fencing continuam no banco, e soma um sistema para operar |
| Biblioteca pronta (River) | Válida e mais rápida de entregar; a fila própria foi escolhida como parte do objetivo de portfólio. River fica como referência de implementação |
| `FOR UPDATE` sem `SKIP LOCKED` | Workers esperam uns pelos outros na primeira linha |

Outras engines seguem o mesmo caminho: River (Go) e Oban (Elixir) são filas sobre o Postgres, e o n8n, no modo fila, usa o Redis só para distribuir execuções, com o estado no banco.

## Consequências
- **Positivas:** atomicidade; um sistema a menos para operar; agendamentos, esperas e limites de concorrência por workspace (contra o *noisy neighbor*) saem do mesmo mecanismo de claim.
- **Negativas:** inchaço da tabela (linhas mortas); ordem aproximada, não FIFO estrito; o teto de throughput é o de um Postgres.
- **Quando revisar:** volume medido acima do que um Postgres aguenta depois de particionar a tabela de jobs e separar o banco da fila; fan-out de eventos para consumidores externos (webhooks), onde um broker alimentado pela outbox é natural; divisão da ingestão e da engine em serviços separados. Um broker que só acorda os workers, com o Postgres como fonte da verdade, também pode substituir o `LISTEN/NOTIFY` sem mudar esta decisão.
- **Como verificar:** índice parcial em `status = 'pending'`; autovacuum ajustado; benchmark de throughput no CI; os benchmarks do M10 dão os números para a revisão.
