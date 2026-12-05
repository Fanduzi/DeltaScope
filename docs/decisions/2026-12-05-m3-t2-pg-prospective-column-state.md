# Decision: Prospective Column State for Batch-Created Ordinary PostgreSQL Tables

Date: 2026-12-05
Status: Accepted
Related milestone/version: Milestone 3 Task 2 (`#160`), merged to `main` (base `fdc5d372`)
Related commits: `bea0991ea5fb3666a3deba81fac0ad6a98b88106` (Milestone 3 merge `26229c169582e2b98071c408db871d22e2a9f526`)
Related tests: `internal/application/audit/pg_prospective_columns_test.go`,
`internal/application/audit/pg_prospective_columns_postgresql_tag_test.go`,
`internal/domain/rule/ddl/postgresql_prospective_column_rules_test.go`,
`testdata/sql-corpus/postgresql/ddl/metadata/prospective_columns.{sql,expected.yaml}`
Related docs:
[2026-11-18 PostgreSQL ALTER column identity](2026-11-18-postgresql-alter-column-identity.md),
[2026-12-05 M3-T1 prospective table state](2026-12-05-m3-t1-pg-prospective-table-state.md),
[2026-10-02 ordered schema state](2026-10-02-ddl-ordered-schema-state-first-path.md),
`CONTEXT.md` (`Prospective Schema State`, `Audit Evidence Gap`)

## Context

M3-T1 (`2026-12-05-m3-t1-pg-prospective-table-state.md`) added minimal
PostgreSQL table-existence state for audited batches. It fixed false-positive
missing-table findings and stale snapshots, but every later statement that
needed column facts still owed the live PG17 catalog. A standard migration
batch such as:

```sql
CREATE TABLE orders (id bigint PRIMARY KEY, email text);
ALTER TABLE orders ADD COLUMN total numeric;
CREATE INDEX orders_email_idx ON orders (email);
```

therefore produced `unproven_column_identity` and unverified coverage on
statements whose target table the batch itself had just provably created. The
same batch offline could not resolve these checks at all.

The PG17 column-identity decision (`2026-11-18-postgresql-alter-column-identity.md`)
requires exact live `pg_class`/`pg_attribute` observations for its catalog
path and forbids synthesizing catalog proof from conditional in-batch creation.
That boundary remains necessary: a batch cannot prove a table is an ordinary
`relkind='r'` relation, cannot prove live system columns, inheritance or
partition membership, and cannot prove a pre-existing table's shape.

## Decision

Extend `pgProspectiveState` with an internal, exact, fail-closed **prospective
column set** and use it only where a plain ordinary `CREATE TABLE` in the same
batch proves the user column names.

### 1. Admission boundary

Track `map[pgTableKey][]string` only when all hold on the `CREATE TABLE`:

- the operation is `create_table` (not `create_partitioned_table`, not
  `create_default_partition`);
- the target is not temporary, not three-part catalog-qualified, not in a
  `pg_temp*`/`pg_toast_temp*` schema, and not unqualified-ambiguous under an
  uncertain `search_path` or temp shadowing;
- no `INHERITS`, no `LIKE`, no `OF type`;
- the statement is not a proven native refusal (`PGCreateDestination`, a
  non-table `pg_class` occupant, or a proven-present pre-state);
- under `IF NOT EXISTS`, the pre-state is **proven absent** — `untracked` or
  `unknown` keeps the names unknown because the table may already exist with
  columns the batch never authored;
- every authored column has a non-empty name, is not a PostgreSQL system
  column, and has no exact-case duplicate; an expression-refused CREATE
  (`PGCreateExpression`) also leaves names unknown.

A zero-column `CREATE TABLE t ()` is admitted as a non-nil empty set with
`PGProspectiveColumnsKnown = true`. A table that is not admitted keeps
`Columns == nil` and the flag false, exactly the M3-T1 shape.

The snapshot carries only `spec.Column{Name: ...}` values in authored order.
It never populates `PGRelation`, `PGColumns`, `PGConstraints`, primary keys,
indexes, constraints or options; `PrimaryKeyUnknown`, `IndexesUnknown` and
`ConstraintsUnknown` stay true.

### 2. Exact case-sensitive transitions

For a tracked key, single-action `ALTER TABLE` updates the name set:

