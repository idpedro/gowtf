---
name: write-go
description: Regras de desenho de código Go do gowtf (dono de cada regra, nomes, arquivos, erros, testes). Use ao escrever as decisões de desenho de um card ou ao revisar um diff de Go.
---

# Desenho de Go no gowtf

O conceito central é o **dono**: cada regra, validação e informação mora em quem tem o dado para decidir. Quase toda regra abaixo é um caso disso. Como módulos e pacotes se organizam está em [`docs/conventions/modules.md`](../../../docs/conventions/modules.md); aqui é o que acontece dentro deles.

As regras rendem quando chegam ao implementador como **decisão concreta do card**, não como regra genérica. O formato do card está em [`docs/conventions/tickets.md`](../../../docs/conventions/tickets.md).

## Passos: ao escrever um card

1. **Liste o que o card cria ou muda:** tipos, dados, operações com mais de um desfecho, erros que alguém trata, queries novas (e o índice de cada uma), entradas que vêm de fora (e o limite de cada uma), leituras do relógio, cenários de "isso não acontece" e valores padrão de configuração.
2. **Decida cada um pela tabela de [Responsabilidade](#responsabilidade) e pelas regras abaixo**, e escreva a decisão nas Agent notes com o nome concreto: "a chave é calculada de `run_id` e `node_id` por uma função só; nenhuma coluna nova", não "uma informação, uma fonte". Pronto quando cada item da lista tem uma decisão escrita.
3. **Todo requisito de comportamento vira cenário** no card (atomicidade, fencing, limites). Regra que fica só nas Agent notes não vira teste.

## Passos: ao revisar um diff

1. **Responda o [checklist](#checklist) para cada arquivo tocado**, apontando `arquivo:linha` em cada falha. Pronto quando cada item foi respondido para cada arquivo. Conferir que o card foi entregue não substitui o checklist.
2. **Rode, não confie na descrição do PR.**
   - Cada query nova: `EXPLAIN (ANALYZE, BUFFERS)` num schema descartável com dados semeados em volume ([Persistência](../../../docs/conventions/modules.md#persistência)).
   - Cada cenário de "isso não acontece": aplique você mesmo a mutação que produz o efeito proibido, inclusive atrasado e por fora dos contadores que o teste confere, e veja o teste falhar.
3. **Classifique cada achado:** introduzido pelo diff é corrigido no próprio PR, com a correção recomendada; só o que já existia antes e está fora do diff vira ticket.

## Responsabilidade

| A regra depende de | Dono | Exemplo |
|---|---|---|
| Só dos próprios campos | O próprio tipo, num método `Validate() error` | `Spec.Validate`: tipo, `ParseConfig`, kind, ramos |
| Do estado de quem guarda | Quem guarda | `Registry`: tipo já registrado |
| Da combinação de duas peças | Quem recebe as duas, ou o sistema de tipos | Kind × executor: `RegisterCompute(spec, Predicate)` |

- Quem chama **pede** a validação ao dono (`s.Validate()`) e reage ao erro. Uma regra nova entra no dono, e nenhum chamador muda.
- **Tipos no lugar de checagem em tempo de execução.** Quando um parâmetro `any` seria seguido de um `switch` de asserções, escreva um método por caso: a combinação errada deixa de compilar.
- **Uma informação, uma fonte.** Quando o mesmo dado aparece em dois lugares e há código só para conferir que eles batem, um dos dois sai.
- **Dado derivável não tem dono: é calculado.** O que sai de campos que já existem (a chave `run_id:node_id`) é montado por uma função só e nunca gravado numa coluna ou campo novo.
- **Operação com vários desfechos devolve um valor que diz qual.** Concluído, reagendar e desistir são um tipo, não um `error` usado como sinal. Uma função devolve no máximo um `error`.
- **Estados que não podem coexistir são um tipo só.** Dois `bool` (`permanent`, `uncertain`) deixam escrever a combinação que não existe e escondem quem vence. Use um tipo com um valor por estado (`succeeded | transient | permanent | uncertain`), decidido por uma função só; quando dois sinais podem chegar juntos, essa função diz a precedência e um teste cobre cada combinação.
- **Uma decisão por chave mora numa tabela.** Quando dois ou mais `switch` escolhem pela mesma chave (o papel do processo: como lê argumentos, como roda, se roda até parar), eles viram um mapa de structs, e cada caso novo é uma linha.
- **Valide tudo, depois grave.** A função que muda estado confere todas as regras antes da primeira escrita; um erro no meio deixa o estado como estava.

## Nomes

- **Cada função existe por um comportamento próprio, e o nome diz qual.** Um passo interno chamado por outra função tem o nome do que acrescenta (`addSpec`; na stdlib, `registerErr` devolve o erro que o `register` transforma em pânico). O método de service que só chama o repositório é a exceção aceita: o service é a porta da camada e o dono da transação ([Módulos](../../../docs/conventions/modules.md)).
- **Um método por caso** quando o caso muda o tipo do argumento: `RegisterTrigger`, `RegisterCompute`, `RegisterEffect`, `RegisterEnd`, como `ParseInt`/`ParseInt64`.
- **Getter com o substantivo direto:** `Spec(typ)`, `Executor(typ)`. Busca que pode não achar devolve `(valor, ok)`; quando o nome precisa deixar isso explícito, `LookupX`, como `os.LookupEnv`.
- **O nome do pacote já qualifica:** `nodes.SpecError`, `nodes.Registry`.
- **O retorno diz uma coisa só.** Validação devolve `error`. Pergunta devolve `bool` (`HasX`). `(bool, error)` serve quando o `bool` é uma resposta independente e a operação ainda pode falhar, como `filepath.Match` ou `ExtendLease` (`false` = lease perdido).
- Receiver curto e igual em todos os métodos do tipo.

## Arquivos

- **O pacote é a unidade; o arquivo agrupa um conceito**, com o nome do tipo principal, minúsculo e sem hífen: `spec.go`, `registry.go`, `executor.go`. Teste ao lado, com o mesmo nome.
- **O método mora com o seu conceito.** Por padrão, no arquivo do tipo que o recebe (`(r *Registry) Spec` fica no `registry.go`, mesmo devolvendo uma `Spec`). Um tipo grande pode dividir os métodos por assunto (`kernel.go`, `advance.go`, `walk.go`), e uma variante de plataforma vai num arquivo com build tag. Antes de dividir, pergunte se o grupo não é outro tipo.
- Três arquivos coesos num pacote pequeno estão bons; separe por responsabilidade, não por função.

## Erros

- **Erro que alguém trata no código é estrutura; erro que só uma pessoa lê é texto.**
  - Caso sem dados: sentinela, `var ErrLeaseLost = errors.New("run: lease lost")`.
  - Família de casos que compartilham dados: um tipo com motivo e catálogo, como `SpecError{Type, Reason, Detail}` com `const SpecReasonNoType SpecReason = "spec has no type"`. O valor da constante é a própria mensagem; o que é dinâmico vai em campo (`Detail`).
  - Ninguém trata: `errors.New` para texto fixo, `fmt.Errorf` quando formata.
- **Mensagem minúscula e sem ponto final.** O erro que o pacote cria e devolve (sentinela ou `Error()` de um tipo) começa com o nome do pacote: `nodes: spec "x": ...`. Quem embrulha acrescenta a operação que fazia, sem repetir o que o erro de baixo já diz: `load version %s: %w`.
- **`%w` torna o erro parte da API** de quem embrulha; use `%v` quando quem chama não deve inspecioná-lo.
- **Traduzir para um sentinela não descarta a causa.** Quando várias causas viram o mesmo erro público, devolva `fmt.Errorf("%w: %w", ErrPublico, causa)`: quem chama testa o público, e a pessoa lê por quê. Causa interna de outro pacote não vaza API, porque ninguém fora consegue nomeá-la. Causa única e sem dado pode ser omitida.
- **Trate o erro uma vez:** ou loga, ou devolve.
- **Pânico é para erro de programação na subida** (registro duplicado, configuração impossível), como o `sql.Register`. O valor do pânico é o próprio `error`, e um teste prova cada caso de pânico com `errors.As`. `os.Exit` e `log.Fatal` ficam só no `main`.

## Tempo

- **Uma decisão lê o relógio uma vez.** Quem lê `now()` passa o instante adiante por parâmetro; a função que grava não lê o relógio de novo. Duas leituras dão dois instantes para o mesmo fato (o passo terminou às 10:00:00 e foi enterrado às 10:00:01). O teste usa um relógio que avança a cada leitura, e só passa se houve uma.

## Entradas

- **Toda entrada que vem de fora tem tamanho máximo**, em bytes, com uma constante exportada (`MaxTextBytes`), e é validada num bloco próprio por campo, com o erro apontando o campo. Não conte com um limite de outra camada que ainda não existe.
- **Flags do CLI valem antes ou depois dos argumentos posicionais.** O `flag` do Go para no primeiro posicional; chame `fs.Parse` em laço sobre o resto.
- **Valor padrão de configuração que só serve em dev** (o Mailpit como SMTP) não vale calado fora de dev: a subida avisa ou falha. Ver [`environment.md`](../../../docs/conventions/environment.md).

## Testes

- **Cenário de "isso não acontece" observa uma janela.** Afirmar que não houve segundo envio, segunda gravação ou segundo evento logo depois do primeiro passa com uma duplicata atrasada. O teste espera o esperado e depois observa a contagem por um intervalo (`mailpittest.Exactly`), e a prova é uma mutação que produz o efeito atrasado e por fora do contador que o teste confere.
- **O teste confere estrutura:** `errors.Is`, ou `errors.As` e o campo `Reason`. Mudar a redação de uma mensagem não quebra teste.
- O teste de pânico recupera o `error` e confere também que nada foi gravado.
- Tabela quando os casos mudam só nos dados; uma função por comportamento quando o roteiro muda.

## Checklist

- [ ] Cada validação está no dono da informação que ela usa?
- [ ] Algum `any` + `switch` caberia em tipos ou métodos separados?
- [ ] Alguma informação tem duas fontes, ou algum dado derivável foi gravado?
- [ ] Alguma operação com vários desfechos sinaliza o desfecho por `error`, ou alguma função devolve mais de um `error`?
- [ ] Cada função que muda estado grava só depois de validar tudo?
- [ ] O nome de cada função diz o comportamento próprio dela?
- [ ] Cada erro que alguém trata é identificável por `errors.Is`/`As`, e cada teste confere estrutura?
- [ ] Cada arquivo agrupa um conceito, e cada método mora com o seu?
- [ ] Dois `bool` ou campos descrevem estados que não podem coexistir? Dois `switch` escolhem pela mesma chave?
- [ ] Cada erro traduzido para um sentinela mantém a causa?
- [ ] Cada decisão lê o relógio uma vez só?
- [ ] Cada entrada de fora tem limite de tamanho e validação própria? As flags do CLI valem em qualquer posição? Algum padrão de dev vale calado fora de dev?
- [ ] Cada query nova tem índice, com o `EXPLAIN` no PR?
- [ ] Cada cenário de "isso não acontece" observa uma janela, e uma mutação atrasada derruba o teste?

O porquê de cada regra, com as fontes (Effective Go, Code Review Comments, guias do Google e da Uber, stdlib): [`docs/research/go-code-guides.md`](../../../docs/research/go-code-guides.md). Consulte quando uma regra parecer não se aplicar ao caso.
