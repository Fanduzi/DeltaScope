# Domain Policy Module

Policy model for rule configuration and future audit settings.

The default PostgreSQL ADD FOREIGN KEY targets blocker checks exact relation and column identities, referenced key eligibility, and column counts.

The default PostgreSQL `USING INDEX` blocker checks the catalog prerequisites for PRIMARY KEY and UNIQUE attachment.

The default PostgreSQL CHECK name rule blocks proven exact name collisions for a single explicitly named CHECK.

The default PostgreSQL column type destination rule checks observed exact destinations at blocker level.

The default PostgreSQL bulk tablespace target rule checks observed endpoints and ordered role filters at blocker level.

## Files

| File | Responsibility |
|------|---------------|
| policy.go | Defines policy, `InlineSuppressionPolicy` (`enabled`, `allow_blocker`), and per-rule configuration |
| validate.go | Shared config validation: `CheckRuleOverrideOverlap` (generic over both raw and typed rule maps), `ValidateRuleParams`, `ParamTypeMatches`, and `CloneParams` |
| defaults_ddl_pg.go | Defines the two approved default-on/no-param PG17 storage/compression blockers; defines D6's approved default-on statistics validity/clamp and column-options rules (two blockers/one warning, no params), preserving older policies; defines the four approved default-on PG17 existing-column generation rules (two blockers, two warnings; no params), and the approved default-on PG constraint-target blocker trio over fresh exact catalogs/observed PG17 facts, with unverified gaps for missing proof; includes the approved default-on warning pair `ddl.pg.alter.add_foreign_key.not_valid.require` / `ddl.pg.alter.add_primary_key.concurrent_index.warn`, with no params; includes the approved default-on `ddl.pg.create_table.default_partition.valid` blocker over exact PostgreSQL 17 partition catalog premises and `ddl.pg.create_index.opclass.valid` blocker over bounded PostgreSQL 17 operator-class premises, with no params |
| defaults_ddl.go | Defines approved default-on PostgreSQL generation-declaration validity (blocker) and identity-CYCLE review (warning), with no params; defines DDL defaults, including the MySQL header-only `ddl.routine.security.definer.warn` enabled at warning with no params; CREATE explicit/default DEFINER and ALTER explicit DEFINER intentionally raise otherwise-pass audits to review |
| defaults.go | Defines the built-in rule policy, including create-table identifier governance, expanded column/type-family breadth rules, primary-key semantics, indexes, alter restrictions, shipped semantic alter rules including the MODIFY unknown-prior-state nullability advisory, metadata-backed existence rules, object-lifecycle rules for view/drop/truncate, table options/object shape, database lifecycle rules for MySQL/TiDB, the T10 advanced-index trio (`ddl.alter.alter_index.exists.require` and `ddl.index.advanced.compatibility.require` at blocker, `ddl.index.invisible.forbid` at warning — all enabled; the compat rule's `features` default covering visibility/expression_keys/descending_keys/multi_valued), the T11 `ddl.alter.drop_foreign_key.exists.require` blocker, and the T12 CHECK lifecycle rules (`ddl.constraint.check.not_enforced.notice`/`ddl.constraint.check.ignored.notice` at notice; `ddl.alter.alter_check.exists.require`/`ddl.alter.drop_check.exists.require`/`ddl.alter.alter_check.version.require` at blocker with `required: true`), and the T13 destructive-partition rules (`ddl.alter.drop_partition.forbid`/`ddl.alter.truncate_partition.forbid` at blocker with `forbid: true`; `ddl.alter.exchange_partition.warn` at warning) — all enabled — plus the T13-R1 applicability family (`ddl.alter.{drop,truncate,exchange}_partition.applicability`, `ddl.alter.{drop,truncate,exchange}_partition.target`, `ddl.alter.exchange_partition.counterpart`) — all default blockers binding observed partition-catalog facts with per-rule evidence gaps — and the T14 topology/maintenance family (issue #93): governance `ddl.alter.{reorganize,add,coalesce}_partition.warn`/`partition_by.warn`/`remove_partitioning.warn`/`{rebuild,optimize,repair}_partition.warn`/`import_partition_tablespace.warn` at warning, `check_partition.warn` at notice (read-only status action), `discard_partition_tablespace.forbid` at blocker; applicability at blocker for the hard-refusal actions (`reorganize`/`add`/`coalesce`/`partition_by`/`remove_partitioning`/`rebuild`/`import`/`discard`) and at warning for the natively soft-failing actions (`optimize`/`repair`/`check`); member-target rules at blocker for `reorganize`/`add`/`rebuild`/`import`/`discard` and at warning for `optimize`/`repair`/`check`, and the T15 online-DDL/table-option family (issue #94): `ddl.alter.online_ddl.applicability`/`ddl.alter.charset_conversion.applicability`/`ddl.alter.table_option.applicability` at blocker, `ddl.alter.online_ddl.warn`/`ddl.alter.rebuild.warn`/`ddl.alter.charset_conversion.warn`/`ddl.alter.table_option.warn` at warning, `ddl.alter.keys_toggle.notice`/`ddl.tidb.alter.compat_options.notice` at notice — all enabled — and the Tier-1 DML rule set  plus the T16 lifecycle family (issue #95): `ddl.table.drop.exists.require`/`ddl.table.truncate.exists.require`/`ddl.table.rename.source.exists.require`/`ddl.table.rename.dest.exists.forbid`/`ddl.table.like.source.exists.require`/`ddl.table.create_as.source.exists.require` (MySQL-only — TiDB CTAS is a vendor boundary) at blocker, `ddl.table.truncate.inbound_fk` at blocker, and the TiDB-only `ddl.tidb.local_temporary.{alter,rename,like}` refusals at blocker — all enabled, and the T17 database-lifecycle family (issue #96): `ddl.database.{create.exists.forbid,alter.exists.require,drop.exists.require,denylist.forbid,system.modify.forbid,option.encryption.applicability}` at blocker — all enabled, all metadata-aware — plus the T25 tablespace family (issue #104): `ddl.mysql.tablespace.{create.warn,alter.warn,drop.forbid,applicability}` and `ddl.alter.{import,discard}_tablespace.{warn/forbid,applicability}` — all enabled, all metadata-aware — and the T19 TiDB TTL rule `ddl.tidb.ttl.warn` at warning (enabled; metadata-aware) (issue #98 T19) and the T20 TiDB placement rules `ddl.tidb.placement.warn` at warning plus `ddl.tidb.placement.exists.require` at blocker (enabled; metadata-aware — T20-R3) (issue #99 T20), and the T26 SERVER family (issue #105): `ddl.mysql.server.drop.notice` at notice (enabled; metadata-aware — the audited identifier-form DROP SERVER slice, T26-SERVER-DROP-01) plus `ddl.mysql.server.create.notice` at notice (enabled; metadata-aware — the audited identifier-form CREATE SERVER first slice over the shared adjudication, T26-SERVER-CREATE-EXECUTION-01) plus the T26 SRS family: `ddl.mysql.srs.drop.{srid0,dependency,reserved,privilege,absent,absent_noop}` (T26-SRS-DROP slices) and `ddl.mysql.srs.create.{srid0,duplicate_attribute,missing_attribute,existence,exists_noop,name_conflict,organization_conflict,privilege}` at blocker/notice per arm (enabled; metadata-aware — the audited CREATE [OR REPLACE] SPATIAL REFERENCE SYSTEM slice, T26-SRS-CREATE-PUBLICATION-01) |
| suppression.go | Names FK-forbid suppression (`fk_forbid`) of Default Policy foreign-key naming rules that stay enabled but are not Loaded |
| presets.go | Defines built-in policy presets (`safety`, `standard`, `strict`), `ParsePreset`, `ForPreset`, and `ErrInvalidPreset`/`ErrPresetConflict` |
| policy_test.go | Verifies flexible per-rule parameter modeling |
| presets_test.go | Verifies preset parsing, `strict`/empty parity with `Default()`, phantom-ID checks, and safety/standard rule-set invariants |
| suppression_test.go | Verifies Default Policy keeps FK naming enabled and suppressed, not missing |
| validate_test.go | Verifies overlap errors across config shapes, param type/sequence matching, and clone isolation |

## Exports

- `InlineSuppressionPolicy`
- `RulePolicy`
- `Policy`
- `Preset`, `PresetSafety`, `PresetStandard`, `PresetStrict`
- `ErrInvalidPreset`, `ErrPresetConflict`
- `Default()`
- `ParsePreset(raw string) (Preset, error)`
- `ForPreset(preset Preset) (Policy, error)`
- `ForeignKeyForbidRuleID`
- `ForeignKeyNamingSuppressionReason`
- `ForeignKeyNamingRuleIDs`
- `SuppressesForeignKeyNaming(cfg Policy, ruleID string) bool`
- `CheckRuleOverrideOverlap[R, O any](rules map[string]R, overrides map[string]O) error`
- `ValidateRuleParams(ruleID string, rawParams, defaultParams map[string]any) error`
- `ParamTypeMatches(rawValue, defaultValue any) bool`
- `CloneParams(in map[string]any) map[string]any`

## Notes

- `configlint`, `configstatus`, and the viper loader call the shared validation helpers in this package, so their error text and type rules cannot drift. The package stays dependency-free of application, infrastructure, interfaces, cmd, and pkg.

- The T18 view target/source/security rule identities and their option-specific companions have fixed defaults; option-specific evaluation is deferred in the first slice.
- The default alter policy keeps `ddl.alter.change_column.forbid` enabled as the stricter coarse guard.
- `ddl.alter.change_column.target_type_family.allowlist` remains enabled as a follow-on semantic guard for teams that intentionally relax the coarse forbid later.
- The default metadata-aware alter policy now also enables source-aware compatibility checks for `modify column` and `change column`; those rules only fire when the statement carries a live table snapshot.
- The default alter policy also enables explicit nullability/default/auto_increment change forbids; the `change_column` variants act as follow-on guards when the coarse `ddl.alter.change_column.forbid` gate is intentionally relaxed. Built-in `standard` and `safety` presets disable the syntactic MySQL/TiDB `MODIFY`/`CHANGE` blanket bans (`ddl.alter.modify_column.explicit_default_change.forbid`, `ddl.alter.change_column.explicit_default_change.forbid`, `ddl.alter.change_column.explicit_nullability_change.forbid`) because `ddl.alter.{modify,change}_column.compatibility.require` and metadata-aware `ddl.alter.modify_column.explicit_nullability_change.forbid` already block actual default/nullability transitions without false positives on restated column clauses; `safety` also disables the pure-notice `ddl.alter.modify_column.explicit_nullability_change.unknown_prior_state.advisory` while keeping all PostgreSQL dedicated `SET/DROP DEFAULT` and `SET/DROP NOT NULL` rules enabled.
- The default policy also enables shipped alter-added index prefix checks for unique, secondary, and fulltext indexes.
- The default create-table policy now enables identifier pattern and reserved-keyword checks for table, column, and secondary-index names.
- The default policy also ships structured naming governance for table, column, index, and constraint names via `prefix`, `suffix`, and `contains`; empty shipped values keep the optional checks inert until a team fills them in.
- Structured naming governance complements the existing `pattern` and `keyword` rules instead of replacing those harder lexical guards.
- The default create-table type-family policy keeps `timestamp` forbidden, keeps `char` length capped, and enforces charset/collation allowlists plus pair-coherence checks.
- Blob/text, json, and bit forbids are shipped in the default template but remain relaxed by default via `forbid: false` until a team intentionally tightens them.
- The default create-table index policy now also enables left-prefix and unique-overlap redundant-index findings on top of exact duplicate detection.
- The default create-table option policy now requires `ROW_FORMAT=DYNAMIC` when row format is specified and requires explicit `AUTO_INCREMENT` seeds to stay at `1`.
- The default metadata-aware create-table sizing policy now also enables rough `row_size` and `index key length` guards; they only run when instance facts are attached and intentionally stay conservative.
- The default metadata-backed DDL policy enables existence checks for create/alter table plus add/drop/rename column/index, drop-primary-key, standalone `create_index` column operations, the T08 setter targets (`ddl.alter.set_default.exists.require`, `ddl.alter.drop_default.exists.require`), and `AFTER`-relative column positions (`ddl.alter.column_position.exists.require`).
- The default policy also enables `ddl.alter.change_column.target.exists.forbid`, `ddl.alter.rename_column.target.exists.forbid`, and `ddl.alter.rename_column.version.require` (`required: true`). Those three rules do not change the level or parameters of the existing source-existence rules.
- For MySQL/TiDB the existence rules (`ddl.table.exists.create.forbid`, `ddl.table.exists.alter.require`, every column/index member-existence rule, `ddl.alter.drop_primary_key.exists.require`, `ddl.create_index.columns.exists.require`) evaluate the request-local ordered schema state offline — deriving facts from earlier statements in the same batch — and emit `unknown_table_state` evidence gaps instead of silently passing when that state cannot prove the premise; the gap projection never applies to PostgreSQL. The remaining existence rules still no-op without a usable snapshot.
- The default lifecycle policy now also blocks `create view`, `drop table`, and `truncate table`, and ships adaptive-hash cautions plus metadata-backed existence checks for drop/truncate operations.
- The default lifecycle policy also ships row-count cautions for `drop table` and `truncate table`, using metadata-backed `table_rows` snapshots with a default threshold of `100`.
- The default global DDL policy enables MySQL merge-alter guidance and ships the TiDB variant in a relaxed state until a team chooses to require merged alters there as well.
- The default policy now also exposes DDL and DML table denylist hooks via `schemas`, `tables`, and `qualified_tables`; the shipped defaults keep those lists empty so the rules stay inert until a team populates them.
- The default policy also enables `dml.table.exists.require`; it blocks only definitively absent MySQL/TiDB DML target tables when live table metadata is attached and stays inert offline and for PostgreSQL.
- The default policy also enables `ddl.alter.column.dependency.require` (`required: true`), which blocks alter operations that would break stored generated-column or expression-default dependents proven by the ordered schema state.
- The default policy also enables `ddl.column.advanced.compatibility.require` (`required: true`, `features: [generated, expression_default, visibility]`), which gates generated-column, expression-default, and column-visibility declarations against the observed product/version compatibility table.
- Default Policy does not include `dml.impact.estimate`, `dml.impact.rows.max_count`, or `dml.impact.ratio.max_percent`. Those IDs stay in the Rule Catalog as default-disabled opt-in rules.
- Default Policy still enables `ddl.constraint.foreign_key.name.prefix.require`, `ddl.constraint.foreign_key.name.suffix.require`, and `ddl.constraint.foreign_key.name.contains.require`. While `ddl.table.foreign_key.forbid` is enabled they are not Loaded (`fk_forbid`). They are suppressed, not missing.
- `Default()` and all three built-in presets (`safety`, `standard`, `strict`) ship `InlineSuppression: InlineSuppressionPolicy{Enabled: true, AllowBlocker: false}`, permitting warning/notice inline SQL suppressions out of the box while refusing blocker inline suppressions unless explicitly opted in.

## Dependencies
- Upstream: application policy loading and future config adapters
- Downstream: `internal/domain/rule`

## Update Rule
- If members/interfaces/dependencies change, update this file in same change.