- `add_column`: append an absent exact name; an exact duplicate keeps the set
  (both the unconditional refusal and the `ADD COLUMN IF NOT EXISTS` no-op);
  a system name keeps the set (proven refusal); an empty name invalidates.
- `drop_column`: remove a present exact name; an absent exact name keeps the
  set (no-op with `IF EXISTS`, refusal without); a system name keeps the set;
  an empty name invalidates.
- `rename_column`: replace a present source with an absent exact destination;
  an absent or system source, a system destination, `old == new`, or an
  occupied exact destination keeps the set (proven refusal); an empty
  source/destination invalidates.
- `rename_table` / `set_schema`: preserve the set across a valid move through
  `moveTableMeta`; a failed move keeps it on the still-existing source; an
  unknown endpoint clears it through `clearTableMeta`.
- column-set-preserving single actions (`set_not_null`, `drop_not_null`,
  `set_default`, `drop_default`, `set_data_type`, `set_statistics`,
  `set_column_options`, `reset_column_options`, `set_storage`,
  `set_compression`, `add_constraint`, `drop_constraint`,
  `validate_constraint`, `set_reloptions`, `reset_reloptions`, `set_logged`,
  `set_unlogged`, `set_tablespace`, `set_access_method`, `change_owner`,
  `replica_identity`, RLS toggles, `set_without_oids`) keep the set.

Any other action invalidates the set. A multi-action `ALTER TABLE` always
invalidates because PostgreSQL reorders subcommands by execution phase.
`ATTACH PARTITION` removes the child's column and standalone-table proof. If
the child cannot be bound, clear column proof for that name across schemas, or
for every table when the name is missing.

`CREATE TABLE ... INHERITS` and `CREATE FOREIGN TABLE ... INHERITS` clear
column proof for each parent. A bound parent clears its exact key. An
ambiguous or catalog-qualified parent clears the same name across schemas.
`ALTER TABLE ... INHERIT` clears the parent name across schemas, including
when the child is untracked or the ALTER has multiple actions. A missing
parent name clears all column proof.

Clearing `contaminateAll`, `clearTableMeta`, `invalidateSchema`,
`invalidateName` and table moves also clears the column/dependency maps.
`contaminateAll` additionally raises the global dependency risk; it never
lowered again.

### 3. Dependency risk

`PGProspectiveDropDepRisk` is true when the table may have inbound column
dependencies:

- A stored generation expression on the table raises risk. `GENERATED ALWAYS`
  and `GENERATED BY DEFAULT AS IDENTITY` do not raise this risk.
- Foreign keys raise risk on the referenced table even when the source CREATE
  cannot supply column proof (`IF NOT EXISTS`, `LIKE`, `INHERITS`, or `OF type`),
  or when the source ALTER is untracked or has multiple actions. A proven
  duplicate or system-name refusal or a proven `ADD COLUMN IF NOT EXISTS`
  no-op in a single-action ALTER contributes no risk. Unqualified,
  catalog-qualified, temporary, or missing reference identities raise
  batch-global risk. Multiple inline references on one ADD COLUMN use an
  empty private reference and raise the same batch-global risk.
- `CREATE VIEW`, `CREATE MATERIALIZED VIEW`, `CREATE RULE`, `CREATE TRIGGER`,
  `CREATE POLICY`, `ALTER POLICY`, `CREATE STATISTICS`, `CREATE PUBLICATION`,
  `ALTER PUBLICATION`, `CREATE FUNCTION`, and `CREATE PROCEDURE` raise
  batch-global risk.

For an exact present name with dependency risk, RESTRICT or an omitted CASCADE
option leaves `column.pg_dependencies` unproven. With explicit CASCADE, the
rule can resolve the column's presence. The effects of CASCADE remain
unmodeled, and either form invalidates the post-drop column set when the flag
is set.

### 4. Bounded rule integration

`orderedColumnFact` withholds prospective snapshots from rules that require
column attributes. This prevents `ddl.table.primary_key.bigint.require` from
interpreting an empty prospective type as a non-BIGINT primary key member.

The column-name path is wired only when the snapshot has `Prospective`,
`Exists`, `PGProspectiveColumnsKnown`, a single ALTER action, and no table
guard (`ALTER TABLE IF EXISTS`), catalog qualification or temporary marker:

