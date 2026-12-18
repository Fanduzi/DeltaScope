package ddl

import (
	"context"
	"fmt"
	"strings"

	"github.com/Fanduzi/DeltaScope/internal/domain/policy"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

const (
	ruleIDCHMVToTableRequire             = "ddl.ch.mv.to_table.require"
	ruleIDCHMVPopulateForbid             = "ddl.ch.mv.populate.forbid"
	ruleIDCHMVSelectStarForbid           = "ddl.ch.mv.select_star.forbid"
	ruleIDCHAlterMutationDeleteForbid    = "ddl.ch.alter.mutation.delete.forbid"
	ruleIDCHAlterMutationUpdateWarn      = "ddl.ch.alter.mutation.update.warn"
	ruleIDCHAlterMutationWhereRequire    = "ddl.ch.alter.mutation.where.require"
	ruleIDCHAlterDropColumnWarn          = "ddl.ch.alter.drop_column.warn"
	ruleIDCHAlterModifyColumnWarn        = "ddl.ch.alter.modify_column.warn"
	ruleIDCHAlterDropPartitionForbid     = "ddl.ch.alter.drop_partition.forbid"
	ruleIDCHAlterModifyOrderByWarn       = "ddl.ch.alter.modify_order_by.warn"
	ruleIDCHAlterTTLChangeWarn           = "ddl.ch.alter.ttl.change.warn"
	ruleIDCHTableDropForbid              = "ddl.ch.table.drop.forbid"
	ruleIDCHTableTruncateForbid          = "ddl.ch.table.truncate.forbid"
	ruleIDCHDatabaseDropForbid           = "ddl.ch.database.drop.forbid"
	ruleIDCHDatabaseEngineOrdinaryForbid = "ddl.ch.database.engine.ordinary.forbid"
	ruleIDCHOptimizeFinalForbid          = "ddl.ch.optimize.final.forbid"
)

// 21. ddl.ch.mv.to_table.require
type chMVToTableRequireRule struct {
	required bool
	level    rule.Level
}

func newCHMVToTableRequireRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	required, err := boolParam(ruleIDCHMVToTableRequire, cfg, "required", true)
	if err != nil {
		return nil, err
	}
	return chMVToTableRequireRule{required: required, level: configuredLevel(cfg, rule.LevelWarning)}, nil
}

func (r chMVToTableRequireRule) ID() string { return ruleIDCHMVToTableRequire }

func (r chMVToTableRequireRule) AppliesTo(statement spec.Statement) bool {
	return r.required &&
		appliesToCHDDL(statement, spec.DDLOperationCreateMaterializedView) &&
		statement.DDL.ClickHouse.MaterializedView != nil
}

func (r chMVToTableRequireRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	if statement.DDL.ClickHouse.MaterializedView.HasToTable {
		return nil, nil
	}
	return []rule.Finding{{
		Level:      r.level,
		Message:    fmt.Sprintf("MATERIALIZED VIEW %q omits explicit TO [db.]target_table and creates an implicit .inner backing table", chTableName(statement)),
		Suggestion: "create the destination table explicitly and attach the view with CREATE MATERIALIZED VIEW ... TO target_table",
		Metadata:   map[string]any{"view": chTableName(statement)},
	}}, nil
}

// 22. ddl.ch.mv.populate.forbid
type chMVPopulateForbidRule struct {
	forbid bool
	level  rule.Level
}

func newCHMVPopulateForbidRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	forbid, err := boolParam(ruleIDCHMVPopulateForbid, cfg, "forbid", true)
	if err != nil {
		return nil, err
	}
	return chMVPopulateForbidRule{forbid: forbid, level: configuredLevel(cfg, rule.LevelBlocker)}, nil
}

func (r chMVPopulateForbidRule) ID() string { return ruleIDCHMVPopulateForbid }

func (r chMVPopulateForbidRule) AppliesTo(statement spec.Statement) bool {
	return r.forbid &&
		appliesToCHDDL(statement, spec.DDLOperationCreateMaterializedView) &&
		statement.DDL.ClickHouse.MaterializedView != nil
}

