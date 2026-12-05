#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
COMPOSE_FILE="${ROOT_DIR}/docker/pg-e2e-compose.yaml"
PG_CONTAINER="deltascope-pg-e2e"
PG_HOST="127.0.0.1"
PG_PORT="5500"
PG_USER="root"
PG_DATABASE="postgres"
PG_PASSWORD="root"
export PG_PASSWORD
TMP_DIR=""
CLI_BIN=""
COMPOSE_STARTED=0

log() {
  printf '[pg-cli-metadata-e2e] %s\n' "$*"
}

fail() {
  printf '[pg-cli-metadata-e2e][FAIL] %s\n' "$*" >&2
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
    local has_healthcheck
    has_healthcheck="$(docker inspect --format '{{if .Config.Healthcheck.Test}}yes{{else}}no{{end}}' "${container}" 2>/dev/null || true)"

    if [[ "${has_healthcheck}" == "yes" ]]; then
      status="$(docker inspect --format '{{.State.Health.Status}}' "${container}" 2>/dev/null || true)"
      if [[ "${status}" == "healthy" ]]; then
        return 0
      fi
    else
      status="$(docker inspect --format '{{.State.Status}}' "${container}" 2>/dev/null || true)"
      if [[ "${status}" == "running" ]]; then
        return 0
      fi
    fi
    sleep "${delay}"
  done

  fail "container ${container} did not become ready (last status: ${status:-unknown})"
}

