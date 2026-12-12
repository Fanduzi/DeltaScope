// Package tidbparser verifies dependency completeness for common pure-effect holders.
package tidbparser

import (
	"context"
	"slices"
	"testing"

	domain "github.com/Fanduzi/DeltaScope/internal/domain/queryaccess"
)

func TestDependencyCompleteness_TiDB_PropagatesDerivedFunctionEffects(t *testing.T) {
	t.Parallel()
	extractor := &QueryAccessExtractor{}

	facts, err := extractor.ExtractQueryAccess(context.Background(),
		"SELECT id FROM (SELECT COUNT(amount) AS c, id FROM orders GROUP BY id) t",
		"mysql", "")
	if err != nil {
		t.Fatalf("extract: %v", err)
	}

	if facts.ReadClassification != string(domain.Indeterminate) {
		t.Errorf("classification: got %q, want indeterminate", facts.ReadClassification)
	}
	if !hasParserReason(facts.ReasonCodes, "function_call") {
		t.Errorf("reason codes: got %v, want function_call", facts.ReasonCodes)
	}
}

func TestDependencyCompleteness_TiDB_InspectsFunctionEffectsInHolders(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		sql  string
	}{
		{name: "order_by_count", sql: "SELECT id FROM users ORDER BY COUNT(id)"},
		{name: "order_by_now", sql: "SELECT id FROM users ORDER BY NOW()"},
		{name: "group_by_function", sql: "SELECT id FROM users GROUP BY LOWER(id)"},
		{name: "join_on_function", sql: "SELECT u.id FROM users u JOIN orders o ON LOWER(u.name) = LOWER(o.name)"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			facts, err := (&QueryAccessExtractor{}).ExtractQueryAccess(context.Background(), tc.sql, "mysql", "")
			if err != nil {
				t.Fatalf("extract: %v", err)
			}
			if facts.ReadClassification != string(domain.Indeterminate) {
				t.Errorf("classification: got %q, want indeterminate", facts.ReadClassification)
			}
			if !hasParserReason(facts.ReasonCodes, "function_call") {
				t.Errorf("reason codes: got %v, want function_call", facts.ReasonCodes)
			}
		})
	}
}

func TestDependencyCompleteness_TiDB_PreservesWindowDependencyUsages(t *testing.T) {
	t.Parallel()
	facts, err := (&QueryAccessExtractor{}).ExtractQueryAccess(context.Background(),
		"SELECT ROW_NUMBER() OVER (PARTITION BY dept ORDER BY salary) FROM employees",
		"mysql", "")
	if err != nil {
		t.Fatalf("extract: %v", err)
	}

	assertColumnUsage(t, facts.ColumnReferences, "dept", string(domain.UsageWindow))
	assertColumnUsage(t, facts.ColumnReferences, "salary", string(domain.UsageOrdering))
}

func TestDependencyCompleteness_TiDB_ExistingFailClosedAndAdmissibleFormsRemainStable(t *testing.T) {
	t.Parallel()
	extractor := &QueryAccessExtractor{}
	cases := []struct {
		name           string
		sql            string
		classification string
	}{
		{name: "having_function", sql: "SELECT dept FROM employees GROUP BY dept HAVING COUNT(*) > 1", classification: string(domain.Indeterminate)},
		{name: "operator_where", sql: "SELECT id FROM users WHERE id = 1", classification: string(domain.ReadOnly)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			facts, err := extractor.ExtractQueryAccess(context.Background(), tc.sql, "mysql", "")
			if err != nil {
				t.Fatalf("extract: %v", err)
			}
			if facts.ReadClassification != tc.classification {
				t.Errorf("classification: got %q, want %q", facts.ReadClassification, tc.classification)
			}
		})
	}
}

func TestDependencyCompletenessNestedSelect(t *testing.T) {
	for _, clause := range []string{"WHERE", "GROUP BY", "HAVING", "ORDER BY", "JOIN app.b ON"} {
		sql := "SELECT a.id FROM app.a a " + clause + " (SELECT value FROM app.flags WHERE active LIMIT 1 FOR UPDATE)"
		facts, err := (&QueryAccessExtractor{}).ExtractQueryAccess(context.Background(), sql, "tidb", "")
		if err != nil || facts.ReadClassification != "not_read_only" || !slices.Contains(facts.ReasonCodes, "write_operation") || !slices.Contains(facts.Relations, RelationFact{Schema: "app", Name: "flags", Kind: "table"}) {
			t.Errorf("%s: %+v, %v", sql, facts, err)
			continue
		}
		assertColumnUsage(t, facts.ColumnReferences, "value", "projection")
		assertColumnUsage(t, facts.ColumnReferences, "active", "filter")
		if len(facts.Outputs) != 1 || !slices.Equal(facts.Outputs[0].Sources, []string{"app.a.id"}) {
			t.Errorf("%s: unexpected outputs %+v", sql, facts.Outputs)
		}
	}
	for _, sql := range []string{"SELECT (SELECT * FROM app.flags)", "SELECT 1 WHERE EXISTS (SELECT id FROM app.a, app.b)"} {
		facts, err := (&QueryAccessExtractor{}).ExtractQueryAccess(context.Background(), sql, "mysql", "")
		if err != nil || len(facts.Unresolved) == 0 || facts.ReadClassification != "indeterminate" {
			t.Errorf("%s: %+v, %v", sql, facts, err)
		}
	}
}

func TestDependencyCompletenessUsing(t *testing.T) {
	for _, sql := range []string{
		"WITH c AS (SELECT id AS user_id FROM app.users) SELECT 1 FROM c a JOIN app.orders b USING (user_id)",
		"SELECT 1 FROM (SELECT id AS user_id FROM app.users) a JOIN app.orders b USING (user_id)",
	} {
		facts, err := (&QueryAccessExtractor{}).ExtractQueryAccess(context.Background(), sql, "mysql", "app")
		if err != nil || facts.ReadClassification != "read_only" || len(facts.ColumnReferences) != 2 {
			t.Errorf("%s: %+v, %v", sql, facts, err)
			continue
		}
		for _, col := range facts.ColumnReferences {
			if col.Schema != "app" || !slices.Contains(col.Usages, "join") || !((col.Table == "users" && col.Column == "id") || (col.Table == "orders" && col.Column == "user_id")) {
				t.Errorf("%s: unexpected join key %+v", sql, col)
			}
		}
	}
	for _, sql := range []string{
		"SELECT 1 FROM app.a JOIN app.b ON TRUE JOIN app.c USING (id)",
		"SELECT 1 FROM (SELECT * FROM app.a) a JOIN app.b USING (id)",
		"SELECT 1 FROM (SELECT x + y AS id FROM app.a) a JOIN app.b USING (id)",
	} {
		facts, err := (&QueryAccessExtractor{}).ExtractQueryAccess(context.Background(), sql, "mysql", "")
		if err != nil || facts.ReadClassification != "indeterminate" || len(facts.Unresolved) == 0 {
			t.Errorf("%s: %+v, %v", sql, facts, err)
			continue
		}
		for _, col := range facts.ColumnReferences {
			if col.Table == "" {
				t.Errorf("%s: unbound join key %+v", sql, col)
			}
		}
	}
}

func assertColumnUsage(t *testing.T, columns []ColumnFact, column, usage string) {
	t.Helper()
	for _, reference := range columns {
		if reference.Column != column {
			continue
		}
		assertUsageContains(t, reference.Usages, usage)
		return
	}
	t.Errorf("column %q not found in %+v", column, columns)
}
