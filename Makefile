GO       := go
BIN_DIR  := bin
GO_FLAGS := -ldflags="-s -w"

IMAGES := python cpp c java go

.PHONY: help build build-api build-worker images run-api run-worker up down test lint vet fmt clean

help: ## List all available targets with descriptions
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | sort | \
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
