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
	ruleIDCHTableEngineRequire                  = "ddl.ch.table.engine.require"
	ruleIDCHTableEngineAllowlist                = "ddl.ch.table.engine.allowlist"
	ruleIDCHTableOrderByRequire                 = "ddl.ch.table.order_by.require"
	ruleIDCHTableOrderByNullableForbid          = "ddl.ch.table.order_by.nullable.forbid"
	ruleIDCHTableOrderByColumnsMaxCount         = "ddl.ch.table.order_by.columns.max_count"
	ruleIDCHTablePrimaryKeyPrefixRequire        = "ddl.ch.table.primary_key.order_by_prefix.valid"
	ruleIDCHTablePartitionByNullableForbid      = "ddl.ch.table.partition_by.nullable.forbid"
	ruleIDCHTablePartitionByHighCardinalityWarn = "ddl.ch.table.partition_by.high_cardinality.warn"
	ruleIDCHTableReplicatedClusterWarn          = "ddl.ch.table.replicated.cluster.warn"
	ruleIDCHDistributedShardingKeyRequire       = "ddl.ch.distributed.sharding_key.require"
)

func appliesToCHDDL(statement spec.Statement, ops ...spec.DDLOperation) bool {
	if statement.Dialect != spec.DialectClickHouse || statement.Kind != spec.KindDDL || statement.DDL == nil || statement.DDL.ClickHouse == nil {
		return false
	}
	if len(ops) == 0 {
		return true
	}
	for _, op := range ops {
		if statement.DDL.Operation == op {
			return true
		}
	}
	return false
}

func isCHMergeTreeFamily(family string) bool {
	return strings.Contains(family, "mergetree")
}

func chColumnMap(ch *spec.ClickHouseDDL) map[string]spec.ClickHouseColumn {
	m := make(map[string]spec.ClickHouseColumn, len(ch.Columns))
	for _, col := range ch.Columns {
		m[col.Name] = col
	}
	return m
}

func chTableName(statement spec.Statement) string {
	if statement.DDL != nil && statement.DDL.Table != nil {
		return statement.DDL.Table.Name
	}
	return ""
}

// 1. ddl.ch.table.engine.require
type chTableEngineRequireRule struct {
	required bool
	level    rule.Level
}

func newCHTableEngineRequireRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	required, err := boolParam(ruleIDCHTableEngineRequire, cfg, "required", true)
	if err != nil {
		return nil, err
	}
	return chTableEngineRequireRule{required: required, level: configuredLevel(cfg, rule.LevelBlocker)}, nil
}

func (r chTableEngineRequireRule) ID() string { return ruleIDCHTableEngineRequire }

func (r chTableEngineRequireRule) AppliesTo(statement spec.Statement) bool {
	if !r.required || !appliesToCHDDL(statement, spec.DDLOperationCreateTable) {
		return false
	}
	ch := statement.DDL.ClickHouse
	return !ch.HasTemporary && !ch.HasAsTable && !ch.HasTableFunc
}

func (r chTableEngineRequireRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	if strings.TrimSpace(statement.DDL.ClickHouse.EngineName) != "" {
		return nil, nil
	}
	return []rule.Finding{{
		Level:      r.level,
		Message:    fmt.Sprintf("ClickHouse table %q must declare an explicit ENGINE clause", chTableName(statement)),
		Suggestion: "specify a MergeTree-family or Distributed ENGINE explicitly",
		Metadata:   map[string]any{"table": chTableName(statement)},
	}}, nil
}

// 2. ddl.ch.table.engine.allowlist
type chTableEngineAllowlistRule struct {
	allowlist map[string]struct{}
	level     rule.Level
}

func newCHTableEngineAllowlistRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	allowlist, err := normalizedStringSetParam(ruleIDCHTableEngineAllowlist, cfg, "allowlist", []string{
		"mergetree", "replicated_mergetree", "shared_mergetree",
		"replacing_mergetree", "summing_mergetree", "aggregating_mergetree",
		"collapsing_mergetree", "versioned_collapsing_mergetree",
		"graphite_mergetree", "coalescing_mergetree", "distributed",
	})
	if err != nil {
		return nil, err
	}
	return chTableEngineAllowlistRule{allowlist: allowlist, level: configuredLevel(cfg, rule.LevelWarning)}, nil
}

