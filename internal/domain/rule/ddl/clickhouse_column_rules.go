package ddl

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/Fanduzi/DeltaScope/internal/domain/policy"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

const (
	ruleIDCHColumnNullableLowCardInvalid = "ddl.ch.column.nullable_low_cardinality.invalid"
	ruleIDCHColumnNullableWarn           = "ddl.ch.column.nullable.warn"
	ruleIDCHColumnLowCardinalityTypeWarn = "ddl.ch.column.low_cardinality.type.warn"
	ruleIDCHColumnCodecNoneWarn          = "ddl.ch.column.codec.none.warn"
	ruleIDCHColumnCodecRecommendNotice   = "ddl.ch.column.codec.recommend.notice"
	ruleIDCHColumnFloatWarn              = "ddl.ch.column.float.warn"
	ruleIDCHTableCommentRequire          = "ddl.ch.table.comment.require"
	ruleIDCHColumnCommentRequire         = "ddl.ch.column.comment.require"
	ruleIDCHTableNamePatternRequire      = "ddl.ch.table.name.pattern.require"
	ruleIDCHColumnNamePatternRequire     = "ddl.ch.column.name.pattern.require"
)

func chAuthoredColumns(statement spec.Statement) []spec.ClickHouseColumn {
	if statement.DDL == nil || statement.DDL.ClickHouse == nil {
		return nil
	}
	ch := statement.DDL.ClickHouse
	if statement.DDL.Operation == spec.DDLOperationCreateTable {
		return ch.Columns
	}
	if statement.DDL.Operation == spec.DDLOperationAlterTable {
		var cols []spec.ClickHouseColumn
		for _, act := range ch.AlterActions {
			if (act.Kind == spec.CHAlterAddColumn || act.Kind == spec.CHAlterModifyColumn) && act.Column != nil {
				cols = append(cols, *act.Column)
			}
		}
		return cols
	}
	return nil
}

// 11. ddl.ch.column.nullable_low_cardinality.invalid
type chColumnNullableLowCardInvalidRule struct {
	level rule.Level
}

func newCHColumnNullableLowCardInvalidRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	return chColumnNullableLowCardInvalidRule{level: configuredLevel(cfg, rule.LevelBlocker)}, nil
}

func (r chColumnNullableLowCardInvalidRule) ID() string { return ruleIDCHColumnNullableLowCardInvalid }

func (r chColumnNullableLowCardInvalidRule) AppliesTo(statement spec.Statement) bool {
	return appliesToCHDDL(statement, spec.DDLOperationCreateTable, spec.DDLOperationAlterTable) &&
		len(chAuthoredColumns(statement)) > 0
}

func (r chColumnNullableLowCardInvalidRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	var findings []rule.Finding
	for _, col := range chAuthoredColumns(statement) {
		if !col.InvalidNullableLowCardOrder {
			continue
		}
		findings = append(findings, rule.Finding{
			Level:      r.level,
			Message:    fmt.Sprintf("column %q nests LowCardinality inside Nullable (%s), which ClickHouse rejects", col.Name, col.RawType),
			Suggestion: "invert the wrapper order to LowCardinality(Nullable(T))",
			Metadata:   map[string]any{"table": chTableName(statement), "column": col.Name, "type": col.RawType},
		})
	}
	return findings, nil
}

// 12. ddl.ch.column.nullable.warn
type chColumnNullableWarnRule struct {
	level rule.Level
}

func newCHColumnNullableWarnRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	return chColumnNullableWarnRule{level: configuredLevel(cfg, rule.LevelWarning)}, nil
}

func (r chColumnNullableWarnRule) ID() string { return ruleIDCHColumnNullableWarn }

func (r chColumnNullableWarnRule) AppliesTo(statement spec.Statement) bool {
	if !appliesToCHDDL(statement, spec.DDLOperationCreateTable, spec.DDLOperationAlterTable) {
		return false
	}
	if statement.DDL.Operation == spec.DDLOperationCreateTable && !isCHMergeTreeFamily(statement.DDL.ClickHouse.EngineFamily) {
		return false
	}
	return len(chAuthoredColumns(statement)) > 0
}

