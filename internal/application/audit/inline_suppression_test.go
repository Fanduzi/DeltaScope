// Package audit verifies structured inline SQL suppression parsing and fail-closed application.
package audit

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/report"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func writeInlineConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "deltascope.yaml")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

func TestParseInlineSuppressionCommentSyntax(t *testing.T) {
	t.Parallel()

	t.Run("non-directive regular comments are ignored", func(t *testing.T) {
		for _, comment := range []string{
			" ordinary SQL comment",
			" deltascope:ignored ddl.table.comment.require reason=\"not a directive\"",
			" see deltascope:ignore documentation",
			"",
		} {
			items, isDir := parseInlineSuppressionComment(comment, 1)
			if isDir || len(items) != 0 {
				t.Fatalf("comment %q: got isDir=%v items=%+v, want false/empty", comment, isDir, items)
			}
		}
	})

	t.Run("valid canonical forms", func(t *testing.T) {
		long200 := strings.Repeat("中", 200)
		cases := []struct {
			name        string
			comment     string
			wantRuleIDs []string
			wantReason  string
		}{
			{
				name:        "single rule",
				comment:     ` deltascope:ignore ddl.table.comment.require reason="legacy migration"`,
				wantRuleIDs: []string{"ddl.table.comment.require"},
				wantReason:  "legacy migration",
			},
			{
				name:        "case-insensitive keyword",
				comment:     ` DELTASCOPE:IGNORE ddl.table.comment.require reason="mixed case"`,
				wantRuleIDs: []string{"ddl.table.comment.require"},
				wantReason:  "mixed case",
			},
			{
				name:        "comma-separated rule IDs",
				comment:     ` deltascope:ignore ddl.table.comment.require, ddl.column.comment.require reason="legacy schema"`,
				wantRuleIDs: []string{"ddl.table.comment.require", "ddl.column.comment.require"},
				wantReason:  "legacy schema",
			},
			{
				name:        "space-separated rule IDs",
				comment:     ` deltascope:ignore ddl.table.comment.require ddl.column.comment.require reason="space separated"`,
				wantRuleIDs: []string{"ddl.table.comment.require", "ddl.column.comment.require"},
				wantReason:  "space separated",
			},
			{
				name:        "escaped quote and backslash in reason",
				comment:     ` deltascope:ignore ddl.table.comment.require reason="ticket \"DB-42\" \\ legacy"   `,
				wantRuleIDs: []string{"ddl.table.comment.require"},
				wantReason:  `ticket "DB-42" \ legacy`,
			},
			{
				name:        "exactly 200 Unicode runes accepted",
				comment:     ` deltascope:ignore ddl.table.comment.require reason="` + long200 + `"`,
				wantRuleIDs: []string{"ddl.table.comment.require"},
				wantReason:  long200,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				items, isDir := parseInlineSuppressionComment(tc.comment, 3)
				if !isDir {
					t.Fatalf("expected directive match for %q", tc.comment)
				}
				if len(items) != len(tc.wantRuleIDs) {
					t.Fatalf("got %d items (%+v), want %d", len(items), items, len(tc.wantRuleIDs))
				}
				for i, wantID := range tc.wantRuleIDs {
					if items[i].directive == nil || items[i].rejection != nil {
						t.Fatalf("item %d: expected directive, got %+v", i, items[i])
					}
					if items[i].directive.RuleID != wantID {
						t.Fatalf("item %d RuleID = %q, want %q", i, items[i].directive.RuleID, wantID)
					}
					if items[i].directive.Reason != tc.wantReason {
						t.Fatalf("item %d Reason = %q, want %q", i, items[i].directive.Reason, tc.wantReason)
					}
					if items[i].directive.Line != 3 {
						t.Fatalf("item %d Line = %d, want 3", i, items[i].directive.Line)
					}
				}
			})
		}
	})

	t.Run("malformed and wildcard forms fail closed with invalid_syntax", func(t *testing.T) {
		long201 := strings.Repeat("中", 201)
		badComments := map[string]string{
			"bare keyword":                ` deltascope:ignore`,
			"colon after keyword":         ` deltascope:ignore: ddl.table.comment.require reason="x"`,
			"missing rule IDs":            ` deltascope:ignore reason="no rule"`,
			"missing reason":              ` deltascope:ignore ddl.table.comment.require`,
			"empty reason":                ` deltascope:ignore ddl.table.comment.require reason=""`,
			"whitespace-only reason":      ` deltascope:ignore ddl.table.comment.require reason="   \t  "`,
			"unquoted reason":             ` deltascope:ignore ddl.table.comment.require reason=legacy`,
			"single-quoted reason":        ` deltascope:ignore ddl.table.comment.require reason='legacy'`,
			"unclosed quote":              ` deltascope:ignore ddl.table.comment.require reason="unclosed`,
			"unclosed escaped quote":      ` deltascope:ignore ddl.table.comment.require reason="unclosed\"`,
			"unsupported escape sequence": ` deltascope:ignore ddl.table.comment.require reason="bad\nescape"`,
			"reason exceeds 200 runes":    ` deltascope:ignore ddl.table.comment.require reason="` + long201 + `"`,
			"trailing tokens":             ` deltascope:ignore ddl.table.comment.require reason="ok" extra`,
			"wildcard star":               ` deltascope:ignore * reason="suppress everything"`,
			"wildcard all lowercase":      ` deltascope:ignore all reason="suppress all"`,
			"wildcard ALL uppercase":      ` deltascope:ignore ALL reason="suppress all"`,
			"wildcard prefix":             ` deltascope:ignore ddl.* reason="suppress ddl"`,
			"wildcard mixed with valid":   ` deltascope:ignore ddl.table.comment.require, ddl.* reason="mixed"`,
			"leading comma":               ` deltascope:ignore , ddl.table.comment.require reason="bad"`,
			"trailing comma":              ` deltascope:ignore ddl.table.comment.require, reason="bad"`,
			"double comma":                ` deltascope:ignore ddl.table.comment.require,, ddl.column.comment.require reason="bad"`,
			"uppercase REASON=":           ` deltascope:ignore ddl.table.comment.require REASON="bad"`,
		}
		for name, comment := range badComments {
			t.Run(name, func(t *testing.T) {
				items, isDir := parseInlineSuppressionComment(comment, 7)
				if !isDir {
					t.Fatalf("expected directive attempt for %q", comment)
				}
				if len(items) != 1 || items[0].rejection == nil || items[0].directive != nil {
					t.Fatalf("expected single syntax rejection, got %+v", items)
				}
				rej := items[0].rejection
				if rej.Status != suppressionStatusInvalidSyntax || rej.RuleID != "" || rej.Line != 7 {
					t.Fatalf("unexpected rejection: %+v", rej)
				}
				if rej.Message != suppressionMsgInvalidSyntax {
					t.Fatalf("unexpected fixed message: %q", rej.Message)
				}
			})
		}
	})
}

