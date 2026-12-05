# ADR 0011: O tipo de nó decide o que fazer com um efeito incerto

- **Status:** Aceito
- **Data:** 2026-12-05 (aceito com o M4)

## Contexto
Um effect pode acontecer sem que a engine saiba. O worker envia o e-mail, o servidor aceita, e o processo morre antes de gravar o passo; ou a conexão cai depois de o worker mandar a mensagem inteira e antes de o servidor responder. A tentativa registrada antes do efeito ([04 · Engine](../04-engine.md#tentativas-e-efeito-incerto)) mostra que algo pode ter acontecido, mas não diz o quê.

Os destinos se dividem em dois grupos:

- **Reconhecem a repetição:** uma API que aceita `Idempotency-Key` descarta a segunda chamada com a mesma chave. Repetir é seguro.
- **Não reconhecem:** o SMTP não tem chave de idempotência que o servidor respeite, e um e-mail entregue não volta. Repetir pode duplicar o efeito, e o cliente final vê dois e-mails.

O PRD pede que "um e-mail não seja enviado duas vezes por causa de um retry". O M4 fecha quando um `kill -9` no meio de um `send_mail` não gera e-mail duplicado no Mailpit.

## Decisão
Cada tipo de effect declara na `Spec` o que a engine faz quando encontra uma tentativa sem resultado: `nodes.Resend` executa de novo com a mesma chave de idempotência (pelo menos uma vez); `nodes.Fail` falha o passo sem chamar o executor e manda o job para a dead letter (no máximo uma vez, com a falha visível). Reenviar um `Fail` é decisão de uma pessoa, pelo redrive.

- `http` declara `Resend`: toda chamada leva `Idempotency-Key`.
- `send_mail` declara `Fail`: na dúvida, não reenvia.
- A regra cobre só a tentativa sem resultado. Um erro devolvido pelo executor continua passageiro, a menos que ele diga o contrário, então o executor de um nó `Fail` devolve `nodes.Permanent(err)` para todo erro que pode vir depois de o efeito acontecer. No `send_mail`, é qualquer erro depois do ponto final do `DATA` que não seja uma resposta 4xx ou 5xx do servidor (`sendmail.ErrUncertainDelivery`).

## Alternativas consideradas
| Alternativa | Por que não |
|---|---|
| Quem monta o workflow decide, por passo | Quem monta não sabe se o destino reconhece a repetição; quem sabe é o tipo de nó. Uma opção errada no editor duplica e-mails sem ninguém perceber. Se aparecer um caso real em que o mesmo tipo precisa das duas regras, a opção pode entrar depois, com o padrão vindo do tipo |
| Sempre repetir (pelo menos uma vez para tudo) | É o que a fila entrega de graça, e é o que o PRD proíbe para e-mail: o cliente final recebe duas vezes |
| Sempre falhar (no máximo uma vez para tudo) | Um `http` com chave de idempotência pararia esperando uma pessoa num caso em que repetir é seguro, e o operador teria trabalho manual a cada deploy que interrompe uma chamada |
| Outbox ou 2PC com o servidor de e-mail | O SMTP não participa de transação nem tem um "prepare" que dê para desfazer. Uma outbox só move a incerteza para quem a esvazia: o processo que entrega pode morrer do mesmo jeito entre o aceite do servidor e a marcação de enviado |
| Consultar o servidor antes de repetir (pelo `Message-ID`) | O SMTP não tem consulta. Alguns provedores por API têm, mas cada um do seu jeito; fica para quando um nó precisar |

## Consequências
- **Positivas:**
  - A garantia do `send_mail` é no máximo uma vez, e a falha fica visível: a execução termina `failed` com o motivo de efeito incerto e o job fica na dead letter.
  - O `Message-ID` é derivado da chave de idempotência (`run_id:node_id`), igual em todas as tentativas, então dá para achar a mensagem no servidor e contar duplicatas.
  - Um tipo de nó novo escolhe a regra junto com o resto da `Spec`; um effect sem regra não sobe.
- **Negativas e riscos aceitos:**
  - **O reenvio pelo redrive é risco aceito.** Quem reabre uma execução que parou por efeito incerto afirma que o efeito pode ser repetido. Se o primeiro e-mail tinha saído, o cliente recebe dois, com o mesmo `Message-ID`.
  - **A regra `Fail` não cobre erro passageiro.** O retry continua valendo, e um executor que classificar como passageiro um erro posterior ao efeito duplica o efeito. A classificação do pós-envio como definitivo é parte do contrato de um nó `Fail`, e cada executor precisa de um teste para ela.
  - **A entrega incerta vista pelo executor não é reabrível pelo redrive.** Ela volta como erro definitivo (`nodes.Permanent`), o job termina `done`, e o redrive só reabre job na dead letter. Só a incerteza vista pela engine (o worker que morreu) chega à dead letter. Para reenviar no primeiro caso, hoje, é preciso disparar a execução de novo.
  - **Sem autenticação nem TLS no SMTP.** O `send_mail` fala SMTP sem `AUTH` e sem `STARTTLS`, porque o Mailpit não pede. Em produção, o servidor de `NODES_SMTP_ADDR` precisa ser um relay que aceite o worker sem credencial numa rede confiável, até o nó ganhar as duas coisas.
  - **Pelo menos uma vez continua possível com `Resend`** num destino que diz aceitar a chave e não a respeita. A engine confia no tipo de nó.
- **Como verificar:**
  - `TestAWorkerThatDiesAfterSendingDoesNotSendTheMailAgain` (no `engine`): o worker A envia ao Mailpit e trava antes de gravar, o lease vence, o worker B pega o job; o executor roda uma vez, o Mailpit tem uma mensagem com o `Message-ID` da execução, e a execução termina `failed` com o motivo de efeito incerto.
  - `TestARedriveSendsTheUncertainMailAgainWithTheSameMessageID`: depois do redrive, o Mailpit tem duas mensagens com o mesmo `Message-ID`, e a execução termina `completed`.
  - `TestAMailTheServerMayHaveTakenIsNotSentAgain`: a conexão cai depois do ponto final do `DATA`; o servidor recebe a mensagem uma vez, e o passo falha sem retry.
  - M10: o experimento de latência e queda no SMTP com Toxiproxy.
