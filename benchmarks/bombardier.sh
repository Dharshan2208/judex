#!/usr/bin/env bash
set -euo pipefail

export PATH="$HOME/go/bin:$PATH"

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PAYLOADS_DIR="$SCRIPT_DIR/payloads"

MODE="${1:-burst}"
if [[ $# -gt 0 ]]; then
  shift
fi

BASE_URL="${BASE_URL:-http://localhost:8080}"
LANG_NAME="${LANG_NAME:-python}"
CONNECTIONS="${CONNECTIONS:-100}"
REQUESTS="${REQUESTS:-2000}"
DURATION="${DURATION:-15s}"
TIMEOUT="${TIMEOUT:-15s}"
CONCURRENCY_LEVELS="${CONCURRENCY_LEVELS:-100 1000}"
REQUEST_LEVELS="${REQUEST_LEVELS:-1000 5000 10000 25000 50000 100000}"
FORMAT="${FORMAT:-pt}"
OUT_DIR="${OUT_DIR:-$SCRIPT_DIR/results/bombardier-$(date +%Y%m%d-%H%M%S)}"

usage() {
  cat <<'EOF'
Usage: benchmarks/bombardier.sh [mode] [options]

Modes:
  smoke       Check /health, submit & poll 1 job end-to-end, verify no 429 on 20 concurrent calls
  burst       Fixed request count (-n) against POST /judex/run at (-c) concurrency
  ladder      Sweep request counts (--req-levels, default 1k..100k) against POST /judex/run
  sustained   Fixed duration (-d) against POST /judex/run at (-c) concurrency
  sweep       Ramp concurrency across --levels (default: "100 1000") against POST /judex/run
  health      Benchmark GET /health baseline
  result      Seed 1 completed job and benchmark GET /judex/result/{id}
  all         Run smoke, health, result, burst, ladder, and sweep

Options:
  --url URL            Base API URL (default: http://localhost:8080)
  --lang LANG          Language payload: python|c|cpp|go|java|mixed|random (default: python)
  --connections N      Concurrent connections (default: 100)
  --requests N         Request count for burst mode (default: 2000)
  --req-levels "LIST"  Space-separated request counts for ladder mode (default: "1000 5000 10000 25000 50000 100000")
  --duration DUR       Duration for sustained/health/result (default: 15s)
  --timeout DUR        Per-request timeout (default: 15s)
  --levels "LIST"      Space-separated concurrency levels for sweep (default: "100 1000")
  --format pt|json     Bombardier output format (default: pt)
  --out DIR            Directory to save outputs
  -h, --help           Show this help
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --url) BASE_URL="$2"; shift 2 ;;
    --lang) LANG_NAME="$2"; shift 2 ;;
    --connections|-c) CONNECTIONS="$2"; shift 2 ;;
    --requests|-n) REQUESTS="$2"; shift 2 ;;
    --req-levels) REQUEST_LEVELS="$2"; shift 2 ;;
    --duration|-d) DURATION="$2"; shift 2 ;;
    --timeout|-t) TIMEOUT="$2"; shift 2 ;;
    --levels) CONCURRENCY_LEVELS="$2"; shift 2 ;;
    --format|-o) FORMAT="$2"; shift 2 ;;
    --out) OUT_DIR="$2"; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) echo "Unknown argument: $1" >&2; usage; exit 1 ;;
  esac
done

if ! command -v bombardier >/dev/null 2>&1; then
  echo "bombardier not found in PATH or \$HOME/go/bin" >&2
  exit 1
fi

if ! command -v curl >/dev/null 2>&1; then
  echo "curl not found in PATH" >&2
  exit 1
fi

ALL_LANGS=(python c cpp go java)
if [[ "$LANG_NAME" != "mixed" && "$LANG_NAME" != "random" ]]; then
  if [[ ! -f "$PAYLOADS_DIR/${LANG_NAME}.json" ]]; then
    echo "Unsupported language payload: $PAYLOADS_DIR/${LANG_NAME}.json" >&2
    exit 1
  fi
fi

mkdir -p "$OUT_DIR"
BASE_URL="${BASE_URL%/}"

