# ADR 0008: REST com sideloading para autoria e histórico

- **Status:** Proposto
- **Data:** 2026-10-27

## Contexto
A interface tem várias visões dos mesmos dados (lista de execuções, timeline, editor) e precisa de relações (passos, versões) sem N+1. Há um único cliente, mantido pelo mesmo time.

## Decisão
API REST com recursos normalizados e `include` de uma lista fechada. O servidor responde com `data` e `included` normalizados, resolvendo cada `include` com um `WHERE id IN (...)`. O cliente mantém um store normalizado e recompõe as relações na leitura.

## Alternativas consideradas
| Alternativa | Por que não |
|---|---|
| GraphQL | Seleção de campos por cliente não paga o custo (N+1 em resolvers de campo, autorização por campo, cache HTTP) com um único cliente |
| REST com objetos aninhados (`expand`) | Repete entidades no payload |
| Buscar relações uma a uma no cliente | N+1 na rede |

## Consequências
- **Positivas:** 1 + k queries por requisição, por construção; cache HTTP; autorização por rota.
- **Negativas:** a lista de `include` precisa ser mantida; cada loader aplica o filtro de tenant.
- **Como verificar:** teste que conta queries por requisição de listagem.