func (r chMVPopulateForbidRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) || !statement.DDL.ClickHouse.MaterializedView.Populate {
		return nil, nil
	}
	return []rule.Finding{{
		Level:      r.level,
		Message:    fmt.Sprintf("MATERIALIZED VIEW %q uses POPULATE, which misses concurrent inserts and risks blocking or inconsistent backfill", chTableName(statement)),
		Suggestion: "remove POPULATE, create the view with TO target_table, and backfill via a controlled INSERT INTO ... SELECT",
		Metadata:   map[string]any{"view": chTableName(statement)},
	}}, nil
}

// 23. ddl.ch.mv.select_star.forbid
type chMVSelectStarForbidRule struct {
	forbid bool
	level  rule.Level
}

func newCHMVSelectStarForbidRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	forbid, err := boolParam(ruleIDCHMVSelectStarForbid, cfg, "forbid", true)
	if err != nil {
		return nil, err
	}
	return chMVSelectStarForbidRule{forbid: forbid, level: configuredLevel(cfg, rule.LevelWarning)}, nil
}

func (r chMVSelectStarForbidRule) ID() string { return ruleIDCHMVSelectStarForbid }

func (r chMVSelectStarForbidRule) AppliesTo(statement spec.Statement) bool {
	if !r.forbid {
		return false
	}
	return appliesToCHDDL(statement, spec.DDLOperationCreateMaterializedView, spec.DDLOperationCreateView)
}

func (r chMVSelectStarForbidRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	ch := statement.DDL.ClickHouse
	hasStar := (ch.MaterializedView != nil && ch.MaterializedView.SelectHasStar) ||
		(ch.View != nil && ch.View.SelectHasStar)
	if !hasStar {
		return nil, nil
	}
	return []rule.Finding{{
		Level:      r.level,
		Message:    fmt.Sprintf("view %q uses SELECT *, coupling its schema to source column order", chTableName(statement)),
		Suggestion: "enumerate explicit columns in the view SELECT list",
		Metadata:   map[string]any{"view": chTableName(statement)},
	}}, nil
}

// 24. ddl.ch.alter.mutation.delete.forbid
type chAlterMutationDeleteForbidRule struct {
	forbid bool
	level  rule.Level
}

func newCHAlterMutationDeleteForbidRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	forbid, err := boolParam(ruleIDCHAlterMutationDeleteForbid, cfg, "forbid", true)
	if err != nil {
		return nil, err
	}
	return chAlterMutationDeleteForbidRule{forbid: forbid, level: configuredLevel(cfg, rule.LevelBlocker)}, nil
}

func (r chAlterMutationDeleteForbidRule) ID() string { return ruleIDCHAlterMutationDeleteForbid }

func (r chAlterMutationDeleteForbidRule) AppliesTo(statement spec.Statement) bool {
	return r.forbid && appliesToCHDDL(statement, spec.DDLOperationAlterTable)
}

func (r chAlterMutationDeleteForbidRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	for _, act := range statement.DDL.ClickHouse.AlterActions {
		if act.Kind == spec.CHAlterDeleteMutation {
			return []rule.Finding{{
				Level:      r.level,
				Message:    fmt.Sprintf("ALTER TABLE %q DELETE triggers an asynchronous MergeTree mutation rewriting entire data parts", chTableName(statement)),
				Suggestion: "prefer lightweight DELETE FROM, partition drops/TTL expiration, or ReplacingMergeTree deduplication",
				Metadata:   map[string]any{"table": chTableName(statement), "action": "delete_mutation"},
			}}, nil
		}
	}
	return nil, nil
}

// 25. ddl.ch.alter.mutation.update.warn
type chAlterMutationUpdateWarnRule struct {
	level rule.Level
}

func newCHAlterMutationUpdateWarnRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	return chAlterMutationUpdateWarnRule{level: configuredLevel(cfg, rule.LevelWarning)}, nil
}

