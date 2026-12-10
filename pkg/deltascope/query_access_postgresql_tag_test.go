//go:build postgresql

package deltascope

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestQueryAccessPostgreSQLPhysicalProjection(t *testing.T) {
	resolver := &mockPublicSchemaResolver{schemas: map[string]QueryAccessRelationSchema{
		"public.t1": {Schema: "public", Name: "t1", Columns: []QueryAccessColumnSchema{{Name: "id"}}},
		"public.t2": {Schema: "public", Name: "t2", Columns: []QueryAccessColumnSchema{{Name: "name"}}},
	}}
	for _, tc := range []struct {
		sql      string
		resolver QueryAccessSchemaResolver
		want     []string
	}{
		{"SELECT u.id FROM public.items u", nil, []string{"public.items.id"}},
		{`SELECT id FROM "App".items`, nil, []string{"App.items.id"}},
		{"SELECT x.i FROM (SELECT u.id AS i FROM public.items u) x", nil, []string{"public.items.id"}},
		{"WITH c AS (SELECT u.id AS i FROM public.items u) SELECT x.i FROM c x", nil, []string{"public.items.id"}},
		{"SELECT a.id FROM public.t1 a; SELECT a.name FROM public.t2 a;", resolver, []string{"public.t1.id", "public.t2.name"}},
	} {
		r, err := AnalyzeQueryAccess(context.Background(), QueryAccessRequest{SQL: tc.sql, Dialect: DialectPostgreSQL, Mode: QueryAccessModeProjectionOnly, SchemaResolver: tc.resolver})
		if err != nil || r.Admission != QueryAccessAdmissible {
			t.Fatalf("%s: %+v, %v", tc.sql, r, err)
		}
		var cols []string
		for _, req := range r.Requirements {
			if req.Privilege == "read_column" {
				cols = append(cols, req.Object)
			}
		}
		if !slices.Equal(cols, tc.want) {
			t.Errorf("%s: read columns %v, want %v", tc.sql, cols, tc.want)
		}
		if tc.sql == `SELECT id FROM "App".items` && (len(r.Relations) != 1 || r.Relations[0].Schema != "App" || len(r.ReferencedColumns) != 1 || r.ReferencedColumns[0].Schema != "App") {
			t.Errorf("quoted schema lost: %+v", r)
		}
	}
	r, err := AnalyzeQueryAccess(context.Background(), QueryAccessRequest{SQL: `SELECT 1 FROM public."a.b", "public.a".b`, Dialect: DialectPostgreSQL})
	if err != nil || len(r.Relations) != 2 || r.Relations[0].Schema != "public" || r.Relations[0].Name != "a.b" || r.Relations[1].Schema != "public.a" || r.Relations[1].Name != "b" {
		t.Fatalf("distinct relation tuples: %+v, %v", r, err)
	}
}

func TestQueryAccessPostgreSQLNestedAdmission(t *testing.T) {
	resolver := &mockPublicSchemaResolver{schemas: map[string]QueryAccessRelationSchema{"app.users": {Schema: "app", Name: "users", Columns: []QueryAccessColumnSchema{{Name: "id"}, {Name: "secret"}}}}}
	for _, schema := range []string{"", "ignored"} {
		for _, metadata := range []QueryAccessSchemaResolver{nil, resolver} {
			for _, sql := range []string{"WITH locked AS (SELECT id FROM app.users FOR UPDATE) SELECT id FROM locked", "SELECT id FROM (SELECT id FROM app.users FOR UPDATE) sub"} {
				r, err := AnalyzeQueryAccess(context.Background(), QueryAccessRequest{SQL: sql, Dialect: DialectPostgreSQL, DefaultSchema: schema, SchemaResolver: metadata})
				if err != nil || r.ReadClassification != QueryAccessNotReadOnly || r.Admission != QueryAccessRejected {
					t.Fatalf("%s: %+v, %v", sql, r, err)
				}
			}
			r, err := AnalyzeQueryAccess(context.Background(), QueryAccessRequest{SQL: "SELECT id FROM app.users UNION SELECT * FROM app.users", Dialect: DialectPostgreSQL, DefaultSchema: schema, SchemaResolver: metadata})
			if err != nil || r.ReadClassification != QueryAccessIndeterminate || r.Admission == QueryAccessAdmissible {
				t.Fatalf("wildcard without effect proof: %+v, %v", r, err)
			}
			if metadata == nil && len(r.Unresolved) == 0 {
				t.Fatalf("offline wildcard lost: %+v", r)
			}
			if metadata != nil && (len(r.Unresolved) != 0 || !slices.Contains(r.Requirements, QueryAccessRequirement{Object: "app.users.secret", Privilege: "read_column"})) {
				t.Fatalf("missing expansion: %+v", r)
			}
		}
	}
}

func TestQueryAccessPostgreSQLWildcardWithoutPositionalLineage(t *testing.T) {
	r, err := AnalyzeQueryAccess(context.Background(), QueryAccessRequest{
		SQL: "SELECT id FROM app.users UNION SELECT * FROM app.users", Dialect: DialectPostgreSQL, Mode: QueryAccessModeProjectionOnly,
		SchemaResolver: &mockPublicSchemaResolver{schemas: map[string]QueryAccessRelationSchema{"app.users": {Schema: "app", Name: "users", Columns: []QueryAccessColumnSchema{{Name: "id"}}}}},
	})
	if err != nil || r.Admission != QueryAccessIndeterminateAdmission || len(r.Unresolved) == 0 {
		t.Fatalf("unproved projection: %+v, %v", r, err)
	}
}

func TestAnalyzePostgreSQLQueryAccess_PureEffectCandidatesRemainInternal(t *testing.T) {
	result, err := AnalyzeQueryAccess(context.Background(), QueryAccessRequest{
		SQL:     "SELECT sum(amount) FROM public.orders",
		Dialect: DialectPostgreSQL,
		Mode:    QueryAccessModeStrict,
	})
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	if result.ReadClassification != QueryAccessIndeterminate || result.Admission != QueryAccessIndeterminateAdmission {
		t.Fatalf("admission changed: classification=%q admission=%q", result.ReadClassification, result.Admission)
	}
	data, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if raw := string(data); strings.Contains(raw, "effect_candidates") || strings.Contains(raw, "OperandColumnRefs") {
		t.Fatalf("candidate facts leaked into SDK JSON: %s", raw)
	}
}
