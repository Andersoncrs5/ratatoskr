# Ratatoskr

[![CI](https://github.com/Andersoncrs5/ratatoskr/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/Andersoncrs5/ratatoskr/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/Andersoncrs5/ratatoskr.svg)](https://pkg.go.dev/github.com/Andersoncrs5/ratatoskr)
[![License](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)

**Ratatoskr** é um message broker escrito em Go, no estilo do Apache Kafka: tópicos, partições, log append-only, consumer groups e consumo por offset. Ele é acessível por três transportes (TCP binário próprio, gRPC e HTTP), e uma mensagem produzida por qualquer um deles pode ser consumida por qualquer outro.

O projeto é construído em duas fases:

1. **Single-node**: um broker completo em um nó, desenhado desde o início como _"um nó de um cluster que ainda não existe"_.
2. **Distribuído**: replicação com Raft (um grupo Raft de metadados e um grupo por partição, no estilo multi-Raft do Redpanda).

> ⚠️ **Status:** em construção, na fase 1, marco M0 (esqueleto do repositório). Ainda não é possível produzir ou consumir mensagens. Veja o [roadmap](#roadmap).

---

## A história do nome

Na mitologia nórdica, **Ratatoskr** é o esquilo que corre para cima e para baixo pelo tronco de **Yggdrasil**, a árvore que sustenta os nove mundos. No topo vive uma águia; nas raízes, o dragão **Níðhöggr**. Os dois nunca se encontram. Tudo o que um diz ao outro passa pelo esquilo, que corre levando as mensagens de um extremo ao outro da árvore (_Edda em Prosa_, Gylfaginning; _Edda Poética_, Grímnismál).

Um broker faz exatamente isso: **producers** e **consumers** nunca se falam diretamente; o Ratatoskr leva as mensagens entre eles.

E há um detalhe: segundo a Edda, as mensagens eram provocações entre a águia e o dragão, e o esquilo não as filtrava. Apenas entregava. O broker segue a mesma regra: trata o conteúdo das mensagens como bytes opacos, valida só a integridade (CRC) e entrega exatamente o que recebeu.

---

## Objetivos

- **Aprender a fundo** como funcionam brokers de log distribuído (Kafka, Redpanda, NATS JetStream), implementando cada peça.
- **Portfólio**: código de qualidade de produção, com testes de crash, fuzzing, detecção de vazamento de goroutines e benchmarks reproduzíveis.
- **Base para pesquisa de mestrado** em sistemas distribuídos: a fase 1 fornece a linha de base, e a fase 2 permite medir o custo da replicação.

## Características

| Funcionalidade                                                                        | Status    |
| ------------------------------------------------------------------------------------- | --------- |
| Log append-only segmentado, com índices esparsos e recuperação após crash             | 🔜 M1–M2  |
| Tópicos com várias partições, offsets e high watermark                                | 🔜 M3     |
| Protocolo binário próprio sobre TCP (versionado, com pipelining e zero-copy no fetch) | 🔜 M3     |
| Consumo por pull com long polling                                                     | 🔜 M3     |
| SDK Go (producer com batching e compressão, consumer) e CLI `ratactl`                 | 🔜 M4     |
| Consumer groups com rebalanceamento e commit de offset                                | 🔜 M5     |
| Idempotência: deduplicação por `message-id` no broker e `IdempotentHandler` no SDK    | 🔜 M6     |
| Métricas Prometheus, dashboard Grafana, `/healthz`, `/readyz` e pprof                 | 🔜 M7     |
| API gRPC (`ratatoskr.v1`) com streaming                                               | 🔜 M8     |
| API HTTP de dados (produce, consume, SSE) e interoperabilidade entre transportes      | 🔜 M9     |
| Ferramenta de carga `ratabench` e relatório de benchmark                              | 🔜 M10    |
| Replicação com Raft, `acks=all`, chaos tests com Porcupine                            | 🔭 fase 2 |

---

## Arquitetura

Arquitetura **hexagonal**: um núcleo de casos de uso (`internal/service`) que não conhece nenhum transporte, cercado por adaptadores (TCP, gRPC, HTTP). As regras de dependência são verificadas no CI com o `depguard`.

```mermaid
flowchart LR
    clients["Clientes<br/>SDK Go · gRPC · HTTP"] --> adapters["Adaptadores<br/>tcp :9092 · grpc :9093 · http :8080"]
    adapters --> core["Núcleo<br/>internal/service"]
    core --> domain["Domínio<br/>partition · group · metadata"]
    domain --> storage["Storage<br/>segmentos · índices · fsync"]
```

Detalhes completos em [`docs/architecture.md`](docs/architecture.md).

---

## Começando

### Pré-requisitos

- Go **1.24+**
- `make`
- [golangci-lint](https://golangci-lint.run/welcome/install/) **v2** (apenas para desenvolvimento)

### Compilar e rodar

```bash
git clone https://github.com/Andersoncrs5/ratatoskr.git
cd ratatoskr

make build                       # gera bin/ratatoskr, bin/ratactl e bin/ratabench
./bin/ratatoskr --version
./bin/ratatoskr --log-format text   # Ctrl+C para o graceful shutdown
```

> Um _getting started_ em 5 minutos com `docker compose` (broker + Prometheus + Grafana) chega no marco M7.

---

## Desenvolvimento

Rode `make` para ver todos os alvos. Os principais:

| Comando      | O que faz                                                                              |
| ------------ | -------------------------------------------------------------------------------------- |
| `make build` | Compila os três binários em `bin/`, com versão e commit injetados                      |
| `make test`  | Testes com `-race`, ordem aleatória (`-shuffle`) e detecção de vazamento de goroutines |
| `make lint`  | `go vet` + golangci-lint (inclui as regras de arquitetura)                             |
| `make fuzz`  | Roda cada alvo de fuzzing por `FUZZ_TIME` (padrão 30s)                                 |
| `make bench` | Benchmarks salvos em `bench-results/` para comparar com `benchstat`                    |
| `make cover` | Relatório de cobertura em `coverage.html`                                              |

Convenções:

- Commits no padrão [Conventional Commits](https://www.conventionalcommits.org/pt-br/).
- Decisões de arquitetura registradas como ADRs em [`docs/adr/`](docs/adr/).
- Experimentos e benchmarks registrados em [`docs/experiments/`](docs/experiments/) (hipótese, configuração, resultado e conclusão).

---

## Roadmap

### Fase 1: single-node

| Marco | Entrega                                                                                    | Status          |
| ----- | ------------------------------------------------------------------------------------------ | --------------- |
| M0    | Esqueleto: módulo, Makefile, lint, CI, documentação, ADRs                                  | 🚧 em andamento |
| M1    | Formato do registro e do batch, segmento em disco                                          | ⏳              |
| M2    | Índices, rolagem, retenção, fsync com group commit, recuperação após crash                 | ⏳              |
| M3    | Partição (ator, high watermark, long polling), camada de serviço, protocolo e servidor TCP | ⏳              |
| M4    | SDK Go e `ratactl`                                                                         | ⏳              |
| M5    | Consumer groups                                                                            | ⏳              |
| M6    | Idempotência (deduplicação no broker e no consumidor)                                      | ⏳              |
| M7    | Observabilidade, HTTP de operação e docker-compose                                         | ⏳              |
| M8    | Listener gRPC                                                                              | ⏳              |
| M9    | API HTTP de dados e testes de interoperabilidade                                           | ⏳              |
| M10   | `ratabench`, benchmarks e relatório (tag `v0.1.0`)                                         | ⏳              |

### Fase 2: distribuído

Grupo Raft de metadados (controller) e um grupo Raft por partição, fator de replicação por tópico, `acks=leader` e `acks=all`, transferência de liderança, producer idempotente, tracing com OpenTelemetry, chaos tests e checagem de linearizabilidade com Porcupine.

---

## Documentação

| Documento                                      | Conteúdo                                                        |
| ---------------------------------------------- | --------------------------------------------------------------- |
| [`docs/architecture.md`](docs/architecture.md) | Camadas, regras de dependência, fluxos e modelo de concorrência |
| [`docs/adr/`](docs/adr/)                       | Registros de decisões de arquitetura                            |
| `docs/protocol.md`                             | Especificação do protocolo TCP binário (M3)                     |
| `docs/guarantees.md`                           | Garantias de entrega, ordem e idempotência (M6)                 |
| `api/proto/ratatoskr/v1/`                      | Contrato gRPC comentado (M8)                                    |
| `api/openapi/`                                 | Especificação OpenAPI da API HTTP (M9)                          |

## Referências

- Jay Kreps, _The Log: What every software engineer should know about real-time data's unifying abstraction_ (2013)
- [Apache Kafka: Design](https://kafka.apache.org/documentation/#design) e o [KIP-500](https://cwiki.apache.org/confluence/display/KAFKA/KIP-500%3A+Replace+ZooKeeper+with+a+Self-Managed+Metadata+Quorum)
- Arquitetura do [Redpanda](https://docs.redpanda.com/) (thread-per-core e multi-Raft)
- [NATS JetStream: deduplicação de mensagens](https://docs.nats.io/nats-concepts/jetstream)
- Diego Ongaro e John Ousterhout, _In Search of an Understandable Consensus Algorithm_ (Raft, 2014)
- Martin Kleppmann, _Designing Data-Intensive Applications_, capítulo 5 (Replicação)

## Licença

Distribuído sob a licença [Apache 2.0](LICENSE).