func TestAuditInlineSuppressionWarningAndNoticeAcrossMySQLAndTiDB(t *testing.T) {
	t.Parallel()

	// Use standard preset (where dml.limit.forbid is a warning) and configure
	// dml.order_by.forbid as a notice so both warning and notice inline
	// suppressions transition Verdict cleanly from review -> pass without
	// unrelated offline EvidenceGaps.
	cfgPath := writeInlineConfig(t, `
preset: standard
overrides:
  dml.order_by.forbid:
    level: notice
`)

	sql := `
-- regular header comment
-- deltascope:ignore dml.limit.forbid reason="bounded batch update"

# mysql hash comment does not break attachment
UPDATE users SET email = 'a@b.com' WHERE id = 1 LIMIT 1;

/* block comment does not break attachment */
-- DELTASCOPE:IGNORE dml.order_by.forbid reason="deterministic update order"
UPDATE users SET email = 'b@b.com' WHERE id = 2 ORDER BY id;
`

	for _, dialect := range []spec.Dialect{spec.DialectMySQL, spec.DialectTiDB} {
		t.Run(string(dialect), func(t *testing.T) {
			t.Parallel()
			res, err := AuditSQL(context.Background(), Request{
				SQL:        sql,
				Dialect:    dialect,
				ConfigPath: cfgPath,
			})
			if err != nil {
				t.Fatalf("AuditSQL(%s): %v", dialect, err)
			}
			if res.Verdict != report.VerdictPass {
				t.Fatalf("Verdict = %q, want pass (statements=%+v)", res.Verdict, res.Statements)
			}
			if res.Summary.Blockers != 0 || res.Summary.Warnings != 0 || res.Summary.Notices != 0 {
				t.Fatalf("expected zero active findings, got summary=%+v", res.Summary)
			}
			if res.Summary.Suppressed != 2 {
				t.Fatalf("Summary.Suppressed = %d, want 2", res.Summary.Suppressed)
			}
			if res.Explanation != nil {
				t.Fatalf("expected nil Result.Explanation after all findings suppressed, got %+v", res.Explanation)
			}
			if len(res.Statements) != 2 {
				t.Fatalf("expected 2 statements, got %d", len(res.Statements))
			}

			stmt0 := res.Statements[0]
			if len(stmt0.Findings) != 0 {
				t.Fatalf("stmt0 expected no active findings, got %+v", stmt0.Findings)
			}
			if len(stmt0.SuppressedFindings) != 1 {
				t.Fatalf("stmt0 expected 1 suppressed finding, got %+v", stmt0.SuppressedFindings)
			}
			sf0 := stmt0.SuppressedFindings[0]
			if sf0.RuleID != "dml.limit.forbid" || sf0.Level != rule.LevelWarning || sf0.Reason != "bounded batch update" || sf0.Line != 3 {
				t.Fatalf("unexpected stmt0 suppressed finding: %+v", sf0)
			}

			stmt1 := res.Statements[1]
			if len(stmt1.Findings) != 0 {
				t.Fatalf("stmt1 expected no active findings, got %+v", stmt1.Findings)
			}
			if len(stmt1.SuppressedFindings) != 1 {
				t.Fatalf("stmt1 expected 1 suppressed finding, got %+v", stmt1.SuppressedFindings)
			}
			sf1 := stmt1.SuppressedFindings[0]
			if sf1.RuleID != "dml.order_by.forbid" || sf1.Level != rule.LevelNotice || sf1.Reason != "deterministic update order" || sf1.Line != 9 {
				t.Fatalf("unexpected stmt1 suppressed finding: %+v", sf1)
			}
		})
	}
}

