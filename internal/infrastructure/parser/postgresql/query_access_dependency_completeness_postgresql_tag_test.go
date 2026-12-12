//go:build postgresql

// Package postgresql records PostgreSQL's complete traversal of common effect holders.
package postgresql

import (
	"context"
	"slices"
	"testing"

	domain "github.com/Fanduzi/DeltaScope/internal/domain/queryaccess"
)

func TestDependencyCompletenessPostgreSQLNestedEffects(t *testing.T) {
	for _, sql := range []string{
		"SELECT 1 FROM app.a JOIN app.b ON EXISTS (SELECT 1 FROM app.flags FOR UPDATE) JOIN app.c ON TRUE",
		"VALUES (1), ((SELECT id FROM app.flags FOR SHARE))",
	} {
		for _, prefix := range []string{"", "EXPLAIN "} {
			facts := extractQA(t, prefix+sql)
			if facts.ReadClassification != "not_read_only" || !slices.Contains(facts.Relations, RelationFacts{Schema: "app", Name: "flags", Kind: "table"}) {
				t.Errorf("%s%s: %+v", prefix, sql, facts)
			}
		}
	}
	for _, sql := range []string{
		"SELECT 1 FROM app.a JOIN app.b ON EXISTS (SELECT 1 FROM app.flags WHERE enabled() IS TRUE) JOIN app.c ON TRUE",
		"VALUES (1), ((SELECT enabled() FROM app.flags))",
	} {
		facts := extractQA(t, sql)
		if facts.ReadClassification != "indeterminate" || len(facts.EffectCandidates) != 1 || !slices.Contains(facts.ReasonCodes, "unproven_function_effect") {
			t.Errorf("%s: %+v", sql, facts)
		}
	}
}

func TestDependencyCompletenessPostgreSQLScope(t *testing.T) {
	facts := extractQA(t, `WITH c AS (SELECT DISTINCT ON (category) id FROM app."A.B" WHERE enabled IS TRUE GROUP BY id HAVING valid ORDER BY rank)
		SELECT a.id FROM c a WHERE EXISTS (SELECT 1 FROM app.users a WHERE a.active)`)
	if len(facts.Outputs) != 1 || !slices.Equal(facts.Outputs[0].Sources, []string{"app.A.B.id"}) || len(facts.Unresolved) != 0 {
		t.Fatalf("CTE lineage: %+v", facts)
	}
	want := map[string]string{"category": "distinct_on", "id": "grouping", "enabled": "filter", "valid": "having", "rank": "ordering", "active": "filter"}
	for _, col := range facts.ColumnReferences {
		table := "A.B"
		if col.Column == "active" {
			table = "users"
		}
		if col.Schema != "app" || col.Table != table || !slices.Contains(col.Usages, want[col.Column]) {
			t.Errorf("incorrect reference %+v", col)
		}
		delete(want, col.Column)
	}
	if len(want) != 0 {
		t.Errorf("missing references %v", want)
	}
	for _, sql := range []string{"SELECT t.x FROM app.users AS t(x)", "SELECT t.x FROM app.users", "SELECT app.other.x FROM app.users"} {
		facts := extractQA(t, sql)
		if len(facts.ColumnReferences) != 0 || len(facts.Unresolved) == 0 || len(facts.Outputs) != 0 {
			t.Errorf("%s: %+v", sql, facts)
		}
	}
}

func TestDependencyCompletenessPostgreSQLPositions(t *testing.T) {
	facts := extractQA(t, `SELECT a AS first, b AS second FROM app.x UNION ALL SELECT d, c FROM app.y UNION SELECT 1, z FROM app.t`)
	if len(facts.Outputs) != 2 || facts.Outputs[0].Name != "first" || facts.Outputs[1].Name != "second" ||
		!slices.Equal(facts.Outputs[0].Sources, []string{"app.x.a", "app.y.d"}) ||
		!slices.Equal(facts.Outputs[1].Sources, []string{"app.x.b", "app.y.c", "app.t.z"}) {
		t.Errorf("positional sources: %+v", facts)
	}
}

func TestDependencyCompleteness_PostgreSQL_FunctionHoldersAlreadyFailClosed(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		sql  string
	}{
		{name: "derived_count", sql: "SELECT id FROM (SELECT COUNT(amount) AS c, id FROM orders GROUP BY id) t"},
		{name: "order_by_count", sql: "SELECT id FROM users ORDER BY COUNT(id)"},
		{name: "order_by_now", sql: "SELECT id FROM users ORDER BY NOW()"},
		{name: "join_on_function", sql: "SELECT u.id FROM users u JOIN orders o ON LOWER(u.name) = LOWER(o.name)"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			facts, err := (&QueryAccessExtractor{}).ExtractQueryAccess(context.Background(), tc.sql, "postgresql", "public")
			if err != nil {
				t.Fatalf("extract: %v", err)
			}
			if facts.ReadClassification != string(domain.Indeterminate) {
				t.Errorf("classification: got %q, want indeterminate", facts.ReadClassification)
			}
			if !hasParserReason(facts.ReasonCodes, string(domain.ReasonUnprovenFunctionEffect)) {
				t.Errorf("reason codes: got %v, want unproven_function_effect", facts.ReasonCodes)
			}
		})
	}
}
