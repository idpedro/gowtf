# gowtf

Engine de workflow orientada a eventos, em Go: monólito modular com um schema do Postgres por módulo, fila no Postgres e núcleo puro. Admin em `web/` (TanStack Start).

- Código, nomes de teste, logs e mensagens de erro em inglês. Documentação em `docs/` em português.
- Sem comentários no código, a menos que sejam extremamente necessários: um comportamento não óbvio que o nome e a estrutura não conseguem mostrar. O porquê das decisões vai nos ADRs e em `docs/`, não no código.
- Testes entram na mesma mudança que o código que eles cobrem.
- Ferramentas são `go tool -modfile=tools/go.mod <tool>`; nunca instale task, golangci-lint, goose ou sqlc globalmente. Rode tudo pelo `task` (`task --list`).
- Antes de terminar uma mudança: `task check`.

Leia antes do trabalho correspondente:

- [docs/02-architecture.md](docs/02-architecture.md): módulos, direção das dependências, layout e como as fronteiras são verificadas.
- [docs/conventions/code.md](docs/conventions/code.md): sempre que escrever ou revisar código Go. Responsabilidade por dono, nomes, arquivos, erros e testes, com o checklist de revisão.
- [docs/conventions/modules.md](docs/conventions/modules.md): criar ou mudar um módulo, um agregado, uma migration ou uma chamada entre módulos.
- [docs/conventions/environment.md](docs/conventions/environment.md): variável de ambiente nova, `platform/config`, infra local.
- [docs/conventions/web.md](docs/conventions/web.md): qualquer mudança no admin.
- [docs/adr/](docs/adr/): antes de contrariar uma decisão registrada. Mudar uma decisão gera um ADR novo; ADR aceito não é editado.

Quando uma convenção nova for combinada, registre-a no arquivo correspondente em `docs/conventions/`, com o motivo.
