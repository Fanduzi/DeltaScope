# Decision Record for v1.0.1 quality hardening

Date: 2026-12-08

Status: Accepted

Related issues: [#162](https://github.com/Fanduzi/DeltaScope/issues/162), [#163](https://github.com/Fanduzi/DeltaScope/issues/163), [#164](https://github.com/Fanduzi/DeltaScope/issues/164), [#165](https://github.com/Fanduzi/DeltaScope/issues/165)

## Context

Adapter method sets could hide MySQL privilege and SRS evidence. SDK callers
could construct `ImpactEstimate` but could not populate its enum fields using
the exported constants. Catalog discovery also disagreed with registered rule
behavior, and the audit path had snapshot and SQL parsing boundary defects.

Repository surfaces had separate drift. Three tracked files lived inside
ignored directories, raw probe logs and scripts accumulated under
`docs/work-plans/`, several fast non-Docker checks ran only on release or by
hand, and `verify_release_consistency.py` skipped release-surface semantics
for versions without a `RELEASE_FACTS` entry, including `v1.0.0`.

## Decision and rationale

- Preserve the SRS dependency reader when the underlying provider implements
  it. Its presence selects the ordered SRS path, which requires a fresh
  dependency read. A provider with only object lookup uses the existing
  per-request cache. Forward the privilege loader through the existing
  opt-in privilege audit path.
- Alias the three SDK impact types to the types used by `ImpactEstimate` so
  callers can assign the exported constants directly. Copy partition
  placement maps at the SDK boundary and allocate a fresh inbound FK slice
  when publishing a batch transition. The copies protect the facts observed
  by callers and earlier statements.
- Derive `MetadataAware`, its notes, and explanation text from the same
  classification. Check the enabled shipped registry for evidence-reporting
  rules. Treat declaration-only checks as offline-safe when their shared rule
  type implements `EvidenceGaps`. Use the MySQL, TiDB, and PostgreSQL prefixes
  consistently for rule discovery and dialect mismatch reporting.
- Parse the complete PostgreSQL planner query and require one plain
  `EXPLAIN` over an `UPDATE` or `DELETE`. Use the existing tagged parser and
  share query access fact types across builds. The two MySQL-family TiDB
  recognizers decline input when the tokenizer reports an unclosed comment.
- Serve PostgreSQL effect-identity reads through one `sqlQuerier` catalog for
  both the pinned connection and its REPEATABLE READ transaction, and resolve
  candidates through one shared path. The dedicated `COUNT(1)` aggregate
  lookup stays inside the atomic snapshot because that query reads
  `current_schemas` and must match the transaction that gates the result.
- Keep raw-config validation in `internal/domain/policy` so `config lint`,
  `config status`, and the viper loader share overlap, param-type, and clone
  behavior. Logger file outputs expose an explicit close hook, and PostgreSQL
  `default_toast_compression` / `wal_compression` observations use dedicated
  non-serialized instance-fact fields instead of MySQL `InnoDB*` slots.
- Remove the tracked tarball and skill copies that sat inside `/artifacts/`
  and `.claude/`. The canonical `skills/` copies stay intact. Remove raw probe
  logs and their generating scripts from `docs/work-plans/`; the Markdown
  contracts and the four `roles.json` fixtures used by the `t07`–`t10`
  contract scripts remain.
- Run the fast non-Docker contract checks in a dedicated `contracts` CI job on
  every pull request and `main` push. Keep `unit` and `postgresql-unit`
  separate so Docker metadata E2E cannot enter the unit surface.
- Run version-agnostic release-surface checks for every version before the
  per-version `RELEASE_FACTS` checks: both release-notes files must exist, be
  non-empty, and name the version; `CHANGELOG.md` must contain the version
  heading; and `docs/releases/README.md` must link that version to its release
  notes.

## Public contract

SDK planner implementations can use `ImpactRiskHigh`,
`ImpactConfidenceHigh`, and `ImpactSourcePlan` in an `ImpactEstimate` literal.
The serialized impact values retain their existing spellings. Rule discovery
reports `ddl.mysql.*` under MySQL, and metadata notes identify the advertised
fact categories. Malformed planner input leaves the audit on the existing
non-planner estimate path. The new PostgreSQL instance-fact fields stay out of
SDK JSON, so the serialized facts shape is unchanged. `logger.NewLoggerWithCloser`
is an internal package API; `NewLogger` keeps its signature.

Every pull request and `main` push runs the MCP launcher tests, the
verification-evidence hygiene gate, the public-docs example check, the GitHub
Action and installer tests, and the docs-example, release-asset,
release-workflow-hygiene, and release-consistency checker tests. All nine are
unguarded, non-Docker checks.

A release candidate must provide `docs/releases/release-notes-<version>.md`
and `.zh-CN.md`, a matching `CHANGELOG.md` heading, and an index link to the
English notes. `RELEASE_FACTS` remains the additive layer for per-version
census, corpus, rule-count, and catalog claims; its absence no longer disables
the universal release-surface checks.

## Transport and installer boundaries

- For HTTP Audit with `connection_id`, the registry selects the protocol and
  supplies the default expected dialect. An explicit `dialect` takes precedence
  for validation. `auditmeta.Prepare` requires the detected dialect to match
  before the audit can run. An unknown request dialect returns `400 bad_request`
  before opening a connection. A live mismatch returns `400 dialect_mismatch`.
  This preserves operator control of credentials, TLS, and the protocol while
  letting callers require a specific server product. [HTTP API](../reference/http-api.md)
- Validate and load server policy before opening a metadata connection. Carry
  the loaded policy in the request context, scoped to the original config path
  and preset. The audit hook can delegate through the public SDK using its
  existing signature. Edits to the file take effect on the next request.
- MCP keeps its structured error codes and partial audit results. Both error
  message fields use bounded text for metadata, config, validation, parser,
  and unsupported errors. Schema hints name the relevant setting without
  relaying driver messages or local config paths. [MCP guide](../recipe/use-deltascope-mcp.md)
- GitHub Actions annotations escape message data and property delimiters, so
  newlines and special characters stay within their annotation.
- `install.sh` and the composite action verify the archive's SHA-256 before
  extraction. Platform manifests take precedence because release jobs replace
  native archives and the generic manifest may cover only Linux amd64.
  If the platform manifest is unavailable, use the release-wide manifest.
  The selected manifest must contain exactly one valid digest for the exact
  archive filename. Missing manifests, invalid entries, and digest mismatches
  stop installation. [Release asset naming](../releases/README.md)

## Deferred scope

SRS dependency reads remain an internal capability. Parser comment handling
in this change covers resource-group and tablespace recognition. Release
packaging and live database verification belong to the release workflow.
Docker-backed metadata E2E stays out of pull-request CI. Historical probe
logs and scripts remain recoverable from Git history and their Markdown
summaries. Per-version census and rule claims stay gated by `RELEASE_FACTS`
until facts are added for that version.

## Verification evidence

The regression tests cover external SDK calls in both build modes, the
metadata capability chain, catalog and registry agreement, inbound FK
snapshot ownership, zero database calls on rejected planner input, closed and
unclosed recognizer inputs, shared PG catalog behavior in the atomic and
session paths, shared config validation, logger close ownership, and
PostgreSQL instance facts that leave MySQL slots untouched.

The HTTP route tests exercise the real dialect check with a controlled metadata
client and verify policy reuse when the file changes during preparation. MCP
checks both response fields for driver and path redaction. Renderer tests check
complete escaped commands. Installer tests verify valid archives and reject
corrupted archives and missing or ambiguous checksum entries before extraction.

`scripts/test_pr_workflow_contract.py` proves the fast job is present, shared,
and unguarded, and still rejects Docker markers in the unit jobs.
`scripts/test_verify_release_consistency.py` rejects missing or empty EN/ZH
release notes, missing version references, and a missing changelog heading or
release-index link for `v1.0.0` and `v1.0.1`. `VERSION=v1.0.0 python3
scripts/verify_release_consistency.py` passes against the repository.

- [HTTP tests](../../internal/interfaces/http/audit_metadata_test.go)
- [MCP tests](../../internal/interfaces/mcp/audit_tool_test.go)
- [Renderer tests](../../internal/infrastructure/output/githubactions/render_test.go)
- [Shell tests](../../scripts/test_install.sh)
- [Action tests](../../scripts/test_action_yml.py)
- [PR workflow contract tests](../../scripts/test_pr_workflow_contract.py)
- [Fast contract CI job](../../.github/workflows/lint.yml)
- [Release consistency tests](../../scripts/test_verify_release_consistency.py)
- [Release consistency checker](../../scripts/verify_release_consistency.py)

## Consequences

Additional adapter layers need to preserve optional SRS method sets. New
catalog rules that implement `EvidenceGaps` need an accurate metadata
classification or a documented declaration-only exception. A new release must
land both release-notes files, its changelog heading, and its release-index
link before the consistency gate can pass. A new fast PR gate belongs in the
`contracts` job and in `scripts/test_pr_workflow_contract.py`, otherwise the
wiring can regress silently.

## Links

- Precedent [public SDK and transport parity](2026-12-05-v1-sdk-contract-closure.md), [ordered SRS absence](2026-11-18-mysql-drop-srs-ordered-absence.md)
- Tests [SDK](../../pkg/deltascope/public_contract_blackbox_test.go), [catalog](../../internal/domain/rule/catalog/catalog_consistency_test.go), [batch state](../../internal/application/audit/batch_state_fk_edge_test.go), [PostgreSQL planner](../../internal/infrastructure/metadata/postgresql/plan_sql_test.go)
