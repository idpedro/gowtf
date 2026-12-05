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
- A regra vale para as duas formas de incerteza: a tentativa sem resultado, que a engine encontra quando o worker morre, e o erro incerto, que o executor devolve. Um erro devolvido pelo executor continua passageiro, a menos que ele diga o contrário: `nodes.Permanent(err)` diz que o efeito não aconteceu e que repetir dá o mesmo erro; `nodes.Uncertain(err)` diz que o efeito pode ter acontecido e que o executor não tem como saber. O erro incerto segue a regra do nó: num `Resend` é passageiro, porque repetir é seguro por definição; num `Fail` o passo falha com o motivo `worker.UncertainEffect`, a tentativa fecha como `uncertain` e o job vai para a dead letter, exatamente como no worker que morreu.
- O executor de um nó `Fail` devolve `nodes.Uncertain(err)` para todo erro que pode vir depois de o efeito acontecer. No `send_mail`, é qualquer erro depois do ponto final do `DATA` que não seja uma resposta 4xx ou 5xx do servidor, e também a resposta que já estava no buffer antes do ponto final, de um servidor fora do padrão (`sendmail.ErrUncertainDelivery`).
- **Um 4xx ao ponto final é passageiro.** Pela RFC 5321, 4xx é uma falha temporária: o servidor não ficou com a mensagem. É o único reenvio automático possível depois de uma entrega, e é um risco aceito: um servidor que responde 4xx e entrega mesmo assim duplica o e-mail. Tratar o 4xx como incerto mandaria para uma pessoa toda recusa temporária comum (greylisting, caixa cheia, servidor sobrecarregado), que é o caso que o retry existe para resolver.
- **O envio tem prazo de 30s** (`sendmail.DefaultTimeout`), contra os até 10 minutos que a RFC 5321 (4.5.3.2.6) recomenda para esperar a resposta ao ponto final. Um servidor mais lento que isso vira entrega incerta: vai para a dead letter e fica para decisão humana. É aceitável porque o efeito não duplica nem some em silêncio, só para e espera; porque um relay saudável responde ao ponto final em segundos; e porque esperar 10 minutos não traria a certeza de volta: o worker seguraria um slot e o lease todo esse tempo, e um deploy, com o prazo de desligamento de 25s, cortaria a espera e deixaria a tentativa incerta do mesmo jeito.

## Alternativas consideradas
| Alternativa | Por que não |
|---|---|
| Quem monta o workflow decide, por passo | Quem monta não sabe se o destino reconhece a repetição; quem sabe é o tipo de nó. Uma opção errada no editor duplica e-mails sem ninguém perceber. Se aparecer um caso real em que o mesmo tipo precisa das duas regras, a opção pode entrar depois, com o padrão vindo do tipo |
| Sempre repetir (pelo menos uma vez para tudo) | É o que a fila entrega de graça, e é o que o PRD proíbe para e-mail: o cliente final recebe duas vezes |
| Sempre falhar (no máximo uma vez para tudo) | Um `http` com chave de idempotência pararia esperando uma pessoa num caso em que repetir é seguro, e o operador teria trabalho manual a cada deploy que interrompe uma chamada |
| Outbox ou 2PC com o servidor de e-mail | O SMTP não participa de transação nem tem um "prepare" que dê para desfazer. Uma outbox só move a incerteza para quem a esvazia: o processo que entrega pode morrer do mesmo jeito entre o aceite do servidor e a marcação de enviado |
| Consultar o servidor antes de repetir (pelo `Message-ID`) | O SMTP não tem consulta. Alguns provedores por API têm, mas cada um do seu jeito; fica para quando um nó precisar |
| O erro incerto do executor como definitivo (`nodes.Permanent`) | Foi a primeira versão do `send_mail`. O job terminava `done`, e o redrive, que só reabre job na dead letter, recusava. O caso mais comum de incerteza, a conexão que cai depois do ponto final, ficava sem caminho para reenviar, e a mesma classe de falha tinha dois motivos e dois desfechos, conforme quem a percebeu |
| O erro incerto do executor como passageiro | O retry reenviaria o e-mail sozinho, que é o que o PRD proíbe |
| Disparar a execução de novo em vez do redrive | Uma execução nova tem outro `run_id`, e com ele outra chave de idempotência: o `send_mail` sai com outro `Message-ID`, então não dá mais para achar a mensagem nem contar as duplicatas pelo id; os passos `http` mandam outra `Idempotency-Key`, e o destino que deduplicaria a repetição a trata como chamada nova; e os passos anteriores ao que falhou executam de novo, com os efeitos deles. O redrive continua do passo que falhou, com a mesma chave |

