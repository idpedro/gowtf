# ADR 0007: Registro de nós em tempo de compilação

- **Status:** Proposto
- **Data:** 2026-10-27

## Contexto
A engine deve ser extensível por tipos de nó (estilo microkernel), sem mudar o núcleo. O compilador precisa dos tipos de cada nó; a engine precisa dos executores.

## Decisão
Cada tipo de nó expõe uma `Spec` (config, tipos de entrada e saída, `Kind`) e um `Executor`, registrados explicitamente no `main`, no modelo do `database/sql` e dos módulos do Caddy.

## Alternativas consideradas
| Alternativa | Por que não |
|---|---|
| Pacote `plugin` da biblioteca padrão | Só Linux e macOS; exige a mesma versão do Go e das dependências |
| Processos separados (`hashicorp/go-plugin`) | Complexidade desnecessária enquanto não há plug-ins de terceiros |
| Registro via `init()` | Dependências dos executores ficam escondidas e difíceis de injetar em testes |

## Consequências
- **Positivas:** tipagem forte; adicionar um nó é um pacote e uma linha de registro.
- **Negativas:** um nó novo exige recompilar.
- **Como verificar:** guia "adicionar um tipo de nó" seguido por alguém sem contexto prévio.
