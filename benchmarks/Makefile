BENCH_DIR := $(patsubst %/,%,$(dir $(abspath $(lastword $(MAKEFILE_LIST)))))
ROOT_DIR  := $(abspath $(BENCH_DIR)/..)
GO        ?= go

BASE_URL        ?= http://localhost:8080
WORKLOAD        ?= random
BOMBARDIER_LANG ?= random
CONCURRENCY    ?= 100
REQUEST_STEPS  ?= 1000,5000,10000,25000,50000,100000
BOMB_REQ_STEPS ?= 1000 5000 10000 25000 50000 100000
CONC_STEPS     ?= 100,1000
BOMB_CONC_STEPS ?= 100 1000
DRAIN_TIMEOUT  ?= 15m
RESULTS_DIR    ?= $(BENCH_DIR)/results

BENCH_COMPOSE := docker compose -f $(ROOT_DIR)/docker-compose.yml -f $(BENCH_DIR)/docker-compose.benchmark.yml

.PHONY: help up down reset smoke \
	scale-1k scale-5k scale-10k scale-25k scale-50k scale-100k scale-1m scale-ladder \
	concurrent-100 concurrent-1000 concurrent-100-1000 \
	concurrent-e2e-100 concurrent-e2e-1000 \
	bombardier-1k bombardier-10k bombardier-50k bombardier-100k bombardier-1m bombardier-ladder \
	bombardier-c100 bombardier-c1000 bombardier-concurrency \
	micro all

help: ## List all benchmark targets
	@grep -E '^[a-zA-Z0-9_-]+:.*?## ' $(MAKEFILE_LIST) | \
		awk 'BEGIN {FS = ":.*?## "}; {printf "\033[36m%-24s\033[0m %s\n", $$1, $$2}'

up: ## Start Redis, API, and Worker in benchmark mode (no rate limit, max queue)
	$(BENCH_COMPOSE) up --build -d redis api worker

down: ## Stop benchmark Compose stack
	$(BENCH_COMPOSE) down

reset: ## Flush Redis queue/store/stats in the benchmark stack
	$(BENCH_COMPOSE) exec -T redis redis-cli FLUSHALL

smoke: ## Run smoke test (health, e2e execution, 20-conn no-429 check)
	$(BENCH_DIR)/bombardier.sh smoke --url $(BASE_URL) --lang python

scale-1k: ## Run 1,000 random mixed-language requests (API + queue ingestion)
	cd $(ROOT_DIR) && $(GO) run ./benchmarks/loadtest --mode e2e --url $(BASE_URL) --lang $(WORKLOAD) --concurrency $(CONCURRENCY) --requests 1000 --no-poll --out $(RESULTS_DIR)/scale-1k.json

scale-5k: ## Run 5,000 random mixed-language requests (API + queue ingestion)
	cd $(ROOT_DIR) && $(GO) run ./benchmarks/loadtest --mode e2e --url $(BASE_URL) --lang $(WORKLOAD) --concurrency $(CONCURRENCY) --requests 5000 --no-poll --out $(RESULTS_DIR)/scale-5k.json

scale-10k: ## Run 10,000 random mixed-language requests (API + queue ingestion)
	cd $(ROOT_DIR) && $(GO) run ./benchmarks/loadtest --mode e2e --url $(BASE_URL) --lang $(WORKLOAD) --concurrency $(CONCURRENCY) --requests 10000 --no-poll --out $(RESULTS_DIR)/scale-10k.json

scale-25k: ## Run 25,000 random mixed-language requests (API + queue ingestion)
	cd $(ROOT_DIR) && $(GO) run ./benchmarks/loadtest --mode e2e --url $(BASE_URL) --lang $(WORKLOAD) --concurrency $(CONCURRENCY) --requests 25000 --no-poll --out $(RESULTS_DIR)/scale-25k.json

scale-50k: ## Run 50,000 random mixed-language requests (API + queue ingestion)
	cd $(ROOT_DIR) && $(GO) run ./benchmarks/loadtest --mode e2e --url $(BASE_URL) --lang $(WORKLOAD) --concurrency $(CONCURRENCY) --requests 50000 --no-poll --out $(RESULTS_DIR)/scale-50k.json

scale-100k: ## Run 100,000 random mixed-language requests (API + queue ingestion)
	cd $(ROOT_DIR) && $(GO) run ./benchmarks/loadtest --mode e2e --url $(BASE_URL) --lang $(WORKLOAD) --concurrency $(CONCURRENCY) --requests 100000 --no-poll --out $(RESULTS_DIR)/scale-100k.json

scale-1m: ## Run 1,000,000 random mixed-language requests (API + queue ingestion)
	cd $(ROOT_DIR) && $(GO) run ./benchmarks/loadtest --mode e2e --url $(BASE_URL) --lang $(WORKLOAD) --concurrency $(CONCURRENCY) --requests 1000000 --no-poll --out $(RESULTS_DIR)/scale-1m.json

