# Changelog

Todas as mudanças relevantes deste projeto são documentadas neste arquivo.

O formato segue o [Keep a Changelog 1.1.0](https://keepachangelog.com/pt-BR/1.1.0/)
e o projeto adota o [Versionamento Semântico](https://semver.org/lang/pt-BR/).
Enquanto a versão for `0.x`, o protocolo, a API e o formato em disco podem
mudar de forma incompatível entre versões.

## [Unreleased]

### Added

- Estrutura de pastas do projeto (fase 1 e espaço reservado para a fase 2).
- Módulo Go `github.com/Andersoncrs5/ratatoskr`, licença Apache-2.0,
  `.gitignore`, `.gitattributes` e `.editorconfig`.
- `Makefile` com os alvos `build`, `run`, `test` (com `-race` e `-shuffle`),
  `cover`, `lint`, `fuzz`, `bench`, `fmt`, `tidy`, `clean` e `run-cluster`
  (placeholder da fase 2); versão, commit e data injetados via `-ldflags`.
- Configuração do golangci-lint v2 com regras de arquitetura no `depguard`
  (núcleo independente de transporte, `pkg/` sem `internal/`, storage isolado,
  lista de dependências permitidas).
- `internal/clock`: interface `Clock` com implementação real e falsa
  (`Advance`, `Set`, `BlockUntil`) para testes sem `time.Sleep`.
- `internal/observability`: fábrica de logger `log/slog` (JSON ou texto) com
  nível alterável em tempo de execução.
- Binário `ratatoskr` com graceful shutdown (SIGINT/SIGTERM, ordem inversa de
  parada, prazo configurável, segundo Ctrl+C força a saída) e stubs de
  `ratactl` e `ratabench` com o comando `version`.
- CI no GitHub Actions: lint, `go mod tidy`, testes com `-race` (versão do
  `go.mod` e `stable`), fuzzing curto, build para linux/amd64, linux/arm64 e
  darwin/arm64, e `govulncheck`.
- Documentação inicial: README, CHANGELOG e `docs/architecture.md`.

[Unreleased]: https://github.com/Andersoncrs5/ratatoskr/commits/main
