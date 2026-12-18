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

func TestAnalyzeQueryAccessClickHouseOffline(t *testing.T) {
	ctx := context.Background()

	res, err := AnalyzeQueryAccess(ctx, QueryAccessRequest{
		SQL:     "SELECT EventID, TenantName FROM analytics.Events WHERE TenantName = 'acme'",
		Dialect: DialectClickHouse,
		Mode:    QueryAccessModeStrict,
	})
	if err != nil {
		t.Fatalf("AnalyzeQueryAccess(clickhouse) error: %v", err)
	}
	if res.ReadClassification != QueryAccessReadOnly || res.Admission != QueryAccessAdmissible {
		t.Fatalf("unexpected QA result: classification=%s admission=%s reasons=%v", res.ReadClassification, res.Admission, res.ReasonCodes)
	}
	if len(res.Requirements) != 3 {
		t.Fatalf("expected 3 requirements (table + 2 cols), got %+v", res.Requirements)
	}

	writeRes, err := AnalyzeQueryAccess(ctx, QueryAccessRequest{
		SQL:     "ALTER TABLE analytics.Events DELETE WHERE TenantName = 'acme'",
		Dialect: DialectClickHouse,
	})
	if err != nil {
		t.Fatalf("AnalyzeQueryAccess(clickhouse write) error: %v", err)
	}
	if writeRes.ReadClassification != QueryAccessNotReadOnly || writeRes.Admission != QueryAccessRejected {
		t.Fatalf("expected write rejection, got classification=%s admission=%s", writeRes.ReadClassification, writeRes.Admission)
	}
}

type stubClickHouseProvider struct {
	facts     *InstanceFacts
	snapshots map[string]*TableSnapshot
}

func (s *stubClickHouseProvider) LoadInstanceFacts(context.Context, Dialect, string) (*InstanceFacts, error) {
	return s.facts, nil
}

func (s *stubClickHouseProvider) LoadTableSnapshot(_ context.Context, _ Dialect, schema, table string) (*TableSnapshot, error) {
	if snap, ok := s.snapshots[schema+"."+table]; ok {
		return snap, nil
	}
	return &TableSnapshot{Schema: schema, Exists: false}, nil
}

func TestAuditClickHouseWithMetadataProvider(t *testing.T) {
	ctx := context.Background()
	provider := &stubClickHouseProvider{
		facts: &InstanceFacts{
			Version: "ClickHouse 26.8.1.42",
			ClickHouse: &ClickHouseInstanceFacts{
				ClustersKnown:  true,
				Clusters:       map[string]bool{"prod_cluster": true},
				DatabasesKnown: true,
				Databases:      map[string]string{"analytics": "Atomic"},
			},
		},
		snapshots: map[string]*TableSnapshot{
			"analytics.events": {
				Schema: "analytics",
				Exists: true,
				ClickHouse: &ClickHouseTableSnapshot{
					Engine:           "MergeTree",
					ColumnsKnown:     true,
					Columns:          map[string]ClickHouseColumn{"event_id": {Name: "event_id", RawType: "UInt64"}},
					ActivePartsKnown: true,
					ActiveParts:      450,
				},
			},
		},
	}

	sql := `CREATE TABLE analytics.events ON CLUSTER ghost_cluster (event_id UInt64) ENGINE = MergeTree() ORDER BY event_id;
CREATE TABLE analytics.events_dist (event_id UInt64) ENGINE = Distributed(prod_cluster, analytics, events_missing, rand());
ALTER TABLE analytics.events ADD COLUMN event_id UInt64;`

	res, err := Audit(ctx, Request{
		SQL:              sql,
		Dialect:          DialectClickHouse,
		Schema:           "analytics",
		MetadataProvider: provider,
	})
	if err != nil {
		t.Fatalf("Audit(clickhouse metadata) error: %v", err)
	}
	if res.Verdict != VerdictReject {
		t.Fatalf("expected reject verdict, got %s", res.Verdict)
	}

	seen := map[string]bool{}
	for _, st := range res.Statements {
		for _, f := range st.Findings {
			seen[f.RuleID] = true
		}
	}
	for _, want := range []string{
		"ddl.ch.table.create.exists.forbid",
		"ddl.ch.cluster.exists.require",
		"ddl.ch.distributed.local_table.exists.require",
		"ddl.ch.alter.add_column.exists.forbid",
		"ddl.ch.parts.active.max_count",
	} {
		if !seen[want] {
			t.Fatalf("expected metadata rule %q to fire, seen=%v", want, seen)
		}
	}
}