func (r chColumnNullableWarnRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	var findings []rule.Finding
	for _, col := range chAuthoredColumns(statement) {
		if !col.IsNullable {
			continue
		}
		findings = append(findings, rule.Finding{
			Level:      r.level,
			Message:    fmt.Sprintf("column %q uses Nullable(%s), which adds a null-mask file and slows MergeTree scans", col.Name, col.BaseType),
			Suggestion: "prefer a non-Nullable type with an explicit sentinel default unless NULL semantics are required",
			Metadata:   map[string]any{"table": chTableName(statement), "column": col.Name, "type": col.RawType},
		})
	}
	return findings, nil
}

// 13. ddl.ch.column.low_cardinality.type.warn
type chColumnLowCardinalityTypeWarnRule struct {
	level rule.Level
}

func newCHColumnLowCardinalityTypeWarnRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	return chColumnLowCardinalityTypeWarnRule{level: configuredLevel(cfg, rule.LevelWarning)}, nil
}

func (r chColumnLowCardinalityTypeWarnRule) ID() string { return ruleIDCHColumnLowCardinalityTypeWarn }

func (r chColumnLowCardinalityTypeWarnRule) AppliesTo(statement spec.Statement) bool {
	return appliesToCHDDL(statement, spec.DDLOperationCreateTable, spec.DDLOperationAlterTable) &&
		len(chAuthoredColumns(statement)) > 0
}

func (r chColumnLowCardinalityTypeWarnRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	var findings []rule.Finding
	for _, col := range chAuthoredColumns(statement) {
		if !col.IsLowCardinality {
			continue
		}
		inner := strings.ToLower(col.LowCardinalityInnerBaseType)
		if inner == "" {
			inner = strings.ToLower(col.BaseType)
		}
		switch inner {
		case "float32", "float64", "decimal", "decimal32", "decimal64", "decimal128", "decimal256",
			"uuid", "datetime64", "int64", "uint64", "int128", "uint128", "int256", "uint256":
			findings = append(findings, rule.Finding{
				Level:      r.level,
				Message:    fmt.Sprintf("column %q wraps high-cardinality or wide numeric type %q in LowCardinality", col.Name, col.BaseType),
				Suggestion: "reserve LowCardinality for low-cardinality String/FixedString/Enum-like columns (< ~10k distinct values per part)",
				Metadata:   map[string]any{"table": chTableName(statement), "column": col.Name, "type": col.RawType},
			})
		}
	}
	return findings, nil
}

// 14. ddl.ch.column.codec.none.warn
type chColumnCodecNoneWarnRule struct {
	level rule.Level
}

func newCHColumnCodecNoneWarnRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	return chColumnCodecNoneWarnRule{level: configuredLevel(cfg, rule.LevelWarning)}, nil
}

func (r chColumnCodecNoneWarnRule) ID() string { return ruleIDCHColumnCodecNoneWarn }

func (r chColumnCodecNoneWarnRule) AppliesTo(statement spec.Statement) bool {
	return appliesToCHDDL(statement, spec.DDLOperationCreateTable, spec.DDLOperationAlterTable) &&
		len(chAuthoredColumns(statement)) > 0
}

func (r chColumnCodecNoneWarnRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	var findings []rule.Finding
	for _, col := range chAuthoredColumns(statement) {
		if !col.CodecIsNone {
			continue
		}
		findings = append(findings, rule.Finding{
			Level:      r.level,
			Message:    fmt.Sprintf("column %q disables compression via CODEC(NONE)", col.Name),
			Suggestion: "use ZSTD, LZ4, or a delta/gorilla/T64 codec instead of CODEC(NONE) unless storing already-compressed binary payloads",
			Metadata:   map[string]any{"table": chTableName(statement), "column": col.Name, "codec": col.CodecExpr},
		})
	}
	return findings, nil
}

// 15. ddl.ch.column.codec.recommend.notice
type chColumnCodecRecommendNoticeRule struct {
	level rule.Level
}

func newCHColumnCodecRecommendNoticeRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	return chColumnCodecRecommendNoticeRule{level: configuredLevel(cfg, rule.LevelNotice)}, nil
}

func (r chColumnCodecRecommendNoticeRule) ID() string { return ruleIDCHColumnCodecRecommendNotice }

func (r chColumnCodecRecommendNoticeRule) AppliesTo(statement spec.Statement) bool {
	return appliesToCHDDL(statement, spec.DDLOperationCreateTable) &&
		isCHMergeTreeFamily(statement.DDL.ClickHouse.EngineFamily) &&
		len(statement.DDL.ClickHouse.Columns) > 0
}

func (r chColumnCodecRecommendNoticeRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	var findings []rule.Finding
	for _, col := range statement.DDL.ClickHouse.Columns {
		if col.HasCodec || col.IsLowCardinality {
			continue
		}
		switch strings.ToLower(col.BaseType) {
		case "datetime", "datetime64", "uint64", "int64", "string":
			findings = append(findings, rule.Finding{
				Level:      r.level,
				Message:    fmt.Sprintf("column %q (%s) omits an explicit CODEC clause", col.Name, col.BaseType),
				Suggestion: "consider CODEC(Delta, ZSTD) or CODEC(DoubleDelta, ZSTD) for monotonic timestamps/IDs, or CODEC(ZSTD(1)) for large String columns",
				Metadata:   map[string]any{"table": chTableName(statement), "column": col.Name, "type": col.RawType},
			})
		}
	}
	return findings, nil
}

// 16. ddl.ch.column.float.warn
type chColumnFloatWarnRule struct {
	level rule.Level
}

func newCHColumnFloatWarnRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	return chColumnFloatWarnRule{level: configuredLevel(cfg, rule.LevelWarning)}, nil
}

func (r chColumnFloatWarnRule) ID() string { return ruleIDCHColumnFloatWarn }

func (r chColumnFloatWarnRule) AppliesTo(statement spec.Statement) bool {
	return appliesToCHDDL(statement, spec.DDLOperationCreateTable, spec.DDLOperationAlterTable) &&
		len(chAuthoredColumns(statement)) > 0
}

func (r chColumnFloatWarnRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	var findings []rule.Finding
	for _, col := range chAuthoredColumns(statement) {
		base := strings.ToLower(col.BaseType)
		if base != "float32" && base != "float64" {
			continue
		}
		findings = append(findings, rule.Finding{
			Level:      r.level,
			Message:    fmt.Sprintf("column %q uses floating-point type %s", col.Name, col.BaseType),
			Suggestion: "use Decimal(P, S) if exact numeric precision is required",
			Metadata:   map[string]any{"table": chTableName(statement), "column": col.Name, "type": col.RawType},
		})
	}
	return findings, nil
}

// 17. ddl.ch.table.comment.require
type chTableCommentRequireRule struct {
	required bool
	level    rule.Level
}

func newCHTableCommentRequireRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	required, err := boolParam(ruleIDCHTableCommentRequire, cfg, "required", true)
	if err != nil {
		return nil, err
	}
	return chTableCommentRequireRule{required: required, level: configuredLevel(cfg, rule.LevelWarning)}, nil
}

func (r chTableCommentRequireRule) ID() string { return ruleIDCHTableCommentRequire }

func (r chTableCommentRequireRule) AppliesTo(statement spec.Statement) bool {
	return r.required &&
		appliesToCHDDL(statement, spec.DDLOperationCreateTable) &&
		!statement.DDL.ClickHouse.HasTemporary
}

func (r chTableCommentRequireRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	if strings.TrimSpace(statement.DDL.ClickHouse.TableComment) != "" {
		return nil, nil
	}
	return []rule.Finding{{
		Level:      r.level,
		Message:    fmt.Sprintf("ClickHouse table %q must include a COMMENT clause", chTableName(statement)),
		Suggestion: "add COMMENT '...' describing the table ownership and retention purpose",
		Metadata:   map[string]any{"table": chTableName(statement)},
	}}, nil
}

// 18. ddl.ch.column.comment.require
type chColumnCommentRequireRule struct {
	required bool
	level    rule.Level
}

func newCHColumnCommentRequireRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	required, err := boolParam(ruleIDCHColumnCommentRequire, cfg, "required", true)
	if err != nil {
		return nil, err
	}
	return chColumnCommentRequireRule{required: required, level: configuredLevel(cfg, rule.LevelWarning)}, nil
}

func (r chColumnCommentRequireRule) ID() string { return ruleIDCHColumnCommentRequire }

func (r chColumnCommentRequireRule) AppliesTo(statement spec.Statement) bool {
	if !r.required || !appliesToCHDDL(statement, spec.DDLOperationCreateTable, spec.DDLOperationAlterTable) {
		return false
	}
	if statement.DDL.Operation == spec.DDLOperationCreateTable {
		return !statement.DDL.ClickHouse.HasTemporary && len(statement.DDL.ClickHouse.Columns) > 0
	}
	for _, act := range statement.DDL.ClickHouse.AlterActions {
		if act.Kind == spec.CHAlterAddColumn && act.Column != nil {
			return true
		}
	}
	return false
}