select_langs() {
  if [[ "$LANG_NAME" == "random" ]]; then
    if command -v shuf >/dev/null 2>&1; then
      shuf -e "${ALL_LANGS[@]}"
    else
      printf '%s\n' "${ALL_LANGS[@]}"
    fi
  elif [[ "$LANG_NAME" == "mixed" ]]; then
    printf '%s\n' "${ALL_LANGS[@]}"
  else
    printf '%s\n' "$LANG_NAME"
  fi
}

print_health() {
  local label="$1"
  local body
  body="$(curl -fsS "$BASE_URL/health")"
  echo "[$label] /health: $body"
}

run_bombardier_post_single() {
  local name="$1"
  local conns="$2"
  local lang="$3"
  shift 3
  local payload_file="$PAYLOADS_DIR/${lang}.json"
  local ext="txt"
  if [[ "$FORMAT" == "json" || "$FORMAT" == "j" ]]; then
    ext="json"
  fi
  local out_file="$OUT_DIR/${name}.${ext}"

  echo "==> Running bombardier [$name] c=$conns url=$BASE_URL/judex/run payload=$lang"
  bombardier \
    -c "$conns" \
    -t "$TIMEOUT" \
    -l \
    -o "$FORMAT" \
    -m POST \
    -H "Content-Type: application/json" \
    -f "$payload_file" \
    "$@" \
    "$BASE_URL/judex/run" | tee "$out_file"
}

run_bombardier_post_requests() {
  local name="$1"
  local conns="$2"
  local total_reqs="$3"

  mapfile -t langs < <(select_langs)
  local count="${#langs[@]}"
  if [[ $count -eq 1 ]]; then
    run_bombardier_post_single "$name" "$conns" "${langs[0]}" -n "$total_reqs"
    return
  fi

  local base_reqs=$((total_reqs / count))
  local rem=$((total_reqs % count))
  local idx=0
  for lang in "${langs[@]}"; do
    local slice_reqs="$base_reqs"
    if [[ $idx -lt $rem ]]; then
      slice_reqs=$((slice_reqs + 1))
    fi
    if [[ $slice_reqs -gt 0 ]]; then
      local slice_conns="$conns"
      if [[ $slice_reqs -lt $slice_conns ]]; then
        slice_conns="$slice_reqs"
      fi
      run_bombardier_post_single "${name}-${lang}" "$slice_conns" "$lang" -n "$slice_reqs"
    fi
    idx=$((idx + 1))
  done
}

run_bombardier_get() {
  local name="$1"
  local conns="$2"
  local path="$3"
  shift 3
  local ext="txt"
  if [[ "$FORMAT" == "json" || "$FORMAT" == "j" ]]; then
    ext="json"
  fi
  local out_file="$OUT_DIR/${name}.${ext}"

  echo "==> Running bombardier [$name] c=$conns url=$BASE_URL$path"
  bombardier \
    -c "$conns" \
    -t "$TIMEOUT" \
    -l \
    -o "$FORMAT" \
    "$@" \
    "$BASE_URL$path" | tee "$out_file"
}

extract_json_field() {
  local json="$1"
  local field="$2"
  printf '%s' "$json" | sed -n "s/.*\"${field}\":\"\([^\"]*\)\".*/\1/p"
}

run_smoke() {
  print_health "before-smoke"

  local smoke_lang="$LANG_NAME"
  if [[ "$smoke_lang" == "mixed" || "$smoke_lang" == "random" ]]; then
    smoke_lang="python"
  fi
  local smoke_payload="$PAYLOADS_DIR/${smoke_lang}.json"

  local submit_resp
  submit_resp="$(curl -fsS -X POST -H "Content-Type: application/json" -d @"$smoke_payload" "$BASE_URL/judex/run")"
  local job_id
  job_id="$(extract_json_field "$submit_resp" "job_id")"
  if [[ -z "$job_id" ]]; then
    echo "Failed to extract job_id from response: $submit_resp" >&2
    exit 1
  fi
  echo "[smoke] submitted job_id=$job_id"

  local deadline=$((SECONDS + 30))
  local status=""
  local result_resp=""
  while [[ $SECONDS -lt $deadline ]]; do
    result_resp="$(curl -fsS "$BASE_URL/judex/result/$job_id")"
    status="$(extract_json_field "$result_resp" "status")"
    if [[ "$status" != "pending" && "$status" != "running" && -n "$status" ]]; then
      break
    fi
    sleep 0.25
  done
  echo "[smoke] terminal status=$status response=$result_resp"

  local burst_out
  burst_out="$(bombardier -c 20 -n 20 -t "$TIMEOUT" -p r -o json -m POST -H "Content-Type: application/json" -f "$smoke_payload" "$BASE_URL/judex/run")"
  echo "$burst_out" > "$OUT_DIR/smoke-ratecheck.json"
  if printf '%s' "$burst_out" | grep -q '"req4xx":[1-9]'; then
    echo "[smoke] WARNING: 4xx responses detected (is RATE_LIMIT_ENABLED=false?): $burst_out" >&2
    exit 1
  fi
  echo "[smoke] 20 concurrent requests accepted with 0 4xx responses"
  print_health "after-smoke"
}

