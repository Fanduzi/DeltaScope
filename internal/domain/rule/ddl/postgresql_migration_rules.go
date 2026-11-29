// Package ddl defines Tier-1 DDL rules.
package ddl

import (
	"context"
	"fmt"

	"github.com/Fanduzi/DeltaScope/internal/domain/policy"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

// ---------------------------------------------------------------------------
// Rule 1: ddl.pg.create_index.concurrently.require
// ---------------------------------------------------------------------------

type createIndexConcurrentlyRequiredRule struct {
	level rule.Level
}

func newCreateIndexConcurrentlyRequiredRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	return createIndexConcurrentlyRequiredRule{
		level: configuredLevel(cfg, rule.LevelWarning),
	}, nil
}

func (r createIndexConcurrentlyRequiredRule) ID() string {
	return ruleIDPGCreateIndexConcurrentlyRequire
}

func (r createIndexConcurrentlyRequiredRule) AppliesTo(statement spec.Statement) bool {
	return statement.Dialect == spec.DialectPostgreSQL &&
		statement.Kind == spec.KindDDL &&
		statement.DDL != nil &&
		statement.DDL.Operation == spec.DDLOperationCreateIndex
}

func (r createIndexConcurrentlyRequiredRule) Evaluate(ctx context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	if statement.DDL.Options["concurrently"] == "true" {
		return nil, nil
	}

	var idx spec.Index
	indexName := ""
	if len(statement.DDL.Indexes) > 0 {
		idx = statement.DDL.Indexes[0]
		indexName = idx.Name
	}
	tableName := ""
	if statement.DDL.Table != nil {
		tableName = statement.DDL.Table.Name
	}

	message := "CREATE INDEX without CONCURRENTLY can block writes on PostgreSQL"
	if indexName != "" {
		message = fmt.Sprintf("CREATE INDEX %q without CONCURRENTLY can block writes on PostgreSQL", indexName)
	}

	return []rule.Finding{{
		Level:   r.level,
		Message: message,
		Explanation: &rule.FindingExplanation{
			Why:        "PostgreSQL builds a non-concurrent index while holding stronger locks than most online migration workflows can tolerate.",
			Risk:       "Application writes to the indexed table can block during the entire index build window.",
			Suggestion: "On an ordinary table, consider CREATE INDEX CONCURRENTLY outside a transaction block. PostgreSQL 17 does not support concurrent builds directly on partitioned tables; plan the build per partition.",
		},
		Metadata: map[string]any{
			"operation":             "create_index",
			"index":                 indexName,
			"table":                 tableName,
			"concurrently":          false,
			"index_kind":            string(idx.Kind),
			"access_method":         idx.AccessMethod,
			"column_count":          len(idx.Columns),
			"included_column_count": len(idx.IncludedColumns),
			"has_predicate":         idx.HasPredicate,
			"has_expression_keys":   idx.HasExpressionKeys,
			"expression_count":      idx.ExpressionCount,
		},
	}}, nil
}

// ---------------------------------------------------------------------------
// Rule 2: ddl.pg.alter.add_column.non_null_default.rewrite.warn
// ---------------------------------------------------------------------------

type addColumnNonNullDefaultRewriteWarnRule struct {
	level rule.Level
}

func newAddColumnNonNullDefaultRewriteWarnRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	return addColumnNonNullDefaultRewriteWarnRule{
		level: configuredLevel(cfg, rule.LevelWarning),
	}, nil
}

func (r addColumnNonNullDefaultRewriteWarnRule) ID() string {
	return ruleIDPGAlterAddColumnNonNullDefaultRewriteWarn
}

func (r addColumnNonNullDefaultRewriteWarnRule) AppliesTo(statement spec.Statement) bool {
	return statement.Dialect == spec.DialectPostgreSQL &&
		appliesToAlterActions(statement, "add_column")
}

