# DeltaScope v0.520.0 Release Notes

Release date: 2026-12-05

## Summary

v0.520.0 focuses on adoption and CI ergonomics across MySQL, TiDB, and PostgreSQL. It adds built-in policy presets (`safety`, `standard`, `strict`) with field-level YAML `overrides:`, removes high-noise default-policy false positives, introduces fail-closed inline SQL suppression (`-- deltascope:ignore`), adds multi-file/directory/glob and ordered migration-chain CLI auditing, upgrades the composite GitHub Action, and converges repository verification hygiene and internal architecture.

DeltaScope remains static analysis: it does not execute submitted SQL, return query results, or perform authorization.

## Policy Presets, Overrides, and Default-Policy Fixes (#152, #153)

- **Built-in presets:** Added `safety`, `standard`, and `strict` presets across CLI (`--preset` on `audit`, `config init`, `config lint`, `config show-default`, `config status`), HTTP (`POST /v1/audit`, `GET /v1/capabilities`), MCP (`audit_sql`, `get_capabilities`), and the Go SDK (`Request.Preset`). Selecting `strict` — or omitting a preset when no config file sets `preset:` — uses the shipped `policy.Default()` baseline.
- **Incremental YAML `overrides:`:** Policy YAML files now accept `preset:` and field-level `overrides:` alongside legacy whole-rule `rules:`, decoded strictly with unknown-field rejection. Only explicitly specified `enabled`, `level`, and `params` keys overwrite the baseline. Invalid or conflicting presets fail closed before opening metadata connections.
- **Reduced default false positives:** Auto-increment, auto-random, identity, generated, and PostgreSQL serial columns no longer require an authored default. PostgreSQL `bigserial` and `serial8` qualify as bigint primary keys. Inline table and column comment rules apply to MySQL and TiDB (where comments are authored inline). PostgreSQL `ADD COLUMN ... NOT NULL DEFAULT` skips the table-rewrite advisory for classified constant literals while keeping it for non-literal expressions. Catalog rule summaries no longer repeat the action verb.

## Inline Suppression and Multi-File Migration CLI (#155, #156)

- **Structured `Inline Suppression`:** Top-level statements across MySQL, TiDB, and PostgreSQL accept leading `-- deltascope:ignore <rule_id>[, ...] reason="<explanation>"` comments, controlled by `inline_suppression:` (`enabled: true`, `allow_blocker: false` by default).
- **Fail-closed visibility:** Wildcards, invalid syntax, unknown rule IDs, disabled suppression, and disallowed blocker suppressions in parsable or comment-only chunks stay fail-closed and appear in `rejected_suppressions` with bounded messages (never echoing raw comment text); chunks that fail SQL parsing emit `parser_error` diagnostics instead. `EvidenceGaps`, `Unsupported`, `Diagnostics`, parser errors, `audit.resource_limit`, and `GlobalFindings` cannot be suppressed inline. Applied suppressions appear explicitly in JSON, Markdown, GitHub Summary, SARIF 2.1.0 (`inSource`), SDK, HTTP, and MCP. Input SQL without directives produces byte-identical output.
- **Multi-file and ordered migration-chain CLI:** `deltascope audit` adds repeatable `--file`, `--dir`, and `--glob` selectors with `--order independent|ordered` (default `independent`). Each file keeps isolated BOM, `DELIMITER`, comment/quote, inline-suppression, and 1-based line/column state; `--order ordered` evaluates cross-file batch rules across dialects, and on MySQL and TiDB also shares `Prospective Schema State` and the ordered statement budget across files. One shared metadata client serves the batch, per-file attribution flows through all six output formats plus `--quiet`, and single-input output remains byte-identical.

## Composite GitHub Action and Quick Start (#154)

- `action.yml` adds `dialect`, `preset`, and `target-version` inputs, Linux and macOS runner support, native `github-actions` annotations and `github-summary`, a structured `outputs.result` schema (`{file, exit_code, verdict, coverage, summary, findings}` excluding raw SQL and stderr), and opt-in idempotent PR comment upsert (`<!-- deltascope-sql-audit-comment -->`).
- Shortened the bilingual Quick Start in `README.md` and `README_ZH.md`; full audit contracts remain in the English and Chinese audit capability matrices.

## Repository Hygiene and Architecture Convergence (#157, #158)

- **Lightweight `docs/verification/`:** Pruned 37,832 historical raw dump files from the current tree (`~2.8 GiB → 2.7 MiB` on disk) without rewriting Git history or tags. All 370 original Markdown verification summaries remain byte-for-byte intact, historical raw paths remain retrievable via [ARCHIVE_INDEX.md](../verification/ARCHIVE_INDEX.md) at `3036bb52` and `v0.515.0`, and `make verification-hygiene-gate` enforces `.md`/`.sha256` file limits going forward.
- **PG pipeline & modularization:** Consolidated the 53 sequential PostgreSQL metadata enrichment calls into a declarative pipeline (`pgEnrichmentPasses` and `pgEnrichmentSession`, establishing the attachment seam for future PostgreSQL `Prospective Schema State`) and split the four largest production Go files (`tidb/extractor.go`, `audit/batch_state.go`, `mysql/provider.go`, `postgresql/extractor_ddl_alter.go`) within their packages with zero behavior changes. See [architecture-review-2026-12-05.md](../quality/architecture-review-2026-12-05.md).

## Compatibility and Remaining Boundaries

- Composite action callers reading the legacy raw `outputs.result[].output` string must migrate to the structured fields (`file`, `exit_code`, `verdict`, `coverage`, `summary`, `findings`).
- Default-policy false-positive fixes (#152) remove spurious findings on matching DDL statements and can change those audits from `review`/`reject` to `pass`.
- `level` remains the public Finding Level field; no `severity` field is introduced. Query Access surfaces and MCP query-access non-availability are unchanged.
- PostgreSQL `Prospective Schema State` is not implemented in this release; `pgEnrichmentSession` only establishes its internal seam. Five PostgreSQL parser-upgrade candidates remain pinned parser errors pending an upstream `pg_query_go` release (#149).

### Decision Records

- [DX-T1 (#152) Default false-positive fixes](../decisions/2026-12-05-dx-t1-default-false-positive-fixes.md)
- [DX-T2 (#153) Built-in presets and incremental overrides](../decisions/2026-12-05-dx-t2-policy-presets-and-overrides.md)
- [DX-T3 (#154) Composite action output and PR comment contract](../decisions/2026-12-05-dx-t3-action-output-and-pr-comment-contract.md)
- [M2-T1 (#155) Structured inline SQL suppression](../decisions/2026-12-05-m2-t1-inline-sql-suppression.md)
- [M2-T2 (#156) Multi-file and ordered migration-chain CLI audit](../decisions/2026-12-05-m2-t2-cli-multifile-and-migration-chain.md)
- [M2-T3 (#157) Lightweight verification evidence policy](../decisions/2026-12-05-m2-t3-verification-evidence-hygiene.md)
- [M2-T4 (#158) Architecture convergence and PG enrichment pipeline](../decisions/2026-12-05-m2-t4-architecture-convergence-and-pg-pipeline.md)
