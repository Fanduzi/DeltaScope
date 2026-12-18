// Package audit verifies SQL corpus coverage for default policy rules.
package audit

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestSQLCorpusCoversSupportedRuleDialects(t *testing.T) {
	t.Parallel()
	corpusRoot := filepath.Join("..", "..", "..", "testdata", "sql-corpus")
	files, err := corpusExpectedFiles(corpusRoot)
	if err != nil {
		t.Fatalf("walk corpus: %v", err)
	}

	covered, _, err := corpusCoveredRuleDialects(files)
	if err != nil {
		t.Fatal(err)
	}
	ruleIDs := corpusDefaultRuleIDs()

	var missing []string
	for _, ruleID := range ruleIDs {
		for _, dialect := range corpusRuleDialectTargets(ruleID) {
			if covered[ruleID][dialect] == "" {
				missing = append(missing, ruleID+"@"+dialect)
			}
		}
	}
	if len(missing) > 0 {
		t.Fatalf("sql corpus missing supported rule coverage (%d):\n%s", len(missing), strings.Join(missing, "\n"))
	}
}

func corpusRuleDialectTargets(ruleID string) []string {
	if isDeferredCorpusCoverageRule(ruleID) {
		return nil
	}
	switch ruleID {
	case "ddl.view.target.valid", "ddl.view.source.valid", "ddl.view.security.definer.warn":
		return []string{"mysql", "tidb"}
	case "ddl.view.algorithm.warn", "ddl.view.check_option.valid":
		return []string{"mysql"}
	case "ddl.view.options.ignored.warn":
		return []string{"tidb"}
	case "ddl.table.truncate.cascade.warn":
		// The closure count only exists on PostgreSQL 17 with a live
		// catalog; MySQL and TiDB never evaluate this rule.
		return []string{"postgresql"}
	case "ddl.alter.merge.mysql.require":
		return []string{"mysql"}
	case "ddl.alter.merge.tidb.require":
		return []string{"tidb"}
	case "ddl.create_procedure.notice", "ddl.drop_procedure.notice", "ddl.table.create_as.forbid":
		// TiDB marks CREATE/DROP PROCEDURE and CREATE TABLE AS SELECT as vendor
		// boundaries, so these rules can only fire under MySQL.
		return []string{"mysql"}
	case "ddl.create_trigger.notice", "ddl.drop_trigger.notice",
		"ddl.create_trigger.ordering.version.require":
		// TiDB marks CREATE/DROP TRIGGER as vendor boundaries, so the
		// trigger lifecycle and ordering rules can only fire under
		// MySQL (T29/#108).
		return []string{"mysql"}
	case "ddl.create_event.notice", "ddl.alter_event.notice", "ddl.drop_event.notice",
		"ddl.event.enabled_execution.warn":
		// TiDB marks CREATE/ALTER/DROP EVENT as vendor boundaries, so the
		// event lifecycle and scheduled-execution rules can only fire
		// under MySQL (T30/#109).
		return []string{"mysql"}
	case "ddl.alter_procedure.notice", "ddl.create_function.notice",
		"ddl.alter_function.notice", "ddl.drop_function.notice",
		"ddl.routine.variable_shadowing.warn", "ddl.routine.security.definer.warn", "ddl.mysql.stored_object.target.valid", "ddl.routine.target.valid":
		// All TiDB stored-routine operations are vendor boundaries, so the
		// routine lifecycle notices and body analysis rules can only fire
		// under MySQL (T27/#106, T28/#107).
		return []string{"mysql"}
	case "ddl.alter.rename_column.version.require":
		// TiDB 8.5 accepts RENAME COLUMN, so the incompatible finding is a
		// MySQL applicability result. TiDB never emits it.
		return []string{"mysql"}
	case "ddl.alter.alter_check.version.require":
		// TiDB accepts every ALTER CHECK|CONSTRAINT enforcement form, so the
		// incompatible finding is a MySQL-only applicability result.
		return []string{"mysql"}
	// T15: online-DDL warns, rebuild declarations, key toggles, and the
	// option warn/applicability pair only evaluate under MySQL; TiDB routes
	// those declarations through compat notices or vendor-boundary aspects.
	case
		"ddl.alter.online_ddl.warn",
		"ddl.alter.rebuild.warn",
		"ddl.alter.keys_toggle.notice",
		"ddl.alter.table_option.applicability",
		"ddl.alter.table_option.warn":
		return []string{"mysql"}
	// T15: the TiDB compat-declaration notice and the proven TiDB
	// charset-conversion refusal only evaluate under TiDB.
	case
		"ddl.tidb.alter.compat_options.notice",
		"ddl.alter.charset_conversion.applicability":
		return []string{"tidb"}
	// T16: the TiDB local-temporary refusals are TiDB-only semantics —
	// MySQL ALTER/RENAME/LIKE reach temporary tables normally.
	case
		"ddl.tidb.local_temporary.alter",
		"ddl.tidb.local_temporary.rename",
		"ddl.tidb.local_temporary.like":
		return []string{"tidb"}
	// T16: TiDB routes CREATE TABLE ... SELECT through a vendor boundary
	// (1105), so the CTAS source-existence rule can only fire under MySQL.
	case "ddl.table.create_as.source.exists.require":
		return []string{"mysql"}
	// T14: the six maintenance partition ops are vendor refusals on TiDB
	// (8200) — every rule bound to them can only fire under MySQL.
	case
		"ddl.alter.rebuild_partition.warn",
		"ddl.alter.rebuild_partition.applicability",
		"ddl.alter.rebuild_partition.target",
		"ddl.alter.check_partition.warn",
		"ddl.alter.check_partition.applicability",
		"ddl.alter.check_partition.target",
		"ddl.alter.optimize_partition.warn",
		"ddl.alter.optimize_partition.applicability",
		"ddl.alter.optimize_partition.target",
		"ddl.alter.repair_partition.warn",
		"ddl.alter.repair_partition.applicability",
		"ddl.alter.repair_partition.target",
		"ddl.alter.import_partition_tablespace.warn",
		"ddl.alter.import_partition_tablespace.applicability",
		"ddl.alter.import_partition_tablespace.target",
		"ddl.alter.discard_partition_tablespace.forbid",
		"ddl.alter.discard_partition_tablespace.applicability",
		"ddl.alter.discard_partition_tablespace.target":
		return []string{"mysql"}
	// T24: the MySQL CPU resource-group rules only evaluate the MySQL
	// family declaration — under TiDB the family is a vendor boundary.
	case
		"ddl.mysql.resource_group.valid",
		"ddl.mysql.resource_group.force.warn",
		"ddl.mysql.resource_group.affinity.warn",
		"ddl.mysql.resource_group.priority.warn":
		return []string{"mysql"}
	// T25: the MySQL tablespace family and the whole-table
	// DISCARD/IMPORT TABLESPACE actions only evaluate under MySQL —
	// under TiDB every form is a vendor boundary.
	case
		"ddl.mysql.tablespace.create.warn",
		"ddl.mysql.tablespace.alter.warn",
		"ddl.mysql.tablespace.drop.forbid",
		"ddl.mysql.tablespace.applicability",
		"ddl.alter.import_tablespace.warn",
		"ddl.alter.discard_tablespace.forbid",
		"ddl.alter.import_tablespace.applicability",
		"ddl.alter.discard_tablespace.applicability":
		return []string{"mysql"}
	// T26-SERVER-DROP-01: the audited MySQL identifier-form DROP SERVER
	// slice — under TiDB the whole SERVER family is a vendor boundary,
	// and PostgreSQL never binds SERVER declarations.
	case "ddl.mysql.server.drop.notice", "ddl.mysql.server.create.notice", "ddl.mysql.server.alter.notice":
		return []string{"mysql"}
	// T26-SRS-DROP-EXECUTION-01: the audited MySQL DROP SPATIAL
	// REFERENCE SYSTEM rules — under TiDB the whole SRS family is a
	// vendor boundary and PostgreSQL never binds SRS declarations.
	case "ddl.mysql.srs.drop.srid0", "ddl.mysql.srs.drop.dependency", "ddl.mysql.srs.drop.reserved",
		"ddl.mysql.srs.create.srid0", "ddl.mysql.srs.create.duplicate_attribute",
		"ddl.mysql.srs.create.missing_attribute", "ddl.mysql.srs.create.existence",
		"ddl.mysql.srs.create.exists_noop", "ddl.mysql.srs.create.name_conflict",
		"ddl.mysql.srs.create.organization_conflict",
		// T26-ALTER-INSTANCE-PUBLICATION-01: the audited ALTER INSTANCE
		// markers only evaluate the MySQL family declaration — under
		// TiDB every recognized form is a boundary (RELOAD forms
		// unaudited, ROTATE vendor) and PostgreSQL never binds the
		// declaration.
		"ddl.mysql.alter_instance.reload_tls",
		"ddl.mysql.alter_instance.rotate_master_key":
		return []string{"mysql"}
	}
	if strings.HasPrefix(ruleID, "ddl.pg.") || isPostgreSQLOnlyRule(ruleID) {
		return []string{"postgresql"}
	}
	if strings.HasPrefix(ruleID, "ddl.ch.") || strings.HasPrefix(ruleID, "dml.ch.") {
		return []string{"clickhouse"}
	}
	if isTiDBOnlyRule(ruleID) {
		return []string{"tidb"}
	}
	if isMySQLFamilyOnlyRule(ruleID) {
		return []string{"mysql", "tidb"}
	}
	return []string{"mysql", "tidb", "postgresql"}
}

