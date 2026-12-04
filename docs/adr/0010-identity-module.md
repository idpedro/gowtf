# ADR 0010: Módulo identity como dono de usuários, workspaces e API keys

- **Status:** Aceito
- **Data:** 2026-12-03

## Contexto
Todo workflow, tipo de evento e execução pertence a um workspace, e todo pedido à API vem de alguém: uma pessoa no admin ou um produto com uma API key. A primeira versão da arquitetura colocava "auth e tenancy" em `platform`, mas workspace, usuário, papel no workspace e API key são conceitos de negócio, com regras e tabelas próprias. Em `platform` eles ficariam sem dono, e `platform` passaria a ter regra de negócio.

## Decisão
Um módulo `identity`, com schema próprio, é dono de **usuários, workspaces, membros (usuário + workspace + papel) e API keys**. Ele fica fora do grafo de workflows: não importa nenhum módulo e nenhum módulo o importa.

Os outros módulos sabem quem está chamando por um tipo neutro em `platform/auth`:

- `auth.Principal` (workspace + ator, que pode ser um usuário ou uma API key) vai no `context` da requisição.
- `auth.Authenticator` é uma interface em `platform/auth`. O `identity` a implementa, e o `internal/app` liga as duas e envolve as rotas com `auth.Require`.
- Toda tabela de outro módulo que pertence a um workspace tem a coluna `workspace_id` (ID simples, sem foreign key) e toda query filtra por ela.

## Alternativas consideradas
| Alternativa | Por que não |
|---|---|
| Tenancy em `platform` | Regra de negócio sem dono num pacote de infraestrutura |
| Módulos importando a facade do `identity` | Todo módulo passaria a depender do `identity` só para saber o workspace, e qualquer mudança nele recompilaria e afetaria o sistema inteiro |
| Provedor externo (Auth0, Clerk) desde o início | Dependência paga e externa para algo que o MVP resolve com pouco código; continua possível como um `Authenticator` novo |

## Consequências
- **Positivas:** `identity` pode virar serviço próprio trocando só o `Authenticator`. Os outros módulos testam com um `Principal` montado na mão, sem banco de identidade.
- **Negativas e riscos aceitos:** isolamento entre workspaces depende de todo repositório filtrar por `workspace_id`. Row Level Security no Postgres fica como reforço depois do MVP.
- **Como verificar:** o `depguard` barra imports do `identity` em qualquer módulo e imports de qualquer módulo no `identity`, com sondas em `scripts/verify-boundaries.sh`. Teste de integração por repositório: um registro de outro workspace nunca volta.