func (r addColumnNonNullDefaultRewriteWarnRule) Evaluate(ctx context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}

	findings := make([]rule.Finding, 0)
	for i, alter := range statement.DDL.Alter {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if alter.Action != "add_column" || pgAddColumnNoop(statement, i) {
			continue
		}
		col, ok := alterColumnDefinition(alter)
		if !ok || !col.NotNull || !col.HasDefault {
			continue
		}
		findings = append(findings, rule.Finding{
			Level:   r.level,
			Message: fmt.Sprintf("Adding NOT NULL column %q with a default may trigger a table rewrite on PostgreSQL", alter.Name),
			Explanation: &rule.FindingExplanation{
				Why:        "On PostgreSQL 17, a plain column with a constant default can be added without rewriting existing rows. A volatile default must be evaluated for each row.",
				Risk:       "ADD COLUMN still needs a table lock. If it rewrites a large table, reads and writes can be blocked for the duration.",
				Suggestion: "Check the default and target before planning a backfill. If a rewrite would block traffic for too long, consider adding a nullable column and migrating existing rows in batches.",
			},
			Metadata: map[string]any{
				"action":       "add_column",
				"column":       alter.Name,
				"table":        statement.DDL.Table.Name,
				"not_null":     col.NotNull,
				"has_default":  col.HasDefault,
				"default_kind": col.DefaultKind,
			},
		})
	}
	return findings, nil
}

// ---------------------------------------------------------------------------
// Rule 3: ddl.pg.alter.add_check.not_valid.require
// ---------------------------------------------------------------------------

type addCheckNotValidRequiredRule struct {
	level rule.Level
}

func newAddCheckNotValidRequiredRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	return addCheckNotValidRequiredRule{
		level: configuredLevel(cfg, rule.LevelWarning),
	}, nil
}

func (r addCheckNotValidRequiredRule) ID() string {
	return ruleIDPGAlterAddCheckNotValidRequire
}

func (r addCheckNotValidRequiredRule) AppliesTo(statement spec.Statement) bool {
	return statement.Dialect == spec.DialectPostgreSQL &&
		appliesToAlterActions(statement, "add_constraint")
}

func (r addCheckNotValidRequiredRule) Evaluate(ctx context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}

	findings := make([]rule.Finding, 0)
	for _, alter := range matchingAlterActions(statement, "add_constraint") {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if alter.Options["constraint_type"] != "check" {
			continue
		}
		if alter.Options["not_valid"] == "true" {
			continue
		}
		findings = append(findings, rule.Finding{
			Level:   r.level,
			Message: fmt.Sprintf("CHECK constraint %q without NOT VALID validates all existing rows immediately on PostgreSQL", alter.Name),
			Explanation: &rule.FindingExplanation{
				Why:        "PostgreSQL validates a CHECK constraint against all existing rows at ADD CONSTRAINT time when NOT VALID is absent.",
				Risk:       "On large tables the validation scan can hold an ACCESS EXCLUSIVE lock, blocking reads and writes until it completes.",
				Suggestion: "Use a two-step approach: 1) ADD CONSTRAINT ... NOT VALID to register the constraint without scanning existing rows. 2) VALIDATE CONSTRAINT in a separate step — it holds only a SHARE UPDATE EXCLUSIVE lock.",
			},
			Metadata: map[string]any{
				"action":          "add_constraint",
				"constraint":      alter.Name,
				"constraint_type": "check",
				"not_valid":       false,
				"table":           statement.DDL.Table.Name,
			},
		})
	}
	return findings, nil
}

// ---------------------------------------------------------------------------
// Rule 4: ddl.pg.alter.set_data_type.rewrite.warn
// ---------------------------------------------------------------------------

type setDataTypeRewriteWarnRule struct {
	level rule.Level
}

func newSetDataTypeRewriteWarnRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	return setDataTypeRewriteWarnRule{
		level: configuredLevel(cfg, rule.LevelWarning),
	}, nil
}

func (r setDataTypeRewriteWarnRule) ID() string {
	return ruleIDPGAlterSetDataTypeRewriteWarn
}

func (r setDataTypeRewriteWarnRule) AppliesTo(statement spec.Statement) bool {
	return statement.Dialect == spec.DialectPostgreSQL &&
		appliesToAlterActions(statement, "set_data_type")
}

func (r setDataTypeRewriteWarnRule) Evaluate(ctx context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}

	findings := make([]rule.Finding, 0)
	for _, alter := range matchingAlterActions(statement, "set_data_type") {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		findings = append(findings, rule.Finding{
			Level:   r.level,
			Message: fmt.Sprintf("ALTER COLUMN %q SET DATA TYPE carries table rewrite risk on PostgreSQL", alter.Name),
			Explanation: &rule.FindingExplanation{
				Why:        "A PostgreSQL type change can require a table rewrite to convert existing rows. The conversion and any USING expression affect whether a rewrite is needed.",
				Risk:       "The type change takes an ACCESS EXCLUSIVE lock. A rewrite can extend the time that other sessions are blocked.",
				Suggestion: "Assess table size and lock impact first. For large tables, use a phased migration: add a shadow column with the new type, backfill in batches, switch application reads, then drop the old column.",
			},
			Metadata: map[string]any{
				"action":    "set_data_type",
				"column":    alter.Name,
				"table":     statement.DDL.Table.Name,
				"has_using": alter.Options["has_using"] == "true",
			},
		})
	}
	return findings, nil
}