func isPostgreSQLOnlyRule(ruleID string) bool {
	switch ruleID {
	case
		"ddl.alter.set_data_type.forbid",
		"ddl.alter.set_default.forbid",
		"ddl.alter.drop_default.forbid",
		"ddl.alter.set_not_null.forbid",
		"ddl.alter.drop_not_null.forbid",
		"ddl.alter.drop_expression.forbid",
		"ddl.alter.set_generated.forbid",
		"ddl.alter.drop_identity.forbid",
		"ddl.alter.set_default.explicit_default_change.forbid",
		"ddl.alter.drop_default.explicit_default_change.forbid",
		"ddl.alter.set_not_null.explicit_nullability_change.forbid",
		"ddl.alter.drop_not_null.explicit_nullability_change.forbid":
		return true
	default:
		return false
	}
}

func isTiDBOnlyRule(ruleID string) bool {
	switch ruleID {
	case
		"ddl.create_placement_policy.notice",
		"ddl.alter_placement_policy.notice",
		"ddl.drop_placement_policy.notice",
		"ddl.create_sequence.notice",
		"ddl.alter_sequence.notice",
		"ddl.drop_sequence.notice",
		"ddl.tidb.alter_table.placement_policy.notice",
		"ddl.tidb.placement.warn",
		"ddl.tidb.placement.exists.require",
		"ddl.tidb.ttl.warn",
		"ddl.tidb.sequence.valid",
		"ddl.tidb.sequence.restart.warn",
		"ddl.tidb.sequence.cycle.warn",
		"ddl.tidb.sequence.references.warn",
		// T22: TiDB RU resource groups vendor-boundary under MySQL — the
		// tidb.* lifecycle rules can only fire under TiDB.
		"ddl.tidb.resource_group.valid",
		"ddl.tidb.resource_group.burstable.warn",
		"ddl.tidb.resource_group.runaway.warn",
		// T23: AUTO_RANDOM declaration validity and the TiDB create-time
		// table options are TiDB-only — under MySQL each is a vendor
		// boundary. R3 adds the ALTER-side pair: the column verdict
		// consumes ADD/MODIFY/CHANGE declarations and the option rule
		// audits the four layout options under TiDB only.
		"ddl.tidb.table.auto_random.valid",
		"ddl.tidb.table.options.valid",
		"ddl.tidb.alter.auto_random.valid",
		"ddl.tidb.alter.table_options.valid",
		// R6: the physical-layout rules — cache lifecycle plus the
		// cached-table guard, table/partition ATTRIBUTES, and the TiFlash
		// replica declaration — vendor-boundary under MySQL.
		"ddl.tidb.table.cache.valid",
		"ddl.tidb.table.attributes.valid",
		"ddl.tidb.table.tiflash.valid",
		// R8: the standalone SPLIT/COMPACT statements vendor-boundary
		// under MySQL — existence guards and semantic rules can only
		// fire under TiDB.
		"ddl.table.split_region.exists.require",
		"ddl.table.compact.exists.require",
		"ddl.tidb.table.split_region.valid",
		"ddl.tidb.table.compact.valid":
		return true
	default:
		return false
	}
}