- `pgColumnIdentityTarget` / `pgAddColumnNoop`
  (`ddl.alter.add_column.exists.forbid`,
  `ddl.alter.rename_column.exists.require`,
  `ddl.alter.rename_column.target.exists.forbid`): exact ADD duplicate/system
  findings and RENAME source/target findings; `ADD COLUMN IF NOT EXISTS` on a
  present exact name is a no-op. The PG17 catalog path is untouched.
- `pgDropColumnTarget` (`ddl.alter.drop_column.exists.require` and the
  `ddl.pg.alter.drop_column.advisory` no-op suppression): exact present names
  succeed, absent names refuse/no-op under `IF EXISTS`, system names stay
  inapplicable, and an empty name owes `target_table.pg_columns`. A drop with
  dependency risk and no explicit CASCADE owes
  `unproven_column_target`/`column.pg_dependencies`.
- `createIndexColumnsExistRule` (`ddl.create_index.columns.exists.require`):
  PostgreSQL applies only to a prospective target with known columns (or a
  proven-absent table), checks key and `INCLUDE` members with exact
  case-sensitive names and exact dedup, emits one `table_not_found` blocker for
  an absent table, and keeps expression-only indexes false-blocker-free.
  MySQL/TiDB applicability and findings are unchanged, and PostgreSQL never
  receives `unknown_table_state` gaps.

### 5. Internal spec and contract

`TableSnapshot.PGProspectiveColumnsKnown` and
`TableSnapshot.PGProspectiveDropDepRisk` are internal `json:"-"` fields,
copied by value in `cloneTableSnapshot`. The parser retains an ADD COLUMN
inline foreign-key reference privately (`Alter.PGForeignKey`) solely for
dependency tracking. `CREATE FOREIGN TABLE` retains its INHERITS parents in
private `DDL.PGCreateInheritance`. No public JSON, SDK, CLI, HTTP or MCP shape
changes.

## Rationale

- **Batch-derived names are a real proof for exactly one thing.** A successful
  plain `CREATE TABLE` in the batch fixes the user column set. It proves
  nothing about relation kind, live system columns, inheritance, partitions or
  catalog state. Tracking only names keeps the M3-T1 non-fabrication contract.
- **Case-sensitive, never equal-fold.** PostgreSQL decodes unquoted
  identifiers to lowercase and stores quoted ones verbatim. Equal-fold matching
  would let `email` falsely satisfy `"Email"` and hide a native failure.
- **Fail closed where PostgreSQL does not preserve authored order.** Multi-action
  ALTER, `LIKE`/`INHERITS`/`OF`, `IF NOT EXISTS` with an unproven pre-state and
  dependency-bearing drops all keep the answer unknown. Missing a check is
  acceptable; claiming success is not.
- **Why not reuse the MySQL/TiDB `batchState` engine?** It case-folds
  identifiers, models MySQL/TiDB-only column/index/constraint semantics, and
  carries the `unknown_table_state` gap floor that PostgreSQL deliberately does
  not inherit. A dedicated lightweight overlay keeps PostgreSQL's exact
  contracts.

## Public Contract

- **Zero JSON changes.** Both column markers and `Alter.PGForeignKey` are
  internal (`json:"-"`); no serialized snapshot, finding, gap, SDK, CLI, HTTP
  or MCP field is added.
- **Improved PostgreSQL multi-statement accuracy, online and offline.** For a
  plain ordinary in-batch `CREATE TABLE`, single-action ADD/DROP/RENAME COLUMN
  and standalone CREATE INDEX can resolve from the batch's own exact columns:
  duplicate ADD and occupied RENAME targets become blockers, absent DROP/RENAME
  targets become blockers or `IF EXISTS` no-ops, and CREATE INDEX checks keys
  and INCLUDE members with exact case sensitivity. Dropping a column after
  `RENAME TO`/`SET SCHEMA` still resolves.
- **Preserved fail-closed behavior.** `ALTER TABLE IF EXISTS`, catalog/temp
  targets, `LIKE`/`INHERITS`/`OF type`, partition roots, multi-action ALTER,
  unknown columns and dependency-risky drops keep the existing finding/gap
  contract. A prospective snapshot never satisfies `pgAlterRelation`, never
  supplies live `PGRelation`/`PGColumns`/`PGConstraints`, and never emits
  `unknown_table_state`.
