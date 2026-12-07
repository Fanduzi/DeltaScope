# Decision Record for v1.0.1 audit boundary fixes

Date: 2026-12-08

Status: Accepted

Related issue: [#162](https://github.com/Fanduzi/DeltaScope/issues/162)

## Context

Adapter method sets could hide MySQL privilege and SRS evidence. SDK callers
could construct `ImpactEstimate` but could not populate its enum fields using
the exported constants. Catalog discovery also disagreed with registered rule
behavior, and the audit path had snapshot and SQL parsing boundary defects.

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

## Public contract

SDK planner implementations can use `ImpactRiskHigh`,
`ImpactConfidenceHigh`, and `ImpactSourcePlan` in an `ImpactEstimate` literal.
The serialized impact values retain their existing spellings. Rule discovery
reports `ddl.mysql.*` under MySQL, and metadata notes identify the advertised
fact categories. Malformed planner input leaves the audit on the existing
non-planner estimate path.

## Deferred scope

SRS dependency reads remain an internal capability. Parser comment handling
in this change covers resource-group and tablespace recognition. Release
packaging and live database verification belong to the release workflow.

## Verification evidence

The regression tests cover external SDK calls in both build modes, the
metadata capability chain, catalog and registry agreement, inbound FK
snapshot ownership, zero database calls on rejected planner input, and
closed and unclosed recognizer inputs.

## Consequences

Additional adapter layers need to preserve optional SRS method sets. New
catalog rules that implement `EvidenceGaps` need an accurate metadata
classification or a documented declaration-only exception.

## Links

- Precedent [public SDK and transport parity](2026-12-05-v1-sdk-contract-closure.md), [ordered SRS absence](2026-11-18-mysql-drop-srs-ordered-absence.md)
- Tests [SDK](../../pkg/deltascope/public_contract_blackbox_test.go), [catalog](../../internal/domain/rule/catalog/catalog_consistency_test.go), [batch state](../../internal/application/audit/batch_state_fk_edge_test.go), [PostgreSQL planner](../../internal/infrastructure/metadata/postgresql/plan_sql_test.go)