func isMySQLFamilyOnlyRule(ruleID string) bool {
	switch ruleID {
	case
		"ddl.table.primary_key.not_null.require",
		"ddl.table.primary_key.unsigned.require",
		"ddl.table.primary_key.auto_increment.require",
		"ddl.table.engine.allowlist",
		"ddl.table.charset.allowlist",
		"ddl.table.collation.allowlist",
		"ddl.table.row_format.allowlist",
		"ddl.table.auto_increment.init_value.require",
		"ddl.table.row_size.max_bytes.require",
		"ddl.table.partition.forbid",
		"ddl.table.drop.adaptive_hash.warn",
		"ddl.table.truncate.adaptive_hash.warn",
		"ddl.table.comment.max_length",
		"ddl.table.create_as.forbid",
		"ddl.table.create_like.forbid",
		"ddl.table.name.max_length",
		"ddl.column.charset.allowlist",
		"ddl.column.collation.allowlist",
		"ddl.column.charset_collation.match.require",
		"ddl.column.bit.forbid",
		"ddl.column.char.max_length",
		"ddl.column.float_double.forbid",
		"ddl.column.json.forbid",
		"ddl.column.name.max_length",
		"ddl.column.timestamp.forbid",
		"ddl.column.varchar.max_length",
		"ddl.constraint.primary_key.name.contains.require",
		"ddl.constraint.primary_key.name.prefix.require",
		"ddl.constraint.primary_key.name.suffix.require",
		"ddl.index.duplicate.forbid",
		"ddl.index.name.keyword.forbid",
		"ddl.index.redundant_left_prefix.forbid",
		"ddl.index.redundant_unique_overlap.forbid",
		"ddl.index.total.max_count",
		"ddl.index.secondary.suffix.require",
		"ddl.index.secondary.contains.require",
		"ddl.index.fulltext.prefix.require",
		"ddl.index.fulltext.suffix.require",
		"ddl.index.fulltext.contains.require",
		"ddl.index.key_length.max_bytes.require",
		"ddl.alter.change_column.forbid",
		"ddl.alter.modify_column.forbid",
		"ddl.alter.add_column.exists.forbid",
		"ddl.alter.drop_column.forbid",
		"ddl.alter.drop_column.exists.require",
		"ddl.alter.drop_index.forbid",
		"ddl.alter.drop_index.exists.require",
		"ddl.alter.drop_partition.forbid",
		"ddl.alter.truncate_partition.forbid",
		"ddl.alter.exchange_partition.warn",
		"ddl.alter.drop_partition.applicability",
		"ddl.alter.truncate_partition.applicability",
		"ddl.alter.exchange_partition.applicability",
		"ddl.alter.drop_partition.target",
		"ddl.alter.truncate_partition.target",
		"ddl.alter.exchange_partition.target",
		"ddl.alter.exchange_partition.counterpart",
		// T14 partition topology/maintenance family — MySQL-family
		// partition facts only; PostgreSQL never binds these actions.
		"ddl.alter.reorganize_partition.warn",
		"ddl.alter.add_partition.warn",
		"ddl.alter.coalesce_partition.warn",
		"ddl.alter.partition_by.warn",
		"ddl.alter.remove_partitioning.warn",
		"ddl.alter.rebuild_partition.warn",
		"ddl.alter.optimize_partition.warn",
		"ddl.alter.repair_partition.warn",
		"ddl.alter.check_partition.warn",
		"ddl.alter.import_partition_tablespace.warn",
		"ddl.alter.discard_partition_tablespace.forbid",
		"ddl.alter.reorganize_partition.applicability",
		"ddl.alter.add_partition.applicability",
		"ddl.alter.coalesce_partition.applicability",
		"ddl.alter.partition_by.applicability",
		"ddl.alter.remove_partitioning.applicability",
		"ddl.alter.rebuild_partition.applicability",
		"ddl.alter.optimize_partition.applicability",
		"ddl.alter.repair_partition.applicability",
		"ddl.alter.check_partition.applicability",
		"ddl.alter.import_partition_tablespace.applicability",
		"ddl.alter.discard_partition_tablespace.applicability",
		"ddl.alter.reorganize_partition.target",
		"ddl.alter.add_partition.target",
		"ddl.alter.rebuild_partition.target",
		"ddl.alter.optimize_partition.target",
		"ddl.alter.repair_partition.target",
		"ddl.alter.check_partition.target",
		"ddl.alter.import_partition_tablespace.target",
		"ddl.alter.discard_partition_tablespace.target",
		"ddl.alter.alter_index.exists.require",
		"ddl.index.invisible.forbid",
		"ddl.index.advanced.compatibility.require",
		"ddl.create_index.columns.exists.require",
		"ddl.alter.drop_primary_key.forbid",
		"ddl.alter.drop_primary_key.exists.require",
		"ddl.alter.rename_index.forbid",
		"ddl.alter.rename_index.exists.require",
		"ddl.pg.alter_index.rename.notice",
		"ddl.pg.alter_schema.rename.notice",
		"ddl.pg.alter_schema.owner.notice",
		"ddl.pg.alter_index.set_tablespace.notice",
		"ddl.pg.alter_materialized_view.rename.notice",
		"ddl.pg.alter_materialized_view.set_schema.notice",
		"ddl.alter.modify_column.target_type_family.allowlist",
		"ddl.alter.change_column.target_type_family.allowlist",
		"ddl.alter.modify_column.compatibility.require",
		"ddl.alter.change_column.compatibility.require",
		"ddl.alter.modify_column.exists.require",
		"ddl.alter.change_column.exists.require",
		"ddl.alter.set_default.exists.require",
		"ddl.alter.drop_default.exists.require",
		"ddl.alter.column_position.exists.require",
		"ddl.alter.change_column.target.exists.forbid",
		"ddl.alter.rename_column.target.exists.forbid",
		"ddl.alter.table_option.compatibility.require",
		"ddl.alter.modify_column.explicit_nullability_change.forbid",
		"ddl.alter.modify_column.explicit_nullability_change.unknown_prior_state.advisory",
		"ddl.alter.change_column.explicit_nullability_change.forbid",
		"ddl.alter.modify_column.explicit_default_change.forbid",
		"ddl.alter.change_column.explicit_default_change.forbid",
		"ddl.alter.modify_column.explicit_auto_increment_change.forbid",
		"ddl.alter.change_column.explicit_auto_increment_change.forbid",
		"ddl.alter.add_index.secondary.prefix.require",
		"ddl.alter.add_index.secondary.suffix.require",
		"ddl.alter.add_index.secondary.contains.require",
		"ddl.alter.add_index.fulltext.prefix.require",
		"ddl.alter.add_index.fulltext.suffix.require",
		"ddl.alter.add_index.fulltext.contains.require",
		"ddl.alter.add_index.columns.max_count",
		"ddl.alter.add_index.duplicate.forbid",
		"ddl.alter.add_index.redundant_left_prefix.forbid",
		"ddl.alter.add_index.redundant_unique_overlap.forbid",
		"ddl.alter.add_index.unique.suffix.require",
		"ddl.alter.add_index.unique.contains.require",
		"dml.limit.forbid",
		"dml.order_by.forbid",
		"dml.join.on.require",
		"dml.replace.forbid",
		"dml.insert.on_duplicate.forbid",
		"dml.subquery.forbid",
		"dml.table.exists.require",
		"ddl.database.create.notice",
		"ddl.database.drop.warn",
		// T17 schema lifecycle rules bind only MySQL-family schema facts;
		// PostgreSQL never produces these normalized operations.
		"ddl.database.create.exists.forbid",
		"ddl.database.alter.exists.require",
		"ddl.database.drop.exists.require",
		"ddl.database.denylist.forbid",
		"ddl.database.system.modify.forbid",
		"ddl.database.option.encryption.applicability",
		"ddl.rename_table.notice",
		"ddl.create_index.notice",
		"ddl.drop_index.foreign_key.warn",
		"ddl.drop_index.notice",
		"ddl.alter_database.notice",
		"ddl.create_procedure.notice",
		"ddl.drop_procedure.notice",
		"ddl.create_trigger.notice",
		"ddl.drop_trigger.notice",
		"ddl.create_user.notice",
		"ddl.alter_user.notice",
		"ddl.drop_user.notice",
		"ddl.create_role.notice",
		"ddl.drop_role.notice",
		"ddl.grant.notice",
		"ddl.revoke.notice",
		// T24: the resource-group lifecycle notices fire on both families —
		// the MySQL CPU family under MySQL, the TiDB RU family under TiDB.
		"ddl.create_resource_group.notice",
		"ddl.alter_resource_group.notice",
		"ddl.drop_resource_group.notice",
		"ddl.alter.add_column.notice",
		"ddl.alter.add_constraint.notice",
		"ddl.alter.drop_column.notice",
		"ddl.alter.modify_column.notice",
		"ddl.alter.drop_index.notice",
		"ddl.alter.drop_foreign_key.notice",
		"ddl.alter.drop_foreign_key.exists.require",
		// T12 CHECK lifecycle rules bind only MySQL-family constraint facts;
		// PostgreSQL never produces these normalized actions or members.
		"ddl.alter.alter_check.exists.require",
		"ddl.alter.drop_check.exists.require",
		"ddl.constraint.check.not_enforced.notice",
		"ddl.constraint.check.ignored.notice",
		// The advanced-column assessment only applies to MySQL/TiDB
		// statements; PostgreSQL never binds these facts.
		"ddl.alter.column.dependency.require",
		"ddl.column.advanced.compatibility.require",
		// T15: the online-DDL applicability blocker fires on proven MySQL
		// refusals and the TiDB ALGORITHM=INSTANT refusal alike; the
		// charset-conversion warn fires on both dialects for combinable
		// conversions.
		"ddl.alter.online_ddl.applicability",
		"ddl.alter.charset_conversion.warn",
		// T16 lifecycle existence/identity rules bind MySQL-family table
		// facts only; PostgreSQL never binds these normalized facts.
		"ddl.table.like.source.exists.require",
		"ddl.table.rename.source.exists.require",
		"ddl.table.rename.dest.exists.forbid",
		"ddl.table.truncate.inbound_fk",
		// Inline table/column COMMENT clauses exist on MySQL/TiDB only;
		// PostgreSQL authors comments via separate COMMENT ON statements.
		"ddl.table.comment.require",
		"ddl.column.comment.require":
		return true
	default:
		return false
	}
}