func (r chTableEngineAllowlistRule) ID() string { return ruleIDCHTableEngineAllowlist }

func (r chTableEngineAllowlistRule) AppliesTo(statement spec.Statement) bool {
	return appliesToCHDDL(statement, spec.DDLOperationCreateTable) &&
		!statement.DDL.ClickHouse.HasTemporary &&
		strings.TrimSpace(statement.DDL.ClickHouse.EngineName) != ""
}

func (r chTableEngineAllowlistRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	ch := statement.DDL.ClickHouse
	family := strings.ToLower(strings.TrimSpace(ch.EngineFamily))
	name := strings.ToLower(strings.TrimSpace(ch.EngineName))
	if _, ok := r.allowlist[family]; ok {
		return nil, nil
	}
	if _, ok := r.allowlist[name]; ok {
		return nil, nil
	}
	return []rule.Finding{{
		Level:      r.level,
		Message:    fmt.Sprintf("table %q uses engine %q which is outside the approved ClickHouse engine allowlist", chTableName(statement), ch.EngineName),
		Suggestion: "use an approved MergeTree-family or Distributed engine for production persistence",
		Metadata: map[string]any{
			"table":         chTableName(statement),
			"engine":        ch.EngineName,
			"engine_family": ch.EngineFamily,
		},
	}}, nil
}

// 3. ddl.ch.table.order_by.require
type chTableOrderByRequireRule struct {
	required bool
	level    rule.Level
}

func newCHTableOrderByRequireRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	required, err := boolParam(ruleIDCHTableOrderByRequire, cfg, "required", true)
	if err != nil {
		return nil, err
	}
	return chTableOrderByRequireRule{required: required, level: configuredLevel(cfg, rule.LevelBlocker)}, nil
}

func (r chTableOrderByRequireRule) ID() string { return ruleIDCHTableOrderByRequire }

func (r chTableOrderByRequireRule) AppliesTo(statement spec.Statement) bool {
	return r.required &&
		appliesToCHDDL(statement, spec.DDLOperationCreateTable) &&
		isCHMergeTreeFamily(statement.DDL.ClickHouse.EngineFamily)
}

func (r chTableOrderByRequireRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	ch := statement.DDL.ClickHouse
	if (ch.HasOrderBy && !ch.OrderByIsTupleEmpty && len(ch.OrderByExprs) > 0) ||
		(ch.HasPrimaryKey && len(ch.PrimaryKeyExprs) > 0) {
		return nil, nil
	}
	msg := fmt.Sprintf("MergeTree table %q must define an explicit non-empty ORDER BY clause", chTableName(statement))
	if ch.OrderByIsTupleEmpty {
		msg = fmt.Sprintf("MergeTree table %q uses ORDER BY tuple(); define explicit sorting columns for query pruning", chTableName(statement))
	}
	return []rule.Finding{{
		Level:      r.level,
		Message:    msg,
		Suggestion: "add an ORDER BY (...) sorting key aligned with the primary query filter columns",
		Metadata:   map[string]any{"table": chTableName(statement), "engine": ch.EngineName},
	}}, nil
}

// 4. ddl.ch.table.order_by.nullable.forbid
type chTableOrderByNullableForbidRule struct {
	forbid bool
	level  rule.Level
}

func newCHTableOrderByNullableForbidRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	forbid, err := boolParam(ruleIDCHTableOrderByNullableForbid, cfg, "forbid", true)
	if err != nil {
		return nil, err
	}
	return chTableOrderByNullableForbidRule{forbid: forbid, level: configuredLevel(cfg, rule.LevelBlocker)}, nil
}

func (r chTableOrderByNullableForbidRule) ID() string { return ruleIDCHTableOrderByNullableForbid }

func (r chTableOrderByNullableForbidRule) AppliesTo(statement spec.Statement) bool {
	if !r.forbid || !appliesToCHDDL(statement, spec.DDLOperationCreateTable) {
		return false
	}
	ch := statement.DDL.ClickHouse
	return len(ch.Columns) > 0 && (len(ch.OrderByColumns) > 0 || len(ch.PrimaryKeyColumns) > 0)
}

func (r chTableOrderByNullableForbidRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	ch := statement.DDL.ClickHouse
	cols := chColumnMap(ch)
	seen := make(map[string]struct{})
	var findings []rule.Finding
	keyCols := append(append([]string(nil), ch.OrderByColumns...), ch.PrimaryKeyColumns...)
	for _, name := range keyCols {
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		col, ok := cols[name]
		if !ok || !col.IsNullable {
			continue
		}
		findings = append(findings, rule.Finding{
			Level:      r.level,
			Message:    fmt.Sprintf("sorting/primary key column %q on table %q must not be Nullable", col.Name, chTableName(statement)),
			Suggestion: "use a non-Nullable type with a sentinel default value for ORDER BY / PRIMARY KEY columns",
			Metadata:   map[string]any{"table": chTableName(statement), "column": col.Name, "type": col.RawType},
		})
	}
	return findings, nil
}

// 5. ddl.ch.table.order_by.columns.max_count
type chTableOrderByColumnsMaxCountRule struct {
	limit int
	level rule.Level
}

func newCHTableOrderByColumnsMaxCountRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	limit, err := boundedIntParam(ruleIDCHTableOrderByColumnsMaxCount, cfg, "limit", 4, 1)
	if err != nil {
		return nil, err
	}
	return chTableOrderByColumnsMaxCountRule{limit: limit, level: configuredLevel(cfg, rule.LevelWarning)}, nil
}

func (r chTableOrderByColumnsMaxCountRule) ID() string { return ruleIDCHTableOrderByColumnsMaxCount }

func (r chTableOrderByColumnsMaxCountRule) AppliesTo(statement spec.Statement) bool {
	return appliesToCHDDL(statement, spec.DDLOperationCreateTable) &&
		isCHMergeTreeFamily(statement.DDL.ClickHouse.EngineFamily) &&
		len(statement.DDL.ClickHouse.OrderByExprs) > 0
}

func (r chTableOrderByColumnsMaxCountRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	count := len(statement.DDL.ClickHouse.OrderByExprs)
	if count <= r.limit {
		return nil, nil
	}
	return []rule.Finding{{
		Level:      r.level,
		Message:    fmt.Sprintf("table %q ORDER BY key has %d expressions, exceeding limit of %d", chTableName(statement), count, r.limit),
		Suggestion: "keep MergeTree ORDER BY concise with the highest-selectivity filter columns first",
		Metadata:   map[string]any{"table": chTableName(statement), "count": count, "limit": r.limit},
	}}, nil
}

// 6. ddl.ch.table.primary_key.prefix.require
type chTablePrimaryKeyPrefixRequireRule struct {
	required bool
	level    rule.Level
}

func newCHTablePrimaryKeyPrefixRequireRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	required, err := boolParam(ruleIDCHTablePrimaryKeyPrefixRequire, cfg, "required", true)
	if err != nil {
		return nil, err
	}
	return chTablePrimaryKeyPrefixRequireRule{required: required, level: configuredLevel(cfg, rule.LevelBlocker)}, nil
}

func (r chTablePrimaryKeyPrefixRequireRule) ID() string { return ruleIDCHTablePrimaryKeyPrefixRequire }

func (r chTablePrimaryKeyPrefixRequireRule) AppliesTo(statement spec.Statement) bool {
	if !r.required || !appliesToCHDDL(statement, spec.DDLOperationCreateTable) {
		return false
	}
	ch := statement.DDL.ClickHouse
	return isCHMergeTreeFamily(ch.EngineFamily) && ch.HasPrimaryKey && ch.HasOrderBy && len(ch.PrimaryKeyExprs) > 0 && len(ch.OrderByExprs) > 0
}

func (r chTablePrimaryKeyPrefixRequireRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	ch := statement.DDL.ClickHouse
	if isKeyExprPrefix(ch.PrimaryKeyExprs, ch.OrderByExprs) {
		return nil, nil
	}
	return []rule.Finding{{
		Level:      r.level,
		Message:    fmt.Sprintf("PRIMARY KEY on table %q must be a prefix of ORDER BY", chTableName(statement)),
		Suggestion: "align PRIMARY KEY expressions with the leading expressions of ORDER BY",
		Metadata:   map[string]any{"table": chTableName(statement)},
	}}, nil
}

