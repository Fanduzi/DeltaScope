package cli

import (
	"cmp"
	"context"
	"errors"
	"slices"

	appaudit "github.com/Fanduzi/DeltaScope/internal/application/audit"
	"github.com/Fanduzi/DeltaScope/internal/domain/report"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
)

func auditIndependentFiles(ctx context.Context, request appaudit.Request) (report.Result, error) {
	var combined report.Result
	var batchErr error
	var highestExit int
	applied := make(map[string]struct{})
	skipped := make(map[rule.SkippedRule]struct{})
	for _, file := range request.Files {
		if file.BaselineOnly {
			continue
		}
		if err := ctx.Err(); err != nil {
			return report.Result{}, err
		}
		request.Files = []appaudit.SourceFile{file}
		result, err := appaudit.AuditSQL(ctx, request)
		if err != nil && !errors.Is(err, appaudit.ErrUnsupportedStatement) {
			var code int
			_ = mapAuditError(&code, err)
			if code == exitInternal {
				// Runtime/connection failures abort the batch without emitting a partial
				// report that omits failed files, matching --order ordered and single-input exit 3.
				return report.Result{}, err
			}
			if code > highestExit {
				batchErr, highestExit = err, code
			}
		}
		if len(result.Files) == 0 {
			continue
		}
		appendFileResult(&combined, result)
		if summary := result.RuleSummary; summary != nil {
			if combined.RuleSummary == nil {
				combined.RuleSummary = &report.RuleSummary{Loaded: summary.Loaded}
			}
			for _, id := range summary.AppliedRuleIDs {
				applied[id] = struct{}{}
			}
			for _, item := range summary.Skipped {
				skipped[item] = struct{}{}
			}
		}
	}
	if len(combined.Files) == 0 {
		return combined, batchErr
	}
	if summary := combined.RuleSummary; summary != nil {
		summary.Applicable = len(applied)
		for item := range skipped {
			summary.Skipped = append(summary.Skipped, item)
		}
		slices.SortFunc(summary.Skipped, func(a, b rule.SkippedRule) int {
			if order := cmp.Compare(a.RuleID, b.RuleID); order != 0 {
				return order
			}
			return cmp.Compare(a.Reason, b.Reason)
		})
	}

	aggregate := report.Aggregate(combined.Statements, combined.GlobalFindings)
	combined.Statements, combined.Summary, combined.Explanation = aggregate.Statements, aggregate.Summary, aggregate.Explanation
	combined.Coverage, combined.Verdict = aggregate.Coverage, aggregate.Verdict
	for _, file := range combined.Files {
		if file.Coverage.Status == report.CoverageIncomplete {
			combined.Coverage.Status = report.CoverageIncomplete
		}
		if file.Verdict == report.VerdictReview && combined.Verdict == report.VerdictPass {
			combined.Verdict = report.VerdictReview
		}
	}
	return combined, batchErr
}

func appendFileResult(combined *report.Result, result report.Result) {
	offset := len(combined.Statements)
	for i := range result.Statements {
		stmt := &result.Statements[i]
		stmt.Index += offset
		stmt.Explanation = nil // Rebuild it with the batch index in report.Aggregate.
		for j := range stmt.Findings {
			stmt.Findings[j].StatementIndex += offset
		}
	}
	for i := range result.GlobalFindings {
		finding := &result.GlobalFindings[i]
		if finding.StatementKind != "" {
			finding.StatementIndex += offset
			if _, ok := finding.Metadata["statement_index"]; ok {
				finding.Metadata["statement_index"] = finding.StatementIndex
			}
		}
	}
	for i := range result.Unsupported {
		result.Unsupported[i].Index += offset
	}
	combined.Files = append(combined.Files, result.Files...)
	combined.Statements = append(combined.Statements, result.Statements...)
	combined.GlobalFindings = append(combined.GlobalFindings, result.GlobalFindings...)
	combined.Unsupported = append(combined.Unsupported, result.Unsupported...)
	combined.Diagnostics = append(combined.Diagnostics, result.Diagnostics...)
	combined.RejectedSuppressions = append(combined.RejectedSuppressions, result.RejectedSuppressions...)
	if combined.Version == nil {
		combined.Version = result.Version
	}
}
