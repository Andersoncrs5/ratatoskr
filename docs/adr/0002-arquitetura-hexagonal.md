# ADR-0002: Adotar arquitetura hexagonal com núcleo independente de transporte

- **Status:** Aceito
- **Data:** 2026-11-29
- **Marco:** M0.8

## Contexto

O broker expõe as mesmas operações (Produce, Fetch, Metadata, CreateTopic,
DeleteTopic, JoinGroup, SyncGroup, Heartbeat, CommitOffset, FetchOffset) por
três transportes: TCP binário (9092), gRPC (9093) e HTTP (8080).

Os requisitos de interoperabilidade exigem que:

- uma mensagem produzida por um transporte seja consumida por qualquer outro,
  byte a byte idêntica;
- acks, ordem por partição, limites de tamanho e semântica de erro sejam
  **equivalentes** nos três transportes;
- um mesmo consumer group tenha membros conectados por transportes diferentes.

Além disso, a fase 2 vai trocar a implementação de partes internas (o log da
partição passa a ser replicado pelo Raft; os metadados passam a viver num grupo
Raft) sem que os transportes precisem mudar.

Se cada transporte implementasse a lógica por conta própria, as três
implementações divergiriam com o tempo, e os testes de interoperabilidade
passariam a encontrar diferenças sutis (um limite verificado num transporte e
esquecido em outro, um erro mapeado de forma diferente).

## Decisão

Adotamos a **arquitetura hexagonal (ports and adapters)**:

1. **Núcleo (`internal/service`):** contém todos os casos de uso. Recebe e
   devolve tipos Go do próprio domínio (structs de request e response, erros
   sentinela), nunca tipos de transporte (protobuf, `http.Request`, frames).
   É o **único** lugar onde vivem a validação, os limites, a deduplicação e a
   montagem do batch canônico para gRPC e HTTP.
2. **Portas de entrada (driving ports):** os métodos públicos do serviço.
3. **Portas de saída (driven ports):** interfaces das quais o núcleo depende e
   que são implementadas por fora: o log da partição (`Append`, `Read`,
   `HighWatermark`, `Truncate`), o `MetadataStore`, o `clock.Clock` e o sistema
   de arquivos (`fsx`).
4. **Adaptadores (`internal/transport/{tcp,grpc,http}`):** cada um só
   decodifica o request, chama o serviço e codifica a resposta. O mapeamento
   de erros fica num arquivo `errors.go` por adaptador, a partir de uma tabela
   única (erro interno → código TCP, status gRPC, status HTTP).
5. **A dependência vai sempre de fora para dentro.** O núcleo nunca importa
   transporte; o domínio (`partition`, `group`, `metadata`) nunca importa o
   serviço; o `storage` só sabe de arquivos; `pkg/` nunca importa `internal/`.

Essas regras são **verificadas no CI** pelo `depguard`.

## Alternativas consideradas

### Alternativa A: lógica dentro de cada transporte

- **Prós:** menos camadas; cada transporte pode otimizar livremente.
- **Contras:** três implementações da mesma semântica, que divergem; mudanças
  precisam ser feitas três vezes; a fase 2 teria que mexer em todos os
  transportes.
- **Por que não:** contradiz diretamente o requisito de garantias equivalentes.

### Alternativa B: Clean Architecture completa (entities, use cases, interface adapters, frameworks)

- **Prós:** separação ainda mais rígida; amplamente conhecida.
- **Contras:** camadas e mapeamentos extras (DTO → entidade → DTO) que, num
  broker, custam alocações no caminho quente sem benefício real; muito
  cerimonial para o tamanho do domínio.
- **Por que não:** o hexagonal entrega a propriedade que importa (núcleo
  independente de transporte) com menos camadas.

### Alternativa C: gRPC como núcleo e os outros transportes como gateways (estilo grpc-gateway)

- **Prós:** um único contrato (`.proto`); HTTP gerado automaticamente.
- **Contras:** o protocolo TCP binário viraria um tradutor para protobuf,
  perdendo o batch opaco e o zero-copy (ver ADR-0001); o núcleo ficaria
  acoplado ao protobuf.
- **Por que não:** inverte a prioridade: o caminho quente passaria a depender
  do transporte mais caro.

## Consequências

### Positivas

- **Uma única semântica:** limites, erros, acks e deduplicação são
  implementados uma vez e valem para os três transportes. Os testes de
  interoperabilidade (M9) verificam uma propriedade que a arquitetura já
  garante, em vez de caçar divergências.
- **O núcleo é testável sem rede:** os testes de serviço chamam métodos Go
  diretamente, com relógio falso e sistema de arquivos com falhas injetadas.
- **Fase 2 localizada:** trocar o log local pelo log replicado é trocar a
  implementação de uma porta de saída; os transportes não mudam.
- **Novos transportes são baratos:** um adaptador novo não toca no núcleo.

### Negativas e riscos

- **Código de mapeamento em cada adaptador:** request de transporte → tipo do
  domínio → resposta de transporte. É repetitivo, mas explícito.
- **Risco de cópias extras no caminho quente:** se o núcleo devolver o batch
  como `[]byte`, o TCP perde o zero-copy. Mitigação: o resultado de leitura do
  serviço será uma abstração de região de dados que o adaptador TCP pode enviar
  com `sendfile` e os outros adaptadores podem ler para um buffer. O formato
  exato é decidido no M3.7.
- **Diferenças inevitáveis de semântica:** alguns comportamentos dependem do
  transporte (streaming no gRPC, instâncias de consumidor no HTTP). Cada
  diferença vira um ADR próprio, como exigido nos requisitos.

### O que isso exige daqui para frente

- O serviço nunca recebe nem devolve tipos de transporte.
- Todo erro novo é um erro sentinela em `internal/service/errors.go` e entra
  na tabela de mapeamento dos três transportes.
- Diferenças de semântica entre transportes viram ADRs.

## Como verificar

- **CI, `depguard`:** as regras `service-is-transport-agnostic`,
  `pkg-is-public`, `storage-knows-only-files` e
  `domain-does-not-depend-upwards` impedem violações de dependência.
- **Testes de serviço sem transporte** (M3.7 em diante).
- **Testes de interoperabilidade** (`test/interop`, M9): produzir por um
  transporte e consumir pelos outros dois, com bytes, ordem e offsets idênticos.
- **Teste de mapeamento de erros** (M9.5): cada erro sentinela tem
  correspondência nos três transportes.

## Referências e inspiração

- **Alistair Cockburn, "Hexagonal Architecture" (2005):** portas e adaptadores,
  e o núcleo isolado de mecanismos de entrega e de infraestrutura.
- **Apache Kafka:** a separação entre a camada que trata requests
  (`KafkaApis`) e o gerenciamento de logs e réplicas (`ReplicaManager`,
  `LogManager`) inspirou a divisão entre `service`, `partition` e `storage`.
- **Redpanda:** a separação entre o log e a replicação (o log da partição como
  interface sobre a qual o Raft é encaixado) inspirou a porta de saída do log
  pensando na fase 2.
