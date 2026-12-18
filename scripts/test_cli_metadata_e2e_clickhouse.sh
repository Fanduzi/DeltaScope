#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
COMPOSE_FILE="${ROOT_DIR}/docker/clickhouse-e2e-compose.yaml"
CH_CONTAINER="deltascope-clickhouse-e2e"
CH_HOST="127.0.0.1"
CH_PORT="19000"
CH_USER="deltascope"
CH_DB="analytics"
CH_PASSWORD="deltascope_pw"
export CH_PASSWORD
CH_BAD_PASSWORD="wrong_clickhouse_secret_pw"
export CH_BAD_PASSWORD
TMP_DIR=""
CLI_BIN=""
COMPOSE_STARTED=0

log() {
  printf '[ch-cli-metadata-e2e] %s\n' "$*"
}

fail() {
  printf '[ch-cli-metadata-e2e][FAIL] %s\n' "$*" >&2
  exit 1
}

compose() {
  docker compose -f "${COMPOSE_FILE}" "$@"
}

cleanup() {
  if [[ "${COMPOSE_STARTED}" == "1" ]]; then
    compose down -v --remove-orphans >/dev/null 2>&1 || true
  fi
  if [[ -n "${TMP_DIR}" && -d "${TMP_DIR}" ]]; then
    rm -rf "${TMP_DIR}"
  fi
  TMP_DIR=""
  CLI_BIN=""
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

build_cli() {
  TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/deltascope-ch-cli-e2e.XXXXXX")"
  CLI_BIN="${TMP_DIR}/deltascope"
  (
    cd "${ROOT_DIR}"
    go build -o "${CLI_BIN}" ./cmd/deltascope
  )
}

run_cli_capture() {
  local stdout_file="$1"
  local stderr_file="$2"
  shift 2

  set +e
  (
    cd "${ROOT_DIR}"
    "${CLI_BIN}" "$@"
  ) >"${stdout_file}" 2>"${stderr_file}"
  local exit_code=$?
  set -e
  return "${exit_code}"
}

assert_exit_code() {
  local actual="$1"
  local expected="$2"
  local label="${3:-}"
  [[ "${actual}" == "${expected}" ]] || fail "expected exit code ${expected}, got ${actual}${label:+ (${label})}"
}

assert_json_field_eq() {
  local json_file="$1"
  local field_path="$2"
  local expected="$3"

  python3 - "$json_file" "$field_path" "$expected" <<'PY'
import json
import sys

path = sys.argv[2].split(".")
expected = sys.argv[3]
with open(sys.argv[1], "r", encoding="utf-8") as handle:
    data = json.load(handle)
value = data
for part in path:
    if isinstance(value, list):
        value = value[int(part)]
    else:
        value = value.get(part)
actual = "" if value is None else str(value)
if actual != expected:
    raise SystemExit(f"expected {sys.argv[2]}={expected}, got {actual}")
PY
}

assert_json_rule_present() {
  local json_file="$1"
  local rule_id="$2"

  python3 - "$json_file" "$rule_id" <<'PY'
import json
import sys

with open(sys.argv[1], "r", encoding="utf-8") as handle:
    data = json.load(handle)
rule_id = sys.argv[2]
findings = list(data.get("global_findings", []))
for statement in data.get("statements", []):
    findings.extend(statement.get("findings", []))
if not any(item.get("rule_id") == rule_id for item in findings):
    raise SystemExit(f"expected rule_id {rule_id} in findings: {findings}")
PY
}

assert_json_rule_absent() {
  local json_file="$1"
  local rule_id="$2"

  python3 - "$json_file" "$rule_id" <<'PY'
import json
import sys

with open(sys.argv[1], "r", encoding="utf-8") as handle:
    data = json.load(handle)
rule_id = sys.argv[2]
findings = list(data.get("global_findings", []))
for statement in data.get("statements", []):
    findings.extend(statement.get("findings", []))
if any(item.get("rule_id") == rule_id for item in findings):
    raise SystemExit(f"did not expect rule_id {rule_id} in findings: {findings}")
PY
}

assert_only_clickhouse_rules() {
  local json_file="$1"

  python3 - "$json_file" <<'PY'
import json
import sys

with open(sys.argv[1], "r", encoding="utf-8") as handle:
    data = json.load(handle)
findings = list(data.get("global_findings", []))
for statement in data.get("statements", []):
    findings.extend(statement.get("findings", []))
leaked = [f.get("rule_id") for f in findings if not (str(f.get("rule_id", "")).startswith("ddl.ch.") or str(f.get("rule_id", "")).startswith("dml.ch."))]
if leaked:
    raise SystemExit(f"non-ClickHouse rules leaked onto ClickHouse audit: {leaked}")
PY
}

start_ch_stack() {
  log "starting ClickHouse fixtures"
  COMPOSE_STARTED=1
  compose up -d
  wait_for_health "${CH_CONTAINER}"
}

run_ch_suite() {
  local stdout_file
  local stderr_file
  local exit_code

  log "running ClickHouse metadata-aware CLI cases"

  # Case 1: clean ADD COLUMN on existing analytics.events
  stdout_file="$(mktemp "${TMP_DIR}/ch-clean-add.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/ch-clean-add.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit \
    --sql "ALTER TABLE analytics.events ADD COLUMN source LowCardinality(String) COMMENT 'source';" \
    --host "${CH_HOST}" --port "${CH_PORT}" --user "${CH_USER}" --password-env CH_PASSWORD \
    --database "${CH_DB}" --dialect clickhouse --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 0 "case1-clean-add-column"
  assert_json_field_eq "${stdout_file}" "context.mode" "metadata-aware"
  assert_json_field_eq "${stdout_file}" "context.dialect" "clickhouse"
  assert_json_field_eq "${stdout_file}" "context.schema" "analytics"
  assert_json_rule_absent "${stdout_file}" "ddl.ch.table.exists.require"
  assert_json_rule_absent "${stdout_file}" "ddl.ch.alter.add_column.exists.forbid"
  assert_only_clickhouse_rules "${stdout_file}"

  # Case 2: CREATE TABLE that already exists live -> blocker
  stdout_file="$(mktemp "${TMP_DIR}/ch-dup-table.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/ch-dup-table.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit \
    --sql "CREATE TABLE analytics.events (event_id UInt64 COMMENT 'id') ENGINE = MergeTree() ORDER BY event_id COMMENT 'dup';" \
    --host "${CH_HOST}" --port "${CH_PORT}" --user "${CH_USER}" --password-env CH_PASSWORD \
    --database "${CH_DB}" --dialect clickhouse --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 1 "case2-create-existing-table"
  assert_json_rule_present "${stdout_file}" "ddl.ch.table.create.exists.forbid"
  assert_only_clickhouse_rules "${stdout_file}"

  # Case 3: ALTER nonexistent table -> blocker
  stdout_file="$(mktemp "${TMP_DIR}/ch-missing-table.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/ch-missing-table.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit \
    --sql "ALTER TABLE analytics.no_such_table ADD COLUMN x String COMMENT 'x';" \
    --host "${CH_HOST}" --port "${CH_PORT}" --user "${CH_USER}" --password-env CH_PASSWORD \
    --database "${CH_DB}" --dialect clickhouse --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 1 "case3-alter-missing-table"
  assert_json_rule_present "${stdout_file}" "ddl.ch.table.exists.require"

  # Case 4a: Case-sensitive duplicate ADD COLUMN EventID on analytics.Events -> blocker
  stdout_file="$(mktemp "${TMP_DIR}/ch-dup-col.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/ch-dup-col.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit \
    --sql "ALTER TABLE analytics.Events ADD COLUMN EventID UInt64 COMMENT 'dup';" \
    --host "${CH_HOST}" --port "${CH_PORT}" --user "${CH_USER}" --password-env CH_PASSWORD \
    --database "${CH_DB}" --dialect clickhouse --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 1 "case4a-duplicate-case-sensitive-col"
  assert_json_rule_present "${stdout_file}" "ddl.ch.alter.add_column.exists.forbid"

  # Case 4b: Wrong-case DROP COLUMN eventid on analytics.Events -> column missing blocker
  stdout_file="$(mktemp "${TMP_DIR}/ch-wrong-case-col.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/ch-wrong-case-col.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit \
    --sql "ALTER TABLE analytics.Events DROP COLUMN eventid;" \
    --host "${CH_HOST}" --port "${CH_PORT}" --user "${CH_USER}" --password-env CH_PASSWORD \
    --database "${CH_DB}" --dialect clickhouse --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 1 "case4b-wrong-case-missing-col"
  assert_json_rule_present "${stdout_file}" "ddl.ch.alter.column.exists.require"

  # Case 5: Schema inference without --database/--schema for unique table audit_log in archive
  stdout_file="$(mktemp "${TMP_DIR}/ch-infer-schema.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/ch-infer-schema.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit \
    --sql "ALTER TABLE audit_log ADD COLUMN tag LowCardinality(String) COMMENT 'tag';" \
    --host "${CH_HOST}" --port "${CH_PORT}" --user "${CH_USER}" --password-env CH_PASSWORD \
    --dialect clickhouse --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 0 "case5-infer-schema"
  assert_json_field_eq "${stdout_file}" "context.schema" "archive"
  assert_json_field_eq "${stdout_file}" "context.schema_source" "inferred"

  # Case 6a: Unknown ON CLUSTER -> blocker
  stdout_file="$(mktemp "${TMP_DIR}/ch-bad-cluster.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/ch-bad-cluster.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit \
    --sql "CREATE TABLE analytics.new_events ON CLUSTER ghost_cluster (event_id UInt64 COMMENT 'id') ENGINE = MergeTree() ORDER BY event_id COMMENT 'new';" \
    --host "${CH_HOST}" --port "${CH_PORT}" --user "${CH_USER}" --password-env CH_PASSWORD \
    --database "${CH_DB}" --dialect clickhouse --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 1 "case6a-unknown-cluster"
  assert_json_rule_present "${stdout_file}" "ddl.ch.cluster.exists.require"

  # Case 6b: Known ON CLUSTER prod_cluster -> no cluster blocker
  stdout_file="$(mktemp "${TMP_DIR}/ch-good-cluster.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/ch-good-cluster.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit \
    --sql "CREATE TABLE analytics.new_events ON CLUSTER prod_cluster (event_id UInt64 COMMENT 'id') ENGINE = MergeTree() ORDER BY event_id COMMENT 'new';" \
    --host "${CH_HOST}" --port "${CH_PORT}" --user "${CH_USER}" --password-env CH_PASSWORD \
    --database "${CH_DB}" --dialect clickhouse --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 0 "case6b-known-cluster"
  assert_json_rule_absent "${stdout_file}" "ddl.ch.cluster.exists.require"

  # Case 7a: Distributed table pointing to missing local table -> blocker
  stdout_file="$(mktemp "${TMP_DIR}/ch-dist-missing.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/ch-dist-missing.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit \
    --sql "CREATE TABLE analytics.events_dist_bad (event_id UInt64 COMMENT 'id') ENGINE = Distributed(prod_cluster, analytics, missing_local, rand()) COMMENT 'bad dist';" \
    --host "${CH_HOST}" --port "${CH_PORT}" --user "${CH_USER}" --password-env CH_PASSWORD \
    --database "${CH_DB}" --dialect clickhouse --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 1 "case7a-distributed-missing-local"
  assert_json_rule_present "${stdout_file}" "ddl.ch.distributed.local_table.exists.require"
  assert_json_rule_absent "${stdout_file}" "ddl.ch.cluster.exists.require"

  # Case 7b: Distributed table pointing to existing analytics.events -> passes
  stdout_file="$(mktemp "${TMP_DIR}/ch-dist-ok.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/ch-dist-ok.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit \
    --sql "CREATE TABLE analytics.events_dist_ok (event_id UInt64 COMMENT 'id') ENGINE = Distributed(prod_cluster, analytics, events, rand()) COMMENT 'ok dist';" \
    --host "${CH_HOST}" --port "${CH_PORT}" --user "${CH_USER}" --password-env CH_PASSWORD \
    --database "${CH_DB}" --dialect clickhouse --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 0 "case7b-distributed-existing-local"
  assert_json_rule_absent "${stdout_file}" "ddl.ch.distributed.local_table.exists.require"
  assert_json_rule_absent "${stdout_file}" "ddl.ch.cluster.exists.require"

  # Case 8: Auth failure returns bounded exit 3 and never leaks password
  stdout_file="$(mktemp "${TMP_DIR}/ch-auth-fail.XXXXXX.out")"
  stderr_file="$(mktemp "${TMP_DIR}/ch-auth-fail.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit \
    --sql "ALTER TABLE analytics.events ADD COLUMN x String;" \
    --host "${CH_HOST}" --port "${CH_PORT}" --user "${CH_USER}" --password-env CH_BAD_PASSWORD \
    --database "${CH_DB}" --dialect clickhouse --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 3 "case8-auth-failure"
  if grep -Fq -- "${CH_BAD_PASSWORD}" "${stderr_file}" "${stdout_file}"; then
    fail "case8-auth-failure leaked password in output"
  fi

  # Case 9: Offline Query Access CLI for ClickHouse
  stdout_file="$(mktemp "${TMP_DIR}/ch-qa-offline.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/ch-qa-offline.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" query-access analyze \
    --dialect clickhouse \
    --sql "SELECT EventID, TenantName FROM analytics.Events WHERE TenantName = 'acme'"; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 0 "case9-qa-offline"
  assert_json_field_eq "${stdout_file}" "admission" "admissible"
  assert_json_field_eq "${stdout_file}" "read_classification" "read_only"

  log "all ClickHouse CLI metadata-aware E2E cases passed"
}

main() {
  require_cmd docker
  require_cmd go
  require_cmd python3

  trap cleanup EXIT

  build_cli
  start_ch_stack
  run_ch_suite
}

main "$@"
