BINARY_NAME=argo-mcp
CMD=.

.PHONY: all run build test test-unit test-live fmt vet tidy clean docker-build build-push compose-up compose-down help

all: run

## run: run the gateway locally (needs MCP_AUTH_TOKEN)
run:
	MCP_AUTH_TOKEN=$${MCP_AUTH_TOKEN:?set MCP_AUTH_TOKEN} go run $(CMD)

## build: compile a static binary with version metadata (VERSION= COMMIT= override)
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
BUILD_DATE ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)

LDFLAGS = -s -w \
	-X github.com/pcmehrdad/argo-mcp/internal/version.Version=$(VERSION) \
	-X github.com/pcmehrdad/argo-mcp/internal/version.Commit=$(COMMIT) \
	-X github.com/pcmehrdad/argo-mcp/internal/version.BuildDate=$(BUILD_DATE)

## build: compile a static binary
build:
	CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o $(BINARY_NAME) $(CMD)

## test: run all unit tests
test test-unit:
	go test ./...

## test-live: run live contract tests against real upstreams
test-live:
	go test ./internal/contract -run 'TestLive_' -count=1 -v

## fmt: format all Go code
fmt:
	go fmt ./...

## vet: run go vet
vet:
	go vet ./...

## tidy: sync go.mod/go.sum
tidy:
	go mod tidy

## clean: remove build artifacts
clean:
	go clean
	rm -f $(BINARY_NAME)

## docker-build: build the Docker image locally
docker-build:
	docker build -t ghcr.io/pcmehrdad/argo-mcp:latest .

## build-push: multi-arch buildx push to registry
build-push:
	./build-push.sh

## compose-up: pull and start the stack
compose-up:
	docker compose pull
	docker compose up -d

## compose-down: stop the stack
compose-down:
	docker compose down

## help: list targets
help:
	@grep -E '^## ' $(MAKEFILE_LIST) | sed 's/## //'
