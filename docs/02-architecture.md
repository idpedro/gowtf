# Arquitetura

## Estilo: monólito modular

Um único repositório e um único binário, dividido em módulos com fronteiras explícitas. Os módulos não são unidades de deploy: o mesmo binário sobe em papéis diferentes.

Por que não microsserviços: a fila e o estado das execuções precisam estar na **mesma transação** do Postgres (gravar o resultado de um passo e enfileirar o próximo de forma atômica). Separar em serviços quebraria isso sem nenhum ganho real. A escala diferente entre API e workers é resolvida com papéis de deploy, não com serviços separados. Detalhes em [ADR 0001](adr/0001-modular-monolith.md).

## Módulos

| Módulo | Épico | Responsabilidade |
|---|---|---|
| **identity** | The Lost Art of Keeping a Secret | Usuários, workspaces, membros e papéis, API keys; implementa a autenticação ([ADR 0010](adr/0010-identity-module.md)) |
| **events** | No One Knows | Registro de tipos de evento e schemas versionados; ingestão (validação, deduplicação); API do SDK |
| **workflows** | — | Rascunhos, publicação e o **compilador**: validação do grafo, propagação de tipos, checagem de expressões, versões imutáveis |
| **engine** | Go With the Flow | Casamento de gatilhos, execuções, fila, workers e o núcleo puro |
| **nodes** | Little Sister | Tipos de nó, cada um com duas faces: a **spec** (config, tipos de entrada e saída) e o **executor** |
| **history** | — | Modelo de leitura para a interface: timeline das execuções, métricas |
| **platform** | — | Infraestrutura: banco, HTTP, logs e tracing; `platform/auth` carrega o `Principal` (workspace + ator) no `context` |

Observações:
- **O editor é a interface, não o domínio.** No backend, o domínio é a autoria e compilação de workflows (`workflows`).
- **`nodes` é separado porque é usado por dois lados.** O compilador precisa da spec de cada nó, a engine precisa do executor. Se a spec morasse na engine, o compilador teria que importar a engine.
- **Logger não é domínio.** É infraestrutura (`log/slog`, OpenTelemetry) e fica em `platform`.

## Direção das dependências

```
            nodes
           ↗     ↖
  workflows ──→ events
       ↑           ↑
       └── engine ─┘
             ↑
          history

  identity    fora do grafo: ninguém importa, não importa ninguém
```

- `workflows` lê de `events` os schemas para compilar.
- `engine` lê de `workflows` as versões compiladas e consome de `events` os eventos ingeridos, pela outbox.
- `history` só lê os dados da engine.
- `identity` fica fora do grafo. Os módulos sabem quem chama e de qual workspace pelo `auth.Principal` no `context`, e o `internal/app` liga o `identity` como `auth.Authenticator`.
- **Sem ciclos.** Se um módulo precisar avisar algo a um módulo "acima", isso vai por evento, nunca por import.

## Regras do monólito modular

1. **Cada módulo é dono das próprias tabelas.** Um schema do Postgres por módulo (`events.*`, `workflows.*`, `engine.*`). Um módulo nunca faz SQL nas tabelas de outro; ele chama a API Go do outro módulo.
2. **Comunicação por interfaces pequenas, declaradas por quem consome.** Exemplo: a engine declara `type VersionLoader interface { Load(ctx context.Context, id string) (CompiledVersion, error) }` e o módulo `workflows` implementa. Nada da cerimônia de `Interface` + `Implementation` para cada service.
3. **Eventos entre módulos passam pela outbox**, na mesma transação da mudança que os gerou.
4. **Tudo que pertence a um workspace tem `workspace_id`**, e toda query filtra por ele, lido do `auth.Principal`.
5. **As fronteiras são verificadas no CI**, não só combinadas (veja abaixo).

## Papéis de deploy

```
gowtf api       # HTTP: ingestão, autoria, history, autocomplete
gowtf worker    # pool de workers da engine
gowtf migrate   # migrations
gowtf redrive   # comando de operação: reabre uma execução que falhou (--workspace <id> <run-id>)
```

Os workers escalam separadamente da API, sem dividir o código em serviços.

## Layout em Go