func isKeyExprPrefix(pk, orderBy []string) bool {
	if len(pk) > len(orderBy) {
		return false
	}
	for i := range pk {
		if normalizeKeyExpr(pk[i]) != normalizeKeyExpr(orderBy[i]) {
			return false
		}
	}
	return true
}

func normalizeKeyExpr(expr string) string {
	return strings.ReplaceAll(strings.TrimSpace(expr), " ", "")
}

// 7. ddl.ch.table.partition_by.nullable.forbid
type chTablePartitionByNullableForbidRule struct {
	forbid bool
	level  rule.Level
}

func newCHTablePartitionByNullableForbidRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	forbid, err := boolParam(ruleIDCHTablePartitionByNullableForbid, cfg, "forbid", true)
	if err != nil {
		return nil, err
	}
	return chTablePartitionByNullableForbidRule{forbid: forbid, level: configuredLevel(cfg, rule.LevelBlocker)}, nil
}

func (r chTablePartitionByNullableForbidRule) ID() string {
	return ruleIDCHTablePartitionByNullableForbid
}

func (r chTablePartitionByNullableForbidRule) AppliesTo(statement spec.Statement) bool {
	if !r.forbid || !appliesToCHDDL(statement, spec.DDLOperationCreateTable) {
		return false
	}
	ch := statement.DDL.ClickHouse
	return ch.HasPartitionBy && len(ch.Columns) > 0 && len(ch.PartitionByColumns) > 0
}

func (r chTablePartitionByNullableForbidRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	ch := statement.DDL.ClickHouse
	cols := chColumnMap(ch)
	var findings []rule.Finding
	for _, name := range ch.PartitionByColumns {
		col, ok := cols[name]
		if !ok || !col.IsNullable {
			continue
		}
		findings = append(findings, rule.Finding{
			Level:      r.level,
			Message:    fmt.Sprintf("PARTITION BY column %q on table %q must not be Nullable", col.Name, chTableName(statement)),
			Suggestion: "use a non-Nullable column in PARTITION BY",
			Metadata:   map[string]any{"table": chTableName(statement), "column": col.Name},
		})
	}
	return findings, nil
}

// 8. ddl.ch.table.partition_by.high_cardinality.warn
type chTablePartitionByHighCardinalityWarnRule struct {
	level rule.Level
}

func newCHTablePartitionByHighCardinalityWarnRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	return chTablePartitionByHighCardinalityWarnRule{level: configuredLevel(cfg, rule.LevelWarning)}, nil
}

func (r chTablePartitionByHighCardinalityWarnRule) ID() string {
	return ruleIDCHTablePartitionByHighCardinalityWarn
}

func (r chTablePartitionByHighCardinalityWarnRule) AppliesTo(statement spec.Statement) bool {
	return appliesToCHDDL(statement, spec.DDLOperationCreateTable) &&
		isCHMergeTreeFamily(statement.DDL.ClickHouse.EngineFamily) &&
		statement.DDL.ClickHouse.HasPartitionBy
}

func (r chTablePartitionByHighCardinalityWarnRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	ch := statement.DDL.ClickHouse
	// If PARTITION BY uses a time-bucketing function (toYYYYMM, toDate, toStartOf*, etc.), it is intentionally bucketed.
	if ch.PartitionByHasFunc {
		return nil, nil
	}
	cols := chColumnMap(ch)
	for _, name := range ch.PartitionByColumns {
		lowerName := strings.ToLower(name)
		col, hasCol := cols[name]
		baseLower := strings.ToLower(col.BaseType)

		isHighCardType := hasCol && (baseLower == "datetime" || baseLower == "datetime64" ||
			baseLower == "uuid" || baseLower == "string" ||
			baseLower == "int64" || baseLower == "uint64" ||
			baseLower == "int128" || baseLower == "uint128" ||
			baseLower == "float32" || baseLower == "float64")
		isHighCardName := lowerName == "id" || strings.HasSuffix(lowerName, "_id") ||
			strings.Contains(lowerName, "uuid") || strings.Contains(lowerName, "trace") ||
			strings.Contains(lowerName, "timestamp")

		if isHighCardType || isHighCardName {
			return []rule.Finding{{
				Level:      r.level,
				Message:    fmt.Sprintf("PARTITION BY %q on table %q uses an unbucketed high-cardinality column and risks 'Too many parts'", ch.PartitionByExpr, chTableName(statement)),
				Suggestion: "bucket partitions coarsely (for example PARTITION BY toYYYYMM(created_at)) to keep active partition count low",
				Metadata: map[string]any{
					"table":        chTableName(statement),
					"partition_by": ch.PartitionByExpr,
					"column":       name,
				},
			}}, nil
		}
	}
	return nil, nil
}