scale-ladder: ## Run 1k to 100k random mixed-language request ladder
	cd $(ROOT_DIR) && $(GO) run ./benchmarks/loadtest --mode ladder --url $(BASE_URL) --lang $(WORKLOAD) --concurrency $(CONCURRENCY) --requests-steps $(REQUEST_STEPS) --no-poll --out $(RESULTS_DIR)/scale-ladder.json

concurrent-100: ## Run 100 concurrent random mixed-language requests (fast burst)
	cd $(ROOT_DIR) && $(GO) run ./benchmarks/loadtest --mode e2e --url $(BASE_URL) --lang $(WORKLOAD) --concurrency 100 --requests 1000 --no-poll --out $(RESULTS_DIR)/concurrent-100.json

concurrent-1000: ## Run 1000 concurrent random mixed-language requests (fast burst)
	cd $(ROOT_DIR) && $(GO) run ./benchmarks/loadtest --mode e2e --url $(BASE_URL) --lang $(WORKLOAD) --concurrency 1000 --requests 10000 --no-poll --out $(RESULTS_DIR)/concurrent-1000.json

concurrent-100-1000: ## Step concurrency through 100 and 1000 with random mixed languages
	cd $(ROOT_DIR) && $(GO) run ./benchmarks/loadtest --mode capacity --url $(BASE_URL) --lang $(WORKLOAD) --steps $(CONC_STEPS) --requests 1000 --no-poll --out $(RESULTS_DIR)/concurrent-100-1000.json

concurrent-e2e-100: ## Run 100 concurrent random mixed-language jobs end-to-end with sandbox drain
	cd $(ROOT_DIR) && $(GO) run ./benchmarks/loadtest --mode e2e --url $(BASE_URL) --lang $(WORKLOAD) --concurrency 100 --requests 100 --drain-timeout $(DRAIN_TIMEOUT) --out $(RESULTS_DIR)/concurrent-e2e-100.json

concurrent-e2e-1000: ## Run 1000 concurrent random mixed-language jobs end-to-end with sandbox drain
	cd $(ROOT_DIR) && $(GO) run ./benchmarks/loadtest --mode e2e --url $(BASE_URL) --lang $(WORKLOAD) --concurrency 1000 --requests 1000 --drain-timeout $(DRAIN_TIMEOUT) --out $(RESULTS_DIR)/concurrent-e2e-1000.json

bombardier-1k: ## Run bombardier with 1,000 requests
	$(BENCH_DIR)/bombardier.sh burst --url $(BASE_URL) --lang $(BOMBARDIER_LANG) --connections $(CONCURRENCY) --requests 1000

bombardier-10k: ## Run bombardier with 10,000 requests
	$(BENCH_DIR)/bombardier.sh burst --url $(BASE_URL) --lang $(BOMBARDIER_LANG) --connections $(CONCURRENCY) --requests 10000

bombardier-50k: ## Run bombardier with 50,000 requests
	$(BENCH_DIR)/bombardier.sh burst --url $(BASE_URL) --lang $(BOMBARDIER_LANG) --connections $(CONCURRENCY) --requests 50000

bombardier-100k: ## Run bombardier with 100,000 requests
	$(BENCH_DIR)/bombardier.sh burst --url $(BASE_URL) --lang $(BOMBARDIER_LANG) --connections $(CONCURRENCY) --requests 100000

bombardier-1m: ## Run bombardier with 1,000,000 requests
	$(BENCH_DIR)/bombardier.sh burst --url $(BASE_URL) --lang $(BOMBARDIER_LANG) --connections $(CONCURRENCY) --requests 1000000

bombardier-ladder: ## Run bombardier request ladder from 1k to 100k requests
	$(BENCH_DIR)/bombardier.sh ladder --url $(BASE_URL) --lang $(BOMBARDIER_LANG) --connections $(CONCURRENCY) --req-levels "$(BOMB_REQ_STEPS)"

bombardier-c100: ## Run bombardier at 100 concurrent connections
	$(BENCH_DIR)/bombardier.sh burst --url $(BASE_URL) --lang $(BOMBARDIER_LANG) --connections 100 --requests 1000

bombardier-c1000: ## Run bombardier at 1000 concurrent connections
	$(BENCH_DIR)/bombardier.sh burst --url $(BASE_URL) --lang $(BOMBARDIER_LANG) --connections 1000 --requests 10000

bombardier-concurrency: ## Run bombardier sweep across 100 and 1000 concurrent connections
	$(BENCH_DIR)/bombardier.sh sweep --url $(BASE_URL) --lang $(BOMBARDIER_LANG) --levels "$(BOMB_CONC_STEPS)" --requests 5000

micro: ## Run Go in-process handler and queue microbenchmarks
	cd $(ROOT_DIR) && $(GO) test -bench=. -benchmem ./benchmarks/...

all: smoke scale-ladder concurrent-100-1000 bombardier-ladder bombardier-concurrency concurrent-e2e-100 ## Run full benchmark suite (1k..100k random mixed + 100/1000 concurrency)
