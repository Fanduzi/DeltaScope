# Rule Catalog Module

Explanation-oriented metadata for shipped DeltaScope rules, with discoverability fields for CLI rule listing and explanation.

The inline table and column comment rules advertise MySQL and TiDB scope. Summaries use the final `require`, `forbid`, or `warn` action once. Rule IDs remain the lookup and configuration keys.

T18 view target, source and security rules apply to MySQL and TiDB; algorithm
and check-option rules apply only to MySQL, and ignored-option review only to
TiDB. Target, source, security, algorithm and check-option assessments can
use ordered relation metadata. Ignored-option review uses declared syntax.

The PostgreSQL replica identity catalog entry advertises default blocker and live attachment metadata. The existing USING INDEX notice remains advisory.

The PostgreSQL heap table reloptions entry advertises the default blocker and live catalog scope.

The PostgreSQL single-table tablespace entry advertises the default blocker and live destination evidence.

The PostgreSQL ordinary-table access method entry advertises the default blocker and live method evidence.

The PostgreSQL ordinary-table persistence entry advertises the default blocker and live dependency evidence.

The PostgreSQL TYPE source entry advertises the default blocker and exact column evidence.

The PostgreSQL rename and SET SCHEMA target entries expose default blockers based on exact catalog evidence.

The PostgreSQL ADD FOREIGN KEY targets entry describes the default blocker and its live relation, column and referenced-key premises.

The PostgreSQL constraint attachment entry advertises the default blocker and the private index facts it requires.

The PostgreSQL CHECK name entry describes the exact live constraint-directory prerequisite for the default blocker.

The PostgreSQL column type destination entry describes the default blocker and its exact catalog premises.

The bulk tablespace target entry advertises the default blocker and required PostgreSQL 17 endpoint and role facts.

The PostgreSQL ordinary-table owner target entry advertises the default blocker and private role evidence.

## Files

