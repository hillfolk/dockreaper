BINARY  := dockreaper
PKG     := github.com/hillfolk/dockreaper
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
DATE    ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)

LDFLAGS := -s -w \
	-X $(PKG)/cmd.version=$(VERSION) \
	-X $(PKG)/cmd.commit=$(COMMIT) \
	-X $(PKG)/cmd.date=$(DATE)

.PHONY: build run test test-cover lint tidy clean install release-snapshot help

build: ## Build the binary into bin/
	go build -ldflags "$(LDFLAGS)" -o bin/$(BINARY) .

run: ## Run a read-only Docker resource scan
	go run . scan

test: ## Run tests with the race detector
	go test -race ./...

test-cover: ## Run tests and report total coverage
	go test -race -covermode=atomic -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out | tail -1

lint: ## Run golangci-lint
	golangci-lint run

tidy: ## Tidy go.mod / go.sum
	go mod tidy

clean: ## Remove build artifacts
	rm -rf bin/ dist/ completions/ coverage.out

install: ## Install the binary into GOBIN
	go install -ldflags "$(LDFLAGS)" .

release-snapshot: ## Build a local snapshot release with GoReleaser
	goreleaser release --snapshot --clean

help: ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | \
		awk 'BEGIN{FS=":.*?## "}{printf "  \033[36m%-16s\033[0m %s\n", $$1, $$2}'

.DEFAULT_GOAL := help
