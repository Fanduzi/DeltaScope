# PostgreSQL Metadata Provider Module

PostgreSQL metadata provider used for optional metadata-aware DeltaScope audits against PostgreSQL.

## Files

The table snapshot's identity query uses the exact catalog namespace and
relation name across all relation kinds, with a built-in heap marker for D10. Its private `PGRelation` observation
can distinguish a sequence or index from a missing relation while the existing
shape loader still returns table shapes for its original relation kinds.
`pg_temp` remains unobserved because it is a session alias. The column query
reads `pg_class.reloftype` for D8 typed-table scope and uses system-qualified
comparisons for the member and scope binding.

| File | Responsibility |
|------|---------------|
| open.go | Formats PostgreSQL metadata connection DSNs and opens pgx stdlib `database/sql` handles |
| open_test.go | Verifies TCP and Unix socket addresses and database name round trips through pgx, including spaces, Unicode and URL delimiters |
| column_state.go | Loads exact PG generation attributes, builtin integer and Boolean type identity and actual `pg_type.typstorage`, with D7's attribute filter/type join bound to system operators, ordinary-table scope and PK membership, and live attached replica identity key slots, observed negative-attnum system members separately from user known-empty, with dependency-bound `pg_sequence` stable definitions; no name guessing, expression or issuance-state read; errors never publish partial proof |
| column_state_test.go | Pins quoted/duplicate/empty/unknown/scope facts, separate column/sequence types, int64 values, serial/domain controls, SQL privacy and query/scan/iteration/close error arms |
| instance_namespace_test.go | Pins actual pg_catalog version/settings and CASE/membership/row operators rather than search_path namesakes; unknown capability stays unknown |
| column_format_test.go | Pins observed type/system directories and empty-user preservation, exact quoted names, enum-derived lz4 known/false/unknown, system-qualified attribute/type comparisons and non-last-wins/error arms without privileged pg_config |
| table_owner.go | Observes exact PG17 table owner targets, including named roles and PUBLIC for persistent partitioned tables, without permission or membership reads |
| bulk_tablespace.go | Reads both exact named spaces and ordered role existence together using `pg_catalog.pg_tablespace` and `pg_catalog.pg_roles` |
| column_type.go | Reads the qualified PostgreSQL 17 type and associated array, pseudo-type, exact collation and scalar assignment facts using system catalogs, including eligible ONLY parents |
| table_namespace.go | Observes PostgreSQL 17 table destinations, including exact partition-root bindings and schema-move array, index and owned-sequence observations |
| table_persistence.go | Reads PG17 persistence and dependency facts for ordinary tables and persistent partition-root SET UNLOGGED, without reading dependency names |
| table_access_method.go | Reads PG17 access-method destinations without invoking handlers, including named methods for persistent partitioned tables |
| table_tablespace.go | Reads PostgreSQL tablespace destinations for ordinary and persistent partitioned tables, with no location paths or privilege reads |
| foreign_key_equality.go | Checks the selected key and bounded equality or implicit conversion facts for scalar, domain, enum and array types for ordered PostgreSQL 17 foreign-key columns |
| foreign_key_keys.go | Reads live valid plain unique keys for one exact ordinary PG17 referenced table, including primary/immediate flags and ordered key slots |
| constraint_using_index.go | Observes one exact PostgreSQL index for PRIMARY KEY or UNIQUE attachment, including internal constraint ownership, key sort, collation, options and operator-class defaults selected by exact or binary-compatible type |
| replica_identity.go | Resolves PostgreSQL replica-identity index facts in the table namespace and confirms ordinary-table or persistent partition-root scope |
| relation_state_test.go | Verifies exact relation reads, absent and non-table kinds, unbound scopes, error propagation and JSON privacy |
| column_traversal.go | Reads inherited attributes, direct partition keys, partition membership, attached children, recursive rename conflicts and exact column presence, generation and partition nullability facts; returns private booleans for the bounded validated CHECK proof and PostgreSQL 17 partition identity refusals |
| drop_column_dependency.go | Observes direct view, generated-column and foreign-key dependencies on the exact ordinary-table column |
| drop_constraint_reference.go | Checks the exact supporting index ownership and normal foreign-key dependency for one PostgreSQL 17 primary or unique constraint |
| constraint_state.go | Loads target-bound `pg_constraint` names, kinds, validated flags and private CHECK and partition foreign-key inheritance, partition-child and validation traversal observations, plus positive partition-derived FK facts using exact parameterized schema and table comparisons bound to `pg_catalog`. Read errors prevent publication of the directory, and duplicate rows stay visible |
| constraint_state_test.go | Pins complete/empty/quoted/duplicate catalog reads and query/scan/iteration errors without a live database |
| provider.go | Loads normalized dialect, schema, instance-fact (including private known/support lz4 facts from the existing pg_catalog.pg_settings enum read with system-qualified version and comparison operators), table snapshot (including private partition-root and attached-partition facts), and plain-`EXPLAIN` plan-estimate data from PostgreSQL catalogs and planner stats |
| plan_sql.go, plan_sql_stub.go | Admit one plain `EXPLAIN` of a PostgreSQL `UPDATE` or `DELETE` after parsing the complete query. Source builds without the PostgreSQL parser skip plan estimation. |
| provider_test.go | Verifies catalog-backed schema discovery, reltuples/statistics loading, PK constraint truth, and plain-`EXPLAIN` estimation without a live database |
| materialized_view_extension.go | Observes exact materialized-view source kind and installed extension identity. |
| materialized_view_options.go | Observes exact PostgreSQL relation kind, heap method and TOAST presence for materialized view options. |
| partition_constraint.go | Observes exact partition-root columns, partition key membership and bounded default B-tree equality and collation facts. |
| view_default.go | Observes qualified view relation kind and exact user-column existence. |
| view_owner.go | Observes view kind and owner-role existence in one catalog read. |
| create_storage.go | Observes the exact CREATE TABLE destination, access method kind and tablespace facts. |
| create_typed.go | Reads exact CREATE TABLE OF destination, standalone composite type kind and live attribute names. |
| create_commit.go | Observes exact PostgreSQL CREATE TABLE schema and destination occupancy. |
| create_like.go | Observes ordered LIKE and INHERITS source facts and the destination guard in one catalog read. |
| create_default_partition.go | Observes the qualified DEFAULT partition destination guard, parent kind/persistence and strategy, and `pg_partitioned_table.partdefid` slot occupancy (via a live `pg_inherits` edge) in one PostgreSQL 17 catalog read. No catalog objects are returned. |
| create_view_output.go | Observes exact PostgreSQL creation namespace, relation kind and ordered user output columns. |
| check_qualified_reference.go | Observes the current database and whether a routine or type name permits whole-row fallback. |
| check_literal.go | Observes PostgreSQL assignment cast eligibility for the exact numeric source type of a bounded CHECK predicate. |
| operator_change.go | Resolves exact PostgreSQL operator operand types, namespace occupancy, owner existence and qualified estimator signatures. |
| type_change.go | Observes source and destination type and relation identities and associated array names. |
| composite_type.go | Observes namespace, type or relation occupancy and an exact composite attribute directory. |
| create_enum.go | Observes the target type, encoding and private enum labels for qualified PostgreSQL creation and alteration. |
| create_schema.go | Observes the requested PostgreSQL schema and optional owner without returning resolved role identities. |
| collation_change.go | Resolves the exact source in the database encoding and observes the requested namespace or owner. |
| policy_change.go | Reads exact PostgreSQL policy, relation, role and column evidence. |
| sequence_change.go | Reads PostgreSQL sequence definitions, ownership and destination catalog facts. |
| foreign_table_change.go | Reads foreign-table target, column, namespace, option names and role facts. |
| wrapper_change.go | Reads exact wrapper and routine facts and option names. |
| text_search_change.go | Reads qualified text search target and destination facts, built-in parser token identities and exact dictionary names. |
| publication_change.go and subscription_change.go | Read bounded local catalog facts for PostgreSQL 17 publication and subscription changes. |
| language.go | Reads the exact local language name and ordered callback signatures. |
| grant.go | Reads PostgreSQL object, column and role identities for privilege declarations. |
| collation_refresh.go | Observes the exact qualified collation for the database encoding and keeps provider versions private. |
| index_include.go | Observes the qualified relation kind, column directories and bounded access-method identity. |
| index_opclass.go | One snapshot observes exact PostgreSQL 17 index operator-class membership, opcintype compatibility through a directed implicit binary cast, destination-name occupancy, and built-in btree/brin slot-5 support presence for a qualified plain key on a persistent ordinary table. |
| index_destination.go | Observes PostgreSQL index rename occupancy and tablespace destinations. |
| index_options.go | Observes exact PostgreSQL index kind and built-in B-tree or hash method. |
| index_attachment.go | Observes PostgreSQL index kinds, attachment occupancy, direct table partition membership and definition compatibility. The PostgreSQL 17.7 B-tree slice compares a single scalar `int4` null test in keys or predicates by mapped column and test kind. A combination of keys with expressions and a predicate cannot prove a match. Raw nodes and catalog identifiers stay in the query. |
| operator_family_member.go | Observes the exact B-tree family and the operator and member-slot premises in one PostgreSQL catalog read. |
| operator_family_change.go | Observes exact operator family namespace and role facts for PostgreSQL. |
| operator_family.go | Observes the exact PostgreSQL schema, access method kind and operator family identity. |
| drop_view.go | Observes exact DROP VIEW relation kind, normal rewrite and row-type column dependencies. |
| drop_view_set.go | Checks the ordered qualified DROP VIEW list in one catalog read and looks for covered dependencies outside the selection. Checks normal dependencies on view row types and their generated arrays. |
| destructive_references.go | Observes external foreign keys for the expanded TRUNCATE RESTRICT set and checks ordered partitioned ONLY eligibility and direct foreign-key and rewrite dependencies for DROP RESTRICT over exact target lists. Also checks external live columns using a selected ordinary table’s row type or its generated array under DROP RESTRICT. The CASCADE query follows referencing relations and partition constraint ancestry. It returns the number of distinct relations outside the expanded target set. |
| refresh_materialized_view.go | Reads relation kind, population and usable unique B-tree eligibility over all index attributes. |
| resolve_object.go | Resolves non-table database object metadata from PostgreSQL catalogs with schema-qualified ambiguity detection and privacy-safe attribute projection |
| resolve_object_test.go | Verifies object resolver behavior for all supported lookup types, statuses, sensitive attribute exclusion, and annotation target verification |
| query_access_conn_resolver.go | Thin caller-owned `*sql.Conn`-backed SchemaResolver adapter for same-session metadata resolution; no pool fallback |
| query_access_resolver_core.go | Private stateless PostgreSQL catalog core behind the conn adapter: relation/column SQL, scanning, lookup errors, relkind mapping, and foreign-table fail-closed policy |
| query_access_resolver_test.go | Conn-only behavior contract (relation kinds, errors, query order, foreign-table fail-closed) plus lifecycle and concrete-field coverage |
| query_access_conn_resolver_stub.go | Empty QueryAccessConnResolver struct for non-postgresql builds |
| query_access_conn_resolver_test.go | Adapter-specific conn lifecycle and concrete-field tests |
| query_access_conn_resolver_integration_test.go | PG17 Docker integration: same-backend-PID proof |
| effect_identity_session.go | Session-pinned `*sql.Conn` wrapper plus the shared `sqlQuerier`/`sqlEffectCatalog` catalog used by both the pinned connection and its REPEATABLE READ transaction; live resolution context capture (db/role/version/backend/search_path OIDs) |
| effect_identity_resolver.go | Facts-only `EffectIdentityResolver` adapter (shared operator/function/cast exact catalog lookup + dedicated atomic COUNT(integer_one) proof + TOCTOU gate) |
| effect_identity_resolver_test.go | Unit tests with fake pinned catalog (no live PG claim) |
| effect_identity_resolver_integration_test.go | Optional PG17 Docker integration (`-tags postgresql,integration`) |