- **No change to untouched statements or pre-existing live tables.** The
  prospective column maps are consulted only for keys the batch itself created;
  provider snapshots and A4/A5/A6 live-table transitions are untouched.

## Deferred / Out Of Scope

- Prospective primary-key, index, constraint, partition or relation-kind shape.
- Column types, defaults, nullability, identity/generation facts, system
  columns and inheritance/partition membership on prospective snapshots.
- Enumerating dependencies and projecting the effects of `DROP COLUMN CASCADE`.
- Speculative `ADD COLUMN IF NOT EXISTS` under an unproven table pre-state.
- `CREATE TABLE IF NOT EXISTS` against an untracked/unknown pre-state (names
  stay unknown).
- Temporary tables, three-part catalog-qualified targets and `search_path`
  resolution.
- Rule resolution for multi-action ALTER TABLE, which stays evidence-gapped
  because PostgreSQL reorders subcommands.
- Extending the prospective column path to DROP COLUMN advisory warnings
  beyond no-op suppression, or to other PostgreSQL rules.

## Verification Evidence

- Untagged state/rule tests cover admission, exact-case transitions, moves,
  clearing, dependency risk and every rule guard/fallback, including the live
  PG17 catalog regression.
- Tagged integration tests run the real `pg_query_go` parser and `AuditSQL`
  online and offline across ADD/DROP/RENAME/CREATE INDEX, RENAME TO/SET SCHEMA,
  zero-column creates, attachment and inheritance invalidation, foreign keys
  from untracked, multi-action and conditionally created children, multiple
  inline references, identity columns, statistics and publications, untouched
  live tables and JSON non-leak. A separate Default Policy regression covers
  adding a primary key on a prospective BIGINT column.
- The SQL corpus fixture
  `testdata/sql-corpus/postgresql/ddl/metadata/prospective_columns` pins a
  batch-created table, duplicate ADD, quoted `"Email"` rename, valid index and
  missing-index-column blocker.
- Full verification gates passed: `make test`, `make pg-unit-test-gates`,
  `make sql-corpus-gates`, `make ddl-inventory-gate`,
  `make ddl-coverage-catalog-test`, `make query-access-corpus-gates`,
  `make verification-hygiene-gate`, fresh-cache `golangci-lint run`, fresh-cache
  `CGO_ENABLED=1 golangci-lint run --build-tags=postgresql`,
  `gofmt -l internal/ pkg/ cmd/`, and `git diff --check`.

## Consequences

Future PostgreSQL rules may consult a prospective snapshot's exact names only
behind the same `Prospective && PGProspectiveColumnsKnown` guard and must
respect the dependency-risk flag for destructive operations. Any future
prospective shape (indexes, keys, constraints, partitions) must add its own
proof marker rather than filling `PGColumns` or other live-catalog fields.
Test fixtures that formerly asserted `TargetTable.Columns == nil` for an
in-batch-created ordinary table now assert the exact authored names while
continuing to require empty `PGRelation`/`PGColumns`/`PGConstraints`.

## Links

- Issue `#160` (M3-T2)
- Commit: `bea0991ea5fb3666a3deba81fac0ad6a98b88106` (base `fdc5d372`)
- Implementation: `internal/domain/spec/metadata.go`,
  `internal/application/audit/pg_prospective_state.go`,
  `internal/domain/rule/ddl/common.go`,
  `internal/domain/rule/ddl/postgresql_column_identity_rules.go`,
  `internal/domain/rule/ddl/postgresql_column_tuning_rules.go`,
  `internal/domain/rule/ddl/metadata_rules.go`,
  `internal/infrastructure/parser/postgresql/extractor_ddl_alter.go`,
  `internal/infrastructure/parser/postgresql/extractor_ddl_alter_helpers.go`,
  `internal/infrastructure/parser/postgresql/extractor_ddl_create.go`,
  `internal/infrastructure/parser/postgresql/extractor_ddl_foreign.go`
- Corpus: `testdata/sql-corpus/postgresql/ddl/metadata/prospective_columns.sql`,
  `testdata/sql-corpus/postgresql/ddl/metadata/prospective_columns.expected.yaml`
- Prior decisions: `docs/decisions/2026-12-05-m3-t1-pg-prospective-table-state.md`,
  `docs/decisions/2026-11-18-postgresql-alter-column-identity.md`