func TestAuditInlineSuppressionBlockerDefaultRefusalAndPolicyOptIn(t *testing.T) {
	t.Parallel()

	sql := "-- deltascope:ignore dml.where.require reason=\"controlled full table purge\"\nDELETE FROM users;\n"

	t.Run("default policy refuses blocker suppression and keeps reject verdict", func(t *testing.T) {
		res, err := AuditSQL(context.Background(), Request{
			SQL:     sql,
			Dialect: spec.DialectMySQL,
			Preset:  "safety",
		})
		if err != nil {
			t.Fatalf("AuditSQL: %v", err)
		}
		if res.Verdict != report.VerdictReject {
			t.Fatalf("Verdict = %q, want reject", res.Verdict)
		}
		if res.Summary.Blockers != 1 || res.Summary.Suppressed != 0 {
			t.Fatalf("unexpected summary: %+v", res.Summary)
		}
		stmt := res.Statements[0]
		if len(stmt.Findings) != 1 || stmt.Findings[0].RuleID != "dml.where.require" {
			t.Fatalf("expected active blocker finding, got %+v", stmt.Findings)
		}
		if len(stmt.SuppressedFindings) != 0 {
			t.Fatalf("expected zero suppressed findings, got %+v", stmt.SuppressedFindings)
		}
		if len(stmt.RejectedSuppressions) != 1 {
			t.Fatalf("expected 1 rejected suppression, got %+v", stmt.RejectedSuppressions)
		}
		rej := stmt.RejectedSuppressions[0]
		if rej.RuleID != "dml.where.require" || rej.Status != "blocker_disallowed" || rej.Line != 1 ||
			rej.Message != "blocker findings cannot be suppressed inline under current policy" {
			t.Fatalf("unexpected rejected suppression: %+v", rej)
		}
	})

	t.Run("allow_blocker: true permits blocker suppression", func(t *testing.T) {
		cfgPath := writeInlineConfig(t, `
preset: safety
inline_suppression:
  allow_blocker: true
`)
		res, err := AuditSQL(context.Background(), Request{
			SQL:        sql,
			Dialect:    spec.DialectMySQL,
			ConfigPath: cfgPath,
		})
		if err != nil {
			t.Fatalf("AuditSQL: %v", err)
		}
		if res.Verdict != report.VerdictPass {
			t.Fatalf("Verdict = %q, want pass", res.Verdict)
		}
		if res.Summary.Blockers != 0 || res.Summary.Suppressed != 1 {
			t.Fatalf("unexpected summary: %+v", res.Summary)
		}
		stmt := res.Statements[0]
		if len(stmt.Findings) != 0 || len(stmt.RejectedSuppressions) != 0 {
			t.Fatalf("expected clean suppression, findings=%+v rejected=%+v", stmt.Findings, stmt.RejectedSuppressions)
		}
		if len(stmt.SuppressedFindings) != 1 || stmt.SuppressedFindings[0].RuleID != "dml.where.require" || stmt.SuppressedFindings[0].Level != rule.LevelBlocker {
			t.Fatalf("unexpected suppressed findings: %+v", stmt.SuppressedFindings)
		}
	})

	t.Run("policy level override to warning allows inline suppression under default allow_blocker=false", func(t *testing.T) {
		cfgPath := writeInlineConfig(t, `
preset: safety
overrides:
  dml.where.require:
    level: warning
`)
		res, err := AuditSQL(context.Background(), Request{
			SQL:        sql,
			Dialect:    spec.DialectMySQL,
			ConfigPath: cfgPath,
		})
		if err != nil {
			t.Fatalf("AuditSQL: %v", err)
		}
		if res.Verdict != report.VerdictPass || res.Summary.Suppressed != 1 {
			t.Fatalf("expected downgraded warning to be suppressed cleanly, verdict=%q summary=%+v", res.Verdict, res.Summary)
		}
	})
}