run_result_bench() {
  local seed_lang="$LANG_NAME"
  if [[ "$seed_lang" == "mixed" || "$seed_lang" == "random" ]]; then
    seed_lang="python"
  fi
  local seed_payload="$PAYLOADS_DIR/${seed_lang}.json"

  local submit_resp
  submit_resp="$(curl -fsS -X POST -H "Content-Type: application/json" -d @"$seed_payload" "$BASE_URL/judex/run")"
  local job_id
  job_id="$(extract_json_field "$submit_resp" "job_id")"
  if [[ -z "$job_id" ]]; then
    echo "Failed to seed job for result benchmark: $submit_resp" >&2
    exit 1
  fi

  local deadline=$((SECONDS + 30))
  while [[ $SECONDS -lt $deadline ]]; do
    local result_resp status
    result_resp="$(curl -fsS "$BASE_URL/judex/result/$job_id")"
    status="$(extract_json_field "$result_resp" "status")"
    if [[ "$status" != "pending" && "$status" != "running" ]]; then
      break
    fi
    sleep 0.2
  done

  run_bombardier_get "result" "$CONNECTIONS" "/judex/result/$job_id" -d "$DURATION"
}

run_sweep() {
  for c in $CONCURRENCY_LEVELS; do
    local reqs="$REQUESTS"
    if [[ $reqs -lt $c ]]; then
      reqs="$c"
    fi
    print_health "pre-sweep-c$c"
    run_bombardier_post_requests "sweep-c${c}" "$c" "$reqs"
    print_health "post-sweep-c$c"
  done
}

run_ladder() {
  for n in $REQUEST_LEVELS; do
    local conns="$CONNECTIONS"
    if [[ $n -lt $conns ]]; then
      conns="$n"
    fi
    print_health "pre-ladder-n$n"
    run_bombardier_post_requests "ladder-n${n}" "$conns" "$n"
    print_health "post-ladder-n$n"
  done
}

case "$MODE" in
  smoke)
    run_smoke
    ;;
  burst)
    print_health "before-burst"
    run_bombardier_post_requests "burst" "$CONNECTIONS" "$REQUESTS"
    print_health "after-burst"
    ;;
  ladder)
    run_ladder
    ;;
  sustained)
    local_lang="$LANG_NAME"
    if [[ "$local_lang" == "mixed" || "$local_lang" == "random" ]]; then
      local_lang="python"
    fi
    print_health "before-sustained"
    run_bombardier_post_single "sustained" "$CONNECTIONS" "$local_lang" -d "$DURATION"
    print_health "after-sustained"
    ;;
  sweep)
    run_sweep
    ;;
  health)
    run_bombardier_get "health" "$CONNECTIONS" "/health" -d "$DURATION"
    ;;
  result)
    run_result_bench
    ;;
  all)
    run_smoke
    run_bombardier_get "health" "$CONNECTIONS" "/health" -d "$DURATION"
    run_result_bench
    print_health "before-burst"
    run_bombardier_post_requests "burst" "$CONNECTIONS" "$REQUESTS"
    print_health "after-burst"
    run_ladder
    run_sweep
    ;;
  -h|--help)
    usage
    ;;
  *)
    echo "Unknown mode: $MODE" >&2
    usage
    exit 1
    ;;
esac

echo "Saved benchmark artifacts to: $OUT_DIR"
