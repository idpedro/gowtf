# Notas de aprendizado

> Conceitos que valem revisão antes de implementar cada parte. As armadilhas aqui parecem razoáveis à primeira vista.

## Idempotência: a chave sozinha não evita o duplicado

O caso difícil: o provedor aceitou o efeito e o processo morreu antes de registrar. No retry, a chave diz "tentei", mas não diz se deu certo.

- Destino **aceita** chave de idempotência → mandar a mesma chave; o destino descarta o repetido.
- Destino **não aceita** → registrar `attempting` antes; no retry, consultar o destino, aceitar duplicar ou aceitar perder. Decidir por tipo de nó e documentar.

**Entrega exatamente uma vez não existe entre sistemas.** Existe "pelo menos uma vez" com o destino descartando duplicados.

## Join: problema de concorrência, não de backtracking

- O grafo **não** é cíclico: é um DAG, validado na publicação. Loops, se existirem, são um nó próprio com limite de iterações.
- O problema é a corrida entre dois workers terminando ramos ao mesmo tempo.
- Solução: `UPDATE ... SET arrived = arrived + 1 RETURNING`. Só quem vê `arrived = expected` segue.
- Ramos descartados por condição precisam avisar o join (*dead path elimination*).

## Versionamento: migrar não é automático

- Padrão: a execução fica na versão em que começou.
- "Reiniciar na versão nova" é seguro (cancela e dispara de novo).
- "Continuar no fluxo novo" é migração e exige **mapeamento explícito de nós**, validado antes. O nó onde a execução estava pode nem existir mais.

## Loops: filtrar o próprio workflow não basta

O loop entre dois workflows passa pelos dados. Nenhum dispara a si mesmo diretamente. A cadeia de causalidade (`root` + `depth`) em todos os eventos gerados por ações pega os dois casos. Rate limit é rede de segurança, não solução.

## Condições em SQL: o problema não é injection

Com queries parametrizadas, injection não é o risco. Os problemas: avaliar contra o estado atual do banco em vez do evento, não conseguir avaliar valores que não estão no banco, uma query por avaliação, acoplamento ao schema.

## `node:vm` não é sandbox

Qualquer "avaliar expressão do usuário" com `eval`, `new Function` ou `vm` é risco de segurança. Use uma AST com operadores fechados ou CEL.

## Outbox não elimina idempotência

A outbox garante que o evento só existe se a transação foi confirmada e que não se perde num crash. Mas a entrega continua **pelo menos uma vez**. Os consumidores continuam precisando ser idempotentes.

## Write-behind no estado da execução

Parece otimização, mas perde passos num crash, duplica efeitos e quebra a atomicidade entre resultado e próximo job. O banco é a fonte da verdade; cache só para o que é imutável.

## `context.Context` não é o estado da execução

O `context.Context` vive numa chamada (cancelamento, timeout, trace). O estado da execução vive no Postgres por dias. Singleton e memória não servem para esperas longas nem escalam.

## Heartbeat não incrementa o token

Só o claim incrementa. Heartbeat empurra o prazo; commit confere o token.

## Graceful shutdown não garante correção

Lease, fencing e idempotência garantem. O graceful shutdown reduz desperdício. Se ele for necessário para a correção, o design tem um problema.

## Codegen contra validação em tempo de execução

Codegen para schemas conhecidos em tempo de build (DTOs da API, tipos no SDK). JSON Schema validado em tempo de execução para schemas definidos pelo usuário. Vale em Go e em TypeScript.

## Seleção dinâmica de campos não é o que pesa

Tirar um campo escalar do payload economiza bytes. O que pesa são as relações. Antes de otimizar, descubra qual é a parte cara.

## Sideloading normalizado

Coletar os ids das relações de uma página e buscar em lote (ou receber `included` do servidor) elimina o N+1. Cuidados: filtro de tenant em cada loader, lista fechada de `include`, tamanho de URL (use POST se necessário), e recompor as relações **na leitura**, mantendo o store normalizado.

## Quando a escolha da tecnologia é prematura

Antes de uma escolha estrutural, responder por escrito:
1. Quem consome isso hoje, e quão diferentes são as necessidades?
2. Que problema concreto eu tenho hoje que a opção mais simples não resolve?
3. Que custo extra passo a pagar?
4. Quanto custa voltar atrás, ou adotar mais tarde?

E, quando a escolha é feita por causa de uma propriedade específica, **conferir que o código de fato usa essa propriedade**. Senão, fica só o custo.

## Riscos aceitos devem ficar visíveis

Uma decisão com risco (por exemplo, desligar uma verificação durante uma migração) precisa de registro: o que foi aceito, o impacto, quem decidiu e até quando. Sem isso, quem chega depois enxerga um bug, não uma decisão.

```go
// RISCO ACEITO (decisão do time, mês/ano): <o que foi desligado e por quê>.
// Impacto: <o que pode acontecer>. Ticket: <id>. Revisar até: <data>.
```
