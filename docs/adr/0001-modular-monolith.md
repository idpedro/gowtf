# ADR 0001: Monólito modular com papéis de deploy

- **Status:** Proposto
- **Data:** 2026-10-27

## Contexto
O sistema tem domínios distintos (eventos, workflows, engine, nós, histórico) e cargas diferentes (a API recebe eventos e serve a interface; os workers executam passos). A engine precisa gravar o resultado de um passo e enfileirar o próximo na mesma transação.

## Decisão
Um único binário em Go, dividido em módulos com fronteiras verificadas no CI, subindo em papéis diferentes (`gowtf api`, `gowtf worker`, `gowtf migrate`). Cada módulo é dono das próprias tabelas, num schema do Postgres próprio.

## Alternativas consideradas
| Alternativa | Por que não |
|---|---|
| Microsserviços | Quebraria a transação entre fila e estado; custo operacional sem ganho real nesta escala |
| Monólito sem fronteiras | Acoplamento cresce sem controle; difícil extrair um módulo no futuro |

## Consequências
- **Positivas:** atomicidade entre fila e estado; deploy simples; workers escalam separadamente da API.
- **Negativas:** a disciplina de fronteiras depende de ferramenta e revisão.
- **Como verificar:** depguard no CI com regras de importação entre módulos; nenhum SQL de um módulo em tabelas de outro.
