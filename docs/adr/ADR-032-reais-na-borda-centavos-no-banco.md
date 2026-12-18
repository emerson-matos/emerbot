# ADR-032: Reais na borda, centavos no banco

## Status

Proposed (issue #49)

## Contexto

Todo valor em dinheiro anda em **centavos inteiros** do DynamoDB até o React. O
navegador divide por 100 na hora de exibir, e é aí que o problema aparece:

- a API de análise tem 45 campos de dinheiro e os handlers do dashboard-api têm
  mais uns 25, todos em centavos;
- o front tem cerca de 15 conversões feitas à mão (`/ 100` nos gráficos,
  `* 100` nos formulários e em Metas), algumas de ida e volta, como
  `formatBRL(v * 100)` sobre um valor que já tinha sido dividido;
- o lado do bot **já fala reais**: as tools do Gemini recebem reais e convertem
  na borda, e o payload usa `reais()`. Só o caminho até o navegador ficou em
  centavos;
- há formatadores duplicados em Go (`analytics.formatBRL`,
  `notifications.FormatBRL`, `fiado.formatReais` e os pares
  `reaisToCentavos`/`centavosToReais` em `finance` e `fiado`).

Num campo esquecido, o erro não aparece como falha: aparece como um saldo 100×
maior ou menor, e nada avisa.

## Opções consideradas

- **A. Manter centavos na API e só unificar os helpers.** Mexe pouco, mas o
  front segue carregando a conversão, e a API diverge do bot.
- **B. Reais por DTOs de resposta, convertendo em cada handler.** Duplica cada
  struct, divide com float handler a handler, e um campo esquecido sai 100×
  errado sem que nada avise.
- **C. Um tipo `Money` com codificação JSON exata** (escolhida).
- **D. `float64` reais no domínio.** Float no livro-caixa e migração do banco.
  Descartada.
- **E. Reais como strings JSON (`"1234.56"`).** Exata, mas todo consumidor
  precisa parsear. Descartada.

## Decisão

**Centavos no banco e no domínio; reais na borda HTTP.**

1. **`domain.Money` é `type Money int64`, em centavos.** É o tipo de todo campo
   de dinheiro no domínio, na análise e nos corpos de requisição e resposta.
2. **A codificação JSON de `Money` é a única conversão.** `MarshalJSON` escreve
   um número decimal com duas casas (`123456` → `1234.56`, `-5` → `-0.05`) só
   com aritmética inteira. `UnmarshalJSON` lê o texto do número, nunca um float:
   aceita até duas casas e **recusa** mais do que isso, em vez de arredondar
   dinheiro em silêncio.
3. **O banco não muda.** Cada store grava a sua própria struct de item
   (`entryItem`, os itens de fiado, de metas e de pagamentos), com `int64` em
   centavos. O marshaller `attributevalue` do SDK tem a sua própria interface e
   ignora `MarshalJSON`, então um campo `Money` continua sendo gravado como o
   inteiro de sempre. Não há migração.
4. **A exceção é o snapshot de análise, e ela é aceita.** `SaveInsightSnapshot`
   guarda a `Analysis` inteira como JSON, então o snapshot passa a ser gravado
   em reais. Ele é um cache de um resultado calculado, não o livro-caixa:
   reconstruível e lido de volta sem perda. `SchemaVersion` sobe para 13, e o
   handler já se recusa a servir uma versão diferente.
5. **No front, `Reais` é um tipo marcado (branded) em `types.ts`.** Todo campo
   de dinheiro é `Reais`, e misturar com um `number` cru não compila. Os `/ 100`
   e `* 100` somem, e `formatBRL` só formata.
6. **O descompasso de deploy é detectado, não confiado.** O front publica no
   merge e o back no `apply`; nesta mudança, um contra o outro mostraria tudo
   100× errado. O dashboard-api passa a responder o cabeçalho
   `X-Money-Units: reais`, e o cliente HTTP do front, quando o cabeçalho falta
   numa resposta com dinheiro, trata como "atualizando" em vez de exibir
   números. O cabeçalho fica depois da migração: é uma checagem de contrato que
   não custa nada.
7. **As importações de pagamentos (`payments.ParseCentavos`) não mudam.** Elas
   leem dado de adquirente a caminho do banco e não cruzam a API.

## Consequências

- **Um campo esquecido vira erro de compilação, não um número errado.** Do lado
  Go, o compilador aponta todo campo de dinheiro ainda `int64` que encontra um
  `Money`; do lado TS, o tipo marcado faz o mesmo.
- **API, front e bot passam a falar a mesma unidade.** Os formatadores
  duplicados em Go são absorvidos por `Money` numa etapa final.
- **Por até um dia depois do deploy, `GET /analysis` não serve nada**, até o
  notifier gravar o próximo snapshot, pelo bump de schema. O dashboard lê
  `/analysis/monthly`, calculado a cada requisição, e não sente.
- **O release é em quatro partes:** o tipo `Money` com testes de propriedade
  (ida e volta, negativos, `-0.05`, recusa de três casas); um PR de back que
  troca análise, respostas e requisições para `Money`; um PR de front com
  `Reais`, sem as conversões, junto com o cabeçalho; e a limpeza dos helpers
  duplicados.
