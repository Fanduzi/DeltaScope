// Package markdown renders audit results as human-readable Markdown.
package markdown

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/Fanduzi/DeltaScope/internal/domain/report"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule/catalog"
	"github.com/Fanduzi/DeltaScope/internal/infrastructure/output"
)

// Render formats an audit result into Markdown.
func Render(result report.Result) ([]byte, error) {
	builder := output.GetBuilder()
	defer output.PutBuilder(builder)
	builder.Grow(estimateResultSize(result))

	builder.WriteString("# DeltaScope Audit Result\n\n")
	builder.WriteString("Verdict: `")
	builder.WriteString(string(result.Verdict))
	builder.WriteString("`\n\n- Statements: ")
	builder.WriteString(strconv.Itoa(result.Summary.Statements))
	builder.WriteString("\n- Blockers: ")
	builder.WriteString(strconv.Itoa(result.Summary.Blockers))
	builder.WriteString("\n- Warnings: ")
	builder.WriteString(strconv.Itoa(result.Summary.Warnings))
	builder.WriteString("\n- Notices: ")
	builder.WriteString(strconv.Itoa(result.Summary.Notices))
	if result.Summary.Suppressed > 0 {
		builder.WriteString("\n- Suppressed: ")
		builder.WriteString(strconv.Itoa(result.Summary.Suppressed))
	}
	builder.WriteString("\n\n")
	output.WriteFileSummary(builder, result, len(result.Files))
	writeActionSummary(builder, result)
	writeAggregateExplanation(builder, 2, "Result Explanation", result.Explanation)

	for _, statement := range result.Statements {
		builder.WriteString("## Statement ")
		builder.WriteString(strconv.Itoa(statement.Index + 1))
		builder.WriteString("\n\n- Kind: `")
		builder.WriteString(statement.Kind)
		builder.WriteString("`\n")
		if statement.File != "" {
			fmt.Fprintf(builder, "- File: %s\n", output.MarkdownLocation(statement.File, 0, 0))
			if statement.Line > 0 {
				fmt.Fprintf(builder, "- Line: %d, column %d\n", statement.Line, statement.Column)
			}
		}
		if statement.NormalizedSQL != "" {
			builder.WriteString("- SQL: ")
			builder.WriteString(output.MarkdownCodeSpan(statement.NormalizedSQL))
			builder.WriteString("\n")
		} else if statement.RawSQL != "" {
			builder.WriteString("- SQL: ")
			builder.WriteString(output.MarkdownCodeSpan(statement.RawSQL))
			builder.WriteString("\n")
		}
		builder.WriteString("\n")
		writeAggregateExplanation(builder, 3, "Explanation", statement.Explanation)
		writeImpact(builder, statement.Impact)

		if len(statement.Findings) == 0 {
			builder.WriteString("No findings.\n\n")
		} else {
			builder.WriteString("### Findings\n\n")
			for _, finding := range statement.Findings {
				finding.Location = output.FindingLocation(finding, statement)
				writeFinding(builder, finding)
			}
			builder.WriteString("\n")
		}
		if len(statement.SuppressedFindings) > 0 {
			builder.WriteString("### Suppressed Findings\n\n")
			for _, suppressed := range statement.SuppressedFindings {
				if suppressed.File == "" {
					suppressed.File = statement.File
				}
				writeSuppressedFinding(builder, suppressed)
			}
			builder.WriteString("\n")
		}
		if len(statement.RejectedSuppressions) > 0 {
			builder.WriteString("### Rejected Inline Suppressions\n\n")
			for _, rejected := range statement.RejectedSuppressions {
				writeRejectedSuppression(builder, rejected)
			}
			builder.WriteString("\n")
		}
	}

	if len(result.GlobalFindings) > 0 {
		builder.WriteString("## Global Findings\n\n")
		for _, finding := range result.GlobalFindings {
			writeFinding(builder, finding)
		}
	}

	if len(result.RejectedSuppressions) > 0 {
		builder.WriteString("## Rejected Inline Suppressions\n\n")
		for _, rejected := range result.RejectedSuppressions {
			writeRejectedSuppression(builder, rejected)
		}
		builder.WriteString("\n")
	}

	if result.RuleSummary != nil {
		builder.WriteString("## Rule Summary\n\n- Loaded: ")
		builder.WriteString(strconv.Itoa(result.RuleSummary.Loaded))
		builder.WriteString("\n- Applicable: ")
		builder.WriteString(strconv.Itoa(result.RuleSummary.Applicable))
		builder.WriteString("\n- Skipped with known reason: ")
		builder.WriteString(strconv.Itoa(len(result.RuleSummary.Skipped)))
		builder.WriteString("\n")

		if len(result.RuleSummary.Skipped) > 0 {
			builder.WriteString("\n### Skip Reasons\n")
			for _, group := range aggregateSkipReasons(result.RuleSummary.Skipped) {
				builder.WriteString("\n- ")
				builder.WriteString(formatSkipReason(group.Reason))
				builder.WriteString(": ")
				builder.WriteString(strconv.Itoa(group.Count))
			}
			builder.WriteString("\n")
		}
	}

	if len(result.Unsupported) > 0 {
		builder.WriteString("## Unsupported Statements\n")
		for _, item := range result.Unsupported {
			fmt.Fprintf(builder, "- Statement %d: `%s` — %s", item.Index+1, item.Feature, item.Reason)
			if item.File != "" {
				fmt.Fprintf(builder, " (%s)", output.MarkdownLocation(item.File, item.Line, item.Column))
			}
			builder.WriteByte('\n')
		}
	}
	if len(result.Diagnostics) > 0 {
		builder.WriteString("## Diagnostics\n")
		for _, d := range result.Diagnostics {
			fmt.Fprintf(builder, "- classification: %s\n  action_hint: %s\n  reason: %s\n  audited: %v\n  dialect: %s\n", d.Classification, d.ActionHint, d.Reason, d.Audited, d.Dialect)
			if d.File != "" {
				fmt.Fprintf(builder, "  file: %s\n", output.MarkdownLocation(d.File, 0, 0))
			}
			if d.Line > 0 {
				fmt.Fprintf(builder, "  line: %d\n", d.Line)
			}
			if d.Column > 0 {
				fmt.Fprintf(builder, "  column: %d\n", d.Column)
			}
			if d.GuidanceCode != "" {
				fmt.Fprintf(builder, "  guidance_code: %s\n", d.GuidanceCode)
			}
			if d.EvidenceRef != "" {
				fmt.Fprintf(builder, "  evidence_ref: %s\n", d.EvidenceRef)
			}
		}
	}

	return []byte(builder.String()), nil
}

