BINARY  := ras-runner
MODULE  := $(shell head -1 go.mod | awk '{print $$2}')
VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT := $(shell git rev-parse --short HEAD 2>/dev/null || echo "unknown")
DATE   := $(shell git log -1 --format=%cd --date=format:'%Y-%m-%dT%H:%M:%SZ' 2>/dev/null || date -u +'%Y-%m-%dT%H:%M:%SZ')
LDFLAGS := -s -w -X main.version=$(VERSION)

.DEFAULT_GOAL := help
.PHONY: help build test test-raw clean

TEST_LOG ?= test-output.log
# Structured lines from go test -v: per-test RUN/PASS/FAIL/SKIP and per-package ok/FAIL.
TEST_FILTER := ^((=== RUN|=== CONT|--- PASS|--- FAIL|--- SKIP|    --- PASS|    --- FAIL)|^(ok|FAIL|PASS|---)|^\?)

help:
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "\033[36m%-15s\033[0m %s\n", $$1, $$2}'

build: ## Compile the ras-runner binary into ./dist
	@mkdir -p dist
	CGO_ENABLED=1 go build -trimpath -ldflags "$(LDFLAGS) -X main.version=$(VERSION) -X main.commit=$(COMMIT) -X main.builddate=$(DATE) -X 'main.rasengine=$$RAS_VERSION'" -o dist/$(BINARY) ./cmd/$(BINARY)

test: ## Run all Go tests (clean PASS/FAIL summary; full verbose log in $(TEST_LOG))
	CGO_ENABLED=1 go test -v ./... 2>&1 | tee $(TEST_LOG) | grep -E "$(TEST_FILTER)"

test-raw: ## Run all Go tests with full, unfiltered -v output
	CGO_ENABLED=1 go test -v ./...

clean: ## Remove the dist build output and $(TEST_LOG)
	rm -rf dist $(TEST_LOG)
