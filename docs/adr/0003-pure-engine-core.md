# ADR 0003: Núcleo da engine como função pura

- **Status:** Proposto
- **Data:** 2026-10-27

## Contexto
A lógica de "o que fazer em seguida" (ramos, condições, esperas, retries, joins) é a parte mais sujeita a bugs e precisa ser testada exaustivamente.

## Decisão
`Advance(graph, run, input, now) → (run, []Command)` sem acesso a banco, fila, rede ou relógio (o "agora" entra como parâmetro). Uma camada externa executa os comandos e persiste.

## Alternativas consideradas
| Alternativa | Por que não |
|---|---|
| Lógica dentro dos services, com pgx direto | Testes lentos e cheios de mocks |
| Testes E2E como estratégia principal | Lentos e instáveis; ficam como complemento |

## Consequências
- **Positivas:** testes de tabela rápidos, sem mocks; simulação de execuções sem efeitos colaterais sai quase de graça.
- **Negativas:** exige disciplina para não vazar efeitos para dentro do núcleo.
- **Como verificar:** o pacote do núcleo não importa `pgx` nem `net/http` (depguard) e não chama `time.Now` (forbidigo).
