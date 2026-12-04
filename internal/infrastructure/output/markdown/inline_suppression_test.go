// Package markdown verifies Markdown rendering of inline suppressions and rejections.
package markdown

import (
	"bytes"
	"strings"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/report"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
)

func TestRenderInlineSuppressionsAndRejections(t *testing.T) {
	t.Parallel()

	result := report.Aggregate([]report.StatementResult{{
		Index:  0,
		Kind:   "ddl",
		RawSQL: "CREATE TABLE t1 (id BIGINT PRIMARY KEY);",
		SuppressedFindings: []report.SuppressedFinding{{
			RuleID:  "ddl.table.comment.require",
			Level:   rule.LevelWarning,
			Message: "table t1 is missing a comment",
			Reason:  "legacy table",
			Line:    1,
		}},
		RejectedSuppressions: []report.RejectedSuppression{{
			RuleID:  "dml.where.require",
			Status:  "blocker_disallowed",
			Message: "blocker findings cannot be suppressed inline under current policy",
			Line:    2,
		}},
	}}, nil)
	result.RejectedSuppressions = []report.RejectedSuppression{{
		RuleID:  "ddl.column.comment.require",
		Status:  "orphaned",
		Message: "inline suppression directive is not attached to a following SQL statement",
		Line:    5,
	}}

	rendered, err := Render(result)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	text := string(rendered)

	for _, want := range []string{
		"- Notices: 0\n- Suppressed: 1\n\n",
		"### Suppressed Findings\n\n- [suppressed warning] `ddl.table.comment.require`: table t1 is missing a comment (reason: legacy table)\n",
		"### Rejected Inline Suppressions\n\n- [blocker_disallowed] `dml.where.require`: blocker findings cannot be suppressed inline under current policy (line 2)\n",
		"## Rejected Inline Suppressions\n\n- [orphaned] `ddl.column.comment.require`: inline suppression directive is not attached to a following SQL statement (line 5)\n",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("markdown output missing %q\ngot:\n%s", want, text)
		}
	}
}

func TestRenderOmitsSuppressionSectionsWhenEmpty(t *testing.T) {
	t.Parallel()

	result := report.Aggregate([]report.StatementResult{{
		Index:  0,
		Kind:   "dml",
		RawSQL: "DELETE FROM users;",
		Findings: []rule.Finding{{
			RuleID:  "dml.where.require",
			Level:   rule.LevelBlocker,
			Message: "WHERE clause required",
		}},
	}}, nil)

	out1, err := Render(result)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	text := string(out1)
	for _, forbidden := range []string{"- Suppressed:", "Suppressed Findings", "Rejected Inline Suppressions"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("non-suppressed markdown must not contain %q\ngot:\n%s", forbidden, text)
		}
	}

	// Deterministic byte-identical rendering.
	out2, err := Render(result)
	if err != nil {
		t.Fatalf("Render second pass: %v", err)
	}
	if !bytes.Equal(out1, out2) {
		t.Fatal("markdown rendering was not byte-identical")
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
			Reason:  "line one\r\nline two\rline three",
			Line:    1,
		}},
	}}, nil)

	rendered, err := Render(result)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if !strings.Contains(string(rendered), "(reason: line one line two line three)\n") {
		t.Fatalf("expected multiline reason normalized onto one line, got:\n%s", string(rendered))
	}
}
