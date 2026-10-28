# ADR 0004: Versões imutáveis; execuções presas à versão

- **Status:** Proposto
- **Data:** 2026-10-27

## Contexto
Workflows são editados enquanto há execuções em andamento, inclusive paradas em esperas de dias. Schemas de evento também evoluem.

## Decisão
A publicação cria uma versão imutável e compilada do workflow. Cada execução fica presa à versão em que começou. Schemas de evento também são versionados e imutáveis; cada workflow fica preso à versão do evento que usa.

## Alternativas consideradas
| Alternativa | Por que não |
|---|---|
| Migrar execuções automaticamente | Não há destino óbvio quando o nó atual deixou de existir |
| Cancelar execuções ao editar | Perde trabalho |
| Bloquear edição com execuções ativas | Péssima experiência |

## Consequências
- **Positivas:** editar nunca quebra o que está rodando; versões são cacheáveis sem invalidação.
- **Negativas:** versões antigas convivem por um tempo; migração explícita fica como funcionalidade futura, com mapeamento de nós.
- **Como verificar:** teste que edita e publica um workflow com execuções em espera e confere que elas terminam na versão antiga.
