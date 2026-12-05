# Ambiente, configuração e infra local

## Variáveis de ambiente

- Um `.env` na raiz alimenta o Docker Compose (interpolação), o Taskfile (`dotenv`) e o admin (`GOWTF_*`). A API só lê o `.env` quando roda pelo `task`; o binário sozinho lê apenas o ambiente do processo. O `.env.example` espelha as chaves; `task setup` copia.
- Toda variável é um campo do `Config` em `internal/platform/config`, com tags do [`caarlos0/env`](https://github.com/caarlos0/env): `env:"NOME"`, `envDefault`, e `required,notEmpty` para o que não tem default.
- Tipo é resolvido pela lib (`time.Duration`, `slog.Level`, qualquer `encoding.TextUnmarshaler`). Valor com conjunto fechado vira um tipo com `UnmarshalText` (veja `LogFormat`). Faixa de valores (positivo, máximo) fica em `validate()`.
- O processo valida no boot, lista **todas** as variáveis inválidas de uma vez, pelo nome da variável, e se recusa a subir.
- Só o `platform/config` lê o ambiente. O resto recebe um `config.Config`. `config.Load` recebe um mapa, então os testes não mexem no ambiente do processo.
- Variável específica de um módulo leva o nome dele como prefixo (`ENGINE_LEASE_TTL`).
- Variável que desliga uma proteção (`NODES_HTTP_ALLOW_PRIVATE_NETWORKS`) tem a proteção ligada como padrão, fica com o valor seguro no `.env.example` e, quando desligada, gera um aviso no log na subida do processo que depende da proteção (o worker, no caso do nó `http`). Quem copia o `.env.example` para um servidor não abre um buraco sem saber, e quem liga a variável vê o aviso no log.
- Variáveis do admin começam com `GOWTF_` e são lidas pelo `vite.config.ts` a partir da raiz.
- **Variável só de teste fica fora do `Config`.** O processo não a lê; quem lê é o helper de teste: o `MAILPIT_URL` (a API web do Mailpit, onde o teste confere o que chegou) é lido só pelo `mailpittest`. Ela fica no `.env.example` com o valor de dev, para o `task test` rodar esses testes em vez de pular, e no `env` do CI. Pôr no `Config` faria o processo validar e carregar algo que ele nunca usa.
- **O helper de teste lê do ambiente também as variáveis do `Config` de que precisa**, com o mesmo nome: `databasetest` lê `DATABASE_URL`, e `mailpittest` lê `NODES_SMTP_ADDR` (para onde o teste manda). Sem elas, o teste é pulado na máquina de quem desenvolve. O `mailpittest` falha em vez de pular quando a variável `CI` está definida (o GitHub Actions a define como `true` em todo job), porque é ele que prova o M4, e uma prova pulada sem aviso passaria por verde.

## Infra local

`task infra:up` sobe Postgres e Mailpit (`compose.yaml`) e espera os healthchecks. As portas ficam em `127.0.0.1` e fogem do padrão, para rodar ao lado de outros projetos:

| Serviço | Porta |
|---|---|
| Postgres | `56432` |
| Mailpit SMTP / web | `51025` / `58025` |
| API | `8080` |
| Admin | `3000` |

`task infra:down -- -v` apaga o banco.

## Ferramentas

As ferramentas de desenvolvimento vivem em `tools/go.mod` e rodam com `go tool -modfile=tools/go.mod <tool>`. Elas ficam num módulo separado para não encher o `go.mod` da aplicação com centenas de dependências indiretas. Para atualizar uma: `cd tools && go get -tool <pacote>@<versão>`.
