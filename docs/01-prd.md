# PRD · gowtf

> Documento de requisitos do produto. Descreve **o quê** e **por quê**. O **como** fica nos documentos de arquitetura e engine.

## 1. Resumo

O gowtf é uma engine de workflow orientada a eventos, auto-hospedável e escrita em Go. Produtos registram os tipos de evento que emitem, com schemas versionados, e publicam esses eventos pelo SDK ou por webhook. Workflows montados num editor visual reagem a esses eventos com **execução durável**: cada passo é persistido, nada se perde se um processo cair e efeitos colaterais não se repetem.

O diferencial é que **o contrato do evento é o centro**. O mesmo schema alimenta:

1. a **validação** de cada evento na entrada;
2. o **autocomplete** no editor, em qualquer ponto do grafo;
3. a **checagem de tipos** do workflow inteiro na publicação.

## 2. Problema

Produtos de software geram eventos o tempo todo (`order.paid`, `task.status_changed`, `user.signed_up`), e os times querem automações que reajam a eles. As opções disponíveis hoje deixam lacunas:

| Categoria | Exemplos | Limitação |
|---|---|---|
| Engines *code-first* | Inngest, Trigger.dev, Temporal | Os workflows são código. Quem não é dev não monta automações |
| Automação vertical | Resend, SuprSend, AutoSend, Customer.io, Knock | Eventos com schema disparando workflows, mas o workflow só serve para enviar mensagens |
| Integração genérica | n8n, Zapier | Centrados em conectores. O payload é inferido de exemplos, não de um contrato |
| Open source genérico | GoCodeAlone/workflow, FlowDSL | Editor visual e eventos, mas o schema do evento não é central |

**A lacuna:** uma engine genérica e auto-hospedável em que o contrato do evento é o centro, alimentando validação, autocomplete, checagem de tipos e versionamento, para qualquer domínio.

## 3. Visão

> Registre seus eventos, publique pelo SDK, e monte workflows tipados que nunca perdem um passo.

## 4. Público

| Persona | O que faz | O que precisa |
|---|---|---|
| **Dev de produto** | Integra o SDK, registra e evolui os tipos de evento | Um contrato claro, erros de validação úteis, versionamento seguro |
| **Quem monta workflows** (ops, produto, suporte) | Monta e publica workflows no editor | Autocomplete dos campos, erros na publicação e não em produção |
| **Quem opera a engine** (plataforma, SRE) | Faz deploy, escala e investiga falhas | Histórico de cada execução, métricas, desligamento seguro |

## 5. Objetivos

**Como produto:**
- Execução durável: nenhum passo perdido, nenhuma execução presa.
- Efeitos colaterais idempotentes: um e-mail não é enviado duas vezes por causa de um retry.
- Contratos tipados de ponta a ponta: do evento de entrada até a última expressão do workflow.
- Extensível por tipos de nó, sem mexer no núcleo.

**Como portfólio:**
- Demonstrar domínio de execução durável, concorrência no Postgres e sistemas distribuídos.
- Demonstrar Go idiomático (interfaces pequenas, erros como valores, `context`, goroutines).
- Demonstrar trabalho de nível staff: decisões documentadas, trade-offs explícitos, garantias verificadas por experimentos.

## 6. Não objetivos

- Centenas de conectores com serviços externos. Poucos tipos de nó, bem feitos.
- Multi-região e latência abaixo de milissegundos.
- Execução de código arbitrário escrito pelo usuário.
- BPMN ou compatibilidade com outras especificações de workflow.
- Inferência automática que altere schemas publicados a partir do tráfego.

## 7. Conceitos

| Conceito | Definição |
|---|---|
| **Tipo de evento** | Um nome (`com.acme.order.paid`) com uma ou mais versões de schema |
| **Versão de schema** | Um JSON Schema imutável para o campo `data` do evento |
| **Evento** | Uma instância recebida, no envelope CloudEvents |
| **Workflow** | Um grafo editável (rascunho) de nós e arestas |
| **Versão de workflow** | Um snapshot imutável e compilado do grafo, criado na publicação |
| **Execução (run)** | Uma instância de uma versão de workflow, disparada por um evento |
| **Passo (step)** | A execução de um nó dentro de uma execução, com entrada, saída e status |
| **Nó** | Uma unidade do grafo: gatilho, condição, espera, ação, join, fim |

