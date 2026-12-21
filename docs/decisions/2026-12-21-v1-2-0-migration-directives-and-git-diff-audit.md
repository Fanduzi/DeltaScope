# Decision: Line-Preserving Goose/dbmate Migration Framing, Numeric File Sorting, and Git-Diff Incremental Audit (v1.2.0)

- **Date:** 2026-12-21
- **Status:** Accepted
- **Milestone:** v1.2.0
- **Related Decisions:**
  - [2026-12-05-m2-t1-inline-sql-suppression.md](2026-12-05-m2-t1-inline-sql-suppression.md)
  - [2026-12-05-m2-t2-cli-multifile-and-migration-chain.md](2026-12-05-m2-t2-cli-multifile-and-migration-chain.md)
  - [2026-12-05-v1-engine-dogfooding-fixes.md](2026-12-05-v1-engine-dogfooding-fixes.md)

## Context

Real-world adoption of DeltaScope across Go and polyglot repositories using single-file up/down migration runners (primarily `pressly/goose` and `amacneil/dbmate`) exposed three recurring workflow friction points:

1. **Wrapper script friction and physical line-number drift on single-file Up/Down migrations:**
   Goose (`-- +goose Up` / `-- +goose Down`, `-- +goose StatementBegin` / `-- +goose StatementEnd`) and dbmate (`-- migrate:up` / `-- migrate:down`) store forward and rollback SQL in the same `.sql` file. Auditing raw files directly evaluates rollback `DROP TABLE` / `DROP COLUMN` statements in the `Down` section as false-positive `blocker` findings and splits compound routine/trigger bodies inside `StatementBegin..StatementEnd` on inner `;` when MySQL `DELIMITER` wrappers are absent. External awk/shell extraction scripts (such as `ControlHub/scripts/extract-goose-up.sh`) strip directives and prelude lines before calling DeltaScope, shifting physical 1-based line numbers on 100% of statements (measured across all 61 real Goose migrations / 207 statements / 1,674 strict findings in `ControlHub`, with up to 17 lines of drift) and misplacing GitHub Actions annotations, SARIF locations, GitLab Code Quality entries, and `-- deltascope:ignore` line attributions. In addition, unmasked file-header comments before `-- +goose Up` cause parsers whose statement text spans leading trivia (such as TiDB/MySQL) to anchor statement start lines at line 1 instead of the first `Up` statement.

2. **Mixed-width numeric version prefixes under directory/glob discovery:**
   `M2-T2` (`--dir` / `--glob`) sorts discovered paths strictly by ASCII lexical order on slash-normalized paths. Repositories whose migration numbering widened from 4 digits (`0001_initial_schema.sql`..`0008_...`) to 5 digits (`00009_...`..`00061_...`) sort `00009_`..`00019_` ahead of `0001_initial_schema.sql` and `0006_` after `00061_` under pure ASCII comparison. Under `--order ordered`, out-of-order replay corrupts `Prospective Schema State`, producing false `ddl.table.exists.create.forbid` blockers on `0001_initial_schema.sql` and masking downstream `ALTER TABLE` nullability transitions.

3. **PR incremental CI auditing without losing historical schema context:**
   In pull-request CI pipelines without live database connectivity, teams want to fail only on newly added or modified migration files (`git diff origin/main...HEAD`) while still replaying earlier committed migrations so `Prospective Schema State` resolves existing tables, columns, indexes, and constraints created in prior epochs—without re-triggering historical findings, historical cross-file `GlobalRule` warnings (e.g., `ddl.alter.merge.mysql.require` across old migrations), or failing exit codes when a PR modifies zero `.sql` files.

## Decision

### 1. Application-Layer Line-Preserving Migration Directive Projection (`MigrationFormat`)

Superseding the `v1.0.0` deferred note on Goose single-file splitting—while keeping all four dialect parser adapters (`tidb`, `postgresql`, `clickhouse`) untouched—DeltaScope performs lexically aware, newline-preserving migration projection at the application layer (`internal/application/audit/migration_format.go`) prior to statement boundary splitting:

