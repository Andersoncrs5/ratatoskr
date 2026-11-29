
SHELL := bash
.SHELLFLAGS := -eu -o pipefail -c
.ONESHELL:
.DELETE_ON_ERROR:
MAKEFLAGS += --warn-undefined-variables
MAKEFLAGS += --no-builtin-rules

.DEFAULT_GOAL := help

MODULE   := $(shell go list -m)
BIN_DIR  := bin
BINARIES := ratatoskr ratactl ratabench

# --- Informações de build (injetadas via -ldflags) ----------------------------
# VERSION: tag mais próxima (ex.: v0.1.0-3-gabc1234-dirty) ou o hash se não houver tag.
# COMMIT : hash curto do HEAD.
# DATE   : data do COMMIT (não a hora atual) -> o mesmo commit gera o mesmo binário.
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
DATE    ?= $(shell git log -1 --format=%cI 2>/dev/null || echo unknown)

LDFLAGS := -s -w \
	-X main.version=$(VERSION) \
	-X main.commit=$(COMMIT) \
	-X main.date=$(DATE)

BUILD_ENV   := CGO_ENABLED=0
BUILD_FLAGS := -trimpath -ldflags "$(LDFLAGS)"

TEST_TIMEOUT ?= 5m
TEST_FLAGS   ?= -race -count=1 -shuffle=on -timeout=$(TEST_TIMEOUT)
PKGS         ?= ./...

FUZZ_TIME ?= 30s
FUZZ_PKGS ?= ./pkg/...

BENCH       ?= .
BENCH_COUNT ?= 6
BENCH_DIR   := bench-results

ARGS ?=

.PHONY: help
help:
	@awk 'BEGIN {FS = ":.*##"; printf "\nUso:\n  make \033[36m<alvo>\033[0m [VAR=valor]\n"} \
		/^[a-zA-Z0-9_-]+:.*?##/ { printf "  \033[36m%-14s\033[0m %s\n", $$1, $$2 } \
		/^##@/ { printf "\n\033[1m%s\033[0m\n", substr($$0, 5) }' $(MAKEFILE_LIST)
	@echo

.PHONY: build
build:
	@mkdir -p $(BIN_DIR)
	for b in $(BINARIES); do
		echo ">> build $$b ($(VERSION) $(COMMIT))"
		$(BUILD_ENV) go build $(BUILD_FLAGS) -o $(BIN_DIR)/$$b ./cmd/$$b
	done

.PHONY: run
run:
	go run -ldflags "$(LDFLAGS)" ./cmd/ratatoskr $(ARGS)

.PHONY: fmt
fmt:
	gofmt -s -w $$(go list -f '{{.Dir}}' $(PKGS))

.PHONY: tidy
tidy:
	go mod tidy
	go mod verify

.PHONY: clean
clean:
	rm -rf $(BIN_DIR) $(BENCH_DIR) coverage.out coverage.html *.prof *.pprof


.PHONY: test
test:
	go test $(TEST_FLAGS) $(PKGS)

.PHONY: cover
cover:
	go test -race -count=1 -covermode=atomic -coverprofile=coverage.out $(PKGS)
	go tool cover -html=coverage.out -o coverage.html
	go tool cover -func=coverage.out | tail -n 1

.PHONY: lint
lint:
	@echo ">> go vet"
	go vet $(PKGS)
	if ! command -v golangci-lint >/dev/null 2>&1; then
		echo "golangci-lint não encontrado. Instale: https://golangci-lint.run/welcome/install/" >&2
		exit 1
	fi
	echo ">> golangci-lint"
	golangci-lint run $(PKGS)

.PHONY: fuzz
fuzz:
	@# `go test -fuzz` só aceita UM pacote e UM alvo por vez: listamos e iteramos.
	found=0
	for pkg in $$(go list $(FUZZ_PKGS)); do
		for target in $$(go test -list '^Fuzz' "$$pkg" | grep '^Fuzz' || true); do
			found=1
			echo ">> fuzz $$pkg $$target ($(FUZZ_TIME))"
			go test -run='^$$' -fuzz="^$$target$$" -fuzztime=$(FUZZ_TIME) "$$pkg"
		done
	done
	if [ "$$found" -eq 0 ]; then echo ">> nenhum alvo Fuzz* encontrado em $(FUZZ_PKGS)"; fi

.PHONY: bench
bench:
	@mkdir -p $(BENCH_DIR)
	out="$(BENCH_DIR)/bench-$(COMMIT)-$$(date +%Y%m%d-%H%M%S).txt"
	go test -run='^$$' -bench='$(BENCH)' -benchmem -count=$(BENCH_COUNT) $(PKGS) | tee "$$out"
	echo ">> resultado salvo em $$out"

.PHONY: run-cluster
run-cluster:
	@echo "run-cluster: disponível na fase 2 (cluster com Raft)." >&2
	@exit 1