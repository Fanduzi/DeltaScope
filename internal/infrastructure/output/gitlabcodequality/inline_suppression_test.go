// Package gitlabcodequality verifies that inline-suppressed findings do not emit Code Quality issues.
package gitlabcodequality

import (
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/report"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
)

func TestRenderSkipsSuppressedFindings(t *testing.T) {
	t.Parallel()

	result := report.Aggregate([]report.StatementResult{{
		Index: 0,
		Kind:  "ddl",
		SuppressedFindings: []report.SuppressedFinding{{
			RuleID:  "ddl.table.comment.require",
			Level:   rule.LevelWarning,
			Message: "table missing comment",
			Reason:  "legacy table",
			Line:    1,
		}},
	}}, nil)

	out, err := Render(result, Options{Path: "migrations/001.sql"})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if string(out) != "[]" {
		t.Fatalf("suppressed findings must not emit GitLab Code Quality issues, got %s", string(out))
	}
}
