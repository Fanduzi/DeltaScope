// Package deltascope verifies public SDK inline SQL suppression reporting.
package deltascope

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAuditInlineSuppressionPublicContract(t *testing.T) {
	t.Parallel()

	cfgPath := filepath.Join(t.TempDir(), "deltascope.yaml")
	cfgBody := `preset: standard
overrides:
  ddl.table.comment.require:
    enabled: true
`
	if err := os.WriteFile(cfgPath, []byte(cfgBody), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	t.Run("warning suppressed and blocker refused by default", func(t *testing.T) {
		sql := `-- deltascope:ignore ddl.table.comment.require reason="legacy schema"
CREATE TABLE t1 (id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT, PRIMARY KEY (id));
-- deltascope:ignore dml.where.require reason="full delete"
DELETE FROM users;
-- deltascope:ignore ddl.table.comment.require reason="orphaned at eof"
`
		res, err := Audit(context.Background(), Request{
			SQL:        sql,
			Dialect:    DialectMySQL,
			ConfigPath: cfgPath,
		})
		if err != nil {
			t.Fatalf("Audit: %v", err)
		}
		if res.Verdict != VerdictReject {
			t.Fatalf("Verdict = %q, want reject", res.Verdict)
		}
		if res.Summary.Blockers != 1 || res.Summary.Warnings != 0 || res.Summary.Suppressed != 1 {
			t.Fatalf("unexpected summary: %+v", res.Summary)
		}
		if len(res.Statements[0].SuppressedFindings) != 1 {
			t.Fatalf("expected 1 suppressed finding on stmt 0, got %+v", res.Statements[0].SuppressedFindings)
		}
		sf := res.Statements[0].SuppressedFindings[0]
		if sf.RuleID != "ddl.table.comment.require" || sf.Level != LevelWarning || sf.Reason != "legacy schema" || sf.Line != 1 {
			t.Fatalf("unexpected public SuppressedFinding: %+v", sf)
		}
		if len(res.Statements[1].RejectedSuppressions) != 1 || res.Statements[1].RejectedSuppressions[0].Status != "blocker_disallowed" {
			t.Fatalf("expected blocker_disallowed on stmt 1, got %+v", res.Statements[1].RejectedSuppressions)
		}
		if len(res.RejectedSuppressions) != 1 || res.RejectedSuppressions[0].Status != "orphaned" || res.RejectedSuppressions[0].Line != 5 {
			t.Fatalf("expected top-level orphaned rejection, got %+v", res.RejectedSuppressions)
		}
	})

	t.Run("SQL without directives omits all suppression JSON fields", func(t *testing.T) {
		res, err := Audit(context.Background(), Request{
			SQL:     "DELETE FROM users;",
			Dialect: DialectMySQL,
			Preset:  "safety",
		})
		if err != nil {
			t.Fatalf("Audit: %v", err)
		}
		raw, err := json.Marshal(res)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		text := string(raw)
		for _, field := range []string{"suppressed", "suppressed_findings", "rejected_suppressions"} {
			if strings.Contains(text, `"`+field+`"`) {
				t.Fatalf("clean SDK JSON unexpectedly included %q: %s", field, text)
			}
		}
	})
}