// ---------------------------------------------------------------------------
// Rule 5: ddl.pg.drop_index.advisory
// ---------------------------------------------------------------------------

type dropIndexAdvisoryRule struct {
	level rule.Level
}

func newDropIndexAdvisoryRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	return dropIndexAdvisoryRule{
		level: configuredLevel(cfg, rule.LevelNotice),
	}, nil
}

func (r dropIndexAdvisoryRule) ID() string { return ruleIDPGDropIndexAdvisory }

func (r dropIndexAdvisoryRule) AppliesTo(statement spec.Statement) bool {
	return statement.Dialect == spec.DialectPostgreSQL &&
		statement.Kind == spec.KindDDL &&
		statement.DDL != nil &&
		statement.DDL.Operation == spec.DDLOperationDropIndex
}

func (r dropIndexAdvisoryRule) Evaluate(ctx context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}

	indexName := ""
	for _, a := range statement.DDL.Alter {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if a.Action == "drop_index" && a.Name != "" {
			indexName = a.Name
		}
	}

	message := "DROP INDEX acquires an ACCESS EXCLUSIVE lock on PostgreSQL"
	if indexName != "" {
		message = fmt.Sprintf("DROP INDEX %q acquires an ACCESS EXCLUSIVE lock on PostgreSQL", indexName)
	}

	return []rule.Finding{{
		Level:   r.level,
		Message: message,
		Explanation: &rule.FindingExplanation{
			Why:        "PostgreSQL DROP INDEX takes an ACCESS EXCLUSIVE lock, blocking all reads and writes on the indexed table until the index metadata is removed.",
			Risk:       "Concurrent queries that reference the indexed columns may stall until the lock is released.",
			Suggestion: "For production migrations, schedule DROP INDEX during a maintenance window or use a two-step approach: 1) CONCURRENTLY CREATE a replacement index if restructuring. 2) DROP the old index during low-traffic period.",
		},
		Metadata: map[string]any{
			"operation": "drop_index",
			"index":     indexName,
		},
	}}, nil
}

// ---------------------------------------------------------------------------
// Rule 6: ddl.pg.alter.add_column.non_null_no_default.warn
// ---------------------------------------------------------------------------

type addColumnNonNullNoDefaultWarnRule struct {
	level rule.Level
}

func newAddColumnNonNullNoDefaultWarnRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	return addColumnNonNullNoDefaultWarnRule{
		level: configuredLevel(cfg, rule.LevelWarning),
	}, nil
}

func (r addColumnNonNullNoDefaultWarnRule) ID() string {
	return ruleIDPGAlterAddColumnNonNullNoDefaultWarn
}

func (r addColumnNonNullNoDefaultWarnRule) AppliesTo(statement spec.Statement) bool {
	return statement.Dialect == spec.DialectPostgreSQL &&
		appliesToAlterActions(statement, "add_column")
}

func (r addColumnNonNullNoDefaultWarnRule) Evaluate(ctx context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}

	findings := make([]rule.Finding, 0)
	for i, alter := range statement.DDL.Alter {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if alter.Action != "add_column" || pgAddColumnNoop(statement, i) {
			continue
		}
		col, ok := alterColumnDefinition(alter)
		if !ok || !col.NotNull || col.HasDefault {
			continue
		}
		findings = append(findings, rule.Finding{
			Level:   r.level,
			Message: fmt.Sprintf("Adding NOT NULL column %q without a DEFAULT fails on existing rows in PostgreSQL", alter.Name),
			Explanation: &rule.FindingExplanation{
				Why:        "PostgreSQL must evaluate the NOT NULL constraint against every existing row immediately. Without a DEFAULT, all existing rows violate the constraint and the statement aborts.",
				Risk:       "The ALTER TABLE fails outright if the table contains any rows, blocking the migration and leaving the schema unchanged.",
				Suggestion: "Use a phased migration: 1) ADD COLUMN as nullable. 2) Backfill values in batches. 3) SET DEFAULT for future inserts. 4) SET NOT NULL once all rows are populated.",
			},
			Metadata: map[string]any{
				"action":      "add_column",
				"column":      alter.Name,
				"table":       statement.DDL.Table.Name,
				"not_null":    col.NotNull,
				"has_default": col.HasDefault,
			},
		})
	}
	return findings, nil
}

