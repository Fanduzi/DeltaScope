package audit

import (
	"context"
	"strings"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/report"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func TestAuditClickHousePresetsAndInlineSuppression(t *testing.T) {
	ctx := context.Background()

	// Style/comment issues fire in strict, not in safety.
	styleSQL := `CREATE TABLE BadEvents (EventID UInt64) ENGINE = MergeTree() ORDER BY EventID;`
	strictRes, err := AuditSQL(ctx, Request{
		SQL:     styleSQL,
		Dialect: spec.DialectClickHouse,
		Preset:  "strict",
	})
	if err != nil {
		t.Fatalf("strict audit error: %v", err)
	}
	if strictRes.Verdict != report.VerdictReview {
		t.Fatalf("strict verdict = %s, want review", strictRes.Verdict)
	}

	safetyRes, err := AuditSQL(ctx, Request{
		SQL:     styleSQL,
		Dialect: spec.DialectClickHouse,
		Preset:  "safety",
	})
	if err != nil {
		t.Fatalf("safety audit error: %v", err)
	}
	if safetyRes.Verdict != report.VerdictPass {
		t.Fatalf("safety verdict = %s, want pass (findings=%+v)", safetyRes.Verdict, safetyRes.Statements[0].Findings)
	}

	// Inline suppression works on warning rules under ClickHouse `--` comments.
	suppressedSQL := `-- deltascope:ignore dml.ch.select.star.warn reason="ad-hoc debug view"
SELECT * FROM analytics.events;`
	supRes, err := AuditSQL(ctx, Request{
		SQL:     suppressedSQL,
		Dialect: spec.DialectClickHouse,
	})
	if err != nil {
		t.Fatalf("inline suppression audit error: %v", err)
	}
	if supRes.Verdict != report.VerdictPass {
		t.Fatalf("expected suppressed SELECT * to pass, got %s (findings=%+v)", supRes.Verdict, supRes.Statements[0].Findings)
	}
	if len(supRes.Statements[0].SuppressedFindings) != 1 || supRes.Statements[0].SuppressedFindings[0].RuleID != "dml.ch.select.star.warn" {
		t.Fatalf("expected suppressed dml.ch.select.star.warn, got %+v", supRes.Statements[0].SuppressedFindings)
	}
}

func TestAuditClickHouseCrossDialectHygiene(t *testing.T) {
	ctx := context.Background()

	// MySQL audit must never emit ClickHouse rules.
	mysqlRes, err := AuditSQL(ctx, Request{
		SQL:     "CREATE TABLE users (id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY) ENGINE=InnoDB COMMENT='users';",
		Dialect: spec.DialectMySQL,
	})
	if err != nil {
		t.Fatalf("mysql audit error: %v", err)
	}
	for _, st := range mysqlRes.Statements {
		for _, f := range st.Findings {
			if strings.HasPrefix(f.RuleID, "ddl.ch.") || strings.HasPrefix(f.RuleID, "dml.ch.") {
				t.Fatalf("ClickHouse rule %s leaked into MySQL audit", f.RuleID)
			}
		}
	}

	// ClickHouse audit must never emit non-ClickHouse rules.
	chRes, err := AuditSQL(ctx, Request{
		SQL:     "CREATE TABLE events (id UInt64) ENGINE = MergeTree() ORDER BY id; DROP TABLE events; DELETE FROM events WHERE 1 = 1;",
		Dialect: spec.DialectClickHouse,
	})
	if err != nil {
		t.Fatalf("clickhouse audit error: %v", err)
	}
	for _, st := range chRes.Statements {
		for _, f := range st.Findings {
			if !strings.HasPrefix(f.RuleID, "ddl.ch.") && !strings.HasPrefix(f.RuleID, "dml.ch.") {
				t.Fatalf("non-ClickHouse rule %s leaked into ClickHouse audit", f.RuleID)
			}
		}
	}
}
