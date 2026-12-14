# ADR-031: O telefone é a identidade; o BSUID aponta para ele

## Status

Accepted

## Contexto

A Meta passou a mandar, nos webhooks do WhatsApp, um *business-scoped user ID*
(BSUID, `from_user_id`, por exemplo `BR.1349…`) ao lado do telefone (`from`). Quem
ativa nome de usuário pode esconder o número: aí só o BSUID chega.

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
mandar o telefone, ou seja, quando nada mais poderia renová-lo. Uma mensagem
posterior que traga os dois IDs sobrescreve o vínculo, e é assim que uma troca
de número chega.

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