func (r chAlterMutationUpdateWarnRule) ID() string { return ruleIDCHAlterMutationUpdateWarn }

func (r chAlterMutationUpdateWarnRule) AppliesTo(statement spec.Statement) bool {
	return appliesToCHDDL(statement, spec.DDLOperationAlterTable)
}

func (r chAlterMutationUpdateWarnRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	for _, act := range statement.DDL.ClickHouse.AlterActions {
		if act.Kind == spec.CHAlterUpdateMutation {
			return []rule.Finding{{
				Level:      r.level,
				Message:    fmt.Sprintf("ALTER TABLE %q UPDATE triggers an asynchronous MergeTree mutation rewriting affected data parts", chTableName(statement)),
				Suggestion: "scope updates with IN PARTITION where possible, or model mutable state with ReplacingMergeTree/CollapsingMergeTree",
				Metadata:   map[string]any{"table": chTableName(statement), "action": "update_mutation", "in_partition": act.InPartition},
			}}, nil
		}
	}
	return nil, nil
}

// 26. ddl.ch.alter.mutation.where.require
type chAlterMutationWhereRequireRule struct {
	required bool
	level    rule.Level
}

func newCHAlterMutationWhereRequireRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	required, err := boolParam(ruleIDCHAlterMutationWhereRequire, cfg, "required", true)
	if err != nil {
		return nil, err
	}
	return chAlterMutationWhereRequireRule{required: required, level: configuredLevel(cfg, rule.LevelBlocker)}, nil
}

func (r chAlterMutationWhereRequireRule) ID() string { return ruleIDCHAlterMutationWhereRequire }

func (r chAlterMutationWhereRequireRule) AppliesTo(statement spec.Statement) bool {
	return r.required && appliesToCHDDL(statement, spec.DDLOperationAlterTable)
}

func (r chAlterMutationWhereRequireRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	var findings []rule.Finding
	for _, act := range statement.DDL.ClickHouse.AlterActions {
		if act.Kind != spec.CHAlterDeleteMutation && act.Kind != spec.CHAlterUpdateMutation {
			continue
		}
		if !act.HasWhere || act.WhereAlwaysTrue {
			findings = append(findings, rule.Finding{
				Level:      r.level,
				Message:    fmt.Sprintf("ALTER TABLE %q mutation lacks a selective WHERE predicate (full-table mutation)", chTableName(statement)),
				Suggestion: "restrict the mutation with a selective WHERE predicate or use partition-level operations instead of WHERE 1 / WHERE true",
				Metadata:   map[string]any{"table": chTableName(statement), "action": string(act.Kind)},
			})
		}
	}
	return findings, nil
}

// 27. ddl.ch.alter.drop_column.warn
type chAlterDropColumnWarnRule struct {
	level rule.Level
}

func newCHAlterDropColumnWarnRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	return chAlterDropColumnWarnRule{level: configuredLevel(cfg, rule.LevelWarning)}, nil
}

func (r chAlterDropColumnWarnRule) ID() string { return ruleIDCHAlterDropColumnWarn }

func (r chAlterDropColumnWarnRule) AppliesTo(statement spec.Statement) bool {
	return appliesToCHDDL(statement, spec.DDLOperationAlterTable)
}

func (r chAlterDropColumnWarnRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	var findings []rule.Finding
	for _, act := range statement.DDL.ClickHouse.AlterActions {
		if act.Kind != spec.CHAlterDropColumn {
			continue
		}
		findings = append(findings, rule.Finding{
			Level:      r.level,
			Message:    fmt.Sprintf("ALTER TABLE %q DROP COLUMN %q permanently removes column data and may break dependent views or Distributed tables", chTableName(statement), act.ColumnName),
			Suggestion: "verify no Materialized Views, Distributed tables, or ORDER BY/PRIMARY KEY expressions depend on this column before dropping",
			Metadata:   map[string]any{"table": chTableName(statement), "column": act.ColumnName},
		})
	}
	return findings, nil
}

