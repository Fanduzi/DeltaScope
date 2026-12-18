package dml

import (
	"context"
	"fmt"
	"strings"

	"github.com/Fanduzi/DeltaScope/internal/domain/policy"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

const (
	ruleIDCHDeleteWhereRequire              = "dml.ch.delete.where.require"
	ruleIDCHInsertColumnsRequire            = "dml.ch.insert.columns.require"
	ruleIDCHSelectStarWarn                  = "dml.ch.select.star.warn"
	ruleIDCHSelectFinalWarn                 = "dml.ch.select.final.warn"
	ruleIDCHSelectExternalTableFunctionWarn = "dml.ch.select.external_table_function.warn"
)

// 44. dml.ch.delete.where.require
type chDeleteWhereRequireRule struct {
	required bool
	level    rule.Level
}

func newCHDeleteWhereRequireRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	required, err := boolParam(ruleIDCHDeleteWhereRequire, cfg, "required", true)
	if err != nil {
		return nil, err
	}
	return chDeleteWhereRequireRule{required: required, level: configuredLevel(cfg, rule.LevelBlocker)}, nil
}

func (r chDeleteWhereRequireRule) ID() string { return ruleIDCHDeleteWhereRequire }

func (r chDeleteWhereRequireRule) AppliesTo(statement spec.Statement) bool {
	return r.required &&
		statement.Dialect == spec.DialectClickHouse &&
		statement.Kind == spec.KindDML &&
		statement.DML != nil &&
		statement.DML.Operation == spec.DMLOperationDelete
}

func (r chDeleteWhereRequireRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	alwaysTrue := statement.DML.ClickHouse != nil && statement.DML.ClickHouse.WhereAlwaysTrue
	if statement.DML.HasWhere && !alwaysTrue {
		return nil, nil
	}
	msg := "ClickHouse DELETE statement must include a selective WHERE clause"
	if alwaysTrue {
		msg = "ClickHouse DELETE statement uses a tautological WHERE clause (full-table delete)"
	}
	return []rule.Finding{{
		Level:      r.level,
		Message:    msg,
		Suggestion: "add a selective WHERE predicate or use partition drops/TRUNCATE with explicit approval",
	}}, nil
}

// 45. dml.ch.insert.columns.require
type chInsertColumnsRequireRule struct {
	required bool
	level    rule.Level
}

func newCHInsertColumnsRequireRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	required, err := boolParam(ruleIDCHInsertColumnsRequire, cfg, "required", true)
	if err != nil {
		return nil, err
	}
	return chInsertColumnsRequireRule{required: required, level: configuredLevel(cfg, rule.LevelWarning)}, nil
}

func (r chInsertColumnsRequireRule) ID() string { return ruleIDCHInsertColumnsRequire }

func (r chInsertColumnsRequireRule) AppliesTo(statement spec.Statement) bool {
	return r.required &&
		statement.Dialect == spec.DialectClickHouse &&
		statement.Kind == spec.KindDML &&
		statement.DML != nil &&
		statement.DML.Operation == spec.DMLOperationInsert &&
		statement.DML.ClickHouse != nil
}

func (r chInsertColumnsRequireRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) || statement.DML.ClickHouse.HasColumnList {
		return nil, nil
	}
	return []rule.Finding{{
		Level:      r.level,
		Message:    "ClickHouse INSERT statement omits an explicit target column list",
		Suggestion: "list target columns explicitly: INSERT INTO tbl (col1, col2) ...",
	}}, nil
}

// 46. dml.ch.select.star.warn
type chSelectStarWarnRule struct {
	level rule.Level
}

func newCHSelectStarWarnRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	return chSelectStarWarnRule{level: configuredLevel(cfg, rule.LevelWarning)}, nil
}

func (r chSelectStarWarnRule) ID() string { return ruleIDCHSelectStarWarn }

func (r chSelectStarWarnRule) AppliesTo(statement spec.Statement) bool {
	if statement.Dialect != spec.DialectClickHouse || statement.Kind != spec.KindDML || statement.DML == nil {
		return false
	}
	return (statement.DML.Operation == spec.DMLOperationSelect && statement.DML.ClickHouseSelect != nil) ||
		(statement.DML.Operation == spec.DMLOperationInsert && statement.DML.ClickHouse != nil)
}

func (r chSelectStarWarnRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	hasStar := (statement.DML.ClickHouseSelect != nil && statement.DML.ClickHouseSelect.HasSelectStar) ||
		(statement.DML.ClickHouse != nil && statement.DML.ClickHouse.SelectHasStar)
	if !hasStar {
		return nil, nil
	}
	return []rule.Finding{{
		Level:      r.level,
		Message:    "ClickHouse query uses SELECT *, scanning all columns on columnar storage",
		Suggestion: "select only the specific columns needed to minimize disk I/O and memory usage",
	}}, nil
}

// 47. dml.ch.select.final.warn
type chSelectFinalWarnRule struct {
	level rule.Level
}

func newCHSelectFinalWarnRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	return chSelectFinalWarnRule{level: configuredLevel(cfg, rule.LevelWarning)}, nil
}

func (r chSelectFinalWarnRule) ID() string { return ruleIDCHSelectFinalWarn }

func (r chSelectFinalWarnRule) AppliesTo(statement spec.Statement) bool {
	if statement.Dialect != spec.DialectClickHouse || statement.Kind != spec.KindDML || statement.DML == nil {
		return false
	}
	return (statement.DML.Operation == spec.DMLOperationSelect && statement.DML.ClickHouseSelect != nil) ||
		(statement.DML.Operation == spec.DMLOperationInsert && statement.DML.ClickHouse != nil)
}

func (r chSelectFinalWarnRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	hasFinal := (statement.DML.ClickHouseSelect != nil && statement.DML.ClickHouseSelect.HasFinal) ||
		(statement.DML.ClickHouse != nil && statement.DML.ClickHouse.SelectHasFinal)
	if !hasFinal {
		return nil, nil
	}
	return []rule.Finding{{
		Level:      r.level,
		Message:    "ClickHouse query uses FINAL, forcing query-time part merging and deduplication",
		Suggestion: "avoid FINAL on hot paths or restrict the scan heavily with primary-key and partition filters",
	}}, nil
}

// 48. dml.ch.select.external_table_function.warn
type chSelectExternalTableFunctionWarnRule struct {
	level rule.Level
}

func newCHSelectExternalTableFunctionWarnRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	return chSelectExternalTableFunctionWarnRule{level: configuredLevel(cfg, rule.LevelWarning)}, nil
}

func (r chSelectExternalTableFunctionWarnRule) ID() string {
	return ruleIDCHSelectExternalTableFunctionWarn
}

func (r chSelectExternalTableFunctionWarnRule) AppliesTo(statement spec.Statement) bool {
	return statement.Dialect == spec.DialectClickHouse &&
		statement.Kind == spec.KindDML &&
		statement.DML != nil &&
		statement.DML.Operation == spec.DMLOperationSelect &&
		statement.DML.ClickHouseSelect != nil &&
		len(statement.DML.ClickHouseSelect.ExternalTableFunctions) > 0
}

func (r chSelectExternalTableFunctionWarnRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	fns := statement.DML.ClickHouseSelect.ExternalTableFunctions
	return []rule.Finding{{
		Level:      r.level,
		Message:    fmt.Sprintf("ClickHouse query invokes external table function(s): %s", strings.Join(fns, ", ")),
		Suggestion: "review external network, file, and credential access before running external table functions in production",
		Metadata:   map[string]any{"table_functions": fns},
	}}, nil
}
