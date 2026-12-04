# Admin (`web/`)

TanStack Start, React, Tailwind v4, Vite, TanStack Query e Biome. Por que o admin existe e o que ele não pode fazer: [ADR 0009](../adr/0009-admin-tanstack-start.md).

## Layout

```
src/
├── routes/                 # arquivos de rota finos: montam a tela a partir de features
├── features/<feature>/     # queries e componentes de uma tela, com o nome do módulo do backend
│   ├── <recurso>.ts        # tipos da resposta + queryOptions
│   └── <recurso>-*.tsx     # componentes
└── lib/                    # infraestrutura sem regra de negócio (cliente da API)
```

- Uma feature por módulo do backend (`events`, `workflows`, `runs`), mais `system` para a saúde da API.
- Chamada de rede só via `lib/api.ts`, sempre para `/api/*`. O proxy do Vite encaminha para a API em Go.
- Dado do servidor vive no TanStack Query (`queryOptions` exportado da feature). Estado local de tela fica em `useState`.
- Imports internos usam `#/` (`#/lib/api`).

## Regras

- O admin só fala com a API pública. Se falta um endpoint, ele entra na API, não num atalho no admin.
- Os tipos das respostas espelham o contrato da API. Quando a API ganhar OpenAPI, eles passam a ser gerados.
- `pnpm check` (Biome + `tsc`) e `pnpm build` rodam no CI.
