package deltascope

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestAuditClickHouseGoldenPathAndDialectHygiene(t *testing.T) {
	ctx := context.Background()

	sql := `CREATE TABLE analytics.events (
		event_id UInt64 CODEC(Delta, ZSTD(3)) COMMENT 'event id',
		tenant LowCardinality(String) COMMENT 'tenant',
		created_at DateTime COMMENT 'created time'
	) ENGINE = MergeTree()
	PARTITION BY toYYYYMM(created_at)
	ORDER BY (tenant, created_at, event_id)
	COMMENT 'events table';`

	res, err := Audit(ctx, Request{
		SQL:     sql,
		Dialect: DialectClickHouse,
	})
	if err != nil {
		t.Fatalf("Audit(clickhouse) unexpected error: %v", err)
	}
	if len(res.Statements) != 1 {
		t.Fatalf("expected 1 statement, got %d", len(res.Statements))
	}
	if res.Statements[0].Kind != "ddl" {
		t.Fatalf("statement kind = %q, want ddl", res.Statements[0].Kind)
	}
	// Ensure zero MySQL/TiDB/PostgreSQL rules leak onto ClickHouse statements.
	for _, f := range res.Statements[0].Findings {
		if !strings.HasPrefix(f.RuleID, "ddl.ch.") && !strings.HasPrefix(f.RuleID, "dml.ch.") {
			t.Fatalf("non-ClickHouse rule leaked onto ClickHouse statement: %+v", f)
		}
	}
	for _, f := range res.GlobalFindings {
		if !strings.HasPrefix(f.RuleID, "ddl.ch.") && !strings.HasPrefix(f.RuleID, "dml.ch.") {
			t.Fatalf("non-ClickHouse global rule leaked onto ClickHouse audit: %+v", f)
		}
	}
}

func TestAuditClickHouseCredentialRedaction(t *testing.T) {
	ctx := context.Background()

	res, err := Audit(ctx, Request{
		SQL:     "CREATE USER alice IDENTIFIED WITH sha256_password BY 'ch-secret-999'",
		Dialect: DialectClickHouse,
	})
	if !errors.Is(err, ErrUnsupportedStatement) {
		t.Fatalf("expected ErrUnsupportedStatement for CREATE USER, got err=%v", err)
	}
	if len(res.Statements) != 1 {
		t.Fatalf("expected 1 statement, got %d", len(res.Statements))
	}
	if strings.Contains(res.Statements[0].RawSQL, "ch-secret-999") || strings.Contains(res.Statements[0].NormalizedSQL, "ch-secret-999") {
		t.Fatalf("CREATE USER leaked secret in statement SQL: %+v", res.Statements[0])
	}
	for _, u := range res.Unsupported {
		if strings.Contains(u.SQL, "ch-secret-999") {
			t.Fatalf("CREATE USER leaked secret in unsupported SQL: %+v", u)
		}
	}
}
