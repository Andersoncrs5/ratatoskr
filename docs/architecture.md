# Arquitetura do Ratatoskr

> **Como ler este documento:** cada seção indica seu status.
> ✅ **Implementado**: existe no código e é verificado (testes ou CI).
> 📐 **Planejado**: desenho de referência, que será fechado no ADR indicado.
> Ao fim de cada marco, as seções correspondentes passam de 📐 para ✅.

## 1. Visão geral

O Ratatoskr é um broker de log distribuído no estilo do Kafka. A fase 1 roda em um único nó, mas é desenhada como **um nó de um cluster que ainda não existe**: toda decisão que mudaria com a replicação (quem atribui offsets, até onde o consumidor pode ler, onde ficam os metadados) já está atrás de uma interface pensada para a fase 2.

Princípios:

1. **O log é a fonte da verdade.** Tudo é um append em uma sequência ordenada e imutável (Kreps, _The Log_).
2. **O batch é a unidade de tudo:** escrita, leitura, transporte e (na fase 2) replicação. O broker não decodifica registros individuais; valida o CRC e move bytes.
3. **Um formato canônico.** TCP, gRPC e HTTP convergem para o mesmo batch binário. Uma mensagem produzida por um transporte é consumida por qualquer outro, byte a byte idêntica.
4. **Núcleo sem transporte.** Os casos de uso não sabem se o request veio por TCP, gRPC ou HTTP.
5. **Concorrência com dono.** Toda goroutine tem um dono e uma forma de terminar via `context`.

## 2. Camadas e dependências ✅

As regras desta seção são **verificadas no CI** pelo `depguard` (`.golangci.yml`). Uma violação quebra o build.

```mermaid
flowchart TB
    subgraph clients["Clientes"]
        sdk["SDK Go<br/>pkg/client"]
        grpcc["Clientes gRPC<br/>Python, grpcurl"]
        httpc["curl / HTTP"]
    end

    subgraph adapters["Adaptadores — internal/transport"]
        tcp["tcp :9092<br/>protocolo binário"]
        grpc["grpc :9093"]
        http["http :8080<br/>dados, ops, admin"]
    end

    subgraph core["Núcleo — internal/service"]
        svc["Casos de uso<br/>Produce · Fetch · Metadata<br/>CreateTopic · DeleteTopic<br/>JoinGroup · SyncGroup · Heartbeat<br/>CommitOffset · FetchOffset"]
    end

    subgraph domain["Domínio"]
        part["partition<br/>ator, high watermark, waiters"]
        grp["group<br/>coordenador por grupo"]
        meta["metadata<br/>MetadataStore"]
    end

    subgraph infra["Infraestrutura"]
        stor["storage<br/>segmentos, índices, fsync"]
        fsx["fsx<br/>sistema de arquivos"]
    end

    subgraph shared["Transversais"]
        clock["clock"]
        obs["observability"]
        bufpool["bufpool"]
    end

    subgraph public["Públicos — pkg/"]
        record["record<br/>formato do batch"]
        protocol["protocol<br/>codec TCP"]
    end

    sdk --> tcp
    grpcc --> grpc
    httpc --> http
    tcp --> svc
    grpc --> svc
    http --> svc
    tcp --> protocol
    sdk --> protocol
    svc --> part
    svc --> grp
    svc --> meta
    part --> stor
    stor --> fsx
    svc --> record
    stor --> record
```

**A dependência vai sempre de fora para dentro.**

| Regra (`depguard`)               | Pacotes afetados                     | Proibido importar                                                          |
| -------------------------------- | ------------------------------------ | -------------------------------------------------------------------------- |
| `service-is-transport-agnostic`  | `internal/service`                   | `internal/transport`, `pkg/protocol`, `net/http`, `google.golang.org/grpc` |
| `pkg-is-public`                  | `pkg/`                               | qualquer `internal/`                                                       |
| `storage-knows-only-files`       | `internal/storage`                   | `partition`, `service`, `transport`, `group`, `metadata`                   |
| `domain-does-not-depend-upwards` | `partition`, `group`, `metadata`     | `service`, `transport`                                                     |
| `postgres-only-in-dedupstore`    | tudo, exceto `pkg/client/dedupstore` | driver Postgres                                                            |
| `allowed-deps`                   | projeto inteiro                      | qualquer lib fora da lista aprovada                                        |

### Responsabilidade de cada pacote

