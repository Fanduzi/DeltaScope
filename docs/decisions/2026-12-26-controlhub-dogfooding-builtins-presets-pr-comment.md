# Decision: ControlHub Dogfooding Hardening — Deterministic Generated-Column Built-ins, Preset Refinement, and Offline PR Comment Clarity

- **Date:** 2026-12-26
- **Status:** Accepted
- **Related Decisions:**
  - [2026-12-05-dx-t2-policy-presets-and-overrides.md](2026-12-05-dx-t2-policy-presets-and-overrides.md)
  - [2026-12-05-dx-t3-action-output-and-pr-comment-contract.md](2026-12-05-dx-t3-action-output-and-pr-comment-contract.md)
  - [2026-12-05-v1-engine-dogfooding-fixes.md](2026-12-05-v1-engine-dogfooding-fixes.md)
  - [2026-12-21-v1-2-0-migration-directives-and-git-diff-audit.md](2026-12-21-v1-2-0-migration-directives-and-git-diff-audit.md)

## Context

Dogfooding DeltaScope `v1.2.0` live across `ControlHub`'s 75 historical Goose migrations (259 statements) and its real `v1.24.0`/`v1.25.0` PR workflows (`PR #445`, `PR #446`) confirmed fast incremental Goose auditing (`0.06–0.07s` locally, `21–26s` in GitHub Actions) and exposed three concrete friction points:

1. **False `unknown_function` gaps on standard MySQL generated columns:**
   Partial-unique generated columns in `ControlHub` migrations (`00053`, `00054`, `00055`, `00060`) use standard deterministic MySQL built-ins—notably `IF(...)` and `LPAD(...)` alongside already-recognized `CONCAT`, `UNHEX`, and `HEX`. Because `recognizedExpressionFunctions` in `internal/infrastructure/parser/tidb/expression_facts.go` omitted `if`, `lpad`, and other common pure scalar built-ins, five valid statements reported `create_table.column.expression_dependencies` / `alter_table.add_columns.column.expression_dependencies` (`reason: unknown_function`), downgrading audit `coverage.status` to `incomplete`.
2. **Catch-22 false positives from syntactic `MODIFY`/`CHANGE COLUMN` blanket bans in `standard`/`safety` presets:**
   In MySQL/TiDB, `ALTER TABLE ... MODIFY COLUMN` requires restating the full column definition (including `NOT NULL DEFAULT ''`) even when only changing collation or comments (e.g., `ControlHub` migrations `00030` and `00031`, converting `utf8mb4_bin` to `utf8mb4_0900_bin`). Although `ddl.alter.{modify,change}_column.compatibility.require` (T08-R1) already compares prior vs. target default/nullability state and blocks genuine changes while staying silent on identical restatements, the pure syntactic rules `ddl.alter.modify_column.explicit_default_change.forbid`, `ddl.alter.change_column.explicit_default_change.forbid`, and `ddl.alter.change_column.explicit_nullability_change.forbid` remained enabled in `standard` and `safety`—creating blockers on unchanged restatements. In addition, `ddl.alter.modify_column.explicit_nullability_change.unknown_prior_state.advisory` (`level: notice`) stayed enabled in `safety` only because its rule ID ends in `.advisory` rather than `.notice`, producing 17 offline notice rows when earlier `CALL` statements contaminated batch state.
3. **Offline PR comment clarity:**
   GitHub Actions PR comments printed `## DeltaScope SQL Audit — Passed` immediately above a table showing `Verdict: review` and `Coverage: unverified` whenever auditing offline without live database metadata, without explaining that `review`/`unverified` reflects the absence of live metadata rather than a policy finding.

## Decision

1. **Expand `recognizedExpressionFunctions` with locale- and timezone-independent deterministic MySQL/TiDB scalar built-ins:**
   - Add pure deterministic built-in scalar functions officially allowed in MySQL 8.0/8.4 and TiDB generated columns to `recognizedExpressionFunctions` in `internal/infrastructure/parser/tidb/expression_facts.go`:
     - Control flow: `if`, `nullif` (alongside `coalesce`, `ifnull`)
     - String/binary/encoding: `concat_ws`, `lpad`, `rpad`, `left`, `right`, `substring`, `substr`, `substring_index`, `trim`, `ltrim`, `rtrim`, `length`, `char_length`, `character_length`, `octet_length`, `replace`, `reverse`, `to_base64`, `from_base64` (alongside `concat`, `lower`, `upper`, `hex`, `unhex`, `sha2`)
     - Numeric/comparison: `ceil`, `ceiling`, `floor`, `round`, `sign`, `greatest`, `least` (alongside `abs`; `mod(a, b)` already lowers to `ast.BinaryOperationExpr`)
     - Pure JSON accessors/inspectors: `json_value`, `json_type`, `json_length`, `json_depth`, `json_valid`, `json_keys`, `json_contains`, `json_contains_path` (alongside `json_extract`, `json_unquote`, `json_object`, `json_array`, `json_quote`)
   - Keep all 23 non-deterministic built-ins in `nondeterministicGeneratedFunctions` rejected as blockers (including when nested inside `IF(...)`), keep TiDB expression-default allowlists (`tidbCreateDefaultFunctions`/`tidbAlterDefaultFunctions`) unchanged, and keep unrecognized functions (including `md5`, `t07_unknown_fn`, and schema-qualified calls) fail-closed as `unknown_function`.

