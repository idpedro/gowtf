# Guia de leitura

> O que separa um staff não é conhecer mais padrões, é tomar decisões com trade-offs explícitos e deixá-las por escrito para que outras pessoas consigam entender, questionar e continuar. Para cada livro, há um **artefato** que fica no repositório.

## Ordem sugerida

1. ***Fundamentos da Arquitetura de Software*** (1ª edição), antes de codar.
2. ***Designing Data-Intensive Applications*** (DDIA), durante a construção, capítulo a capítulo.
3. ***Arquitetura de Software: As Partes Difíceis***, ao fechar fronteiras e contratos.
4. ***Chaos Engineering***, com a engine funcionando, para provar as garantias.

---

## 1. *Fundamentos da Arquitetura de Software*

**O que tirar:** características de arquitetura, funções de aptidão, estilos, ADRs. Primeira lei: *tudo é um trade-off*.

**Como aplicar:**
- **Priorizar 3 características e escrever quais estão sendo sacrificadas.** Prioridades: confiabilidade, evolutividade, observabilidade. Sacrificadas: latência baixa, elasticidade instantânea, multi-região.
- **Nomear os estilos já escolhidos:** o registro de nós é **microkernel** (capítulo próprio no livro). O contexto compartilhado entre nós é uma rejeição consciente do estilo **pipeline**.
- **Monólito modular:** a 1ª edição não tem capítulo próprio. Use o capítulo de **modularidade** (coesão, acoplamento, conascência) como base teórica.
- **Funções de aptidão no CI:** depguard, `go test -race`, limite de commits por passo, checagem de compatibilidade de schema.

**Artefato:** [02 · Arquitetura](02-architecture.md) (ou um `docs/characteristics.md`) com características priorizadas e sacrificadas; ADRs iniciais.

---

## 2. *Designing Data-Intensive Applications*

| Tema | Onde entra no gowtf |
|---|---|
| Codificação e evolução (compatibilidade para frente e para trás) | Versionamento de schemas de evento (No One Knows) |
| Transações (isolamento, *lost update*, *write skew*, SSI) | Join, `SKIP LOCKED`, por que não `SERIALIZABLE` em tudo |
| Os problemas dos sistemas distribuídos (relógios, pausas, **fencing tokens**) | Leases, heartbeat, `run_at` com o relógio do banco |
| Consistência e consenso | Por que exatamente uma vez não existe; idempotência |
| Processamento de streams (CDC, event sourcing, outbox, *competing consumers*) | Outbox, histórico só com inserções, fila |
| Replicação (atraso, *read-your-writes*) | Réplica de leitura para o `history`, se um dia houver |

O livro cobre muito bem isolamento e SSI. O `SKIP LOCKED` em si não aparece pelo nome: complemente com a documentação do Postgres.

**Artefato:** seção "Garantias" no README, com o capítulo que embasa cada decisão.

---

## 3. *Arquitetura de Software: As Partes Difíceis*

**O que tirar:** acoplamento estático e dinâmico, quantum de arquitetura, posse dos dados, *disintegrators* e *integrators*, contratos rígidos e flexíveis, orquestração contra coreografia, sagas, análise de trade-offs.

**Como aplicar:**
- **A engine é um orquestrador.** Os workflows são sagas **orquestradas, assíncronas e eventualmente consistentes**. Evolução natural: nós de compensação.
- **Contratos:** o schema registrado é um contrato rígido com evolução por versão. A lista de dependências por nó evita *stamp coupling*.
- **Posse dos dados:** cada módulo é dono das próprias tabelas.
- **Fronteiras dos módulos:** os capítulos de decomposição baseada em componentes servem para desenhar módulos dentro do monólito.
- **Separar a engine em serviço?** Escala diferente favorece separar; transação compartilhada (fila + estado) favorece juntar. Conclusão: mesmo binário, papéis diferentes.

**Artefato:** uma análise de trade-offs no formato do livro (por exemplo, "fila no Postgres contra Redis/NATS" ou "nós compute em sequência contra um job por nó").

---

## 4. *Chaos Engineering*

**O que tirar:** estado estável, hipóteses, eventos do mundo real, raio de impacto, automação, game days.

**Como aplicar:** veja [07 · Confiabilidade e caos](07-reliability-and-chaos.md).

**Artefato:** relatório de game day e, quando um experimento achar um bug, um postmortem sem culpados.

---

## O ângulo de staff

Nenhum desses artefatos é código: ADRs, características priorizadas, garantias, análise de trade-offs, relatório de game day, postmortem. É isso que o trabalho de staff produz: **decisões claras, por escrito, que outras pessoas conseguem continuar.**

Teste final: outra pessoa consegue contribuir com um tipo de nó novo só lendo a documentação?

---

## Referências complementares

**Postgres e concorrência**
- Documentação do Postgres: "Concurrency Control" e "The Locking Clause" (`SELECT`)
- "What is SKIP LOCKED for in PostgreSQL 9.5?", Craig Ringer
- "Serializable Snapshot Isolation in PostgreSQL", Ports e Grittner (VLDB 2012)
- "How to do distributed locking", Martin Kleppmann (2016)

**Monólito modular e microkernel**
- "Modular Monoliths", palestra de Simon Brown
- "Modular Monolith with DDD", Kamil Grzybek (série e repositório)
- "Deconstructing the Monolith", blog de engenharia do Shopify
- `database/sql` (registro de drivers), módulos do Caddy, `hashicorp/go-plugin`

**Eventos e schemas**
- [CloudEvents](https://cloudevents.io/) e [`cloudevents/sdk-go`](https://github.com/cloudevents/sdk-go)
- xRegistry (registros de schemas, do grupo do CloudEvents)
- AWS EventBridge Schema Registry
- [`santhosh-tekuri/jsonschema`](https://github.com/santhosh-tekuri/jsonschema), [`gjson`](https://github.com/tidwall/gjson)
- [CEL](https://github.com/google/cel-go), [`expr-lang/expr`](https://github.com/expr-lang/expr)

**Engines e filas para estudar**
- Temporal (decisões do workflow contra *activities*)
- Inngest (eventos tipados disparando funções, *code-first*)
- River e graphile-worker (filas no Postgres)
- GoCodeAlone/workflow e FlowDSL (open source, editor visual)
- SuprSend e AutoSend (schemas de eventos em automações; regra de travar campos referenciados)

**Ferramentas de caos e testes**
- [Toxiproxy](https://github.com/Shopify/toxiproxy), `testcontainers-go`, Mailpit

**Leitura sobre retries e antipadrões**
- Azure Architecture Center: *Performance antipatterns* (Chatty I/O, Extraneous Fetching, Busy Database)
- Azure *Cloud Design Patterns* e microservices.io (Transactional Outbox, Competing Consumers, Retry, Circuit Breaker)
- *Release It!*, Michael Nygard (padrões de estabilidade)
