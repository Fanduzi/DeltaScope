# DeltaScope v1.0.1 Release Notes

Release date: 2026-12-08

## Summary

v1.0.1 is a patch release on the v1.0 line. It closes SDK, rule catalog, metadata forwarding, and SQL parser gaps found after v1.0.0, aligns the HTTP and MCP audit contracts, adds archive checksum verification to installation, and moves the fast contract checks into pull-request CI. The public API, CLI flags and JSON output, YAML policy shape, and HTTP and MCP contracts are unchanged.

DeltaScope performs static analysis. It does not execute SQL or perform authorization.

## Go SDK and Rule Catalog

- SDK callers can now assign `ImpactRiskHigh`, `ImpactConfidenceHigh`, and `ImpactSourcePlan` to an `ImpactEstimate`. The three exported type aliases match the types used by the estimate.
- Batches preserve the optional MySQL privilege loader and spatial reference system reader instead of silently dropping them behind the shared adapter. Partition placement maps and inbound foreign-key snapshots are copied at their boundaries, so later statements and callers cannot mutate earlier facts.
- Rule discovery now agrees with shipped rule behavior. Metadata notes and explanation text come from one classification, `EvidenceGaps` support is checked against the enabled registry, and discovery and dialect-mismatch reporting use the MySQL, TiDB, and PostgreSQL prefixes consistently.
- The PostgreSQL impact planner requires one plain `EXPLAIN` over `UPDATE` or `DELETE`. Input that fails that check leaves the audit on its existing non-planner estimate path. MySQL-family resource-group and tablespace recognizers reject input with an unclosed comment. [#162](https://github.com/Fanduzi/DeltaScope/issues/162)

## HTTP, MCP, and Installation

- HTTP audits with a registry connection use the registry protocol and its default expected dialect, while an explicit `dialect` takes precedence for validation. Policy is validated and loaded before a metadata connection opens, so an invalid policy never reaches the database. [#163](https://github.com/Fanduzi/DeltaScope/issues/163)
- MCP keeps its structured error codes and partial audit results. Both error message fields now carry bounded text, and schema hints name the relevant setting without relaying driver messages or local config paths.
- GitHub Actions annotations escape newlines and property delimiters.
- `install.sh` and the composite action verify the archive's SHA-256 before extraction. They request the platform manifest first and fall back to the release-wide manifest, requiring exactly one valid digest for the exact archive name. [#163](https://github.com/Fanduzi/DeltaScope/issues/163)

## Maintenance and Verification

- PostgreSQL effect-identity reads use one catalog for the pinned connection and its `REPEATABLE READ` transaction. Raw-config validation is shared by `config lint`, `config status`, and the viper loader. File log outputs have an explicit close hook, and PostgreSQL `default_toast_compression` and `wal_compression` observations use dedicated instance-fact fields instead of MySQL `InnoDB*` slots. [#164](https://github.com/Fanduzi/DeltaScope/issues/164)
- A `contracts` CI job runs the MCP launcher tests, verification-hygiene check, public-docs example check, action and installer tests, and the docs-example, release-asset, release-workflow-hygiene, and release-consistency checker tests on every pull request and `main` push.
- The release consistency checker runs version-agnostic surface checks before per-version facts: both notes files must exist and name the version, and the changelog and release index must contain the version heading and link. Tracked artifacts and raw probe logs left the repository. [#165](https://github.com/Fanduzi/DeltaScope/issues/165)

## Compatibility

- The v1.x compatibility policy from v1.0.0 still applies. No public API, CLI, JSON, YAML, HTTP, or MCP contract changed in this release.
- The installer now requires `sha256sum` or `shasum`. Release jobs must publish a platform checksum manifest or a release-wide manifest before installation succeeds.
- The SRS dependency read stays an internal capability. Docker-backed metadata E2E stays out of pull-request CI.

## Verification

- All release gates passed: release consistency, docs examples, version surfaces, local version smoke, contract gates, test gates, decision record, gofmt, landing lint, verification hygiene, and whitespace checks.
- Decision record: [v1.0.1 quality hardening](../decisions/2026-12-08-v1-0-1-quality-hardening.md).