// ---------------------------------------------------------------------------
// Rule 7: ddl.pg.alter.add_unique_constraint.concurrent_index.advisory
// ---------------------------------------------------------------------------

type addUniqueConstraintAdvisoryRule struct {
	level rule.Level
}

func newAddUniqueConstraintAdvisoryRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	return addUniqueConstraintAdvisoryRule{
		level: configuredLevel(cfg, rule.LevelNotice),
	}, nil
}

func (r addUniqueConstraintAdvisoryRule) ID() string {
	return ruleIDPGAlterAddUniqueConstraintConcurrentIndexAdvisory
}

func (r addUniqueConstraintAdvisoryRule) AppliesTo(statement spec.Statement) bool {
	return statement.Dialect == spec.DialectPostgreSQL &&
		appliesToAlterActions(statement, "add_constraint")
}

func (r addUniqueConstraintAdvisoryRule) Evaluate(ctx context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}

	findings := make([]rule.Finding, 0)
	for _, alter := range matchingAlterActions(statement, "add_constraint") {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if alter.Options["constraint_type"] != "unique" || alter.Options["using_index"] == "true" {
			continue
		}
		findings = append(findings, rule.Finding{
			Level:   r.level,
			Message: fmt.Sprintf("Adding UNIQUE constraint %q can block table access while PostgreSQL builds the index", alter.Name),
			Explanation: &rule.FindingExplanation{
				Why:        "PostgreSQL ADD CONSTRAINT ... UNIQUE without USING INDEX builds the underlying unique index under an ACCESS EXCLUSIVE lock, which can block concurrent table access.",
				Risk:       "On large tables, the index build can take significant time, blocking concurrent writes throughout.",
				Suggestion: "On an ordinary table, consider CREATE UNIQUE INDEX CONCURRENTLY outside a transaction block, then ADD CONSTRAINT ... USING INDEX. Check index eligibility and allow for the attachment lock. PostgreSQL 17 supports neither step directly on a partitioned table.",
			},
			Metadata: map[string]any{
				"action":          "add_constraint",
				"constraint":      alter.Name,
				"constraint_type": "unique",
				"table":           statement.DDL.Table.Name,
			},
		})
	}
	return findings, nil
}

// ---------------------------------------------------------------------------
// Rule 8: ddl.pg.alter.drop_constraint.advisory
// ---------------------------------------------------------------------------

type dropConstraintAdvisoryRule struct {
	level rule.Level
}

func newDropConstraintAdvisoryRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	return dropConstraintAdvisoryRule{
		level: configuredLevel(cfg, rule.LevelNotice),
	}, nil
}

func (r dropConstraintAdvisoryRule) ID() string { return ruleIDPGAlterDropConstraintAdvisory }

func (r dropConstraintAdvisoryRule) AppliesTo(statement spec.Statement) bool {
	return statement.Dialect == spec.DialectPostgreSQL &&
		appliesToAlterActions(statement, "drop_constraint")
}

func (r dropConstraintAdvisoryRule) Evaluate(ctx context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}

	findings := make([]rule.Finding, 0)
	for i, alter := range statement.DDL.Alter {
		if alter.Action != "drop_constraint" {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		member, known := pgConstraintTargetState(statement, i)
		if known && pgConstraintTargetVersionKnown(statement) && member == nil && alter.Options["if_exists"] == "true" {
			continue
		}
		findings = append(findings, rule.Finding{
			Level:   r.level,
			Message: fmt.Sprintf("DROP CONSTRAINT %q on PostgreSQL may break application assumptions", alter.Name),
			Explanation: &rule.FindingExplanation{
				Why:        "Dropping an existing constraint removes a data integrity guarantee that application logic or downstream consumers may depend on. A missing target with IF EXISTS is a no-op; without the guard it refuses.",
				Risk:       "Data that previously satisfied the constraint is no longer validated, potentially leading to data quality issues that are difficult to detect and remediate.",
				Suggestion: "Before dropping: 1) Verify no application code depends on the constraint guarantee. 2) Assess whether a softer deprecation (e.g., NOT VALID for CHECK) is safer. 3) Schedule the change during a maintenance window with monitoring.",
			},
			Metadata: map[string]any{
				"action":     "drop_constraint",
				"constraint": alter.Name,
				"table":      statement.DDL.Table.Name,
			},
		})
	}
	return findings, nil
}
