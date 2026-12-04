// Package mcpapi verifies MCP audit_sql structuredContent and compact text for inline suppressions.
package mcpapi

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAuditSQLInlineSuppressionStructuredAndTextParity(t *testing.T) {
	t.Parallel()

	cfgPath := filepath.Join(t.TempDir(), "policy.yaml")
	cfgBody := "preset: standard\noverrides:\n  ddl.table.comment.require:\n    enabled: true\n"
	if err := os.WriteFile(cfgPath, []byte(cfgBody), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	t.Run("suppressed warning and rejected blocker appear in structuredContent and compact text", func(t *testing.T) {
		sql := `-- deltascope:ignore ddl.table.comment.require reason="legacy table"
CREATE TABLE t1 (id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT, PRIMARY KEY (id));
-- deltascope:ignore dml.where.require reason="full cleanup"
DELETE FROM users;
-- deltascope:ignore ddl.table.comment.require reason="trailing orphan"
`
		res := callAuditSQL(t, map[string]any{
			"sql":         sql,
			"dialect":     "mysql",
			"config_path": cfgPath,
		})
		text := requireAuditToolText(t, res)
		body := requireAuditStructuredMap(t, res)

		if body["verdict"] != "reject" {
			t.Fatalf("structured verdict = %#v, want reject", body["verdict"])
		}
		summary := body["summary"].(map[string]any)
		if summary["suppressed"] != float64(1) || summary["blockers"] != float64(1) {
			t.Fatalf("unexpected structured summary: %#v", summary)
		}
		stmts := body["statements"].([]any)
		stmt0 := stmts[0].(map[string]any)
		suppressed := stmt0["suppressed_findings"].([]any)
		if len(suppressed) != 1 {
			t.Fatalf("expected 1 suppressed_finding on stmt 0, got %#v", suppressed)
		}
		stmt1 := stmts[1].(map[string]any)
		stmt1Rej := stmt1["rejected_suppressions"].([]any)
		if len(stmt1Rej) != 1 || stmt1Rej[0].(map[string]any)["status"] != "blocker_disallowed" {
			t.Fatalf("expected blocker_disallowed on stmt 1, got %#v", stmt1Rej)
		}
		topRej := body["rejected_suppressions"].([]any)
		if len(topRej) != 1 || topRej[0].(map[string]any)["status"] != "orphaned" {
			t.Fatalf("expected orphaned top-level rejection, got %#v", topRej)
		}

		for _, want := range []string{
			"Suppressed: 1",
			"Rejected inline suppressions: 2",
			"[rejected:blocker_disallowed] dml.where.require:",
			"[rejected:orphaned] ddl.table.comment.require:",
		} {
			if !strings.Contains(text, want) {
				t.Fatalf("MCP compact text missing %q:\n%s", want, text)
			}
		}
	})

	t.Run("SQL without directives omits Suppressed and Rejected lines from MCP text", func(t *testing.T) {
		res := callAuditSQL(t, map[string]any{
			"sql":     "DELETE FROM users;",
			"dialect": "mysql",
			"preset":  "safety",
		})
		text := requireAuditToolText(t, res)
		for _, forbidden := range []string{"Suppressed:", "Rejected inline suppressions:"} {
			if strings.Contains(text, forbidden) {
				t.Fatalf("clean MCP text must not contain %q:\n%s", forbidden, text)
			}
		}
	})
}
