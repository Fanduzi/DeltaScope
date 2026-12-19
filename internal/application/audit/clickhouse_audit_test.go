package audit

import (
	"context"
	"errors"
	"slices"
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

func TestAuditClickHouseCompositePartitionKeys(t *testing.T) {
	for _, partition := range []string{"(toYYYYMM(ts), user_id)", "(user_id, toYYYYMM(ts))", "tuple(toYYYYMM(ts), user_id)"} {
		result, err := AuditSQL(context.Background(), Request{
			Dialect: spec.DialectClickHouse,
			SQL:     "CREATE TABLE t (ts DateTime, user_id Nullable(UInt64)) ENGINE=MergeTree PARTITION BY " + partition + " ORDER BY ts",
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{"ddl.ch.table.partition_by.nullable.forbid", "ddl.ch.table.partition_by.high_cardinality.warn"} {
			got := t05FindingsByRule(result, 0, id)
			if len(got) != 1 || got[0].Metadata["column"] != "user_id" {
				t.Errorf("%s: %s findings = %+v", partition, id, got)
			}
		}
	}
}

func TestAuditClickHousePrimaryKeyPrefix(t *testing.T) {
	for _, tc := range []struct {
		pk, order string
		mismatch  bool
	}{
		{"id", "(`id`)", false},
		{"id", "(`ID`)", true},
		{"`a b`", "`ab`", true},
		{"concat(id, 'a b')", "concat(id, 'ab')", true},
	} {
		result, err := AuditSQL(context.Background(), Request{
			Dialect: spec.DialectClickHouse,
			SQL:     "CREATE TABLE t (id UInt64) ENGINE=MergeTree PRIMARY KEY " + tc.pk + " ORDER BY " + tc.order,
		})
		if err != nil {
			t.Fatal(err)
		}
		got := t05FindingsByRule(result, 0, "ddl.ch.table.primary_key.order_by_prefix.valid")
		if (len(got) > 0) != tc.mismatch {
			t.Errorf("primary key %s, order by %s: findings = %+v", tc.pk, tc.order, got)
		}
	}
}

func TestAuditClickHouseClusterEvidence(t *testing.T) {
	req := Request{
		SQL:     "CREATE TABLE t ON CLUSTER prod (id UInt64) ENGINE=MergeTree ORDER BY id",
		Dialect: spec.DialectClickHouse, Preset: "safety",
	}
	for _, provider := range []MetadataProvider{nil, &fakeMetadataProvider{}, &fakeMetadataProvider{instance: &spec.InstanceFacts{}}} {
		req.MetadataProvider = provider
		result, err := AuditSQL(context.Background(), req)
		if err != nil || result.Verdict != report.VerdictPass || result.Coverage.Status != report.CoverageComplete || len(result.Statements[0].EvidenceGaps) != 0 {
			t.Fatalf("without live ClickHouse facts: %+v, %v", result, err)
		}
	}

	inst := &spec.ClickHouseInstanceFacts{}
	req.MetadataProvider = &fakeMetadataProvider{instance: &spec.InstanceFacts{ClickHouse: inst}}
	req.SQL = "CREATE TABLE dist ON CLUSTER prod AS t ENGINE=Distributed('typo', 'db', 't', rand())"
	result, err := AuditSQL(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	const id = "ddl.ch.cluster.exists.require"
	gaps := result.Statements[0].EvidenceGaps
	if len(gaps) != 1 || gaps[0].RuleID != id || gaps[0].ReasonCode != "metadata_unavailable" ||
		!slices.Equal(gaps[0].RequiredFacts, []string{"instance.clickhouse_clusters"}) || result.Coverage.Status != report.CoverageUnverified {
		t.Fatalf("unavailable clusters: %+v", result.Statements[0])
	}

	inst.ClustersKnown = true
	inst.Clusters = map[string]bool{"prod": true}
	for _, cluster := range []string{"prod", "typo"} {
		req.SQL = "CREATE TABLE dist ON CLUSTER " + cluster + " AS t ENGINE=Distributed('typo', 'db', 't', rand())"
		result, err = AuditSQL(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		if got := t05FindingsByRule(result, 0, id); len(got) != 1 || got[0].Metadata["cluster"] != "typo" || len(result.Statements[0].EvidenceGaps) != 0 {
			t.Errorf("expected one missing cluster, got %+v", result.Statements[0])
		}
	}
}

func TestAuditClickHouseRenameSources(t *testing.T) {
	provider := &fakeMetadataProvider{snapshot: &spec.TableSnapshot{Exists: false}}
	result, err := AuditSQL(context.Background(), Request{
		Dialect: spec.DialectClickHouse, Schema: "db", MetadataProvider: provider,
		SQL: "RENAME TABLE other.a TO b, c TO d; RENAME DATABASE old_db TO new_db; RENAME DICTIONARY old_dict TO new_dict",
	})
	if !errors.Is(err, ErrUnsupportedStatement) {
		t.Fatalf("expected unsupported non-table renames, got %v", err)
	}
	if !slices.Equal(provider.tableCalls, []string{"a", "c"}) || !slices.Equal(provider.tableSchemas, []string{"other", "db"}) {
		t.Fatalf("lookups: %v %v", provider.tableSchemas, provider.tableCalls)
	}
	if got := t05FindingsByRule(result, 0, "ddl.ch.table.exists.require"); len(got) != 2 || got[0].Metadata["table"] != "a" || got[1].Metadata["table"] != "c" {
		t.Errorf("missing sources: %+v", got)
	}
	if len(result.Unsupported) != 2 || result.Unsupported[0].Feature != "rename_database" || result.Unsupported[1].Feature != "rename_dictionary" {
		t.Errorf("unsupported: %+v", result.Unsupported)
	}
}
