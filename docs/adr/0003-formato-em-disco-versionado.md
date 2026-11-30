# ADR-0003: Formato canônico do batch e do segmento, versionado desde a v1

- **Status:** Aceito
- **Data:** 2026-11-29
- **Marco:** M1.1

## Contexto

O batch de registros é a unidade de escrita, leitura, transporte e, na fase 2,
replicação. O mesmo formato é gravado em disco, enviado pelo TCP (como bytes
opacos, inclusive via `sendfile`) e montado pelo serviço para os transportes
gRPC e HTTP. Dados gravados num formato precisam ser legíveis para sempre, então
o formato precisa nascer versionado e com espaço para evoluir.

Requisitos que o formato precisa atender:

- O broker atribui offsets sem reprocessar o batch.
- O broker valida a integridade sem decodificar os registros.
- A recuperação após crash detecta batches parciais no fim do segmento.
- O cabeçalho permite retenção por tempo e índice de timestamp sem descomprimir.
- Compressão por batch (snappy, lz4, zstd).
- Campos reservados para a fase 2: época do líder e producer idempotente.

## Decisão

1. **Batch:** estrutura do RecordBatch v2 do Kafka, com identidade própria:
   cabeçalho fixo de 61 bytes, big-endian, `magic = 1`. Campos fora do CRC:
   `baseOffset`, `batchLength`, `leaderEpoch` e `magic`. O CRC-32C (Castagnoli)
   cobre de `attributes` até o fim do batch.
2. **attributes:** bits 0–2 = compressão (0 nenhuma, 1 reservado, 2 snappy,
   3 lz4, 4 zstd); bit 3 = tipo de timestamp (CreateTime/LogAppendTime); bits
   4–15 reservados e obrigatoriamente 0. Um batch com bit reservado ligado é
   rejeitado.
3. **Registros:** comprimento, atributos, deltas de timestamp e offset, chave,
   valor e headers, com varints zigzag. Tamanho -1 representa nulo (chave e
   valor; nunca a chave de um header). Nulo e vazio são distintos.
4. **Campos da fase 2 reservados:** `leaderEpoch` (fase 1 = 0; fase 2 = termo
   do Raft), `producerId`/`producerEpoch`/`baseSequence` (fase 1 = -1).
5. **Timestamps:** milissegundos desde a epoch Unix. Com LogAppendTime, o
   broker reescreve `maxTimestamp` e o bit 3 de `attributes` e recalcula o
   CRC (custo aceito; o CRC-32C é acelerado por hardware).
6. **Invariantes validadas pelo broker sem decodificar registros:** `magic`
   conhecido, CRC correto, bits reservados zerados, `batchLength` consistente
   com o buffer e dentro do limite, `recordCount >= 1`,
   `lastOffsetDelta == recordCount - 1`, `maxTimestamp >= baseTimestamp`.
7. **Segmento:** cabeçalho de 32 bytes em todo arquivo `.log`: magic `"RTSK"`,
   versão do formato, flags, `baseOffset` (igual ao nome do arquivo),
   `createdAtMs`, área reservada e CRC-32C do cabeçalho. O primeiro batch
   começa na posição 32.
8. **Evolução:** uma mudança incompatível gera um novo `magic` (batch) ou uma
   nova `formatVersion` (segmento). O código de leitura mantém suporte às
   versões anteriores.

## Alternativas consideradas

### Alternativa A: um registro por vez, sem batch

- **Prós:** formato mais simples.
- **Contras:** overhead de metadados por mensagem, um CRC e uma syscall por
  mensagem, compressão ineficiente.
- **Por que não:** inviabiliza as metas de throughput; é o problema que o
  Kafka resolveu ao sair do formato v0/v1.

### Alternativa B: Protobuf ou outro formato autodescritivo para o batch

- **Prós:** evolução de esquema embutida; geradores de código.
- **Contras:** o broker não consegue sobrescrever o `baseOffset` no lugar
  (tamanho variável); serializar e desserializar custa CPU; o layout em
  disco deixa de ser controlado byte a byte.
- **Por que não:** perde as propriedades centrais (offset no lugar, CRC
  parcial, `sendfile` do arquivo bruto).

### Alternativa C: compatibilidade binária com o Kafka (`magic = 2`)

- **Prós:** ferramentas do Kafka poderiam ler os segmentos.
- **Contras:** compromisso implícito com a semântica de transações e de
  controle; falsa expectativa de compatibilidade de protocolo.
- **Por que não:** compatibilidade com o Kafka está fora do escopo.

### Alternativa D: sem cabeçalho de segmento (como o Kafka)

- **Prós:** um arquivo a menos para versionar.
- **Contras:** o formato só é descoberto lendo o primeiro batch; arquivos
  renomeados ou de outra versão não são detectados.
- **Por que não:** 32 bytes por segmento é um custo irrelevante para uma
  verificação forte na recuperação.

## Consequências

### Positivas

- Atribuição de offset em O(1): o broker escreve 8 bytes no início do buffer.
- Validação de integridade sem decodificar registros: CRC + invariantes.
- Overhead por registro de poucos bytes; custo fixo amortizado no batch.
- Recuperação após crash viável: `batchLength` + CRC identificam o lixo.
- O fetch envia o batch exatamente como está em disco.

### Negativas e riscos

- **O broker não verifica o conteúdo dos registros.** Um cliente com bug pode
  enviar um batch com CRC válido e registros malformados. Mitigação: invariantes
  do cabeçalho no broker; validação completa no SDK ao consumir; fuzzing do
  decoder.
- **Deduplicação por mensagem exige decodificar registros** em tópicos com
  janela de deduplicação (e descomprimir, se houver compressão). Proposta: a
  decodificação acontece só nesses tópicos, com custo medido em benchmark.
  Decisão final no ADR-0010.
- **LogAppendTime exige recalcular o CRC** do batch no broker.
- 14 bytes por batch reservados para a fase 2, sem uso na fase 1.

### O que isso exige daqui para frente

- Golden files em `pkg/record/testdata/` congelam o formato v1; qualquer
  mudança que quebre um golden file exige um novo `magic`.
- Fuzzing do decoder de batch e de registro no CI.
- O prefixo de header `rt-` fica reservado para headers com significado para o
  broker (ex.: `rt-message-id`).

## Como verificar

- Testes de ida e volta (codificar → decodificar) com chave/valor nulos, vazios
  e grandes, e com headers.
- Golden files: bytes gerados hoje continuam sendo decodificados igualmente.
- Teste: `SetBaseOffset` muda o offset e o CRC continua válido.
- Teste: alterar qualquer byte de `attributes` em diante invalida o CRC.
- Fuzzing: nenhuma entrada causa pânico ou alocação desproporcional.

## Referências e inspiração

- **Apache Kafka, documentação "Message Format" (RecordBatch v2):** estrutura
  do batch e do registro, campos fora do CRC, deltas e varints. Base direta.
- **KIP-98 (Kafka):** introdução do formato v2 e dos campos de producer
  idempotente reservados aqui para a fase 2.
- **KIP-101 / KIP-279 (Kafka):** uso da época do líder no truncamento,
  motivação do campo `leaderEpoch`.
- **Protocol Buffers, "Encoding":** varints e codificação zigzag.
- **Jay Kreps, "The Log":** o batch e o append sequencial como base do
  desempenho.