// writeActionSummary appends the derived action summary section when the result has findings.
// It groups findings by rule via report.BuildActionSummary using the shipped rule catalog,
// caps displayed rule groups at 10, and never emits raw SQL, finding metadata, or a severity
// field. Clean results (no findings) omit the section entirely.
func writeActionSummary(builder *strings.Builder, result report.Result) {
	summary := report.BuildActionSummary(result, catalog.All(), report.ActionSummaryOptions{Limit: 10})
	if summary.TotalItems == 0 {
		return
	}

	builder.WriteString("## Action Summary\n\n")
	for _, item := range summary.Items {
		writeActionItem(builder, item)
	}
	if shown := len(summary.Items); summary.TotalItems > shown {
		fmt.Fprintf(builder, "Showing %d of %d rule groups.\n", shown, summary.TotalItems)
	}
	builder.WriteString("\n")
}

// writeActionItem renders one derived rule group as a Markdown list item.
func writeActionItem(builder *strings.Builder, item report.ActionItem) {
	builder.WriteString("- [")
	builder.WriteString(string(item.Level))
	builder.WriteString("] `")
	builder.WriteString(item.RuleID)
	builder.WriteString("`: ")
	builder.WriteString(formatFindingCount(item.Count))
	builder.WriteString("\n")
	if item.Summary != "" {
		builder.WriteString("  Summary: ")
		builder.WriteString(item.Summary)
		builder.WriteString("\n")
	}
	if item.Suggestion != "" {
		builder.WriteString("  Suggestion: ")
		builder.WriteString(item.Suggestion)
		builder.WriteString("\n")
	}
	builder.WriteString("  Explain: ")
	builder.WriteString(item.ExplainCommand)
	builder.WriteString("\n")
	if len(item.StatementIndexes) > 0 {
		builder.WriteString("  Statements: ")
		builder.WriteString(formatStatementIndexes(item.StatementIndexes))
		builder.WriteString("\n")
	}
	if item.HasGlobalFindings {
		builder.WriteString("  Scope: global\n")
	}
}

