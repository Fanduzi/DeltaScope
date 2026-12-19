package ddl

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/Fanduzi/DeltaScope/internal/domain/policy"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

const (
	ruleIDCHTableExistsRequire             = "ddl.ch.table.exists.require"
	ruleIDCHTableCreateExistsForbid        = "ddl.ch.table.create.exists.forbid"
	ruleIDCHAlterColumnExistsRequire       = "ddl.ch.alter.column.exists.require"
	ruleIDCHAlterAddColumnExistsForbid     = "ddl.ch.alter.add_column.exists.forbid"
	ruleIDCHClusterExistsRequire           = "ddl.ch.cluster.exists.require"
	ruleIDCHDistributedLocalTableExistsReq = "ddl.ch.distributed.local_table.exists.require"
	ruleIDCHPartsActiveMaxCount            = "ddl.ch.parts.active.max_count"
)

// 37. ddl.ch.table.exists.require (metadata-aware: system.tables)
type chTableExistsRequireRule struct {
	level rule.Level
}

func newCHTableExistsRequireRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	return chTableExistsRequireRule{level: configuredLevel(cfg, rule.LevelBlocker)}, nil
}

func (r chTableExistsRequireRule) ID() string { return ruleIDCHTableExistsRequire }

func (r chTableExistsRequireRule) AppliesTo(statement spec.Statement) bool {
	if statement.Dialect != spec.DialectClickHouse {
		return false
	}
	if statement.Kind == spec.KindDDL && statement.DDL != nil && statement.DDL.ClickHouse != nil && statement.DDL.Table != nil {
		switch statement.DDL.Operation {
		case spec.DDLOperationAlterTable, spec.DDLOperationOptimizeTable, spec.DDLOperationRenameTable:
			return true
		case spec.DDLOperationDropTable, spec.DDLOperationTruncateTable:
			return !statement.DDL.ClickHouse.IfExists
		}
	}
	if statement.Kind == spec.KindDML && statement.DML != nil && len(statement.DML.MutationTargetTables()) > 0 {
		return statement.DML.Operation == spec.DMLOperationDelete || statement.DML.Operation == spec.DMLOperationInsert
	}
	return false
}

func (r chTableExistsRequireRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) || statement.Metadata == nil {
		return nil, nil
	}
	targets := statement.Metadata.TargetTables
	if len(targets) == 0 {
		name := chTableName(statement)
		if statement.DML != nil {
			name = statement.DML.MutationTargetTables()[0].Name
		}
		targets = []spec.TargetBinding{{Table: spec.Table{Name: name}, Snapshot: statement.Metadata.TargetTable}}
	}
	var findings []rule.Finding
	for _, target := range targets {
		if target.Snapshot == nil || target.Snapshot.Exists {
			continue
		}
		findings = append(findings, rule.Finding{
			Level:      r.level,
			Message:    fmt.Sprintf("target ClickHouse table %q does not exist in live metadata", target.Table.Name),
			Suggestion: "create the table first or check the database/table name spelling (ClickHouse identifiers are case-sensitive)",
			Metadata:   map[string]any{"table": target.Table.Name, "schema": target.Snapshot.Schema},
		})
	}
	return findings, nil
}

// 38. ddl.ch.table.create.exists.forbid (metadata-aware: system.tables)
type chTableCreateExistsForbidRule struct {
	level rule.Level
}

func newCHTableCreateExistsForbidRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	return chTableCreateExistsForbidRule{level: configuredLevel(cfg, rule.LevelBlocker)}, nil
}

func (r chTableCreateExistsForbidRule) ID() string { return ruleIDCHTableCreateExistsForbid }

func (r chTableCreateExistsForbidRule) AppliesTo(statement spec.Statement) bool {
	return appliesToCHDDL(statement, spec.DDLOperationCreateTable) &&
		statement.DDL.Table != nil &&
		!statement.DDL.ClickHouse.IfNotExists &&
		!statement.DDL.ClickHouse.OrReplace &&
		!statement.DDL.ClickHouse.HasTemporary
}

func (r chTableCreateExistsForbidRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	snapshot, ok := targetTableSnapshot(statement)
	if !ok || snapshot == nil || !snapshot.Exists {
		return nil, nil
	}
	return []rule.Finding{{
		Level:      r.level,
		Message:    fmt.Sprintf("ClickHouse table %q already exists in live metadata", chTableName(statement)),
		Suggestion: "use CREATE TABLE IF NOT EXISTS or choose a different table name",
		Metadata:   map[string]any{"table": chTableName(statement), "schema": snapshot.Schema},
	}}, nil
}

// 39. ddl.ch.alter.column.exists.require (metadata-aware: system.columns, case-sensitive)
type chAlterColumnExistsRequireRule struct {
	level rule.Level
}

func newCHAlterColumnExistsRequireRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	return chAlterColumnExistsRequireRule{level: configuredLevel(cfg, rule.LevelBlocker)}, nil
}

func (r chAlterColumnExistsRequireRule) ID() string { return ruleIDCHAlterColumnExistsRequire }

func (r chAlterColumnExistsRequireRule) AppliesTo(statement spec.Statement) bool {
	return appliesToCHDDL(statement, spec.DDLOperationAlterTable) &&
		len(statement.DDL.ClickHouse.AlterActions) > 0
}

func (r chAlterColumnExistsRequireRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	snapshot, ok := targetTableSnapshot(statement)
	if !ok || snapshot == nil || !snapshot.Exists {
		return nil, nil
	}
	cols, known := chSnapshotColumnSet(snapshot)
	if !known {
		return nil, nil
	}
	var findings []rule.Finding
	for _, act := range statement.DDL.ClickHouse.AlterActions {
		switch act.Kind {
		case spec.CHAlterDropColumn, spec.CHAlterModifyColumn, spec.CHAlterRenameColumn, spec.CHAlterClearColumn:
			if act.IfExists || act.ColumnName == "" {
				continue
			}
			if !cols[act.ColumnName] {
				findings = append(findings, rule.Finding{
					Level:      r.level,
					Message:    fmt.Sprintf("column %q does not exist on ClickHouse table %q", act.ColumnName, chTableName(statement)),
					Suggestion: "verify exact case-sensitive column spelling in system.columns or guard with IF EXISTS",
					Metadata:   map[string]any{"table": chTableName(statement), "column": act.ColumnName, "action": string(act.Kind)},
				})
			}
		}
	}
	return findings, nil
}

// 40. ddl.ch.alter.add_column.exists.forbid (metadata-aware: system.columns, case-sensitive)
type chAlterAddColumnExistsForbidRule struct {
	level rule.Level
}

func newCHAlterAddColumnExistsForbidRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	return chAlterAddColumnExistsForbidRule{level: configuredLevel(cfg, rule.LevelBlocker)}, nil
}

func (r chAlterAddColumnExistsForbidRule) ID() string { return ruleIDCHAlterAddColumnExistsForbid }

func (r chAlterAddColumnExistsForbidRule) AppliesTo(statement spec.Statement) bool {
	return appliesToCHDDL(statement, spec.DDLOperationAlterTable) &&
		len(statement.DDL.ClickHouse.AlterActions) > 0
}

func (r chAlterAddColumnExistsForbidRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	snapshot, ok := targetTableSnapshot(statement)
	if !ok || snapshot == nil || !snapshot.Exists {
		return nil, nil
	}
	cols, known := chSnapshotColumnSet(snapshot)
	if !known {
		return nil, nil
	}
	var findings []rule.Finding
	for _, act := range statement.DDL.ClickHouse.AlterActions {
		if act.Kind != spec.CHAlterAddColumn || act.IfNotExists || act.ColumnName == "" {
			continue
		}
		if cols[act.ColumnName] {
			findings = append(findings, rule.Finding{
				Level:      r.level,
				Message:    fmt.Sprintf("column %q already exists on ClickHouse table %q", act.ColumnName, chTableName(statement)),
				Suggestion: "use ADD COLUMN IF NOT EXISTS or modify the existing column instead",
				Metadata:   map[string]any{"table": chTableName(statement), "column": act.ColumnName},
			})
		}
	}
	return findings, nil
}

