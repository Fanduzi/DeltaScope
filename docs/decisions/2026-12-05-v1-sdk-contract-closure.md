# Decision: v1.0.0 Public SDK, Surface Parity, and Release Gate Contract Closure

- Date: 2026-12-05
- Status: Accepted
- Supersedes:
  - `docs/decisions/2026-08-14-query-access-dialect-session-api-deprecation.md` (removes the six deprecated dialect-specific Query Access session identifiers and their legacy error sentinels prior to freezing `v1.0.0`)
  - Public-export seam in `docs/decisions/2026-09-07-architecture-review-follow-through.md` (moves `NewOnlineQueryAccessSessionFromIdentifiedConn` behind an internal bridge so `pkg/deltascope` exports zero `internal/`-typed function signatures)

## Context

A pre-`v1.0.0` audit of `pkg/deltascope`, CLI/HTTP/MCP transports, and release gates identified five P0 contract defects and several P1 discovery/hygiene rough edges that would either be permanently locked in by SemVer 1.0 or break live behavior across transports:

1. **Un-importable `internal/` types in exported `pkg/deltascope` signatures**: `Result.Unsupported`, `Result.Diagnostics`, `PlanEstimateProvider`, `PlacementPolicyProvider`, `MySQLResourceGroupFactsProvider`, and `NewOnlineQueryAccessSessionFromIdentifiedConn` referenced un-aliased `internal/domain/spec` or `internal/application/online` types in exported signatures.
2. **Pre-1.0 deprecated dialect-specific Query Access session APIs and dead sentinel**: Carrying six deprecated identifiers (`PostgreSQLQueryAccessSession`, `MySQLTiDBQueryAccessSession`, constructors, analyzers), six legacy error sentinels, and dead `ErrQueryAccessUnsupportedDialect` into `v1.0.0` would force carrying obsolete `0.x` APIs through all of `v1.x`. Moreover, `analyzeMySQLTiDBOnline` still returned deprecated `ErrMySQLTiDBQueryAccessSessionUnavailable` on the unified `AnalyzeOnlineQueryAccessWithSession` path.
3. **Silent HTTP/MCP `PlacementPolicyProvider` type mismatch**: Both `internal/interfaces/http/audit_metadata.go` and `internal/interfaces/mcp/audit_tool.go` implemented `LoadPlacementPolicies(ctx, spec.Dialect)` instead of `deltascope.Dialect`, causing the `PlacementPolicyProvider` assertion in `pkg/deltascope` to always return `false`, and neither transport forwarded `LoadMySQLResourceGroupFacts`.
4. **Silent no-op in `scripts/verify_release_consistency.py`**: `validate_all` returned early whenever a version had no historical census entry in `RELEASE_FACTS`, silently skipping release-sequence, landing-card, no-overclaim, and no-leak gates for `v0.513.0+` and `v1.0.0`.
5. **CLI/HTTP/MCP discovery drift**: `config status --format json`, `rules list --format json`, and `rules explain --format json` serialized raw `Version` (empty on `go install` builds) instead of `resolvedVersion()`; CLI/HTTP/MCP capabilities responses omitted shipped formats, `target_version`, result fields, and online error codes; `--deployment-evidence-file` help erroneously implied `target` was optional.

## Decision

1. **Clean `pkg/deltascope` `v1.0.0` exports**:
   - Export `UnsupportedDetail`, `Diagnostic`, `Statement`, `ImpactEstimate`, and `PlacementPolicyFact` aliases in `pkg/deltascope` and reference only public `deltascope` types across `Result` and all provider interfaces (`PlanEstimateProvider`, `PlacementPolicyProvider`, `MySQLResourceGroupFactsProvider`).
   - Replace exported `NewOnlineQueryAccessSessionFromIdentifiedConn` with an internal registration bridge (`internal/application/online/session_bridge.go`) wired in `pkg/deltascope`'s `init()` and consumed by `internal/interfaces/metadata/query_access_session.go`, preserving single-probe Observed Server Identity reuse across CLI and HTTP without leaking `*online.ServerIdentity` into the public SDK.
   - Remove the six deprecated dialect-specific Query Access session types/functions, their six legacy error sentinels, and unused `ErrQueryAccessUnsupportedDialect`; return `ErrOnlineQueryAccessSessionUnavailable` from `analyzeMySQLTiDBOnline` on resolver/service initialization failure.
   - Consolidate package GoDoc into `pkg/deltascope/doc.go` and fix misplaced `InboundForeignKey`/`Table` GoDoc.
2. **HTTP & MCP metadata-forwarding parity**:
   - Fix `LoadPlacementPolicies` dialect parameter to `deltascope.Dialect` and add `LoadMySQLResourceGroupFacts` forwarding in both HTTP and MCP `publicMetadataProvider`, locked with compile-time interface assertions and unit tests.
3. **Unconditional release-consistency gates**:
   - Run `_validate_release_sequence`, `_validate_no_overclaim`, and `_validate_no_leak` unconditionally in `scripts/verify_release_consistency.py` for every release version, keeping historical census checks gated on `RELEASE_FACTS`.
4. **Discovery & CLI accuracy**:
   - Use `resolvedVersion()` in `config status`, `rules list`, and `rules explain` JSON envelopes.
   - Sync `deltascope capabilities`, MCP `get_capabilities`, HTTP `GET /v1/capabilities`, and `--deployment-evidence-file` help text with shipped behavior.

## Public Contract & Deferred Scope

- **Breaking pre-1.0 cleanup (before SemVer `v1.0.0` freeze)**: External callers migrating from `0.x` must use the canonical `OnlineQueryAccessSession`, `NewOnlineQueryAccessSessionFromConn`, `AnalyzeOnlineQueryAccessWithSession`, and `ErrOnlineQueryAccess*` sentinels (already the sole documented path since `v0.490.0`).
- **Deferred (non-breaking post-1.0 additions)**: `StatementResult.Line`/`Column`, `action.yml` multi-file `--order` input and tarball checksum verification, and `config init` empty-params formatting remain optional `v1.x` improvements.

## Verification

- `make test` and `make pg-unit-test-gates` (both untagged and `-tags postgresql` builds)
- `go doc -all -tags postgresql ./pkg/deltascope` checked for zero `internal/` references in exported signatures
- `internal/interfaces/http/audit_metadata_forwarding_test.go` and `internal/interfaces/mcp/audit_metadata_forwarding_test.go`
- `PYTHONDONTWRITEBYTECODE=1 python3 -m unittest scripts/test_verify_release_consistency.py`