- **Closed `MigrationFormat` Vocabulary:**
  - `auto` (effective default when omitted/empty): inspects top-level comment lines outside literals, quoted identifiers, block comments, and PostgreSQL dollar-quoted bodies. Files with zero migration directives take a zero-copy fast path (`none`) with byte-identical behavior. Files containing top-level `-- +goose` directives select `goose`; files containing top-level `-- migrate:<token>` directives select `dbmate`. Mixing `goose` and `dbmate` directives in one input fails closed with `ErrMalformedMigrationDirective`.
  - `none`: disables directive interpretation completely; treats all `-- +goose` and `-- migrate:...` lines as ordinary SQL comments.
  - `goose`: requires valid Goose framing (at least one top-level `-- +goose Up`); rejects missing `Up` or foreign `dbmate` directives with `ErrMalformedMigrationDirective`.
  - `dbmate`: requires valid dbmate framing (at least one top-level `-- migrate:up`); rejects missing `migrate:up` or foreign `goose` directives with `ErrMalformedMigrationDirective`.
  - Any other non-empty `MigrationFormat` value fails closed ahead of policy loading, parsing, and metadata provider reads with `ErrInvalidMigrationFormat`.

- **Lexical Safety Across All Four Dialects (`mysql`, `tidb`, `postgresql`, `clickhouse`):**
  - Directive detection runs strictly on lines that begin in top-level normal lexical state (`lexNormal`). Text inside single-quoted literals (honoring backslash escapes on MySQL/TiDB/ClickHouse and PostgreSQL `E'...'` escape strings), double-quoted strings/identifiers, backtick-quoted identifiers (non-PostgreSQL), `/* ... */` block comments (including nested `/* /* ... */ */` on PostgreSQL), and PostgreSQL `$tag$...$tag$` dollar-quoted bodies is never interpreted as a migration directive.
  - For dbmate auto-detection, `-- migrate:` is recognized as a directive candidate only when `migrate:` is at end-of-line or immediately followed by an ASCII directive word byte (`[A-Za-z0-9_]`, e.g., `migrate:up`, `migrate:down`, or misspelled `migrate:dwon`), preventing prose comments such as `-- migrate: move legacy rows` from triggering false framing errors under `auto`.

- **Newline-Preserving Space Masking (Prelude, Directives, and `Down`):**
  - Masked lines replace every non-`\r`/`\n` byte in `[line.start, line.contentEnd)` with ASCII `' '` (`0x20`) while preserving every `\r` and `\n` at its exact byte index. Consequently, `len(projectedSQL) == len(normalizedSQL)` (after single leading UTF-8 BOM normalization) and every surviving statement, `Inline Suppression` directive, diagnostic, and finding retains its exact 1-based physical line and column in the original file.
  - **Prelude Masking (Before `Up`):** Every line preceding `-- +goose Up` or `-- migrate:up` is checked for executable SQL tokens (including MySQL/TiDB `/*! ... */` and `/*T! ... */` executable comments). Any executable SQL before `Up` fails closed with `ErrMalformedMigrationDirective`. Verified comment-only prelude lines (and prelude-allowed directives such as `-- +goose NO TRANSACTION` and `-- +goose ENVSUB ON|OFF`) are masked to spaces so file-header comments never shift statement start lines to line 1 and prelude `-- deltascope:ignore` comments outside `Up` never attach or leak as orphaned rejections.
  - **Directive & `Down` Masking:** Recognized directive lines (`-- +goose Up`, `-- +goose Down`, `-- +goose StatementBegin`, `-- +goose StatementEnd`, `-- +goose NO TRANSACTION`, `-- +goose ENVSUB ON|OFF`, `-- migrate:up [transaction:true|false]`, `-- migrate:down [transaction:true|false]`) and the entire `Down` section are masked to spaces. Top-level directives inside `Down` are still syntactically validated (rejecting duplicate `Up`, duplicate `Down`, unrecognized directives such as `-- +goose Dwon`, or unbalanced `StatementBegin..StatementEnd` blocks in `Down`).
  - **Bounded Non-Leaking Errors:** All `ErrMalformedMigrationDirective` errors report only 1-based line numbers (and file paths when attributed) plus fixed-vocabulary reason strings; raw SQL text, directive option payloads, and secrets are never echoed.

- **Native `StatementBegin..StatementEnd` Span Framing and `Inline Suppression` Compatibility:**
  - `projectMigrationSource` records sorted `[Start, End)` byte spans for top-level `StatementBegin..StatementEnd` blocks inside `Up` (rejecting `StatementBegin`/`StatementEnd` before `Up`, nested `StatementBegin`, unmatched `StatementEnd`, and unclosed `StatementBegin` before `Down` or EOF—including when an unclosed quote or block comment swallows `StatementEnd`).
  - `splitSQLStatementsWithSpans` flushes any preceding non-comment SQL chunk at `span.Start` (while keeping leading whitespace and `-- deltascope:ignore` comments immediately before `StatementBegin` attached to the block), suppresses outer `;` splitting inside `[span.Start, span.End)`, and flushes the chunk cleanly at `span.End` whether or not the enclosed statement ends with `;` or `DELIMITER`.
  - `-- deltascope:ignore` directives placed either immediately before `-- +goose StatementBegin` or as leading comments inside `StatementBegin` bind to the enclosed `Up` statement at their exact 1-based physical line numbers. Any `-- deltascope:ignore` inside Prelude or `Down` is masked with its section and emits zero false `orphaned` rejections.

