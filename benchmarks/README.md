# Judex Benchmarks

This directory contains benchmark configuration, `bombardier` HTTP stress suites, an end-to-end concurrent Go load-test runner, and Go microbenchmarks.

## Benchmark Mode (No Rate Limiter + Max Queue)

Normal production defaults keep `RATE_LIMIT_ENABLED=true` and `QUEUE_CAPACITY=1000`.
For benchmarking, two config overrides eliminate rate-limit rejections and queue-capacity caps:

- `RATE_LIMIT_ENABLED=false` bypasses the Redis token-bucket middleware on `POST /judex/run`.
- `QUEUE_CAPACITY=max` sets the Redis queue limit to the platform maximum integer (`math.MaxInt`), preventing `429 queue is full` responses during burst/load testing.

### Option 1: Docker Compose Benchmark Stack

Start the benchmark stack (`redis`, `api`, `worker`) in benchmark mode:

```bash
docker compose -f docker-compose.yml -f benchmarks/docker-compose.benchmark.yml up --build -d redis api worker
```

Override worker concurrency, logging verbosity, or host ports when needed:

```bash
BENCH_API_PORT=18080 BENCH_REDIS_PORT=16379 BENCH_WORKER_METRICS_PORT=18081 \
WORKER_COUNT=8 BENCH_LOG_LEVEL=warn \
docker compose -f docker-compose.yml -f benchmarks/docker-compose.benchmark.yml up --build -d redis api worker
```

Stop the benchmark stack:

```bash
docker compose -f docker-compose.yml -f benchmarks/docker-compose.benchmark.yml down
```

### Option 2: Local Binaries (`benchmarks/benchmark.env`)

Start Redis, export `benchmarks/benchmark.env`, and run the built binaries directly:

```bash
set -a && source benchmarks/benchmark.env && set +a
./bin/api &
./bin/worker &
```

## Bombardier HTTP Benchmarks

`benchmarks/bombardier.sh` wraps `bombardier` against Judex endpoints and saves artifacts under `benchmarks/results/`.

Available modes:

- `smoke`: verifies `/health`, executes 1 job end-to-end, and sends 20 concurrent requests confirming zero `4xx` responses.
- `burst`: fixed request count (`-n`) at `-c` concurrency against `POST /judex/run`.
- `ladder`: sweeps request volumes (`1000 5000 10000 25000 50000 100000`) against `POST /judex/run`.
- `sustained`: fixed duration (`-d`) against `POST /judex/run`.
- `sweep`: ramps concurrency across `--levels` (default `"100 1000"`) against `POST /judex/run`.
- `health`: benchmarks `GET /health`.
- `result`: seeds one completed job and benchmarks `GET /judex/result/{id}`.
- `all`: runs `smoke`, `health`, `result`, `burst`, `ladder`, and `sweep`.

Note: `bombardier` sends one body file per invocation, so `--lang mixed` / `--lang random` in `bombardier.sh` splits request slices across all 5 language payloads (`python`, `c`, `cpp`, `go`, `java`) in round-robin or shuffled order. Use `benchmarks/loadtest --lang random` for true per-request random mixed language selection across concurrent workers.

Examples:

```bash
./benchmarks/bombardier.sh smoke --url http://localhost:8080 --lang python
./benchmarks/bombardier.sh ladder --url http://localhost:8080 --lang random --connections 100 --req-levels "1000 5000 10000 25000 50000 100000"
./benchmarks/bombardier.sh sweep --url http://localhost:8080 --lang random --levels "100 1000" --requests 5000
```

## Benchmark Makefile (`benchmarks/Makefile`)

Run benchmark targets directly from `benchmarks/` (`make -C benchmarks ...`) or from the repo root (`make bench-*`):

```bash
make -C benchmarks help
make -C benchmarks up
make -C benchmarks scale-ladder BASE_URL=http://localhost:8080        # 1k -> 100k random mixed
make -C benchmarks scale-1m BASE_URL=http://localhost:8080            # 1,000,000 random mixed
make -C benchmarks concurrent-100-1000 BASE_URL=http://localhost:8080 # 100 & 1000 concurrent random mixed
make -C benchmarks bombardier-ladder BASE_URL=http://localhost:8080   # 1k -> 100k via bombardier
make -C benchmarks bombardier-1m BASE_URL=http://localhost:8080       # 1,000,000 via bombardier
make -C benchmarks bombardier-concurrency BASE_URL=http://localhost:8080 # c=100 & c=1000 via bombardier
make -C benchmarks concurrent-e2e-100 BASE_URL=http://localhost:8080  # 100 concurrent end-to-end drain
make -C benchmarks all BASE_URL=http://localhost:8080
make -C benchmarks down
```

Root shortcuts: `make bench-up`, `make bench-smoke`, `make bench-scale`, `make bench-1m`, `make bench-concurrent`, `make bench-bombardier`, `make bench-load`, `make bench-all`, `make bench-down`.

> Note: Running 1,000,000 requests with `QUEUE_CAPACITY=max` stores ~1M job records and queue entries in Redis (~700–900 MiB RAM); use `make -C benchmarks reset` between large runs to flush Redis.

## Concurrent & End-to-End Load Testing (`benchmarks/loadtest`)

Because `POST /judex/run` is asynchronous, `bombardier` measures HTTP submission + Redis enqueue throughput. `benchmarks/loadtest` also supports true per-request random mixed languages (`--lang random`) and polls `GET /judex/result/{id}` to measure queue wait, sandbox execution time, end-to-end latency percentiles, and worker drain throughput.

Available modes:

- `e2e`: concurrent burst submission + full result drain (`--concurrency`, `--requests`, `--lang python|c|cpp|go|java|mixed|random`).
- `ladder`: sweeps `--requests-steps` (default `1000,5000,10000,25000,50000,100000`) at `--concurrency`.
- `load`: constant arrival-rate sustained load (`--rate`, `--duration`, `--concurrency`) with concurrent result polling.
- `capacity`: steps concurrency across `--steps` (default `100,1000`) until error rate exceeds `--max-error-rate`.
- `soak`: sustained concurrent saturation test over `--duration`.

Examples:

```bash
go run ./benchmarks/loadtest --mode ladder --lang random --concurrency 100 --requests-steps 1000,5000,10000,25000,50000,100000 --no-poll --out benchmarks/results/ladder.json
go run ./benchmarks/loadtest --mode capacity --lang random --steps 100,1000 --requests 1000 --no-poll
go run ./benchmarks/loadtest --mode e2e --lang random --concurrency 100 --requests 100 --out benchmarks/results/e2e-100.json
go run ./benchmarks/loadtest --mode load --lang random --rate 40 --concurrency 32 --duration 30s
```

## Go Microbenchmarks

Run in-process handler and Redis queue benchmarks (uses `miniredis` by default, or set `BENCH_REDIS_ADDR=localhost:6379` for real Redis):

```bash
go test -bench=. -benchmem ./benchmarks/...
BENCH_REDIS_ADDR=localhost:6379 go test -bench=. -benchmem ./benchmarks/...
```
