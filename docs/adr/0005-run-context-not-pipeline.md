# ADR 0005: Contexto compartilhado entre nós; CloudEvents nas bordas

- **Status:** Proposto
- **Data:** 2026-10-27

## Contexto
Os nós precisam acessar o evento de entrada e saídas de passos anteriores, não só a saída do nó imediatamente anterior.

## Decisão
CloudEvents na entrada e na saída do sistema. Entre os nós, um `RunContext` com o gatilho imutável e as saídas separadas por `node_id`, persistido como um registro por passo. Cada nó declara o que lê por expressões.

## Alternativas consideradas
| Alternativa | Por que não |
|---|---|
| Pipeline: cada nó recebe e devolve um CloudEvent | Dados se perdem no caminho; exigiria mecanismos como `InputPath`/`ResultPath`/`OutputPath` |
| JSONB único por execução | Reescrita crescente; ramos paralelos se sobrescrevem |

## Consequências
- **Positivas:** nenhum dado se perde; histórico completo; propagação de tipos e carregamento seletivo possíveis.
- **Negativas:** o contexto é montado na leitura; exige limite de tamanho por saída.
- **Como verificar:** limite de tamanho aplicado; teste de ramos paralelos gravando sem conflito.