- **Valid No-Op `Up` Migrations vs. Blank Inputs, and Strict `ENVSUB` No-Leak:**
  - Truly empty or whitespace-only raw inputs continue to fail closed with `ErrEmptySQL`.
  - Structurally valid `goose` or `dbmate` inputs whose `Up` section contains zero executable SQL statements (empty or closed comments only) produce 0 statements (`Verdict: "pass"`, `Coverage.Status: "complete"`, `Summary.Statements: 0`) without returning `ErrEmptySQL`, while still surfacing any orphaned `-- deltascope:ignore` inside `Up` on `Result.RejectedSuppressions` and still enforcing `PostgreSQLCapabilityBoundaryError` on builds without `-tags postgresql`. Unclosed `/*` block comments inside `Up` continue to reach the dialect parser and emit bounded `parser_error` diagnostics.
  - `-- +goose ENVSUB ON` and `-- +goose ENVSUB OFF` mask only the directive line and **never** read `os.Getenv` or `os.Environ`, preserving DeltaScope's strict zero-environment-leak boundary.

### 2. Migration File Expansion Ordering (`--sort lexical|numeric`)

- CLI `audit` adds `--sort lexical|numeric` (default `lexical` to preserve exact M2-T2 backward compatibility):
  - Explicit `--file` arguments always retain caller-specified order.
  - `--dir` and `--glob` expansions sort discovered paths using the selected mode:
    - `lexical`: existing slash-normalized ASCII byte comparison (`filepath.ToSlash`).
    - `numeric`: when two paths reside in the same cleaned parent directory and both filenames begin with an unsigned decimal integer prefix terminated by `_` or `.` (`^([0-9]+)[_.]`), compares the parsed `uint64` prefixes numerically; ties, overflowing prefixes, non-numeric filenames, and paths in different parent directories fall back deterministically to slash-normalized lexical order.

### 3. Git-Diff Incremental Selection and Ordered Baseline Replay (`--git-diff <range>`)

- CLI `audit` adds `--git-diff <range>` (mutually exclusive with `--sql` and `stdin`):
  - Resolves the repository worktree root via `git rev-parse --show-toplevel` and changed files via `git diff --name-only --diff-filter=ACMR -z <range> --` using explicit `exec.CommandContext` argument vectors (rejecting empty or `-`-prefixed ranges before invocation; never invoking a shell). Git failures (not a repo, invalid revision range, missing `git` binary) fail closed as CLI user/input errors (exit `2`) with bounded messages.
  - **Selector Intersection:** When combined with `--dir`, `--glob`, or `--file`, resolves the full candidate chain using the active `--sort` order and intersects it with the changed `.sql` file set from `--git-diff`. When no file selector is supplied, defaults to discovering `*.sql` files under the repository worktree root (excluding `.git/`) ordered by `--sort`.
  - **Zero Changed SQL Files:** When `--git-diff` resolves validly against Git and zero `.sql` files intersect the target set, DeltaScope emits a valid 0-statement `pass` report (`Verdict: "pass"`, `Coverage.Status: "complete"`, `Summary.Statements: 0`, `Files: []`) in the requested `--format` and exits `0` so non-SQL pull requests pass CI cleanly.
  - **Ordered Baseline Replay (`SourceFile.BaselineOnly`):**
    - Under `--order independent` (default), audits only the intersected changed target files.
    - Under `--order ordered`, unchanged predecessor files in the resolved candidate chain that precede the last changed target file are marked `BaselineOnly: true` and parsed/extracted/enriched ahead of target files so MySQL/TiDB `batchState` and PostgreSQL `pgProspectiveState` build accurate `Prospective Schema State` (shared within the 1,024-statement ordered admission budget).
    - Single-statement rules, batch-wide `GlobalRule` checks (such as `ddl.alter.merge.mysql.require` and PostgreSQL `NOT VALID` → `VALIDATE CONSTRAINT` pairing), `Inline Suppression` accounting, `Audit Evidence Gap` reporting, `Unsupported` entries, `Result.Statements`, `Result.Files`, and `Result.Summary` evaluate and report **only** non-baseline target files. A parser failure in an earlier baseline file still contaminates downstream `Prospective Schema State` at its exact batch cutoff so target files never fabricate schema proof from broken history.

