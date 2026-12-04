# Cards

Um card do Linear é escrito na visão de quem pede (um PO): uma pessoa que pega o card do zero, sem a conversa que o gerou, entende o que construir e por quê. O agente que implementa recebe o mesmo card.

**Por quê:** num experimento com o PED-16 (quatro agentes com o card antigo, dois com o card reescrito, avaliados por juízes cegos), o card antigo levou três de quatro implementações aos mesmos erros, todos em pontos ambíguos do texto. Com o card reescrito, as duas cumpriram tudo, com ou sem as regras de código carregadas. O card é a alavanca de qualidade.

## Estrutura

1. **Título:** o resultado para quem usa, não a tarefa técnica. "Uma falha passageira num serviço externo não derruba mais a execução", e não "effect com erro transitório é tentado de novo com backoff".
2. **Objetivo:** o porquê, ligado ao requisito do [PRD](../01-prd.md) (EN-4, ND-2...).
3. **O problema hoje:** um caso concreto do que acontece.
4. **Para quem:** as personas do PRD, no formato *quero… para…*.
5. **Casos de uso:** cenários em Gherkin (`Dado` / `Quando` / `Então`). São os critérios de aceite.
6. **Regras e decisões:** cada uma com o porquê. O termo técnico é explicado na primeira vez que aparece ou aponta para o [glossário](../glossary.md).
7. **Fora de escopo:** com o motivo, ou o card que cobre.
8. **Onde começar:** os arquivos de entrada e a leitura.
9. **Depende de** e **Pronto quando**.
10. **Agent notes** (seção recolhida `+++ Agent notes`): o detalhe técnico e as decisões de desenho.

## Regras

- **Todo requisito de comportamento vira cenário.** No mesmo experimento, "tudo na mesma transação" ficou só como regra, e nenhuma implementação escreveu o teste.
- **As decisões de desenho entram nas Agent notes como decisão concreta daquele card**, decididas com a skill [`write-go`](../../.claude/skills/write-go/SKILL.md). Por exemplo: "a chave é calculada de `run_id` e `node_id` por uma função só; nenhuma coluna nova". A regra genérica ("uma informação, uma fonte") não basta: os agentes a ignoraram ou a leram mal.
- **Nenhuma linha contradiz outra.** "O kernel não muda" e "use a chave que o kernel calcula" no mesmo card levaram três de quatro implementações a tocar o kernel.
- **Pergunta em aberto aparece como pergunta**, marcada como bloqueante ou não, com as opções. Não fica escondida no meio de uma lista.