func chSnapshotColumnSet(snapshot *spec.TableSnapshot) (map[string]bool, bool) {
	if snapshot == nil {
		return nil, false
	}
	if snapshot.ClickHouse != nil && snapshot.ClickHouse.ColumnsKnown {
		out := make(map[string]bool, len(snapshot.ClickHouse.Columns))
		for name := range snapshot.ClickHouse.Columns {
			out[name] = true
		}
		return out, true
	}
	if len(snapshot.Columns) > 0 {
		out := make(map[string]bool, len(snapshot.Columns))
		for _, col := range snapshot.Columns {
			out[col.Name] = true
		}
		return out, true
	}
	return nil, false
}

// 41. ddl.ch.cluster.exists.require (metadata-aware: system.clusters)
type chClusterExistsRequireRule struct {
	level rule.Level
}

func newCHClusterExistsRequireRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	return chClusterExistsRequireRule{level: configuredLevel(cfg, rule.LevelBlocker)}, nil
}

func (r chClusterExistsRequireRule) ID() string { return ruleIDCHClusterExistsRequire }

func (r chClusterExistsRequireRule) AppliesTo(statement spec.Statement) bool {
	if statement.Dialect != spec.DialectClickHouse {
		return false
	}
	return len(chReferencedClusterNames(statement)) > 0
}

func (r chClusterExistsRequireRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	if statement.Metadata == nil || statement.Metadata.Instance == nil || statement.Metadata.Instance.ClickHouse == nil {
		return nil, nil
	}
	inst := statement.Metadata.Instance.ClickHouse
	if !inst.ClustersKnown {
		return nil, nil
	}
	var findings []rule.Finding
	for _, cluster := range chReferencedClusterNames(statement) {
		if !inst.Clusters[cluster] {
			findings = append(findings, rule.Finding{
				Level:      r.level,
				Message:    fmt.Sprintf("ClickHouse cluster %q was not found in live system.clusters", cluster),
				Suggestion: "check the exact case-sensitive cluster name configured in system.clusters",
				Metadata:   map[string]any{"cluster": cluster},
			})
		}
	}
	return findings, nil
}

func (r chClusterExistsRequireRule) EvidenceGaps(statement spec.Statement) []rule.EvidenceGap {
	if statement.Metadata == nil || statement.Metadata.Instance == nil {
		return nil
	}
	inst := statement.Metadata.Instance.ClickHouse
	if inst == nil || inst.ClustersKnown || !r.AppliesTo(statement) {
		return nil
	}
	return []rule.EvidenceGap{{ReasonCode: "metadata_unavailable", RequiredFacts: []string{"instance.clickhouse_clusters"}}}
}

func chReferencedClusterNames(statement spec.Statement) []string {
	var names []string
	add := func(name string) {
		name = strings.TrimSpace(name)
		if name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	if statement.DDL != nil && statement.DDL.ClickHouse != nil {
		ch := statement.DDL.ClickHouse
		add(ch.OnCluster)
		if ch.Distributed != nil {
			add(ch.Distributed.Cluster)
		}
	}
	if statement.DML != nil && statement.DML.ClickHouse != nil {
		add(statement.DML.ClickHouse.OnCluster)
	}
	return names
}

// 42. ddl.ch.distributed.local_table.exists.require (metadata-aware: system.tables)
type chDistributedLocalTableExistsRule struct {
	level rule.Level
}

func newCHDistributedLocalTableExistsRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	return chDistributedLocalTableExistsRule{level: configuredLevel(cfg, rule.LevelBlocker)}, nil
}