## Public Contract

- **Application & Go SDK (`internal/application/audit`, `pkg/deltascope`):**
  - `MigrationFormat` (`auto`, `none`, `goose`, `dbmate`), `ParseMigrationFormat`, `ErrInvalidMigrationFormat`, `ErrMalformedMigrationDirective`.
  - `Request.MigrationFormat` / `deltascope.AuditRequest.MigrationFormat` (optional; empty defaults to `auto`).
  - `ParseWithMigrationFormat` and `ParseFilesWithMigrationFormat` (`Parse` and `ParseFiles` default to `auto`).
  - `SourceFile.BaselineOnly` (Task 3) for ordered prospective replay without baseline finding emission.
- **CLI (`deltascope audit`):**
  - `--migration-format auto|none|goose|dbmate` (default `auto`).
  - `--sort lexical|numeric` (default `lexical`; requires file-selector or `--git-diff` mode when explicitly set to non-default or validated across audit flags).
  - `--git-diff <range>` (audit-only; incompatible with `--sql` and `stdin`).
  - Exit codes remain strictly `0` (pass / below Fail Threshold / zero changed files under `--git-diff`), `1` (Fail Threshold triggered), `2` (input, invalid flag, malformed migration directive, git range error, parser error, or unsupported statement), and `3` (runtime / database metadata failure).
- **HTTP (`POST /v1/audit`) & MCP (`deltascope_audit_sql`):**
  - Optional `"migration_format": "auto" | "none" | "goose" | "dbmate"` field (default `"auto"`). Invalid format or malformed directives return HTTP `400 Bad Request` / MCP user-input error with bounded non-leaking messages.
- **GitHub Action (`action.yml`):**
  - Optional inputs `migration-format` (default `auto`), `sort` (default `lexical`), and `git-diff`.
- **Report Schema Stability:**
  - `Verdict`, `Finding Level` (`blocker`/`warning`/`notice`), `Coverage`, `RuleSummary`, SARIF, GitHub Actions, GitLab Code Quality, JSON, and Markdown schemas remain 100% backward-compatible under SemVer `v1.x`.

## Milestone Phasing

1. **Task 1 (Application Framing):** `migration_format.go`, `statement_boundary.go` span framing, `parse.go`/`service.go` integration, `internal/application/audit/README.md`, and four-dialect unit tests (including `-tags postgresql`).
2. **Task 2 (Transport & SDK Surfaces):** Wire `MigrationFormat` through `auditmeta.Prepare`, `pkg/deltascope`, CLI `--migration-format`, HTTP `POST /v1/audit`, and MCP `deltascope_audit_sql`.
3. **Task 3 (CLI Sorting & Incremental Git-Diff):** Implement `--sort lexical|numeric`, `--git-diff <range>`, and `SourceFile.BaselineOnly` ordered replay with real temporary Git repository integration tests.
4. **Task 4 (CI Action, Docs & All-Dialect Verification):** Update `action.yml`, `README.md`, `README_ZH.md`, `docs/reference/cli*.md`, and run full contract plus four-dialect Docker E2E gates (`make test-e2e-all`).

## Deferred / Out Of Scope

- Executing `Down` rollback migrations or verifying Up/Down semantic reversibility (planned separately for a future reversibility rule family).
- Expanding environment variables under `-- +goose ENVSUB ON` (intentionally forbidden to uphold zero-secret/env leakage).
- Go-code migrations (`.go` Goose migrations) and non-SQL external migration DSLs (Liquibase XML/YAML, Alembic Python, Prisma schema DSL).
- Exposing local filesystem or Git worktree operations (`--sort`, `--git-diff`) over HTTP or MCP network transports.

## Verification Evidence

- Pre-implementation prototype validated against all 61 real `ControlHub` Goose migrations (207 `Up` statements, 71 `StatementBegin..StatementEnd` blocks, 1,674 strict findings: 100% AST/finding parity against extracted `Up` SQL, 100% 1-based physical line accuracy, zero `Down` leaks) and 12 adversarial state-machine cases, plus ordered replay proving `--sort numeric` eliminates mixed-width `0001_` vs `00009_` false positives and reduces standalone `EvidenceGaps` across the 61-file chain from 774 to 466 offline.
- Automated unit, corpus, PostgreSQL-tagged (`make pg-unit-test-gates`), hygiene (`make verification-hygiene-gate`), and decision-record (`make decision-record-gate`) suites across Tasks 1–4.