| File | Responsibility |
|------|---------------|
| postgresql_column_format_test.go | Pins two approved default-on/no-param PG-only blockers and exact target/type/build metadata notes and silent examples |
| postgresql_column_tuning_test.go | Pins the three approved defaults/PG-only dialects/no params and column/instance proof notes, including the existing DROP rule/advisory IDs |
| catalog.go | Describes D6 statistics/column-options defaults and bounded examples, native clamping rather than rejection, quoted/extension gaps, SET versus RESET and existing-ID DROP guard proof/no-op suppression; describes PG17 existing-column generation defaults with observed-version, exact ordinary-table/dependency-bound definition prerequisites, silent examples and explicit data/current-value/freshness gaps; describes PG17 constraint-target blockers and optional no-op advisory suppression with target-table/instance metadata notes, examples and honest missing/stale/version-gap behavior; Describes PG ALTER FK validation/PK build warnings with explicit silent-arm examples and applicability-limited remediation; Describes PostgreSQL generation declaration validity and identity cycling with bounded scope/examples/remediation and PG-only dialect inference; describes MySQL-only `ddl.routine.security.definer.warn` with header-specific examples, CREATE-default/ALTER-omission semantics and offline remediation; builds stable catalog entries from shipped defaults plus default-disabled opt-in rules, explanation templates, and discoverability metadata for CLI discovery, including dialect and metadata-aware scope for the MODIFY nullability fallback advisory, for the CHANGE and RENAME destination-name and RENAME COLUMN version rules, the instance-fact dependency (not target-table snapshot) for the row-size rule, and T10 metadata-aware scope for `ddl.alter.alter_index.exists.require` plus `ddl.index.advanced.compatibility.require`, T11 metadata-aware scope for `ddl.alter.drop_foreign_key.exists.require`, and T16 metadata-aware scope for the lifecycle family (`ddl.table.rename.{source.exists.require,dest.exists.forbid}`, `ddl.table.like.source.exists.require`, `ddl.table.create_as.source.exists.require`, `ddl.table.truncate.inbound_fk`, and the TiDB-only `ddl.tidb.local_temporary.{alter,rename,like}`) — all consume `Metadata.TargetTables`/`SourceTable`/`SourceTables` bound projections (issue #95 T16), and T17 metadata-aware scope for the database-lifecycle family (`ddl.database.{create.exists.forbid,alter.exists.require,drop.exists.require}` consuming `Metadata.SchemaTarget` with `MetadataKindSchema` notes, plus `ddl.database.option.encryption.applicability` consuming `Metadata.Version` with `MetadataKindInstance` notes — the name-keyed `ddl.database.denylist.forbid`/`ddl.database.system.modify.forbid` stay offline-safe) (issue #96 T17), and T19 metadata-aware scope for `ddl.tidb.ttl.warn` consuming the ordered `Metadata.TargetTables` projection (issue #98 T19), and the PG17 `ddl.pg.create_table.default_partition.valid` description with instance metadata-aware scope, and the `ddl.pg.create_table.keys.valid` partition-column coverage variant for bare RANGE roots, plus the `ddl.pg.create_index.opclass.valid` membership, bounded input-compatibility and key-parameter-support description |
| query.go | Structured query core: Query/Result types, Validate, QueryEntries with dialect/level/kind/category/search/limit filters |
| catalog_test.go | Verifies catalog completeness, lookup stability, and metadata-aware flags |
| catalog_discoverability_test.go | Verifies rule discoverability contract: completeness, field validity, deterministic ordering, dialect/category coverage, drift prevention |
| catalog_consistency_test.go | Verifies every shipped `EvidenceReporter` rule is `MetadataAware` and every metadata note belongs to an aware entry; pins `ddl.mysql.*`, `ddl.pg.*`, and `ddl.tidb.*` dialect scopes (issue #162) |
| query_test.go | Verifies query core: filters, validation, combined filters, limit, case-insensitive search, determinism, no severity |

## Exports

- `MetadataKind`
- `MetadataNotes`
- `Entry`
- `All()`
- `Lookup(ruleID)`
- `Search(query)`
- `Query` — structured filter with Dialect, Level, Kind, Category, Search, Limit
- `Result` — filtered entries with Total count
- `Query.Validate() error` — validates enum filters and limit
- `QueryEntries(entries []Entry, q Query) (Result, error)` — filters entries by query
- `FormatYAMLScalar(value any) string` — renders one policy param as a YAML scalar for catalog and CLI explain output

## Entry Fields

| Field | Required | Description |
|-------|----------|-------------|
| RuleID | Yes | Stable rule identifier used in findings and config |
| ConfigKey | Yes | Config key controlling the rule (equals RuleID) |
| Summary | Yes | One-line human-readable description |
| Description | Yes | Detailed description with scope and metadata mode |
| StatementKinds | Yes | SQL statement kinds: `ddl` or `dml` |
| DefaultEnabled | Yes | Default enabled state from shipped policy; catalog-only opt-in rules are `false` |
| DefaultLevel | Yes | One of `blocker`, `warning`, `notice` |
| DefaultParams | Yes | Default parameter map from shipped policy |
| MetadataAware | Yes | Whether the rule uses live metadata |
| TriggerExample | Yes | SQL that triggers the rule |
| ValidExample | Yes | SQL that passes the rule |
| ConfigExample | Yes | YAML config snippet for the rule |
| RemediationHint | Yes | How to fix the finding |
| Why | Yes | Why the rule exists |
| Risk | Yes | What can go wrong |
| Suggestion | Yes | Recommended action |
| ConfigHints | Yes | Config keys controlling the rule |
| MetadataNotes | No | How metadata affects this rule's explanation |
| Dialects | Yes | Dialect scopes: `common`, `mysql`, `tidb`, `postgresql` |
| Category | Yes | Stable grouping (e.g., `table`, `alter_table`, `index`, `dml_safety`) |
| Tags | Yes | Searchable tags: kind + dialect + category + suffix pattern |
| Source | Yes | Provenance: always `policy` for current entries |

## Derivation Strategy

Catalog entries derive from the shipped default policy (`domainpolicy.Default()`) unioned with catalog-only opt-in rules. Catalog generation is not Default Policy keys only.
- **Enabled/Level/Params**: read from default policy when present; catalog-only rules ship `default_enabled: false` with their intended enable-time level/params
- **Dialects**: derived from rule ID prefix (`ddl.pg.*` → `postgresql`, `ddl.mysql.*` → `mysql`, `ddl.tidb.*` → `tidb`, `.merge.mysql.` → `mysql`, `.merge.tidb.` → `tidb`, inline comment checks `ddl.table.comment.require` / `ddl.column.comment.require`, the MODIFY unknown-prior-state advisory, `dml.table.exists.require`, and the T12 CHECK lifecycle IDs → `mysql`/`tidb`, `ddl.alter.alter_check.version.require` → `mysql` only, else → `common`)
- **Category**: derived from rule ID segments (e.g., `ddl.table.*` → `table`, `ddl.alter.*` → `alter_table`, `dml.*` → `dml_safety`)
- **Tags**: synthesized from kind + dialect + category + action suffix
- **Source**: `policy` for shipped product metadata, including default-disabled catalog-only rules
- **Explanation fields** (Why/Risk/Suggestion/Summary): generated from rule ID pattern heuristics

The current catalog-only opt-in IDs are `dml.impact.estimate`, `dml.impact.rows.max_count`, and `dml.impact.ratio.max_percent`. They are discoverable and default-disabled; Default Policy does not enable them.

Catalog count is not Loaded count. Audit `rule_summary.loaded` is the registered statement-rule set. Default Policy foreign-key naming rules remain cataloged and enabled; `ddl.table.foreign_key.forbid` keeps them from being Loaded (`fk_forbid`).

The `MetadataAware` flag, notes, and explanation labels share the metadata
classification in `metadataKindsForRule`. The registry consistency test
enables shipped rules and checks `rule.EvidenceReporter` coverage, with
explicit exceptions for declaration-only checks.

The metadata-aware DML target-table existence entry is an explicit dialect exception because its execution rule is intentionally MySQL/TiDB-only while retaining the stable `dml.*` ID family.

## Dependencies
- Upstream: `internal/interfaces/cli`, `internal/interfaces/http`, `internal/interfaces/mcp`, future documentation tooling
- Downstream: `internal/domain/policy`, `internal/domain/rule`

## Update Rule
- If members/interfaces/dependencies change, update this file in same change.
- If a new rule ID pattern is added that `dialectsForRule` or `categoryForRule` does not cover, add a mapping and the `TestCategoryForRuleCoversAllRules` drift test will catch the gap.

The shared ADD/RENAME column and ALTER table-existence entries describe their PostgreSQL 17 catalog and guard behavior under the existing IDs.
