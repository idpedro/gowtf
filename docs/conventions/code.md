# Código

Regras para escrever e revisar código Go no gowtf. Valem para código novo e para o código existente que for tocado: quem mexe num arquivo que fere uma regra corrige no mesmo trabalho ou abre um ticket. Como módulos e pacotes se organizam está em [Módulos](modules.md); aqui é o que acontece dentro deles.

A referência de fundo é o *Effective Go* e os *Go Code Review Comments*. As regras abaixo são as que este projeto escolheu e o motivo de cada uma.

## Responsabilidade

**Cada regra tem um dono: quem tem a informação para decidir.** Para saber de quem é uma validação, pergunte do que ela depende:

| Depende de | Dono | Exemplo |
|---|---|---|
| Só dos próprios campos | O próprio tipo, num método `Validate() error` | `Spec.Validate`: tipo, `ParseConfig`, kind conhecido, ramos |
| Do estado de quem guarda | Quem guarda | `Registry`: tipo já registrado |
| Da combinação de duas peças | Quem recebe as duas, ou o sistema de tipos | Kind × executor: um método por kind (`RegisterCompute(spec, Predicate)`) |

- Quem chama **pede** a validação (`s.Validate()`) e reage ao erro; não conhece as regras. Uma regra nova entra no dono e ninguém mais muda.
- **Prefira o compilador à checagem em tempo de execução.** Um parâmetro `any` seguido de um `switch` de asserções é sinal de que faltam tipos: um método por caso faz a combinação errada nem compilar.
- **Uma informação, uma fonte.** Se o mesmo dado mora em dois lugares e existe código só para conferir que eles batem, um dos dois sobra.
- **Valide tudo antes de gravar.** Uma função que muda estado confere todas as regras primeiro e grava no fim; um erro no meio não deixa nada pela metade.

**Por quê:** o `Registry` antigo concentrava num `register(s Spec, exec any)` as regras da `Spec`, o duplicado e o pareamento com o executor, gravava no mapa antes da última checagem e tinha `Register` e `register` lado a lado sem dizer quem fazia o quê. Separar por dono deixou cada regra num lugar e cada teste apontando o responsável.

## Nomes

**O nome diz o que a função faz, sem precisar abrir o corpo.**

- Nada de pares `Foo`/`foo` em que um só repassa para o outro. Se há um passo interno, ele ganha o nome do que faz (`addSpec`, não `register`).
- Um verbo genérico com um parâmetro genérico (`Register(s, exec any)`) esconde os casos; métodos por caso os mostram (`RegisterTrigger`, `RegisterCompute`, `RegisterEffect`, `RegisterEnd`).
- Getter sem `Get` (`Spec(typ)`, `Executor(typ)`). Busca que pode não achar devolve `(valor, ok)`; se o nome precisar deixar isso explícito, `LookupX`, como `os.LookupEnv`.
- Sem repetir o nome do pacote: `nodes.SpecError`, não `nodes.NodeSpecError`.
- Função que só responde sim ou não devolve `bool` (`HasX`); função que valida devolve só `error`. Nunca `(bool, error)` em que o `bool` repete o `err == nil`.

## Arquivos

- **A unidade em Go é o pacote; o arquivo agrupa uma responsabilidade.** Um arquivo por conceito, com o nome do tipo principal, minúsculo e sem hífen: `spec.go`, `registry.go`, `executor.go`.
- Método fica no arquivo do tipo que o recebe: `(r *Registry) Spec` mora no `registry.go`, mesmo devolvendo uma `Spec`.
- Teste ao lado, com o mesmo nome: `spec_test.go`, `registry_test.go`.
- Sem exagero: separar por responsabilidade, não uma função por arquivo. Um pacote pequeno com três arquivos coesos está bom.

## Erros

- **Erro que alguém trata no código tem tipo ou sentinela; erro que só um humano lê pode ser texto.** Se quem chama decide algo pelo erro (`ErrLeaseLost`, `nodes.Permanent`), ele precisa ser identificável com `errors.Is` ou `errors.As`.
- **Família de erros com dados vira um tipo com motivo**, não uma sentinela por caso:

  ```go
  type SpecReason string

  const SpecReasonNoType SpecReason = "spec has no type"

  type SpecError struct {
  	Type   string
  	Reason SpecReason
  	Detail string // o que é dinâmico, em campo, e não formatado na mensagem
  }
  ```

  As constantes ficam no topo e funcionam como catálogo; o valor da constante é a própria mensagem.
- Mensagem minúscula, sem ponto final, com o prefixo do pacote (`nodes: spec "x": ...`).
- `errors.New` para texto fixo; `fmt.Errorf` só quando formata algo, e com `%w` quando embrulha.
- Pânico só para erro de programação descoberto na subida (registro duplicado, configuração impossível), como o `sql.Register`. O valor do pânico é o próprio `error`, não uma string.

## Testes

- **Teste confere estrutura, não texto:** `errors.As` e o campo `Reason`, não `strings.Contains` na mensagem. Mudar a redação não quebra teste.
- Teste de pânico recupera o `error` e confere também que nada foi gravado.
- Tabela quando os casos diferem só nos dados; uma função por comportamento quando o roteiro muda.

## Checklist de revisão

- [ ] Cada validação está no dono da informação que ela usa?
- [ ] Algum `any` + `switch` poderia ser tipos ou métodos separados?
- [ ] Alguma informação tem duas fontes?
- [ ] A função grava só depois de validar tudo?
- [ ] O nome de cada função exportada e interna diz o que ela faz?
- [ ] Os erros que alguém trata são identificáveis sem comparar texto?
- [ ] Cada arquivo tem uma responsabilidade, e cada método está no arquivo do seu tipo?
