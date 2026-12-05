# Domain DDL Rule Module

Expanded DDL rule catalog for create-table governance, table options/object shape, and action-level alter restrictions.

In file-backed audits, the ALTER merge rule locates the second matching ALTER. The PostgreSQL `NOT VALID` rule locates the constraint declaration when validation is still owed at the end of the batch.

PostgreSQL uses `COMMENT ON`, so the inline comment rules apply only to MySQL and TiDB. The default rule exempts allocated and generated values, including PostgreSQL serial types. Only the 64-bit serial forms satisfy the bigint primary-key rule. PostgreSQL ADD COLUMN rewrite review skips literal defaults and treats unclassified defaults conservatively.

## Files

| File | Responsibility |
|------|---------------|
| view_lifecycle_rules.go | Evaluates first-path view target, source and effective DEFINER security with independent evidence and authored-root locations; option-specific rules remain deferred |
| common.go | Shared DDL rule IDs plus parser-neutral alter matching (including add-index actions), standalone DDL action matching, explicit-change, rename, standalone rename-name extraction, option, target-type-family, alter-index projection helpers, the T09 unified declared-index accessors (`declaredIndexes` joining `DDL.Indexes` with standalone `create_index` actions, `alterAddedIndexSyntaxByKind` separating index syntax from constraint syntax with a dialect gate, and subject-name selectors resolving index names through `Definition`/`OldName` fallback), the `indexPlainComparable` plain-key premise shared by the three pair-comparison rules (any expression, prefix, descending, direction-unknown, unmodeled, predicate, included-column, GLOBAL, or unmodeled-option member disqualifies — direction-withheld expression members stay non-plain rather than silently comparable), plus the left-prefix pairing truncation guard that reads a member set whose `KeyParts` outnumber its `Columns` projection as partially modeled and attributes the `target_table.indexes.key_parts` gap instead of answering on the truncated prefix, the shared `lifecycleIndexGap` publisher emitting `unknown_table_state` evidence gaps on unprovable existing index sets or on a vouched pairing where *either* side carries a non-plain member — the column-name pairing shape alone cannot answer the plain-key comparison (T10-R2: declared non-plain members count the same way since product normalization can collapse a declared form into a plainer stored shape) — plus `declaredComparisonGap`, the create-table analogue pairing two different declarations inside one CREATE TABLE so an applicable pair carrying a non-plain member reports the same attributable gap instead of a silent pass (`target_table.indexes.key_parts`), and `projectObjectMetadata` for projecting `spec.Metadata.Objects` validation state into finding metadata maps, including pinned Milestone 4 create-table superset IDs and `hasColumnConstraint` helper for column-constraint checks. T10-R6 makes the duplicate and unique-overlap pairings tri-state — an otherwise-applicable pair blocked by a withheld `IndexKindUnknown` candidate reports the bounded `target_table.indexes` gap instead of silently passing (kind truth lives on the member, not its key parts), while fully comparable pairs and proven members answer normally (issue #89 T10-R6). T11-R2 extends the shared ordered-column premise: `statementColumnDecls` folds same-statement column actions in authored order (MySQL evaluates the key action against the effective statement-local declaration — an `ADD` supplies a member the pre-state never had, a `MODIFY` supplies the new definition, a `CHANGE`/`RENAME` carries the prior name's proven facts under the new spelling — the pass-through returns a copy rebound to the new member name so findings attribute the effective column, never the pre-state's old spelling, and the provider object is never mutated; TiDB validates every action against the pre-state so any touched member is undecidable — both probed natively), and `orderedColumnFact` returns a tri-state verdict — resolved / proven-absent (the native refusal, no gap) / undecidable (the bounded `target_table.columns` gap) — shared verbatim by Evaluate and EvidenceGaps (issue #90 T11-R2 group A) |
| common_test.go | Verifies richer alter helper boundaries and future alter rule IDs remain stable |
| config.go | Parses policy params for DDL rule constructors, including normalized string-list, structured naming requirements, and bounded integer helpers for upcoming alter semantics |
| table_rules.go | Implements table comment and table name rules |
| primary_key_rules.go | Implements primary-key presence and column-count rules — `ddl.table.primary_key.columns.max_count` counts the produced primary key on both paths: CREATE `DDL.PrimaryKey` and ALTER `add_constraint` (MySQL/TiDB via the produced index definition or `alter.Constraint`, PostgreSQL via the options vocabulary) — issue #90 T11 CREATE/ALTER parity |
| primary_key_semantic_rules.go | Implements bigint/unsigned/auto-increment/not-null primary-key semantic rules on both declaration paths: CREATE TABLE reads its structured column specs, while `ALTER TABLE ... ADD PRIMARY KEY(cols)` resolves the declared member names against the statement's ordered column facts (MySQL/TiDB `alter.Index`/`alter.Constraint` payloads and PG options alike) — a proven violating type finds its blocker, a proven-absent member is the native refusal, an undecidable member-column fact owes `target_table.columns` as an evidence gap, and a name-only stub is never read as a known type (issue #90 T11-R1/R2) |
| column_rules.go | Implements table-column count and column-level governance rules |
| audit_column_rules.go | Implements audit timestamp column rules |
| identifier_rules.go | Implements create-table identifier-pattern, reserved-keyword, and reusable naming-governance primitives for prefix/suffix/contains checks, with T09 appliesTo coverage extending `ddl.index.name.pattern.require`/`ddl.index.name.keyword.forbid` to standalone `CREATE INDEX` index-subject names, the T11 foreign-key subject selector covering ALTER `add_constraint` declarations on both paths (`alter.Constraint.Name` for MySQL/TiDB — a bare `ADD FOREIGN KEY` authors no name and produces no subject; `alter.Name` for PostgreSQL), and the T12 CHECK subject selector covering ALTER `add_constraint` CHECK declarations (`alter.Constraint.Type=="check"` names not already judged via `DDL.Constraints`) plus the T12-R1 extension to inline CHECK members carried on `alter.Constraints` (column-payload declarations deduplicated against names already judged on the other paths) — issue #91 T12/R1 |
| index_rules.go | Implements index column-count, prefix, suffix, contains, exact-duplicate, left-prefix redundancy, and unique-overlap rules over the T09 unified declared-index set — create-table `DDL.Indexes` and standalone `CREATE INDEX` actions share one vocabulary, lifecycle candidate sets combine provider-snapshot members with statement-declared additions, the three pair comparisons share the `indexPlainComparable` premise so a non-plain or insufficiently-known member on either side suppresses the pair, and unprovable existing sets — a vouched set whose non-plain member could have paired with a declared index, or an applicable declaration-vs-declaration pair inside CREATE TABLE carrying a non-plain member — emit `unknown_table_state` evidence gaps instead of fabricated clean results |
| type_family_rules.go | Implements create-table type-family, char-length, and charset/collation rules |
| alter_rules.go | Implements action-level ALTER TABLE restriction rules plus approved standalone DDL action reuse for PostgreSQL DROP INDEX, with T09 standalone detection driven by the operation rather than table-nil shape so `ddl.alter.drop_index.forbid`/`ddl.alter.rename_index.forbid` reach standalone `DROP INDEX`/`ALTER`-less index actions with names resolved through `Definition`/`OldName` fallback |
| partition_rules.go | Implements the T13 destructive-partition rules for MySQL/TiDB: `ddl.alter.drop_partition.forbid` and `ddl.alter.truncate_partition.forbid` are default blockers firing on the authored action (one finding per named partition, `TRUNCATE PARTITION ALL` carries `all_partitions` and no `partition` key; a `forbid:false` param disarms), and `ddl.alter.exchange_partition.warn` is a default warning carrying `exchange_table`/`exchange_schema`/`validation` — rules are independent of metadata availability and native executability, partition-member existence is never statically proven (issue #92 T13) |
| partition_rules_test.go | Verifies the T13 partition rules: per-partition and ALL-finding shapes, both-sided exchange metadata with effective validation, dialect binding (MySQL+TiDB, silent on PostgreSQL), forbid disarm, registration, and defaults (issue #92 T13) |
| partition_applicability_rules.go | Implements the T13-R1 metadata-bounded applicability rules for MySQL/TiDB — separate from the AST risk rules: `ddl.alter.{drop,truncate,exchange}_partition.applicability` bind the primary's observed partitioned state and partition method (1505 on a known-plain table; 1512 for hash/key-family DROP; a partitioned primary with an unobserved method owes the type gap); `ddl.alter.{drop,truncate,exchange}_partition.target` bind the observed member set against each named partition (1507/1735, `ALL` consumes no member name); and `ddl.alter.exchange_partition.counterpart` binds counterpart existence (1146), partitioned state (1732), the bounded column-sequence/PK-identity compare (1736), and — MySQL only — the observed engine-label equality (1497; TiDB normalizes the ENGINE label in the catalog so the dimension is not consumed there). T13-R2 corrections: column compare normalizes effective types (integer display widths and defaulted CHAR/DECIMAL/BIT lengths are not mismatches — `INT(10)` vs `INT(11)` exchange pairs archived executing on 5.7/8.0 in p12), the PK premise honors the proven-absence contract (a vouched `PrimaryKey=nil` is never reopened by `ConstraintsUnknown`), Evaluate and `EvidenceGaps` share one `exchangeComparisonFacts` walk so findings and gaps can never disagree on the premise, and each enabled target rule independently owes `target_table.partitioned`/`target_table.partitions` for what it consumes. T13-R3 corrections: the faithful-base normalizer folds DECIMAL/NUMERIC spellings to effective `base(M,D)` parameters (bare ≡ `(10,0)`, one parameter ≡ `(M,0)` — pairs archived executing on 5.7/8.0 in p12; a spelling the bounded parser cannot project owes the column fact rather than choosing a verdict), and `primaryKeyIdentityFacts` separates presence from member-sequence proof — `PrimaryKeyUnknown` outranks a residual pointer the ordered-state unvouch leaves attached, and a proven-present placeholder with unobserved members owes the `*_table.primary_key` fact instead of comparing nil against a real member list (issue #92 T13-R1/R2/R3) |
| partition_applicability_rules_test.go | Verifies the T13-R1 applicability rules: partitioned/type/member/counterpart proven-refusal cells, unknown-vs-known-absent-vs-observed-empty three-state handling, gap ownership per consumed fact, ALL-form member exemption, dialect gating, registration, and defaults (issue #92 T13-R1) |
| partition_applicability_rules_t13r2_test.go | Verifies the T13-R2 remediation cells: effective-type comparison (sentinel lengths and integer display widths never fabricate 1736, real mismatches still block), proven-PK-absence honored alongside `ConstraintsUnknown`, Evaluate/EvidenceGaps sharing one comparison premise, per-side engine gaps on MySQL with the TiDB exemption, and independent target-rule gap ownership for unvouched/unobserved/member-unknown states (issue #92 T13-R2) |
| partition_applicability_rules_t13r3_test.go | Verifies the T13-R3 remediation cells: DECIMAL/NUMERIC effective-parameter folding (`DECIMAL(12)` ≡ `DECIMAL(12,0)`, bare ≡ `(10,0)`, unsigned variants; declared-vs-catalog spelling channels) with real scale/precision/signedness controls still refusing, unnormalizable faithful spellings owing the column fact instead of a fabricated 1736, `PrimaryKeyUnknown` outranking a residual pointer on either side, and presence-vs-member proof separation (proven-present placeholders owe member facts while proven presence-vs-absence still blocks independently) (issue #92 T13-R3) |
| partition_topology_rules.go | Implements the T14 partition-topology and maintenance rules for MySQL/TiDB in three layers (issue #93): eleven governance rules — `ddl.alter.{reorganize,add,coalesce}_partition.warn`, `ddl.alter.partition_by.warn`, `ddl.alter.remove_partitioning.warn`, `ddl.alter.{rebuild,optimize,repair}_partition.warn`, `ddl.alter.check_partition.warn` (default notice — the action is a read-only status report), `ddl.alter.import_partition_tablespace.warn`, and `ddl.alter.discard_partition_tablespace.forbid` (default blocker — a member's tablespace file is dropped) — firing on the authored action independent of metadata; nine applicability rules bind the observed partition state to the natively probed refusal classes (non-partitioned target 1505, `PARTITIONS n` on range/list 1492, member-count overflow 1499, coalesce on range/list 1509 or `n ≥ members` 1508, provably-invalid declared PARTITION BY bounds 1493-class, TiDB hash/key-method reorg 8200, non-consecutive reorg sources 1519 on MySQL vs 8200 on TiDB, bound violations 1520 vs TiDB 1493, name collision 1517) — where the natively-probed soft-fail classes (non-partitioned or missing member under `check`/`optimize`/`repair` → rc=0 status-table rows) emit warning findings with `soft_fail`/`member_absent` metadata, never fabricated hard refusals; and eight `.target` rules bind the observed member directory against named members (missing member 1507 on rebuild, 1735 on discard/import, soft-fail warnings on check/optimize/repair). Every enabled metadata-bounded rule independently owes `target_table.partitioned`/`target_table.partition_type`/`target_table.partitions` evidence gaps for the facts it consumes — disabling the rule removes the policy judgment, not the aspect or gap accounting; range bound checks fire only when every relevant bound is comparable literal/MAXVALUE (uncomparable bounds owe gaps rather than guessing a verdict), and `instance.product` gates dialect-bound refusal codes. T14-R1 moves the declared-form contract onto applicability: same-batch duplicate member names refuse 1517 (case-insensitive) on ADD/REORGANIZE/PARTITION BY, authored counts are judged in `uint64` (ADD `PARTITIONS 0`→1514 on MySQL hash|key, `COALESCE 0`→1515, over-8192→1499) so `MaxInt64`/`MaxUint64` inputs cannot wrap past the bound, RANGE COLUMNS bounds keep per-item MAXVALUE positions, string bounds stop byte-comparing (unproven collation domains emit no verdict), LIST overlap is tri-state (expression items unproven, never disjoint-by-default), the ADD non-increasing bound carries 1493 while REORGANIZE keeps 1520, the MyISAM engine gate refuses DISCARD/IMPORT with 1031 (unobserved engine owes `target_table.engine`), OPTIMIZE metadata records the InnoDB-observed whole-table rebuild/re-analyze scope, and the six TiDB vendor-refused maintenance actions share one vendor gate — governance rules never mint a finding on a vendor-refused statement (issue #93 T14-R1). T14-R2 restores the frozen ownership split: `add_partition.target` again owns the observed-directory bound contract (RANGE non-increasing 1493, post-MAXVALUE tail 1481, provable LIST duplication 1495) while applicability keeps only the declared-form duties (1492 form, 1499 overflow, 1517 same-batch duplicates); both consume the shared `spec.LessThanPairOutcome`/`spec.InBoundsOverlap` adjudication so `Evaluate` and `EvidenceGaps` agree, undecidable comparisons surface as `unknown_table_state` gaps on the owning rule (catalog shells missing rows, string bounds, PARTITION BY declared bounds), and OPTIMIZE's scope wording is conditional when the engine fact is unproven (issue #93 T14-R2) |
| alter_online_ddl_rules.go | Implements the T15 online-DDL, table-option, maintenance, and charset-conversion rules for MySQL/TiDB (issue #94): `ddl.alter.online_ddl.applicability` (blocker) emits the statement-level proven refusal `OnlineDDLOutcomeFor` returns — unknown ALGORITHM 1800, INSTANT below the per-action version floor, INSTANT+explicit LOCK 1221, COPY+LOCK=NONE 1846, TiDB INSTANT 1846 — plus the `alter_table.online_ddl` unproven aspect for missing version/engine premises; `ddl.alter.online_ddl.warn` (warning) marks combinable-but-risky cells (COPY rebuild, EXCLUSIVE lock, INPLACE non-trivial rebuild); `ddl.tidb.alter.compat_options.notice` (notice, one finding per statement) records TiDB silently-accepted `ALGORITHM=`/`LOCK=`/option declarations instead of copying MySQL algorithm semantics; `ddl.alter.rebuild.warn` (warning) flags ORDER BY and FORCE as data-order/full-rebuild declarations — TiDB FORCE is vendor-refused so the warn stays silent there; `ddl.alter.keys_toggle.notice` (notice) marks ENABLE/DISABLE KEYS (MyISAM-only effective); `ddl.alter.charset_conversion.applicability` (blocker) refuses proven cells (TiDB latin1/utf8 8200) while `ddl.alter.charset_conversion.warn` (warning) flags accepted conversions as full-table rewrites; `ddl.alter.table_option.applicability` (blocker) refuses `key_block_size` on a non-COMPRESSED InnoDB table (probed 1478) when engine+row_format facts are proven; `ddl.alter.table_option.warn` (warning) flags accepted-but-risky declarations (`compression`/`encryption`/`tablespace`/accepted `key_block_size`/`insert_method`). Applicability rules owe `target_table.engine`/`target_table.row_format`/`target.version` gaps only for the facts they consume; rule-off configurations change findings, never state conclusions |
| ttl_rules.go | Implements the TiDB-only TTL warning `ddl.tidb.ttl.warn`: a proven enabled CREATE/ALTER TTL declaration warns as an automatic-cleanup risk; OFF, REMOVE TTL, atomic mixed-action refusals, proven no-TTL transitions, and unmodeled/unproven declarations stay silent, while missing ordered TTL facts emit bounded evidence gaps |
| placement_rules.go | Implements the TiDB-only placement rules (issue #99 T20): `ddl.tidb.placement.warn` warns once per applied named binding occurrence (member defs included; `= DEFAULT` unbinds, proven refusals, and unproven premises stay silent — T20-R4 every collected record, not the first named binding); an applied bind/policy-ALTER additionally emits a `placement_policy.topology` evidence gap while `Metadata.PlacementTopology` is unread, and unproven catalog premises emit bounded `placement_policy.*` gaps. `ddl.tidb.placement.exists.require` (blocker, T20-R3) owns the catalog premise and emits one blocker per refused named binding occurrence carrying schema/table/partition identity (T20-R4): proven-absent policy references, proven-bound drops, and create-on-existing refuse as blockers, while unvouched catalog/bound-target facts gap per premise — IF EXISTS/OR REPLACE disarmed forms and DEFAULT unbinds carry no premise. Findings carry only bounded identities (policy name, target kind), never constraint bodies |
| database_lifecycle_rules.go | Implements MySQL/TiDB database lifecycle rules: create-database notice, drop-database warning |
| database_lifecycle_rules_test.go | Verifies MySQL/TiDB database lifecycle rules with positive, negative, cross-dialect, registration, and defaults coverage |
| mysql_tidb_lifecycle_rules.go | Implements MySQL/TiDB standalone lifecycle notices plus create-index notice reuse for normalized ALTER add-index actions, with normalized object-identifier messages; T21-R1 adds an optional shared-outcome adjudication hook the three sequence notices ride — bound proven refusals and guard no-ops suppress the success claim, bound applicable and unproven targets keep bounded declarative-intent wording per member, and unbound dialects keep the legacy generic path (issue #100); T27 extends the family to all six stored-routine operations — `ddl.create_procedure.notice`, `ddl.alter_procedure.notice`, `ddl.drop_procedure.notice`, `ddl.create_function.notice`, `ddl.alter_function.notice`, `ddl.drop_function.notice` — fired on the normalized routine op with `object_type` procedure/function (issue #106); T29 adds `ddl.create_trigger.notice`/`ddl.drop_trigger.notice` on the normalized trigger op with `object_type` trigger (issue #108); T30 adds `ddl.create_event.notice`/`ddl.alter_event.notice`/`ddl.drop_event.notice` on the normalized event ops with `object_type` event (issue #109) |
| mysql_stored_object_rules.go | Checks visible MySQL trigger and event conflicts, ordering groups and rename identities. |
| trigger_order_rules.go | Implements the T29 trigger ordering version rule (issue #108): `ddl.create_trigger.ordering.version.require` (MySQL only) gates `FOLLOWS`/`PRECEDES` clauses through `spec.TriggerOrderVersionSupport` — ordering is a MySQL 5.7.2+ feature, so a known-incompatible target version produces a determined blocker carrying `ordering`/`sibling_trigger`/`minimum_supported_version` metadata while a missing target version owes the explicit `missing_target_version` evidence gap (`required_facts: [target.version]`) rather than passing silently |
| postgresql_constraint_target_rules.go | Checks exact PG17 VALIDATE, deferrability and DROP targets. DROP RESTRICT checks direct foreign-key dependencies on ordinary-table primary and unique constraints. DROP checks inherited CHECKs and ONLY on a partitioned CHECK parent with children |
| postgresql_constraint_target_rules_test.go | Pins kinds/absence/guards, missing/ambiguous/stale/version/identity facts, dialect controls, configured defaults, no-op notices, privacy, cancellation and exact PG PK matching versus MySQL/TiDB case folding |
| postgresql_constraint_migration_rules.go | Default-on PG ALTER FK initial-validation and PK index-build warnings over explicit NOT VALID/USING INDEX facts; silent arms and bounded missing-fact gaps are separate from target legality or execution claims |
| postgresql_constraint_migration_rules_test.go | Pins both declaration modes, unknown/missing facts, per-action warning+gap coexistence, nil/wrong-dialect/action controls, cancellation, configured levels/disabled registration and UNIQUE index-reuse silence |
| postgresql_column_format_rules.go | Approved default-on PG17 STORAGE/COMPRESSION blockers over exact fresh user/system targets, actual typstorage and observed lz4 enum; method case/default controls, attributable gaps, no rewrite/execution simulation |
| postgresql_column_format_rules_test.go | Pins declaration/type/default/case/Unicode-lookalike, lz4 known/false/unknown, missing/system/quoted/stale/scope/privacy/cancellation arms |
| postgresql_system_column_rules_test.go | Red-to-green shared D5/D6 system applicability, unknown directory gaps, guard non-no-op and suppression of inapplicable deletion/clamp advice |
| postgresql_column_traversal_test.go | Pins inherited, partition-key and parent-only refusals and stale evidence for DROP and RENAME |
| postgresql_column_tuning_rules.go | Three approved PG17 statistics/options rules; shared exact user/system target and guard checks drive the existing DROP COLUMN rule and conditional advice. The blocker also checks observed direct PostgreSQL dependencies under RESTRICT. M3-T2 (#160) additionally answers DROP COLUMN from `snapshot.Prospective && PGProspectiveColumnsKnown` for a single unguarded-by-table ALTER: exact present columns succeed, absent columns refuse or no-op under `IF EXISTS`, system names stay inapplicable, and a false-CASCADE drop with `PGProspectiveDropDepRisk` owes `column.pg_dependencies` |
| postgresql_column_tuning_rules_test.go | Pins statistics bounds/DEFAULT/clamp, finite options/duplicates/RESET/unknown/privacy, exact DROP guards/catalog/version/freshness and independent forbid behavior |
| postgresql_create_columns_rules.go | Checks PostgreSQL 17 duplicate and system column names and bounded type eligibility. |
| postgresql_create_inheritance_rules.go | Checks qualified PostgreSQL 17 INHERITS parent resolution and relation eligibility in native order. |
| postgresql_create_default_partition_rules.go | Checks proved PostgreSQL 17 catalog refusals for bare qualified `PARTITION OF ... DEFAULT`; a guard on an existing destination skips the parent check, and a free slot still leaves the inherited definition unverified. |
| postgresql_create_foreign_key_rules.go | Checks PostgreSQL 17 direct CREATE TABLE foreign keys with exact referenced table, column and key facts. |
| postgresql_create_expression_rules.go | Checks PostgreSQL 17 expression AST refusals and creation guard precedence. |
| postgresql_create_key_rules.go | Checks direct PostgreSQL CREATE TABLE primary and unique declarations against exact destination facts; on `create_partitioned_table` RANGE roots also checks exact partition-column coverage (INCLUDE never satisfies a key) and leaves covered keys a partition-definition gap rather than full proof. |
| postgresql_create_storage_rules.go | Checks qualified PostgreSQL 17 CREATE TABLE storage targets and shares bounded heap reloption validation with ALTER TABLE. |
| postgresql_create_typed_rules.go | Checks PostgreSQL 17 qualified CREATE TABLE OF destination guards, type eligibility and authored column option names. |
| postgresql_create_commit_rules.go | Checks PostgreSQL 17 qualified creation namespace, guard and ON COMMIT eligibility. |
| postgresql_create_like_rules.go | Checks PostgreSQL 17 qualified CREATE TABLE LIKE source and destination premises. |
| postgresql_create_view_output_rules.go | Checks exact PostgreSQL 17 view creation targets and literal replacement output compatibility. |
| postgresql_view_default_rules.go | Checks ordinary PostgreSQL view default targets and disallowed expression references. |
| postgresql_materialized_view_extension_rules.go | Checks PostgreSQL 17 materialized-view source and installed extension premises. |
| postgresql_materialized_view_options_rules.go | Checks PostgreSQL 17 materialized-view SET/RESET targets and supported storage options. |
| postgresql_alter_view_options_rules.go | Checks PostgreSQL 17 ordinary-view SET/RESET targets and option declarations. |
| postgresql_view_owner_rules.go | Checks PostgreSQL 17 view OWNER TO source, guard and role premises. |
| postgresql_view_namespace_rules.go | Checks PostgreSQL 17 view and materialized-view rename and schema-move targets and namespace collisions. |
| postgresql_create_schema_target_rules.go | Checks observed PostgreSQL 17 schema destination and owner facts. |
| postgresql_collation_change_rules.go | Checks qualified PostgreSQL 17 collation rename, namespace and owner premises. |
| postgresql_policy_change_rules.go | Checks exact PostgreSQL policy changes and rename occupancy and bounded predicate clauses. |
| postgresql_sequence_change_rules.go | Checks PostgreSQL 17 sequence declarations, bounds, guards, ownership and namespace changes. |
| postgresql_collation_refresh_rules.go | Checks qualified PostgreSQL 17 collation refresh targets and supported version presence facts. |
| postgresql_index_include_rules.go | Checks PostgreSQL 17 CREATE INDEX INCLUDE targets, method support and column eligibility. |
| postgresql_index_opclass_rules.go | Rejects a proved missing operator class, proved scalar input mismatch, or proved absent key-parameter support for a qualified PostgreSQL 17 plain index key; unproved clauses on a parameterless candidate leave an `index.opclass_shape` gap without a catalog lookup; an occupied IF NOT EXISTS skips only the parameter check. |
| postgresql_index_destination_rules.go | Checks PostgreSQL 17 ALTER INDEX rename and tablespace premises. |
| postgresql_index_options_rules.go | Checks PostgreSQL 17 index SET/RESET targets and selected storage options. |
| postgresql_index_attachment_rules.go | Checks qualified PostgreSQL 17 index partition attachment identities and direct catalog relationships. |
| postgresql_operator_family_member_rules.go | Checks the qualified PostgreSQL 17 B-tree search-operator member and occupied or protected slot. |
| postgresql_operator_family_change_rules.go | Checks PostgreSQL 17 operator family rename, schema and owner premises. |
| postgresql_operator_family_target_rules.go | Checks exact PostgreSQL 17 operator family creation catalog premises. |
| postgresql_drop_view_target_rules.go | Checks qualified PostgreSQL 17 DROP VIEW targets, guarded absence and direct rewrite or row-type column dependencies under RESTRICT. |
| postgresql_destructive_table_rules.go | Checks exact DROP/TRUNCATE targets and guarded absence, and observes known direct DROP RESTRICT refusals. |
| postgresql_create_view_options_rules.go | Checks declarations for PostgreSQL 17 CREATE VIEW options, including CHECK OPTION conflicts. |
| postgresql_materialized_view_refresh_target_rule.go | Checks PostgreSQL 17 refresh identity and concurrent refresh prerequisites. |
| postgresql_constraint_columns_rules.go | Checks exact columns and duplicate key membership for PostgreSQL 17 direct primary and unique constraints, plus partition-key compatibility on qualified partitioned roots. |
| postgresql_column_generation_rules.go | Approved PG17 existing-column generation target/identity options blockers, bounded partition identity refusals, SET DEFAULT rejection for direct bool/int4 cross-type assignments and bounded positional parameters on fresh qualified ordinary columns, replica identity key protection for DROP NOT NULL, partition NOT NULL traversal checks, validated same-column CHECK evidence for bounded SET NOT NULL, and RESTART/CYCLE warnings; one shared assessment drives findings/gaps, exact fresh ordinary-table binding and no post-state simulation |
| postgresql_identity_options.go | Shared duplicate-preserving identity option adjudication; ADD reuses D2 declaration validation, SET consumes actual stable sequence type/parameters; narrowing/current-value and unknown facts remain gaps |
| postgresql_column_generation_rules_test.go | Pins target/guard/type/default/nullability/PK, version/scope/unknown, ordered option duplicates, START versus RESTART, actual sequence type, bounds/current-value, risk silent arms and configuration |
| postgresql_generation_rules.go | Shared bounded PostgreSQL CREATE/ADD COLUMN generation checks: declaration/default/nullability/type/identity-sequence validity blocker and explicit CYCLE warning; ordered facts reject last-wins reasoning, unproven facts owe attributable gaps, and no expression/runtime analysis is performed |
| postgresql_generation_rules_test.go | Pins declaration conflicts, sequence defaults/direction/int64 extrema, duplicate/unknown facts, silent and cross-dialect arms, configured levels, disabled registration and defaults |
| mysql_routine_target_rules.go | Checks MySQL stored routine guard applicability and qualified identity. |
| mysql_routine_security_rules.go | Implements MySQL-only `ddl.routine.security.definer.warn`: CREATE explicit/default DEFINER and ALTER explicit DEFINER warn; INVOKER, ALTER omission, and SONAME are silent. Unknown/repeated security characteristics owe `unproven_routine_security` (`routine.sql_security`) instead of a last-wins guess. Header-only metadata carries routine/kind/operation/security/provenance and optional schema, never account/comment/body payloads |
| mysql_routine_security_rules_test.go | Pins CREATE/ALTER × procedure/function modes, account-clause independence, inapplicable/nil inputs, malformed/repeated characteristics, cancellation, defaults, configured level and disabled registration |
| mysql_routine_rules.go | Implements T28 stored-body rules (issue #107): `ddl.routine.variable_shadowing.warn` walks the modeled routine body (compound branches/bodies, executable handler members) and reports local `DECLARE`d variables that reuse a parameter name — reads bind to the local after declaration, so the shadow silently changes which value SQL sees; findings carry `routine`/`routine_member`/`variable` metadata at the member's translated position and TiDB routines stay behind the vendor boundary |
| mysql_event_rules.go | Implements the T30 scheduled-execution rule (issue #109): `ddl.event.enabled_execution.warn` fires whenever a statement provably leaves an ENABLED MySQL event scheduled to run — CREATE defaults to enabled, explicit ENABLE confirms it, and DISABLE ON SLAVE still executes on the primary, while an ALTER that authors no status clause owes the `missing_event_state` evidence gap (`event.enabled_state`) instead of guessing. Findings carry `event`/`operation`/`schedule_kind`/`repeating` metadata and never predict a runtime outcome |
| auto_random_rules.go | Implements the TiDB-only AUTO_RANDOM declaration-validity rule `ddl.tidb.table.auto_random.valid` (blocker, issue #102 T23) on CREATE TABLE plus the create-time table-option rule `ddl.tidb.table.options.valid` (AUTO_RANDOM_BASE / AUTO_ID_CACHE / SHARD_ROW_ID_BITS / PRE_SPLIT_REGIONS from v8.5.0 `handleTableOptions`: >MaxInt64 cache, nonzero shard on clustered PK, pre-split on temporary) — the static verdict lives in `spec` (auto_random.go) shared with the ordered-state publisher: mirrors the v8.5.0 `setTableAutoRandomBits` static refusals — non-BIGINT column, AUTO_RANDOM combined with AUTO_INCREMENT or an explicit DEFAULT, authored shard bits outside 1..15, authored range bits outside 32..64, and fewer than 27 incremental bits after the signed-BIGINT sign bit (upstream `NewShardIDFormat`; unwritten arguments normalize to 5/64). Position adjudication rides `spec.PrimaryKeyClustered`: no primary key, a proven non-clustered key, or a column that is not the first PK member refuse statically, while an unwritten CLUSTERED|NONCLUSTERED type under an unobserved `tidb_enable_clustered_index` (and `alter_primary_key` under int_only) emits `missing_instance_fact` rather than guessing. `ddl.table.primary_key.auto_increment.require` accepts a TiDB AUTO_RANDOM member only while `accept_tidb_auto_random: true` (unset means the strict literal policy) (literal `unsigned.require` stays a team-policy finding) |
| table_layout_r6_rules.go | T23-R6/R7 physical-layout trio (issue #102): `ddl.tidb.table.cache.valid` (blocker) audits CACHE/NOCACHE through `spec.AlterTableCacheOutcome` — sys-DB/temporary/partitioned refusals and the shared `!= Disable` cached-table gate that R7 extends to every supported write (ALTER non-cache specs by effective-spec count, DROP/TRUNCATE/RENAME TABLE, CREATE/DROP/RENAME INDEX) — proven non-Disable refuses, the 64MB data-size check and an unobserved `table.cache_status` surface as `missing_instance_fact` gaps; `ddl.tidb.table.attributes.valid` (blocker) audits table/partition ATTRIBUTES through `spec.AlterAttributesOutcome` — invalid spec syntax (YAML flow-list + NewLabel/Add semantics), non-partitioned target and missing-member refusals, unproven member space as gaps; `ddl.tidb.table.tiflash.valid` (blocker) audits SET TIFLASH REPLICA through `spec.AlterTiFlashReplicaOutcome` — sys-DB/temporary/view/unsupported-charset refusals, the live store count and old definition as gaps — replica readiness is never claimed |
| auto_random_alter_rules.go | T23-R3 ALTER-side pair (issue #102): `ddl.tidb.alter.auto_random.valid` (blocker) audits ADD/MODIFY/CHANGE AUTO_RANDOM declarations through the shared `spec.AlterAutoRandomColumnVerdict` — ADD COLUMN AUTO_RANDOM is the fixed `AutoRandomAlterAddColumn` refusal; MODIFY/CHANGE refuses removal, shard-bit decrease, range/type changes, non-BIGINT and AUTO_INCREMENT/DEFAULT conflicts, while redeclaration and bit increases owe the runtime allocator check as `missing_instance_fact`; `ddl.tidb.alter.table_options.valid` (blocker) runs `spec.AlterLayoutOptionOutcome` for AUTO_ID_CACHE (overflow + 1↔non-1 boundary), SHARD_ROW_ID_BITS (temporary/clustered refusals, zero target applies, positive changes owe the allocator `NextGlobalAutoID` premise), AUTO_RANDOM_BASE (non-AUTO_RANDOM/overflow refusals) and PRE_SPLIT_REGIONS (proven unsupported-alter refusal) — the same verdicts the ordered-state publisher consumes, so a disabled rule changes finding emission only |
| postgresql_migration_rules.go | Implements PostgreSQL-only migration-safety rules: concurrent index, NOT NULL without default, concurrent unique constraint, drop constraint advisory, NOT VALID validation, set-data-type rewrite, add-column with volatile default, and add-check without NOT VALID |
| sequence_rules.go | Implements the TiDB-only sequence lifecycle rules (issue #100 T21): `ddl.tidb.sequence.valid` (blocker) adjudicates proven existence contracts — duplicate CREATE, absent ALTER/DROP, and shared table-namespace conflicts block, unproven targets owe `sequence.state` and an in-place definition change on a proven-live sequence owes `sequence.runtime_state`; `ddl.tidb.sequence.restart.warn` warns on a declared RESTART over a proven-live target and owns the runtime-issuance gap (never a predicted next value); `ddl.tidb.sequence.cycle.warn` warns on a declared or catalog-proven CYCLE enablement; `ddl.tidb.sequence.references.warn` warns once per proven inbound owner-slot/target edge on an applicable drop and owes the `sequence.references` evidence gap whenever set completeness is unvouched or batch-diverged — a proven-empty set stays silent, positive edges and the gap coexist, and undecidable owners retire their edges rather than keep stale positives (T21-R1). Findings carry bounded identities only; runtime progress is never modeled (A2) |
| resource_group_rules.go | Implements the TiDB-only RU resource-group lifecycle rules (issue #101 T22): `ddl.tidb.resource_group.valid` (blocker) adjudicates proven contracts — a known-OFF `tidb_enable_resource_control` refuses every lifecycle statement before existence checks, duplicate CREATE without IF NOT EXISTS, absent-target ALTER/DROP without IF EXISTS, and the reserved builtin `default` group block, while unproven targets owe `unknown_resource_group_state` and an unobserved capability owes `unknown_resource_group_capability` (the capability gap stays silent under an already-proven refusal; a proven-OFF gate concludes the check so existence is no longer a required premise — no residual state gap follows), and a complete recognized QUERY_LIMIT clause missing ACTION or any positive threshold is the fixed v8.5.0 NewGroupFromOptions static refusal — thresholds before action, recognized members only (unrecognized stays an unmodeled aspect); `ddl.tidb.resource_group.burstable.warn` warns on a declared burst allowance and `ddl.tidb.resource_group.runaway.warn` warns on a declared QUERY_LIMIT KILL action — authored declarations only, never a claim that burst or kill actually fires. The CREATE/ALTER/DROP notices ride `resourceGroupNoticeAdjudicator`: proven refusals — capability-OFF, statically-invalid runaway clauses, reserved targets — and guard no-ops (existing create target, absent alter/drop target regardless of the guard) suppress the success claim (T22-R1 correction: absent-target suppression no longer consults the guard — a guarded miss is still not a success) |
| mysql_resource_group_rules.go | Implements the T24 MySQL CPU resource-group lifecycle rules over the shared `spec.MySQLResourceGroupStatementOutcome` truth table (issue #103): `ddl.mysql.resource_group.valid` (blocker) renders that verdict — a proven pre-8.0.3 version or proven feature-off refuses before any catalog read, names over 64 bytes refuse, the reserved pair refuses ALTER/DROP case-insensitively by name alone, existence adjudication follows the ordered pre-state, inverted VCPU ranges and ALTER FORCE-without-DISABLE refuse on the declaration alone, declared VCPU endpoints refuse against a proven host count, THREAD_PRIORITY bounds are capability-gated (proven-on: SYSTEM -20..0 / USER 0..19 on the authored or catalog type; proven-off: ignored, `priority.warn`, effective 0), and DROP on a proven-occupied group without FORCE refuses — with only the earliest proven error reported; every unproven premise owes its bounded gap (`unknown_resource_group_version`, `unknown_resource_group_feature`, `unknown_resource_group_privilege`, `unknown_resource_group_state`, `unknown_host_vcpu_count`, `unknown_resource_group_priority_capability`, `unknown_resource_group_type`, `unknown_resource_group_occupancy`) staying silent under any already-proven refusal; `ddl.mysql.resource_group.force.warn` warns on a declared FORCE thread-relocation clause, `ddl.mysql.resource_group.affinity.warn` on a declared VCPU pinning, and `ddl.mysql.resource_group.priority.warn` on an authored nonzero priority under a proven-off capability — authored declarations only, never a claim effects fired, and never on a provably refused statement. The shared `resourceGroupNoticeAdjudicator` MySQL arm replays the same outcome — refused or undecidable outcomes both suppress the success notice |
| mysql_tablespace_rules.go | Implements the T25 MySQL tablespace lifecycle rules (issue #104): `ddl.mysql.tablespace.create.warn`/`alter.warn` (warning — authored standalone CREATE/ALTER TABLESPACE), `ddl.mysql.tablespace.drop.forbid` (blocker — the drop discards the container's storage declaration), and `ddl.mysql.tablespace.applicability` (blocker — proven native gates: explicit non-InnoDB/non-NDB engine refusal, `CREATE/DROP/ALTER UNDO` surface and memberless general CREATE carry an exact 8.0.14 floor, `ENCRYPTION` an 8.0.13 floor, `RENAME` an 8.0.3 floor, `ENGINE_ATTRIBUTE` an 8.0.21 floor, and ALTER `AUTOEXTEND_SIZE` an 8.0.23 floor (CREATE-side `AUTOEXTEND_SIZE` carries no floor — pre-8.0.23 servers accept and ignore it) — `spec.TablespaceVersionOutcomeFor` adjudicates supported/refused/unproven, never a coarse major check — a memberless InnoDB CREATE is supported from 8.0.14 (the server generates the datafile), InnoDB `ADD/DROP DATAFILE` refused as an NDB-only member, proven-absent ALTER/DROP target, proven-present CREATE target, proven-occupied DROP, and proven kind mismatch refused (a general form never acts on an undo object or vice versa)); unproven existence/occupancy/kind/version/engine premises owe `unknown_tablespace_state`/`target.version`/`tablespace.engine`/`tablespace.kind` gaps, and an undo DROP always owes `tablespace.drop_eligibility` (runtime STATE=empty and default-object protection are unmodeled — the bound-table count never governs undo eligibility), never an inferred verdict. NDB + its documented ndbcluster alias and logfile_group declarations and `ALTER UNDO ... SET` route to engine/unaudited boundaries, never the InnoDB lifecycle (issue #104 T25) |
| tablespace_rules.go | Implements the T25 whole-table InnoDB tablespace rules (issue #104): `ddl.alter.discard_tablespace.forbid` (blocker — the authored discard destroys the table's .ibd outright) and `ddl.alter.import_tablespace.warn` (warning — attaching an external file the audit cannot vouch), each paired with `.applicability` (blocker) refusing proven non-InnoDB or partitioned targets while unproven engine/partition premises owe `unknown_table_state` gaps; the shared verdict also backs the ordered-state transition so findings and post-state never diverge, and TiDB stays a vendor-refused boundary with no MySQL semantic findings (issue #104 T25) |
| tablespace_rules_test.go | Verifies the T25 whole-table and standalone tablespace rules: governance levels, proven refusal cells (engine/version/occupancy/existence/RENAME collision), vendor-boundary silence, and the evidence-gap contract for every unproven premise (issue #104 T25) |
| mysql_server_rules.go | Implements the T26 audited MySQL identifier-form `DROP SERVER` slice (issue #105 T26-SERVER-DROP-01/-EXECUTION-01): `ddl.mysql.server.drop.notice` derives every consumer surface through `serverDropAdjudicationFor` from the shared `spec.ServerDropAdjudication` attached on `Metadata.ServerDrop` — the evidence gap set comes verbatim from the adjudication's derived `Owed` field (`server.existence`, `server.batch_effects` under an ordered-channel barrier, `server.drop_privilege` while the privilege premise stays unproven; a terminal refusal owes nothing), the finding arm selects the message/explanation (`conditional_drop`/`conditional_absent` when the privilege witness discharged the premise, `refused_absent` for the proven terminal refusal — escalated to the configured blocker level like sibling refusal rules — `guarded_absent`, `blocked_batch_effects`, or `unverified`), and `Finding.Metadata` carries the `outcome` vocabulary plus `conditional_audit=observed_account_new_session` on conditional arms AND on refusal/guard arms resting on a conditionally-published `OrderedAbsent`; the narrow `AppliesTo` still rejects literal-name/CREATE/ALTER/TiDB forms, and no authored server name, account, or grant text reaches any emitted shape (docs/verification/t26-semantics-01, docs/verification/t26-server-drop-premise-01); T26-SERVER-CREATE-EXECUTION-01 adds `ddl.mysql.server.create.notice` deriving through `serverCreateAdjudicationFor` from `Metadata.ServerCreate` — the owed set comes verbatim from `AdjudicateServerCreate.Owed` (`server.existence`/`server.batch_effects`/`server.create_privilege`/`server.create_options`; the terminal refusal owes nothing), the outcome vocabulary is `conditional_create`/`refused_present`/`blocked_batch_effects`/`unverified` with refusal escalated to blocker, `conditional_audit` projects the adjudication's exported `ConditionalAudit` fact verbatim — present only when the conditional scope actually fed the conclusion (a barrier or a catalog-present refusal carries no marker however consumable the premise was; a consumed conditional OrderedPresent does mark the refusal it fed), and a second advisory-only finding uses fixed generic text for missing documented connection members (`notice=connection_members` — never a refusal, never an owed fact, enumerating no option keys); no authored name, wrapper, OPTIONS content, account, or grant text reaches any emitted shape (issue #105 T26-SERVER-CREATE-EXECUTION-01); T26-SERVER-ALTER-EXECUTION-01 adds `ddl.mysql.server.alter.notice` deriving through `serverAlterAdjudicationFor` from `Metadata.ServerAlter` — the owed set comes verbatim from `AdjudicateServerAlter.Owed` (`server.existence`/`server.batch_effects`/`server.alter_privilege`/`server.alter_options`; the ordered-absent refusal owes nothing), the outcome vocabulary is `conditional_alter`/`refused_absent`/`blocked_batch_effects`/`unverified` with refusal escalated to blocker, `conditional_audit` projects the adjudication's `ConditionalAudit` verbatim (own consumable premise or consumed conditional ordered state; a barrier never carries it), the decided P2 `connection_members` advisory emits as a separate notice on the A3/A4 arms only — no outcome, marker, or gap — and the narrow `AppliesTo` still rejects literal-name/CREATE/DROP/TiDB forms (docs/verification/t26-server-alter-contract-01) |
| mysql_server_rules_test.go | Verifies the T26-SERVER-DROP-01/-EXECUTION-01 rule contract directly: adjudication-driven gap sets (proven-present owes privilege only, terminal refusal owes none, barrier substitutes `server.batch_effects` for `server.existence`), arm-keyed message/explanation/outcome metadata, refusal escalation to blocker, the narrow `AppliesTo` boundary, and findings/gap facts staying free of the authored name, account, and grant text (issue #105 T26-SERVER-DROP-01/-EXECUTION-01) |
| mysql_server_create_rules_test.go | Verifies the T26-SERVER-CREATE-EXECUTION-01 rule contract directly: adjudication-driven gap sets (proven owes none, terminal refusal owes none, barrier owes exactly `server.batch_effects`, unproven owes the derived set — never `server.drop_privilege`), arm-keyed outcomes and refusal escalation to blocker, the advisory-only completeness notice (present on missing members, absent on complete), the narrow `AppliesTo` boundary (literal names, version-gated forms, drops, TiDB never apply), and findings/gap facts staying free of the authored name, wrapper, OPTIONS content, account, and grant text (issue #105 T26-SERVER-CREATE-EXECUTION-01) |
| mysql_srs_rules.go | Implements the T26-SRS-DROP-EXECUTION-01 audited MySQL `DROP SPATIAL REFERENCE SYSTEM` slice (issue #105, accepted contract docs/verification/t26-srs-drop-contract-01) — three rules read one truth, `spec.AdjudicateSRSDrop` attached on `Metadata.SRSDrop`, never a recomputation: `ddl.mysql.srs.drop.srid0` (blocker) fires the fixed refusal `dropping spatial reference system SRID 0 is not allowed` on `refused_srid0` with `{srid:0, outcome}` metadata; `ddl.mysql.srs.drop.dependency` (blocker) fires `spatial reference system <srid> is used by <n> visible geometry column(s)` on `refused_dependency` with `{srid, outcome, dependency_witness_count}` — the count is the privilege-filtered visible set, never a proven instance total — and carries the `unknown_srs_state` evidence gap verbatim from the adjudication's `Owed` on every non-refusal arm (`srs.batch_effects` exactly on blocked; the ordered `srs.existence?`/`srs.column_dependencies`/`srs.drop.privilege` set on unproven); `ddl.mysql.srs.drop.reserved` (notice) co-fires on the blocked and unproven arms when `SRSDropInReservedRange` holds, carrying exactly `{srid}` and never inside a refusal arm's finding; T26-SRS-DROP-PRIVILEGE-EXECUTION-01 adds `ddl.mysql.srs.drop.privilege` (notice) — emitted only when the attached adjudication is the unproven arm with a consumable premise, the fixed `spatial reference system <srid> drop privilege premise discharged under the observed_account_new_session conditional audit` message, and exactly `{srid, conditional_audit: "observed_account_new_session"}` metadata; T26-SRS-DROP-PROVEN-ABSENT-EXECUTION-01 adds `ddl.mysql.srs.drop.absent` (blocker) — emitted only on `absent_refused`, the fixed `spatial reference system <srid> does not exist` message, exactly `{srid, outcome: "refused_absent"}` metadata — and `ddl.mysql.srs.drop.absent_noop` (notice) — emitted only on `absent_noop`, the fixed `... does not exist; IF EXISTS drop is a no-op` message, exactly `{srid, outcome: "absent_noop", conditional_audit: "observed_account_new_session"}` metadata; the dependency rule's gap now reasons `unproven_privilege` with exactly `[srs.drop.privilege]` on `absent_conditional` while `unknown_srs_state` keeps every other arm's owed set, and the reserved advisory's eligible arms widen to `absent_noop`/`absent_conditional` (never `absent_refused`); the narrow `AppliesTo` still rejects CREATE/CREATE OR REPLACE, gated/boundary forms, and TiDB, and no authored payload, account, grant, schema/table/column identity, or provider-sensitive value reaches any emitted shape (issue #105 T26-SRS-DROP-EXECUTION-01, T26-SRS-DROP-PRIVILEGE-EXECUTION-01, T26-SRS-DROP-PROVEN-ABSENT-EXECUTION-01) |
| mysql_srs_create_rules.go | Implements the T26-SRS-CREATE-PUBLICATION-01 audited MySQL `CREATE [OR REPLACE] SPATIAL REFERENCE SYSTEM` slice (issue #105, frozen contract docs/verification/t26-srs-create-publication-01) — eight rules read the one `Metadata.SRSCreate` adjudication, never a recomputation: `ddl.mysql.srs.create.srid0` (blocker) on `refused_srid0`; `ddl.mysql.srs.create.duplicate_attribute` (blocker) on `refused_duplicate_attribute` with `{srid, attribute, outcome}`; `ddl.mysql.srs.create.missing_attribute` (blocker) on `refused_missing_attribute` with `{srid, attribute, outcome}`; `ddl.mysql.srs.create.existence` (blocker) on `refused_existence` with `{srid, outcome}` AND the family's evidence-gap carrier — the `unknown_srs_state`/`unproven_privilege` gap publishes the adjudication's `Owed` verbatim on every non-refusal arm (`unproven_privilege` only when the owed set is exactly `srs.create.privilege`); `ddl.mysql.srs.create.exists_noop` (notice) on `exists_noop` — the suppressed-conflict marker carrying `{srid, outcome, conditional_audit}`; the arm exists only under a consumable privilege premise — the privilege gate precedes the existence guard natively, so a proven-present SRID with an unproven or suppressed premise lands on `outcome_unproven` (owing `srs.create.privilege`, never publishing the no-op) per T26-SRS-CREATE-GUARD-CORRECTION-01 C1/C2; `ddl.mysql.srs.create.name_conflict` (blocker) on `refused_name_conflict` with `{srid, name_witness_count, outcome}`; `ddl.mysql.srs.create.organization_conflict` (blocker) on `refused_organization_conflict` with `{srid, org_witness_count, outcome}`; `ddl.mysql.srs.create.privilege` (notice) — emitted only on an outcome arm that consumed a consumable premise, the fixed `... create privilege premise discharged under the observed_account_new_session conditional audit` message with exactly `{srid, conditional_audit}` metadata; `AppliesTo` rejects DROP, gated/boundary forms, and TiDB, and no DEFINITION/DESCRIPTION payload text reaches any emitted shape (issue #105 T26-SRS-CREATE-PUBLICATION-01) |
| mysql_alter_instance_rules.go | Implements the T26-ALTER-INSTANCE-PUBLICATION-01 audited MySQL `ALTER INSTANCE` slice (issue #105, frozen contract D1..D10) — three rules read the one `Metadata.AlterInstance` adjudication, never a recomputation: `ddl.mysql.alter_instance.reload_tls` (notice) is the audited marker and evidence-gap carrier for RELOAD TLS — the `no_rollback_on_error` variant member rides the same rule and the same feature identity; `ddl.mysql.alter_instance.rotate_master_key` (notice) is the audited marker and gap carrier for ROTATE INNODB MASTER KEY; each fires the bounded-outcome notice on `unproven` and the contamination notice on `blocked` with metadata `{form, outcome, no_rollback_on_error?, conditional_audit?}`, and `EvidenceGaps` publishes the adjudication's `Owed` verbatim under `unknown_instance_state` (or `unproven_privilege` when privilege is the only debt); `ddl.mysql.alter_instance.privilege` (notice) fires only on a consumable premise that reached the outcome arm with exactly `{form, conditional_audit}` metadata; no certificate material, key text, keyring contents, or grant payload reaches any emitted shape (frozen D10) |
| mysql_server_alter_rules_test.go | Verifies the T26-SERVER-ALTER-EXECUTION-01 rule contract directly: adjudication-driven gap sets (proven and refusal owe none, barrier owes exactly `server.batch_effects`, unproven owes the derived set — never a sibling premise), arm-keyed outcomes and refusal escalation to blocker, the A3/A4-only `connection_members` advisory carrying no outcome/marker/gap, marker provenance (own consumable premise and consumed conditional ordered state mark; barrier and unconditional-absent refusal never do), the narrow `AppliesTo` boundary, and findings/gap facts staying free of the authored name, OPTIONS content, account, and grant text (issue #105 T26-SERVER-ALTER-EXECUTION-01) |
| postgresql_object_lifecycle_rules.go | Implements PostgreSQL-only object lifecycle rules: create-schema notice, drop-schema advisory/cascade, create-sequence cycle, alter-sequence restart/cycle, drop-sequence advisory/cascade, drop-materialized-view advisory/cascade |
| postgresql_bulk_tablespace_rules.go | Checks named PG17 bulk endpoints and ordered owner filters and reports observed same-space selections |
| postgresql_table_owner_rules.go | Checks PG17 ordinary-table OWNER TO targets and bounded partitioned-table refusals without exposing role names or inspecting permissions |
| postgresql_table_namespace_rules.go | Checks exact PostgreSQL 17 RENAME and SET SCHEMA destinations, including partition-root rename collisions and bounded schema-move refusals |
| postgresql_foreign_key_target_rules.go | Checks exact relation and column identities, referenced key eligibility, arity, bounded scalar equality and ON DELETE SET membership for ADD FOREIGN KEY; rejects NOT VALID for a fresh qualified PostgreSQL 17 partitioned source |
| postgresql_constraint_using_index_rules.go | Checks exact existing index prerequisites for PostgreSQL 17 PRIMARY KEY and UNIQUE attachment, including the observed default operator class for each key column |
| postgresql_add_check_name_rules.go | Checks PostgreSQL 17 ADD CHECK names and bounded predicates on ordinary tables, plus unnamed TRUE CHECK refusals on persistent partition roots. |
| postgresql_column_type_destination_rules.go | Checks PostgreSQL 17 type identity, bounded built-in modifiers, qualified collations and scalar assignment cast prerequisites |
| postgresql_column_type_source_rules.go | Checks exact PG17 source-column preconditions for TYPE and TYPE USING |
| postgresql_table_persistence_rules.go | Checks PG17 ordinary-table persistence transitions and bounded partition-root SET UNLOGGED refusals; preserves ordinary same-persistence advice |
| postgresql_table_access_method_rules.go | Checks PG17 access method destinations, with same-method evidence for ordinary tables and refusal-only checks for partitioned tables |
| postgresql_table_tablespace_rules.go | Checks PG17 tablespace destinations, with same-space evidence for ordinary tables and refusal-only checks for partitioned tables |
| postgresql_table_reloptions_rules.go | Checks bounded PostgreSQL 17 heap table SET/RESET declarations and single-option partition-root refusals using fresh exact catalog and private AST facts |
| postgresql_replica_identity_rules.go | Checks exact PG17 ordinary-table USING INDEX eligibility and four partition-root refusals with bounded reason codes and evidence gaps |
| postgresql_materialized_view_refresh_rules.go | Implements PostgreSQL-only materialized view refresh rules: non-concurrent refresh warning, WITH NO DATA notice |
| postgresql_alter_table_rules.go | Implements PostgreSQL-only alter table gap rules: drop-column advisory, validate-constraint advisory, add-column nullable notice, set-schema advisory, owner advisory, enable-trigger notice, disable-trigger warn, attach-partition advisory, detach-partition warn |
| postgresql_operator_change_rules.go | Checks PostgreSQL 17 operator owner, schema and estimator changes using exact catalog signatures. |
| postgresql_type_change_rules.go | Checks PostgreSQL type change eligibility, exact rename and schema occupancy, and owner resolution. |
| postgresql_composite_rules.go | Checks exact PostgreSQL composite CREATE and single attribute name requirements. |
| postgresql_base_type_rules.go | Checks PostgreSQL 17 shell and base type targets and supported SET properties. |
| postgresql_range_rules.go | Checks PostgreSQL 17 range creation targets, qualified scalar subtypes and bounded options. |
| postgresql_create_enum_rules.go | Checks PostgreSQL 17 enum creation name eligibility and label declarations. |
| postgresql_alter_enum_rules.go | Checks PostgreSQL 17 ADD/RENAME VALUE with exact type and catalog labels. |
| postgresql_type_lifecycle_rules.go | Implements PostgreSQL-only type lifecycle rules: create-type enum/composite notice, alter-type add-value advisory, alter-type add-value position notice, alter-type composite rename/set-schema notice, alter-type composite add/drop/alter/rename attribute notice/warn, drop-type advisory, drop-type cascade warn |
| postgresql_domain_lifecycle_rules.go | Implements PostgreSQL-only domain lifecycle rules: create-domain notice, alter-domain constraint/default/not-null/rename notices, drop-domain advisory, drop-domain cascade warn |
| postgresql_language_rules.go | Checks PostgreSQL 17 explicit handler declarations and catalog signature prerequisites. |
| postgresql_extension_lifecycle_rules.go | Implements PostgreSQL-only extension lifecycle rules: create-extension notice, create-extension cascade warn, alter-extension update/set-schema/add-member/drop-member notices/warnings, drop-extension advisory, drop-extension cascade warn |
| postgresql_publication_change_rules.go and postgresql_subscription_change_rules.go | Check PostgreSQL 17 local publication membership, subscription options and slot prerequisites. |
| postgresql_replication_lifecycle_rules.go | Implements PostgreSQL-only publication/subscription lifecycle rules: create/alter/drop publication notices/warnings, create/alter/drop subscription notices/warnings, alter-subscription disable warning |
| postgresql_grant_declaration_rules.go | Checks PostgreSQL 17 GRANT and REVOKE object and column premises. |
| postgresql_privilege_rules.go | Implements PostgreSQL-only table privilege rules: grant-table notice, grant-table all-privileges warn, revoke-table notice, revoke-table cascade warn |
| postgresql_privilege_rules_test.go | Verifies PG table privilege rules with positive, negative, cross-dialect, deferred-form, registration, and defaults coverage |
| metadata_rules.go | Implements metadata-backed table, column, index, and primary-key existence rules plus the standalone `CREATE INDEX` column-existence rule; M3-T2 (#160) lets that rule consume only `snapshot.Prospective` PostgreSQL targets with proven columns (or a proven-absent table), checks key and INCLUDE members with exact case-sensitive names and dedup, keeps expression indexes false-blocker-free, and never emits `unknown_table_state` on PostgreSQL and the T08 setter/position existence rules (`set_default`/`drop_default` target columns, `AFTER`-relative `column_position` references — with the MySQL accumulated-state vs TiDB pre-state split: the accumulated set adds only names an action materializes (additions and change/rename destinations) and drops names a sibling destroys (drops and renamed-away sources), so a setter/modify target or a removed name never satisfies a later AFTER premise); the existence rules declare `unknown_table_state` / `table_not_found` evidence on MySQL/TiDB when the ordered schema state cannot prove a premise — member rules share one knowledge premise between Evaluate and EvidenceGaps so an unknown collection never reads as checked, and the index-member check and its gap projection (`indexMemberExistenceGaps`) are both per-target: an `ALTER INDEX` `PRIMARY` target resolves through `spec.ResolveIndexNameBinding` (member-first on a proven stored name, then the PK object's actual stored name / PK identity / reserved MySQL name — owing the member collection only while a member may literally own `primary`), `snapshotHasIndex` binds the PK object's actual stored name while the literal `primary` keeps its operation-specific binding so a handle PK's synthesized row never fabricates an operable object, and a provable member name answers even under a sibling's unproven name — with `required_facts` ordered `target_table.columns` before `target_table.existence` for column members, `target_table.existence` before `target_table.indexes` for index members, and `target_table.primary_key` for primary-key facts; the gap projection never applies to PostgreSQL. T10-R6 routes the drop-primary-key existence rule through `spec.ResolvePrimaryNameBinding` for genuine name-keyed `drop_primary_key` actions — a TiDB `primary` freed by a PK-object rename is a proven-missing target (1091), a member-owned `primary` answers exists member-first, and an ambiguous binding suppresses the finding while owing exactly the unproven side (the member collection fact only on TiDB — MySQL reserves the name — plus the primary-key fact when the object name/handle/clustered answer stays withheld); a `drop_constraint`-derived match routes by constraint identity and keeps the plain PK-existence premise, and a decided name-keyed binding (member-owned, PK-bound, or freed) owes no `primary_key` gap since the unproven PK-side facts were never consulted (issue #89 T10-R6); T11 adds the foreign-key member-existence rule `ddl.alter.drop_foreign_key.exists.require` on the same shell — `snapshotHasForeignKeyConstraint` binds only proven member names (a `NameUnknown` member never answers a name-keyed lookup), `ForeignKeyNameSpaceUnvouched` treats `ConstraintsUnknown` or any name-unproven member as an unvouched space — a nil `Constraints` is a loaded empty set under the collection contract — and the gap projection is per-target (`fkMemberExistenceGaps`): a proven target binding answers even while the sibling space stays unvouched, so `target_table.constraints` is owed only for a target the unvouched space may hide, ordered before `target_table.existence` for a fully unknown table (issue #90 T11-R1) |
| postgresql_column_identity_rules.go | Reuses existing ADD and RENAME target and table-existence rules with PG17 exact private catalog facts, separate relation and column guards, and evidence gaps for unproven targets. M3-T2 (#160) answers only `snapshot.Prospective && PGProspectiveColumnsKnown` single-action ALTERs without table guard/catalog/temp scope from `pgProspectiveHasColumn` (exact case): ADD duplicate/system findings, RENAME source/destination findings, and `pgAddColumnNoop`; the live PG17 path stays unchanged |
| postgresql_prospective_column_rules_test.go | Pins the M3-T2 prospective branches directly: exact ADD/RENAME reasons, DROP guard/cascade/dependency arms, every fall-back guard (`Prospective`/known/`Exists`/table `IF EXISTS`/catalog/temp/multi-action/metadata), live-catalog regression, PG-only CREATE INDEX applicability and expression/INCLUDE/absent-table outcomes, and exact-case helper behavior (issue #160) |
| column_identity_rules.go | Implements the shared CHANGE and RENAME destination-name blockers and the RENAME COLUMN version blocker: a new name that belongs to another column is one finding, the same identity is not a self-conflict and does not emit a destination gap, a different new name on an unknown column set keeps `unknown_table_state`, and a known incompatible MySQL version is one complete blocker while a missing or out-of-series version is only the existing version gap |
| column_identity_rules_test.go | Verifies the destination rule shares the same-identity premise in Evaluate and EvidenceGaps for mixed-case CHANGE and RENAME names, and that a different new name still reports `unknown_table_state` |
| object_lifecycle_rules.go | Implements create-view, drop-table, truncate-table, metadata-backed lifecycle existence, and adaptive-hash caution rules; the drop-table existence rule additionally declares the `unknown_table_state` evidence gap with `required_facts` `[target_table.existence]` only when its applicable MySQL/TiDB statement carries no target-table snapshot from the ordered state — confirmed-present and confirmed-absent projections keep their Evaluate path — while the truncate rule sharing the same type never emits it. T16 upgrades the drop/truncate existence rules to `Metadata.TargetTables` multi-target bindings (one verdict per `TableTargets()` member) and arms the `IF EXISTS` clause so a proven-absent conditional drop reports the no-op instead of a blocker (issue #95 T16) |
| lifecycle_t16_rules.go | Implements the T16 lifecycle existence and refusal rules for MySQL/TiDB (issue #95): `ddl.table.like.source.exists.require` binds `Metadata.SourceTable` (LIKE source proven-absent → finding; unvouched → gap under `required_facts` `source_table.existence`+`source_table.structure`); `ddl.table.create_as.source.exists.require` evaluates each `Metadata.SourceTables` entry (a nil entry owes the per-source gap, never reads as absent — MySQL-only since TiDB CTAS is a vendor boundary); `ddl.table.rename.source.exists.require`/`ddl.table.rename.dest.exists.forbid` share `renamePairVerdicts` — one projection of the shared `spec.RenamePairClasses` last-write ordered adjudication the ordered state runs (a destination an earlier pair vacates frees, a produced-then-consumed source reads absent again; proven src absent → source finding, proven dst occupied → destination finding, undecidable endpoints owe `source_table.existence`/`target_table.existence` gaps per side, an `IF EXISTS` clause arms the source premise, and an ALTER-form self-pair is classified `renameEndpointSelfPair` — a probed no-op that never fires the destination rule, while a standalone `RENAME TABLE a TO a` keeps its probed 1050 destination refusal — R1); `ddl.table.truncate.inbound_fk` fires the probed 1701 refusal on a proven `ReferencedBy` edge and owes `target_table.inbound_fk` only while the space is unvouched with no proven edge — a proven edge already answers the premise so the unvouched tail adds no redundant gap (R1); and the TiDB-only `ddl.tidb.local_temporary.{alter,rename,like}` set fires the probed 8200/8006 refusals whenever the bound target or source snapshot carries the `Temporary` marker |
| lifecycle_t17_rules.go | Implements the T17 database/schema lifecycle rules for MySQL/TiDB (issue #96): `ddl.database.create.exists.forbid` fires on a proven-present target without `IF NOT EXISTS` (1007), `ddl.database.alter.exists.require`/`ddl.database.drop.exists.require` fire on a proven-absent target (3503/ERROR 1/1049, 1008) unless `IF EXISTS` arms the drop, all three owe a `schema.existence` gap under `unknown_schema_state` when the `Metadata.SchemaTarget` binding is unvouched; `ddl.database.denylist.forbid` name-keys create/alter/drop against a param `schemas:` list (no existence premise); `ddl.database.system.modify.forbid` name-keys the reserved system schemas (`information_schema`, `mysql`, `performance_schema`, `sys`, TiDB `metrics_schema`) as a uniform policy answer over divergent native leniency (MySQL ≥8.0 refuses `mysql` natively — 3552 — while 5.7 and TiDB accept it; probed); and `ddl.database.option.encryption.applicability` adjudicates `DEFAULT ENCRYPTION` per dialect — MySQL <8.0.16 is a proven 1064 refusal (blocker), TiDB parses-but-ignores (version-independent notice), an unresolved MySQL version owes a `target.version` gap |
| merge_alter_rules.go | Implements global merge-alter governance across statement batches |
| denylist_rules.go | Checks each DDL target and authored view dependency against protected identities, deduplicates direct identities, anchors hidden dependency findings at the authored root, and reports missing dependency facts without requiring column metadata |
| denylist_rules_test.go | Verifies per-target denylist evaluation, qualified-name resolution, tuple-identity deduplication across dotted names, and deterministic source ordering |
| size_rules.go | Implements metadata-backed rough row-size and index-key-length checks for create-table statements; the row-size check resolves the facts it actually consumes field by field — declared column/table charset first, then `instance.default_charset`; declared row_format first (DEFAULT counts as unresolved), then `instance.innodb_default_row_format` — so declaration-complete statements evaluate without an instance object and genuinely missing fields report field-ordered `missing_instance_fact` gaps while a proven over-limit finding still reports (issue #85 T06-A15); the key-length check resolves a candidate-bound family from `Metadata.Version` plus known-bit instance facts (MySQL page-size matrix 4K→768/8K→1536/16K→3072, MySQL 5.7 large-prefix interaction, TiDB 8.5 configurable `max-index-length` range 3072–12288) and reports bounded evidence gaps for missing/out-of-range version or ambiguous unknown instance facts instead of guessing |
| alter_compatibility_rules.go | Implements source-aware compatibility checks for metadata-backed change/modify column operations with fact-gated comparisons (an unknown source type never enters type-family/width checks), the T08 effective-default transition compare (`none`/`null`/`literal`/`current_timestamp`/`expression` classes — an omitted `DEFAULT` clause is a clearing transition), and the T08-R1 shared three-state `defaultComparison`: one verdict drives both `Evaluate` and `EvidenceGaps` — presence flips and class switches stay determined, same-class literals compare the `DefaultLiteral` kind+value identity inside a proven comparable domain (never `DefaultValue` display text; numeric pairs additionally require canonical-integer text on both sides — catalog scale text like `1.00` vs AST `1` stays unproven, T08-R2 — and a type that normalizes the literal on storage (`year` base type, e.g. MySQL `DEFAULT 1`→`2001`) makes a different-text numeric pair unproven on either column, T08-R3), same-class expressions compare `Known` non-empty fingerprints, and unproven identities report bounded `incomplete_source_column`/`source_column.default` fact deficits or `unproven_default_identity` (`target_column.default`, plus the shared fact on cross-domain pairs) comparison deficits instead of a determined finding — plus the existing `missing_source_column`/`incomplete_source_column` evidence-gap declarations with bounded `required_facts` emitted by every enabled, required, applicable rule that cannot obtain source-column facts — `requires_metadata` is accepted but inert (#83 T04-A/R1) |
| advanced_column_rules.go | Implements the T07 advanced-column rules: `ddl.alter.column.dependency.require` emits one blocker per ordered dependent of a dependency-scope DROP/CHANGE/RENAME source and projects the shared dependency gaps; `ddl.column.advanced.compatibility.require` enforces the frozen generated/expression-default/visibility product-version responsibility table with a strict `features` param (unknown names rejected, omitted means all three, empty list is loaded/inapplicable) |
| alter_semantic_rules.go | Implements rename-index forbids, metadata-gated MODIFY nullability transitions, unknown-prior-state advisories, explicit alter-column change forbids, normalized add-index naming/lifecycle rules (index syntax judged by index naming rules, `ADD CONSTRAINT ... UNIQUE` judged by `ddl.constraint.unique_key.name.prefix.require` under MySQL-family dialects while PostgreSQL keeps constraint-path attribution), lifecycle wrappers reporting the member-comparability gap through the rule-shape pairing, and conservative alter target-type-family rules |
| table_option_rules.go | Implements create-table option, foreign-key, and object-shape rules; the foreign-key forbid evaluates the same normalized `spec.Constraint` facts on CREATE table constraints and on ALTER `add_constraint` actions (MySQL/TiDB via `alter.Constraint`, PostgreSQL via the options vocabulary), emitting one finding per declared foreign key with table/constraint/ordered-columns/referenced-target/referential-action metadata — the CREATE/ALTER parity oracle of issue #90 T11 |
| drop_index_foreign_key_rules.go | Warns on a proven foreign key dependency for a standalone MySQL or TiDB index drop. |
| index_visibility_rules.go | Implements the T10 advanced-index rules: `ddl.alter.alter_index.exists.require` reuses the shared alter-object existence frame against `alter_index` targets (the member-collection gap is per-target — an all-`PRIMARY` target list resolves from primary-key identity facts and never emits an unrelated `target_table.indexes` gap, a `PRIMARY` target beside ordinary names keeps the ordinary collection gap for the ordinary names, and an ordinary-name target under an unvouched set or unproven stored-name space emits the member-collection gap — never a fabricated absence); `ddl.index.invisible.forbid` binds every declared invisibility event — `alter_index` transitions and `VISIBLE`/`INVISIBLE` attributes on create_table/create_index/add_index paths — with `{table, index, action, visibility}` metadata while authored `VISIBLE` stays silent; `ddl.index.advanced.compatibility.require` projects the frozen per-feature responsibility table (visibility, expression_keys, descending_keys, multi_valued, prefix_length, fulltext, spatial, global) through `spec.AssessAdvancedIndexes`, emitting determined findings with `{feature, reason_code, product, target_version, minimum_version}` metadata and feature-scoped bounded gaps when version evidence is missing or outside the validated series; the name-keyed index existence checks (`alter_index`, `drop_index`, `rename_index`) share one `indexExistenceRule` shell so a `primary` target resolves dialect-aware in each through `spec.ResolveIndexNameBinding` (member-first precedence — a TiDB member literally named `primary` owns the name; MySQL: the primary key itself — `primary` is reserved even with no PK present; TiDB: PK presence for drop, a real index object on non-handle tables for alter/rename, missing on PKIsHandle, `target_table.primary_key` gap when unvouched — member ownership of `primary` is ruled out only when the member name space is vouched and no real PK object occupies the name, a handle PK's synthesized fold never blocks a member — and an unprovable table trades the member-collection fact for `primary_key` on all-`primary` targets, keeping the member fact on TiDB where a member `primary` may own the name) |
| check_constraint_rules.go | Implements the T12 CHECK-constraint lifecycle rules over one arm resolver (`spec.ResolveCheckArm` — MySQL ≥8.0.16 enforced / <8.0.16 ignored / unvalidated unknown, TiDB flag ON enforced / OFF ignored / unobserved unknown) and the T12-R1 shared binding classifier: `ddl.constraint.check.not_enforced.notice` fires on declared or flipped NOT ENFORCED on real arms (a provably missing/non-check name means the flip refused — no enforcement claim), `ddl.constraint.check.ignored.notice` reveals declarations that provably parse-but-ignore while suppressing members carrying an authored enforcement clause only where the clause is a proven refusal — gated through `spec.CheckExplicitClauseRefused` so MySQL's ignored arm suppresses (the 1064 refusal, not ignored) while TiDB's flag-OFF arm keeps the ignored finding on authored clauses (accepts and ignores — R2 correction), `ddl.alter.alter_check.exists.require` and `ddl.alter.drop_check.exists.require` consume `spec.CheckAlterTarget`/`spec.CheckDropTarget` with the recovered `check_spelling` — CHECK spelling binds check members only (a secondary/unique/PK/FK name is the proven refusal), the generic keyword binds a lone check member (a cross-type same-name pair is the proven 3939 ambiguity), and `ddl.alter.alter_check.version.require` splits the MySQL floor per authored spelling (CHECK ≥8.0.16, generic ≥8.0.19 — probed on the 8.0.17 band anchor) and fires the same gate when a member carries `EnforcedUnproven` — an unalignable enforcement clause is an attributable evidence gap, never a guessed omission — unknown arms, versions, spellings, and name spaces all emit attributable gaps instead of fabricated pass/fail (issue #91 T12 + R1 + R2); R2-tail makes the unproven-binding gap side-aware through `checkBindingGapFacts` — each RequiredFacts entry names the actually unvouched collection or the `target_table.primary_key` fact when an unproven PK presence may hide a `primary` binding, never a blanket pair (T12-R2-tail) |
| register.go | Registers enabled DDL rules into the shared registry, including shipped alter-added index lifecycle rules, T09 standalone-action/subject-name wiring for index naming, existence, and lifecycle forbids, the three T10 advanced-index rules (alter-index existence, invisibility forbid, per-feature compatibility), the T11 foreign-key existence rule plus the ALTER-path selector wiring that gives foreign-key naming and `primary_key.columns.max_count` CREATE/ALTER parity (issue #90 T11), and the five T12 CHECK rules plus the check-naming subject selector for ALTER `add_constraint` and inline `alter.Constraints` CHECK declarations (issue #91 T12/R1), plus the thirty T14 topology/maintenance rules — eleven governance, nine applicability, and eight member-target rules bound to their normalized action names (issue #93 T14), and the six T17 database-lifecycle rules bound to `Metadata.SchemaTarget` (issue #96 T17) |
| table_rules_test.go | Verifies table comment and name-length rule behavior |
| primary_key_rules_test.go | Verifies primary-key requirement and shape rules |
| primary_key_semantic_rules_test.go | Verifies primary-key semantic rules for bigint/unsigned/auto-increment/not-null requirements |
| column_rules_test.go | Verifies column-count, comment, naming, default, nullability, and type rules |
| audit_column_rules_test.go | Verifies audit timestamp column rules |
| identifier_rules_test.go | Verifies create-table identifier-pattern, reserved-keyword, and reusable naming primitive behavior |
| index_rules_test.go | Verifies create-table index governance rules |
| index_standalone_t09_test.go | Verifies the T09 standalone/nested index unification contract through real spec shapes: standalone `CREATE INDEX` produces the same `ddl.index.*` findings a create-table entry produces (column count, secondary/unique prefix, pattern/keyword, duplicate, left-prefix, unique-overlap) plus the standalone `ddl.alter.drop_index.forbid` blocker with action/name/table metadata |
| index_facts_t09r1_test.go | Verifies the T09-R1 plain-comparability premise per non-plain mark: prefix parts, DESC parts, expression keys, predicates, included columns, GLOBAL, unmodeled options and unmodeled member rows each suppress duplicate/left-prefix/unique-overlap pairing while plain pairs keep every original finding, plus the R3 truncated-projection cells — an expression-bearing member's Columns omits hidden parts, so the left-prefix pairing uses a non-strict named-prefix check while provably unrelated members stay gap-free |
| index_create_table_t10r3_test.go | Verifies the T10-R3 create-table member-comparison gap at the rule layer: two different declarations inside one CREATE TABLE that pair under duplicate/left-prefix/unique-overlap column shape but carry a non-plain member report `unknown_table_state` + `target_table.indexes.key_parts` — self-pairs, non-pairing members, provable plain pairs, and disabled rules keep their exact outcomes |
| index_exists_t10r4_test.go | Verifies the T10-R4 spec-review corrections to the shared name-keyed index existence predicates: an unproven projected member name (`Index.NameUnknown`) never asserts existence, so a `primary` target resolves through the primary-key identity facts and the shared `spec.ResolvePrimaryNameBinding` tri-state — MySQL treats a provably absent PK plus an unprovable member name as confirmed absent while TiDB suppresses (a member `primary` may really own the name), and `snapshotHasIndex` binds only proven member names under an unvouched name space |
| index_exists_t10r5_test.go | Verifies the T10-R5 name-binding corrections at the rule layer: `pk2` on a renamed TiDB PK object answers exists on every name-keyed surface (`snapshotHasIndex`, alter/drop/rename targets) while the freed `primary` name no longer binds the object, a member literally named `primary` wins member-first on TiDB, and unvouched name spaces keep the ambiguous binding — never a fabricated presence or absence |
| index_exists_t10r6_test.go | Verifies the T10-R6 drop-primary-key existence routing at the rule layer: the freed `primary` name after a PK-object rename fires the proven-missing finding, member/`primary`-bound/ambiguous controls stay clean, and ambiguous bindings owe only the unproven side — `target_table.indexes` (TiDB member space) plus `target_table.primary_key` (withheld object facts) |
| constraint_fk_t11_test.go | Verifies the T11 foreign-key rule contract at the rule layer: `ddl.table.foreign_key.forbid` fires the identical finding shape on ALTER `add_constraint` and CREATE constraints (bare adds emit the empty authored name, composite key order and `on_delete`/`on_update` metadata preserved, every declared FK judged — not just the first), FK naming selectors cover ALTER subjects on both dialect paths, `primary_key.columns.max_count` counts the produced ALTER primary key's columns, and `ddl.alter.drop_foreign_key.exists.require` emits the proven-missing blocker while an unvouched constraint set reports the `target_table.constraints` gap (issue #90 T11) |
| type_family_rules_test.go | Verifies create-table type-family, char-length, and charset/collation rules |
| type_family_rules_t06a5_test.go | Verifies the T06-A5 declared-length contract at the rule layer: `limit>=1` constructor bounds with no policy-side database maximum, shipped default levels (char warning, varchar blocker) plus explicit blocker override, CHAR/VARCHAR type-gate exclusivity over INT/TEXT/BINARY/VARBINARY shapes, and the CREATE-only scope (ALTER ADD/MODIFY COLUMN never applicable — ALTER length policy stays with #87/T08) |
| alter_rules_test.go | Verifies action-level ALTER TABLE restriction rules |
| mysql_tidb_alter_action_rules.go | Implements MySQL/TiDB ALTER TABLE action notices, including hypothetical DROP COLUMN wording that does not claim the column exists |
| mysql_tidb_alter_action_rules_test.go | Verifies DROP COLUMN notice copy stays hypothetical and does not assert live-schema existence |
| metadata_rules_test.go | Verifies metadata-backed table, column, index, and primary-key existence rules plus standalone `CREATE INDEX` column existence, unknown/absent/incomplete state gaps, and deduped missing-column findings |
| object_lifecycle_rules_test.go | Verifies create-view, drop-table, truncate-table, metadata-backed lifecycle existence, and adaptive-hash caution rules, plus the drop-existence evidence-gap reporter guards (MySQL/TiDB unknown-state gap, snapshot-present suppression, PostgreSQL and non-applicable exclusion, truncate isolation) |
| lifecycle_t16_rules_test.go | Verifies the T16 rules through stub metadata projections: LIKE/CTAS source existence (present, proven-absent, unvouched, ambiguous), the ordered rename verdicts (source absent → blocker, destination occupied → blocker, prior-pair-vacated destination accepted, produced-then-consumed source refused, `IF EXISTS` arming), the ALTER-vs-standalone self-pair distinction (probed no-op vs probed 1050 — present/absent/unknown sources, temporary identities, cross-schema same-name), inbound-FK truncate (proven edge → 1701, unvouched space → gap, proven edge + unvouched tail → blocker without redundant gap), and the TiDB local-temporary refusals on temporary-bound targets (issue #95 T16, R1) |
| merge_alter_rules_test.go | Verifies global merge-alter governance rules |
| alter_compatibility_rules_test.go | Verifies source-aware compatibility checks for change/modify column operations, including the inert `requires_metadata` boundary, gap/finding coexistence, partial-fact `required_facts` selection, and the CHANGE COLUMN `OldName` source-lookup regression |
| size_rules_test.go | Verifies metadata-backed row-size and index-key-length checks |
| size_rules_t06a15_test.go | Verifies the T06-A15 row-size field-level fact resolution at the rule layer: declaration-complete statements evaluate under nil/empty/full instance pointer shapes, missing `default_charset`/`innodb_default_row_format` emit a single field-ordered `missing_instance_fact` gap, column-over-table and declaration-over-instance precedence hold, `ROW_FORMAT=DEFAULT` resolves as unknown, the strict 65535 boundary and COMPACT/REDUNDANT estimates stay byte-identical, a proven over-limit finding coexists with the row-format gap, the declared non-InnoDB scope skip stays silent, and non-MySQL-family statements keep the legacy instance-object gate |
| size_rules_t06a15r1_test.go | Verifies the T06-A15-R1 declared-COMPRESSED row-format identity: a declared `COMPRESSED` keeps its own identity over any instance default (never deferred, never gapped, never laundered into `metadata.row_format`), never enters the COMPACT/REDUNDANT payload branches, while declared COMPACT/REDUNDANT/DYNAMIC and the DEFAULT/instance-default path keep their existing behavior |
| key_length_version_test.go | Verifies the T04-B version-dependent key-length contract: missing target/observed version emits `missing_target_version`, out-of-range emits `target_version_out_of_validated_range`, MySQL 5.7 with unknown `innodb_large_prefix` emits `missing_instance_fact`, deterministic violations still surface alongside gaps, and resolved bounds produce documented findings |
| alter_semantic_rules_test.go | Verifies semantic alter rename-index, explicit alter-column change, alter-added index lifecycle, and conservative target-type-family rules plus registration order, with T09 updates pinning the index-syntax-vs-constraint naming split (ALTER `ADD INDEX`/`ADD UNIQUE KEY` judged by `ddl.alter.add_index.*` naming, `ADD CONSTRAINT ... UNIQUE` by `ddl.constraint.unique_key.name.prefix.require`, PostgreSQL keeps constraint attribution) and lifecycle redundancy findings attributed to the statement-added index |
| table_option_rules_test.go | Verifies create-table option and object-shape rules |
| table_split_compact_r8_rules.go | T23-R8/R9 standalone physical-layout statements (issue #102): `ddl.table.split_region.exists.require`/`ddl.table.compact.exists.require` (blockers) bind the target table through the shared operation-existence shell; `ddl.tidb.table.split_region.valid` (blocker) audits SPLIT through `spec.SplitRegionOutcome` — temporary/clause-on-nonpartitioned/clustered-primary/missing-index/arity/NULL/non-numeric/REGIONS-bound/missing-member refusals plus the int-handle BETWEEN `split_bound_not_increasing`/`split_step_too_small` refusals as findings, unproven premises as named gaps — `missing_instance_fact` for catalog/instance facts (`table.handle_columns`, `table.index_members`, `table.partitioned`, `table.partition_names`, `table.member_column_types`, `instance.split_region_max_num`) and `unproven_statement_fact` for statement-side analysis boundaries (`statement.split_value_foldability`, `statement.split_bound_relation`, `statement.split_bound_conversion`); `ddl.tidb.table.compact.valid` (blocker) audits COMPACT through `spec.CompactTableOutcome` — replica-kind/non-TiKV/non-partitioned/missing-member refusals, the proven no-TiFlash arm as a bounded warning finding (upstream emits a warning no-op, never a refusal), and the unproven store/partitioned/members premises as named gaps — a proven non-table SPLIT target stays a bounded undecidable without a fact name |
| auto_random_t23_test.go | T23 coverage: the refusal matrix (type/auto_increment/default/bit bounds/incremental floor/no-PK/nonclustered/non-first-member/mode-off), the unobserved-mode evidence gap, the unsigned sign-bit edge (15,42 pass vs 15,41 refuse), MySQL silence, and the `auto_increment.require` AUTO_RANDOM acceptance under TiDB only |
| auto_increment_t06a10_test.go | Verifies the T06-A10 rule boundaries: `required=false` and `enabled=false` silence the single-member PK auto_increment rule, a composite PK is skipped by member count rather than satisfied, the init-value rule enforces exact equality (7/9 reject, 8 passes, omission silent) with `value` construction bounded at ≥1 and a default blocker level |
| primary_key_type_t06a11_test.go | Verifies the T06-A11 BIGINT/UNSIGNED rule boundaries: `required=false` silences each single-member rule, the default level stays blocker, a non-bool `required` fails construction, a composite PK is skipped by member count rather than satisfied, and the two rules are proven independent — signed BIGINT satisfies BIGINT while violating UNSIGNED, and INT UNSIGNED does the reverse |
| not_null_t06a12_test.go | Verifies the T06-A12 ordinary-column NOT NULL rule boundaries: `required=false` keeps the rule loaded but non-applicable (distinct from `enabled=false` unloading it), non-bool `required`/`allow_time_null` fail construction, the shipped defaults stay `warning`/`required=true`/`allow_time_null=true`, the DATETIME exemption follows `allow_time_null` while the TEXT exemption stays independent of it, per-column attribution on the mixed table reports only the violating column, and the rule stays CREATE-scoped — ALTER statements are never applicable |
| type_forbid_t06a13_test.go | Verifies the T06-A13 type-family forbid boundaries: each family's registered predicate matches only its frozen columns (blob/text excluding JSON, timestamp excluding DATETIME), `forbid=false` keeps the rule loaded but non-applicable vs `enabled=false` unloading it, declaration order binds findings to owning columns, and a non-bool `forbid` fails construction |
| table_option_t06a14_test.go | Verifies the T06-A14 table-option allowlist boundaries: the six-role matrix pins allowed pass, denied strict+optional blockers, omitted-strict blocker (`actual=""`), and omitted-optional pass per family, `enabled=false` never loads the rule, shipped fallback defaults (`values` per rule, `require_explicit=true`) hold, non-string `values` and non-bool `require_explicit` fail construction, membership is case-insensitive while `actual` stays verbatim, and the rules stay CREATE-scoped — ALTER and PostgreSQL statements are never applicable |
| register_test.go | Verifies policy-backed DDL rule registration, deterministic ordering, and metadata-backed MODIFY nullability behavior |
| postgresql_object_lifecycle_rules_test.go | Verifies PG object lifecycle rules with positive, negative, cross-dialect, and registration coverage |
| postgresql_materialized_view_refresh_rules_test.go | Verifies PG refresh materialized view rules with positive, negative, cross-dialect, registration, and defaults coverage |
| postgresql_alter_table_rules_test.go | Verifies PG alter table gap rules with positive, negative, cross-dialect, registration, and defaults coverage |
| postgresql_type_lifecycle_rules_test.go | Verifies PG type lifecycle rules with positive, negative, cross-dialect, registration, and defaults coverage |
| postgresql_domain_lifecycle_rules_test.go | Verifies PG domain lifecycle rules with positive, negative, cross-dialect, registration, and defaults coverage |
| postgresql_extension_lifecycle_rules_test.go | Verifies PG extension lifecycle rules with positive, negative, cross-dialect, registration, and defaults coverage |
| postgresql_function_lifecycle_rules.go | Implements PostgreSQL-only function/procedure lifecycle rules: create-function notice, create-function security-definer warn, create-or-replace-function advisory, drop-function advisory, create-procedure notice, drop-procedure advisory |
| postgresql_advanced_view_lifecycle_rules.go | Implements PostgreSQL-only advanced view lifecycle rules: create-or-replace-view advisory, create-temp-view notice, create-view check-option notice, alter-view rename notice, alter-view set-schema notice, drop-view cascade warn |
| postgresql_foreign_table_change_rules.go | Checks qualified PostgreSQL 17 foreign-table actions. |
| postgresql_wrapper_change_rules.go | Checks PostgreSQL 17 wrapper targets, routines, owner and ordered options. |
| postgresql_foreign_object_lifecycle_rules.go | Implements PostgreSQL-only foreign object lifecycle rules: create/alter/drop foreign table, foreign server, user mapping, and foreign data wrapper notices/warnings |
| postgresql_annotation_lifecycle_rules.go | Implements PostgreSQL-only annotation lifecycle rules: comment-on notice, comment-on remove notice, security-label notice, security-label remove notice |
| postgresql_annotation_lifecycle_rules_test.go | Verifies PG annotation lifecycle rules with positive, negative, cross-dialect, null/non-null skip, registration, and defaults coverage |
| postgresql_event_rule_lifecycle_rules.go | Implements PostgreSQL-only event trigger and rewrite rule lifecycle rules: create/alter/drop event trigger notices/warnings, create/alter/drop rule notices/warnings |
| postgresql_event_rule_lifecycle_rules_test.go | Verifies PG event trigger and rule lifecycle rules with positive, negative, cross-dialect, action-specific disable-vs-enable, registration, and defaults coverage |
| postgresql_collation_lifecycle_rules.go | Implements PostgreSQL-only collation lifecycle rules: create/alter collation notices, drop collation warning |
| postgresql_collation_lifecycle_rules_test.go | Verifies PG collation lifecycle rules with positive, cross-dialect, wrong-operation, and registry coverage |
| postgresql_statistics_lifecycle_rules.go | Implements PostgreSQL-only statistics lifecycle rules: create/alter statistics notices, drop statistics warning |
| postgresql_statistics_lifecycle_rules_test.go | Verifies PG statistics lifecycle rules with positive, cross-dialect, wrong-operation, and registry coverage |
| postgresql_semantic_object_lifecycle_rules.go | Implements PostgreSQL-only aggregate, operator, and conversion lifecycle rules: create/alter notices, drop warnings |
| postgresql_semantic_object_lifecycle_rules_test.go | Verifies PG aggregate/operator/conversion lifecycle rules with positive, cross-dialect, wrong-operation, and registry coverage |
| postgresql_operator_family_lifecycle_rules.go | Implements PostgreSQL-only operator class/family lifecycle rules: create/alter operator family/class notices, drop operator family/class warnings |
| postgresql_operator_family_lifecycle_rules_test.go | Verifies PG operator family/class lifecycle rules with positive, cross-dialect, wrong-operation, and registry coverage |
| postgresql_text_search_change_rules.go | Checks qualified PostgreSQL text search changes and built-in token and dictionary premises. |
| postgresql_text_search_lifecycle_rules.go | Implements PostgreSQL-only text search lifecycle rules: create/alter text search configuration/dictionary/parser/template notices, drop text search configuration/dictionary/parser/template warnings |
| postgresql_text_search_lifecycle_rules_test.go | Verifies PG text search lifecycle rules with positive, cross-dialect, wrong-operation, and registry coverage |
| object_metadata_projection_test.go | Verifies `projectObjectMetadata` helper and object metadata projection across all PG lifecycle rule families covering confirmed, not_found, ambiguous, unavailable statuses, sensitive attribute filtering, and finding count preservation |

## Exports

- `Register(registry *rule.Registry, cfg policy.Policy) error`

## Dependencies
- Upstream: future application rule assembly and higher-level audit services
- Downstream: `internal/domain/policy`, `internal/domain/rule`, `internal/domain/spec`

## Rule IDs

- `ddl.table.comment.require`
- `ddl.table.name.max_length`
- `ddl.table.name.prefix.require`
- `ddl.table.name.suffix.require`
- `ddl.table.name.contains.require`
- `ddl.table.primary_key.require`
- `ddl.table.primary_key.columns.max_count`
- `ddl.table.primary_key.bigint.require`
- `ddl.table.primary_key.unsigned.require`
- `ddl.table.primary_key.auto_increment.require`
- `ddl.table.primary_key.not_null.require`
- `ddl.table.columns.min_count`
- `ddl.table.audit_columns.require`
- `ddl.column.comment.require`
- `ddl.column.name.max_length`
- `ddl.column.name.prefix.require`
- `ddl.column.name.suffix.require`
- `ddl.column.name.contains.require`
- `ddl.table.name.pattern.require`
- `ddl.column.name.pattern.require`
- `ddl.index.name.pattern.require`
- `ddl.table.name.keyword.forbid`
- `ddl.column.name.keyword.forbid`
- `ddl.index.name.keyword.forbid`
- `ddl.constraint.primary_key.name.prefix.require`
- `ddl.constraint.primary_key.name.suffix.require`
- `ddl.constraint.primary_key.name.contains.require`
- `ddl.constraint.unique_key.name.prefix.require`
- `ddl.constraint.unique_key.name.suffix.require`
- `ddl.constraint.unique_key.name.contains.require`
- `ddl.constraint.foreign_key.name.prefix.require`
- `ddl.constraint.foreign_key.name.suffix.require`
- `ddl.constraint.foreign_key.name.contains.require`
- `ddl.constraint.check.name.prefix.require`
- `ddl.constraint.check.name.suffix.require`
- `ddl.constraint.check.name.contains.require`
- `ddl.column.varchar.max_length`
- `ddl.column.blob_text.forbid`
- `ddl.column.json.forbid`
- `ddl.column.bit.forbid`
- `ddl.column.timestamp.forbid`
- `ddl.column.char.max_length`
- `ddl.column.charset.allowlist`
- `ddl.column.collation.allowlist`
- `ddl.column.charset_collation.match.require`
- `ddl.column.default.require`
- `ddl.column.not_null.require`
- `ddl.column.float_double.forbid`
- `ddl.index.total.max_count`
- `ddl.index.columns.max_count`
- `ddl.index.unique.prefix.require`
- `ddl.index.unique.suffix.require`
- `ddl.index.unique.contains.require`
- `ddl.index.secondary.prefix.require`
- `ddl.index.secondary.suffix.require`
- `ddl.index.secondary.contains.require`
- `ddl.index.fulltext.prefix.require`
- `ddl.index.fulltext.suffix.require`
- `ddl.index.fulltext.contains.require`
- `ddl.index.key_length.max_bytes.require`
- `ddl.index.duplicate.forbid`
- `ddl.index.redundant_left_prefix.forbid`
- `ddl.index.redundant_unique_overlap.forbid`
- `ddl.alter.drop_column.forbid`
- `ddl.alter.drop_primary_key.forbid`
- `ddl.alter.drop_index.forbid`
- `ddl.alter.rename_table.forbid`
- `ddl.alter.rename_column.forbid`
- `ddl.alter.change_column.forbid`
- `ddl.alter.modify_column.forbid`
- `ddl.alter.rename_index.forbid`
- `ddl.alter.drop_partition.forbid`
- `ddl.alter.truncate_partition.forbid`
- `ddl.alter.exchange_partition.warn`
- `ddl.alter.drop_partition.applicability`
- `ddl.alter.truncate_partition.applicability`
- `ddl.alter.exchange_partition.applicability`
- `ddl.alter.drop_partition.target`
- `ddl.alter.truncate_partition.target`
- `ddl.alter.exchange_partition.target`
- `ddl.alter.exchange_partition.counterpart`
- `ddl.alter.modify_column.target_type_family.allowlist`
- `ddl.alter.change_column.target_type_family.allowlist`
- `ddl.alter.modify_column.compatibility.require`
- `ddl.alter.change_column.compatibility.require`
- `ddl.alter.table_option.compatibility.require`
- `ddl.alter.online_ddl.applicability`
- `ddl.alter.online_ddl.warn`
- `ddl.tidb.alter.compat_options.notice`
- `ddl.alter.rebuild.warn`
- `ddl.alter.keys_toggle.notice`
  Uses the observed MyISAM engine to distinguish stopping nonunique index maintenance from rebuilding disabled nonunique indexes.
- `ddl.alter.charset_conversion.applicability`
- `ddl.alter.charset_conversion.warn`
- `ddl.alter.table_option.applicability`
- `ddl.alter.table_option.warn`
- `ddl.alter.modify_column.explicit_nullability_change.forbid`
- `ddl.alter.modify_column.explicit_nullability_change.unknown_prior_state.advisory`
- `ddl.alter.change_column.explicit_nullability_change.forbid`
- `ddl.alter.modify_column.explicit_default_change.forbid`
- `ddl.alter.change_column.explicit_default_change.forbid`
- `ddl.alter.modify_column.explicit_auto_increment_change.forbid`
- `ddl.alter.change_column.explicit_auto_increment_change.forbid`
- `ddl.alter.add_index.columns.max_count`
- `ddl.alter.add_index.duplicate.forbid`
- `ddl.alter.add_index.redundant_left_prefix.forbid`
- `ddl.alter.add_index.redundant_unique_overlap.forbid`
- `ddl.alter.add_index.unique.prefix.require`
- `ddl.alter.add_index.unique.suffix.require`
- `ddl.alter.add_index.unique.contains.require`
- `ddl.alter.add_index.secondary.prefix.require`
- `ddl.alter.add_index.secondary.suffix.require`
- `ddl.alter.add_index.secondary.contains.require`
- `ddl.alter.add_index.fulltext.prefix.require`
- `ddl.alter.add_index.fulltext.suffix.require`
- `ddl.alter.add_index.fulltext.contains.require`
- `ddl.table.comment.max_length`
- `ddl.table.engine.allowlist`
- `ddl.table.row_size.max_bytes.require`
- `ddl.table.charset.allowlist`
- `ddl.table.collation.allowlist`
- `ddl.table.row_format.allowlist`
- `ddl.table.auto_increment.init_value.require`
- `ddl.table.foreign_key.forbid`
- `ddl.table.partition.forbid`
- `ddl.table.create_like.forbid`
- `ddl.table.create_as.forbid`
- `ddl.view.create.forbid`
- `ddl.table.drop.forbid`
- `ddl.table.drop.exists.require`
- `ddl.table.drop.adaptive_hash.warn`
- `ddl.table.drop.rows.max_count`
- `ddl.table.truncate.forbid`
- `ddl.table.truncate.exists.require`
- `ddl.table.truncate.adaptive_hash.warn`
- `ddl.table.truncate.cascade.warn` uses the PostgreSQL 17 count of additional ordinary or partitioned tables. A positive count warns, a verified zero clears the check, and an unavailable count on a potentially eligible statement yields an evidence gap.
- `ddl.table.truncate.rows.max_count`: PostgreSQL 17 checks each explicitly qualified ordinary table against the configured estimate limit; it does not total targets or follow cascades.
- `ddl.alter.merge.mysql.require`
- `ddl.alter.merge.tidb.require`
- `ddl.table.denylist.forbid`
- `ddl.table.exists.create.forbid`
- `ddl.table.exists.alter.require`
- `ddl.alter.add_column.exists.forbid`
- `ddl.alter.drop_column.exists.require`
- `ddl.alter.modify_column.exists.require`
- `ddl.alter.change_column.exists.require`
- `ddl.alter.change_column.target.exists.forbid`
- `ddl.alter.rename_column.exists.require`
- `ddl.alter.rename_column.target.exists.forbid`
- `ddl.alter.rename_column.version.require`
- `ddl.alter.add_index.exists.forbid`
- `ddl.alter.drop_index.exists.require`
- `ddl.alter.rename_index.exists.require`
- `ddl.alter.drop_primary_key.exists.require`
- `ddl.alter.drop_foreign_key.exists.require`
- `ddl.alter.set_default.exists.require`
- `ddl.alter.drop_default.exists.require`
- `ddl.alter.column_position.exists.require`
- `ddl.create_index.columns.exists.require`
- `ddl.database.create.notice`
- `ddl.database.drop.warn`
- `ddl.pg.create_schema.notice`
- `ddl.pg.drop_index.advisory`
- `ddl.pg.alter.add_column.non_null_no_default.warn`
- `ddl.pg.alter.add_unique_constraint.concurrent_index.advisory`
- `ddl.pg.alter.drop_constraint.advisory`
- `ddl.pg.drop_schema.advisory`
- `ddl.pg.drop_schema.cascade.warn`
- `ddl.pg.create_sequence.cycle.warn`
- `ddl.pg.alter_sequence.restart.warn`
- `ddl.pg.alter_sequence.cycle.warn`
- `ddl.pg.drop_sequence.advisory`
- `ddl.pg.drop_sequence.cascade.warn`
- `ddl.pg.drop_materialized_view.advisory`
- `ddl.pg.drop_materialized_view.cascade.warn`
- `ddl.pg.refresh_materialized_view.concurrently.warn`
- `ddl.pg.refresh_materialized_view.no_data.notice`
- `ddl.pg.alter.drop_column.advisory`
- `ddl.pg.alter.validate_constraint.advisory`
- `ddl.pg.alter.add_column.nullable.notice`
- `ddl.pg.alter.set_schema.advisory`
- `ddl.pg.alter.owner.advisory`
- `ddl.pg.alter.enable_trigger.notice`
- `ddl.pg.alter.disable_trigger.warn`
- `ddl.pg.alter.attach_partition.advisory`
- `ddl.pg.alter.detach_partition.warn`
- `ddl.pg.alter.set_logged.notice`
- `ddl.pg.alter.set_unlogged.notice`
- `ddl.pg.alter.replica_identity_full.warn`
- `ddl.pg.alter.replica_identity_nothing.warn`
- `ddl.pg.alter.replica_identity_using_index.notice`
- `ddl.pg.create_type.enum.notice`
- `ddl.pg.alter_type.add_value.advisory`
- `ddl.pg.alter_type.add_value.position.notice`
- `ddl.pg.drop_type.advisory`
- `ddl.pg.drop_type.cascade.warn`
- `ddl.pg.create_type.composite.notice`
- `ddl.pg.alter_type.composite_rename.notice`
- `ddl.pg.alter_type.composite_set_schema.notice`
- `ddl.pg.alter_type.add_attribute.notice`
- `ddl.pg.alter_type.drop_attribute.warn`
- `ddl.pg.alter_type.alter_attribute_type.warn`
- `ddl.pg.alter_type.rename_attribute.notice`
- `ddl.pg.create_domain.notice`
- `ddl.pg.alter_domain.constraint.notice`
- `ddl.pg.alter_domain.default.notice`
- `ddl.pg.alter_domain.not_null.notice`
- `ddl.pg.alter_domain.rename.notice`
- `ddl.pg.drop_domain.advisory`
- `ddl.pg.drop_domain.cascade.warn`
- `ddl.pg.grant.table_privilege.notice`
- `ddl.pg.grant.table_privilege.all.warn`
- `ddl.pg.revoke.table_privilege.notice`
- `ddl.pg.revoke.table_privilege.cascade.warn`
- `ddl.pg.create_extension.notice`
- `ddl.pg.create_extension.cascade.warn`
- `ddl.pg.alter_extension.update.notice`
- `ddl.pg.alter_extension.set_schema.notice`
- `ddl.pg.drop_extension.advisory`
- `ddl.pg.drop_extension.cascade.warn`
- `ddl.pg.alter_extension.add_member.notice`
- `ddl.pg.alter_extension.drop_member.warn`
- `ddl.pg.create_publication.notice`
- `ddl.pg.alter_publication.notice`
- `ddl.pg.drop_publication.warn`
- `ddl.pg.create_subscription.notice`
- `ddl.pg.alter_subscription.notice`
- `ddl.pg.alter_subscription.disable.warn`
- `ddl.pg.drop_subscription.warn`
- `ddl.pg.create_function.notice`
- `ddl.pg.create_function.security_definer.warn`
- `ddl.pg.create_or_replace_function.advisory`
- `ddl.pg.drop_function.advisory`
- `ddl.pg.create_procedure.notice`
- `ddl.pg.drop_procedure.advisory`

The MySQL INSTANT ADD COLUMN applicability check shares table and action premises with coverage and ordered state.

- `ddl.pg.create_statistics.notice`
- `ddl.pg.alter_statistics.notice`
- `ddl.pg.drop_statistics.warn`

## Milestone 4 Planned Create-Table Surface

Milestone 4 is the remaining create-table breadth push. The following rule IDs are pinned now so later tasks can implement them without churn. These IDs are planned surface, not shipped behavior yet.

Milestone 4 is intentionally still create-table scoped:

- no live metadata dependencies
- no new parser-owned domain leakage
- no claims of source-to-target alter compatibility

Within that create-table scope, Milestone 4 is the line where DeltaScope aims to exceed `gAudit` specifically on `CREATE TABLE` breadth by closing the remaining offline-safe gaps around:

- identifier syntax and reserved-keyword governance
- blob/json/bit/timestamp and char-length type-family policy
- column charset/collation allowlists plus charset-collation coherence
- deeper redundant-index detection beyond exact duplicates
- row-format and auto-increment-init table-option checks

## Alter Helper Surface

Shared alter helpers in `common.go` now cover the richer parser-neutral alter stream:

- applicability checks for selected alter actions
- locating matching alter records by action
- matching closed-switch standalone DDL action payloads such as PostgreSQL `DROP INDEX` and standalone `ALTER INDEX ... RENAME TO ...`
- extracting target column and index definitions
- extracting explicit statement-local column change facts
- checking whether nullability/default/auto-increment changes are explicitly requested
- comparing explicit MODIFY nullability against a confirmed source column without treating missing state as known
- extracting old/new names for rename-style alters
- detecting column renames from parser-neutral names only
- reading normalized table-option values
- classifying target column types into coarse families without claiming source-to-target compatibility
- projecting alter-added indexes into parser-neutral index lists for shared add-index governance
- projecting all alter-added indexes into parser-neutral index lists for shared lifecycle governance

## Semantic Alter Surface

The first semantic alter batch currently covers:

- `ddl.alter.rename_index.forbid`
- `ddl.alter.modify_column.explicit_nullability_change.forbid`
- `ddl.alter.modify_column.explicit_nullability_change.unknown_prior_state.advisory`
- `ddl.alter.change_column.explicit_nullability_change.forbid`
- `ddl.alter.modify_column.explicit_default_change.forbid`
- `ddl.alter.change_column.explicit_default_change.forbid`
- `ddl.alter.modify_column.explicit_auto_increment_change.forbid`
- `ddl.alter.change_column.explicit_auto_increment_change.forbid`
- `ddl.alter.add_index.unique.prefix.require`
- `ddl.alter.add_index.unique.suffix.require`
- `ddl.alter.add_index.unique.contains.require`
- `ddl.alter.add_index.secondary.prefix.require`
- `ddl.alter.add_index.secondary.suffix.require`
- `ddl.alter.add_index.secondary.contains.require`
- `ddl.alter.add_index.fulltext.prefix.require`
- `ddl.alter.add_index.fulltext.suffix.require`
- `ddl.alter.add_index.fulltext.contains.require`
- `ddl.alter.add_index.columns.max_count`
- `ddl.alter.add_index.duplicate.forbid`
- `ddl.alter.add_index.redundant_left_prefix.forbid`
- `ddl.alter.add_index.redundant_unique_overlap.forbid`
- `ddl.alter.modify_column.target_type_family.allowlist`
- `ddl.alter.change_column.target_type_family.allowlist`

## Object-Scope Denylist Surface

The DDL denylist rule is intentionally simple and policy-driven:

- `ddl.table.denylist.forbid`
- matches by `schemas`, `tables`, or `qualified_tables`
- consumes request schema context from `statement.Metadata.Schema`
- stays inert by default because the shipped policy keeps those lists empty

The `target_type_family.allowlist` rules are intentionally conservative in offline mode:

- they inspect only the extracted target column definition
- they use coarse target type-family allowlists
- they do not claim to prove end-to-end source-to-target compatibility without live schema context
- under the default policy, `ddl.alter.change_column.forbid` stays stricter, so the change-column allowlist acts as a follow-on guard only after that coarse forbid is intentionally relaxed

The explicit `*_change.forbid` rules are narrower:

- they only fire when the statement-local extractor marked a nullability/default/auto_increment change explicitly
- they do not claim to prove wider type or unsigned transitions
- the `change_column` variants also sit behind the stricter default `ddl.alter.change_column.forbid` gate unless a team intentionally relaxes it

The alter-added index lifecycle rules reuse the existing create-table index rule bodies by projecting `ADD CONSTRAINT` index payloads into temporary parser-neutral index lists before evaluation.

Within this batch:

- prefix checks reuse the existing create-table prefix rule body
- add-index width checks reuse the existing create-table index-column-count rule body
- add-index duplicate checks reuse the existing create-table duplicate-index rule body
- add-index redundant-index checks now also reuse the existing create-table left-prefix and unique-overlap rule bodies by projecting current snapshot indexes plus newly added indexes into one lifecycle view

Those alter-added index lifecycle rules are part of the normal `Register(...)` path when their policies are enabled.

The next source-aware alter batch is intentionally prepared with honest names:

- `explicit_*_change.forbid` rule IDs only claim statement-local explicit change detection
- `target_type_family.allowlist` IDs still describe target-side allowlists, not source-to-target compatibility
- alter-add-index helper seams project parser-neutral index payloads without inventing live schema state

## Source-Aware Compatibility Surface

The first source-aware alter compatibility batch now covers:

- same-family change/modify operations that shrink string length
- integer-width narrowing
- signedness changes
- nullable to not-null tightening
- auto-increment removal
- family changes between source and target column definitions
- `ALTER TABLE ...` option changes for `engine`, `charset`, `collation`, `row_format`, and `auto_increment` against the current snapshot

These compatibility rules are intentionally limited:

- they require a live `TargetTable` snapshot
- they compare only current source shape and requested target shape
- they do not claim row-level data validation or full runtime safety

## Metadata-Backed Existence Surface

The metadata-backed DDL existence batch covers:

- create-table target table already exists
- alter-table target table must exist
- add-column target already exists
- drop/modify/change/rename column target must exist
- add-index target already exists
- drop/rename index target must exist
- drop primary key target must exist
- standalone `CREATE INDEX` referenced columns must exist on the target table

These rules consume a request-local ordered schema view instead of a raw live snapshot:

- in metadata-aware mode the view is seeded by the provider snapshot (loaded once per table per request)
- for MySQL/TiDB, fully audited in-batch statements derive later pre-states (`CREATE TABLE`, exactly-one plain `ADD COLUMN`, exactly-one ordinary single-column `MODIFY` of a VARCHAR or integer column — not a declaration that writes `PRIMARY KEY`, and not a TiDB known primary key whose signedness changes — standalone `CREATE INDEX`, a bounded single-pair `RENAME`, a bounded single-target `DROP`, plus `TRUNCATE`/DML statistic clearing), so a later statement never sees a stale pre-batch snapshot and offline batches can still satisfy existence premises. A non-precise `MODIFY` tombstones every named table identity and already-loaded dependents of those identities. A precise replacement is withheld when a loaded foreign key cannot be recomputed, so the target and that dependent become unknown together
- `policy.Enabled` still controls whether the rule is registered at all
- for PostgreSQL, M3-T2 (#160) adds a bounded prospective path only for a plain ordinary in-batch `CREATE TABLE` with proven exact user columns: single-action `ADD`/`DROP`/`RENAME COLUMN` and `CREATE INDEX` resolve from those names with zero `unproven_column_identity` gaps, while `ALTER TABLE IF EXISTS`, catalog/temp targets, `LIKE`/`INHERITS`/`OF type`, partition roots, multi-action ALTERs and any table whose columns stayed unknown keep the legacy live-catalog finding/gap contract; dependency-bearing columns and objects make RESTRICT drops owe `column.pg_dependencies` rather than claim success
- `ddl.table.exists.create.forbid`, `ddl.table.exists.alter.require`, every column/index member-existence rule (`add`/`drop`/`modify`/`change`/`rename` column and `add`/`drop`/`rename` index), `ddl.alter.drop_primary_key.exists.require`, `ddl.alter.drop_foreign_key.exists.require`, and `ddl.create_index.columns.exists.require` declare `unknown_table_state` evidence gaps on MySQL/TiDB when the ordered state cannot prove the premise (instead of silently skipping); `ddl.create_index.columns.exists.require` emits a single `table_not_found` blocker against a confirmed-absent table and deduped `missing_column` blockers in source order otherwise. The projection is dialect-gated: PostgreSQL keeps its legacy finding/skip contract on every request shape
- the remaining existence rules still skip silently when no usable snapshot is attached

## Metadata-Backed Sizing Surface

The current sizing rules are intentionally rough but honest:

- `ddl.table.row_size.max_bytes.require`
- `ddl.index.key_length.max_bytes.require`
- the row-size check evaluates on declared inputs alone when they suffice and falls back per field to `instance.default_charset`/`instance.innodb_default_row_format`; a missing required field reports a `missing_instance_fact` gap and lowers coverage to unverified instead of silently passing — the index-key check still requires instance facts for default charset, default row format, and large-prefix behavior
- they estimate maximum row and key length from parser-neutral column definitions
- they are designed as conservative preflight guards, not as execution-plan or storage-engine simulators
- `ddl.index.key_length.max_bytes.require` resolves a candidate-bound family from `Metadata.Version` plus known-bit instance facts (issue #83 T04-B): COMPACT/REDUNDANT → 767 in every validated MySQL series; DYNAMIC/COMPRESSED scales with `innodb_page_size` (4K → 768, 8K → 1536, 16K/larger applicable → 3072), and a 5.7 page bound additionally needs `innodb_large_prefix` proven ON (proven OFF → 767 for all row formats). Unobserved page size expands the candidates to {768, 1536, 3072} instead of assuming 16K; TiDB 8.5.x reads the live `max-index-length` config and an unknown value yields candidates {3072, 12288} rather than asserting the default. The check resolves only when all candidates agree — totals inside the ambiguous range emit `missing_instance_fact` naming the absent facts; a missing version emits `missing_target_version` (or `target_version_out_of_validated_range` outside the validated series); totals exceeding every candidate bound are still reported as proven findings alongside the gap.

## Object Lifecycle Surface

The lifecycle rule batch now also covers:

- `ddl.view.create.forbid`
- `ddl.table.drop.forbid`
- `ddl.table.drop.exists.require`
- `ddl.table.drop.adaptive_hash.warn`
- `ddl.table.truncate.forbid`
- `ddl.table.truncate.exists.require`
- `ddl.table.truncate.adaptive_hash.warn`

Within this batch:

- create-view, drop-table, and truncate-table statements are distinguished through `spec.DDL.Operation`
- drop/truncate existence checks remain metadata-gated and only fire when a live `TargetTable` snapshot is attached
- adaptive-hash cautions remain metadata-gated and only fire when instance facts report `innodb_adaptive_hash_index=ON`
- row-count cautions remain metadata-gated and only fire when the snapshot carries `table_rows`

## Merge Alter Surface

The global merge-alter rule batch now covers:

- `ddl.alter.merge.mysql.require`
- `ddl.alter.merge.tidb.require`

These rules evaluate full statement batches instead of individual statements:

- repeated `ALTER TABLE` statements on the same table are grouped per dialect
- MySQL merge enforcement is enabled by default
- TiDB merge enforcement is shipped but relaxed by default

## Update Rule
- If members/interfaces/dependencies change, update this file in same change.
