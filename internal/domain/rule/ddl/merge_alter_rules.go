// Package ddl defines Tier-1 DDL rules.
package ddl

import (
	"context"
	"fmt"

	"github.com/Fanduzi/DeltaScope/internal/domain/policy"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

type mergeAlterRule struct {
	ruleID  string
	dialect spec.Dialect
	level   rule.Level
}

func newMergeAlterRule(ruleID string, dialect spec.Dialect, fallbackLevel rule.Level, cfg policy.RulePolicy) (rule.GlobalRule, error) {
	required, err := boolParam(ruleID, cfg, "required", true)
	if err != nil {
		return nil, err
	}
	if !required {
		return mergeAlterRule{ruleID: ruleID}, nil
	}
	return mergeAlterRule{
		ruleID:  ruleID,
		dialect: dialect,
		level:   configuredLevel(cfg, fallbackLevel),
	}, nil
}

func (r mergeAlterRule) ID() string { return r.ruleID }

func (r mergeAlterRule) EvaluateAll(ctx context.Context, statements []spec.Statement) ([]rule.Finding, error) {
	if r.dialect == "" {
		return nil, nil
	}

	counts := make(map[string]int)
	var repeated []string
	origins := make(map[string]int)
	attributed := false
	for i, statement := range statements {
		attributed = attributed || statement.File != ""
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if statement.Kind != spec.KindDDL || statement.Dialect != r.dialect || !appliesToAlterTable(statement) {
			continue
		}
		if statement.DDL.Table == nil || statement.DDL.Table.Name == "" {
			continue
		}
		table := statement.DDL.Table.Name
		counts[table]++
		if counts[table] == 2 {
			repeated = append(repeated, table)
			origins[table] = i
		}
	}

	if !attributed {
		repeated = repeated[:0]
		for table, count := range counts {
			if count > 1 {
				repeated = append(repeated, table)
			}
		}
	}
	findings := make([]rule.Finding, 0, len(repeated))
	for _, table := range repeated {
		finding := rule.Finding{
			Level:      r.level,
			Message:    fmt.Sprintf("multiple ALTER TABLE statements target %q under %s mode", table, r.dialect),
			Suggestion: "merge repeated alter statements on the same table into a single ALTER TABLE when the dialect policy requires it",
			Metadata: map[string]any{
				"table":       table,
				"dialect":     r.dialect.String(),
				"alter_count": counts[table],
			},
		}
		index := origins[table]
		if statement := statements[index]; statement.File != "" {
			finding.StatementIndex = index
			finding.Location = &rule.Location{File: statement.File, Line: statement.Line, Column: statement.Column}
		}
		findings = append(findings, finding)
	}

	return findings, nil
}
