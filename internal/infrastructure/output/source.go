package output

import (
	"fmt"
	"strings"

	"github.com/Fanduzi/DeltaScope/internal/domain/report"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
)

// FindingLocation returns a finding's location with its enclosing file as a fallback.
func FindingLocation(finding rule.Finding, stmt report.StatementResult) *rule.Location {
	if stmt.File == "" {
		return finding.Location
	}
	if finding.Location == nil {
		return &rule.Location{File: stmt.File, Line: stmt.Line, Column: stmt.Column}
	}
	if finding.Location.File != "" {
		return finding.Location
	}
	location := *finding.Location
	location.File = stmt.File
	return &location
}

var pathLineBreaks = strings.NewReplacer("\r", `\r`, "\n", `\n`)

// SingleLinePath escapes line breaks in a path for line-oriented output.
func SingleLinePath(path string) string {
	return pathLineBreaks.Replace(path)
}

// MarkdownLocation formats a source location as an inline code span.
func MarkdownLocation(path string, line, column int) string {
	path = SingleLinePath(path)
	if line > 0 {
		path = fmt.Sprintf("%s:%d", path, line)
		if column > 0 {
			path = fmt.Sprintf("%s:%d", path, column)
		}
	}
	return MarkdownCodeSpan(path)
}

// WriteFileSummary renders the selected file rows, with an overflow note when capped.
func WriteFileSummary(builder *strings.Builder, result report.Result, limit int) {
	if len(result.Files) == 0 {
		return
	}
	limit = min(max(limit, 0), len(result.Files))
	builder.WriteString("## Files\n\n| Path | Verdict | Statements | Blockers | Warnings | Notices |")
	if result.Summary.Suppressed > 0 {
		builder.WriteString(" Suppressed |")
	}
	builder.WriteString("\n| --- | --- | ---: | ---: | ---: | ---: |")
	if result.Summary.Suppressed > 0 {
		builder.WriteString(" ---: |")
	}
	builder.WriteByte('\n')
	for _, file := range result.Files[:limit] {
		path := strings.ReplaceAll(SingleLinePath(file.Path), "|", `\|`)
		fmt.Fprintf(builder, "| %s | %s | %d | %d | %d | %d |", MarkdownCodeSpan(path), file.Verdict,
			file.Summary.Statements, file.Summary.Blockers, file.Summary.Warnings, file.Summary.Notices)
		if result.Summary.Suppressed > 0 {
			fmt.Fprintf(builder, " %d |", file.Summary.Suppressed)
		}
		builder.WriteByte('\n')
	}
	if limit < len(result.Files) {
		fmt.Fprintf(builder, "\nShowing %d of %d files.\n", limit, len(result.Files))
	}
	builder.WriteByte('\n')
}

// MarkdownCodeSpan wraps text with a delimiter longer than any embedded backtick run.
func MarkdownCodeSpan(value string) string {
	longest, current := 0, 0
	for _, r := range value {
		if r == '`' {
			current++
			longest = max(longest, current)
		} else {
			current = 0
		}
	}
	delimiter := strings.Repeat("`", longest+1)
	if strings.HasPrefix(value, "`") || strings.HasSuffix(value, "`") ||
		(len(value) >= 2 && strings.HasPrefix(value, " ") && strings.HasSuffix(value, " ") && strings.Trim(value, " ") != "") {
		return delimiter + " " + value + " " + delimiter
	}
	return delimiter + value + delimiter
}
