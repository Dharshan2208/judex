GO       := go
BIN_DIR  := bin
GO_FLAGS := -ldflags="-s -w"

IMAGES := python cpp c java go

.PHONY: help build build-api build-worker images run-api run-worker up down bench-up bench-down bench-reset bench-smoke bench-scale bench-1m bench-concurrent bench-bombardier bench-load bench-go bench-all test lint vet fmt clean

help: ## List all available targets with descriptions
	@grep -E '^[a-zA-Z0-9_-]+:.*?## ' $(MAKEFILE_LIST) | sort | \
		awk 'BEGIN {FS = ":.*?## "}; {printf "\033[36m%-20s\033[0m %s\n", $$1, $$2}'

# Build

build: build-api build-worker ## Build API and worker binaries

build-api: ## Build API binary
	$(GO) build $(GO_FLAGS) -o $(BIN_DIR)/api ./cmd/api

build-worker: ## Build worker binary
	$(GO) build $(GO_FLAGS) -o $(BIN_DIR)/worker ./cmd/worker

# Docker Sandbox Images

images: $(addprefix image-, $(IMAGES)) ## Build all sandbox Docker images

image-%:
	docker build -t judex-$* -f docker/$*/Dockerfile docker/$*

# Run

run-api: ## Start the API server (development)
	$(GO) run ./cmd/api

run-worker: ## Start the worker (development)
	$(GO) run ./cmd/worker

# Docker Compose
up: ## Start all services via Docker Compose
	docker compose up --build
	@echo "Services started. Run 'make down' to stop."

down: ## Stop all Docker Compose services
	docker compose down

# Benchmarks
bench-up: ## Start stack in benchmark mode (no rate limit, max queue)
	$(MAKE) -f benchmarks/Makefile up

bench-down: ## Stop benchmark Docker Compose stack
	$(MAKE) -f benchmarks/Makefile down

bench-reset: ## Flush Redis data in benchmark stack
	$(MAKE) -f benchmarks/Makefile reset

bench-smoke: ## Run benchmark smoke verification
	$(MAKE) -f benchmarks/Makefile smoke

bench-scale: ## Run 1k to 100k random mixed-language request ladder
	$(MAKE) -f benchmarks/Makefile scale-ladder

bench-1m: ## Run 1,000,000 random mixed-language requests
	$(MAKE) -f benchmarks/Makefile scale-1m

bench-concurrent: ## Run 100 and 1000 concurrent random mixed-language tests
	$(MAKE) -f benchmarks/Makefile concurrent-100-1000 bombardier-concurrency

bench-bombardier: ## Run bombardier 1k-100k ladder and 100/1000 concurrency sweeps
	$(MAKE) -f benchmarks/Makefile bombardier-ladder bombardier-concurrency

bench-load: ## Run end-to-end concurrent random mixed-language load test
	$(MAKE) -f benchmarks/Makefile concurrent-e2e-100

bench-go: ## Run Go microbenchmarks
	$(MAKE) -f benchmarks/Makefile micro

bench-all: ## Run full benchmark suite (1k..100k random mixed + 100/1000 concurrency)
	$(MAKE) -f benchmarks/Makefile all

# Code Quality

test: ## Run all tests with race detection
	$(GO) test ./... -v -race -count=1

vet: ## Run go vet
	$(GO) vet ./...

fmt: ## Format Go source files
	gofmt -s -w .

lint: ## Run golangci-lint (requires golangci-lint to be installed)
	golangci-lint run ./...

clean: ## Remove build artifacts
	rm -rf $(BIN_DIR)/
