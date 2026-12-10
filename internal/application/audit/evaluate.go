// Package audit orchestrates audit use cases at the application layer.
package audit

import (
	"context"
	"slices"
	"sort"

	"github.com/Fanduzi/DeltaScope/internal/domain/report"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

// EvaluateStatements applies registered rules and aggregates their findings into a report result.
func EvaluateStatements(ctx context.Context, registry *rule.Registry, statements []spec.Statement) (report.Result, error) {
	return evaluateStatementsWithSuppressions(ctx, registry, statements, nil)
}

func evaluateStatementsWithSuppressions(ctx context.Context, registry *rule.Registry, statements []spec.Statement, suppressions *inlineSuppressionPlan) (report.Result, error) {
	statementResults := make([]report.StatementResult, 0, len(statements))
	unsupported := make([]spec.UnsupportedDetail, 0, len(statements)/4+1)
	supportedStatements := make([]spec.Statement, 0, len(statements))
	supportedIndexes := make([]int, 0, len(statements))

	appliedIDs := make(map[string]struct{})
	skippedDedup := make(map[string]rule.SkippedRule)

	for idx, statement := range statements {
		if err := ctx.Err(); err != nil {
			return report.Result{}, err
		}
		publicSQL, normalizedSQL := statement.PublicSQL(), statement.PublicNormalizedSQL()
		sensitive := statement.SensitiveSQL()
		coverage, gaps := statementCoverage(statement.Dialect, statement)
		if statement.Unsupported != nil || statement.ResourceLimit != nil {
			if statement.ResourceLimit == nil {
				gaps = []spec.UnsupportedDetail{*statement.Unsupported}
			}
			for _, item := range gaps {
				item.Index = idx
				if sensitive {
					// A sensitive family's public SQL is always the
					// fixed-shape rendering — a pre-set item.SQL can
					// never outrank it (T26/#105).
					item.SQL = publicSQL
				} else if item.SQL == "" {
					item.SQL = statement.RawSQL
				}
				unsupported = append(unsupported, attributeUnsupported(item, statement))
			}
			statementResults = append(statementResults, attributeStatement(report.StatementResult{
				Index:         idx,
				Kind:          statement.Kind.String(),
				RawSQL:        publicSQL,
				NormalizedSQL: normalizedSQL,
				Coverage:      coverage,
			}, statement))
			if err := ctx.Err(); err != nil {
				return report.Result{}, err
			}
			continue
		}

		eval, err := registry.EvaluateStatementDetailed(ctx, statement)
		if err != nil {
			return report.Result{}, err
		}

		// A stored-routine or trigger definition audits its statically
		// bounded body through the same registry: member findings bind to
		// the parent statement index and the body's original source
		// positions; member unsupported forms and evidence gaps degrade
		// the parent's coverage exactly like top-level equivalents
		// (T27/#106, T29/#108).
		var bodyFindings []rule.Finding
		var bodyUnsupported []spec.UnsupportedDetail
		if statement.DDL != nil && ((statement.DDL.Routine != nil && statement.DDL.Routine.Body != nil) ||
			(statement.DDL.Trigger != nil && statement.DDL.Trigger.Body != nil) ||
			(statement.DDL.Event != nil && statement.DDL.Event.Body != nil)) {
			var bodyEval *rule.StatementEvaluation
			bodyFindings, bodyUnsupported, bodyEval, err = evaluateRoutineBody(ctx, registry, statement, idx)
			if err != nil {
				return report.Result{}, err
			}
			for _, id := range bodyEval.AppliedRuleIDs {
				appliedIDs[id] = struct{}{}
			}
			for _, s := range bodyEval.Skipped {
				if _, seen := skippedDedup[s.RuleID]; !seen {
					skippedDedup[s.RuleID] = s
				}
			}
			eval.EvidenceGaps = append(eval.EvidenceGaps, bodyEval.EvidenceGaps...)
			gaps = append(gaps, bodyUnsupported...)
			if len(bodyUnsupported) > 0 && coverage.Status == report.CoverageComplete {
				coverage.Status = report.CoverageIncomplete
			}
		}

		findings := append(eval.Findings, bodyFindings...)
		for i := range findings {
			findings[i].StatementIndex = idx
			findings[i].StatementKind = statement.Kind.String()
		}
		findings = enrichFindings(findings, &statement)
		for i := range findings {
			if findings[i].Location == nil && (statement.Line > 0 || statement.Column > 0 || statement.File != "") {
				findings[i].Location = &rule.Location{File: statement.File, Line: statement.Line, Column: statement.Column}
			} else if location := findings[i].Location; location != nil && location.File == "" && statement.File != "" {
				attributed := *location
				attributed.File = statement.File
				findings[i].Location = &attributed
			}
		}

		for i := range gaps {
			gaps[i].Index = idx
			if sensitive {
				gaps[i].SQL = publicSQL
			} else if gaps[i].SQL == "" {
				gaps[i].SQL = statement.RawSQL
			}
			gaps[i] = attributeUnsupported(gaps[i], statement)
		}
		unsupported = append(unsupported, gaps...)

		for _, id := range eval.AppliedRuleIDs {
			appliedIDs[id] = struct{}{}
		}

		for _, s := range eval.Skipped {
			if _, seen := skippedDedup[s.RuleID]; !seen {
				skippedDedup[s.RuleID] = s
			}
		}

		// Metadata evidence gaps lower an otherwise-complete statement to
		// unverified; they never override a recognized-but-incomplete status.
		if len(eval.EvidenceGaps) > 0 && coverage.Status == report.CoverageComplete {
			coverage.Status = report.CoverageUnverified
		}

		statementResults = append(statementResults, attributeStatement(report.StatementResult{
			Index:         idx,
			Kind:          statement.Kind.String(),
			RawSQL:        publicSQL,
			NormalizedSQL: normalizedSQL,
			Findings:      findings,
			EvidenceGaps:  eval.EvidenceGaps,
			Impact:        reportImpact(statement),
			Coverage:      coverage,
		}, statement))
		supportedStatements = append(supportedStatements, statement)
		supportedIndexes = append(supportedIndexes, idx)
	}

	if err := ctx.Err(); err != nil {
		return report.Result{}, err
	}
	globalFindings, err := registry.EvaluateGlobal(ctx, supportedStatements)
	if err != nil {
		return report.Result{}, err
	}
	for i := range globalFindings {
		finding := &globalFindings[i]
		if finding.Location != nil && finding.Location.File != "" && finding.StatementIndex >= 0 && finding.StatementIndex < len(supportedIndexes) {
			finding.StatementKind = supportedStatements[finding.StatementIndex].Kind.String()
			finding.StatementIndex = supportedIndexes[finding.StatementIndex]
			if _, ok := finding.Metadata["statement_index"]; ok {
				finding.Metadata["statement_index"] = finding.StatementIndex
			}
		}
	}
	globalFindings = enrichFindings(globalFindings, nil)

	applyInlineSuppressions(statementResults, suppressions)

	result := report.Aggregate(statementResults, globalFindings)
	result.Unsupported = unsupported
	if suppressions != nil && len(suppressions.orphaned) > 0 {
		result.RejectedSuppressions = append([]report.RejectedSuppression(nil), suppressions.orphaned...)
	}

	loaded := registry.LoadedStatementRuleCount()
	if loaded > 0 {
		skipped := make([]rule.SkippedRule, 0, len(skippedDedup))
		for _, s := range skippedDedup {
			skipped = append(skipped, s)
		}
		sort.Slice(skipped, func(i, j int) bool {
			return skipped[i].RuleID < skipped[j].RuleID
		})
		result.RuleSummary = &report.RuleSummary{
			Loaded:     loaded,
			Applicable: len(appliedIDs),
			Skipped:    skipped,
		}
		if len(statements) > 0 && statements[0].File != "" {
			for id := range appliedIDs {
				result.RuleSummary.AppliedRuleIDs = append(result.RuleSummary.AppliedRuleIDs, id)
			}
			slices.Sort(result.RuleSummary.AppliedRuleIDs)
		}
	}

	if err := ctx.Err(); err != nil {
		return report.Result{}, err
	}
	return result, nil
}

func attributeStatement(result report.StatementResult, statement spec.Statement) report.StatementResult {
	if statement.File != "" {
		result.File, result.Line, result.Column = statement.File, statement.Line, statement.Column
	}
	return result
}

func attributeUnsupported(item spec.UnsupportedDetail, statement spec.Statement) spec.UnsupportedDetail {
	if statement.File != "" && item.File == "" {
		item.File, item.Line, item.Column = statement.File, statement.Line, statement.Column
	}
	return item
}

func reportImpact(statement spec.Statement) *report.Impact {
	if statement.ResourceLimit != nil || statement.DML == nil || statement.DML.Impact == nil {
		return nil
	}

	impact := statement.DML.Impact
	result := &report.Impact{
		EstimatedRows:  impact.EstimatedRows,
		EstimatedRatio: impact.EstimatedRatio,
		RiskLevel:      impact.RiskLevel,
		Confidence:     impact.Confidence,
		Source:         impact.Source,
	}
	if impact.ReasonCodes != nil {
		result.ReasonCodes = append([]string(nil), impact.ReasonCodes...)
	}
	if impact.Notes != nil {
		result.Notes = append([]string(nil), impact.Notes...)
	}
	return result
}
