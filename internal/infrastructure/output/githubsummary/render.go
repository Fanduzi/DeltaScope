// Package githubsummary renders concise GitHub Actions job summaries.
package githubsummary

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/Fanduzi/DeltaScope/internal/domain/report"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule/catalog"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
	"github.com/Fanduzi/DeltaScope/internal/infrastructure/output"
)

// actionSummaryLimit caps the number of rule groups rendered in the job summary,
// matching the default markdown Action Summary cap.
const actionSummaryLimit = 10

// Render formats an audit result as concise GitHub-flavored Markdown suitable for
// appending to GITHUB_STEP_SUMMARY. It intentionally omits raw SQL.
func Render(result report.Result) ([]byte, error) {
	builder := output.GetBuilder()
	defer output.PutBuilder(builder)

	builder.WriteString("## DeltaScope SQL Review\n\n")
	writeVerdict(builder, result.Verdict)
	writeCounts(builder, result.Summary, len(result.Files))
	output.WriteFileSummary(builder, result, min(len(result.Files), 20))

	summary := report.BuildActionSummary(result, catalog.All(), report.ActionSummaryOptions{Limit: actionSummaryLimit})
	if summary.TotalItems == 0 {
		builder.WriteString("No findings.\n")
		writeSuppressedFindings(builder, result)
		writeRejectedSuppressions(builder, result)
		writeUnsupported(builder, result)
		writeUnaudited(builder, result)
		return []byte(builder.String()), nil
	}

	builder.WriteString("## Action Summary\n\n")
	locations := actionLocations(result)
	for _, item := range summary.Items {
		writeActionItem(builder, item)
		for _, loc := range locations[item.RuleID] {
			fmt.Fprintf(builder, "  - %s\n", output.MarkdownLocation(loc.File, loc.Line, loc.Column))
		}
	}
	if shown := len(summary.Items); summary.TotalItems > shown {
		fmt.Fprintf(builder, "Showing %d of %d rule groups.\n", shown, summary.TotalItems)
	}
	writeSuppressedFindings(builder, result)
	writeRejectedSuppressions(builder, result)
	writeUnsupported(builder, result)
	writeUnaudited(builder, result)
	return []byte(builder.String()), nil
}

func actionLocations(result report.Result) map[string][]rule.Location {
	const locationLimit = 5
	locations := make(map[string][]rule.Location)
	record := func(id string, location *rule.Location) {
		if location != nil && location.File != "" && len(locations[id]) < locationLimit {
			locations[id] = append(locations[id], *location)
		}
	}
	for _, stmt := range result.Statements {
		for _, finding := range stmt.Findings {
			record(finding.RuleID, output.FindingLocation(finding, stmt))
		}
	}
	for _, finding := range result.GlobalFindings {
		record(finding.RuleID, finding.Location)
	}
	return locations
}

// writeVerdict renders the uppercased canonical verdict (pass/review/reject) so the
// job summary stays consistent with the report verdict model rather than inventing a
// binary PASS/FAIL term.
func writeVerdict(builder *strings.Builder, verdict report.Verdict) {
	builder.WriteString("Verdict: ")
	builder.WriteString(strings.ToUpper(string(verdict)))
	builder.WriteString("\n\n")
}

// writeCounts renders the audit metric counts as a right-aligned Markdown table.
func writeCounts(builder *strings.Builder, summary report.Summary, files int) {
	builder.WriteString("| Metric | Count |\n")
	builder.WriteString("| --- | ---: |\n")
	builder.WriteString("| Statements | ")
	builder.WriteString(strconv.Itoa(summary.Statements))
	builder.WriteString(" |\n")
	builder.WriteString("| Blockers | ")
	builder.WriteString(strconv.Itoa(summary.Blockers))
	builder.WriteString(" |\n")
	builder.WriteString("| Warnings | ")
	builder.WriteString(strconv.Itoa(summary.Warnings))
	builder.WriteString(" |\n")
	builder.WriteString("| Notices | ")
	builder.WriteString(strconv.Itoa(summary.Notices))
	builder.WriteString(" |\n")
	if files > 0 {
		fmt.Fprintf(builder, "| Files | %d |\n", files)
	}
	if summary.Suppressed > 0 {
		builder.WriteString("| Suppressed | ")
		builder.WriteString(strconv.Itoa(summary.Suppressed))
		builder.WriteString(" |\n")
	}
	builder.WriteString("\n")
}

