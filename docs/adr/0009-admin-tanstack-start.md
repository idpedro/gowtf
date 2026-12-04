# ADR 0009: Admin em TanStack Start, consumindo só a API pública

- **Status:** Aceito
- **Data:** 2026-12-03

## Contexto
Para montar e testar workflows, é preciso uma interface: editor de grafo, disparo de eventos de teste e timeline das execuções. A engine é a estrela do projeto, então o admin precisa sair barato e não pode virar uma segunda fonte de regra de negócio.

## Decisão
O admin fica em `web/`, com TanStack Start, React, Tailwind v4 e Vite. Ele fala com a engine **só pela API HTTP pública**, a mesma que um cliente externo usaria. Em desenvolvimento, o Vite encaminha `/api/*` para a API em Go, então não há CORS para configurar.

## Alternativas consideradas
| Alternativa | Por que não |
|---|---|
| Next.js | Mais acoplado ao próprio runtime e à Vercel; o roteamento tipado do TanStack Router encaixa melhor com contratos tipados |
| SPA com Vite + TanStack Router, sem Start | Perde SSR e server functions, que serão úteis para guardar a API key do admin fora do navegador |
| Templates em Go (`html/template` + htmx) | O editor de grafo (React Flow) exige React de qualquer forma |
| Admin lendo o Postgres direto | Furaria o isolamento de estado dos módulos (ADR 0001) e esconderia lacunas da API |

## Consequências
- **Positivas:** o admin exercita a API como um cliente real; toda lacuna da API aparece no admin.
- **Negativas e riscos aceitos:** um segundo toolchain (Node, pnpm) no repositório e no CI.
- **Como verificar:** o admin não tem `DATABASE_URL` nem dependências de banco; o job `web` do CI roda `pnpm check` e `pnpm build`.