## Consequências
- **Positivas:**
  - A garantia do `send_mail` é no máximo uma vez sem decisão humana, e a falha fica visível: a execução termina `failed` com o motivo de efeito incerto e o job fica na dead letter.
  - Toda entrega incerta, vista pela engine (o worker morreu) ou pelo executor (a conexão caiu depois do ponto final), tem o mesmo motivo (`worker.UncertainEffect`), o mesmo desfecho da tentativa (`uncertain`) e vai para a dead letter, de onde uma pessoa a reabre pelo redrive.
  - O `Message-ID` é derivado da chave de idempotência (`run_id:node_id`), no domínio do remetente, igual em todas as tentativas, então dá para achar a mensagem no servidor e contar duplicatas.
  - Um tipo de nó novo escolhe a regra junto com o resto da `Spec`; um effect sem regra não sobe.
- **Negativas e riscos aceitos:**
  - **O reenvio pelo redrive é risco aceito.** Quem reabre uma execução que parou por efeito incerto afirma que o efeito pode ser repetido. Se o primeiro e-mail tinha saído, o cliente recebe dois, com o mesmo `Message-ID`.
  - **A regra `Fail` não cobre erro passageiro.** O retry continua valendo, e um executor que classificar como passageiro um erro posterior ao efeito duplica o efeito. Devolver `nodes.Uncertain` para o pós-envio é parte do contrato de um nó `Fail`, e cada executor precisa de um teste para ela.
  - **O 4xx ao ponto final reenvia sozinho**, confiando na RFC 5321 (acima).
  - **Um servidor que demora mais de 30s para responder ao ponto final para numa pessoa**, mesmo que tenha aceitado (acima).
  - **Sem autenticação nem TLS no SMTP.** O `send_mail` fala SMTP sem `AUTH` e sem `STARTTLS`, porque o Mailpit não pede. Em produção, o servidor de `NODES_SMTP_ADDR` precisa ser um relay que aceite o worker sem credencial numa rede confiável, até o nó ganhar as duas coisas.
  - **Pelo menos uma vez continua possível com `Resend`** num destino que diz aceitar a chave e não a respeita. A engine confia no tipo de nó.
- **Como verificar:**
  - `TestAWorkerThatDiesAfterSendingDoesNotSendTheMailAgain` (no `engine`): o worker A envia ao Mailpit e trava antes de gravar, o lease vence, o worker B pega o job; o executor roda uma vez, o Mailpit tem uma mensagem com o `Message-ID` da execução, e a execução termina `failed` com o motivo de efeito incerto.
  - `TestARedriveSendsTheUncertainMailAgainWithTheSameMessageID`: depois do redrive, o Mailpit tem duas mensagens com o mesmo `Message-ID`, e a execução termina `completed`.
  - `TestAMailTheServerMayHaveTakenIsNotSentAgainUntilARedrive` (no `engine`): a conexão cai depois do ponto final do `DATA`; o servidor recebe a mensagem uma vez, a execução termina `failed` com `worker.UncertainEffect`, o job fica `dead`, e depois do redrive o servidor recebeu dois `DATA` e a execução termina `completed`.
  - `TestAnEffectThatMustNotRunTwiceAndReportsAnUncertainErrorGoesToTheDeadLetter` e `TestAResendableEffectThatReportsAnUncertainErrorIsRetried` (no `engine`): o `nodes.Uncertain` segue a regra do nó.
  - `TestAnErrorAfterTheServerMayHaveTheMessageIsAnUncertainDelivery` e `TestAReplyQueuedBeforeTheEndOfTheMessageMakesTheDeliveryUncertain` (no `sendmail`): o executor devolve `nodes.Uncertain` depois do ponto final e para a resposta adiantada.
  - M10: o experimento de latência e queda no SMTP com Toxiproxy.
