# ADRs

Registro das decisões de arquitetura. Cada ADR é curto: contexto, decisão, alternativas e consequências. Um ADR aceito não é editado; uma mudança de decisão gera um ADR novo que substitui o anterior.

| # | Decisão | Status |
|---|---|---|
| [0000](0000-template.md) | Template | — |
| [0001](0001-modular-monolith.md) | Monólito modular com papéis de deploy | Aceito |
| [0002](0002-postgres-queue.md) | Fila no Postgres com `SKIP LOCKED` | Aceito |
| [0003](0003-pure-engine-core.md) | Núcleo da engine como função pura | Aceito |
| [0004](0004-immutable-versions.md) | Versões imutáveis; execuções presas à versão | Proposto |
| [0005](0005-run-context-not-pipeline.md) | Contexto compartilhado entre nós; CloudEvents nas bordas | Proposto |
| [0006](0006-leases-and-fencing.md) | Transações curtas com lease, heartbeat e fencing token | Aceito |
| [0007](0007-compile-time-node-registry.md) | Registro de nós em tempo de compilação | Proposto |
| [0008](0008-rest-with-sideloading.md) | REST com sideloading para autoria e histórico | Proposto |
| [0009](0009-admin-tanstack-start.md) | Admin em TanStack Start, consumindo só a API pública | Aceito |
| [0010](0010-identity-module.md) | Módulo identity como dono de usuários, workspaces e API keys | Aceito |
| [0011](0011-uncertain-effect-per-node-type.md) | O tipo de nó decide o que fazer com um efeito incerto | Aceito |
