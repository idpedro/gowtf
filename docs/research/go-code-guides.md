# As regras de código Go do gowtf contra os guias de estilo de Go

**Pergunta:** as regras do antigo `docs/conventions/code.md`, hoje na skill [`write-go`](../../.claude/skills/write-go/SKILL.md), batem com as fontes primárias de estilo Go? O que manter, reescrever ou remover?

**Data:** 2026-12-04.

**Fontes consultadas** (todas lidas nesta data; as âncoras foram conferidas no HTML):

- Effective Go: https://go.dev/doc/effective_go
- Go Code Review Comments (CRC): https://go.dev/wiki/CodeReviewComments
- Google Go Style Guide: [guide](https://google.github.io/styleguide/go/guide), [decisions](https://google.github.io/styleguide/go/decisions), [best-practices](https://google.github.io/styleguide/go/best-practices)
- Uber Go Style Guide: https://github.com/uber-go/guide/blob/master/style.md
- Blog do Go: [Working with Errors in Go 1.13](https://go.dev/blog/go1.13-errors), [Errors are values](https://go.dev/blog/errors-are-values)
- Go Proverbs: https://go-proverbs.github.io/
- Código da biblioteca padrão, conferido no go1.27.4 local e linkado em go.dev/src (as linhas podem mudar entre versões).
- Robert C. Martin, [The Single Responsibility Principle](https://blog.cleancoder.com/uncle-bob/2014/05/08/SingleReponsibilityPrinciple.html). Não é uma fonte de Go. O livro *Clean Code* não foi consultado porque não está disponível online.

O Effective Go tem cerca de 7,5 mil caracteres finais que não foram lidos (Panic/Recover em diante). O Google se declara "normative and canonical" apenas no [guide](https://google.github.io/styleguide/go/guide); decisions e best-practices não dizem qual é o próprio status.

## 1. Métodos de um tipo espalhados por vários arquivos

- **Google:** "there is no 'one type, one file' convention". Nenhum arquivo deve ter milhares de linhas, e também não convém ter muitos arquivos minúsculos. Além disso, "the standard library often splits large packages to several source files, grouping related code by file", e "maintainers can move code within a package from one file to another without affecting callers" ([best-practices#package-size](https://google.github.io/styleguide/go/best-practices#package-size)).
- **Uber:** "Functions in a file should be grouped by receiver" ([#function-grouping-and-ordering](https://github.com/uber-go/guide/blob/master/style.md#function-grouping-and-ordering)). A regra fala da ordem dentro de um arquivo e não proíbe dividir os métodos entre arquivos.
- **Effective Go e CRC:** nenhum dos dois fala de como organizar arquivos.
- **Biblioteca padrão:** os métodos de `*http.Transport` estão em [transport.go](https://go.dev/src/net/http/transport.go), [roundtrip.go](https://go.dev/src/net/http/roundtrip.go) (`RoundTrip`, que tem a variante [roundtrip_js.go](https://go.dev/src/net/http/roundtrip_js.go) por build tag) e [clientconn.go](https://go.dev/src/net/http/clientconn.go). Os métodos HTTP/2 de `*http.Server` ficam em [http2.go](https://go.dev/src/net/http/http2.go), separados de [server.go](https://go.dev/src/net/http/server.go).

As fontes concordam que o pacote é a unidade e que o arquivo agrupa código relacionado. Nenhuma exige que o método fique no arquivo do tipo. A biblioteca padrão separa métodos de um mesmo tipo em dois casos: build tags e um subsistema coeso, como HTTP/2.

**Recomendação:** manter como padrão e reescrever para admitir as exceções: "Por padrão, o método fica no arquivo do tipo que o recebe: `(r *Registry) Spec` mora no `registry.go`, mesmo devolvendo uma `Spec`. Há duas exceções: variante por plataforma (`_linux.go`, `_js.go`) e um conjunto coeso de métodos que formaria um arquivo grande demais, como o `http2.go` do `net/http`. No segundo caso, pergunte antes se esses métodos não são outro tipo."

## 2. Service que só delega; pares `Foo`/`foo`

- **Google, Simplicity:** o código "does not have unnecessary levels of abstraction". O princípio de [least mechanism](https://google.github.io/styleguide/go/guide#least-mechanism) diz que a maquinaria sofisticada "should not be employed without reason". Maintainability pede abstrações que "map to the structure of the problem, not to the structure of the code" ([guide#simplicity](https://google.github.io/styleguide/go/guide#simplicity)). O guia não fala de funções que só repassam a chamada.
- **Biblioteca padrão:** tem um par desses. `ServeMux.Handle` chama `mux.register`, que chama `registerErr` e entra em pânico com o erro devolvido ([server.go](https://go.dev/src/net/http/server.go), em torno de `func (mux *ServeMux) register`). O repasse tem um motivo, escrito num comentário: "all call ServeMux.register so that callerLocation always refers to user code". O nome de cada passo mostra a diferença: `registerErr` devolve erro e `register` entra em pânico.
- **Google:** funções idênticas que mudam só no tipo levam o tipo no fim do nome, como `ParseInt`/`ParseInt64` ([best-practices#function-names](https://google.github.io/styleguide/go/best-practices#function-names)). Isso sustenta `RegisterCompute`, `RegisterEffect` e os outros. O mesmo trecho diz que funções que devolvem algo têm nome de substantivo e funções que fazem algo têm nome de verbo.

A regra contra `Foo`/`foo` está de acordo com a intenção das fontes, embora nenhuma a enuncie. Ela erra ao dizer "nada de pares": a biblioteca padrão mostra que um passo de repasse se justifica quando acrescenta um comportamento, e que o nome deve dizer qual. O service que só delega é outra situação. O [modules.md](../conventions/modules.md) faz do service o dono das transações e a única porta do handler, então um método fino nele é a API da camada e não um par sem propósito.

**Recomendação:** reescrever: "Uma função que só repassa para outra com o mesmo nome não tem motivo para existir. Se o passo interno faz algo diferente, o nome diz o quê (`addSpec`, `registerErr`). Um método de service que só chama o repositório é aceito: o service é a porta da camada e o dono da transação (ver [Módulos](modules.md))."

## 3. Prefixo do pacote nas mensagens de erro

- **Effective Go:** "When feasible, error strings should identify their origin, such as by having a prefix naming the operation or package". O exemplo é "image: unknown format" ([#errors](https://go.dev/doc/effective_go#errors)).
- **CRC, Google decisions e Uber:** falam de caixa e pontuação, não de prefixo ([CRC#error-strings](https://go.dev/wiki/CodeReviewComments#error-strings), [decisions#error-strings](https://google.github.io/styleguide/go/decisions#error-strings)). Para o Uber, quem embrulha acrescenta o contexto: "call service foo: connection refused", sem "failed to" ([#error-wrapping](https://github.com/uber-go/guide/blob/master/style.md#error-wrapping)).
- **Google:** pede para "avoid redundant information that the underlying error already provides". O exemplo é o `os.Open`, cujo erro já traz o caminho ([best-practices#error-extra-info](https://google.github.io/styleguide/go/best-practices#error-extra-info)).
- **Biblioteca padrão:** usa o prefixo em sentinelas que chegam de longe, como `sql.ErrNoRows = "sql: no rows in result set"` ([sql.go](https://go.dev/src/database/sql/sql.go)) e `image.ErrFormat` ([format.go](https://go.dev/src/image/format.go)). Não o usa em `io.EOF = "EOF"` ([io.go](https://go.dev/src/io/io.go)), um sinal de controle que quase nunca é impresso. Em `fs.PathError` a origem vem da operação e do caminho, não do pacote ([fs.go](https://go.dev/src/io/fs/fs.go)).

**Recomendação:** reescrever: "Mensagem minúscula e sem ponto final. Erro criado no pacote e que sai dele (sentinela ou `Error()` de um tipo) começa com o nome do pacote: `nodes: spec "x": ...`. Quem embrulha acrescenta a operação que fazia (`load workflow %s: %w`), não o nome do próprio pacote, e não repete o que o erro de baixo já diz nem escreve `failed to`."

## 4. Pontos específicos

### a) Tipo com `Reason` e catálogo, sentinela por caso ou texto

- **Uber:** se quem chama precisa casar o erro, use uma variável de topo quando a mensagem é estática e um tipo próprio quando é dinâmica. Se ninguém casa, `errors.New` ou `fmt.Errorf` ([#error-types](https://github.com/uber-go/guide/blob/master/style.md#error-types)).
- **Google:** "The simplest structured errors are unparameterized global values". Dados de que quem chama precisa ficam em campos, como no `os.PathError`. E "do not attempt to distinguish errors based on their string form" ([best-practices#error-structure](https://google.github.io/styleguide/go/best-practices#error-structure)).
- **Blog do Go 1.13:** mostra um método `Is` que compara "against a template, considering only fields which are non-zero" ([#customizing-error-tests-with-is-and-as-methods](https://go.dev/blog/go1.13-errors)). Também avisa que "wrapping an error makes that error part of your API" ([#whether-to-wrap](https://go.dev/blog/go1.13-errors)).

O guia concorda com as fontes no ponto central: erro tratado é estruturado e erro só lido por humano é texto. Ele vai além delas ao dizer "não uma sentinela por caso". As fontes tratam a sentinela como a forma mais simples e válida quando o caso não carrega dados.

**Recomendação:** reescrever: "Caso sem dados: sentinela (`ErrX`). Família de casos que compartilham dados (tipo, campo): um tipo `XError` com `Reason` e o catálogo de constantes." Vale citar o método `Is` como opção para `errors.Is(err, &SpecError{Reason: ...})`.

### b) Pânico na subida sem o nome `MustX`

- **Google:** helpers que param o programa seguem "`MustXYZ`" e "should only be called early on program startup" ([decisions#must-functions](https://google.github.io/styleguide/go/decisions#must-functions)). Também diz que "The standard library panics on API misuse" ([best-practices#when-to-panic](https://google.github.io/styleguide/go/best-practices#when-to-panic)).
- **Uber:** "bad things at program startup that should abort the program may cause panic" ([#dont-panic](https://github.com/uber-go/guide/blob/master/style.md#dont-panic)).
- **Effective Go:** abre exceção para a inicialização, quando a biblioteca "truly cannot set itself up" ([#panic](https://go.dev/doc/effective_go#panic)).
- **Biblioteca padrão:** `sql.Register` diz no doc "If Register is called twice with the same name or if driver is nil, it panics" e entra em pânico com uma string ([sql.go](https://go.dev/src/database/sql/sql.go)). `ServeMux.Handle` também documenta o pânico. `regexp.MustCompile` e `template.Must` usam o prefixo `Must` ([regexp.go](https://go.dev/src/regexp/regexp.go), [helper.go](https://go.dev/src/text/template/helper.go)).

O `Must` serve para transformar um erro de entrada em pânico. O `Register` sem prefixo é o caso de uso errado da API, e a biblioteca padrão o trata assim. Nenhuma fonte exige que o valor do pânico seja um `error`: o `sql.Register` usa string e o `ServeMux` usa `error`.

**Recomendação:** manter, acrescentando duas coisas: "o doc comment diz quando entra em pânico, como no `sql.Register`", e que o valor ser `error` é escolha do projeto, adotada para que o teste use `errors.As`.

### c) `(bool, error)` e `(valor, ok)`

- **CRC:** "a function should return an additional value to indicate whether its other return values are valid... an error, or a boolean when no explanation is needed" ([#in-band-errors](https://go.dev/wiki/CodeReviewComments#in-band-errors)). O Google repete a regra ([decisions#in-band-errors](https://google.github.io/styleguide/go/decisions#in-band-errors)).
- **Effective Go:** o idioma "comma ok" serve para "distinguish a missing entry from a zero value" ([#maps](https://go.dev/doc/effective_go#maps)).

Nenhuma fonte proíbe `(bool, error)`. A regra do guia vale só quando o `bool` repete o `err == nil`. Com um `bool` independente, `(bool, error)` é legítimo, como em `filepath.Match(pattern, name) (matched bool, err error)`.

**Recomendação:** manter e acrescentar: "`(bool, error)` é válido quando o `bool` é uma resposta e a operação pode falhar por outro motivo, como em `filepath.Match`."

### d) Getter sem `Get`; `Lookup`

- **Effective Go:** "neither idiomatic nor necessary to put Get into the getter's name" ([#Getters](https://go.dev/doc/effective_go#Getters)).
- **Google:** "Prefer starting the name with the noun directly". Para trabalho caro, `Compute` ou `Fetch` ([decisions#getters](https://google.github.io/styleguide/go/decisions#getters)).
- **Biblioteca padrão:** `os.LookupEnv` devolve `(string, bool)` e `reflect.StructTag.Lookup` devolve `(value string, ok bool)`. O prefixo não é uniforme: `flag.Lookup` devolve `nil` quando não acha e `user.Lookup` devolve um `error` ([flag.go](https://go.dev/src/flag/flag.go), [lookup.go](https://go.dev/src/os/user/lookup.go)).

**Recomendação:** manter.

### e) `Validate() error`, "cada regra tem um dono", tipos em vez de `any`

- Nenhuma fonte de Go fala de `Validate()` nem de "dono" de uma regra.
- **Go Proverbs:** "interface{} says nothing" e "Clear is better than clever" ([go-proverbs](https://go-proverbs.github.io/)).
- **Uber:** prefere checar no compilador quando der, por exemplo `var _ http.Handler = (*Handler)(nil)` ([#verify-interface-compliance](https://github.com/uber-go/guide/blob/master/style.md#verify-interface-compliance)).
- **Martin (não é Go):** o SRP diz que um módulo deve ter "one and only one reason to change", e que essas razões "are people" ([SRP](https://blog.cleancoder.com/uncle-bob/2014/05/08/SingleReponsibilityPrinciple.html)). O critério do guia é outro: quem tem a informação. Por isso o SRP não serve como justificativa direta.

**Recomendação:** manter. As regras são escolhas do projeto, compatíveis com as fontes, e o próprio guia já as apresenta assim. Não citar o SRP como base.

### f) Mensagens minúsculas; `errors.New` ou `fmt.Errorf`

- **CRC:** "should not be capitalized... or end with punctuation, since they are usually printed following other context" ([#error-strings](https://go.dev/wiki/CodeReviewComments#error-strings)).
- **Uber:** "For the former, we can use errors.New, but for the latter we must use fmt.Errorf" ([#error-types](https://github.com/uber-go/guide/blob/master/style.md#error-types)).
- **Google:** `%w` quando quem chama deve inspecionar o erro, `%v` para esconder, e o `%w` de preferência no fim da mensagem ([best-practices#error-percent-w](https://google.github.io/styleguide/go/best-practices#error-percent-w)).

**Recomendação:** manter e acrescentar quando usar `%v` em vez de `%w`, seguindo o blog do Go 1.13: embrulhar transforma o erro em API.

## 5. Contradições e lacunas

**Contradições:** nenhuma regra do guia vai contra uma fonte. Três são mais absolutas do que as fontes sustentam: "nada de pares" (§2), "não uma sentinela por caso" (§4a) e o método preso ao arquivo do tipo (§1).

**Lacunas** que valem uma linha no guia:

- **Tratar o erro uma vez:** logar ou devolver, nunca os dois ([Uber#handle-errors-once](https://github.com/uber-go/guide/blob/master/style.md#handle-errors-once); [Google#error-logging](https://google.github.io/styleguide/go/best-practices#error-logging)).
- **Contexto ao embrulhar:** sem "failed to" e sem repetir o que o erro de baixo já diz (§3).
- **Sair só no `main`:** `os.Exit` e `log.Fatal` ficam no `main` ([Uber#exit-in-main](https://github.com/uber-go/guide/blob/master/style.md#exit-in-main)). Erros de inicialização sobem até o `main` ([Google#program-checks-and-panics](https://google.github.io/styleguide/go/best-practices#program-checks-and-panics)).
- **Nomes de receiver:** curtos e iguais em todos os métodos do tipo ([CRC#receiver-names](https://go.dev/wiki/CodeReviewComments#receiver-names)).
- **Testes:** a regra de testar estrutura em vez de texto já tem apoio direto no Google: "don't use string comparison" ([decisions#test-error-semantics](https://google.github.io/styleguide/go/decisions#test-error-semantics)). Vale citar.

## Veredito

| Regra do guia | Veredito | Fonte |
|---|---|---|
| Cada regra tem um dono; `Validate() error` | manter | [Proverbs](https://go-proverbs.github.io/); nenhuma fonte de Go trata disso |
| Compilador em vez de `any` + `switch` | manter | [Proverbs](https://go-proverbs.github.io/), [Uber](https://github.com/uber-go/guide/blob/master/style.md#verify-interface-compliance) |
| Nada de pares `Foo`/`foo` | reescrever (§2) | [Google guide](https://google.github.io/styleguide/go/guide#simplicity), [server.go](https://go.dev/src/net/http/server.go) |
| Métodos por caso (`RegisterCompute`…) | manter | [Google](https://google.github.io/styleguide/go/best-practices#function-names) |
| Getter sem `Get`; `(valor, ok)`; `LookupX` | manter | [Effective Go](https://go.dev/doc/effective_go#Getters), [CRC](https://go.dev/wiki/CodeReviewComments#in-band-errors) |
| Sem repetir o nome do pacote | manter | [Effective Go](https://go.dev/doc/effective_go#package-names), [CRC](https://go.dev/wiki/CodeReviewComments#package-names) |
| Nunca `(bool, error)` com `bool` = `err == nil` | manter, com o caso `filepath.Match` | [CRC](https://go.dev/wiki/CodeReviewComments#in-band-errors) |
| Um arquivo por conceito, sem exagero | manter | [Google](https://google.github.io/styleguide/go/best-practices#package-size) |
| Método no arquivo do tipo que o recebe | reescrever (§1) | [Google](https://google.github.io/styleguide/go/best-practices#package-size), [roundtrip.go](https://go.dev/src/net/http/roundtrip.go) |
| Erro tratado tem tipo ou sentinela | manter | [Uber](https://github.com/uber-go/guide/blob/master/style.md#error-types), [Google](https://google.github.io/styleguide/go/best-practices#error-structure) |
| Tipo com `Reason`, não sentinela por caso | reescrever (§4a) | [Google](https://google.github.io/styleguide/go/best-practices#error-structure), [Uber](https://github.com/uber-go/guide/blob/master/style.md#error-types) |
| Minúscula, sem ponto, prefixo do pacote | reescrever (§3) | [Effective Go](https://go.dev/doc/effective_go#errors), [CRC](https://go.dev/wiki/CodeReviewComments#error-strings), [Uber](https://github.com/uber-go/guide/blob/master/style.md#error-wrapping) |
| `errors.New` fixo; `fmt.Errorf` só formatando; `%w` | manter | [Uber](https://github.com/uber-go/guide/blob/master/style.md#error-types), [Google](https://google.github.io/styleguide/go/best-practices#error-percent-w) |
| Pânico só na subida, valor `error` | manter, com doc "panics if" | [Google](https://google.github.io/styleguide/go/best-practices#when-to-panic), [Uber](https://github.com/uber-go/guide/blob/master/style.md#dont-panic), [sql.go](https://go.dev/src/database/sql/sql.go) |
| Teste confere estrutura, não texto | manter | [Google](https://google.github.io/styleguide/go/decisions#test-error-semantics) |
