package queryaccess_test

import (
	"context"
	"slices"
	"testing"

	appqa "github.com/Fanduzi/DeltaScope/internal/application/queryaccess"
	domain "github.com/Fanduzi/DeltaScope/internal/domain/queryaccess"
)

func analyzeClickHouse(t *testing.T, sql, mode string, resolver appqa.SchemaResolver) domain.Result {
	t.Helper()
	result, err := appqa.NewService().Analyze(context.Background(), appqa.QueryAccessRequest{
		SQL: sql, Dialect: "clickhouse", Mode: mode, SchemaResolver: resolver,
	})
	if err != nil {
		t.Fatal(err)
	}
	return result.DomainResult
}

func TestClickHouseProjectionOwner(t *testing.T) {
	const sql = "SELECT secret FROM db.a JOIN db.b ON a.id=b.id"
	resolver := newFakeResolver(map[string]appqa.RelationSchema{
		"db.a": {Schema: "db", Name: "a", Columns: []appqa.ColumnSchema{{Name: "id"}, {Name: "secret"}}},
		"db.b": {Schema: "db", Name: "b", Columns: []appqa.ColumnSchema{{Name: "id"}}},
	})
	got := analyzeClickHouse(t, sql, "projection_only", resolver)
	if got.Admission != domain.Admissible || !slices.Equal(got.Outputs[0].Sources, []string{"db.a.secret"}) ||
		!slices.Contains(got.Requirements, domain.Requirement{Object: "db.a.secret", Privilege: "read_column"}) {
		t.Fatalf("missing projection owner: %+v", got)
	}
	resolver.schemas["db.b"] = appqa.RelationSchema{Schema: "db", Name: "b", Columns: []appqa.ColumnSchema{{Name: "id"}, {Name: "secret"}}}
	for _, r := range []appqa.SchemaResolver{nil, resolver} {
		if got := analyzeClickHouse(t, sql, "projection_only", r); got.Admission != domain.IndeterminateAdmission {
			t.Errorf("admitted unresolved projection: %+v", got)
		}
	}
}

func TestClickHouseScalarWithLineage(t *testing.T) {
	for _, mode := range []string{"strict", "projection_only"} {
		got := analyzeClickHouse(t, "WITH secret AS x SELECT x FROM db.t", mode, nil)
		if got.Admission != domain.Admissible || !slices.Equal(got.Outputs[0].Sources, []string{"db.t.secret"}) ||
			!slices.Contains(got.Requirements, domain.Requirement{Object: "db.t.secret", Privilege: "read_column"}) || len(got.ReferencedColumns) != 1 {
			t.Errorf("%s scalar alias: %+v", mode, got)
		}
		for _, sql := range []string{"WITH secret AS x SELECT x", "SELECT DB.t.id FROM db.t"} {
			got := analyzeClickHouse(t, sql, mode, nil)
			if got.Admission != domain.IndeterminateAdmission || len(got.Unresolved) == 0 {
				t.Errorf("%s: %+v", sql, got)
			}
		}
	}
}

func TestClickHouseTableFormIn(t *testing.T) {
	for _, op := range []string{"IN", "NOT IN", "GLOBAL IN", "GLOBAL NOT IN"} {
		for _, rhs := range []string{"allowed_ids", "db.allowed_ids"} {
			sql := "SELECT id FROM db.t WHERE id " + op + " " + rhs
			got := analyzeClickHouse(t, sql, "strict", nil)
			if got.Admission != domain.IndeterminateAdmission || !slices.Contains(got.ReasonCodes, domain.ReasonUnsupportedTraversal) ||
				len(got.ReferencedColumns) != 1 || got.ReferencedColumns[0].Column != "id" {
				t.Errorf("%s: %+v", sql, got)
			}
		}
	}
}

func TestClickHouseExpressionDependencies(t *testing.T) {
	for _, sql := range []string{
		"SELECT INTERVAL (SELECT n FROM db.s) DAY",
		"SELECT id FROM db.t LIMIT (SELECT n FROM db.s) BY id",
		"SELECT id FROM db.t ORDER BY id WITH FILL FROM (SELECT n FROM db.s)",
	} {
		got := analyzeClickHouse(t, sql, "strict", nil)
		if !slices.Contains(got.Requirements, domain.Requirement{Object: "db.s.n", Privilege: "read_column"}) {
			t.Errorf("%s: %+v", sql, got)
		}
	}
	for _, sql := range []string{
		"SELECT INTERVAL f() DAY",
		"SELECT id FROM db.t LIMIT f() BY id",
		"SELECT id FROM db.t LIMIT 5 OFFSET f() BY id",
		"SELECT id FROM db.t ORDER BY id WITH FILL FROM f()",
		"SELECT id FROM db.t ORDER BY id WITH FILL TO f()",
		"SELECT id FROM db.t ORDER BY id WITH FILL STEP f()",
	} {
		got := analyzeClickHouse(t, sql, "strict", nil)
		if got.Admission != domain.IndeterminateAdmission || !slices.Contains(got.ReasonCodes, "function_call") {
			t.Errorf("%s: %+v", sql, got)
		}
	}
}
