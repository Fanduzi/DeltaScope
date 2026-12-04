# Decision: Structured inline SQL suppression (-- deltascope:ignore) with explicit report visibility

Date: 2026-12-05
Status: Accepted
Related milestone/version: M2 suppression & multi-file, M2-T1 (#155)
Related commits: M2-T1 changes on `milestone/m2-suppression-multifile`
Related tests: `internal/domain/policy/policy_test.go`, `internal/infrastructure/config/viper/loader_test.go`, `internal/application/configlint/lint_test.go`, `internal/application/configstatus/status_test.go`, `internal/domain/report/result_test.go`, `internal/application/audit/inline_suppression_test.go`, `internal/application/audit/inline_suppression_postgresql_tag_test.go`, `internal/infrastructure/output/markdown/inline_suppression_test.go`, `internal/infrastructure/output/githubsummary/inline_suppression_test.go`, `internal/infrastructure/output/sarif/inline_suppression_test.go`, `internal/infrastructure/output/githubactions/inline_suppression_test.go`, `internal/infrastructure/output/gitlabcodequality/inline_suppression_test.go`, `pkg/deltascope/audit_inline_suppression_test.go`, `internal/interfaces/cli/inline_suppression_test.go`, `internal/interfaces/http/audit_inline_suppression_test.go`, `internal/interfaces/mcp/audit_inline_suppression_test.go`
Related docs: [CONTEXT.md](../../CONTEXT.md), [Configuration reference](../reference/config.md), [Configuration reference (zh-CN)](../reference/config.zh-CN.md), [CLI reference](../reference/cli.md), [CLI reference (zh-CN)](../reference/cli.zh-CN.md)

## Context

Teams adopting DeltaScope in CI occasionally need a statement-scoped exception for a specific SQL migration (for example, a legacy table missing a comment or an intentionally bounded `UPDATE ... LIMIT` statement) without disabling the rule globally across the entire repository. Without a first-class, auditable inline escape hatch, teams either weaken global policy rules or bypass CI checks altogether.

At the same time, inline SQL comments must not become a silent security bypass: wildcards, undocumented suppressions, bypassing `blocker` rules without explicit policy opt-in, or hiding `EvidenceGaps`, parser errors, `Unsupported` boundaries, `audit.resource_limit`, or `GlobalFindings` would erode DeltaScope's fail-closed guarantees.

## Decision

1. **Policy Configuration (`internal/domain/policy`, `internal/infrastructure/config/viper`, `internal/application/configlint`, `internal/application/configstatus`, `internal/interfaces/cli`)**:
   - Add `InlineSuppressionPolicy{Enabled bool, AllowBlocker bool}` to `policy.Policy` as `InlineSuppression` (`inline_suppression`).
   - Ship `InlineSuppressionPolicy{Enabled: true, AllowBlocker: false}` in `policy.Default()`, inherited by all three built-in presets (`safety`, `standard`, `strict`). Warning and notice inline suppressions work out of the box, while `blocker` findings cannot be suppressed inline unless policy explicitly opts in via `inline_suppression.allow_blocker: true`.
   - Accept optional top-level `inline_suppression:` in YAML config files using strict `go.yaml.in/yaml/v3` `KnownFields(true)` decoding with `*bool` pointer fields so omitting one subfield preserves its default and unknown nested keys, uppercase keys, or invalid types fail closed. Keep `viperconfig`, `configlint`, and `configstatus` in lockstep with zero false replacement warnings.
   - Surface effective `inline_suppression:` settings in `deltascope config init` (with or without `--preset`) and `deltascope config show-default`.

2. **Strict Directive Parsing and Statement Binding (`internal/application/audit/inline_suppression.go`)**:
   - Recognize `--` single-line comments in the leading comment block before a top-level SQL statement inside its `statementChunk` (only before the first non-comment SQL token; regular `--`/`#`/`/* ... */` comments and blank lines interleaved before the statement do not break attachment). Follow dialect comment syntax (`--` requires following whitespace in MySQL/TiDB; PostgreSQL permits `--` with or without whitespace). Never scan comments inside string literals, quoted identifiers, block comments, executable `/*! ... */` / `/*T! ... */` feature comments, a statement body, or a stored routine/trigger/event `BEGIN ... END` body.
   - Enforce canonical syntax (case-insensitive `deltascope:ignore` keyword; case-sensitive rule IDs and `reason=`):
     `-- deltascope:ignore <rule_id>[, <rule_id>...] reason="<non-empty explanation>"`
   - Require one or more explicit rule IDs (comma- or space-separated), reject wildcards (`*`, `all`, `ddl.*`, etc.), require single-line double-quoted `reason="..."` (rejecting embedded CR/LF/NUL) supporting `\"` and `\\` unescaping, non-empty after whitespace trimming, bounded to at most 200 Unicode runes, and reject trailing unparsed tokens after the closing quote (`status: "invalid_syntax"`).
   - Accumulate multiple `-- deltascope:ignore` lines before one statement with deterministic first-wins handling when a rule ID is repeated on the same statement.
   - Validate each parsed rule ID against `catalog.Lookup(ruleID)` (`status: "unknown_rule"` on misses) for both attached and orphaned directives.

3. **Fail-Closed Application and Explicit Report Visibility (`internal/domain/report`, `internal/application/audit`, `pkg/deltascope`, `internal/infrastructure/output`, CLI/HTTP/MCP)**:
   - Apply inline suppressions after `EvaluateStatements` produces statement findings and BEFORE final `report.Aggregate`, so `Summary`, `Verdict`, and `Explanation` reflect post-suppression active findings while `Summary.Suppressed` tallies all `StatementResult.SuppressedFindings`.
   - Restrict inline suppression strictly to statement-level `Findings` of the attached statement. Never suppress `EvidenceGaps`, `Unsupported`, `Diagnostics`, parser errors, `audit.resource_limit`, or `GlobalFindings`. Because `EvidenceGaps` carry warning-equivalent weight, suppressing all warnings on one statement still leaves `Verdict: "review"` and trips `--fail-on warning` when another statement has `EvidenceGaps`.
   - Record every non-applied directive in parsable chunks (including comment-only chunks) explicitly as `RejectedSuppression` using bounded fixed messages only (never echoing raw SQL, credentials, or arbitrary unvalidated comment text). Chunks that fail SQL parsing emit `parser_error` diagnostics instead of `RejectedSuppression`. Rejected directives are informational visibility records: by themselves they never alter `Verdict`, `fail_on_triggered`, or process exit codes:
     - `invalid_syntax`: malformed directive, wildcard, missing/empty/over-length/control-char reason, or trailing tokens (`rule_id` omitted).
     - `unknown_rule`: rule ID absent from the Rule Catalog (checked before `disabled` and `orphaned` for both attached and comment-only chunks; `rule_id` included).
     - `disabled`: valid catalog rule directive encountered when `inline_suppression.enabled: false` (applies to both attached and comment-only chunks; `rule_id` included).
     - `blocker_disallowed`: valid directive matched a finding with `Level == rule.LevelBlocker` when `inline_suppression.allow_blocker: false` (finding stays active and `Verdict` stays `reject`; `rule_id` included).
     - `orphaned`: syntactically valid catalog rule directive under `enabled: true` in a comment-only chunk (such as at EOF or before an empty `;`) with no following SQL statement, recorded on top-level `Result.RejectedSuppressions` (`rule_id` included).
   - Record each applied suppression on `StatementResult.SuppressedFindings` with `RuleID`, `Level`, `Message`, validated `Reason`, and 1-based directive `Line`.
   - Expose all new fields with `omitempty` on `report.Result` and `pkg/deltascope.Result` (mirrored through CLI JSON, HTTP `POST /v1/audit`, and MCP `audit_sql` `structuredContent` plus compact text), so SQL without `-- deltascope:ignore` produces 100% byte-identical output across CLI (all 6 formats), HTTP `POST /v1/audit`, Go SDK, and MCP `audit_sql`.
   - Render explicit suppression visibility in Markdown (`- Suppressed: <N>`, `### Suppressed Findings`, `### Rejected Inline Suppressions`, `## Rejected Inline Suppressions`), GitHub Summary (`| Suppressed | <N> |`, bounded `## Suppressed Findings` without raw SQL, `Rejected inline suppressions: <N>`), and SARIF 2.1.0 (`suppressions: [{"kind": "inSource", "justification": reason}]` pointing at the 1-based directive line with registered `tool.driver.rules` descriptors), while GitHub Actions and GitLab Code Quality emit active findings only. Markdown and GitHub Summary also normalize any CR/LF characters in `SuppressedFinding.Reason` to single spaces.

## Rationale

- Keeping `allow_blocker: false` by default prevents a developer comment from silently bypassing critical safety guards (`dml.where.require`, `ddl.table.drop.forbid`, etc.) unless the repository owner explicitly authorizes blocker suppression in policy YAML.
- Applying suppressions before `report.Aggregate` guarantees every consumer (CLI exit codes via `--fail-on`, Verdict, Explanations, SDK, HTTP, MCP, and renderers) sees a single consistent post-suppression state without duplicating suppression logic per transport.
- Using 1-based directive line numbers on both `SuppressedFinding.Line` and `RejectedSuppression.Line` yields identical, dialect-independent locations across MySQL, TiDB, and PostgreSQL and pinpoints the exact authorizing comment when multiple directive lines precede one statement.
- Using fixed bounded rejection messages preserves DeltaScope's no-leak privacy boundary even when malformed comments appear alongside sensitive SQL (`CREATE SERVER`, `CREATE SPATIAL REFERENCE SYSTEM`).

## Public Contract

- YAML policy config: optional top-level `inline_suppression:` with optional `enabled: bool` (default `true`) and `allow_blocker: bool` (default `false`); strict `KnownFields(true)` decoding rejects unknown nested keys, uppercase keys, and invalid types; `config lint` emits zero replacement warnings for `inline_suppression:`.
- SQL directive syntax: leading `-- deltascope:ignore <rule_id>[, <rule_id>...] reason="<non-empty explanation>"` (case-insensitive keyword, max 200 Unicode runes, `\"` and `\\` unescaping, no wildcards).
- Report / Go SDK (`internal/domain/report`, `pkg/deltascope`), CLI JSON, HTTP `POST /v1/audit`, MCP `audit_sql`:
  - `summary.suppressed` (`omitempty`)
  - `statements[].suppressed_findings[]`: `{rule_id, level, message, reason, line?}` (`omitempty`)
  - `statements[].rejected_suppressions[]` and top-level `rejected_suppressions[]`: `{rule_id?, status, message, line?}` (`omitempty`)
  - `verdict` and `--fail-on` evaluate strictly against remaining active findings and `evidence_gaps`.
- Output renderers:
  - Markdown: `- Suppressed: <N>` when > 0, per-statement `### Suppressed Findings`, per-statement `### Rejected Inline Suppressions`, top-level `## Rejected Inline Suppressions`.
  - GitHub Summary: `| Suppressed | <N> |` and bounded `## Suppressed Findings` (no raw SQL) when `summary.suppressed > 0`, plus `Rejected inline suppressions: <N>` when rejected directives exist.
  - SARIF 2.1.0: emits suppressed findings with `suppressions: [{"kind": "inSource", "justification": "<reason>"}]` and registers their rule descriptors in `runs[0].tool.driver.rules`.
  - GitHub Actions and GitLab Code Quality: active findings only.
  - Byte-identical output across CLI (all 6 formats), HTTP `POST /v1/audit`, Go SDK, and MCP `audit_sql` when input SQL contains no `-- deltascope:ignore` directives.

## Deferred / Out Of Scope

- File-level or multi-statement range suppressions (`ignore-file` / `ignore-start` / `ignore-end`).
- Suppressing `GlobalFindings`, `EvidenceGaps`, `Unsupported`, parser errors, or `audit.resource_limit`.
- Block-comment (`/* deltascope:ignore ... */`) or hash-comment (`# deltascope:ignore ...`) directive syntax.
- Expiring suppressions (date-based TTLs) or mandatory ticket-ID regex enforcement.

## Verification Evidence

- Policy and config unit tests cover `policy.Default()`, `safety`/`standard`/`strict` presets, strict `yaml/v3` `inline_suppression:` partial subfields and unknown-key/type rejection across `viperconfig`, `configlint`, and `configstatus`.
- Audit unit and integration tests cover canonical syntax, wildcards, escaping, 200/201-rune Unicode bounds, trailing tokens, unknown rules, duplicate first-wins, interleaved regular comments, string-literal/quoted-identifier/block-comment/body immunity, warning/notice suppression, default blocker refusal, `allow_blocker: true` opt-in, `enabled: false` refusal, policy level downgrade, orphaned EOF and semicolon-detached directives, and non-suppressibility of `EvidenceGaps`, `GlobalFindings`, parser errors, `Unsupported`, `audit.resource_limit`, and sensitive-SQL privacy across MySQL, TiDB, and PostgreSQL (`-tags postgresql`).
- SQL corpus fixtures in `testdata/sql-corpus/{mysql,tidb,postgresql}/ddl/findings/inline_suppression.{sql,expected.yaml}` verify cross-dialect warning suppression alongside default blocker refusal.
- Renderer and surface tests verify Markdown, GitHub Summary, SARIF 2.1.0, GitHub Actions, GitLab Code Quality, Go SDK, CLI (`--format`, `--fail-on`, `config lint --strict`, `config status`), HTTP `POST /v1/audit`, and MCP `audit_sql` parity plus byte-identical output when no directives are present.
- Gates executed: `make test`, `make pg-unit-test-gates`, `make sql-corpus-gates`, `make ddl-inventory-gate`, `make ddl-coverage-catalog-test`, `make docs-example-gates`, `make release-surface-gates`, `golangci-lint run` (default and `--build-tags=postgresql`), `gofmt -l`, and `git diff --check`.

## Consequences

- `CONTEXT.md` now distinguishes rule-level **Suppression** (`fk_forbid`) from statement-level **Inline Suppression** (`-- deltascope:ignore`).
- Future config schema changes must keep `viperconfig`, `configlint`, and `configstatus` aligned on top-level `inline_suppression:` alongside `preset:`, `overrides:`, and `rules:`.
- Future multi-file auditing (M2-T2+) can aggregate per-file `SuppressedFindings`, `RejectedSuppressions`, and `Summary.Suppressed` directly from the stable `report.Result` contract.

## Links

- Issue: [#155](https://github.com/Fanduzi/DeltaScope/issues/155)
- Glossary: [CONTEXT.md](../../CONTEXT.md)
- Tests: `internal/application/audit/inline_suppression_test.go`, `internal/application/audit/inline_suppression_postgresql_tag_test.go`, `internal/interfaces/cli/inline_suppression_test.go`, `internal/interfaces/http/audit_inline_suppression_test.go`, `internal/interfaces/mcp/audit_inline_suppression_test.go`, `pkg/deltascope/audit_inline_suppression_test.go`
- Corpus: `testdata/sql-corpus/mysql/ddl/findings/inline_suppression.sql`, `testdata/sql-corpus/tidb/ddl/findings/inline_suppression.sql`, `testdata/sql-corpus/postgresql/ddl/findings/inline_suppression.sql`
- Docs: [config.md](../reference/config.md), [config.zh-CN.md](../reference/config.zh-CN.md), [cli.md](../reference/cli.md), [cli.zh-CN.md](../reference/cli.zh-CN.md)