func (r chColumnCommentRequireRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	var cols []spec.ClickHouseColumn
	if statement.DDL.Operation == spec.DDLOperationCreateTable {
		cols = statement.DDL.ClickHouse.Columns
	} else {
		for _, act := range statement.DDL.ClickHouse.AlterActions {
			if act.Kind == spec.CHAlterAddColumn && act.Column != nil {
				cols = append(cols, *act.Column)
			}
		}
	}
	var findings []rule.Finding
	for _, col := range cols {
		if strings.TrimSpace(col.Comment) != "" {
			continue
		}
		findings = append(findings, rule.Finding{
			Level:      r.level,
			Message:    fmt.Sprintf("column %q on table %q must include a COMMENT clause", col.Name, chTableName(statement)),
			Suggestion: "add COMMENT '...' describing the column meaning",
			Metadata:   map[string]any{"table": chTableName(statement), "column": col.Name},
		})
	}
	return findings, nil
}

// 19. ddl.ch.table.name.pattern.require
type chTableNamePatternRequireRule struct {
	pattern string
	re      *regexp.Regexp
	level   rule.Level
}

func newCHTableNamePatternRequireRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	pattern, err := stringParam(ruleIDCHTableNamePatternRequire, cfg, "pattern", "^[a-z][a-z0-9_]*$")
	if err != nil {
		return nil, err
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, fmt.Errorf("rule %s param \"pattern\" invalid regex: %w", ruleIDCHTableNamePatternRequire, err)
	}
	return chTableNamePatternRequireRule{pattern: pattern, re: re, level: configuredLevel(cfg, rule.LevelWarning)}, nil
}

func (r chTableNamePatternRequireRule) ID() string { return ruleIDCHTableNamePatternRequire }

func (r chTableNamePatternRequireRule) AppliesTo(statement spec.Statement) bool {
	return appliesToCHDDL(statement, spec.DDLOperationCreateTable, spec.DDLOperationCreateMaterializedView, spec.DDLOperationCreateView) &&
		chTableName(statement) != ""
}

func (r chTableNamePatternRequireRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	name := chTableName(statement)
	if r.re.MatchString(name) {
		return nil, nil
	}
	return []rule.Finding{{
		Level:      r.level,
		Message:    fmt.Sprintf("ClickHouse relation name %q does not match required pattern %q", name, r.pattern),
		Suggestion: "rename the table or view using lowercase snake_case matching the configured pattern",
		Metadata:   map[string]any{"table": name, "pattern": r.pattern},
	}}, nil
}

// 20. ddl.ch.column.name.pattern.require
type chColumnNamePatternRequireRule struct {
	pattern string
	re      *regexp.Regexp
	level   rule.Level
}

func newCHColumnNamePatternRequireRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	pattern, err := stringParam(ruleIDCHColumnNamePatternRequire, cfg, "pattern", "^[a-z][a-z0-9_]*$")
	if err != nil {
		return nil, err
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, fmt.Errorf("rule %s param \"pattern\" invalid regex: %w", ruleIDCHColumnNamePatternRequire, err)
	}
	return chColumnNamePatternRequireRule{pattern: pattern, re: re, level: configuredLevel(cfg, rule.LevelWarning)}, nil
}

func (r chColumnNamePatternRequireRule) ID() string { return ruleIDCHColumnNamePatternRequire }

func (r chColumnNamePatternRequireRule) AppliesTo(statement spec.Statement) bool {
	return appliesToCHDDL(statement, spec.DDLOperationCreateTable, spec.DDLOperationAlterTable) &&
		len(chAuthoredColumns(statement)) > 0
}

func (r chColumnNamePatternRequireRule) Evaluate(_ context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	var findings []rule.Finding
	for _, col := range chAuthoredColumns(statement) {
		if col.Name == "" || r.re.MatchString(col.Name) {
			continue
		}
		findings = append(findings, rule.Finding{
			Level:      r.level,
			Message:    fmt.Sprintf("column name %q on table %q does not match required pattern %q", col.Name, chTableName(statement), r.pattern),
			Suggestion: "rename the column to match the configured snake_case naming pattern",
			Metadata:   map[string]any{"table": chTableName(statement), "column": col.Name, "pattern": r.pattern},
		})
	}
	return findings, nil
}