func TestAuditInlineSuppressionPolicyDisabled(t *testing.T) {
	t.Parallel()

	cfgPath := writeInlineConfig(t, `
preset: standard
inline_suppression:
  enabled: false
  allow_blocker: true
overrides:
  ddl.table.comment.require:
    enabled: true
`)

	secretReason := "SECRET_TOKEN_SHOULD_NOT_ECHO"
	sql := "-- deltascope:ignore ddl.table.comment.require reason=\"" + secretReason + "\"\nCREATE TABLE t1 (id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT, PRIMARY KEY (id));\n"

	res, err := AuditSQL(context.Background(), Request{
		SQL:        sql,
		Dialect:    spec.DialectMySQL,
		ConfigPath: cfgPath,
	})
	if err != nil {
		t.Fatalf("AuditSQL: %v", err)
	}
	if res.Verdict != report.VerdictReview {
		t.Fatalf("Verdict = %q, want review", res.Verdict)
	}
	if res.Summary.Warnings != 1 || res.Summary.Suppressed != 0 {
		t.Fatalf("unexpected summary: %+v", res.Summary)
	}
	stmt := res.Statements[0]
	if len(stmt.RejectedSuppressions) != 1 {
		t.Fatalf("expected 1 disabled rejection, got %+v", stmt.RejectedSuppressions)
	}
	rej := stmt.RejectedSuppressions[0]
	if rej.RuleID != "ddl.table.comment.require" || rej.Status != "disabled" || rej.Line != 1 ||
		rej.Message != "inline suppression is disabled by policy" {
		t.Fatalf("unexpected disabled rejection: %+v", rej)
	}
	if strings.Contains(rej.Message, secretReason) {
		t.Fatalf("disabled rejection echoed raw reason: %q", rej.Message)
	}

	t.Run("enabled false overrides allow_blocker true for blocker findings", func(t *testing.T) {
		blockerSQL := "-- deltascope:ignore dml.where.require reason=\"should stay active\"\nDELETE FROM users;\n"
		res, err := AuditSQL(context.Background(), Request{
			SQL:        blockerSQL,
			Dialect:    spec.DialectMySQL,
			ConfigPath: cfgPath,
		})
		if err != nil {
			t.Fatalf("AuditSQL: %v", err)
		}
		if res.Verdict != report.VerdictReject || res.Summary.Blockers != 1 || res.Summary.Suppressed != 0 {
			t.Fatalf("expected active blocker under enabled=false, verdict=%q summary=%+v", res.Verdict, res.Summary)
		}
		if len(res.Statements[0].RejectedSuppressions) != 1 ||
			res.Statements[0].RejectedSuppressions[0].Status != "disabled" ||
			res.Statements[0].RejectedSuppressions[0].RuleID != "dml.where.require" {
			t.Fatalf("expected disabled rejection for blocker, got %+v", res.Statements[0].RejectedSuppressions)
		}
	})

	t.Run("enabled false reports disabled for orphaned valid directive and unknown_rule for unknown orphan", func(t *testing.T) {
		orphanSQL := "-- deltascope:ignore dml.limit.forbid reason=\"orphan while disabled\"\n-- deltascope:ignore ddl.no.such.rule reason=\"unknown orphan\"\n"
		res, err := AuditSQL(context.Background(), Request{
			SQL:        orphanSQL,
			Dialect:    spec.DialectMySQL,
			ConfigPath: cfgPath,
		})
		if err != nil {
			t.Fatalf("AuditSQL: %v", err)
		}
		if len(res.RejectedSuppressions) != 2 {
			t.Fatalf("expected 2 top-level rejections, got %+v", res.RejectedSuppressions)
		}
		if res.RejectedSuppressions[0].Status != "disabled" || res.RejectedSuppressions[0].RuleID != "dml.limit.forbid" {
			t.Fatalf("expected disabled for valid orphaned directive under enabled=false, got %+v", res.RejectedSuppressions[0])
		}
		if res.RejectedSuppressions[1].Status != "unknown_rule" || res.RejectedSuppressions[1].RuleID != "ddl.no.such.rule" {
			t.Fatalf("expected unknown_rule for unknown orphaned directive, got %+v", res.RejectedSuppressions[1])
		}
	})
}

