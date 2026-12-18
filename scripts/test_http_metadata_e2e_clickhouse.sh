#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
COMPOSE_FILE="${ROOT_DIR}/docker/clickhouse-e2e-compose.yaml"
CH_CONTAINER="deltascope-clickhouse-e2e"

log() {
  printf '[http-metadata-e2e-ch] %s\n' "$*"
}

fail() {
  printf '[http-metadata-e2e-ch][FAIL] %s\n' "$*" >&2
  exit 1
}

compose() {
  docker compose -f "${COMPOSE_FILE}" "$@"
}

cleanup() {
  compose down -v --remove-orphans >/dev/null 2>&1 || true
}

require_cmd() {
  command -v "$1" >/dev/null 2>&1 || fail "missing required command: $1"
}

wait_for_health() {
  local container="$1"
  local retries="${2:-60}"
  local delay="${3:-2}"
  local status=""

  for ((i = 1; i <= retries; i++)); do
    status="$(docker inspect --format '{{.State.Health.Status}}' "${container}" 2>/dev/null || true)"
    if [[ "${status}" == "healthy" ]]; then
      return 0
    fi
    sleep "${delay}"
  done

  docker logs "${container}" >&2 || true
  fail "container ${container} did not become healthy (last status: ${status:-unknown})"
}

start_ch_stack() {
  log "starting ClickHouse fixtures"
  compose up -d
  wait_for_health "${CH_CONTAINER}"
}

run_ch_suite() {
  log "running HTTP metadata-aware ClickHouse e2e tests"
  (
    cd "${ROOT_DIR}"
    go test -tags='e2e' -count=1 -run 'TestRunServesMetadataAwareAuditOverRealClickHouse' -v ./cmd/deltascope-server
  )
}

main() {
  require_cmd docker
  require_cmd go

  trap cleanup EXIT

  start_ch_stack
  run_ch_suite
}

main "$@"
