# Nós e sistema de tipos · *Little Sister*

## Microkernel: o registro de nós

A engine é o núcleo; os tipos de nó são plug-ins. A configuração de cada nó fica crua e é decodificada de acordo com o tipo:

```go
type Node struct {
	ID     string          `json:"id"`
	Type   string          `json:"type"`   // "condition", "http", "send_mail"...
	Config json.RawMessage `json:"config"` // decodificado pelo tipo do nó
	Input  map[string]string `json:"input"` // expressões sobre o RunContext
}
```

Cada tipo de nó tem **duas faces**:

```go
// Spec: usada pelo compilador (módulo workflows)
type Spec struct {
	Type        string
	Kind        Kind // Pure | Effect | Wait | Control
	ParseConfig func(raw json.RawMessage) (any, error)
	InputType   func(config any) Type
	OutputType  func(config any) Type
}

// Executor: usado pela engine
type Executor interface {
	Execute(ctx context.Context, config any, input map[string]any) (map[string]any, error)
}
```

- **Os erros aparecem na publicação, não na execução:** `ParseConfig` decodifica e valida a config de cada nó quando o workflow é publicado.
- **`Kind`** diz à engine se o nó é puro (pode ser executado em sequência na mesma transação), tem efeito colateral (vira fronteira de job), espera ou controla o fluxo.

### Registro em tempo de compilação

No modelo do `database/sql` e dos módulos do Caddy:

```go
registry := nodes.NewRegistry()
registry.Register(condition.Spec, condition.Executor{})
registry.Register(http.Spec, http.NewExecutor(httpClient))
registry.Register(sendmail.Spec, sendmail.NewExecutor(mailer))
```

Registro explícito no `main` em vez de `init()` com efeitos colaterais: as dependências de cada executor (cliente HTTP, mailer) ficam visíveis e injetáveis em testes.

### Tipos de nó do MVP

| Tipo | Kind | Saída |
|---|---|---|
| `trigger` | Control | O `data` do evento (tipado pelo schema registrado) |
| `condition` | Pure | Nenhuma; escolhe o ramo `true` ou `false` |
| `set` | Pure | O objeto montado pelas expressões, com tipo inferido |
| `wait` | Wait | Nenhuma |
| `http` | Effect | `{ status: number, body: <schema declarado ou any> }` |
| `send_mail` | Effect | `{ message_id: string }` |
| `join` | Control | Nenhuma |
| `end` | Control | Nenhuma |

### Adicionar um tipo de nó

Critério de sucesso do projeto: uma pessoa consegue fazer isso só lendo a documentação.

1. Criar um pacote em `internal/nodes/<tipo>`.
2. Definir a struct de config e a `Spec` (parse, tipo de entrada, tipo de saída, `Kind`).
3. Implementar o `Executor`. Se tiver efeito colateral, usar a chave de idempotência recebida.
4. Registrar no `main`.
5. Testes: tabela para o parse da config, testes do executor com o efeito externo simulado.

## Condições

O usuário configura algo como "se o total é maior que 100 e o status é diferente de CANCELED". Representação como **AST tipada em JSON**:

```json
{
  "and": [
    { "field": "trigger.data.order.total", "op": "gt", "value": 100 },
    { "field": "steps.fetch_order.output.status", "op": "neq", "value": "CANCELED" }
  ]
}
```

- Validada na publicação; avaliada por um interpretador pequeno com uma **lista fechada de operadores** (`eq`, `neq`, `gt`, `gte`, `lt`, `lte`, `contains`, `in`, `exists`).
- Combina com uma interface de formulário no editor.

Descartados:
- **`eval` / `new Function` / `node:vm`:** risco grave de segurança. O `vm` do Node não é uma barreira de segurança, como a própria documentação avisa. Em Go, a tentação equivalente seria rodar um interpretador de script sem sandbox.
- **Traduzir para SQL:** com queries parametrizadas, injection não é o problema. Os problemas reais são avaliar contra o estado atual do banco em vez do evento, não conseguir avaliar valores que não estão no banco (`trigger.previous.status`), uma query por avaliação e o acoplamento ao schema.
- **Regex sobre o JSON serializado:** não entende tipos, números, enums nem estrutura.

**Evolução:** expressões livres com [CEL](https://github.com/google/cel-go) (a linguagem de expressões do Google usada no Kubernetes e no Envoy: segura, sem loops infinitos, com checagem de tipos e compilada na publicação). Alternativa mais simples: [`expr-lang/expr`](https://github.com/expr-lang/expr).

## Propagação de schema pelo grafo

Na publicação, a engine "compila" o workflow, como um compilador faria com um programa.

### 1. Cada nó declara a sua saída
Via `Spec.OutputType`. O `trigger` produz o tipo do `data` do evento, a partir do schema registrado na versão fixada.

### 2. Ambiente de cada nó, em ordem topológica
O "ambiente" de um nó é o conjunto de variáveis que existem naquele ponto, com seus tipos. A regra que decide se um passo é **obrigatório ou opcional** é a **dominância** (vem de compiladores): o nó X *domina* o nó Y se **todos** os caminhos do gatilho até Y passam por X.

- X domina Y → a saída de X **certamente** existe em Y → obrigatória.
- X está só em alguns caminhos (num ramo de condição) → a saída de X é **opcional** em Y.

```
trigger(com.acme.order.paid)
   └─ fetch_order (http)
        └─ cond (total > 100)
             ├─ sim → notify_manager (send_mail)
             └─ não → add_note (set)
                  └──────┬──────┘
                       join
                         └─ mark_reviewed
```

Ambiente de `mark_reviewed`:
- `trigger` → obrigatório
- `steps.fetch_order` → obrigatório (domina `mark_reviewed`)
- `steps.notify_manager` → **opcional** (só no ramo "sim")
- `steps.add_note` → **opcional**

Usar `{{ steps.notify_manager.output.message_id }}` em `mark_reviewed` sem tratar a ausência falha na publicação, com erro claro. É o *dead path elimination* do join, agora no sistema de tipos.

### 3. Checagem das expressões
Para cada expressão de entrada e cada condição: o caminho existe no ambiente? O tipo bate com o que o nó espera?

### 4. Artefato compilado
Guardado junto com a versão publicada (imutável, então cacheável):
- O **ambiente de cada nó**, que o editor usa para o **autocomplete**.
- A **lista de dependências de cada nó** (quais `steps.*` ele lê), que o runtime usa para **carregar só o necessário**.

A análise feita na publicação vira otimização na execução.

### Modelo de tipos

JSON Schema é ótimo para **validar**, mas ruim para **inferir** (`oneOf`, `patternProperties`, `if/then`...). No registro, o schema é convertido para um modelo pequeno e próprio:

```
string | number | bool | null
object { campo: Tipo, ... }
array<Tipo>
optional<Tipo>
any
```

A inferência, a dominância e o autocomplete trabalham sobre esse modelo. O JSON Schema continua validando o payload na entrada. Construções que o modelo não representa viram `any`, com aviso.

## Expressões

- Sintaxe: `{{ trigger.data.order.total }}`, `{{ steps.<node_id>.output.<campo> }}`.
- Resolvidas por caminho sobre o `RunContext` (com `gjson` sobre o JSON cru ou navegação em `map[string]any`).
- Interpolação em strings (`"Pedido {{ trigger.data.order.id }} pago"`) produz `string`; uma expressão sozinha preserva o tipo original.
