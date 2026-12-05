# Glossário

| Termo | Significado |
|---|---|
| **ADR** | *Architecture Decision Record*: registro curto de uma decisão, com contexto, alternativas e consequências |
| **Claim** | Operação em que um worker pega um job da fila e recebe um lease e um fencing token |
| **Claim check** | Guardar um payload grande fora do fluxo e passar só uma referência |
| **CloudEvents** | Especificação da CNCF para o envelope de eventos |
| **Compilação** | Processo de publicação: valida o grafo, propaga tipos, checa expressões e gera o artefato compilado |
| **Dead letter** | Fila de quarentena para jobs ou eventos que não puderam ser processados |
| **Dead path elimination** | Marcar como `skipped` os passos de ramos não tomados, para o join e o sistema de tipos saberem |
| **Dominância** | X domina Y se todos os caminhos do gatilho até Y passam por X |
| **Dual write** | Gravar em dois sistemas sem um commit comum; antipadrão |
| **Fencing token** | Número que só cresce, concedido a cada claim; o recurso rejeita escritas com token antigo |
| **Fitness function** | Verificação automatizada de uma característica de arquitetura (no CI) |
| **Heartbeat** | Renovação periódica do prazo do lease enquanto o nó executa |
| **Idempotência** | Repetir uma operação produz o mesmo efeito que executá-la uma vez |
| **Join** | Nó que espera todos os ramos de entrada antes de seguir |
| **Lease** | Exclusividade temporária sobre um job, com prazo |
| **Lost update** | Duas transações leem o mesmo valor e uma escrita apaga a outra |
| **Microkernel** | Estilo com núcleo mínimo e plug-ins (os tipos de nó) |
| **Monólito modular** | Um binário dividido em módulos com fronteiras explícitas |
| **Nó compute** | Nó que só calcula sobre o que a execução já tem (gatilho e saídas dos passos). Roda inline, dentro do passo, sem virar job: `condition` |
| **Nó effect** | Nó que causa algo fora da engine (HTTP, e-mail). Vira job na fila, com retry e chave de idempotência |
| **Núcleo puro** | Lógica de decisão sem acesso a banco, fila ou rede (*functional core, imperative shell*) |
| **Outbox** | Tabela gravada na mesma transação da mudança, lida depois para publicar eventos |
| **Redrive** | Reabrir uma execução `failed` cujo job está na dead letter, do passo que falhou, com uma série nova de tentativas; decidido por uma pessoa (`gowtf redrive`) |
| **RunContext** | Estado de uma execução: gatilho, saídas por passo e metadados |
| **Sideloading** | Resposta com os dados principais e as relações em `included`, normalizadas |
| **SKIP LOCKED** | Cláusula do Postgres que pula linhas travadas por outras transações |
| **SSI** | *Serializable Snapshot Isolation*: implementação do `SERIALIZABLE` no Postgres |
| **Steady state** | Comportamento normal medido por invariantes, base dos experimentos de caos |
| **Write skew** | Duas transações leem um conjunto, decidem e escrevem linhas diferentes, violando uma regra entre elas |
| **Write-behind** | Gravar no cache e depois no banco; inadequado para estado durável |
