// Package ddl defines Tier-1 DDL rules.
package ddl

import (
	"context"
	"fmt"

	"github.com/Fanduzi/DeltaScope/internal/domain/policy"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

type pgRefreshMaterializedViewConcurrentlyRule struct {
	level rule.Level
}

func newRefreshMaterializedViewConcurrentlyWarnRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	return pgRefreshMaterializedViewConcurrentlyRule{
		level: configuredLevel(cfg, rule.LevelWarning),
	}, nil
}

func (r pgRefreshMaterializedViewConcurrentlyRule) ID() string {
	return ruleIDPGRefreshMaterializedViewConcurrentlyWarn
}

func (r pgRefreshMaterializedViewConcurrentlyRule) AppliesTo(statement spec.Statement) bool {
	return statement.Dialect == spec.DialectPostgreSQL &&
		statement.Kind == spec.KindDDL &&
		statement.DDL != nil &&
		statement.DDL.Operation == spec.DDLOperationRefreshMaterializedView
}

func (r pgRefreshMaterializedViewConcurrentlyRule) Evaluate(ctx context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	if statement.DDL.Options["concurrently"] == "true" {
		return nil, nil
	}

	objectName := statement.DDL.ObjectName
	message := "REFRESH MATERIALIZED VIEW without CONCURRENTLY may block reads"
	if objectName != "" {
		message = fmt.Sprintf("REFRESH MATERIALIZED VIEW %q without CONCURRENTLY may block reads on PostgreSQL", objectName)
	}

	suggestion := "For an already populated view with a suitable unique index, consider REFRESH MATERIALIZED VIEW CONCURRENTLY. Otherwise schedule a maintenance window. DeltaScope does not verify these prerequisites offline."
	if statement.DDL.Options["with_no_data"] == "true" {
		suggestion = "Schedule the read outage. WITH NO DATA cannot be combined with CONCURRENTLY; restore reads with a later non-concurrent REFRESH MATERIALIZED VIEW ... WITH DATA."
	}
	return []rule.Finding{{
		Level:   r.level,
		Message: message,
		Explanation: &rule.FindingExplanation{
			Why:        "Non-concurrent REFRESH MATERIALIZED VIEW takes an exclusive lock that blocks all reads from the materialized view until the refresh completes.",
			Risk:       "Queries, dashboards, or ETL steps that read from this materialized view will be blocked for the duration of the refresh.",
			Suggestion: suggestion,
		},
		Metadata: map[string]any{
			"operation":    string(statement.DDL.Operation),
			"object_type":  statement.DDL.ObjectType,
			"object":       objectName,
			"concurrently": statement.DDL.Options["concurrently"],
			"with_no_data": statement.DDL.Options["with_no_data"],
		},
	}}, nil
}

type pgRefreshMaterializedViewNoDataRule struct {
	level rule.Level
}

func newRefreshMaterializedViewNoDataNoticeRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	return pgRefreshMaterializedViewNoDataRule{
		level: configuredLevel(cfg, rule.LevelNotice),
	}, nil
}

func (r pgRefreshMaterializedViewNoDataRule) ID() string {
	return ruleIDPGRefreshMaterializedViewNoDataNotice
}

func (r pgRefreshMaterializedViewNoDataRule) AppliesTo(statement spec.Statement) bool {
	return statement.Dialect == spec.DialectPostgreSQL &&
		statement.Kind == spec.KindDDL &&
		statement.DDL != nil &&
		statement.DDL.Operation == spec.DDLOperationRefreshMaterializedView
}

func (r pgRefreshMaterializedViewNoDataRule) Evaluate(ctx context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	if statement.DDL.Options["with_no_data"] != "true" || statement.DDL.Options["concurrently"] == "true" {
		return nil, nil
	}

	objectName := statement.DDL.ObjectName
	message := "REFRESH MATERIALIZED VIEW with NO DATA leaves the materialized view unpopulated"
	if objectName != "" {
		message = fmt.Sprintf("REFRESH MATERIALIZED VIEW %q WITH NO DATA leaves the materialized view unpopulated on PostgreSQL", objectName)
	}

	return []rule.Finding{{
		Level:   r.level,
		Message: message,
		Explanation: &rule.FindingExplanation{
			Why:        "REFRESH MATERIALIZED VIEW ... WITH NO DATA empties the materialized view content without repopulating it, making it unscannable until a subsequent data refresh.",
			Risk:       "Queries that scan the unpopulated materialized view fail until a refresh with data repopulates it.",
			Suggestion: "Confirm that downstream consumers tolerate the materialized view being unavailable for reads. Schedule a follow-up REFRESH MATERIALIZED VIEW ... WITH DATA to repopulate it.",
		},
		Metadata: map[string]any{
			"operation":    string(statement.DDL.Operation),
			"object_type":  statement.DDL.ObjectType,
			"object":       objectName,
			"concurrently": statement.DDL.Options["concurrently"],
			"with_no_data": statement.DDL.Options["with_no_data"],
		},
	}}, nil
}