2. **Move syntactic MySQL/TiDB `MODIFY`/`CHANGE` blanket bans to `strict` only, and align `safety` notice hygiene:**
   - Disable `ddl.alter.modify_column.explicit_default_change.forbid`, `ddl.alter.change_column.explicit_default_change.forbid`, and `ddl.alter.change_column.explicit_nullability_change.forbid` in `standard` and `safety` (`internal/domain/policy/presets.go`).
   - Disable pure-notice `ddl.alter.modify_column.explicit_nullability_change.unknown_prior_state.advisory` in `safety` (keeping it enabled in `standard` and `strict`).
   - Keep `strict` (`policy.Default()`) and the explicit-policy separation contract (`TestT08R1ExplicitPolicySeparation`) 100% unchanged.
   - Keep `ddl.alter.{modify,change}_column.compatibility.require`, metadata-aware `ddl.alter.modify_column.explicit_nullability_change.forbid`, and all four PostgreSQL single-purpose rules (`ddl.alter.{set,drop}_default.explicit_default_change.forbid`, `ddl.alter.{set,drop}_not_null.explicit_nullability_change.forbid`) enabled in `safety`, `standard`, and `strict`.
   - Correct stale documentation in `docs/reference/config.md` and `docs/reference/config.zh-CN.md` that previously described the three syntactic rules as metadata-aware.

3. **Add a concise offline-coverage note to `action.yml` PR comments:**
   - When any audited file in `action.yml` reports `coverage.status == "unverified"`, append one explanatory note after the file table explaining that offline audits run without live database metadata (`Verdict: review`, `Coverage: unverified`). Omit the note when all audited files have non-`unverified` coverage.

## Rationale

- Promoting proven-deterministic, locale/timezone-independent built-ins eliminates false `incomplete` coverage on real MySQL partial-unique generated columns without weakening non-deterministic rejection, TiDB expression-default bounds, or unknown-function privacy/fail-closed behavior.
- Refining `standard`/`safety` presets rather than changing `explicit_default_change.forbid`'s rule semantics honors `TestT08R1ExplicitPolicySeparation` and preserves exact `strict`/`Default()` compatibility while removing false blockers on MySQL `MODIFY COLUMN` restatements (since `compatibility.require` already blocks real default/nullability transitions).
- Keeping `CALL` contamination in `batchState` untouched preserves fail-honest schema proof when a migration invokes arbitrary stored procedures whose runtime effects cannot be proved statically.

## Public Contract

- Parser/audit JSON shapes, exit codes, rule IDs, `policy.Default()` (`strict`), and `outputs.result` in `action.yml` remain backward-compatible.
- `PresetStandard` disables `ddl.alter.modify_column.explicit_default_change.forbid`, `ddl.alter.change_column.explicit_default_change.forbid`, and `ddl.alter.change_column.explicit_nullability_change.forbid`.
- `PresetSafety` additionally disables `ddl.alter.modify_column.explicit_nullability_change.unknown_prior_state.advisory`.
- `action.yml` PR comments include one concise offline note whenever any audited row carries `coverage.status == "unverified"`.

## Deferred / Out Of Scope

- Timezone- or locale-dependent SQL functions (`date_format`, `from_unixtime`, `unix_timestamp`) remain outside `recognizedExpressionFunctions` because MySQL rejects or varies their behavior in generated columns.
- Routine execution semantics (`CALL`, `SIGNAL`, `SELECT ... INTO` local variables) remain intentionally unaudited and fail-closed (`batchState.contaminated = true`), so migrations following an earlier `CALL` statement continue to withhold unprovable prior-table facts honestly.

## Verification Evidence

- Parser & audit unit tests: `internal/infrastructure/parser/tidb/expression_facts_t07_test.go`, `internal/application/audit/coverage_t03_test.go`, `internal/domain/policy/presets_test.go`, `internal/application/audit/preset_test.go`, `internal/application/auditmeta/audit_t08r1_default_comparison_test.go`.
- SQL corpus fixture: `testdata/sql-corpus/mysql/ddl/supported/generated_column_deterministic_builtins.{sql,expected.yaml}`.
- Action contract tests: `scripts/test_action_yml.py` (`test_pr_comment_adds_offline_note_for_unverified_coverage`, 30/30 passing).
- Full gates (`make test`, `make pg-unit-test-gates`, `make sql-corpus-gates`, `make ddl-inventory-gate`, `make ddl-coverage-catalog-test`, `make docs-example-gates`, `make verification-hygiene-gate`, `make decision-record-gate`, `golangci-lint` default & `-tags postgresql`, and `make test-e2e-all`) plus live dogfooding verification against all 75 `ControlHub` Goose migrations.

## Links

- Parser facts & tests: [expression_facts.go](../../internal/infrastructure/parser/tidb/expression_facts.go), [expression_facts_t07_test.go](../../internal/infrastructure/parser/tidb/expression_facts_t07_test.go)
- Policy presets & tests: [presets.go](../../internal/domain/policy/presets.go), [presets_test.go](../../internal/domain/policy/presets_test.go), [preset_test.go](../../internal/application/audit/preset_test.go)
- Action & tests: [action.yml](../../action.yml), [test_action_yml.py](../../scripts/test_action_yml.py)
- Bilingual config reference: [config.md](../reference/config.md), [config.zh-CN.md](../reference/config.zh-CN.md)
- Corpus fixture: [generated_column_deterministic_builtins.sql](../../testdata/sql-corpus/mysql/ddl/supported/generated_column_deterministic_builtins.sql)
