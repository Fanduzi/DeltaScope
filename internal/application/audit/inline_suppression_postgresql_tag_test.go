//go:build postgresql

// Package audit verifies inline SQL suppression behavior under the PostgreSQL dialect.
package audit

import (
	"context"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/report"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func TestAuditInlineSuppressionPostgreSQL(t *testing.T) {
	t.Parallel()

	t.Run("suppresses warning on CREATE INDEX without CONCURRENTLY", func(t *testing.T) {
		cfgPath := writeInlineConfig(t, `
preset: safety
overrides:
  ddl.pg.create_index.concurrently.require:
    level: warning
`)
		sql := "-- deltascope:ignore ddl.pg.create_index.concurrently.require reason=\"empty staging table\"\nCREATE INDEX idx_users_email ON users (email);\n"
		res, err := AuditSQL(context.Background(), Request{
			SQL:        sql,
			Dialect:    spec.DialectPostgreSQL,
			ConfigPath: cfgPath,
		})
		if err != nil {
			t.Fatalf("AuditSQL: %v", err)
		}
		if res.Verdict != report.VerdictPass {
			t.Fatalf("Verdict = %q, want pass (statements=%+v)", res.Verdict, res.Statements)
		}
		if res.Summary.Suppressed != 1 || res.Summary.Warnings != 0 {
			t.Fatalf("unexpected summary: %+v", res.Summary)
		}
		sf := res.Statements[0].SuppressedFindings[0]
		if sf.RuleID != "ddl.pg.create_index.concurrently.require" || sf.Reason != "empty staging table" || sf.Line != 1 {
			t.Fatalf("unexpected suppressed finding: %+v", sf)
		}
	})

	t.Run("default policy refuses blocker on PostgreSQL and allow_blocker enables it", func(t *testing.T) {
		// PostgreSQL permits -- without a following space as a line comment.
		sql := "--deltascope:ignore dml.where.require reason=\"pg full cleanup\"\nDELETE FROM users;\n"

		refused, err := AuditSQL(context.Background(), Request{
			SQL:     sql,
			Dialect: spec.DialectPostgreSQL,
			Preset:  "safety",
		})
		if err != nil {
			t.Fatalf("AuditSQL default: %v", err)
		}
		if refused.Verdict != report.VerdictReject || refused.Summary.Blockers != 1 || refused.Summary.Suppressed != 0 {
			t.Fatalf("expected blocker refusal, verdict=%q summary=%+v", refused.Verdict, refused.Summary)
		}
		if len(refused.Statements[0].RejectedSuppressions) != 1 || refused.Statements[0].RejectedSuppressions[0].Status != "blocker_disallowed" {
			t.Fatalf("expected blocker_disallowed rejection, got %+v", refused.Statements[0].RejectedSuppressions)
		}

		allowCfg := writeInlineConfig(t, "preset: safety\ninline_suppression:\n  allow_blocker: true\n")
		allowed, err := AuditSQL(context.Background(), Request{
			SQL:        sql,
			Dialect:    spec.DialectPostgreSQL,
			ConfigPath: allowCfg,
		})
		if err != nil {
			t.Fatalf("AuditSQL allow_blocker: %v", err)
		}
		if allowed.Verdict != report.VerdictPass || allowed.Summary.Blockers != 0 || allowed.Summary.Suppressed != 1 {
			t.Fatalf("expected blocker suppressed, verdict=%q summary=%+v", allowed.Verdict, allowed.Summary)
		}
		if allowed.Statements[0].SuppressedFindings[0].Level != rule.LevelBlocker {
			t.Fatalf("expected blocker level recorded on SuppressedFinding, got %+v", allowed.Statements[0].SuppressedFindings[0])
		}
	})

	t.Run("PostgreSQL dollar-quoted and quoted-identifier immunity plus orphaned EOF", func(t *testing.T) {
		allowCfg := writeInlineConfig(t, "preset: safety\ninline_suppression:\n  allow_blocker: true\n")
		sql := `UPDATE users SET note = $$
-- deltascope:ignore dml.where.require reason="inside dollar quote"
$$;
-- deltascope:ignore dml.where.require reason="orphaned pg comment"
`
		res, err := AuditSQL(context.Background(), Request{
			SQL:        sql,
			Dialect:    spec.DialectPostgreSQL,
			ConfigPath: allowCfg,
		})
		if err != nil {
			t.Fatalf("AuditSQL: %v", err)
		}
		if res.Verdict != report.VerdictReject || res.Summary.Blockers != 1 || res.Summary.Suppressed != 0 {
			t.Fatalf("dollar-quoted comment must not suppress UPDATE without WHERE, verdict=%q summary=%+v", res.Verdict, res.Summary)
		}
		if len(res.RejectedSuppressions) != 1 || res.RejectedSuppressions[0].Status != "orphaned" || res.RejectedSuppressions[0].Line != 4 {
			t.Fatalf("expected orphaned rejection at line 4, got %+v", res.RejectedSuppressions)
		}
	})
}