func TestAuditInlineSuppressionDuplicateFirstWinsAndUnknownRule(t *testing.T) {
	t.Parallel()

	sql := `
-- deltascope:ignore dml.limit.forbid, ddl.no.such.rule reason="first reason wins"
-- deltascope:ignore dml.limit.forbid reason="second reason ignored"
UPDATE users SET email = 'a@b.com' WHERE id = 1 LIMIT 1;
`
	res, err := AuditSQL(context.Background(), Request{
		SQL:     sql,
		Dialect: spec.DialectMySQL,
		Preset:  "standard",
	})
	if err != nil {
		t.Fatalf("AuditSQL: %v", err)
	}
	if res.Verdict != report.VerdictPass || res.Summary.Suppressed != 1 {
		t.Fatalf("unexpected verdict=%q summary=%+v", res.Verdict, res.Summary)
	}
	stmt := res.Statements[0]
	if len(stmt.SuppressedFindings) != 1 {
		t.Fatalf("expected 1 suppressed finding, got %+v", stmt.SuppressedFindings)
	}
	if stmt.SuppressedFindings[0].Reason != "first reason wins" || stmt.SuppressedFindings[0].Line != 2 {
		t.Fatalf("expected deterministic first-wins reason/line, got %+v", stmt.SuppressedFindings[0])
	}
	if len(stmt.RejectedSuppressions) != 1 {
		t.Fatalf("expected 1 unknown_rule rejection, got %+v", stmt.RejectedSuppressions)
	}
	rej := stmt.RejectedSuppressions[0]
	if rej.RuleID != "ddl.no.such.rule" || rej.Status != "unknown_rule" || rej.Line != 2 {
		t.Fatalf("unexpected unknown_rule rejection: %+v", rej)
	}
}