// formatFindingCount renders a singular/plural finding count, e.g. "1 finding" or "2 findings".
func formatFindingCount(count int) string {
	if count == 1 {
		return "1 finding"
	}
	return strconv.Itoa(count) + " findings"
}

// formatStatementIndexes renders 1-based statement indexes as a comma-separated list, e.g. "1, 3".
func formatStatementIndexes(indexes []int) string {
	parts := make([]string, 0, len(indexes))
	for _, index := range indexes {
		parts = append(parts, strconv.Itoa(index))
	}
	return strings.Join(parts, ", ")
}

func writeImpact(builder *strings.Builder, impact *report.Impact) {
	if impact == nil {
		return
	}

	builder.WriteString("### Impact\n\n")
	if impact.EstimatedRows != nil {
		builder.WriteString("- `estimated_rows`: `")
		builder.WriteString(strconv.FormatInt(*impact.EstimatedRows, 10))
		builder.WriteString("`\n")
	}
	if impact.EstimatedRatio != nil {
		builder.WriteString("- `estimated_ratio`: `")
		builder.WriteString(formatImpactRatio(*impact.EstimatedRatio))
		builder.WriteString("`\n")
	}
	if impact.RiskLevel != "" {
		builder.WriteString("- `risk_level`: `")
		builder.WriteString(string(impact.RiskLevel))
		builder.WriteString("`\n")
	}
	if impact.Confidence != "" {
		builder.WriteString("- `confidence`: `")
		builder.WriteString(string(impact.Confidence))
		builder.WriteString("`\n")
	}
	if impact.Source != "" {
		builder.WriteString("- `source`: `")
		builder.WriteString(string(impact.Source))
		builder.WriteString("`\n")
	}
	for _, code := range impact.ReasonCodes {
		builder.WriteString("- `reason_code`: `")
		builder.WriteString(code)
		builder.WriteString("`\n")
	}
	builder.WriteString("\n")
}

func formatImpactRatio(ratio float64) string {
	if ratio == 0 {
		return "0.0000"
	}
	if math.Abs(ratio) < 0.0001 {
		return strconv.FormatFloat(ratio, 'g', -1, 64)
	}
	return fmt.Sprintf("%.4f", ratio)
}

// skipReasonGroup is one aggregated skip-reason row: a distinct reason code and
// the number of skipped rules that share it.
type skipReasonGroup struct {
	Reason rule.SkipReason
	Count  int
}

// aggregateSkipReasons collapses the complete skipped-rule slice into one row
// per distinct SkipReason, ordered deterministically by the raw reason code.
// The dense per-rule list stays available in JSON; Markdown presents only the
// distinct explanations.
func aggregateSkipReasons(skipped []rule.SkippedRule) []skipReasonGroup {
	counts := make(map[rule.SkipReason]int)
	for _, skippedRule := range skipped {
		counts[skippedRule.Reason]++
	}
	reasons := make([]rule.SkipReason, 0, len(counts))
	for reason := range counts {
		reasons = append(reasons, reason)
	}
	slices.SortFunc(reasons, func(a, b rule.SkipReason) int {
		return strings.Compare(string(a), string(b))
	})
	groups := make([]skipReasonGroup, 0, len(reasons))
	for _, reason := range reasons {
		groups = append(groups, skipReasonGroup{Reason: reason, Count: counts[reason]})
	}
	return groups
}

func formatSkipReason(reason rule.SkipReason) string {
	switch reason {
	case rule.SkipReasonDialectMismatch:
		return "Not applicable to current dialect"
	default:
		return string(reason)
	}
}

func writeAggregateExplanation(builder *strings.Builder, level int, heading string, explanation *report.Explanation) {
	if explanation == nil {
		return
	}
	builder.WriteString(strings.Repeat("#", level))
	builder.WriteString(" ")
	builder.WriteString(heading)
	builder.WriteString("\n\n")
	if explanation.Summary != "" {
		builder.WriteString(explanation.Summary)
		builder.WriteString("\n")
	}
	for _, reason := range explanation.Reasons {
		builder.WriteString("- ")
		builder.WriteString(reason)
		builder.WriteString("\n")
	}
	builder.WriteString("\n")
}

