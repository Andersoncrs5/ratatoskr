# ADR-0001: Usar um protocolo binário próprio sobre TCP como protocolo principal

- **Status:** Aceito
- **Data:** 2026-11-29
- **Marco:** M0.8 (detalhes do frame no ADR-0008, M3.8)

## Contexto

O Ratatoskr precisa de um protocolo principal, usado pelo SDK Go e otimizado
para o caminho quente (produce e fetch de alto volume). Os requisitos são:

1. **Throughput e latência:** o fetch deve poder enviar dados do segmento em
   disco direto para o socket, sem copiar para o espaço de usuário
   (zero-copy com `sendfile`).
2. **O batch trafega como bytes crus:** o broker valida o CRC, mas não
   decodifica registro por registro, nem na entrada nem na saída.
3. **Pipelining:** vários requests em voo na mesma conexão, casados por um
   identificador, para que a latência de rede não limite o throughput.
4. **Evolução:** o protocolo precisa mudar ao longo do projeto (novas APIs,
   novos campos) sem quebrar clientes existentes.
5. **Fase 2:** o mesmo formato de batch é a unidade de replicação.
6. **Interoperabilidade:** qualquer sistema deve conseguir usar o broker sem o
   SDK. Isso é atendido pelos transportes gRPC (porta 9093) e HTTP (8080),
   e não precisa ser resolvido pelo protocolo principal.

Compatibilidade com o protocolo do Kafka está explicitamente fora do escopo.

## Decisão

O protocolo principal é um **protocolo binário próprio, sobre TCP, na porta
9092**, com as seguintes características:

- **Frame com prefixo de tamanho:** cada mensagem começa com o tamanho total,
  seguido de **API key**, **versão da API** e **correlation ID**, e então o
  payload. Inteiros em big-endian (ordem de rede).
- **Versionado desde a primeira versão:** cada API tem versão própria. Um
  request `ApiVersions` permite ao cliente descobrir o que o broker suporta
  antes de usar qualquer outra API.
- **Pipelining:** o cliente pode enviar vários requests sem esperar as
  respostas; cada resposta carrega o correlation ID do request.
- **Batch opaco:** o batch de registros (formato de `pkg/record`) vai como um
  bloco de bytes com tamanho. O broker só valida o CRC.
- **Fetch zero-copy:** a resposta de fetch é composta por um cabeçalho montado
  em memória mais uma região do arquivo de segmento, enviada com `sendfile`
  quando a plataforma permitir.
- **Limites explícitos:** tamanho máximo de frame validado antes de alocar
  qualquer buffer.
- **Especificação pública:** `docs/protocol.md`, suficiente para escrever um
  cliente em outra linguagem.

O layout exato do frame, os tipos de campo e a política de ordem das respostas
são definidos no ADR-0008 (M3.8) e no ADR sobre o pipelining (M3.11).

## Alternativas consideradas

### Alternativa A: implementar o protocolo do Kafka

- **Prós:** compatibilidade com todo o ecossistema (clientes, ferramentas, Kafka
  Connect); formato maduro e bem documentado.
- **Contras:** dezenas de APIs, cada uma com muitas versões; seria necessário
  implementar a semântica exata do Kafka (transações, ACLs, quotas) para os
  clientes funcionarem; o projeto viraria um clone, e não um broker com
  decisões próprias.
- **Por que não:** está fora do escopo e transformaria o projeto num exercício
  de compatibilidade, em vez de aprendizado de design.

### Alternativa B: só gRPC

- **Prós:** contrato tipado (`.proto`), clientes gerados em qualquer linguagem,
  streaming, controle de fluxo do HTTP/2 e ferramentas prontas.
- **Contras:** o batch precisa ser copiado para dentro de uma mensagem
  protobuf, e a resposta passa pela pilha do HTTP/2, o que inviabiliza o
  `sendfile`. Há também o custo do framing do HTTP/2 e da serialização em
  cada mensagem, e menos controle sobre buffers e alocações.
- **Por que não:** perderíamos o zero-copy, que é um dos objetos de estudo do
  projeto. O gRPC continua existindo como segundo transporte (M8), voltado à
  interoperabilidade.

### Alternativa C: só HTTP/1.1 ou HTTP/2 com REST

- **Prós:** universal; qualquer linguagem e qualquer `curl` funcionam.
- **Contras:** sem pipelining real no HTTP/1.1 (ou com head-of-line blocking),
  overhead de cabeçalhos textuais por request, long polling caro em conexões.
- **Por que não:** inadequado como caminho quente. Continua existindo como
  terceiro transporte (M9), para acesso sem SDK.

### Alternativa D: protocolo textual, no estilo do NATS

- **Prós:** fácil de depurar com `telnet`; simples de implementar.
- **Contras:** parsing de texto é mais lento e mais sujeito a ambiguidades;
  payload binário exige um tamanho explícito de qualquer forma.
- **Por que não:** o ganho em depuração não compensa num broker orientado a
  batches binários. A depuração será feita com `ratactl` e com o fuzzing do
  codec.

## Consequências

### Positivas

- Controle total do caminho quente: buffers reaproveitados (`bufpool`),
  zero-copy no fetch, nenhuma serialização do batch no broker.
- O protocolo vira objeto de estudo e de benchmark (TCP próprio × gRPC × HTTP
  no M10), o que é útil para a pesquisa.
- O mesmo batch canônico serve aos três transportes e à replicação na fase 2.

### Negativas e riscos

- **Parser escrito à mão é superfície de ataque:** frames malformados podem
  causar pânico, leitura fora dos limites ou alocação gigante. Mitigação:
  fuzzing obrigatório do codec (`pkg/protocol/frame_fuzz_test.go`) e
  validação do tamanho antes de alocar.
- **Clientes em outras linguagens dão trabalho:** mitigação pelos transportes
  gRPC e HTTP e por uma especificação completa em `docs/protocol.md`.
- **A compatibilidade entre versões é responsabilidade nossa:** cada mudança no
  protocolo exige uma versão nova da API e testes com a versão anterior.
- **Zero-copy depende de plataforma:** `sendfile` só existe em alguns sistemas.
  É preciso um fallback com cópia, coberto pelo build cruzado do CI.

### O que isso exige daqui para frente

- `docs/protocol.md` atualizado a cada API nova (critério de pronto das etapas
  M3.9, M5.6 e M6.3).
- Fuzzing do frame e dos requests no CI.
- Testes de compatibilidade de versão quando a primeira API ganhar a versão 1.

## Como verificar

- O fuzzing de `pkg/protocol` roda no CI sem encontrar pânicos.
- Teste de integração com pipelining: vários requests em voo na mesma conexão,
  respostas casadas pelo correlation ID.
- No Linux, `strace -e trace=sendfile` durante um fetch mostra chamadas a
  `sendfile` (critério de pronto do M3.12).
- Testes de interoperabilidade (M9): o mesmo batch, produzido por TCP, é lido
  byte a byte idêntico por gRPC e HTTP.

## Referências e inspiração

- **Apache Kafka, documentação "Protocol" e "Design":** frame com tamanho,
  API key, versão e correlation ID; batch como unidade; uso de `sendfile`
  (seção _Efficiency_). Base direta desta decisão.
- **KIP-35 (Kafka):** request `ApiVersions` para negociação de versões.
- **Jay Kreps, "The Log":** o log e o batch como abstração central.
- **NATS:** protocolo simples e o argumento de que a simplicidade é uma
  funcionalidade. Considerado e descartado como modelo (Alternativa D).