func (r chDistributedLocalTableExistsRule) ID() string {
	return ruleIDCHDistributedLocalTableExistsReq
}

func (r chDistributedLocalTableExistsRule) AppliesTo(statement spec.Statement) bool {
	return appliesToCHDDL(statement, spec.DDLOperationCreateTable) &&
		statement.DDL.ClickHouse.EngineFamily == "distributed" &&
		statement.DDL.ClickHouse.Distributed != nil &&
		strings.TrimSpace(statement.DDL.ClickHouse.Distributed.RemoteTable) != ""
}

func (r chDistributedLocalTableExistsRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	snapshot, ok := targetTableSnapshot(statement)
	if !ok || snapshot == nil || snapshot.ClickHouse == nil || snapshot.ClickHouse.LocalTargetTable == nil {
		return nil, nil
	}
	local := snapshot.ClickHouse.LocalTargetTable
	if local.Exists {
		return nil, nil
	}
	return []rule.Finding{{
		Level:      r.level,
		Message:    fmt.Sprintf("Distributed table %q references local table %q.%q which does not exist in live metadata", chTableName(statement), local.Database, local.Table),
		Suggestion: "create the underlying local MergeTree table before creating the Distributed table",
		Metadata: map[string]any{
			"table":           chTableName(statement),
			"remote_database": local.Database,
			"remote_table":    local.Table,
		},
	}}, nil
}

// 43. ddl.ch.parts.active.max_count (metadata-aware: system.parts)
type chPartsActiveMaxCountRule struct {
	limit int
	level rule.Level
}

func newCHPartsActiveMaxCountRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	limit, err := boundedIntParam(ruleIDCHPartsActiveMaxCount, cfg, "limit", 300, 1)
	if err != nil {
		return nil, err
	}
	return chPartsActiveMaxCountRule{limit: limit, level: configuredLevel(cfg, rule.LevelWarning)}, nil
}

func (r chPartsActiveMaxCountRule) ID() string { return ruleIDCHPartsActiveMaxCount }

func (r chPartsActiveMaxCountRule) AppliesTo(statement spec.Statement) bool {
	if statement.Dialect != spec.DialectClickHouse {
		return false
	}
	if statement.Kind == spec.KindDDL && statement.DDL != nil && statement.DDL.ClickHouse != nil {
		switch statement.DDL.Operation {
		case spec.DDLOperationAlterTable, spec.DDLOperationOptimizeTable:
			return true
		}
	}
	if statement.Kind == spec.KindDML && statement.DML != nil {
		return statement.DML.Operation == spec.DMLOperationDelete || statement.DML.Operation == spec.DMLOperationInsert
	}
	return false
}

func (r chPartsActiveMaxCountRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	snapshot, ok := targetTableSnapshot(statement)
	if !ok || snapshot == nil || !snapshot.Exists || snapshot.ClickHouse == nil || !snapshot.ClickHouse.ActivePartsKnown {
		return nil, nil
	}
	if snapshot.ClickHouse.ActiveParts <= r.limit {
		return nil, nil
	}
	name := chTableName(statement)
	if name == "" && statement.DML != nil && len(statement.DML.MutationTargetTables()) > 0 {
		name = statement.DML.MutationTargetTables()[0].Name
	}
	return []rule.Finding{{
		Level:      r.level,
		Message:    fmt.Sprintf("ClickHouse table %q currently has %d active parts, exceeding threshold of %d", name, snapshot.ClickHouse.ActiveParts, r.limit),
		Suggestion: "investigate partitioning granularity and background merges before issuing heavy mutations or writes",
		Metadata: map[string]any{
			"table":        name,
			"active_parts": snapshot.ClickHouse.ActiveParts,
			"limit":        r.limit,
		},
	}}, nil
}
