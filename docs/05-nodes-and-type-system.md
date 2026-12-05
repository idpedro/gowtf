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

Cada tipo de nó tem **duas faces**: a `Spec`, que o compilador (módulo `workflows`) usa, e o executor, que a engine usa.

```go
type Spec struct {
	Type        string
	Kind        Kind          // trigger | compute | effect | end
	Branches    []string      // ramos que o nó escolhe; vazio = uma aresta de saída
	OnUncertain UncertainRule // só effect, obrigatório: nodes.Resend | nodes.Fail
	ParseConfig func(raw json.RawMessage) (any, error)
}

// Executores, conforme o Kind
type Predicate interface { // compute
	Check(config any, run Run) (bool, error)
}
type Executor interface { // effect
	Execute(ctx context.Context, call Call) (map[string]any, error)
}

type Call struct {
	Config         any    // a config já decodificada pelo ParseConfig
	IdempotencyKey string // run_id:node_id, igual em todas as tentativas
	Attempt        int    // 1, 2, 3...
}

func Permanent(err error) error // marca o erro como definitivo; Permanent(nil) == nil
func Uncertain(err error) error // marca o erro depois do qual o efeito pode ter acontecido; Uncertain(nil) == nil
```

- **Os erros aparecem na publicação, não na execução:** `ParseConfig` decodifica e valida a config de cada nó quando o workflow é publicado. O executor recebe a config já decodificada (`Call.Config`) e faz só a asserção de tipo.
- **O effect é tentado de novo, a menos que diga o contrário.** Todo erro devolvido pelo `Execute` é tratado como passageiro: o job volta à fila com espera crescente, até 5 tentativas. Um erro que vai se repetir sempre (endereço inválido, HTTP 400 ou 404, SMTP 5xx) volta embrulhado em `nodes.Permanent(err)` e falha o passo na primeira vez. A política está em [04 · Engine](04-engine.md#retries-sick-sick-sick).
- **`Permanent` e `Uncertain` dizem coisas diferentes.** `nodes.Permanent(err)`: o efeito não aconteceu, e repetir dá o mesmo erro. `nodes.Uncertain(err)`: o efeito pode ter acontecido, e o executor não tem como saber (a conexão caiu depois de mandar a mensagem inteira, a resposta não chegou no prazo). A engine trata o erro incerto como a tentativa sem resultado do worker que morreu, pela regra `OnUncertain` do nó: num `Resend` é passageiro; num `Fail` o passo falha com o motivo `worker.UncertainEffect` e o job vai para a dead letter, onde o redrive o reabre. O executor de um nó `Fail` usa `Uncertain` para todo erro que pode vir depois de o efeito acontecer, e `Permanent` só quando sabe que o efeito não aconteceu e não vai acontecer (um 5xx). Se usasse `Permanent` no lugar de `Uncertain`, o job terminaria `done` e o redrive recusaria; se devolvesse o erro sem marca, o retry repetiria o efeito.
- **`OnUncertain` diz o que fazer quando o effect pode ter acontecido sem confirmação** (o worker morreu no meio): `nodes.Resend` executa de novo (pelo menos uma vez), `nodes.Fail` falha o passo sem chamar o executor (no máximo uma vez) e deixa o job na dead letter, para uma pessoa decidir pelo redrive. Todo effect declara; os outros kinds não. `Fail` não desliga o retry: o executor de um nó `Fail` que pode ter agido antes de um erro (o timeout depois de enviar) devolve `nodes.Uncertain(err)`, senão o retry repete o efeito. Detalhes em [04 · Engine](04-engine.md#tentativas-e-efeito-incerto) e no [ADR 0011](adr/0011-uncertain-effect-per-node-type.md).

| Tipo | `OnUncertain` | Por quê | Erro definitivo | Erro incerto |
|---|---|---|---|---|
| `http` | `Resend` | Toda chamada leva `Idempotency-Key`; o destino que a respeita descarta a repetição | 4xx (menos 408 e 429), endereço bloqueado, redirect recusado, certificado que não verifica | Nenhum: num `Resend` seria passageiro de qualquer jeito |
| `send_mail` | `Fail` | O SMTP não tem chave de idempotência; um e-mail repetido chega duas vezes | 5xx em qualquer etapa | Erro depois do ponto final do `DATA` sem resposta 4xx ou 5xx, ou resposta que chegou antes do ponto final (entrega incerta) |
- **A chave de idempotência vai para o serviço externo.** Ela é a mesma em todas as tentativas, e o `Attempt` diz qual é esta. Destino que aceita chave (o `Idempotency-Key` do Stripe, por exemplo) descarta a repetição.
- O `input` entra no `Call` com as expressões `{{ }}`.
- **`Kind`** diz à engine se o nó é o gatilho, `compute` (só calcula sobre o que a execução já tem e roda na hora, sem virar job), `effect` (causa algo fora da engine e vira fronteira de job) ou `end`. `wait` e `join` trazem os kinds deles no M5.
- **`Branches`** diz ao compilador quais arestas rotuladas o nó precisa ter. A condição declara `true` e `false`; os outros nós têm uma aresta sem rótulo (o `end`, nenhuma).
- **`Run`** é a visão que um nó compute tem da execução: o gatilho e o status e a saída de cada passo. `nodes.ParsePath` valida um caminho (`trigger...`, `steps.<id>.status`, `steps.<id>.output...`) na publicação, e `Run.Lookup` o resolve na execução. Um segmento numérico indexa array.
- `InputType` e `OutputType` entram com o sistema de tipos, no M7.

### Registro em tempo de compilação

No modelo do `database/sql` e dos módulos do Caddy:

```go
registry := nodes.NewRegistry()
registry.RegisterTrigger(trigger.Spec)
registry.RegisterCompute(condition.Spec, condition.Predicate{})
registry.RegisterEnd(end.Spec)
registry.RegisterEffect(http.Spec, http.NewExecutor(http.Options{AllowPrivateNetworks: cfg.NodesHTTPAllowPrivateNetworks}))
registry.RegisterEffect(sendmail.Spec, sendmail.NewExecutor(sendmail.Options{Addr: cfg.NodesSMTPAddr, Now: time.Now}))
```

- Registro explícito no `main` em vez de `init()` com efeitos colaterais: as dependências de cada executor (cliente HTTP, mailer) ficam visíveis e injetáveis em testes.
- Um método por kind: o tipo do argumento já garante o par (compute com `Predicate`, effect com `Executor`, gatilho e fim sem nada), e o compilador do Go rejeita a combinação errada.
- Cada um cuida do que é seu. A `Spec` valida a própria consistência (`Spec.Validate`: tipo, `ParseConfig`, kind conhecido, ramos só em compute e obrigatórios nele, `OnUncertain` só em effect e obrigatório nele). O registro confere o que só ele sabe: o tipo já registrado, o kind da `Spec` igual ao do método e o executor não nulo. Qualquer falha entra em pânico (`SpecError` ou `RegisterError`) antes de gravar: é erro de programação descoberto na subida, como o `sql.Register` duplicado.
- O registro só é montado no `internal/app` quando o primeiro módulo o recebe (o worker, no M3). Até lá, os testes montam o próprio.

### Tipos de nó do MVP

| Tipo | Kind | Saída |
|---|---|---|
| `trigger` | Trigger | O `data` do evento (tipado pelo schema registrado) |
| `condition` | Compute (ramos `true`/`false`) | Nenhuma; escolhe o ramo `true` ou `false` |
| `set` | Compute | O objeto montado pelas expressões, com tipo inferido (chega com as expressões `{{ }}`) |
| `wait` | Wait | Nenhuma |
| `http` | Effect | `{ status: number, body: <schema declarado ou any> }` |
| `send_mail` | Effect | `{ message_id: string }` |
| `join` | Control | Nenhuma |
| `end` | End | Nenhuma |

### Tipos de nó do M2

**`trigger`:** `{"event": "com.acme.order.paid"}`. O nome do tipo de evento é obrigatório; o casamento com eventos e a versão do schema entram no M6. Fica fora do grafo do kernel: a execução começa no nó para onde a aresta do gatilho aponta.

**`condition`:** uma AST, descrita em [Condições](#condições).

**`set`:** fica fora do M2. Sem as expressões `{{ }}`, a config dele seria um formato provisório (campo a campo, "copie deste caminho" ou "use este valor") que nenhum passo aproveita ainda e que seria descartado depois. Ele entra junto com as expressões, já no formato definitivo, e traz a interface de nó compute que produz dados.

**`end`:** sem config (`{}` ou ausente).

### Tipos de nó do M4

**`http`** (`nodes/http`): chama uma URL.

```json
{
  "method": "POST",
  "url": "https://erp.exemplo.com/pedidos",
  "headers": { "Authorization": "Bearer ..." },
  "body": { "pedido": 42 },
  "timeout": "10s"
}
```

- **Validada na publicação:** método entre `GET`, `HEAD`, `POST`, `PUT`, `PATCH` e `DELETE` (maiúsculas ou minúsculas); URL absoluta `http` ou `https`; nome de header válido e sem repetição (`X-A` e `x-a` são o mesmo header), valor sem caractere de controle (só o TAB é aceito), sem `Idempotency-Key` (quem põe é a engine) e sem `Accept-Encoding` (quem põe é o transporte, que só descomprime a resposta quando ele mesmo pediu a compressão; com o header do usuário, o corpo chegaria comprimido e viraria lixo); `timeout` como duração do Go, padrão `10s` e teto `30s`; campo desconhecido é recusado. O erro aponta o campo e diz o motivo (`http.ConfigError{Field, Reason, Detail}`, com o catálogo `http.ConfigReason*`): `node "call": invalid config: http: timeout: is above the limit: 1m0s, max 30s`.
- **`body`** é qualquer JSON e vai como JSON, com `Content-Type: application/json`, a menos que os `headers` digam outro. Usar dados do evento na URL ou no corpo chega com as expressões `{{ }}`.
- **Saída:** `{ "status": 201, "body": ... }`. O `body` é decodificado quando o `Content-Type` da resposta é JSON (`application/json` ou `+json`); senão, vira texto. Resposta vazia dá `null`. O texto troca bytes que não são UTF-8 e o NUL por `U+FFFD`, porque o `jsonb` do Postgres não guarda `\u0000`. No JSON decodificado, a mesma troca vale para todas as strings, valores e chaves, em qualquer profundidade.
- **Toda requisição leva `Idempotency-Key`** com a chave da execução (`run_id:node_id`), igual em todas as tentativas. Por isso repetir é seguro: a API pode descartar a repetição. O nó declara `OnUncertain: nodes.Resend`: se o worker morre no meio da chamada, a próxima tentativa chama de novo com a mesma chave.
- **Classificação dos erros:** 4xx é definitivo (`nodes.Permanent`), porque a mesma requisição recebe a mesma resposta; 408 e 429 são as exceções, que pedem para tentar depois. Também são definitivos os erros que repetir não muda: endereço bloqueado (abaixo), redirect recusado (`http.ErrRedirectRefused`) e certificado TLS que não verifica (autoridade desconhecida, nome que não bate, certificado inválido). 5xx, timeout, conexão recusada e qualquer outra falha de rede são passageiros e seguem as [regras de retry](04-engine.md#retries-sick-sick-sick).
- **Redirect só na mesma origem.** Um redirect é seguido quando mantém esquema, host e porta (até 10; o 11º é recusado). Para outra origem, ele é recusado antes de sair: o Go só tira `Authorization` e `Cookie` num redirect para outro domínio, e os outros headers configurados (`X-Api-Key`) e o `Idempotency-Key` iriam junto. Um redirect para um esquema que não é `http` ou `https` (`file://`) muda o esquema e cai na mesma regra.
- **A resposta é lida até 1 MiB** (`io.LimitReader`). Uma resposta maior falha o passo como definitiva, para que uma API não derrube o worker. Cortar a resposta no limite entregaria uma saída errada aos próximos nós, por isso o passo falha. Numa resposta 2xx, a API já executou a ação: a falha diz só que a resposta não coube, não que a chamada não aconteceu.
- **A mensagem de erro não leva credencial:** a URL aparece sem a senha e sem a query (onde costumam ir chaves de API), tanto na `Failure` gravada quanto no log.
- **Proteção contra SSRF, ligada por padrão.** Um workflow não pode usar a engine para alcançar a rede de quem a hospeda. A checagem fica no `Control` do `net.Dialer`, que roda com o IP final, depois do DNS e antes de conectar: vale para um domínio que aponta para `127.0.0.1`, para cada redirect e para DNS rebinding. Bloqueados: loopback, redes privadas (inclui a ULA do IPv6), link-local (inclui o `169.254.169.254` dos metadados da nuvem), endereço não especificado, `0.0.0.0/8`, `100.64.0.0/10` (CGNAT, onde ficam os metadados de algumas nuvens), multicast, as faixas de uso especial da IANA que não são internet pública (`192.0.0.0/24`, as de documentação `192.0.2.0/24`, `198.51.100.0/24`, `203.0.113.0/24` e `2001:db8::/32`, a de benchmark `198.18.0.0/15`, a reservada `240.0.0.0/4`, que inclui o broadcast `255.255.255.255`, e o site-local `fec0::/10`) e todas as formas de IPv4 dentro de IPv6: mapeado (`::ffff:0:0/96`), compatível (`::/96`), NAT64 (`64:ff9b::/96` e `64:ff9b:1::/48`), 6to4 (`2002::/16`) e Teredo (`2001::/32`). Essas faixas são recusadas inteiras, mesmo com o IPv4 embutido público: quem traduz entrega no IPv4 embutido, que pode ser privado, e recusar a faixa poupa decodificar cada forma. A recusa é definitiva (`http.ErrBlockedAddress`). O transporte ignora `HTTP_PROXY`: com um proxy, o IP checado seria o do proxy, não o do destino.
- **`NODES_HTTP_ALLOW_PRIVATE_NETWORKS=true` desliga a proteção**, só para dev (chamar um serviço em `localhost`). O worker, que é quem faz as chamadas, avisa no log na subida quando ela está desligada; a API não avisa, para o aviso sair uma vez só no `task dev`.

**`send_mail`** (`nodes/sendmail`): envia um e-mail em texto puro pelo servidor SMTP de `NODES_SMTP_ADDR` (em dev, o Mailpit do Compose, que guarda os e-mails sem entregar a ninguém).

```json
{
  "from": "Loja <loja@exemplo.com>",
  "to": "cliente@exemplo.com",
  "subject": "Pedido confirmado",
  "text": "Obrigado pela compra."
}
```

- **Validada na publicação:** `from` e `to` são um endereço cada, lido pelo `net/mail.ParseAddress` (aceita `Nome <endereco>`; uma lista é recusada), com até 254 bytes (`sendmail.MaxAddressBytes`, o limite de endereço da RFC 5321); `subject` é obrigatório, não pode ser só espaço e tem até 200 caracteres (`sendmail.MaxSubjectRunes`); `text` é opcional e tem até 64 KiB (`sendmail.MaxTextBytes`), porque nada antes limita o tamanho: a publicação não limita a definição, e o processo ainda não tem rota HTTP de publicação, que traria um limite de corpo. `from`, `to` e `subject` não podem ter CR nem LF, que abririam um header novo (`Bcc:`) dentro da mensagem (`ConfigReasonLineBreak`), nem NUL (`ConfigReasonNUL`); `text` não pode ter NUL. Campo desconhecido é recusado. O erro aponta o campo (`sendmail.ConfigError{Field, Reason, Detail}`, com o catálogo `sendmail.ConfigReason*`): `node "mail": invalid config: sendmail: to: is not an e-mail address: ...`.
- **A mensagem** leva `From`, `To`, `Subject` (codificado em `=?utf-8?q?...?=` quando não é ASCII), `Message-ID`, `Date`, `MIME-Version: 1.0`, `Content-Type: text/plain; charset=utf-8` e o corpo em quoted-printable, que mantém as linhas curtas e o UTF-8 intacto. Cada header é dobrado (`CRLF` + espaço) nos espaços, que num header codificado separam as encoded-words, para nenhuma linha passar de 78 caracteres quando há onde dobrar; os limites da publicação garantem que nenhuma passa de 998, o máximo da RFC 5322. O cliente se apresenta no `EHLO` com o nome da máquina (`sendmail.Options.Hostname`, lido uma vez pelo `os.Hostname` na montagem em `internal/app`; `localhost` se vier vazio), porque alguns relays recusam quem se apresenta como `localhost`. O ponto no começo de uma linha do corpo é duplicado no envio pelo `smtp.Client.Data`, então uma linha só com `.` não encerra a mensagem antes da hora. O `Date` vem do relógio injetado (`sendmail.Options.Now`): o pacote continua sob o forbidigo, como os nós compute.
- **Saída:** `{ "message_id": "<hash>@<domínio do from>" }`, sem os `<>`. O `Message-ID` é um hash da chave de idempotência (`run_id:node_id`) no domínio do remetente (`loja@exemplo.com` dá `...@exemplo.com`), porque filtros de spam pontuam um `Message-ID` sem domínio de verdade: igual em todas as tentativas e no redrive, diferente entre execuções. É por ele que se acha a mensagem no servidor (no Mailpit, a busca `message-id:<id>`).
- **`OnUncertain: nodes.Fail`.** Se o worker morre no meio do envio, o próximo claim falha o passo com o motivo de efeito incerto, sem chamar o executor; se o executor percebe a incerteza (abaixo), devolve `nodes.Uncertain` e o passo falha com o mesmo motivo. Nos dois casos a execução termina `failed` e o job fica na dead letter. Reenviar é decisão de quem opera, pelo redrive, e o e-mail sai de novo com o mesmo `Message-ID`.
- **Classificação dos erros**, pela semântica do SMTP e pelo momento:
  - Antes de o servidor ter a mensagem (conexão recusada, 4xx na saudação, no `MAIL FROM`, no `RCPT TO` ou no `DATA`, queda antes do ponto final): passageiro, segue as [regras de retry](04-engine.md#retries-sick-sick-sick).
  - 5xx em qualquer etapa (endereço inexistente, mensagem recusada): definitivo.
  - Resposta ao ponto final do `DATA`: 2xx é sucesso, 4xx é passageiro, 5xx é definitivo. O 4xx é o único reenvio automático depois de a mensagem inteira sair, e a RFC 5321 diz que o servidor não ficou com ela ([ADR 0011](adr/0011-uncertain-effect-per-node-type.md)).
  - Qualquer outro erro depois do ponto final (a conexão cai, a resposta não chega no prazo): o servidor pode ter aceitado, então é incerto, `nodes.Uncertain` com `sendmail.ErrUncertainDelivery`. Sem isso, o retry reenviaria o e-mail.
  - Uma resposta que já estava no buffer antes do ponto final (o servidor fora do padrão que responde `354` e um `451` juntos) seria lida como a resposta ao ponto final. O executor confere o buffer antes de fechar o `DATA` e, se há algo nele, não manda o ponto final e devolve a entrega como incerta.
  - Erro no `QUIT`, depois de o servidor aceitar, não falha o passo. O `QUIT` tem 2s; depois disso a conexão fecha, e o worker não fica preso esperando um servidor que não se despede.
- **Prazo de 30s por envio** (`sendmail.DefaultTimeout`), contado junto com o prazo do contexto: vence o que acabar primeiro. O `net/smtp` não recebe `context`, então o executor disca com `net.Dialer.DialContext` e fecha a conexão quando o contexto acaba (`context.AfterFunc`), o que destrava qualquer leitura ou escrita. Um servidor que não responde não segura o worker, e um lease perdido ou o fim do prazo de desligamento cancelam o envio. A RFC 5321 recomenda esperar até 10 minutos pela resposta ao ponto final; um servidor mais lento que 30s vira entrega incerta, e o porquê está no [ADR 0011](adr/0011-uncertain-effect-per-node-type.md).
- **Sem autenticação nem TLS.** O nó fala SMTP sem `AUTH` e sem `STARTTLS`, porque o Mailpit não pede. É o limite conhecido para produção: o servidor de `NODES_SMTP_ADDR` precisa ser um relay que aceite o worker sem credencial, numa rede confiável ([ADR 0011](adr/0011-uncertain-effect-per-node-type.md)).
- **Fora do nó, por enquanto:** HTML, anexos, templates, vários destinatários, dados do evento no e-mail (chegam com as expressões `{{ }}`) e provedores por API (SES, SendGrid).

### Adicionar um tipo de nó

Critério de sucesso do projeto: uma pessoa consegue fazer isso só lendo a documentação.

1. Criar um pacote em `internal/modules/nodes/<tipo>`.
2. Definir a struct de config e a `Spec` (`Type`, `Kind`, `Branches`, `OnUncertain`, `ParseConfig`). O `ParseConfig` valida tudo que dá para validar sem a execução. Um effect escolhe `OnUncertain`: `nodes.Resend` se o destino reconhece a repetição pela chave de idempotência, `nodes.Fail` se repetir duplicaria o efeito. Com `nodes.Fail`, todo erro que pode vir depois de o efeito acontecer volta como `nodes.Uncertain(err)`.
3. Implementar o executor do `Kind`: `Predicate` ou `Executor`. Se tiver efeito colateral, mandar a `Call.IdempotencyKey` ao destino (ou derivar dela um identificador estável, como o `Message-ID` do `send_mail`), devolver `nodes.Permanent(err)` para os erros que não adianta repetir e `nodes.Uncertain(err)` para os que vêm depois de o efeito poder ter acontecido, respeitar o `ctx` (cancelamento e prazo), e acrescentar o pacote como exceção na regra `compute-nodes` do `.golangci.yml`, com uma sonda no `scripts/verify-boundaries.sh` que prove que ele continua folha. A exceção libera só os imports; o forbidigo continua valendo, então o relógio chega injetado (`Options.Now`).
4. Registrar no `main`.
5. Testes: tabela para o parse da config, testes do executor (com o efeito externo simulado, se houver) e, num nó `Fail`, um teste de que o erro depois do efeito é incerto (`nodes.UncertainError`).

## Condições

O usuário configura algo como "se o total é maior que 100 e o status é diferente de CANCELED". Representação como **AST tipada em JSON**:

```json
{
  "and": [
    { "path": "trigger.data.order.total", "op": "gt", "value": 100 },
    { "or": [
      { "path": "steps.fetch_order.output.status", "op": "neq", "value": "CANCELED" },
      { "path": "trigger.data.tags", "op": "contains", "value": "vip" }
    ]}
  ]
}
```

- Um nó da árvore é um grupo (`and` ou `or`, com uma lista não vazia, sozinho no objeto) ou uma comparação (`path`, `op` e `value`). Grupos se aninham.
- **Lista fechada de operadores:** `eq`, `neq`, `gt`, `gte`, `lt`, `lte`, `contains`, `in`, `exists`.
- **Validada na publicação:** o `ParseConfig` rejeita campo desconhecido, operador fora da lista, caminho com raiz inválida, `value` faltando (ou sobrando, no `exists`), ordem contra algo que não é número e `in` sem lista. O erro aponta o lugar na árvore: `condition: and[1].or[0]: unknown operator "like"`.
- **Avaliada por um interpretador pequeno**, com curto-circuito no `and` e no `or`:
  - Caminho ausente dá `false`, exceto no `neq`, que dá `true`. `exists` é verdadeiro mesmo para `null`.
  - `eq`, `neq` e `in` comparam valor e tipo: `250` não é `"250"`.
  - `contains` procura um texto dentro de um texto ou um elemento dentro de uma lista.
  - Comparar ordem com algo que não é número, ou `contains` sobre um número, falha a execução: não é "deu falso", é "não dá para responder".
- Combina com uma interface de formulário no editor.

Descartados:
- **`eval` / `new Function` / `node:vm`:** risco grave de segurança. O `vm` do Node não é uma barreira de segurança, como a própria documentação avisa. Em Go, a tentação equivalente seria rodar um interpretador de script sem sandbox.
- **Traduzir para SQL:** com queries parametrizadas, injection não é o problema. Os problemas reais são avaliar contra o estado atual do banco em vez do evento, não conseguir avaliar valores que não estão no banco (`trigger.previous.status`), uma query por avaliação e o acoplamento ao schema.
- **Regex sobre o JSON serializado:** não entende tipos, números, enums nem estrutura.

**Evolução:** expressões livres com [CEL](https://github.com/google/cel-go) (a linguagem de expressões do Google usada no Kubernetes e no Envoy: segura, sem loops infinitos, com checagem de tipos e compilada na publicação). Alternativa mais simples: [`expr-lang/expr`](https://github.com/expr-lang/expr).

## Compilação do grafo (M2)

O compilador mora em `workflows/internal/compiler`. Recebe a definição (nós com `id`, `type` e `config` crua; arestas com `from`, `to` e `branch`) e o registro, e devolve a versão compilada: cada nó com o `Kind` vindo da `Spec` e a config decodificada, o gatilho separado e o `Start` (o nó para onde o gatilho aponta).

Ele **junta todos os problemas** antes de responder, em vez de parar no primeiro, e cada um aponta o nó (`compiler.Problem{Node, Message}`):

- **Nós:** `id` vazio ou repetido, tipo não registrado, config que o `ParseConfig` rejeita.
- **Um gatilho:** nenhum, ou mais de um (cada gatilho é apontado). O gatilho não recebe aresta.
- **Arestas:** origem ou destino inexistente.
- **Ramos ligados:** um nó com `Branches` tem exatamente uma aresta para cada ramo declarado, sem rótulo desconhecido nem repetido. Os outros nós têm exatamente uma aresta sem rótulo; o `end` não tem nenhuma.
- **Alcançáveis:** todo nó é alcançável a partir do gatilho.
- **DAG:** um ciclo é apontado no nó em que fecha, com o caminho (`s -> s2 -> s`).

Com o DAG e toda saída ligada, todo caminho termina num `end`; não precisa de uma checagem à parte. Os passos seguintes (tipos, dominância, expressões) chegam no M7.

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