// writeActionItem renders one derived rule group as a Markdown list item, mirroring the
// markdown Action Summary layout but without raw SQL or finding metadata.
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

// writeSuppressedFindings renders a bounded list of inline-suppressed findings
// without emitting raw SQL. Finding messages are intentionally omitted to keep
// GitHub Actions job summaries concise; the rule ID, level, statement index, and
// authorizing reason remain visible.
func writeSuppressedFindings(builder *strings.Builder, result report.Result) {
	if result.Summary.Suppressed == 0 {
		return
	}
	type suppressedItem struct {
		statementIndex int
		finding        report.SuppressedFinding
	}
	items := make([]suppressedItem, 0, result.Summary.Suppressed)
	for _, stmt := range result.Statements {
		for _, finding := range stmt.SuppressedFindings {
			if finding.File == "" {
				finding.File = stmt.File
			}
			items = append(items, suppressedItem{statementIndex: stmt.Index + 1, finding: finding})
		}
	}
	if len(items) == 0 {
		return
	}

	builder.WriteString("\n## Suppressed Findings\n\n")
	limit := len(items)
	if limit > actionSummaryLimit {
		limit = actionSummaryLimit
	}
	for _, item := range items[:limit] {
		fmt.Fprintf(builder, "- [suppressed %s] `%s` (statement %d)", item.finding.Level, item.finding.RuleID, item.statementIndex)
		if file := item.finding.File; file != "" {
			fmt.Fprintf(builder, " %s", output.MarkdownLocation(file, item.finding.Line, 0))
		}
		fmt.Fprintf(builder, ": %s\n", sanitizeInlineText(item.finding.Reason))
	}
	if len(items) > limit {
		fmt.Fprintf(builder, "Showing %d of %d suppressed findings.\n", limit, len(items))
	}
}

func sanitizeInlineText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}

// writeRejectedSuppressions notes rejected inline suppression directives without raw SQL.
func writeRejectedSuppressions(builder *strings.Builder, result report.Result) {
	count := len(result.RejectedSuppressions)
	for _, stmt := range result.Statements {
		count += len(stmt.RejectedSuppressions)
	}
	if count == 0 {
		return
	}
	fmt.Fprintf(builder, "Rejected inline suppressions: %d\n", count)
}

// writeUnsupported renders a concise count of unsupported statements without their SQL,
// so unsupported diagnostics are not silently hidden in a job summary.
func writeUnsupported(builder *strings.Builder, result report.Result) {
	if len(result.Unsupported) == 0 {
		return
	}
	fmt.Fprintf(builder, "Unsupported statements: %d\n", len(result.Unsupported))
	for _, item := range result.Unsupported[:min(len(result.Unsupported), actionSummaryLimit)] {
		if item.File != "" {
			fmt.Fprintf(builder, "- %s\n", output.MarkdownLocation(item.File, item.Line, item.Column))
		}
	}
}

func writeUnaudited(builder *strings.Builder, result report.Result) {
	count := 0
	var locations []string
	for _, diagnostic := range result.Diagnostics {
		if diagnostic.Classification == spec.DiagnosticParserError && !diagnostic.Audited {
			count++
			if diagnostic.File != "" && len(locations) < actionSummaryLimit {
				locations = append(locations, output.MarkdownLocation(diagnostic.File, diagnostic.Line, diagnostic.Column))
			}
		}
	}
	if count > 0 {
		fmt.Fprintf(builder, "Unaudited statements: %d\n", count)
		for _, location := range locations {
			fmt.Fprintf(builder, "- %s\n", location)
		}
	}
}

// formatFindingCount renders a singular/plural finding count, e.g. "1 finding" or "2 findings".
func formatFindingCount(count int) string {
	if count == 1 {
		return "1 finding"
	}
	return strconv.Itoa(count) + " findings"
}

// formatStatementIndexes renders 1-based statement indexes as a comma-separated list.
func formatStatementIndexes(indexes []int) string {
	parts := make([]string, 0, len(indexes))
	for _, index := range indexes {
		parts = append(parts, strconv.Itoa(index))
	}
	return strings.Join(parts, ", ")
}