## Exports

- `DefaultConnectTimeout`
- `ConnectionConfig`
- `OpenDBContext(ctx, config)`
- `OpenDB(config)`
- `Provider`
- `NewProvider(db *sql.DB)`
- `Provider.DetectDialect(ctx)`
- `Provider.FindSchemasForTable(ctx, table)`
- `Provider.LoadPlanEstimate(ctx, statement)`
- `Provider.ResolveObject(ctx, dialect, request)`
- `PinnedSession` / `NewPinnedSessionFromConn` / `PinSession` / `ErrSessionNotPinned`
- `EffectIdentityAdapter` / `NewEffectIdentityAdapter` (facts only; implements `ControlledEffectIdentityResolver`)
- `QueryAccessConnResolver` / `NewQueryAccessConnResolver` (conn-backed SchemaResolver; no `*sql.DB` field)
- `QueryAccessConnResolver.ResolveRelation(ctx, dialect, schema, name)`

## Effect identity (T7)

- Requires a **single pinned session** (`*sql.Conn` via `PinnedSession`). Do not run identity lookups on a multi-connection `*sql.DB` pool.
- Implements `ControlledEffectIdentityResolver`: `CaptureExecutionBoundContext` returns the pinned session's live resolution context so the application can set explicit Resolution on the request.
- Flow: application captures context → sets on request → capture live context → exact catalog lookup → re-capture live → `GateIdentityBatchAgainstLiveContext`.
- One catalog implementation (`sqlEffectCatalog`) serves both `PinnedSession` and the atomic REPEATABLE READ transaction; candidate resolution is shared, with the dedicated `COUNT(1)` lookup reserved for the atomic snapshot.
- Returns catalog **facts** only (OIDs, volatility, cast method, stamped database/server). Never `Trusted`, admission, or free-text errors on public Result JSON.
- Unqualified names walk ordered `NamespaceSearchOIDs`; never invent `pg_catalog.<name>` without path/context.
- Explicit schema skips search_path ranking only; still requires full session/db/role/server binding via gates.
- Arity-0 functions (e.g. count(*)) bypass `hasUnresolvedTypeKind` star check — no type OIDs needed.
- Exact `COUNT(1)` uses a dedicated session-bound `pg_proc`/`pg_type` catalog lookup for the `count(any)` aggregate inside the atomic resolution path; it never fabricates an operand OID or falls back to generic function overload resolution.
- T8 owns version-scoped manifest proof and admission promotion. Runtime integration is validated against the repo's **PostgreSQL 17** compose image; T2 research covered 14–17 for the closed manifest set, not as a multi-version CI claim for this adapter.

## Dependencies
- Upstream: `internal/application/audit`, `internal/application/queryaccess`
- Downstream: `database/sql`, `github.com/jackc/pgx/v5`, `github.com/jackc/pgx/v5/stdlib`, `internal/domain/spec`

## Update Rule
- If members/interfaces/dependencies change, update this file in same change.