build_cli() {
  TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/deltascope-pg-cli-e2e.XXXXXX")"
  CLI_BIN="${TMP_DIR}/deltascope"
  (
    cd "${ROOT_DIR}"
    CGO_ENABLED=1 go build -tags postgresql -o "${CLI_BIN}" ./cmd/deltascope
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

assert_stderr_contains() {
  local stderr_file="$1"
  local expected="$2"
  grep -Fq -- "${expected}" "${stderr_file}" || fail "expected stderr to contain ${expected}"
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
    raise SystemExit(f"expected rule_id {rule_id} in findings")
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
    raise SystemExit(f"did not expect rule_id {rule_id} in findings")
PY
}

assert_findings_text_absent() {
  local json_file="$1"
  local text="$2"

  python3 - "$json_file" "$text" <<'PY'
import json
import sys

with open(sys.argv[1], "r", encoding="utf-8") as f:
    data = json.load(f)
text = sys.argv[2]
findings = list(data.get("global_findings", []))
for stmt in data.get("statements", []):
    findings.extend(stmt.get("findings", []))
block = json.dumps(findings, ensure_ascii=False)
if text in block:
    raise SystemExit(f"did not expect '{text}' in findings")
PY
}

assert_json_field_exists() {
  local json_file="$1"
  local field_path="$2"

  python3 - "$json_file" "$field_path" <<'PY'
import json
import sys

path = sys.argv[2].split(".")
with open(sys.argv[1], "r", encoding="utf-8") as handle:
    data = json.load(handle)
value = data
for part in path:
    if isinstance(value, list):
        value = value[int(part)]
    else:
        value = value.get(part)
if value is None:
    raise SystemExit(f"expected {sys.argv[2]} to exist, got null")
PY
}

assert_no_unknown_table_state_gaps() {
  local json_file="$1"

  python3 - "$json_file" <<'PY'
import json
import sys

with open(sys.argv[1], "r", encoding="utf-8") as handle:
    data = json.load(handle)
for idx, stmt in enumerate(data.get("statements", [])):
    for gap in stmt.get("evidence_gaps", []):
        if gap.get("reason_code") == "unknown_table_state":
            raise SystemExit(f"statement {idx} emitted forbidden unknown_table_state gap: {gap}")
PY
}

assert_no_pg_prospective_internal_markers() {
  local json_file="$1"

  python3 - "$json_file" <<'PY'
import json
import sys

with open(sys.argv[1], "r", encoding="utf-8") as handle:
    raw = handle.read()

for token in (
    '"prospective"',
    '"Prospective"',
    "pg_prospective_columns_known",
    "PGProspectiveColumnsKnown",
    "pg_prospective_drop_dep_risk",
    "PGProspectiveDropDepRisk",
    "pg_target_stale",
    "PGTargetStale",
    "pg_table_temporary",
    "PGTableTemporary",
    "pg_drop_cascade",
    "PGDropCascade",
    "pg_partition_target",
    "PGPartitionTarget",
    "pg_target_catalog_qualified",
    "PGTargetCatalogQualified",
    "pg_foreign_key",
    "PGForeignKey",
    "pg_drop_schemas",
    "PGDropSchemas",
    "pg_drop_relations",
    "PGDropRelations",
):
    if token in raw:
        raise SystemExit(f"public JSON leaked internal marker {token}")

forbidden_keys = {
    "prospective",
    "pg_prospective_columns_known",
    "pgprospectivecolumnsknown",
    "pg_prospective_drop_dep_risk",
    "pgprospectivedropdeprisk",
    "pg_target_stale",
    "pgtargetstale",
    "pg_table_temporary",
    "pgtabletemporary",
    "pg_drop_cascade",
    "pgdropcascade",
    "pg_partition_target",
    "pgpartitiontarget",
    "pg_target_catalog_qualified",
    "pgtargetcatalogqualified",
    "pg_foreign_key",
    "pgforeignkey",
    "pg_drop_schemas",
    "pgdropschemas",
    "pg_drop_relations",
    "pgdroprelations",
}

def walk(node):
    if isinstance(node, dict):
        for key, value in node.items():
            if key.lower() in forbidden_keys:
                raise SystemExit(f"public JSON contains internal key {key}")
            walk(value)
    elif isinstance(node, list):
        for item in node:
            walk(item)

walk(json.loads(raw))
PY
}

assert_json_statement_finding() {
  local json_file="$1"
  local stmt_index="$2"
  local rule_id="$3"
  local expected_level="$4"
  shift 4

  python3 - "$json_file" "$stmt_index" "$rule_id" "$expected_level" "$@" <<'PY'
import json
import sys

json_file, stmt_index_raw, rule_id, exp_level = sys.argv[1:5]
meta_checks = sys.argv[5:]
stmt_index = int(stmt_index_raw)

with open(json_file, "r", encoding="utf-8") as handle:
    data = json.load(handle)

statements = data.get("statements", [])
if stmt_index < 0 or stmt_index >= len(statements):
    raise SystemExit(f"statement index {stmt_index} out of range (len={len(statements)})")

matches = [
    f for f in statements[stmt_index].get("findings", [])
    if f.get("rule_id") == rule_id
]
if len(matches) != 1:
    raise SystemExit(
        f"expected exactly 1 {rule_id} finding on statement {stmt_index}, got {len(matches)}: {statements[stmt_index].get('findings', [])}"
    )

finding = matches[0]
actual_level = finding.get("level")
if actual_level != exp_level:
    raise SystemExit(f"expected {rule_id} level={exp_level}, got {actual_level}: {finding}")

actual_idx = finding.get("statement_index", 0)
if actual_idx != stmt_index:
    raise SystemExit(f"expected {rule_id} statement_index={stmt_index}, got {actual_idx}: {finding}")

meta = finding.get("metadata") or {}
for spec in meta_checks:
    if spec.startswith("!="):
        key, forbidden = spec[2:].split("=", 1)
        if str(meta.get(key, "")) == forbidden:
            raise SystemExit(f"unexpected {rule_id} metadata.{key}={forbidden}: {finding}")
    else:
        key, expected = spec.split("=", 1)
        actual = meta.get(key)
        actual_str = "true" if actual is True else ("false" if actual is False else ("" if actual is None else str(actual)))
        if actual_str != expected:
            raise SystemExit(f"expected {rule_id} metadata.{key}={expected}, got {actual!r}: {finding}")
PY
}

assert_json_rule_location() {
  local json_file="$1"
  local rule_id="$2"
  local expected_file="$3"
  local expected_line="$4"
  local expected_col="$5"
  local forbid_reason="${6:-}"

  python3 - "$json_file" "$rule_id" "$expected_file" "$expected_line" "$expected_col" "$forbid_reason" <<'PY'
import json
import sys

json_file, rule_id, exp_file, exp_line, exp_col, forbid_reason = sys.argv[1:]
exp_line = int(exp_line)
exp_col = int(exp_col)

with open(json_file, "r", encoding="utf-8") as handle:
    data = json.load(handle)

matches = []
for stmt in data.get("statements", []):
    for finding in stmt.get("findings", []):
        if finding.get("rule_id") == rule_id:
            matches.append(finding)

if len(matches) != 1:
    raise SystemExit(f"expected exactly 1 {rule_id} finding, got {len(matches)}: {matches}")

finding = matches[0]
loc = finding.get("location") or {}
if loc.get("file") != exp_file or loc.get("line") != exp_line or loc.get("column") != exp_col:
    raise SystemExit(
        f"expected {rule_id} location {exp_file}:{exp_line}:{exp_col}, got {loc}"
    )

if forbid_reason and (finding.get("metadata") or {}).get("reason") == forbid_reason:
    raise SystemExit(f"unexpected {rule_id} reason {forbid_reason}: {finding}")
PY
}

write_pg_prospective_policy() {
  local policy_file="$1"
  local rules_json="${TMP_DIR}/pg-rules-catalog.json"

  "${CLI_BIN}" rules list --format json >"${rules_json}"
  python3 - "${rules_json}" "${policy_file}" <<'PY'
import json
import sys

rules_json, policy_file = sys.argv[1], sys.argv[2]
with open(rules_json, "r", encoding="utf-8") as handle:
    catalog = json.load(handle)

keep = {
    "ddl.table.exists.create.forbid",
    "ddl.table.exists.alter.require",
    "ddl.table.primary_key.bigint.require",
    "ddl.alter.add_column.exists.forbid",
    "ddl.alter.drop_column.exists.require",
    "ddl.alter.rename_column.exists.require",
    "ddl.alter.rename_column.target.exists.forbid",
    "ddl.create_index.columns.exists.require",
    "dml.table.exists.require",
}

lines = ["preset: strict", "overrides:"]
for entry in sorted(catalog.get("rules", []), key=lambda item: item["rule_id"]):
    rule_id = entry["rule_id"]
    if not entry.get("enabled", True) or rule_id in keep:
        continue
    lines.append(f'  "{rule_id}":')
    lines.append("    enabled: false")

with open(policy_file, "w", encoding="utf-8") as handle:
    handle.write("\n".join(lines) + "\n")
PY
}

start_pg_stack() {
  log "starting PostgreSQL fixtures"
  COMPOSE_STARTED=1
  compose up -d
  wait_for_health "${PG_CONTAINER}"
}

run_pg_suite() {
  local stdout_file
  local stderr_file
  local exit_code

  log "running PostgreSQL metadata-aware CLI cases"

  # Case 1: basic metadata-aware connection with qualified schema
  stdout_file="$(mktemp "${TMP_DIR}/pg-qualified.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/pg-qualified.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit --sql "delete from app.users where id = 1" --host "${PG_HOST}" --port "${PG_PORT}" --user "${PG_USER}" --password-env PG_PASSWORD --dialect postgresql --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 0 "case1-qualified"
  assert_json_field_eq "${stdout_file}" "context.mode" "metadata-aware"
  assert_json_field_eq "${stdout_file}" "context.dialect" "postgresql"
  assert_json_field_eq "${stdout_file}" "context.schema" "app"

  # Case 2: explicit --schema flag
  stdout_file="$(mktemp "${TMP_DIR}/pg-explicit-schema.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/pg-explicit-schema.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit --sql "delete from users where id = 1" --host "${PG_HOST}" --port "${PG_PORT}" --user "${PG_USER}" --password-env PG_PASSWORD --dialect postgresql --database "${PG_DATABASE}" --schema archive --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 0 "case2-explicit-schema"
  assert_json_field_eq "${stdout_file}" "context.schema" "archive"

  # Case 3: table existence check — create table that already exists
  stdout_file="$(mktemp "${TMP_DIR}/pg-exists.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/pg-exists.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit --sql "create table app.users (id bigserial primary key)" --host "${PG_HOST}" --port "${PG_PORT}" --user "${PG_USER}" --password-env PG_PASSWORD --dialect postgresql --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 1 "case3-table-exists"
  assert_json_rule_present "${stdout_file}" "ddl.table.exists.create.forbid"

  # Case 4: DELETE with plan estimation (planner impact)
  stdout_file="$(mktemp "${TMP_DIR}/pg-plan-delete.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/pg-plan-delete.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit --sql "delete from app.orders where user_id = 1" --host "${PG_HOST}" --port "${PG_PORT}" --user "${PG_USER}" --password-env PG_PASSWORD --dialect postgresql --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 0 "case4-plan-delete"
  assert_json_field_exists "${stdout_file}" "statements.0.impact"
  assert_json_field_eq "${stdout_file}" "statements.0.impact.source" "plan"

  # Case 5: UPDATE with plan estimation
  stdout_file="$(mktemp "${TMP_DIR}/pg-plan-update.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/pg-plan-update.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit --sql "update app.users set name = 'x' where id = 1" --host "${PG_HOST}" --port "${PG_PORT}" --user "${PG_USER}" --password-env PG_PASSWORD --dialect postgresql --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 0 "case5-plan-update"
  assert_json_field_exists "${stdout_file}" "statements.0.impact"
  assert_json_field_eq "${stdout_file}" "statements.0.impact.source" "plan"

  # Case 6: DROP CONSTRAINT → primary key mapping
  stdout_file="$(mktemp "${TMP_DIR}/pg-drop-constraint.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/pg-drop-constraint.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit --sql "alter table app.accounts drop constraint accounts_pkey" --host "${PG_HOST}" --port "${PG_PORT}" --user "${PG_USER}" --password-env PG_PASSWORD --dialect postgresql --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 1 "case6-drop-pk"
  assert_json_rule_present "${stdout_file}" "ddl.alter.drop_primary_key.forbid"

  # Case 7: rename column existence check
  stdout_file="$(mktemp "${TMP_DIR}/pg-rename-col.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/pg-rename-col.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit --sql "alter table app.users rename column missing_col to email" --host "${PG_HOST}" --port "${PG_PORT}" --user "${PG_USER}" --password-env PG_PASSWORD --dialect postgresql --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 1 "case7-rename-col"
  assert_json_rule_present "${stdout_file}" "ddl.alter.rename_column.exists.require"

  # Case 8: PostgreSQL ALTER INDEX ... RENAME maps to the PG-specific notice rule
  stdout_file="$(mktemp "${TMP_DIR}/pg-rename-idx.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/pg-rename-idx.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit --sql "alter index idx_accounts_email rename to idx_new" --host "${PG_HOST}" --port "${PG_PORT}" --user "${PG_USER}" --password-env PG_PASSWORD --dialect postgresql --database "${PG_DATABASE}" --schema app --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 0 "case8-rename-idx"
  assert_json_rule_present "${stdout_file}" "ddl.pg.alter_index.rename.notice"

  # Case 9: drop column existence check — column does not exist
  stdout_file="$(mktemp "${TMP_DIR}/pg-drop-col.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/pg-drop-col.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit --sql "alter table app.users drop column missing_col" --host "${PG_HOST}" --port "${PG_PORT}" --user "${PG_USER}" --password-env PG_PASSWORD --dialect postgresql --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 1 "case9-drop-col"
  assert_json_rule_present "${stdout_file}" "ddl.alter.drop_column.exists.require"

  # Case 10: CREATE UNIQUE INDEX prefix rule (statement-local, offline)
  stdout_file="$(mktemp "${TMP_DIR}/pg-unique-idx-prefix.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/pg-unique-idx-prefix.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit --sql "CREATE UNIQUE INDEX bad_email_unique ON users (email);" --dialect postgresql --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 0 "case10-unique-idx-prefix"
  assert_json_rule_present "${stdout_file}" "ddl.index.unique.prefix.require"

  # Case 11: ALTER TABLE ADD CONSTRAINT UNIQUE prefix rule (statement-local, offline)
  stdout_file="$(mktemp "${TMP_DIR}/pg-alter-add-constraint-unique.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/pg-alter-add-constraint-unique.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit --sql "ALTER TABLE users ADD CONSTRAINT bad_email_key UNIQUE (email);" --dialect postgresql --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 0 "case11-alter-add-constraint-unique"
  assert_json_rule_present "${stdout_file}" "ddl.alter.add_index.unique.prefix.require"

  # Case 12: ALTER TABLE ADD CONSTRAINT FOREIGN KEY — forbid + cross-schema advisory (statement-local, offline)
  stdout_file="$(mktemp "${TMP_DIR}/pg-alter-add-fk.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/pg-alter-add-fk.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit --sql "ALTER TABLE public.orders ADD CONSTRAINT fk_orders_approver FOREIGN KEY (approver_id) REFERENCES auth.users(id);" --dialect postgresql --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 1 "case12-alter-add-fk"
  assert_json_rule_present "${stdout_file}" "ddl.table.foreign_key.forbid"
  assert_json_rule_present "${stdout_file}" "ddl.pg.table.foreign_key.cross_schema.advisory"

  # Case 13: ALTER TABLE ADD CONSTRAINT CHECK — not_valid advisory + prefix naming (with config)
  local check_config
  check_config="$(mktemp "${TMP_DIR}/pg-check-policy.XXXXXX.yaml")"
  cat >"${check_config}" <<'CFG'
rules:
  ddl.constraint.check.name.prefix.require:
    enabled: true
    params:
      prefix: ck_
CFG

  stdout_file="$(mktemp "${TMP_DIR}/pg-alter-add-check.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/pg-alter-add-check.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit --sql "ALTER TABLE orders ADD CONSTRAINT amount_positive CHECK (amount >= 0);" --dialect postgresql --config "${check_config}" --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 0 "case13-alter-add-check"
  assert_json_rule_present "${stdout_file}" "ddl.pg.alter.add_check.not_valid.require"
  assert_json_rule_present "${stdout_file}" "ddl.constraint.check.name.prefix.require"

  # Case 14: ALTER TABLE ADD CONSTRAINT NOT VALID requires later VALIDATE (global rule, offline)
  stdout_file="$(mktemp "${TMP_DIR}/pg-not-valid-validate.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/pg-not-valid-validate.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit --sql "ALTER TABLE orders ADD CONSTRAINT chk_orders_amount CHECK (amount >= 0) NOT VALID;" --dialect postgresql --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 0 "case14-not-valid-validate"
  assert_json_rule_present "${stdout_file}" "ddl.pg.alter.not_valid_constraint.validate.require"

  # Case 15: default-policy dialect hygiene — no MySQL-family leakage under PG dialect
  stdout_file="$(mktemp "${TMP_DIR}/pg-hygiene.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/pg-hygiene.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit --sql "CREATE TABLE pg_smoke (id bigint primary key);" --dialect postgresql --format json --fail-on none; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 0 "case15-pg-hygiene"
  for rule_id in \
    ddl.table.charset.allowlist \
    ddl.table.engine.allowlist \
    ddl.table.row_format.allowlist \
    ddl.table.auto_increment.init_value.require \
    ddl.table.primary_key.unsigned.require \
    ddl.table.primary_key.auto_increment.require \
    ddl.table.primary_key.bigint.require \
    ddl.column.charset.allowlist \
    ddl.column.collation.allowlist \
    ddl.column.charset_collation.match.require \
    ddl.index.key_length.max_bytes.require; do
    assert_json_rule_absent "${stdout_file}" "${rule_id}"
  done
  for token in \
    UNSIGNED AUTO_INCREMENT auto_increment \
    CHARSET charset COLLATE collation \
    ENGINE ROW_FORMAT "ON UPDATE CURRENT_TIMESTAMP"; do
    assert_findings_text_absent "${stdout_file}" "${token}"
  done

  # Case 16: --database flag selects non-default database
  # The query_access_e2e database has a sentinel table app.query_access_only
  # that does NOT exist in the default postgres database.
  stdout_file="$(mktemp "${TMP_DIR}/pg-database.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/pg-database.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" query-access analyze --sql "SELECT id FROM app.query_access_only" --host "${PG_HOST}" --port "${PG_PORT}" --user "${PG_USER}" --password-env PG_PASSWORD --database query_access_e2e --schema app --dialect postgresql; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 0 "case16-database-selection"
  assert_json_field_eq "${stdout_file}" "admission" "admissible"

  # Case 17: default postgres database does NOT have the sentinel table
  # Without --database, the CLI defaults to postgres where query_access_only
  # does not exist, so the query must fail or be indeterminate.
  stdout_file="$(mktemp "${TMP_DIR}/pg-database-default.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/pg-database-default.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" query-access analyze --sql "SELECT id FROM app.query_access_only" --host "${PG_HOST}" --port "${PG_PORT}" --user "${PG_USER}" --password-env PG_PASSWORD --schema app --dialect postgresql; then
    exit_code=0
  else
    exit_code=$?
  fi
  # The default postgres database does not have query_access_only, so
  # metadata resolution should fail or return indeterminate.
  if [[ "${exit_code}" == "0" ]]; then
    # If it succeeded, verify it's NOT admissible (indeterminate or rejected)
    local admission
    admission="$(python3 -c 'import json, sys; print(json.load(open(sys.argv[1], encoding="utf-8")).get("admission", ""))' "${stdout_file}")"
    if [[ "${admission}" == "admissible" ]]; then
      fail "case17-default-database: expected non-admissible for default postgres, got admissible"
    fi
  fi

  # PostgreSQL minimal Prospective Schema State live PG17 E2E suite (M3-T3 / #161).
  local prospective_policy
  prospective_policy="${TMP_DIR}/pg-prospective-policy.yaml"
  write_pg_prospective_policy "${prospective_policy}"

  # Case 18 control: prove pg_prosp_orders is absent live and ddl.table.exists.alter.require is enabled.
  stdout_file="$(mktemp "${TMP_DIR}/pg-prospective-single-ctrl.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/pg-prospective-single-ctrl.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit \
    --sql "ALTER TABLE pg_prosp_orders ADD COLUMN x INT;" \
    --host "${PG_HOST}" --port "${PG_PORT}" --user "${PG_USER}" --password-env PG_PASSWORD \
    --dialect postgresql --database "${PG_DATABASE}" --schema public \
    --config "${prospective_policy}" --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 1 "case18-prospective-single-absence-control"
  assert_json_field_eq "${stdout_file}" "context.mode" "metadata-aware"
  assert_json_field_eq "${stdout_file}" "context.schema" "public"
  assert_json_field_eq "${stdout_file}" "verdict" "reject"
  assert_json_statement_finding "${stdout_file}" 0 "ddl.table.exists.alter.require" "blocker"
  assert_no_unknown_table_state_gaps "${stdout_file}"
  assert_no_pg_prospective_internal_markers "${stdout_file}"

  # Case 18: Single-file online CREATE TABLE -> ADD COLUMN -> RENAME COLUMN ->
  # CREATE INDEX (valid) -> ADD PRIMARY KEY (BIGINT) -> INSERT/UPDATE/DELETE -> PASS.
  local prospective_single_sql
  prospective_single_sql="${TMP_DIR}/pg-prospective-single.sql"
  cat >"${prospective_single_sql}" <<'SQL'
CREATE TABLE pg_prosp_orders (id BIGINT, "Email" TEXT);
ALTER TABLE pg_prosp_orders ADD COLUMN note TEXT;
ALTER TABLE pg_prosp_orders RENAME COLUMN "Email" TO mail;
CREATE INDEX idx_pg_prosp_orders_mail ON pg_prosp_orders (mail);
ALTER TABLE pg_prosp_orders ADD CONSTRAINT pg_prosp_orders_pkey PRIMARY KEY (id);
INSERT INTO pg_prosp_orders (id, mail, note) VALUES (1, 'a@example.com', 'ok');
UPDATE pg_prosp_orders SET note = 'updated' WHERE id = 1;
DELETE FROM pg_prosp_orders WHERE id = 1;
SQL
  stdout_file="$(mktemp "${TMP_DIR}/pg-prospective-single.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/pg-prospective-single.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit \
    --file "${prospective_single_sql}" \
    --host "${PG_HOST}" --port "${PG_PORT}" --user "${PG_USER}" --password-env PG_PASSWORD \
    --dialect postgresql --database "${PG_DATABASE}" --schema public \
    --config "${prospective_policy}" --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 0 "case18-prospective-single-pass"
  assert_json_field_eq "${stdout_file}" "context.mode" "metadata-aware"
  assert_json_field_eq "${stdout_file}" "context.dialect" "postgresql"
  assert_json_field_eq "${stdout_file}" "context.schema" "public"
  assert_json_field_eq "${stdout_file}" "verdict" "pass"
  assert_json_field_eq "${stdout_file}" "summary.blockers" "0"
  assert_json_field_eq "${stdout_file}" "summary.warnings" "0"
  assert_json_field_eq "${stdout_file}" "statements.6.impact.source" "shape"
  assert_json_field_eq "${stdout_file}" "statements.7.impact.source" "shape"
  assert_json_rule_absent "${stdout_file}" "ddl.table.exists.alter.require"
  assert_json_rule_absent "${stdout_file}" "ddl.table.primary_key.bigint.require"
  assert_json_rule_absent "${stdout_file}" "ddl.create_index.columns.exists.require"
  assert_json_rule_absent "${stdout_file}" "dml.table.exists.require"
  assert_no_unknown_table_state_gaps "${stdout_file}"
  assert_no_pg_prospective_internal_markers "${stdout_file}"

  # Case 19 control: prove app.orders exists live and fires ddl.table.exists.create.forbid
  # before verifying DROP -> CREATE suppresses the blocker.
  stdout_file="$(mktemp "${TMP_DIR}/pg-prospective-drop-create-ctrl.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/pg-prospective-drop-create-ctrl.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit \
    --sql "CREATE TABLE app.orders (id BIGINT);" \
    --host "${PG_HOST}" --port "${PG_PORT}" --user "${PG_USER}" --password-env PG_PASSWORD \
    --dialect postgresql --database "${PG_DATABASE}" --schema public \
    --config "${prospective_policy}" --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 1 "case19-prospective-drop-create-control"
  assert_json_field_eq "${stdout_file}" "context.mode" "metadata-aware"
  assert_json_field_eq "${stdout_file}" "verdict" "reject"
  assert_json_statement_finding "${stdout_file}" 0 "ddl.table.exists.create.forbid" "blocker"
  assert_no_unknown_table_state_gaps "${stdout_file}"
  assert_no_pg_prospective_internal_markers "${stdout_file}"

  # Case 19: Online DROP TABLE (pre-existing live table app.orders) -> CREATE TABLE
  # (same name) -> zero false-positive ddl.table.exists.create.forbid.
  stdout_file="$(mktemp "${TMP_DIR}/pg-prospective-drop-create.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/pg-prospective-drop-create.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit \
    --sql "DROP TABLE app.orders; CREATE TABLE app.orders (id BIGINT PRIMARY KEY);" \
    --host "${PG_HOST}" --port "${PG_PORT}" --user "${PG_USER}" --password-env PG_PASSWORD \
    --dialect postgresql --database "${PG_DATABASE}" --schema public \
    --config "${prospective_policy}" --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 0 "case19-prospective-drop-create"
  assert_json_field_eq "${stdout_file}" "verdict" "pass"
  assert_json_rule_absent "${stdout_file}" "ddl.table.exists.create.forbid"
  assert_no_unknown_table_state_gaps "${stdout_file}"
  assert_no_pg_prospective_internal_markers "${stdout_file}"

  # Case 20: Online DROP TABLE (pre-existing live table app.orders) -> INSERT INTO
  # that table -> catches dml.table.exists.require at statement 1 with table "orders".
  stdout_file="$(mktemp "${TMP_DIR}/pg-prospective-drop-insert.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/pg-prospective-drop-insert.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit \
    --sql "DROP TABLE app.orders; INSERT INTO app.orders (user_id, amount) VALUES (1, 10.50);" \
    --host "${PG_HOST}" --port "${PG_PORT}" --user "${PG_USER}" --password-env PG_PASSWORD \
    --dialect postgresql --database "${PG_DATABASE}" --schema public \
    --config "${prospective_policy}" --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 1 "case20-prospective-drop-insert"
  assert_json_field_eq "${stdout_file}" "verdict" "reject"
  assert_json_statement_finding "${stdout_file}" 1 "dml.table.exists.require" "blocker" "table=orders" "exists=false"
  assert_no_unknown_table_state_gaps "${stdout_file}"
  assert_no_pg_prospective_internal_markers "${stdout_file}"

  # Case 21: Online CREATE TABLE -> ALTER TABLE ADD COLUMN (duplicate) -> catches
  # ddl.alter.add_column.exists.forbid at statement 1 with reason_code=column_already_exists.
  stdout_file="$(mktemp "${TMP_DIR}/pg-prospective-dup-col.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/pg-prospective-dup-col.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit \
    --sql "CREATE TABLE dup_col_orders (id BIGINT PRIMARY KEY, email TEXT); ALTER TABLE dup_col_orders ADD COLUMN email TEXT;" \
    --host "${PG_HOST}" --port "${PG_PORT}" --user "${PG_USER}" --password-env PG_PASSWORD \
    --dialect postgresql --database "${PG_DATABASE}" --schema public \
    --config "${prospective_policy}" --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 1 "case21-prospective-dup-col"
  assert_json_field_eq "${stdout_file}" "verdict" "reject"
  assert_json_statement_finding "${stdout_file}" 1 "ddl.alter.add_column.exists.forbid" "blocker" "reason_code=column_already_exists" "table=dup_col_orders" "name=email"
  assert_json_rule_absent "${stdout_file}" "ddl.table.exists.alter.require"
  assert_no_unknown_table_state_gaps "${stdout_file}"
  assert_no_pg_prospective_internal_markers "${stdout_file}"

  # Case 22: Online multi-file --dir ... --order ordered --schema public -> catches
  # ddl.create_index.columns.exists.require at statement 3 with exact file attribution
  # and column=missing_col while avoiding false table-not-found or BIGINT-PK blockers.
  local mf_dir="${TMP_DIR}/pg-prospective-multifile"
  mkdir -p "${mf_dir}"
  cat >"${mf_dir}/001_create.sql" <<'SQL'
CREATE TABLE mf_orders (id BIGINT, "Email" TEXT);
SQL
  cat >"${mf_dir}/002_alter_and_index.sql" <<'SQL'
ALTER TABLE mf_orders RENAME COLUMN "Email" TO mail;
CREATE INDEX idx_mf_orders_mail ON mf_orders (mail);
  CREATE INDEX idx_mf_orders_missing ON mf_orders (missing_col);
ALTER TABLE mf_orders ADD CONSTRAINT mf_orders_pkey PRIMARY KEY (id);
SQL
  stdout_file="$(mktemp "${TMP_DIR}/pg-prospective-multifile.XXXXXX.json")"
  stderr_file="$(mktemp "${TMP_DIR}/pg-prospective-multifile.XXXXXX.stderr")"
  if run_cli_capture "${stdout_file}" "${stderr_file}" audit \
    --dir "${mf_dir}" --order ordered \
    --host "${PG_HOST}" --port "${PG_PORT}" --user "${PG_USER}" --password-env PG_PASSWORD \
    --dialect postgresql --database "${PG_DATABASE}" --schema public \
    --config "${prospective_policy}" --format json; then
    exit_code=0
  else
    exit_code=$?
  fi
  assert_exit_code "${exit_code}" 1 "case22-prospective-multifile-ordered"
  assert_json_field_eq "${stdout_file}" "context.mode" "metadata-aware"
  assert_json_field_eq "${stdout_file}" "context.order" "ordered"
  assert_json_field_eq "${stdout_file}" "context.schema" "public"
  assert_json_field_eq "${stdout_file}" "verdict" "reject"
  assert_json_rule_absent "${stdout_file}" "ddl.table.exists.alter.require"
  assert_json_rule_absent "${stdout_file}" "ddl.alter.rename_column.exists.require"
  assert_json_rule_absent "${stdout_file}" "ddl.table.primary_key.bigint.require"
  assert_json_statement_finding "${stdout_file}" 3 "ddl.create_index.columns.exists.require" "blocker" "column=missing_col" "!=reason=table_not_found"
  assert_json_rule_location "${stdout_file}" "ddl.create_index.columns.exists.require" "${mf_dir}/002_alter_and_index.sql" 3 3 "table_not_found"
  assert_no_unknown_table_state_gaps "${stdout_file}"
  assert_no_pg_prospective_internal_markers "${stdout_file}"

  log "all PostgreSQL CLI metadata-aware e2e cases passed"
}

main() {
  require_cmd docker
  require_cmd python3
  require_cmd go
  trap cleanup EXIT

  build_cli
  start_pg_stack
  run_pg_suite
}

main "$@"