// 28. ddl.ch.alter.modify_column.warn
type chAlterModifyColumnWarnRule struct {
	level rule.Level
}

func newCHAlterModifyColumnWarnRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	return chAlterModifyColumnWarnRule{level: configuredLevel(cfg, rule.LevelWarning)}, nil
}

func (r chAlterModifyColumnWarnRule) ID() string { return ruleIDCHAlterModifyColumnWarn }

func (r chAlterModifyColumnWarnRule) AppliesTo(statement spec.Statement) bool {
	return appliesToCHDDL(statement, spec.DDLOperationAlterTable)
}

func (r chAlterModifyColumnWarnRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	var findings []rule.Finding
	for _, act := range statement.DDL.ClickHouse.AlterActions {
		if act.Kind != spec.CHAlterModifyColumn {
			continue
		}
		findings = append(findings, rule.Finding{
			Level:      r.level,
			Message:    fmt.Sprintf("ALTER TABLE %q MODIFY COLUMN %q may trigger a mutation rewriting existing column data across parts", chTableName(statement), act.ColumnName),
			Suggestion: "verify type/codec conversion cost on production table size before running MODIFY COLUMN",
			Metadata:   map[string]any{"table": chTableName(statement), "column": act.ColumnName},
		})
	}
	return findings, nil
}

// 29. ddl.ch.alter.drop_partition.forbid
type chAlterDropPartitionForbidRule struct {
	forbid bool
	level  rule.Level
}

func newCHAlterDropPartitionForbidRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	forbid, err := boolParam(ruleIDCHAlterDropPartitionForbid, cfg, "forbid", true)
	if err != nil {
		return nil, err
	}
	return chAlterDropPartitionForbidRule{forbid: forbid, level: configuredLevel(cfg, rule.LevelBlocker)}, nil
}

func (r chAlterDropPartitionForbidRule) ID() string { return ruleIDCHAlterDropPartitionForbid }

func (r chAlterDropPartitionForbidRule) AppliesTo(statement spec.Statement) bool {
	return r.forbid && appliesToCHDDL(statement, spec.DDLOperationAlterTable)
}

func (r chAlterDropPartitionForbidRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	for _, act := range statement.DDL.ClickHouse.AlterActions {
		if act.Kind == spec.CHAlterDropPartition {
			return []rule.Finding{{
				Level:      r.level,
				Message:    fmt.Sprintf("ALTER TABLE %q DROP PARTITION permanently destroys partition data", chTableName(statement)),
				Suggestion: "consider DETACH PARTITION first for safer rollback, or confirm retention approval before DROP PARTITION",
				Metadata:   map[string]any{"table": chTableName(statement), "detached": act.HasDetached},
			}}, nil
		}
	}
	return nil, nil
}

// 30. ddl.ch.alter.modify_order_by.warn
type chAlterModifyOrderByWarnRule struct {
	level rule.Level
}

func newCHAlterModifyOrderByWarnRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	return chAlterModifyOrderByWarnRule{level: configuredLevel(cfg, rule.LevelWarning)}, nil
}

func (r chAlterModifyOrderByWarnRule) ID() string { return ruleIDCHAlterModifyOrderByWarn }

func (r chAlterModifyOrderByWarnRule) AppliesTo(statement spec.Statement) bool {
	return appliesToCHDDL(statement, spec.DDLOperationAlterTable)
}

func (r chAlterModifyOrderByWarnRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	for _, act := range statement.DDL.ClickHouse.AlterActions {
		if act.Kind == spec.CHAlterModifyOrderBy {
			return []rule.Finding{{
				Level:      r.level,
				Message:    fmt.Sprintf("ALTER TABLE %q MODIFY ORDER BY only supports appending newly added columns and affects table sorting invariants", chTableName(statement)),
				Suggestion: "verify the new ORDER BY extends the existing key only with newly added columns, or migrate to a new table",
				Metadata:   map[string]any{"table": chTableName(statement)},
			}}, nil
		}
	}
	return nil, nil
}

