//go:build postgresql

package postgresqlmeta

import (
	"context"
	"database/sql/driver"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func TestLoadPlanEstimateUsesPlainExplainForUpdate(t *testing.T) {
	db, queryLog := openTestDB(t, map[string]testQueryResult{
		"EXPLAIN UPDATE users SET active = false WHERE id = 42": {
			columns: []string{"QUERY PLAN"},
			rows:    [][]driver.Value{{"Update on users  (cost=0.15..8.17 rows=0 width=0)"}, {"  ->  Index Scan using users_pkey on users  (cost=0.15..8.17 rows=1 width=0)"}},
		},
	})
	defer db.Close()

	provider := NewProvider(db)
	estimate, err := provider.LoadPlanEstimate(context.Background(), spec.Statement{
		Kind:   spec.KindDML,
		RawSQL: "UPDATE users SET active = false WHERE id = 42",
		DML: &spec.DML{
			Operation: spec.DMLOperationUpdate,
		},
	})
	if err != nil {
		t.Fatalf("load plan estimate: %v", err)
	}

	if estimate == nil {
		t.Fatalf("expected plan estimate")
	}
	if estimate.Source != spec.ImpactSourcePlan {
		t.Fatalf("expected plan source, got %#v", estimate)
	}
	if estimate.EstimatedRows == nil || *estimate.EstimatedRows != 1 {
		t.Fatalf("expected one estimated row from EXPLAIN, got %#v", estimate)
	}
	queries := queryLog.Queries()
	if !containsQueryFragment(queries, "EXPLAIN UPDATE users SET active = false WHERE id = 42") {
		t.Fatalf("expected plain EXPLAIN query, got %#v", queries)
	}
	if containsQueryFragment(queries, "ANALYZE") {
		t.Fatalf("expected plain EXPLAIN only, got %#v", queries)
	}
}

func TestLoadPlanEstimateRejectsUnsafeExplainInput(t *testing.T) {
	for _, rawSQL := range []string{
		"UPDATE t SET a = 1; DROP TABLE t",
		"(ANALYZE) UPDATE t SET a = 1",
		"SELECT 1",
		"UPDATE t SET",
		"UPDATE t SET a = 1\x00",
	} {
		t.Run(rawSQL, func(t *testing.T) {
			db, queryLog := openTestDB(t, nil)
			defer db.Close()
			estimate, err := NewProvider(db).LoadPlanEstimate(t.Context(), spec.Statement{
				Kind:   spec.KindDML,
				RawSQL: rawSQL,
				DML:    &spec.DML{Operation: spec.DMLOperationUpdate},
			})
			if queries := queryLog.Queries(); len(queries) != 0 {
				t.Fatalf("unexpected database queries: %q", queries)
			}
			if estimate != nil || err != nil {
				t.Fatalf("estimate=%+v err=%v, want nil estimate and no error", estimate, err)
			}
		})
	}
}