## 8. Fluxos principais

### 8.1 Registrar um tipo de evento
**Como** dev de produto, **quero** registrar `com.acme.order.paid` com um JSON Schema, **para que** a engine valide os eventos e o editor conheça os campos.

Critérios de aceite:
- O schema é compilado e validado no registro. Um schema inválido é rejeitado com uma mensagem clara.
- Uma mudança compatível (novo campo opcional) cria uma nova versão compatível.
- Uma mudança incompatível (remover campo, mudar tipo) exige um novo tipo versionado (`...order.paid.v2`).

### 8.2 Publicar um evento
**Como** dev de produto, **quero** publicar eventos pelo SDK em Go, **para que** os workflows reajam a eles.

Critérios de aceite:
- O endpoint aceita CloudEvents nos modos estruturado e binário.
- O evento é validado contra o schema do `type` e deduplicado por `source` + `id`.
- A resposta é `202` assim que o evento é persistido. Quem publica nunca espera o workflow rodar.
- Um evento inválido via SDK recebe `400` com os erros de validação.

### 8.3 Montar e publicar um workflow
**Como** quem monta workflows, **quero** montar um workflow no editor com autocomplete dos campos, **para** publicar sem erros escondidos.

Critérios de aceite:
- O editor sugere os campos do gatilho e as saídas dos passos anteriores em cada nó.
- A publicação falha, com erros apontando o nó e o campo, se houver referência inexistente, tipo incompatível, ciclo ou nó inalcançável.
- A publicação cria uma versão imutável. Execuções em andamento continuam na versão em que começaram.

### 8.4 Executar com segurança
**Como** quem opera a engine, **quero** que as execuções sobrevivam a crashes e deploys, **para** confiar nas automações.

Critérios de aceite:
- Matar um worker no meio de um passo não perde a execução nem duplica efeitos colaterais.
- Um nó de espera de dias não ocupa memória.
- Um SIGTERM drena os jobs em andamento dentro de um prazo de graça.

### 8.5 Investigar uma execução
**Como** quem opera a engine, **quero** ver a timeline de cada execução, **para** entender o que aconteceu.

Critérios de aceite:
- Cada passo mostra entrada, saída, erro, tentativas e duração.
- Execuções com falha mostram o erro e se ele era transitório ou permanente.

## 9. Requisitos funcionais

### Eventos (No One Knows)
- **EV-1** Registrar tipos de evento com JSON Schema versionado.
- **EV-2** Classificar mudanças de schema como compatíveis ou incompatíveis.
- **EV-3** Endpoint de ingestão CloudEvents (estruturado e binário), com validação e deduplicação.
- **EV-4** Fila de eventos inválidos (*dead letter*) para webhooks de terceiros, com o motivo visível.
- **EV-5** (Depois) Sugerir schema a partir de um payload de exemplo, como rascunho que o usuário confirma.

### Workflows
- **WF-1** CRUD de rascunhos de workflow.
- **WF-2** Publicação com compilação: validação do grafo (DAG, alcançabilidade), propagação de tipos e checagem de expressões.
- **WF-3** Versões imutáveis. Cada execução fica presa à versão em que começou.
- **WF-4** API de autocomplete: variáveis disponíveis e seus tipos em cada nó.

### Engine (Go With the Flow)
- **EN-1** Casar eventos com gatilhos por workspace, tipo de evento e versão publicada.
- **EN-2** Execução durável: passos persistidos, workers sem estado, fila no Postgres.
- **EN-3** Leases com heartbeat e fencing token.
- **EN-4** Retries com classificação de erros (transitórios e permanentes), backoff exponencial com jitter e limite de tentativas.
- **EN-5** Chaves de idempotência para efeitos colaterais.
- **EN-6** Esperas por duração ou até uma data, sem ocupar memória.
- **EN-7** Ramos paralelos com join atômico e *dead path elimination*.
- **EN-8** Proteção contra loops entre workflows (causalidade com profundidade máxima).
- **EN-9** Desligamento gracioso com drenagem e liberação de leases.