func isDeferredCorpusCoverageRule(ruleID string) bool {
	switch ruleID {
	case
		// T26-SRS-DROP-PRIVILEGE-EXECUTION-01: the notice fires only on
		// a consumable privilege premise — an online request-level
		// observation with a positive witness. The offline corpus has
		// no privilege provider/mode fixture, so the rule can never
		// fire there; its public shape is proven by the request/API
		// matrix instead (docs/verification/t26-srs-drop-privilege-
		// contract-01 P2/P10).
		"ddl.mysql.srs.drop.privilege",
		// T26-SRS-DROP-PROVEN-ABSENT-EXECUTION-01: both rules fire only
		// on a proven absence — a supplier-certified zero-observed-row
		// answer under an online provider's Qo/version proof. The
		// offline corpus is providerless, so the absent arms never
		// occur there; the public shapes are proven by the request/API
		// matrix instead (docs/verification/t26-srs-drop-proven-absent-
		// contract-01 PA-2/PA-10).
		"ddl.mysql.srs.drop.absent",
		"ddl.mysql.srs.drop.absent_noop",
		// T26-SRS-CREATE-PUBLICATION-01: the notice fires only on a
		// consumable privilege premise — an online request-level
		// observation with a positive witness. The offline corpus has
		// no privilege provider/mode fixture, so the rule can never
		// fire there (same contract as srs.drop.privilege above).
		"ddl.mysql.srs.create.privilege",
		// T26-SRS-CREATE-GUARD-CORRECTION-01: the no-op notice fires
		// only on the exists_noop arm, which now requires a
		// consumable privilege premise — the privilege gate precedes
		// the existence guard natively, so an unproven premise lands
		// on outcome_unproven. The offline corpus has no privilege
		// provider/mode fixture, so exists_noop can never fire there
		// (same contract as srs.create.privilege above).
		"ddl.mysql.srs.create.exists_noop",
		// T26-ALTER-INSTANCE-PUBLICATION-01: the conditional notice
		// fires only on a consumable privilege premise — an online
		// request-level observation with a positive witness. The
		// offline corpus is providerless, so it can never fire there
		// (same contract as the srs privilege notices above).
		"ddl.mysql.alter_instance.privilege":
		return true
	default:
		return false
	}
}