// 31. ddl.ch.alter.ttl.change.warn
type chAlterTTLChangeWarnRule struct {
	level rule.Level
}

func newCHAlterTTLChangeWarnRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	return chAlterTTLChangeWarnRule{level: configuredLevel(cfg, rule.LevelWarning)}, nil
}

func (r chAlterTTLChangeWarnRule) ID() string { return ruleIDCHAlterTTLChangeWarn }

func (r chAlterTTLChangeWarnRule) AppliesTo(statement spec.Statement) bool {
	return appliesToCHDDL(statement, spec.DDLOperationAlterTable)
}

func (r chAlterTTLChangeWarnRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	for _, act := range statement.DDL.ClickHouse.AlterActions {
		if act.Kind == spec.CHAlterModifyTTL || act.Kind == spec.CHAlterRemoveTTL {
			return []rule.Finding{{
				Level:      r.level,
				Message:    fmt.Sprintf("ALTER TABLE %q changes TTL configuration (%s), which affects data retention and background merges", chTableName(statement), act.Kind),
				Suggestion: "review retention impact and merge_with_ttl_timeout before changing table TTL",
				Metadata:   map[string]any{"table": chTableName(statement), "action": string(act.Kind)},
			}}, nil
		}
	}
	return nil, nil
}

// 32. ddl.ch.table.drop.forbid
type chTableDropForbidRule struct {
	forbid bool
	level  rule.Level
}

func newCHTableDropForbidRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	forbid, err := boolParam(ruleIDCHTableDropForbid, cfg, "forbid", true)
	if err != nil {
		return nil, err
	}
	return chTableDropForbidRule{forbid: forbid, level: configuredLevel(cfg, rule.LevelBlocker)}, nil
}

func (r chTableDropForbidRule) ID() string { return ruleIDCHTableDropForbid }

func (r chTableDropForbidRule) AppliesTo(statement spec.Statement) bool {
	return r.forbid && appliesToCHDDL(statement, spec.DDLOperationDropTable)
}

func (r chTableDropForbidRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	ch := statement.DDL.ClickHouse
	msg := fmt.Sprintf("DROP TABLE %q is forbidden", chTableName(statement))
	if ch.HasSync {
		msg = fmt.Sprintf("DROP TABLE %q SYNC is forbidden and blocks until physical files are deleted", chTableName(statement))
	}
	return []rule.Finding{{
		Level:      r.level,
		Message:    msg,
		Suggestion: "remove DROP TABLE or guard approved cleanup with explicit review/suppression",
		Metadata:   map[string]any{"table": chTableName(statement), "sync": ch.HasSync},
	}}, nil
}

// 33. ddl.ch.table.truncate.forbid
type chTableTruncateForbidRule struct {
	forbid bool
	level  rule.Level
}

func newCHTableTruncateForbidRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	forbid, err := boolParam(ruleIDCHTableTruncateForbid, cfg, "forbid", true)
	if err != nil {
		return nil, err
	}
	return chTableTruncateForbidRule{forbid: forbid, level: configuredLevel(cfg, rule.LevelBlocker)}, nil
}

func (r chTableTruncateForbidRule) ID() string { return ruleIDCHTableTruncateForbid }

func (r chTableTruncateForbidRule) AppliesTo(statement spec.Statement) bool {
	return r.forbid && appliesToCHDDL(statement, spec.DDLOperationTruncateTable)
}

func (r chTableTruncateForbidRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	return []rule.Finding{{
		Level:      r.level,
		Message:    fmt.Sprintf("TRUNCATE TABLE %q permanently deletes all data in the table", chTableName(statement)),
		Suggestion: "avoid TRUNCATE TABLE in migrations or require explicit operational approval",
		Metadata:   map[string]any{"table": chTableName(statement)},
	}}, nil
}

// 34. ddl.ch.database.drop.forbid
type chDatabaseDropForbidRule struct {
	forbid bool
	level  rule.Level
}

func newCHDatabaseDropForbidRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	forbid, err := boolParam(ruleIDCHDatabaseDropForbid, cfg, "forbid", true)
	if err != nil {
		return nil, err
	}
	return chDatabaseDropForbidRule{forbid: forbid, level: configuredLevel(cfg, rule.LevelBlocker)}, nil
}

func (r chDatabaseDropForbidRule) ID() string { return ruleIDCHDatabaseDropForbid }

func (r chDatabaseDropForbidRule) AppliesTo(statement spec.Statement) bool {
	return r.forbid && appliesToCHDDL(statement, spec.DDLOperationDropDatabase)
}

func (r chDatabaseDropForbidRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	db := statement.DDL.ClickHouse.DatabaseName
	return []rule.Finding{{
		Level:      r.level,
		Message:    fmt.Sprintf("DROP DATABASE %q permanently removes the database and all contained tables", db),
		Suggestion: "avoid DROP DATABASE in automated migrations",
		Metadata:   map[string]any{"database": db},
	}}, nil
}

// 35. ddl.ch.database.engine.ordinary.forbid
type chDatabaseEngineOrdinaryForbidRule struct {
	forbid bool
	level  rule.Level
}

func newCHDatabaseEngineOrdinaryForbidRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	forbid, err := boolParam(ruleIDCHDatabaseEngineOrdinaryForbid, cfg, "forbid", true)
	if err != nil {
		return nil, err
	}
	return chDatabaseEngineOrdinaryForbidRule{forbid: forbid, level: configuredLevel(cfg, rule.LevelWarning)}, nil
}

func (r chDatabaseEngineOrdinaryForbidRule) ID() string { return ruleIDCHDatabaseEngineOrdinaryForbid }

func (r chDatabaseEngineOrdinaryForbidRule) AppliesTo(statement spec.Statement) bool {
	return r.forbid && appliesToCHDDL(statement, spec.DDLOperationCreateDatabase)
}

func (r chDatabaseEngineOrdinaryForbidRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	eng := strings.TrimSpace(statement.DDL.ClickHouse.DatabaseEngine)
	if !strings.EqualFold(eng, "Ordinary") {
		return nil, nil
	}
	return []rule.Finding{{
		Level:      r.level,
		Message:    fmt.Sprintf("database %q uses deprecated ENGINE = Ordinary", statement.DDL.ClickHouse.DatabaseName),
		Suggestion: "use ENGINE = Atomic (default) or ENGINE = Replicated",
		Metadata:   map[string]any{"database": statement.DDL.ClickHouse.DatabaseName, "engine": eng},
	}}, nil
}

// 36. ddl.ch.optimize.final.forbid
type chOptimizeFinalForbidRule struct {
	forbid bool
	level  rule.Level
}

func newCHOptimizeFinalForbidRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	forbid, err := boolParam(ruleIDCHOptimizeFinalForbid, cfg, "forbid", true)
	if err != nil {
		return nil, err
	}
	return chOptimizeFinalForbidRule{forbid: forbid, level: configuredLevel(cfg, rule.LevelBlocker)}, nil
}

func (r chOptimizeFinalForbidRule) ID() string { return ruleIDCHOptimizeFinalForbid }

func (r chOptimizeFinalForbidRule) AppliesTo(statement spec.Statement) bool {
	return r.forbid &&
		appliesToCHDDL(statement, spec.DDLOperationOptimizeTable) &&
		statement.DDL.ClickHouse.Optimize != nil
}

func (r chOptimizeFinalForbidRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) || !statement.DDL.ClickHouse.Optimize.Final {
		return nil, nil
	}
	return []rule.Finding{{
		Level:      r.level,
		Message:    fmt.Sprintf("OPTIMIZE TABLE %q FINAL forces an expensive full-part merge that can saturate cluster CPU and disk I/O", chTableName(statement)),
		Suggestion: "rely on background merges or scope OPTIMIZE to a single PARTITION without FINAL",
		Metadata:   map[string]any{"table": chTableName(statement), "has_partition": statement.DDL.ClickHouse.Optimize.HasPartition},
	}}, nil
}
