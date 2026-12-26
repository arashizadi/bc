SHELL := /usr/bin/env bash

APP_NAME := bc
CMD_PATH := ./cmd/bc
BIN_DIR := ./bin
EXE := $(if $(filter Windows_NT,$(OS)),.exe,)

.PHONY: init deps fmt fmt-check tidy build build-lean test vet race cover golden bench vulncheck snapshot ci run clean

init: deps fmt build

deps:
	go mod tidy

fmt:
	gofmt -w $(shell find cmd internal tools -type f -name '*.go')

fmt-check:
	@test -z "$$(gofmt -l $$(find cmd internal tools -type f -name '*.go'))" || \
	( echo "Go files need formatting. Run 'make fmt'."; \
	  gofmt -l $$(find cmd internal tools -type f -name '*.go'); \
	  exit 1 )

tidy:
	go mod tidy

build:
	mkdir -p $(BIN_DIR)
	go build -o $(BIN_DIR)/$(APP_NAME)$(EXE) $(CMD_PATH)

# A smaller binary without AI chat (leaves the Anthropic SDK out) and without syntax
# highlighting / rendered Markdown (leaves chroma and glamour out).
build-lean:
	mkdir -p $(BIN_DIR)
	go build -tags noai,norich -trimpath -ldflags "-s -w" -o $(BIN_DIR)/$(APP_NAME)$(EXE) $(CMD_PATH)

test:
	go test ./...

vet:
	go vet ./...

# Requires cgo and a C toolchain supported by the Go race runtime.
race:
	CGO_ENABLED=1 go test -race ./...

cover:
	go test -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out | tail -1

bench:
	go test ./internal/app -run '^$$' -bench . -benchmem

vulncheck:
	go run golang.org/x/vuln/cmd/govulncheck@latest ./...

# Local release dry run (requires goreleaser).
snapshot:
	goreleaser release --snapshot --clean

# Regenerate view snapshots after an intentional UI change.
golden:
	go test ./internal/app -run Golden -update

ci: fmt-check vet test

run:
	go run $(CMD_PATH)

clean:
	rm -rf $(BIN_DIR)