func writeFinding(builder *strings.Builder, finding rule.Finding) {
	builder.WriteString("- [")
	builder.WriteString(string(finding.Level))
	builder.WriteString("] `")
	builder.WriteString(finding.RuleID)
	builder.WriteString("`: ")
	builder.WriteString(finding.Message)
	builder.WriteString("\n")
	if loc := finding.Location; loc != nil && loc.File != "" {
		fmt.Fprintf(builder, "  Source: %s\n", output.MarkdownLocation(loc.File, loc.Line, loc.Column))
	}
	if finding.Explanation != nil {
		if finding.Explanation.Why != "" {
			builder.WriteString("  Why: ")
			builder.WriteString(finding.Explanation.Why)
			builder.WriteString("\n")
		}
		if finding.Explanation.Risk != "" {
			builder.WriteString("  Risk: ")
			builder.WriteString(finding.Explanation.Risk)
			builder.WriteString("\n")
		}
		suggestion := finding.Explanation.Suggestion
		if suggestion == "" {
			suggestion = finding.Suggestion
		}
		if suggestion != "" {
			builder.WriteString("  Suggestion: ")
			builder.WriteString(suggestion)
			builder.WriteString("\n")
		}
		if finding.Explanation.Metadata != nil {
			if finding.Explanation.Metadata.Status != "" {
				builder.WriteString("  Metadata status: `")
				builder.WriteString(finding.Explanation.Metadata.Status)
				builder.WriteString("`\n")
			}
			if finding.Explanation.Metadata.Note != "" {
				builder.WriteString("  Metadata note: ")
				builder.WriteString(finding.Explanation.Metadata.Note)
				builder.WriteString("\n")
			}
		}
	} else if finding.Suggestion != "" {
		builder.WriteString("  Suggestion: ")
		builder.WriteString(finding.Suggestion)
		builder.WriteString("\n")
	}
	if finding.StatementKind != "" {
		builder.WriteString("  Statement kind: `")
		builder.WriteString(finding.StatementKind)
		builder.WriteString("`\n")
	}
	if len(finding.Metadata) > 0 {
		builder.WriteString("  Metadata:\n")
		keys := make([]string, 0, len(finding.Metadata))
		for key := range finding.Metadata {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		for _, key := range keys {
			builder.WriteString("  - `")
			builder.WriteString(key)
			builder.WriteString("`: `")
			fmt.Fprintf(builder, "%v", finding.Metadata[key])
			builder.WriteString("`\n")
		}
	}
}

func writeSuppressedFinding(builder *strings.Builder, suppressed report.SuppressedFinding) {
	builder.WriteString("- [suppressed ")
	builder.WriteString(string(suppressed.Level))
	builder.WriteString("] `")
	builder.WriteString(suppressed.RuleID)
	builder.WriteString("`: ")
	builder.WriteString(suppressed.Message)
	builder.WriteString(" (reason: ")
	builder.WriteString(sanitizeInlineText(suppressed.Reason))
	builder.WriteString(")")
	if suppressed.File != "" {
		fmt.Fprintf(builder, " (%s)", output.MarkdownLocation(suppressed.File, suppressed.Line, 0))
	}
	builder.WriteByte('\n')
}

func sanitizeInlineText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}

func writeRejectedSuppression(builder *strings.Builder, rejected report.RejectedSuppression) {
	builder.WriteString("- [")
	builder.WriteString(rejected.Status)
	builder.WriteString("]")
	if rejected.RuleID != "" {
		builder.WriteString(" `")
		builder.WriteString(rejected.RuleID)
		builder.WriteString("`")
	}
	builder.WriteString(": ")
	builder.WriteString(rejected.Message)
	if rejected.File != "" {
		fmt.Fprintf(builder, " (%s)", output.MarkdownLocation(rejected.File, rejected.Line, 0))
	} else if rejected.Line > 0 {
		builder.WriteString(" (line ")
		builder.WriteString(strconv.Itoa(rejected.Line))
		builder.WriteString(")")
	}
	builder.WriteString("\n")
}

func estimateResultSize(result report.Result) int {
	size := 256
	for _, stmt := range result.Statements {
		size += len(stmt.RawSQL) + len(stmt.NormalizedSQL) + 200
		size += len(stmt.Findings) * 150
		size += len(stmt.SuppressedFindings) * 120
		size += len(stmt.RejectedSuppressions) * 100
	}
	size += len(result.GlobalFindings) * 150
	size += len(result.RejectedSuppressions) * 100
	return size
}
