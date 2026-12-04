// Package githubsummary verifies GitHub step summary rendering of inline suppressions.
package githubsummary

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/report"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
)

func TestRenderInlineSuppressionsBoundedAndNoRawSQL(t *testing.T) {
	t.Parallel()

	suppressed := make([]report.SuppressedFinding, 0, 12)
	for i := 1; i <= 12; i++ {
		suppressed = append(suppressed, report.SuppressedFinding{
			RuleID:  "ddl.column.comment.require",
			Level:   rule.LevelWarning,
			Message: fmt.Sprintf("column c%d missing comment", i),
			Reason:  fmt.Sprintf("legacy reason %d", i),
			Line:    1,
		})
	}
	result := report.Aggregate([]report.StatementResult{{
		Index:              0,
		Kind:               "ddl",
		RawSQL:             "CREATE TABLE secret_raw_sql_should_not_appear (id INT);",
		SuppressedFindings: suppressed,
		RejectedSuppressions: []report.RejectedSuppression{{
			Status:  "invalid_syntax",
			Message: "invalid inline suppression directive syntax",
			Line:    2,
		}},
	}}, nil)
	result.RejectedSuppressions = []report.RejectedSuppression{{
		RuleID:  "ddl.table.comment.require",
		Status:  "orphaned",
		Message: "inline suppression directive is not attached to a following SQL statement",
		Line:    9,
	}}

	rendered, err := Render(result)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	text := string(rendered)

	for _, want := range []string{
		"| Suppressed | 12 |",
		"## Suppressed Findings",
		"- [suppressed warning] `ddl.column.comment.require` (statement 1): legacy reason 1",
		"Showing 10 of 12 suppressed findings.",
		"Rejected inline suppressions: 2",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("github summary missing %q\ngot:\n%s", want, text)
		}
	}
	if strings.Contains(text, "secret_raw_sql_should_not_appear") {
		t.Fatalf("github summary leaked raw SQL:\n%s", text)
	}
	if strings.Contains(text, "legacy reason 11") {
		t.Fatalf("github summary did not bound suppressed list at 10:\n%s", text)
	}
}

func TestRenderOmitsSuppressionOutputWhenAbsent(t *testing.T) {
	t.Parallel()

	result := report.Aggregate([]report.StatementResult{{
		Index: 0,
		Kind:  "ddl",
	}}, nil)

	rendered, err := Render(result)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	text := string(rendered)
	for _, forbidden := range []string{"| Suppressed |", "Suppressed Findings", "Rejected inline suppressions"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("clean github summary must not contain %q\ngot:\n%s", forbidden, text)
		}
	}
}

func TestRenderSanitizesMultilineSuppressedReason(t *testing.T) {
	t.Parallel()

	result := report.Aggregate([]report.StatementResult{{
		Index: 0,
		Kind:  "ddl",
		SuppressedFindings: []report.SuppressedFinding{{
			RuleID:  "ddl.table.comment.require",
			Level:   rule.LevelWarning,
			Message: "table t1 is missing a comment",
			Reason:  "part one\r\npart two\npart three",
			Line:    1,
		}},
	}}, nil)

	rendered, err := Render(result)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if !strings.Contains(string(rendered), "- [suppressed warning] `ddl.table.comment.require` (statement 1): part one part two part three\n") {
		t.Fatalf("expected multiline reason normalized onto one line, got:\n%s", string(rendered))
	}
}