| Pacote                               | Responsabilidade                                                               | Marco          |
| ------------------------------------ | ------------------------------------------------------------------------------ | -------------- |
| `cmd/ratatoskr`                      | Composition root: config, criação dos componentes, ciclo de vida               | ✅ M0.5        |
| `internal/service`                   | Casos de uso; monta o batch canônico para gRPC e HTTP                          | M3             |
| `internal/transport/{tcp,grpc,http}` | Decodificar request → chamar o serviço → codificar resposta e erro             | M3, M8, M9     |
| `internal/partition`                 | Goroutine dona da partição, atribuição de offset, high watermark, long polling | M3             |
| `internal/storage`                   | Segmentos, índices, rolagem, retenção, fsync, recuperação. Só sabe de arquivos | M1, M2         |
| `internal/group`                     | Coordenador de consumer groups (ator por grupo), atribuição, offsets           | M5             |
| `internal/metadata`                  | `MetadataStore`: tópicos, partições, configuração                              | M3             |
| `internal/clock`                     | Tempo real e falso para testes determinísticos                                 | ✅ M0.4        |
| `internal/observability`             | Logs (`slog`), métricas (Prometheus) e tracing (fase 2)                        | ✅ M0.4 (logs) |
| `internal/fsx`                       | Abstração de sistema de arquivos e injeção de falhas de disco                  | M1             |
| `internal/bufpool`                   | Pool de buffers para evitar alocações no caminho quente                        | M3             |
| `internal/replication`               | Fase 2: log da partição sobre o Raft, controller, multi-Raft                   | fase 2         |
| `pkg/record`                         | Formato canônico do registro e do batch, CRC, compressão                       | M1             |
| `pkg/protocol`                       | Codec do protocolo binário TCP                                                 | M3             |
| `pkg/client`                         | SDK Go: producer, consumer, grupos, idempotência                               | M4–M6          |

## 3. Pontos de encaixe para a fase 2 📐

| Decisão na fase 1                                                | Fase 1                             | Fase 2                               | Referência                |
| ---------------------------------------------------------------- | ---------------------------------- | ------------------------------------ | ------------------------- |
| Atribuição de offset centralizada em `partition`                 | A goroutine dona da partição       | O líder da partição                  | Kafka (líder da partição) |
| High watermark                                                   | Fim do log após o fsync            | Commit index do Raft                 | Kafka HW, Raft §5.3       |
| `MetadataStore`                                                  | Arquivo local (`meta/metadata.db`) | Grupo Raft de metadados (controller) | KIP-500 (KRaft)           |
| Interface do log (`Append`, `Read`, `HighWatermark`, `Truncate`) | `storage.Log` local                | Log sobre o Raft (sem escrita dupla) | Redpanda                  |
| Request `Metadata` informa o líder                               | Sempre o próprio nó                | O líder real de cada partição        | Kafka Metadata API        |

## 4. Fluxos principais 📐

### 4.1 Produce (fechado no M3 — ADR 0006)

```mermaid
sequenceDiagram
    autonumber
    participant C as Cliente
    participant T as Adaptador (tcp/grpc/http)
    participant S as service.Produce
    participant P as Partição (ator)
    participant L as storage.Log
    participant F as Group commit
    C->>T: Produce(topic, partition, batch)
    T->>S: request decodificado
    S->>S: valida CRC e limites, deduplica message-id
    S->>P: append via canal (backpressure se cheio)
    P->>P: atribui baseOffset
    P->>L: Append(batch)
    P->>F: aguarda fsync agrupado
    F-->>P: durável
    P->>P: avança o high watermark e acorda os waiters
    P-->>S: baseOffset
    S-->>T: resposta
    T-->>C: ack com o baseOffset
```

O produtor só recebe o ack **depois** do fsync (com a política de fsync padrão). Por isso o high watermark avança só depois do fsync: o consumidor nunca lê um dado que poderia sumir num crash.

### 4.2 Fetch com long polling (fechado no M3)

```mermaid
sequenceDiagram
    autonumber
    participant C as Consumidor
    participant S as service.Fetch
    participant P as Partição
    C->>S: Fetch(offset, maxBytes, minBytes, maxWait)
    S->>P: Read(offset, maxBytes) até o HW
    alt dados suficientes (>= minBytes)
        P-->>S: batches
        S-->>C: resposta imediata
    else dados insuficientes
        S->>P: registra waiter do high watermark
        Note over S: timer de maxWait via clock.Clock
        P-->>S: HW avançou (canal fechado)
        S->>P: Read de novo
        S-->>C: resposta (vazia se o maxWait expirar)
    end
```

O `maxWait` usa `clock.Clock.NewTimer`, não `context.WithTimeout`, para que os testes controlem o tempo com o relógio falso. O `context` só serve para **cancelamento** (o cliente desconectou, o broker está desligando).