func TestAuditInlineSuppressionOrphanedAndCommentOnlyChunks(t *testing.T) {
	t.Parallel()

	t.Run("trailing orphaned valid and malformed directives at EOF", func(t *testing.T) {
		sql := `CREATE TABLE t1 (id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT, PRIMARY KEY (id)) COMMENT='ok';
-- deltascope:ignore ddl.table.comment.require reason="trailing orphan"
-- deltascope:ignore * reason="bad orphan"
`
		res, err := AuditSQL(context.Background(), Request{
			SQL:     sql,
			Dialect: spec.DialectMySQL,
			Preset:  "safety",
		})
		if err != nil {
			t.Fatalf("AuditSQL: %v", err)
		}
		if len(res.RejectedSuppressions) != 2 {
			t.Fatalf("expected 2 top-level rejected suppressions, got %+v", res.RejectedSuppressions)
		}
		if res.RejectedSuppressions[0].Status != "orphaned" ||
			res.RejectedSuppressions[0].RuleID != "ddl.table.comment.require" ||
			res.RejectedSuppressions[0].Line != 2 ||
			res.RejectedSuppressions[0].Message != "inline suppression directive is not attached to a following SQL statement" {
			t.Fatalf("unexpected orphaned rejection: %+v", res.RejectedSuppressions[0])
		}
		if res.RejectedSuppressions[1].Status != "invalid_syntax" ||
			res.RejectedSuppressions[1].RuleID != "" ||
			res.RejectedSuppressions[1].Line != 3 {
			t.Fatalf("unexpected malformed orphan rejection: %+v", res.RejectedSuppressions[1])
		}
	})

	t.Run("directive before standalone semicolon is orphaned and does not attach to next statement", func(t *testing.T) {
		cfgPath := writeInlineConfig(t, `
preset: standard
overrides:
  ddl.table.comment.require:
    enabled: true
`)
		sql := `-- deltascope:ignore ddl.table.comment.require reason="detached by semicolon"
;
CREATE TABLE t1 (id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT, PRIMARY KEY (id));
`
		res, err := AuditSQL(context.Background(), Request{
			SQL:        sql,
			Dialect:    spec.DialectMySQL,
			ConfigPath: cfgPath,
		})
		if err != nil {
			t.Fatalf("AuditSQL: %v", err)
		}
		if res.Summary.Warnings != 1 || res.Summary.Suppressed != 0 {
			t.Fatalf("directive separated by semicolon must not suppress next statement: summary=%+v", res.Summary)
		}
		if len(res.RejectedSuppressions) != 1 || res.RejectedSuppressions[0].Status != "orphaned" {
			t.Fatalf("expected 1 orphaned rejection, got %+v", res.RejectedSuppressions)
		}
	})

	t.Run("comment-only SQL with orphaned directive", func(t *testing.T) {
		sql := "-- deltascope:ignore ddl.table.comment.require reason=\"only a comment\"\n"
		res, err := AuditSQL(context.Background(), Request{
			SQL:     sql,
			Dialect: spec.DialectMySQL,
		})
		if err != nil {
			t.Fatalf("AuditSQL: %v", err)
		}
		if res.Summary.Statements != 0 {
			t.Fatalf("expected 0 statements, got %+v", res.Summary)
		}
		if len(res.RejectedSuppressions) != 1 || res.RejectedSuppressions[0].Status != "orphaned" {
			t.Fatalf("expected 1 orphaned rejection, got %+v", res.RejectedSuppressions)
		}
	})

	t.Run("orphaned directive with unknown rule reports unknown_rule", func(t *testing.T) {
		sql := "CREATE TABLE t1 (id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT, PRIMARY KEY (id)) COMMENT='ok';\n-- deltascope:ignore example_private_marker reason=\"orphan unknown\"\n"
		res, err := AuditSQL(context.Background(), Request{
			SQL:     sql,
			Dialect: spec.DialectMySQL,
			Preset:  "safety",
		})
		if err != nil {
			t.Fatalf("AuditSQL: %v", err)
		}
		if len(res.RejectedSuppressions) != 1 ||
			res.RejectedSuppressions[0].Status != "unknown_rule" ||
			res.RejectedSuppressions[0].RuleID != "example_private_marker" {
			t.Fatalf("expected unknown_rule for unknown orphaned directive, got %+v", res.RejectedSuppressions)
		}
	})

	t.Run("embedded CR inside reason is rejected as invalid_syntax", func(t *testing.T) {
		sql := "-- deltascope:ignore dml.limit.forbid reason=\"line1\rline2\"\nUPDATE users SET email = 'a@b.com' WHERE id = 1 LIMIT 1;\n"
		res, err := AuditSQL(context.Background(), Request{
			SQL:     sql,
			Dialect: spec.DialectMySQL,
			Preset:  "standard",
		})
		if err != nil {
			t.Fatalf("AuditSQL: %v", err)
		}
		if res.Summary.Warnings != 1 || res.Summary.Suppressed != 0 {
			t.Fatalf("expected warning to remain active on CR in reason, summary=%+v", res.Summary)
		}
		if len(res.Statements[0].RejectedSuppressions) != 1 || res.Statements[0].RejectedSuppressions[0].Status != "invalid_syntax" {
			t.Fatalf("expected invalid_syntax for embedded CR, got %+v", res.Statements[0].RejectedSuppressions)
		}
	})

	t.Run("MySQL double-dash without space is a parser error", func(t *testing.T) {
		sql := "--deltascope:ignore dml.limit.forbid reason=\"missing space\"\nUPDATE users SET email = 'a@b.com' WHERE id = 1 LIMIT 1;\n"
		res, err := AuditSQL(context.Background(), Request{
			SQL:     sql,
			Dialect: spec.DialectMySQL,
			Preset:  "standard",
		})
		if err == nil {
			t.Fatal("expected parser error for MySQL -- without whitespace")
		}
		if len(res.Diagnostics) == 0 || res.Diagnostics[0].Classification != spec.DiagnosticParserError {
			t.Fatalf("expected parser_error diagnostic, got %+v", res.Diagnostics)
		}
		if res.Summary.Suppressed != 0 {
			t.Fatalf("expected 0 suppressed findings, got %d", res.Summary.Suppressed)
		}
	})
}