### Nós (Little Sister)
- **ND-1** Registro de tipos de nó em tempo de compilação, cada um com spec (config, entrada, saída) e executor.
- **ND-2** Tipos de nó do MVP: `condition`, `set`, `wait`, `http`, `send_mail`, `join`, `end`.
- **ND-3** Condições como AST tipada em JSON. (Depois) expressões em CEL.

### Histórico
- **HI-1** Timeline de cada execução, com entrada, saída, erro, tentativas e duração por passo.
- **HI-2** Listagem e filtros de execuções por workflow, status e período.

### Plataforma
- **PL-1** Workspaces e API keys por ambiente.
- **PL-2** Assinatura HMAC em webhooks de entrada e de saída.
- **PL-3** Logs estruturados (`slog`) e tracing com propagação do `traceparent`.

## 10. Requisitos não funcionais

### Características priorizadas
1. **Confiabilidade:** nenhum passo perdido, efeitos idempotentes, nenhuma execução presa.
2. **Evolutividade:** novos tipos de nó e novas versões de schema sem quebrar o que existe.
3. **Observabilidade:** toda execução é explicável a partir do histórico.

### Características sacrificadas, de forma consciente
- **Latência baixa:** um workflow pode levar segundos entre passos.
- **Elasticidade instantânea:** escala horizontal sim, mas sem autoscaling em milissegundos.
- **Multi-região.**

### Garantias
- Cada passo é executado **pelo menos uma vez**.
- Efeitos externos são **efetivamente uma vez** quando o destino aceita chave de idempotência, e **pelo menos uma vez** quando não aceita.
- O estado interno (passos, fila) nunca é gravado em duplicidade, graças ao fencing token.
- Execuções em andamento nunca mudam de versão de workflow sem uma migração explícita.

## 11. Métricas de sucesso

**Técnicas:**
- Zero violações de invariantes na suíte de caos (`kill -9`, `SIGSTOP`, reinício do Postgres, latência no SMTP).
- `go test -race` limpo no CI.
- Benchmark de throughput publicado (passos por segundo por worker) e o overhead p99 entre passos.
- Número de commits por passo dentro do limite definido, verificado no CI.

**De portfólio:**
- Uma pessoa consegue adicionar um tipo de nó novo só lendo a documentação.
- ADRs para cada decisão estrutural, uma análise de trade-offs, um relatório de game day e um postmortem.
- Uma demo curta: matar o worker no meio de uma execução e mostrar que nada se perde nem se duplica.

## 12. Escopo

**MVP:**
- Engine durável com os nós do ND-2.
- Registro de schemas e ingestão CloudEvents via HTTP.
- SDK em Go, pequeno.
- Compilação com propagação de tipos e autocomplete.
- Editor visual e timeline de execuções (com tempo limitado).
- Suíte de caos e documentação.

**Depois:**
- Webhooks de terceiros com *dead letter* completa.
- Inferência de schema a partir de exemplo.
- SDK em TypeScript e codegen de tipos no cliente.
- Expressões em CEL.
- Nós de compensação (sagas).
- Migração explícita de execuções entre versões, com mapeamento de nós.
- Plug-ins de terceiros como processos separados.

## 13. Riscos

| Risco | Mitigação |
|---|---|
| Aprender Go e construir o domínio mais difícil ao mesmo tempo | Começar pelo núcleo puro da engine, sem banco nem fila |
| O editor consumir o tempo do projeto | Tempo limitado para o front; a engine e o histórico vendem o projeto |
| Escopo de "plataforma genérica" crescer demais | Poucos tipos de nó; o núcleo agnóstico já demonstra a arquitetura |
| Bugs sutis de concorrência (join, leases) | Testes com `-race`, testes de integração simulando corridas, suíte de caos |
| Inchaço da tabela de jobs | Índice parcial, autovacuum ajustado, arquivamento |

## 14. Questões em aberto

- Ordem por entidade: garantir que eventos do mesmo `subject` sejam processados em ordem, ou só garantir a avaliação correta via `previous`/`current`?
- Limite de execuções simultâneas por workflow: lock na linha do workflow ou `SERIALIZABLE`?
- Retenção: por quanto tempo guardar execuções concluídas antes de arquivar?
- Autenticação do editor: fora do escopo do MVP ou um login simples?