## 5. Modelo de concorrência 📐 (fechado no M3.1 — ADR 0006)

```mermaid
flowchart LR
    subgraph conn["Por conexão TCP"]
        r["leitura"] --> w1["worker pool<br/>(limitado)"]
        w1 --> wr["escrita<br/>(serializa respostas)"]
    end

    subgraph part["Por partição"]
        a["ator dono<br/>(appends via canal)"] --> gc["group commit<br/>(fsync agrupado)"]
        gc --> hw["high watermark<br/>+ waiters"]
    end

    subgraph grp["Por consumer group"]
        coord["coordenador<br/>(join, sync, heartbeat)"]
    end

    subgraph bg["Tarefas de fundo"]
        ret["retenção"]
        roll["flush de índices"]
        dd["limpeza da janela<br/>de deduplicação"]
    end

    w1 --> a
    w1 --> coord
    hw -. acorda .-> w1
```

Regras (valem desde já):

- **Nenhuma goroutine sem dono:** toda goroutine termina via `context` e é verificada com `goleak` nos testes.
- **Canais com buffer escolhido de propósito**, e backpressure explícita quando estão cheios (erro para o cliente, nunca bloqueio infinito).
- **Ator × mutex** é decidido por benchmark (M3.5), não por gosto.
- **Tempo via `clock.Clock`**, nunca `time.Now`/`time.After` direto no domínio.

## 6. Ciclo de vida do processo ✅

Implementado em `cmd/ratatoskr/main.go` (M0.5).

Cada componente implementa `Name()`, `Run(ctx)` e `Shutdown(ctx)`. Os componentes sobem sob um `errgroup`: se um falhar, todos descem.

```mermaid
sequenceDiagram
    participant OS as Sistema operacional
    participant M as main / serve
    participant L as Listeners
    participant P as Partições
    participant S as Storage
    Note over M: sobe na ordem: storage → partições → listeners
    OS->>M: SIGTERM (ou falha de um componente)
    M->>M: devolve os sinais ao padrão (2º Ctrl+C mata o processo)
    M->>L: Shutdown (para de aceitar, drena respostas)
    M->>P: Shutdown (último group commit e fsync)
    M->>S: Shutdown (fecha segmentos e índices)
    Note over M: prazo global: --shutdown-timeout (padrão 30s)
    M-->>OS: exit 0 (ou 1 se algo falhou ou estourou o prazo)
```

O prazo do shutdown usa `context.WithoutCancel(ctx)`: o contexto original já está cancelado quando o shutdown começa, e usá-lo daria prazo zero.

## 7. Layout em disco 📐 (M1–M2)

```
<data-dir>/                                # padrão: /var/lib/ratatoskr
├── meta/metadata.db                       # metadados (fase 1)
└── topics/
    ├── <topico>-<particao>/               # ex.: pedidos-0
    │   ├── 00000000000000000000.log       # segmento (nome = offset base, 20 dígitos)
    │   ├── 00000000000000000000.index     # offset → posição (esparso)
    │   ├── 00000000000000000000.timeindex # timestamp → offset
    │   └── 00000000000000052341.log       # próximo segmento
    └── __consumer_offsets-0/              # tópico interno (se escolhido no M5.1)
```

O formato do batch e do cabeçalho do segmento tem **magic byte/versão** desde a primeira versão, para permitir evoluir sem perder dados antigos (ADR 0003, M1.1).

## 8. Registro de decisões

| ADR                                       | Decisão                                 | Status    |
| ----------------------------------------- | --------------------------------------- | --------- |
| [0001](adr/0001-protocolo-binario-tcp.md) | Protocolo binário próprio sobre TCP     | ✅ Aceito |
| [0002](adr/0002-arquitetura-hexagonal.md) | Arquitetura hexagonal                   | ✅ Aceito |
| 0003                                      | Formato em disco versionado             | M1.1      |
| 0004                                      | Formato dos índices                     | M2.1      |
| 0005                                      | Durabilidade e políticas de fsync       | M2.9      |
| 0006                                      | Modelo de concorrência                  | M3.1      |
| 0007                                      | Ator × mutex na partição (benchmark)    | M3.5      |
| 0008                                      | Formato do frame TCP                    | M3.8      |
| 0009                                      | Offsets e atribuição em consumer groups | M5.1      |
| 0010                                      | Deduplicação por message-id             | M6.1      |
| 0011                                      | Semântica do gRPC em relação ao TCP     | M8.1      |
