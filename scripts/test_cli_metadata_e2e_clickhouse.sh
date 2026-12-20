#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
COMPOSE_FILE="${ROOT_DIR}/docker/clickhouse-e2e-compose.yaml"
FIXTURE_DIR="${ROOT_DIR}/testdata/e2e/clickhouse"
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

query_ch() {
  docker exec "${CH_CONTAINER}" clickhouse-client \
    --user "${CH_USER}" \
    --password "${CH_PASSWORD}" \
    --query "$1"
}

snapshot_ch_state() {
  local out_file="$1"
  {
    echo "=== TABLES ==="
    query_ch "SELECT database, name, engine FROM system.tables WHERE database IN ('analytics', 'archive') ORDER BY database, name"
    echo "=== COLUMNS ==="
    query_ch "SELECT database, table, name, type FROM system.columns WHERE database IN ('analytics', 'archive') ORDER BY database, table, position"
    echo "=== COUNTS ==="
    query_ch "SELECT tbl, cnt FROM (SELECT 'analytics.events' AS tbl, count() AS cnt FROM analytics.events UNION ALL SELECT 'analytics.Events' AS tbl, count() AS cnt FROM analytics.Events UNION ALL SELECT 'archive.audit_log' AS tbl, count() AS cnt FROM archive.audit_log) ORDER BY tbl"
  } > "${out_file}"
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

assert_stmt_rule_present() {
  local json_file="$1"
  local stmt_idx="$2"
  local rule_id="$3"

  python3 - "$json_file" "$stmt_idx" "$rule_id" <<'PY'
import json
import sys

with open(sys.argv[1], "r", encoding="utf-8") as handle:
    data = json.load(handle)
idx = int(sys.argv[2])
rule_id = sys.argv[3]
stmts = data.get("statements", [])
if idx >= len(stmts):
    raise SystemExit(f"statement index {idx} out of range (len={len(stmts)})")
findings = stmts[idx].get("findings", [])
if not any(item.get("rule_id") == rule_id for item in findings):
    raise SystemExit(f"statement[{idx}] missing rule_id {rule_id}: {findings}")
PY
}

assert_stmt_rule_absent() {
  local json_file="$1"
  local stmt_idx="$2"
  local rule_id="$3"

  python3 - "$json_file" "$stmt_idx" "$rule_id" <<'PY'
import json
import sys

with open(sys.argv[1], "r", encoding="utf-8") as handle:
    data = json.load(handle)
idx = int(sys.argv[2])
rule_id = sys.argv[3]
stmts = data.get("statements", [])
if idx >= len(stmts):
    raise SystemExit(f"statement index {idx} out of range (len={len(stmts)})")
findings = stmts[idx].get("findings", [])
if any(item.get("rule_id") == rule_id for item in findings):
    raise SystemExit(f"statement[{idx}] unexpectedly contained rule_id {rule_id}: {findings}")
PY
}

assert_stmt_case_mismatch() {
  local json_file="$1"
  local stmt_idx="$2"
  local rule_id="$3"
  local expected_scope="$4"
  local expected_candidates_csv="$5"

  python3 - "$json_file" "$stmt_idx" "$rule_id" "$expected_scope" "$expected_candidates_csv" <<'PY'
import json
import sys

with open(sys.argv[1], "r", encoding="utf-8") as handle:
    data = json.load(handle)
idx = int(sys.argv[2])
rule_id = sys.argv[3]
scope = sys.argv[4]
expected = [item for item in sys.argv[5].split(",") if item]
stmts = data.get("statements", [])
if idx >= len(stmts):
    raise SystemExit(f"statement index {idx} out of range (len={len(stmts)})")
matches = [f for f in stmts[idx].get("findings", []) if f.get("rule_id") == rule_id]
if not matches:
    raise SystemExit(f"statement[{idx}] missing {rule_id}: {stmts[idx].get('findings', [])}")
finding = matches[0]
meta = finding.get("metadata") or {}
if meta.get("case_mismatch") is not True:
    raise SystemExit(f"statement[{idx}] {rule_id}: expected metadata.case_mismatch=True, got {meta}")
if meta.get("case_mismatch_scope") != scope:
    raise SystemExit(f"statement[{idx}] {rule_id}: expected scope={scope}, got {meta}")
if meta.get("case_mismatch_candidates") != expected:
    raise SystemExit(f"statement[{idx}] {rule_id}: expected candidates={expected}, got {meta.get('case_mismatch_candidates')}")
msg = finding.get("message", "")
for candidate in expected:
    if f'"{candidate}"' not in msg:
        raise SystemExit(f"statement[{idx}] {rule_id}: expected quoted candidate {candidate!r} in message {msg!r}")
PY
}

assert_stmt_no_case_mismatch() {
  local json_file="$1"
  local stmt_idx="$2"
  local rule_id="$3"

  python3 - "$json_file" "$stmt_idx" "$rule_id" <<'PY'
import json
import sys

with open(sys.argv[1], "r", encoding="utf-8") as handle:
    data = json.load(handle)
idx = int(sys.argv[2])
rule_id = sys.argv[3]
stmts = data.get("statements", [])
matches = [f for f in stmts[idx].get("findings", []) if f.get("rule_id") == rule_id]
if not matches:
    raise SystemExit(f"statement[{idx}] missing {rule_id}: {stmts[idx].get('findings', [])}")
meta = matches[0].get("metadata") or {}
if "case_mismatch" in meta:
    raise SystemExit(f"statement[{idx}] {rule_id}: unexpected case_mismatch metadata: {meta}")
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
  local before_state="${TMP_DIR}/db-state-before.txt"
  local after_offline_state="${TMP_DIR}/db-state-after-offline.txt"
  local after_all_state="${TMP_DIR}/db-state-after-all.txt"

  snapshot_ch_state "${before_state}"

  log "running ClickHouse constructed SQL offline & metadata-aware CLI cases"

  # Case 1: Offline clean migration fixture — proves mode=offline, zero DB connection, zero SQL execution
  stdout_file="$(mktemp "${TMP_DIR}/ch-01-offline-clean.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/ch-01-offline-clean.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit \
    --file "${FIXTURE_DIR}/01_offline_clean_migration.sql" \
    --dialect clickhouse --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 0 "case1-offline-clean-migration"
  assert_json_field_eq "${stdout_file}" "context.mode" "offline"
  assert_json_field_eq "${stdout_file}" "context.dialect" "clickhouse"
  assert_json_field_eq "${stdout_file}" "verdict" "pass"
  assert_only_clickhouse_rules "${stdout_file}"

  # Prove live ClickHouse state is untouched and never received any offline SQL
  snapshot_ch_state "${after_offline_state}"
  diff -u "${before_state}" "${after_offline_state}" || fail "case1-offline-clean-migration mutated live ClickHouse state"
  query_ch "SYSTEM FLUSH LOGS" >/dev/null 2>&1 || true
  local probe_hits
  probe_hits="$(query_ch "SELECT count() FROM system.query_log WHERE query LIKE '%offline_probe_never_created%' OR query LIKE '%offline_col_never_added%' OR query LIKE '%offline_never_inserted%'")"
  [[ "${probe_hits}" == "0" ]] || fail "case1-offline-clean-migration unexpectedly executed SQL on ClickHouse (query_log hits=${probe_hits})"

  # Case 2: Offline risky migration fixture — governance blockers + s3 credential redaction
  stdout_file="$(mktemp "${TMP_DIR}/ch-02-offline-risky.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/ch-02-offline-risky.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit \
    --file "${FIXTURE_DIR}/02_offline_risky_migration.sql" \
    --dialect clickhouse --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 1 "case2-offline-risky-migration"
  assert_json_field_eq "${stdout_file}" "context.mode" "offline"
  assert_json_field_eq "${stdout_file}" "verdict" "reject"
  assert_json_rule_present "${stdout_file}" "ddl.ch.table.order_by.nullable.forbid"
  assert_json_rule_present "${stdout_file}" "ddl.ch.table.primary_key.order_by_prefix.valid"
  assert_json_rule_present "${stdout_file}" "ddl.ch.column.nullable_low_cardinality.invalid"
  assert_json_rule_present "${stdout_file}" "ddl.ch.mv.to_table.require"
  assert_json_rule_present "${stdout_file}" "ddl.ch.mv.populate.forbid"
  assert_json_rule_present "${stdout_file}" "ddl.ch.mv.select_star.forbid"
  assert_json_rule_present "${stdout_file}" "ddl.ch.alter.mutation.delete.forbid"
  assert_json_rule_present "${stdout_file}" "ddl.ch.optimize.final.forbid"
  assert_json_rule_present "${stdout_file}" "ddl.ch.table.drop.forbid"
  assert_json_rule_present "${stdout_file}" "dml.ch.select.external_table_function.warn"
  assert_only_clickhouse_rules "${stdout_file}"
  if grep -Fq -- "ch-e2e-secret-token-987" "${stdout_file}" "${stderr_file}"; then
    fail "case2-offline-risky-migration leaked external table function secret in output"
  fi

  # Case 3: Live metadata clean ADD COLUMN on existing analytics.events
  stdout_file="$(mktemp "${TMP_DIR}/ch-03-clean-add.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/ch-03-clean-add.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit \
    --file "${FIXTURE_DIR}/03_metadata_clean_add_column.sql" \
    --host "${CH_HOST}" --port "${CH_PORT}" --user "${CH_USER}" --password-env CH_PASSWORD \
    --database "${CH_DB}" --dialect clickhouse --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 0 "case3-metadata-clean-add-column"
  assert_json_field_eq "${stdout_file}" "context.mode" "metadata-aware"
  assert_json_field_eq "${stdout_file}" "context.dialect" "clickhouse"
  assert_json_field_eq "${stdout_file}" "context.schema" "analytics"
  assert_json_rule_absent "${stdout_file}" "ddl.ch.table.exists.require"
  assert_json_rule_absent "${stdout_file}" "ddl.ch.alter.add_column.exists.forbid"
  assert_only_clickhouse_rules "${stdout_file}"

  # Case 4: Live metadata table lifecycle (duplicate create + truly missing alter)
  stdout_file="$(mktemp "${TMP_DIR}/ch-04-table-lifecycle.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/ch-04-table-lifecycle.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit \
    --file "${FIXTURE_DIR}/04_metadata_table_lifecycle.sql" \
    --host "${CH_HOST}" --port "${CH_PORT}" --user "${CH_USER}" --password-env CH_PASSWORD \
    --database "${CH_DB}" --dialect clickhouse --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 1 "case4-metadata-table-lifecycle"
  assert_stmt_rule_present "${stdout_file}" 0 "ddl.ch.table.create.exists.forbid"
  assert_stmt_no_case_mismatch "${stdout_file}" 1 "ddl.ch.table.exists.require"
  assert_only_clickhouse_rules "${stdout_file}"

  # Case 5: Live metadata intentional casing errors across column/table/database/cluster/distributed
  stdout_file="$(mktemp "${TMP_DIR}/ch-05-casing-errors.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/ch-05-casing-errors.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit \
    --file "${FIXTURE_DIR}/05_metadata_casing_errors.sql" \
    --host "${CH_HOST}" --port "${CH_PORT}" --user "${CH_USER}" --password-env CH_PASSWORD \
    --database "${CH_DB}" --dialect clickhouse --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 1 "case5-metadata-casing-errors"
  assert_json_field_eq "${stdout_file}" "context.mode" "metadata-aware"
  assert_stmt_case_mismatch "${stdout_file}" 0 "ddl.ch.alter.column.exists.require" "column" "EventID"
  assert_stmt_case_mismatch "${stdout_file}" 1 "ddl.ch.alter.column.exists.require" "column" "TenantName"
  assert_stmt_case_mismatch "${stdout_file}" 2 "ddl.ch.table.exists.require" "table" "Events,events"
  assert_stmt_case_mismatch "${stdout_file}" 3 "ddl.ch.table.exists.require" "database" "analytics"
  assert_stmt_case_mismatch "${stdout_file}" 4 "ddl.ch.cluster.exists.require" "cluster" "prod_cluster"
  assert_stmt_case_mismatch "${stdout_file}" 5 "ddl.ch.distributed.local_table.exists.require" "local_table" "Events,events"
  assert_only_clickhouse_rules "${stdout_file}"

  # Case 6: Exact case-sensitivity control on ADD COLUMN (EventID duplicate vs eventid distinct)
  stdout_file="$(mktemp "${TMP_DIR}/ch-06-exact-case-controls.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/ch-06-exact-case-controls.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit \
    --file "${FIXTURE_DIR}/06_metadata_exact_case_controls.sql" \
    --host "${CH_HOST}" --port "${CH_PORT}" --user "${CH_USER}" --password-env CH_PASSWORD \
    --database "${CH_DB}" --dialect clickhouse --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 1 "case6-metadata-exact-case-controls"
  assert_stmt_rule_present "${stdout_file}" 0 "ddl.ch.alter.add_column.exists.forbid"
  assert_stmt_rule_absent "${stdout_file}" 1 "ddl.ch.alter.add_column.exists.forbid"

  # Case 7: Truly unknown cluster & missing local table (no case_mismatch)
  stdout_file="$(mktemp "${TMP_DIR}/ch-07-cluster-dist-bad.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/ch-07-cluster-dist-bad.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit \
    --file "${FIXTURE_DIR}/07_metadata_cluster_and_distributed_bad.sql" \
    --host "${CH_HOST}" --port "${CH_PORT}" --user "${CH_USER}" --password-env CH_PASSWORD \
    --database "${CH_DB}" --dialect clickhouse --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 1 "case7-cluster-and-distributed-bad"
  assert_stmt_no_case_mismatch "${stdout_file}" 0 "ddl.ch.cluster.exists.require"
  assert_stmt_no_case_mismatch "${stdout_file}" 0 "ddl.ch.distributed.local_table.exists.require"

  # Case 8: Valid cluster prod_cluster & existing local table analytics.events
  stdout_file="$(mktemp "${TMP_DIR}/ch-08-cluster-dist-ok.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/ch-08-cluster-dist-ok.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit \
    --file "${FIXTURE_DIR}/08_metadata_cluster_and_distributed_ok.sql" \
    --host "${CH_HOST}" --port "${CH_PORT}" --user "${CH_USER}" --password-env CH_PASSWORD \
    --database "${CH_DB}" --dialect clickhouse --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 0 "case8-cluster-and-distributed-ok"
  assert_json_rule_absent "${stdout_file}" "ddl.ch.cluster.exists.require"
  assert_json_rule_absent "${stdout_file}" "ddl.ch.distributed.local_table.exists.require"

  # Case 9: Schema inference without --database/--schema for unique table audit_log in archive
  stdout_file="$(mktemp "${TMP_DIR}/ch-09-infer-schema.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/ch-09-infer-schema.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit \
    --file "${FIXTURE_DIR}/09_metadata_schema_inference.sql" \
    --host "${CH_HOST}" --port "${CH_PORT}" --user "${CH_USER}" --password-env CH_PASSWORD \
    --dialect clickhouse --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 0 "case9-infer-schema"
  assert_json_field_eq "${stdout_file}" "context.schema" "archive"
  assert_json_field_eq "${stdout_file}" "context.schema_source" "inferred"

  # Case 10: Live system.parts active part count threshold warning
  stdout_file="$(mktemp "${TMP_DIR}/ch-10-active-parts.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/ch-10-active-parts.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit \
    --file "${FIXTURE_DIR}/10_metadata_active_parts.sql" \
    --config "${FIXTURE_DIR}/active_parts_policy.yaml" \
    --host "${CH_HOST}" --port "${CH_PORT}" --user "${CH_USER}" --password-env CH_PASSWORD \
    --database "${CH_DB}" --dialect clickhouse --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 0 "case10-active-parts-warning"
  assert_json_field_eq "${stdout_file}" "verdict" "review"
  assert_json_rule_present "${stdout_file}" "ddl.ch.parts.active.max_count"

  # Case 11: Multi-file ordered migration directory (--dir ... --order ordered)
  stdout_file="$(mktemp "${TMP_DIR}/ch-11-ordered-dir.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/ch-11-ordered-dir.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit \
    --dir "${FIXTURE_DIR}/ordered_dir" --order ordered \
    --host "${CH_HOST}" --port "${CH_PORT}" --user "${CH_USER}" --password-env CH_PASSWORD \
    --database "${CH_DB}" --dialect clickhouse --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 1 "case11-ordered-dir"
  assert_stmt_rule_absent "${stdout_file}" 0 "ddl.ch.table.exists.require"
  assert_stmt_case_mismatch "${stdout_file}" 1 "ddl.ch.alter.column.exists.require" "column" "EventID"

  # Case 12: Auth failure returns bounded exit 3 and never leaks password
  stdout_file="$(mktemp "${TMP_DIR}/ch-12-auth-fail.XXXXXX.out")"
  stderr_file="$(mktemp "${TMP_DIR}/ch-12-auth-fail.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit \
    --file "${FIXTURE_DIR}/03_metadata_clean_add_column.sql" \
    --host "${CH_HOST}" --port "${CH_PORT}" --user "${CH_USER}" --password-env CH_BAD_PASSWORD \
    --database "${CH_DB}" --dialect clickhouse --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 3 "case12-auth-failure"
  if grep -Fq -- "${CH_BAD_PASSWORD}" "${stderr_file}" "${stdout_file}"; then
    fail "case12-auth-failure leaked password in output"
  fi

  # Case 13a: Offline Query Access read-only fixture -> admissible (exit 0)
  stdout_file="$(mktemp "${TMP_DIR}/ch-13a-qa-read.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/ch-13a-qa-read.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" query-access analyze \
    --dialect clickhouse \
    --file "${FIXTURE_DIR}/11_query_access_read.sql"; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 0 "case13a-qa-read-offline"
  assert_json_field_eq "${stdout_file}" "admission" "admissible"
  assert_json_field_eq "${stdout_file}" "read_classification" "read_only"

  # Case 13b: Offline Query Access mutation write fixture -> rejected (exit 1)
  stdout_file="$(mktemp "${TMP_DIR}/ch-13b-qa-write.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/ch-13b-qa-write.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" query-access analyze \
    --dialect clickhouse \
    --file "${FIXTURE_DIR}/12_query_access_write.sql"; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 1 "case13b-qa-write-offline"
  assert_json_field_eq "${stdout_file}" "admission" "rejected"
  assert_json_field_eq "${stdout_file}" "read_classification" "not_read_only"

  # Case 14: Zero-execution & zero-side-effects proof across the entire suite
  snapshot_ch_state "${after_all_state}"
  diff -u "${before_state}" "${after_all_state}" || fail "case14-zero-side-effects: live ClickHouse state changed during audit E2E"

  log "all ClickHouse CLI offline & metadata-aware E2E cases passed (0 DB mutations verified)"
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
