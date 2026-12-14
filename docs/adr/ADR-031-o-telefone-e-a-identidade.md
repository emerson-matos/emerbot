# ADR-031: O telefone é a identidade; o BSUID aponta para ele

## Status

Accepted

## Contexto

A Meta passou a mandar, nos webhooks do WhatsApp, um *business-scoped user ID*
(BSUID, `from_user_id`, por exemplo `BR.1349…`) ao lado do telefone (`from`). Quem
ativa nome de usuário pode esconder o número: aí só o BSUID chega.

Pela documentação da Meta (página *Business-scoped user IDs*, atualizada em
5/11/2026):

- o BSUID é o código do país (ISO alfa-2), um ponto e **até 128** caracteres
  alfanuméricos, e é único por par portfólio–usuário;
- o telefone **continua vindo** se houve mensagem nos dois sentidos nos últimos
  30 dias, por número da empresa, ou se o usuário está no *contact book* da
  Meta. Na prática o telefone some para quem fica mais de 30 dias sem falar com
  o bot e não está no contact book;
- o BSUID é **regenerado quando o usuário troca de número**, e pode mudar sem
  número nenhum para compartilhar. Nos dois casos chega uma mensagem `system`
  (`user_changed_number` ou `user_changed_user_id`) com o BSUID novo
  (`user_id`) e o anterior (`previous_user_id`);
- para enviar a um BSUID usa-se `recipient` sem `to`. Se os dois vierem, `to`
  prevalece. O envio a BSUID é suportado desde julho de 2026, e o erro `131062`
  significa que aquele tipo de mensagem não aceita BSUID.

Tudo o que o bot sabe de uma pessoa está chaveado pelo telefone:

- o histórico curto e a memória longa da conversa (`packages/orchestrator`);
- o `MessageGroupId` da fila FIFO, que serializa uma conversa (ADR-028);
- a janela de atendimento de 24h (`packages/wasession`), que o notifier consulta
  pelo telefone do Cognito antes de mandar o resumo diário (ADR-023).

A primeira versão do suporte a BSUID (PR 104) preferia o BSUID sempre que ele
viesse. O efeito teria sido silencioso: a janela gravada sob o BSUID, o notifier
procurando pelo telefone e concluindo `outside_whatsapp_window` todo dia; o
histórico de cada pessoa órfão. O PR 105 voltou a preferir o telefone, mas quem
esconde o número continuava virando uma segunda conversa e nunca recebia o
resumo.

## Decisão

**O telefone continua sendo a identidade.** O webhook resolve quem mandou a
mensagem antes de enfileirar (`resolveSender` em `apps/webhook`):

- **telefone e BSUID juntos:** a mensagem segue sob o telefone, e o par é
  gravado como um vínculo `BSUID#<id> → telefone` na mesma tabela da janela
  (`wasession.LinkUserID`), com melhor esforço, como a própria janela;
- **só o BSUID:** o vínculo é consultado (`PhoneForUserID`); se existe, a
  mensagem segue sob o telefone vinculado, como mais uma mensagem da mesma
  conversa, que abre a mesma janela do notifier;
- **BSUID nunca visto ao lado de um telefone:** segue sob o próprio BSUID. É uma
  conversa nova de verdade, e não recebe o resumo diário, porque nenhum
  destinatário do Cognito tem esse BSUID;
- **nenhum dos dois:** 400. Não há a quem responder e uma retentativa não vai
  inventar um remetente.

Se a consulta ao vínculo falha, o webhook responde 500 e a Meta reenvia. Seguir
sob o BSUID por palpite partiria o histórico da pessoa em dois, e isso não se
desfaz depois.

O vínculo **não tem TTL**. Ele é necessário exatamente quando a Meta parou de
mandar o telefone, ou seja, quando nada mais poderia renová-lo.

**Quando o BSUID muda, o vínculo muda junto.** O webhook lê as mensagens
`system` de troca de identidade (`HandleIdentityChange`, antes das mensagens do
mesmo lote): o BSUID novo é vinculado ao telefone que a Meta mandar junto ou,
sem telefone, ao telefone já vinculado ao `previous_user_id`. Diferente do
vínculo gravado junto de uma mensagem, este **não** é de melhor esforço: nenhuma
mensagem futura vai trazer o BSUID antigo para consertá-lo, então uma falha
vira 500 e a Meta reenvia.

Um BSUID que segue como ele mesmo pode passar dos 128 caracteres que o SQS
aceita em `MessageGroupId`. Nesse caso o grupo é um hash do ID
(`wainbound.groupID`): continua um grupo por remetente, que é tudo o que a
ordenação precisa.

Na saída, `whatsapp.metaRecipient` manda um BSUID no campo `recipient` e um
telefone em `to`; os dois nunca vão juntos.

## Consequências

- O webhook ganha `dynamodb:GetItem` na tabela de sessões, e uma escrita a mais
  por mensagem que traga os dois IDs. Com poucas mensagens por dia, isso fica
  longe da capacidade provisionada.
- A tabela de sessões deixa de ser só itens com TTL: ganha um item permanente
  por pessoa que já mandou os dois IDs.
- Quem esconde o número **antes** de ter falado com o bot com o número visível
  segue fora do resumo diário. Resolver isso exige guardar o BSUID no cadastro
  do Cognito, o que fica para quando acontecer.
- Uma troca de número (`user_changed_number`) mantém o vínculo certo, mas o
  histórico e a memória continuam sob o telefone antigo: o bot passa a ver uma
  conversa nova. Isso já era assim antes do BSUID e não muda aqui.