```
cmd/gowtf/                    # main: escolhe o papel (api | worker | migrate) ou o comando (redrive)
internal/
  app/                        # composition root: abre um pool por módulo e liga as facades
  modules/
    <módulo>/                 # identity, events, workflows, engine, history
      module.go               # Schema, Migrations(), Deps, New(), Health(), Routes()
      <módulo>.go             # Facade e tipos do contrato, quando outro módulo precisar
      migrations/             # goose, dentro do schema do módulo
      queries/                # entrada do sqlc (a partir do M3)
      internal/               # agregados; o compilador barra import de fora do módulo
        <agregado>/
        store/                # gerado pelo sqlc
    engine/internal/kernel/   # núcleo puro (ADR 0003)
    nodes/                    # microkernel de nós, sem estado (ADR 0007)
  platform/                   # infra sem regra de negócio: config, database, httpx, logx, auth
pkg/sdk/                      # SDK público em Go (Make It wit Chu)
web/                          # admin em TanStack Start (ADR 0009)
tools/                        # go.mod só das ferramentas (task, golangci-lint, goose, sqlc)
scripts/verify-boundaries.sh  # sondas que provam que as regras de arquitetura rejeitam violações
```

As fronteiras são garantidas em três camadas:

1. **Compilador:** o `internal/` de cada módulo só é importável de dentro do próprio módulo. Outro módulo enxerga apenas o pacote raiz (facade e tipos do contrato).
2. **`depguard`** (`.golangci.yml`): direção das dependências entre módulos, `identity` isolado, `platform` sem módulos de negócio, `kernel` sem I/O, sem log e sem importar outros módulos, `pkg/sdk` sem tipos internos.
3. **`forbidigo`:** o `kernel` não lê o relógio (`time.Now` e companhia).

O `task arch:verify` coloca arquivos que violam as regras principais (uma sonda por tipo de regra, não uma por par de módulos) e exige que o lint ou o build quebre. Se uma regra parar de funcionar, o CI fica vermelho.

Como construir um módulo e um agregado: [conventions/modules.md](conventions/modules.md).

## Estilo dos nós: microkernel

O registro de nós segue o estilo **microkernel**: um núcleo mínimo (a engine) mais plug-ins (os tipos de nó). O registro é feito em **tempo de compilação**, no modelo do `database/sql` e dos módulos do Caddy. Detalhes em [05 · Nós e sistema de tipos](05-nodes-and-type-system.md) e [ADR 0007](adr/0007-compile-time-node-registry.md).

O pacote `plugin` da biblioteca padrão é evitado: só funciona em Linux e macOS e exige exatamente a mesma versão do Go e das dependências. Se um dia houver plug-ins de terceiros, o caminho é processos separados com o `hashicorp/go-plugin`.

## Comunicação entre os nós: contexto, não pipeline

Os nós **não** passam payloads um para o outro em cadeia (estilo *pipes and filters*). Eles leem de um **contexto compartilhado** da execução, com as saídas separadas por passo, no modelo do GitHub Actions e do Temporal. CloudEvents fica só nas bordas (entrada e saída). Detalhes em [04 · Engine](04-engine.md) e [ADR 0005](adr/0005-run-context-not-pipeline.md).

```
SDK / webhook
    │  CloudEvent (borda de entrada): valida o envelope e o data, deduplica por source+id
    ▼
RunContext { trigger, steps{}, meta }
    │  cada nó lê do contexto com expressões e escreve em steps[node_id]
    ▼
ação "emitir evento" / webhook de saída
       CloudEvent (borda de saída), com extensões de causalidade e traceparent
```

## API HTTP

- **Ingestão:** `POST /events` em CloudEvents (estruturado ou binário).
- **Autoria e histórico:** REST com recursos normalizados e *sideloading* por uma lista fechada de `include`:

```
GET /runs?workflow_id=...&include=steps,workflow_version
```

```json
{
  "data": [{ "id": "run_1", "status": "completed", "workflowVersionId": "v_3" }],
  "included": {
    "workflowVersions": { "v_3": { "number": 3 } },
    "steps": { "st_1": { "runId": "run_1", "nodeId": "notify", "status": "completed" } }
  },
  "nextCursor": "..."
}
```

- O servidor recebe a requisição inteira de uma vez, então cada `include` vira um `WHERE id IN (...)`: 1 + k queries, sem N+1.
- A lista de `include` é fechada (cada um com seu loader e o filtro de tenant), para não virar uma superfície de consulta arbitrária.
- O cliente mantém um store normalizado e resolve as relações na hora de ler.

## Cache

- **Cachear apenas o que é imutável:** versões compiladas de workflow e versões de schema. Um LRU em memória por `version_id`, que nunca precisa ser invalidado.
- **Nunca usar write-behind no estado das execuções.** O banco é a fonte da verdade. Detalhes em [04 · Engine](04-engine.md#performance).