func TestAuditInlineSuppressionImmunityInsideLiteralsBlockCommentsAndBody(t *testing.T) {
	t.Parallel()

	cfgPath := writeInlineConfig(t, `
preset: standard
inline_suppression:
  allow_blocker: true
overrides:
  ddl.table.comment.require:
    enabled: true
`)

	cases := map[string]struct {
		sql          string
		wantRuleID   string
		wantFindings int
	}{
		"inside string literal": {
			sql:          "UPDATE users SET note = '-- deltascope:ignore dml.where.require reason=\"in literal\"';",
			wantRuleID:   "dml.where.require",
			wantFindings: 1,
		},
		"inside leading block comment": {
			sql:          "/*\n-- deltascope:ignore ddl.table.comment.require reason=\"in block comment\"\n*/\nCREATE TABLE t1 (id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT, PRIMARY KEY (id));",
			wantRuleID:   "ddl.table.comment.require",
			wantFindings: 1,
		},
		"mid-statement comment inside body": {
			sql:          "CREATE TABLE t1 (\n  -- deltascope:ignore ddl.table.comment.require reason=\"in body\"\n  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,\n  PRIMARY KEY (id)\n);",
			wantRuleID:   "ddl.table.comment.require",
			wantFindings: 1,
		},
		"inside backtick quoted identifier": {
			sql:          "CREATE TABLE `-- deltascope:ignore ddl.table.comment.require reason=\"quoted\"` (id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT, PRIMARY KEY (id));",
			wantRuleID:   "ddl.table.comment.require",
			wantFindings: 1,
		},
		"inside stored routine body before DELETE": {
			sql:          "CREATE PROCEDURE cleanup_users()\nBEGIN\n  -- deltascope:ignore dml.where.require reason=\"inside procedure body\"\n  DELETE FROM users;\nEND;",
			wantRuleID:   "dml.where.require",
			wantFindings: 1,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			res, err := AuditSQL(context.Background(), Request{
				SQL:        tc.sql,
				Dialect:    spec.DialectMySQL,
				ConfigPath: cfgPath,
			})
			if err != nil {
				t.Fatalf("AuditSQL: %v", err)
			}
			if res.Summary.Suppressed != 0 {
				t.Fatalf("expected 0 suppressed findings, got %+v", res.Statements)
			}
			if len(res.RejectedSuppressions) != 0 || len(res.Statements[0].RejectedSuppressions) != 0 {
				t.Fatalf("expected 0 rejected suppressions for non-leading comment, got top=%+v stmt=%+v", res.RejectedSuppressions, res.Statements[0].RejectedSuppressions)
			}
			found := false
			for _, f := range res.Statements[0].Findings {
				if f.RuleID == tc.wantRuleID {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("expected active finding %q to remain unsuppressed, got %+v", tc.wantRuleID, res.Statements[0].Findings)
			}
		})
	}
}

