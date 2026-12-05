# Confiabilidade e caos

> As garantias da engine são afirmações. Os experimentos de caos são a prova.

## Garantias

| Garantia | Mecanismo |
|---|---|
| Cada passo é executado **pelo menos uma vez** | Lease com expiração e reclaim |
| O estado interno nunca é gravado em duplicidade | Fencing token no commit |
| Efeitos externos **efetivamente uma vez** quando o destino aceita chave de idempotência (`http`, regra `Resend`) | Chave `run_id:node_id` em toda tentativa |
| Efeitos que não podem repetir (`send_mail`, regra `Fail`) saem **no máximo uma vez** sem decisão humana, com um servidor que segue a RFC 5321, e a dúvida fica visível: a execução falha, o job vai para a dead letter e espera uma pessoa | Tentativa registrada antes do efeito; o próximo claim falha o passo sem executar; o erro depois do efeito volta como `nodes.Uncertain` e tem o mesmo desfecho ([ADR 0011](adr/0011-uncertain-effect-per-node-type.md)) |
| Uma execução que desistiu continua do passo que falhou, por decisão de uma pessoa | Redrive da dead letter |
| Resultado de um passo e próximo job são gravados juntos ou não são gravados | Fila no mesmo Postgres, mesma transação |
| Eventos de entrada não são processados em duplicidade | Deduplicação por `source` + `id` |
| Execuções em andamento não mudam de versão | Execução presa à versão publicada |
| Esperas longas não ocupam memória | Job com `run_at` futuro |
| Loops entre workflows são interrompidos | Causalidade com profundidade máxima |

**O que a engine NÃO garante:** ordem global entre eventos; exatamente uma vez em destinos que não aceitam idempotência (um `send_mail` incerto pode ter saído ou não, e o redrive dele pode duplicar o e-mail, que é o risco aceito por quem reabre); latência baixa.

## Estado estável (*steady state*)

Invariantes verificáveis depois de qualquer experimento:

1. Toda execução termina em `completed` ou `failed`. Nenhuma fica presa.
2. Cada efeito colateral aparece no máximo uma vez por chave de idempotência sem redrive (verificado contando no Mailpit as mensagens com o `Message-ID` da execução, que vem da chave).
3. Cada nó de uma execução tem no máximo um `step_execution` concluído.
4. A latência p99 entre o fim de um passo e o início do próximo fica abaixo do limite definido.

## Experimentos

| Experimento | Hipótese | Ferramenta |
|---|---|---|
| `kill -9` em workers no meio de passos | Execuções continuam sem duplicar efeitos | script + Docker |
| `SIGSTOP` num worker por mais tempo que o lease, depois `SIGCONT` | O fencing token impede o commit duplo | `kill -STOP` / `kill -CONT` |
| SIGTERM durante carga | Drenagem dentro do prazo, jobs não começados voltam para a fila | `docker stop` |
| SIGKILL durante carga | A correção não depende do graceful shutdown | `docker kill` |
| Reiniciar o Postgres durante carga | Workers reconectam, nada se perde | `docker restart` |
| Latência e queda no SMTP | Retries com backoff, sem e-mails duplicados | [Toxiproxy](https://github.com/Shopify/toxiproxy) |
| Mesmo evento enviado 3 vezes | Deduplicação por `source` + `id` | SDK |
| Payload malformado em massa | Vai para a fila de inválidos, a engine não cai | script de carga |
| Dois ramos terminando ao mesmo tempo, em repetição | O join fecha exatamente uma vez | teste de integração com `-race` |

## Testes que simulam o caos sem esperar o caos

- **Fencing:** o worker A pega o job (token 7); o teste força a expiração do lease; o worker B pega (token 8) e faz o commit; o commit do A deve retornar `ErrLeaseLost`, e deve existir um único `step_execution` e um único próximo job.
- **E-mail com o worker morto (a prova do M4):** o worker A envia ao Mailpit e trava antes de gravar, como num `kill -9`; o teste vence o lease, e o worker B pega o job. O executor não roda de novo, o Mailpit tem exatamente uma mensagem com o `Message-ID` da execução, e a execução termina `failed` com o motivo de efeito incerto. Depois do redrive, são duas mensagens e a execução termina `completed` (`internal/modules/engine/sendmail_test.go`).
- **SMTP que cai depois de receber a mensagem:** um servidor falso em processo (`sendmailtest.Server`) derruba a conexão depois do ponto final do `DATA`; o servidor recebe a mensagem uma vez, o passo falha sem retry com o motivo de efeito incerto, e o job fica na dead letter. Depois do redrive, o servidor recebeu dois `DATA` e a execução termina `completed`.
- **Join:** muitas goroutines terminando ramos simultaneamente, em laço, com `go test -race`.
- **Shutdown:** com jobs em andamento, cancelar o `sigCtx` e verificar que nenhum job novo é pego, que os em andamento terminam e que os não começados voltam para `pending` sem gastar tentativa.
- **Tempo:** testes de Wait e backoff com tempo falso (o núcleo puro recebe o "agora" como parâmetro).
- **Integração com Postgres real:** `testcontainers-go`.

## Automação

- Uma suíte de caos que roda sob demanda (e, idealmente, num job do CI), com o **verificador de invariantes** no final.
- Uma demo gravada: matar o worker no meio de uma execução e mostrar que nada se perde nem se duplica.

## Template de relatório de game day

```markdown
# Game day: <título>

- **Data:**
- **Hipótese:** <o que esperamos que aconteça>
- **Estado estável:** <invariantes e métricas observadas>
- **Experimento:** <o que foi feito, com qual raio de impacto>
- **Resultado:** <o que aconteceu de fato>
- **Invariantes:** <quais se mantiveram, quais foram violados>
- **Ações:** <correções, novos testes, mudanças na documentação>
```

## Template de postmortem (sem culpados)

```markdown
# Postmortem: <título>

- **Resumo:** <uma frase>
- **Impacto:** <o que quebrou, por quanto tempo>
- **Linha do tempo:**
- **Causa raiz:**
- **Por que não foi detectado antes:**
- **O que funcionou bem:**
- **Ações:** <com responsável e prazo>
```