// 9. ddl.ch.table.replicated.cluster.warn
type chTableReplicatedClusterWarnRule struct {
	level rule.Level
}

func newCHTableReplicatedClusterWarnRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	return chTableReplicatedClusterWarnRule{level: configuredLevel(cfg, rule.LevelWarning)}, nil
}

func (r chTableReplicatedClusterWarnRule) ID() string { return ruleIDCHTableReplicatedClusterWarn }

func (r chTableReplicatedClusterWarnRule) AppliesTo(statement spec.Statement) bool {
	return appliesToCHDDL(statement, spec.DDLOperationCreateTable) &&
		statement.DDL.ClickHouse.EngineFamily == "replicated_mergetree"
}

func (r chTableReplicatedClusterWarnRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	ch := statement.DDL.ClickHouse
	if strings.TrimSpace(ch.OnCluster) != "" {
		return nil, nil
	}
	// If live metadata proves the target database uses Replicated database engine, ON CLUSTER is unnecessary.
	if chTargetDatabaseIsReplicated(statement) {
		return nil, nil
	}
	return []rule.Finding{{
		Level:      r.level,
		Message:    fmt.Sprintf("Replicated MergeTree table %q omits ON CLUSTER", chTableName(statement)),
		Suggestion: "add ON CLUSTER <cluster_name> or manage the table inside a Replicated database engine",
		Metadata:   map[string]any{"table": chTableName(statement), "engine": ch.EngineName},
	}}, nil
}

func chTargetDatabaseIsReplicated(statement spec.Statement) bool {
	if statement.Metadata == nil || statement.Metadata.Instance == nil || statement.Metadata.Instance.ClickHouse == nil {
		return false
	}
	inst := statement.Metadata.Instance.ClickHouse
	if !inst.DatabasesKnown {
		return false
	}
	db := statement.Metadata.Schema
	if statement.DDL != nil && statement.DDL.Table != nil && statement.DDL.Table.Schema != "" {
		db = statement.DDL.Table.Schema
	}
	if db == "" {
		return false
	}
	return strings.EqualFold(inst.Databases[db], "Replicated")
}

// 10. ddl.ch.distributed.sharding_key.require
type chDistributedShardingKeyRequireRule struct {
	required bool
	level    rule.Level
}

func newCHDistributedShardingKeyRequireRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	required, err := boolParam(ruleIDCHDistributedShardingKeyRequire, cfg, "required", true)
	if err != nil {
		return nil, err
	}
	return chDistributedShardingKeyRequireRule{required: required, level: configuredLevel(cfg, rule.LevelWarning)}, nil
}

func (r chDistributedShardingKeyRequireRule) ID() string {
	return ruleIDCHDistributedShardingKeyRequire
}

func (r chDistributedShardingKeyRequireRule) AppliesTo(statement spec.Statement) bool {
	return r.required &&
		appliesToCHDDL(statement, spec.DDLOperationCreateTable) &&
		statement.DDL.ClickHouse.EngineFamily == "distributed" &&
		statement.DDL.ClickHouse.Distributed != nil
}

func (r chDistributedShardingKeyRequireRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	dist := statement.DDL.ClickHouse.Distributed
	if dist.HasShardingKey {
		return nil, nil
	}
	return []rule.Finding{{
		Level:      r.level,
		Message:    fmt.Sprintf("Distributed table %q does not specify a sharding_key", chTableName(statement)),
		Suggestion: "provide a deterministic sharding_key (e.g., cityHash64(tenant_id) or rand()) as the 4th Distributed() argument if inserts target this table",
		Metadata: map[string]any{
			"table":        chTableName(statement),
			"cluster":      dist.Cluster,
			"remote_table": dist.RemoteTable,
		},
	}}, nil
}