func TestAuditInlineSuppressionNeverSuppressesNonStatementEvidence(t *testing.T) {
	t.Parallel()

	allowBlockerCfg := writeInlineConfig(t, `
preset: strict
inline_suppression:
  enabled: true
  allow_blocker: true
`)

	t.Run("evidence gaps are never suppressed", func(t *testing.T) {
		sql := "-- deltascope:ignore ddl.table.exists.alter.require, ddl.alter.drop_column.exists.require reason=\"try suppress gap\"\nALTER TABLE users DROP COLUMN legacy_col;\n"
		res, err := AuditSQL(context.Background(), Request{
			SQL:        sql,
			Dialect:    spec.DialectMySQL,
			ConfigPath: allowBlockerCfg,
		})
		if err != nil {
			t.Fatalf("AuditSQL: %v", err)
		}
		if len(res.Statements[0].EvidenceGaps) == 0 {
			t.Fatalf("expected EvidenceGaps to remain intact, got %+v", res.Statements[0])
		}
		if res.Statements[0].Coverage.Status != report.CoverageUnverified {
			t.Fatalf("Coverage = %q, want unverified", res.Statements[0].Coverage.Status)
		}
		if res.Verdict == report.VerdictPass {
			t.Fatalf("Verdict must not become pass when EvidenceGaps exist, got %q", res.Verdict)
		}
		if res.Summary.Suppressed != 0 {
			t.Fatalf("EvidenceGaps must not be counted as suppressed, got %d", res.Summary.Suppressed)
		}
	})

	t.Run("global findings are never suppressed", func(t *testing.T) {
		sql := `-- deltascope:ignore ddl.alter.merge.mysql.require reason="separate statements"
ALTER TABLE users ADD COLUMN a INT;
-- deltascope:ignore ddl.alter.merge.mysql.require reason="separate statements"
ALTER TABLE users ADD COLUMN b INT;
`
		res, err := AuditSQL(context.Background(), Request{
			SQL:        sql,
			Dialect:    spec.DialectMySQL,
			ConfigPath: allowBlockerCfg,
		})
		if err != nil {
			t.Fatalf("AuditSQL: %v", err)
		}
		foundGlobal := false
		for _, f := range res.GlobalFindings {
			if f.RuleID == "ddl.alter.merge.mysql.require" {
				foundGlobal = true
				break
			}
		}
		if !foundGlobal {
			t.Fatalf("expected global finding ddl.alter.merge.mysql.require to remain unsuppressed, got %+v", res.GlobalFindings)
		}
	})

	t.Run("parser errors and diagnostics are never suppressed", func(t *testing.T) {
		sql := "-- deltascope:ignore ddl.table.comment.require reason=\"try suppress parse error\"\nCREATE TABL broken_syntax (id INT);\n"
		res, err := AuditSQL(context.Background(), Request{
			SQL:        sql,
			Dialect:    spec.DialectMySQL,
			ConfigPath: allowBlockerCfg,
		})
		if err == nil {
			t.Fatal("expected parse error")
		}
		if len(res.Diagnostics) == 0 || res.Diagnostics[0].Classification != spec.DiagnosticParserError {
			t.Fatalf("expected parser_error diagnostic, got %+v", res.Diagnostics)
		}
		if res.Coverage.Status != report.CoverageIncomplete {
			t.Fatalf("Coverage = %q, want incomplete", res.Coverage.Status)
		}
	})

	t.Run("unsupported statements are never suppressed", func(t *testing.T) {
		sql := "-- deltascope:ignore ddl.table.comment.require reason=\"try suppress unsupported\"\nCREATE USER 'u'@'localhost' IDENTIFIED BY 'secret';\n"
		res, err := AuditSQL(context.Background(), Request{
			SQL:        sql,
			Dialect:    spec.DialectMySQL,
			ConfigPath: allowBlockerCfg,
		})
		if !errors.Is(err, ErrUnsupportedStatement) {
			t.Fatalf("expected ErrUnsupportedStatement, got %v", err)
		}
		if len(res.Unsupported) == 0 {
			t.Fatalf("expected Unsupported entry to remain intact, got %+v", res)
		}
	})

	t.Run("audit.resource_limit is never suppressed", func(t *testing.T) {
		sql := `CREATE TABLE t1 (id BIGINT PRIMARY KEY) COMMENT='ok';
-- deltascope:ignore ddl.table.comment.require reason="try suppress resource limit"
CREATE TABLE t2 (id BIGINT PRIMARY KEY);
`
		res, err := auditWithLimits(context.Background(), Request{
			SQL:        sql,
			Dialect:    spec.DialectMySQL,
			ConfigPath: allowBlockerCfg,
		}, auditLimits{orderedStatements: 1})
		if !errors.Is(err, ErrUnsupportedStatement) {
			t.Fatalf("expected ErrUnsupportedStatement for resource limit, got %v", err)
		}
		foundLimit := false
		for _, u := range res.Unsupported {
			if u.Feature == spec.AuditResourceLimitFeature {
				foundLimit = true
				break
			}
		}
		if !foundLimit {
			t.Fatalf("expected %s in Unsupported, got %+v", spec.AuditResourceLimitFeature, res.Unsupported)
		}
	})

	t.Run("malformed directive before sensitive SQL never leaks comment or secret", func(t *testing.T) {
		sql := "-- deltascope:ignore * PASSWORD='SUPER_SECRET_VALUE'\nCREATE SERVER s1 FOREIGN DATA WRAPPER mysql OPTIONS (HOST '127.0.0.1', PASSWORD 'TOP_SECRET_PW');\n"
		res, err := AuditSQL(context.Background(), Request{
			SQL:     sql,
			Dialect: spec.DialectMySQL,
			Preset:  "safety",
		})
		if err != nil && !errors.Is(err, ErrUnsupportedStatement) {
			t.Fatalf("AuditSQL: %v", err)
		}
		encoded, err := json.Marshal(res)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		rawJSON := string(encoded)
		for _, leak := range []string{"SUPER_SECRET_VALUE", "TOP_SECRET_PW"} {
			if strings.Contains(rawJSON, leak) {
				t.Fatalf("serialized result leaked secret %q: %s", leak, rawJSON)
			}
		}
		if len(res.Statements[0].RejectedSuppressions) != 1 || res.Statements[0].RejectedSuppressions[0].Status != "invalid_syntax" {
			t.Fatalf("expected invalid_syntax rejection, got %+v", res.Statements[0].RejectedSuppressions)
		}
	})
}
