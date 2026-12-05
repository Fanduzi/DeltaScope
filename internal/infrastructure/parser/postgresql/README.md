# PostgreSQL Parser Module

Build-tagged PostgreSQL parser adapter for parser wiring and parser-neutral extractor handoff.

## Files

| File | Responsibility |
|------|---------------|
| parser.go | Parses PostgreSQL SQL text and classifies statements when built with the `postgresql` tag |
| extractor.go | Defines the PostgreSQL extracted-statement wrapper and extractor that populates normalized spec fields (column `NotNull`, `Default`, constraints) for ALTER TABLE ADD COLUMN statements |
| extractor_materialized_view_extension.go | Preserves exact PostgreSQL materialized-view extension identity and the add or remove action. |
| extractor_create_view_output.go | Retains exact alias order and determines output columns for bounded literal SELECT views. |
| extractor_check_literal.go | Derives bounded PostgreSQL CHECK literal facts without retaining literal text. |
| extractor_view_options.go | Retains exact PostgreSQL CREATE VIEW and ALTER VIEW option declarations and bounded value facts. Materialized-view storage declarations reuse `extractor_table_reloptions.go`. |
| extractor_table_reloptions.go | Retains private ordered table-option keys, namespaces, argument presence and bounded fillfactor/Boolean facts |
| parser_table_owner_postgresql_tag_test.go | Verifies exact private role names, session aliases and PUBLIC in ALTER TABLE OWNER TO |
| parser_bulk_tablespace_postgresql_tag_test.go | Verifies precise endpoints, ordered private role selections and NOWAIT in bulk ALTER TABLE |
| parser_foreign_key_targets_postgresql_tag_test.go | Verifies ordered exact foreign-key column lists, quoted identity, omission and catalog qualification |
| parser_constraint_build_postgresql_tag_test.go | Pins the authored USING INDEX flag and private exact index selection for constraint attachment |
| extractor_column_type_modifiers.go | Extracts signed literal TYPE modifier values from PostgreSQL AST nodes |
| parser_column_rename_traversal_postgresql_tag_test.go | Verifies exact column identity and private ONLY traversal for RENAME COLUMN |
| parser_column_type_destination_postgresql_tag_test.go | Verifies private exact TYPE destination components and array intent while preserving the existing type display |
| extractor_ddl_alter.go | Normalizes PostgreSQL ALTER TABLE (`extractAlterTableStmt`, `alterFromCmd`), ALTER INDEX (`extractAlterIndexStmt`), ALTER VIEW/MATVIEW (`extractAlterViewAction`), and bulk `ALTER TABLE ALL IN TABLESPACE` (`extractAlterTableMoveAllStmt`); retains target ONLY, compression/storage, `using_index`, DROP CONSTRAINT `if_exists`/`cascade`, index reloptions/attachment, key/INCLUDE members, and simple CHECK facts (`//go:build postgresql`). Non-table object alter/rename/define extractors and shared helpers live in `extractor_ddl_alter_{objects,helpers}.go` (issue #158) |
| extractor_ddl_alter_objects.go | Extracts PostgreSQL RENAME, SET SCHEMA, OWNER TO, GRANT/REVOKE, ALTER SEQUENCE/ENUM/DOMAIN/EXTENSION/TYPE/DEFAULT PRIVILEGES, and Define/Stats/Conversion/OpFamily/OpClass/Transform/AccessMethod DDL (`//go:build postgresql`), split from `extractor_ddl_alter.go` (issue #158) |
| extractor_ddl_alter_helpers.go | Provides AST conversion helpers for PostgreSQL alter/rename/owner/grant extraction — generated/identity/replica-identity clauses, constraint projections, role/collation/operator-family targets, and node-list name extractors (`//go:build postgresql`), split from `extractor_ddl_alter.go` (issue #158) |
| parser_constraint_target_postgresql_tag_test.go | Pins DROP constraint guard/CASCADE/RESTRICT/omission and exact quoted names without widening parser support |
| parser_constraint_build_postgresql_tag_test.go | Pins plain/reused-index PK and UNIQUE declarations, unnamed/quoted controls, and absence of the index-reuse marker on FK/CHECK |
| extractor_ddl_drop.go | Extracts PostgreSQL DROP/TRUNCATE DDL, retaining exact target order and private guard, traversal and identity options |
| extractor_column_tuning.go | Preserves STATISTICS DEFAULT versus literal and ordered SET/RESET column-option keys/value kinds; finite non-underflowing AST values only (true zero distinguished from rounding; subnormal/minimum-normal boundary stays unmodeled), never SQL-text fallback or quoted payload |
| parser_column_identity_postgresql_tag_test.go | Verifies separate private ALTER TABLE and ADD COLUMN guard bits, three-part table identities and exact decoded identifiers |
| parser_column_format_postgresql_tag_test.go | Pins exact authored compression method (including case/default), missing/unmodeled AST knownness, existing storage case retention and JSON privacy without SQL-text recovery |
| parser_column_tuning_postgresql_tag_test.go | Pins tuning/default/zero/bounds/duplicates/opaque/int-float and PG-versus-Go underflow facts, JSON privacy and DROP COLUMN IF EXISTS/CASCADE/RESTRICT knownness |
| extractor_column_transition.go | Preserves existing-column generation guards, mode counts, ordered sequence options, disallowed SET DEFAULT references, positional parameter presence at the root or in a direct COALESCE argument, and direct bool/int4 literal type without retaining parameter numbers, expression text or literal values |
| parser_column_transition_postgresql_tag_test.go | Pins guards, duplicate modes/options, START versus RESTART, signed int64 boundaries/overflow, unmodeled members, old JSON shape and D2 isolation |
| extractor_generation.go | Preserves lossless CREATE/ADD COLUMN generation declarations for bounded governance: repeated characteristics/options, signed int64 numeric options, NULL presence and scalar/array type proof; leaves legacy public projections unchanged and never retains expression bodies |
| extractor_generation_postgresql_tag_test.go | Pins generation seam, duplicates, int64 extremes/overflow, scalar/array/custom types and CREATE/ADD COLUMN parity |
| extractor_publication_change.go and extractor_subscription_change.go | Preserve ordered selectors and options for replication changes. Subscription ENABLE and DISABLE come from the AST Boolean. |
| extractor_text_search_change.go | Preserves text search object identities, ordered mappings and bounded simple dictionary declarations. |
| extractor_ddl_foreign.go | Preserves foreign object declarations, including exact wrapper routine targets and ordered option names and actions. Binds foreign-table statements to exact action and column identities. |
| extractor_sequence_change.go | Preserves exact sequence declaration and ownership options in AST order. |
| extractor_ddl_policy.go | Preserves exact policy relations, ordered roles and bounded predicates. |
| extractor_operator_change.go | Preserves operator signatures with exact qualified operands and explicit unary absence. Preserves ordered RESTRICT and JOIN options. |
| extractor_base_type.go | Preserves shell and base type actions, ordered options and bounded storage values. |
| extractor_create_range.go | Preserves the PostgreSQL range target, option order and qualified subtype. |
| extractor_alter_enum.go | Retains exact ALTER TYPE enum labels and recovers empty label presence from the parser JSON AST. |
| extractor_create_columns.go | Preserves exact duplicate and system column facts and qualified type targets from direct CREATE TABLE declarations. |
| extractor_create_expression.go | Captures bounded PostgreSQL DEFAULT, CHECK and generated expression refusals from the AST. |
| extractor_create_language.go | Extracts explicit HANDLER, INLINE and VALIDATOR identities with replacement and trust flags. |
| extractor_pg_grant.go | Captures ordered PostgreSQL privilege targets, columns, role selectors and modifiers. |
| extractor_ddl_create.go | Extracts CREATE column facts, including exact PostgreSQL `CREATE TABLE OF` source identities and column options. Preserves explicit storage settings, access methods and tablespaces. Preserves exact ordered primary and unique key and INCLUDE declarations. `columnFromDef` also supplies ADD COLUMN declarations through the shared generation extractor. Bare qualified persistent `PARTITION OF ... DEFAULT` declarations bind the distinct `create_default_partition` operation with only the authored destination and parent identities — no inherited members are synthesized; every other partition shape keeps the explicit `partitioning` unsupported boundary. Bare qualified persistent `PARTITION BY RANGE` roots whose named simple partition keys and table-level PRIMARY KEY/UNIQUE declarations are explicit bind the distinct `create_partitioned_table` operation — partition key member names stay private and no public indexes or ordinary CREATE TABLE shape are built; LIST/HASH, expression/opclass/collation keys, inline clauses and every other partition shape keep the explicit `partitioning` unsupported boundary. |
| extractor_helpers.go | Shared AST-to-spec conversion helpers, including multi-relation target lists |
| extractor_multi_target_postgresql_tag_test.go | Verifies PostgreSQL DROP TABLE and TRUNCATE extraction retains every named relation target |
| extractor_dml.go | Extracts PostgreSQL DML mentioned tables, MutationTargets, and bounded predicate facts used by the shared offline impact estimator |
| extractor_dml_postgresql_tag_test.go | Verifies literal/placeholder primary-key equality and conservative unknown predicate shapes |
| query_access.go | Extracts query access facts (read classification, relations, column references, output lineage, unproven effect reasons) from PostgreSQL AST |
| query_access_effect_candidates.go | Defines internal EffectCandidate facts and helpers collected during the complete effect traversal |
| query_access_effect_candidates_postgresql_tag_test.go | Verifies exact COUNT(1) statement envelopes and literal rejection |
| query_access_stub.go | Returns ErrPostgreSQLNotAvailable for query access extraction when built without the `postgresql` tag |
| parser_stub.go | Returns the PG-capable build guidance error when PostgreSQL support is not compiled in |

## Exports

- `Parser`
- `Result`
- `ExtractedStatement`
- `New()`
- `Parser.Parse(sql)`
- `QueryAccessExtractor`
- `QueryAccessExtractor.ExtractQueryAccess(ctx, sql, dialect, defaultSchema)`
- `QueryAccessFacts`
- `EffectCandidate` (internal-only; untrusted; not a public Result field)
- `EffectCandidateKind`
- `OperandKindHint`
- `RelationFacts`
- `ColumnRefFacts`
- `OutputFacts`
- `UnresolvedFacts`

## Dependencies
- Upstream: `internal/application/audit`, `internal/application/queryaccess`
- Downstream: `github.com/pganalyze/pg_query_go/v6`, `google.golang.org/protobuf`, `internal/domain/spec`, `internal/domain/queryaccess`

## Notes
- Query Access `EffectCandidate` values are **internal-only and untrusted**: they are resolver inputs (kind, ordinal, name path, arity, operand kind hints, aggregate/window/filter/cast flags), not a trust root. They must not be copied into `domain.Result`, reason codes, or SDK/CLI/HTTP JSON. Public outputs continue to use only bounded `unproven_*` reason codes. Structural `AND/OR/NOT` is not a catalog candidate.
- `QueryAccessFacts.ExactCountIntegerOneStatement` is a parser-only envelope fact; it is true only for one unqualified `COUNT(1)` target over one schema-qualified relation with no query modifiers, joins, subqueries, set operations, or relationless form.
- The extractor populates `CONSTR_NOTNULL` and `CONSTR_DEFAULT` constraints on `ALTER TABLE ADD COLUMN` into the normalized spec column fields, enabling rules that depend on these facts.
- The extractor normalizes advanced PostgreSQL `CREATE INDEX` forms (partial, expression, INCLUDE, non-btree access methods) into coarse `spec.Index` facts. DeltaScope does not render or semantically analyze predicate SQL or expression SQL. For one non-concurrent plain key with an explicit two-part operator class it binds a private `PGIndexOpclassTarget`. Outside the plain secondary index shape, a parameterless form retains only a boolean that marks extra clauses as unproved. When authored key parameters are present only plain secondary shapes retain just parameter presence, the authored index name and the guard — never parameter names or values.
- The extractor normalizes `ALTER TABLE SET SCHEMA` (dispatched via `AlterObjectSchemaStmt`), `OWNER TO`, named trigger enable/disable, trigger ALL/USER enable/disable, `REPLICA IDENTITY` (DEFAULT/FULL/NOTHING/USING INDEX), and partition attach/detach into `spec.Alter` actions. Trigger ALL/USER variants carry `Options["trigger_scope"]` instead of a trigger name. `REPLICA IDENTITY` variants carry `Options["identity"]` and optionally `Options["index"]`. DeltaScope does not perform live validation of trigger state or replica identity index validity.
- The extractor normalizes schema, sequence, and materialized view create/drop lifecycle forms into `spec.DDL` with `ObjectName` / `ObjectType`. `CREATE SCHEMA name` / `CREATE SCHEMA IF NOT EXISTS name` normalize to `create_schema` with `ObjectType="schema"`. `CREATE SCHEMA AUTHORIZATION` returns unsupported with feature `create_schema_authorization`. `CREATE SCHEMA` with nested schema elements returns unsupported with feature `create_schema_nested_objects`. Sequence numeric values and materialized view query semantics are not interpreted. `REFRESH MATERIALIZED VIEW` is normalized with `concurrently` and `with_no_data` coarse facts. DeltaScope does not verify unique-index requirements for concurrent refresh or analyze materialized view query SQL.
- The extractor normalizes PostgreSQL enum type lifecycle DDL (`CREATE TYPE ... AS ENUM`, `ALTER TYPE ... ADD VALUE`, `DROP TYPE`) into `spec.DDL` with `ObjectName` / `ObjectType` and coarse options (`type_kind`, `labels`, `action`, `value`, `if_not_exists`, `placement`, `neighbor`, `if_exists`, `cascade`). Composite type creation (`CREATE TYPE ... AS (...)`) normalizes as `create_type` with `type_kind=composite`, `attributes`, and `attribute_names`. Composite `ALTER TYPE ... RENAME TO` normalizes as `alter_type` with `action=rename`. Composite `ALTER TYPE ... SET SCHEMA` normalizes as `alter_type` with `action=set_schema`. Composite attribute actions (`ADD/DROP/ALTER ATTRIBUTE`, `RENAME ATTRIBUTE`) return explicit unsupported details with stable feature names (`alter_type_add_attribute`, `alter_type_drop_attribute`, `alter_type_alter_attribute_type`, `alter_type_rename_attribute`). DeltaScope does not inspect live type dependencies or enum usage.
- The extractor normalizes PostgreSQL domain lifecycle DDL (`CREATE DOMAIN`, `DROP DOMAIN`, `ALTER DOMAIN`) into `spec.DDL` with operations `create_domain`, `drop_domain`, and `alter_domain`. Create domain options include `type_kind=domain`, `base_type`, `not_null`, `has_default`, `has_check`, and `constraint`. Alter domain options include `action` (set_default, drop_default, set_not_null, drop_not_null, add_constraint, drop_constraint, validate_constraint, rename), `constraint`, `new_name`, `not_null`, `has_default`, and `has_check`. Drop domain options include `if_exists` and `cascade`. DeltaScope does not render DEFAULT or CHECK expression text or perform live dependency validation.
- The extractor normalizes PostgreSQL extension lifecycle DDL (`CREATE EXTENSION`, `DROP EXTENSION`, `ALTER EXTENSION UPDATE`, `ALTER EXTENSION SET SCHEMA`) into `spec.DDL` with operations `create_extension`, `drop_extension`, and `alter_extension`. Create extension options include `if_not_exists`, `schema`, `version`, and `cascade`. Drop extension options include `if_exists` and `cascade`. Alter extension update options include `action=update` and `version`. Alter extension set schema options include `action=set_schema` and `new_schema`. Member mutation (`ALTER EXTENSION ... ADD/DROP member`) returns explicit unsupported details with stable feature names (`alter_extension_add_member`, `alter_extension_drop_member`). DeltaScope does not inspect live extension dependencies or catalog membership.
- The extractor normalizes PostgreSQL table privilege DCL (`GRANT ... ON TABLE`, `REVOKE ... ON TABLE`) for ordinary single-table forms into `spec.DDL` with operations `grant_table` and `revoke_table`. Options include `privileges` (CSV), `all_privileges` (when `ALL PRIVILEGES` is used), `grantees` (CSV), `schema`, and `cascade` (revoke with `CASCADE`). Deferred forms return explicit unsupported details: `grant_all_tables_in_schema` for `ALL TABLES IN SCHEMA`, `grant_table` for non-table object types (e.g. sequences), `grant_role` for role membership (`GRANT role TO role`), and `alter_default_privileges` for `ALTER DEFAULT PRIVILEGES`. DeltaScope does not inspect live grant state or resolve wildcard privilege expansion.
- The extractor normalizes PostgreSQL function and procedure lifecycle DDL (`CREATE FUNCTION`, `CREATE OR REPLACE FUNCTION`, `DROP FUNCTION`, `CREATE PROCEDURE`, `DROP PROCEDURE`) into `spec.DDL` with operations `create_function`, `drop_function`, `create_procedure`, and `drop_procedure`. Create function options include `replace` (when `OR REPLACE` is used), `security_definer` (`"true"` or `"false"` from the `SECURITY` defelem), and `schema` for schema-qualified names. Drop function/procedure options include `if_exists`. Function body, language, and argument types are not interpreted. DeltaScope does not inspect live function state or dependency graphs.
- The extractor normalizes PostgreSQL advanced view lifecycle DDL (`CREATE OR REPLACE VIEW`, `CREATE TEMP VIEW`, `CREATE VIEW ... WITH CHECK OPTION`, `ALTER VIEW ... RENAME TO`, `ALTER VIEW ... SET SCHEMA`, `DROP VIEW ... CASCADE`) into `spec.DDL` with operations `create_view`, `alter_view`, and `drop_view`. Create view options include `replace`, `temporary`, `check_option`, and `check_option_scope` (local/cascaded). Alter view options include `action` (rename_view, set_schema), `new_name`, and `new_schema`. Drop view options include `cascade` and `if_exists`. DeltaScope does not inspect live view definitions or dependency graphs.
- The extractor normalizes PostgreSQL annotation DDL (`COMMENT ON`, `SECURITY LABEL`) into `spec.DDL` with operations `comment_on` and `security_label`. Options include `target_type` (table, view, etc.), `target_name`, `is_null` (true/false), and `provider` (for security labels). Comment text and security label text are never stored in normalized specs. DeltaScope does not inspect live comment or label state.
- The extractor normalizes PostgreSQL event trigger DDL (`CREATE/ALTER/DROP EVENT TRIGGER`) into `spec.DDL` with operations `create_event_trigger`, `alter_event_trigger`, and `drop_event_trigger`. Options include `event` (ddl_command_end, etc.), `function` (name only, no body), `action` (enable/disable/rename/enable_replica/enable_always), `new_name`, and `if_exists`. Function bodies are never stored. DeltaScope does not inspect live event trigger state.
- The extractor normalizes PostgreSQL rewrite rule DDL (`CREATE/ALTER/DROP RULE`) into `spec.DDL` with operations `create_rule`, `alter_rule`, and `drop_rule`. Options include `table` (target relation), `event` (insert/update/delete/select), `action` (rename), `new_name`, and `if_exists`. Rule action/query bodies are never stored. DeltaScope does not inspect live rule state.
- The extractor preserves every relation named by PostgreSQL `DROP TABLE` and `TRUNCATE` in `DDL.Targets` (with `DDL.Table` kept as the first target) so the shared table denylist rule checks each target regardless of position.
- This adapter only establishes the parser seam and normalized statement extraction.
- Rich PostgreSQL statement extraction continues to expand across phases.

## Update Rule
- If members/interfaces/dependencies change, update this file in same change.
