# Eventos e schemas · *No One Knows*

> Ninguém sabe o formato do payload em tempo de compilação. Este módulo transforma esse formato desconhecido num contrato.

## Dois tipos de dado

A pergunta "em Go as structs são fixas, como faço algo dinâmico?" se resolve separando dois tipos de dado:

| | Dados da engine | Payload do usuário |
|---|---|---|
| Exemplos | Envelope do evento, grafo, nós, execução, comandos | O campo `data` de cada evento |
| Conhecido em tempo de compilação? | Sim | Não |
| Representação em Go | Structs | `map[string]any`, `json.RawMessage` ou consulta por caminho |
| Validação | Tipos do Go | JSON Schema em tempo de execução |

Representações do payload dinâmico:
- **`map[string]any`**: o `json.Unmarshal` em `any` devolve `map[string]any`, `[]any`, `string`, `float64`, `bool` e `nil`. Números viram `float64` e perdem precisão em inteiros grandes: use `decoder.UseNumber()`.
- **Bytes com consulta por caminho**: o [`gjson`](https://github.com/tidwall/gjson) lê `data.order.total` direto do JSON cru, sem decodificar tudo. Bom para resolver expressões.

**Codegen é para schemas conhecidos em tempo de build** (os DTOs da própria API, os tipos no lado do SDK). Para schemas definidos pelo usuário em tempo de execução, codegen não serve: seria preciso recompilar o binário a cada workflow. Em TypeScript a resposta seria a mesma: JSON Schema com `ajv`, não zod, porque um schema zod é código.

## CloudEvents

Especificação da CNCF (graduada em 2024) que padroniza o **envelope** de um evento. Usada por Knative, Azure Event Grid, Google Eventarc, Dapr e Argo Events.

### Atributos obrigatórios

| Atributo | Uso no gowtf |
|---|---|
| `specversion` | `"1.0"` |
| `id` | Identificador do evento. **`source` + `id` é único** e serve para deduplicar na entrada |
| `source` | Quem gerou o evento (`acme/billing`, `/workspaces/abc`) |
| `type` | O tipo do evento, com prefixo em DNS reverso (`com.acme.order.paid`). Aponta para um tipo registrado |

### Atributos opcionais

| Atributo | Uso no gowtf |
|---|---|
| `time` | Quando aconteceu |
| `subject` | A entidade afetada (`order_8f2c`). Útil para filtrar e para ordenar por entidade |
| `dataschema` | URI do schema do `data`, apontando para o registro |
| `datacontenttype` | Normalmente `application/json` |
| `data` | O payload, validado pelo schema registrado para o `type` |

### Extensões
Atributos próprios: **só letras minúsculas e dígitos**, sem `_` nem `-`, recomendado até 20 caracteres.

| Extensão | Uso |
|---|---|
| `traceparent` | Distributed tracing (W3C Trace Context): liga o evento ao trace da execução |
| `dataref` | *Claim check*: o evento aponta para onde um payload grande está guardado |
| `gowtfroot` | Id da execução raiz da cadeia causal (proteção contra loops) |
| `gowtfdepth` | Profundidade da cadeia causal |

### Modos de transporte em HTTP
- **Estruturado:** o evento inteiro em JSON no corpo, `Content-Type: application/cloudevents+json`. O mais simples para o SDK.
- **Binário:** o `data` no corpo e os atributos em headers (`ce-id`, `ce-type`, `ce-source`...). Combina com webhooks.

Existem também bindings para Kafka, NATS e AMQP, e um formato em lote. SDK oficial em Go: [`cloudevents/sdk-go/v2`](https://github.com/cloudevents/sdk-go).

### Exemplo

```json
{
  "specversion": "1.0",
  "id": "evt_01J9ZK...",
  "source": "acme/billing",
  "type": "com.acme.order.paid",
  "time": "2026-10-27T14:03:00Z",
  "subject": "order_8f2c",
  "dataschema": "gowtf://schemas/com.acme.order.paid/1",
  "data": {
    "order": { "id": "order_8f2c", "total": 129.9, "currency": "BRL" },
    "customer": { "email": "ana@example.com" }
  }
}
```

O envelope é fixo e vira struct em Go. O `data` é dinâmico e validado pelo schema.

## Registro de schemas

- Cada tipo de evento tem uma ou mais **versões de schema**, todas imutáveis.
- O schema é compilado no registro com o [`santhosh-tekuri/jsonschema`](https://github.com/santhosh-tekuri/jsonschema) (draft 2020-12). O schema compilado fica em cache, porque é imutável.
- Na ingestão, o `data` é validado contra o schema da versão correspondente.
- Referência de especificação: **xRegistry**, do mesmo grupo de trabalho do CloudEvents, para registros de schemas e definições de mensagens.

### Evolução e versionamento

| Mudança | Classificação | O que acontece |
|---|---|---|
| Adicionar campo **opcional** | Compatível | Nova versão no mesmo tipo |
| Adicionar valor a um enum | Compatível com cuidado | Nova versão; workflows que fazem `switch` no enum recebem aviso |
| Tornar obrigatório um campo opcional | Incompatível | Novo tipo versionado (`com.acme.order.paid.v2`) |
| Remover campo ou mudar tipo | Incompatível | Novo tipo versionado |

Regras:
- **Cada workflow fica preso à versão do evento que usa.** Na publicação, o compilador confere se todos os campos referenciados existem nessa versão.
- **Depois que um campo é referenciado por um workflow publicado, o nome e o tipo dele ficam travados.** Ainda dá para adicionar campos novos. (O AutoSend adota exatamente essa regra: bom sinal de que ela é a certa.)
- Uma checagem no CI falha se um schema mudar de forma incompatível sem um tipo novo. Essa é uma das *fitness functions* do projeto.

### Inferência de schema
Colar um payload de exemplo e receber um schema sugerido é ótimo para o onboarding. Mas o schema inferido é **rascunho**, confirmado pelo usuário. **O tráfego nunca altera sozinho um schema publicado**; senão, um payload malformado muda o contrato e quebra os workflows que dependem dele.

## Ingestão

```
POST /events
  1. valida o envelope CloudEvents
  2. resolve o type → versão de schema
  3. valida o data contra o schema
  4. deduplica por (source, id)
  5. grava o evento e uma linha na outbox, na mesma transação
  6. responde 202
        │
        ▼ (assíncrono)
  despachante lê a outbox e casa com os gatilhos publicados
```

- **Resposta rápida:** quem publica nunca espera o workflow rodar.
- **Deduplicação:** o SDK faz retry, então a entrega é pelo menos uma vez. O par `source` + `id` torna o retry seguro.
- **Evento inválido via SDK:** `400` com os erros de validação. Quem chama pode corrigir.
- **Evento inválido via webhook de terceiros:** quem envia não vai corrigir. O payload cru vai para uma fila de inválidos (*dead letter*), com o motivo visível na interface.

## O que o schema alimenta

1. **Validação na entrada.**
2. **Autocomplete no editor** (os campos de `trigger.data.*`).
3. **Checagem de tipos na publicação**, propagada pelo grafo inteiro. Veja [05 · Nós e sistema de tipos](05-nodes-and-type-system.md).
4. **(Depois) Codegen no SDK:** o cliente conhece o schema em tempo de build, então pode gerar tipos (`gowtf gen` → `events.OrderPaid{...}`). A tipagem dinâmica fica na engine e a estática no cliente.

## SDK (Make It wit Chu)

- SDK em Go, pequeno: `client.Publish(ctx, event)`, com retry, backoff e geração de `id` estável para o retry ser seguro.
- Autenticação por API key do workspace (The Lost Art of Keeping a Secret).
- Webhooks de entrada e de saída assinados com HMAC.
