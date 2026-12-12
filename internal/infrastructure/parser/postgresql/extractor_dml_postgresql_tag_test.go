//go:build postgresql

// Package postgresql verifies PostgreSQL DML predicate normalization.
package postgresql

import (
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func TestExtractDMLPredicateShapes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		sql         string
		wantShape   spec.PredicateShape
		wantLookup  []string
		wantKeyName string
		wantKeyKind spec.IndexKind
	}{
		{
			name:        "delete literal equality",
			sql:         "delete from users where id = 42",
			wantShape:   spec.PredicateShapeUniqueEquality,
			wantLookup:  []string{"id"},
			wantKeyName: "PRIMARY",
			wantKeyKind: spec.IndexKindPrimary,
		},
		{
			name:        "delete parameter equality",
			sql:         "delete from users where id = $1",
			wantShape:   spec.PredicateShapeUniqueEquality,
			wantLookup:  []string{"id"},
			wantKeyName: "PRIMARY",
			wantKeyKind: spec.IndexKindPrimary,
		},
		{
			name:        "update reversed parameter equality",
			sql:         "update users set name = 'x' where $1 = users.id",
			wantShape:   spec.PredicateShapeUniqueEquality,
			wantLookup:  []string{"id"},
			wantKeyName: "PRIMARY",
			wantKeyKind: spec.IndexKindPrimary,
		},
		{
			name:      "non equality",
			sql:       "delete from users where id > 42",
			wantShape: spec.PredicateShapeUnknown,
		},
		{
			name:      "or predicate",
			sql:       "delete from users where id = 42 or id = 43",
			wantShape: spec.PredicateShapeUnknown,
		},
		{
			name:      "range predicate",
			sql:       "delete from users where id between 1 and 2",
			wantShape: spec.PredicateShapeUnknown,
		},
		{
			name:      "missing where",
			sql:       "delete from users",
			wantShape: spec.PredicateShapeMissingWhere,
		},
		{
			name:      "unrecognized column",
			sql:       "delete from users where account_id = 42",
			wantShape: spec.PredicateShapeUnknown,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			statement := extractPostgreSQLStatement(t, tt.sql)
			if statement.DML == nil {
				t.Fatalf("expected DML payload, got %#v", statement)
			}
			if statement.DML.PredicateShape != tt.wantShape {
				t.Fatalf("predicate shape = %q, want %q", statement.DML.PredicateShape, tt.wantShape)
			}
			if !equalStrings(statement.DML.LookupColumns, tt.wantLookup) {
				t.Fatalf("lookup columns = %#v, want %#v", statement.DML.LookupColumns, tt.wantLookup)
			}
			if statement.DML.MatchedKeyName != tt.wantKeyName {
				t.Fatalf("matched key name = %q, want %q", statement.DML.MatchedKeyName, tt.wantKeyName)
			}
			wantKeyKind := tt.wantKeyKind
			if wantKeyKind == "" {
				wantKeyKind = spec.IndexKindUnknown
			}
			if statement.DML.MatchedKeyKind != wantKeyKind {
				t.Fatalf("matched key kind = %q, want %q", statement.DML.MatchedKeyKind, wantKeyKind)
			}
		})
	}
}

func equalStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestExtractDMLInsertRows(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		sql          string
		rows         int
		selectSource bool
	}{
		{"INSERT INTO jobs(id) VALUES (1), (2)", 2, false},
		{"INSERT INTO jobs(id) SELECT id FROM tasks", 0, true},
		{"INSERT INTO jobs DEFAULT VALUES", 0, false},
	} {
		dml := extractPostgreSQLStatement(t, tt.sql).DML
		if dml == nil || dml.InsertRows != tt.rows || dml.IsInsertSelect != tt.selectSource {
			t.Errorf("%s: got %#v, want rows %d, select %v", tt.sql, dml, tt.rows, tt.selectSource)
		}
	}
}

func TestExtractDMLModifyingCTE(t *testing.T) {
	t.Parallel()
	for _, sql := range []string{
		"WITH changed AS (UPDATE app.tasks SET archived=true RETURNING id) UPDATE app.jobs j SET archived=true FROM changed r WHERE j.id=r.id",
		"WITH added AS (INSERT INTO tasks VALUES (1) RETURNING id) DELETE FROM jobs USING added WHERE jobs.id = added.id",
		"WITH removed AS (DELETE FROM jobs RETURNING id) INSERT INTO archive SELECT id FROM removed",
		"WITH merged AS (MERGE INTO jobs j USING tasks t ON j.id=t.id WHEN MATCHED THEN DELETE) DELETE FROM archive WHERE id=1",
		"WITH ids AS (WITH removed AS (DELETE FROM tasks RETURNING id) SELECT id FROM removed) DELETE FROM jobs USING ids WHERE jobs.id=ids.id",
	} {
		stmt := extractPostgreSQLStatement(t, sql)
		if stmt.DML != nil || stmt.Unsupported == nil || stmt.Unsupported.Feature != "dml.with_modifying_cte" {
			t.Errorf("%s: expected unsupported modifying CTE, got %+v", sql, stmt.Unsupported)
		}
	}
}

func TestExtractDMLJoinCondition(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		sql           string
		wantHasJoin   bool
		wantHasJoinOn bool
	}{
		{"same name delete", "DELETE FROM dst.orders USING src.orders WHERE dst.orders.id = src.orders.id", true, true},
		{"same name update", "UPDATE dst.orders SET status = src.orders.status FROM src.orders WHERE dst.orders.id = src.orders.id", true, true},
		{"catalog qualification", "DELETE FROM db.dst.orders USING db.src.orders WHERE db.dst.orders.id = db.src.orders.id", true, true},
		{"ambiguous names", "DELETE FROM dst.orders USING src.orders WHERE orders.id = orders.id", true, false},
		{"one ambiguous name", "DELETE FROM dst.orders USING src.orders WHERE dst.orders.id = orders.id", true, false},
		{"distinct names", "DELETE FROM dst.orders USING src.other WHERE orders.id = other.id", true, true},
		{"alias hides relation", "DELETE FROM dst.orders d USING src.other WHERE dst.orders.id = other.id", true, false},
		{"unknown schema", "DELETE FROM dst.orders USING src.other WHERE src.orders.id = other.id", true, false},
		{"independent filters", "delete from accounts a using flags f where a.status = 'active' and f.enabled = true", true, false},
		{"unjoined sibling", "delete from accounts a using flags f, tenants t where a.id = f.account_id", true, false},
		{"transitively joined sibling", "delete from accounts a using flags f, tenants t where t.id = f.tenant_id and a.id = f.account_id", true, true},
		{"optional OR link", "delete from accounts a using flags f where a.id = f.account_id or f.enabled", true, false},
		{"unqualified comparison", "delete from accounts using flags where id = src_id", true, true},
		{
			name:          "single table update",
			sql:           "update users set name = 'x' where id = 1",
			wantHasJoin:   false,
			wantHasJoinOn: false,
		},
		{
			name:          "update from bare relation joined in where",
			sql:           "update website_event w set hostname = s.hostname from session s where s.session_id = w.session_id",
			wantHasJoin:   true,
			wantHasJoinOn: true,
		},
		{
			name:          "update from subquery joined in where",
			sql:           "update website_event w set visit_id = a.id from (select id from sessions) a where w.session_id = a.id",
			wantHasJoin:   true,
			wantHasJoinOn: true,
		},
		{
			name:          "delete using bare relation joined in where",
			sql:           "delete from session_data using ranked_session_data where session_data.id = ranked_session_data.id",
			wantHasJoin:   true,
			wantHasJoinOn: true,
		},
		{
			name:          "update from explicit join with on",
			sql:           "update a set x = b.x from b join c on b.id = c.id where a.id = b.id",
			wantHasJoin:   true,
			wantHasJoinOn: true,
		},
		{
			name:          "update from explicit join with using",
			sql:           "update a set x = b.x from b join c using (id) where a.id = b.id",
			wantHasJoin:   true,
			wantHasJoinOn: true,
		},
		{
			name:          "update from explicit cross join without on",
			sql:           "update a set x = b.x from b cross join c where a.id = b.id",
			wantHasJoin:   true,
			wantHasJoinOn: false,
		},
		{
			name:          "delete using explicit cross join without on",
			sql:           "delete from a using b cross join c where a.id = b.id",
			wantHasJoin:   true,
			wantHasJoinOn: false,
		},
		{
			name:          "delete using source-only filter without target link",
			sql:           "delete from accounts a using purge_flags f where f.enabled",
			wantHasJoin:   true,
			wantHasJoinOn: false,
		},
		{
			name:          "update from source-only filter without target link",
			sql:           "update accounts a set active = false from purge_flags f where f.enabled = true",
			wantHasJoin:   true,
			wantHasJoinOn: false,
		},
		{
			name:          "update from missing where",
			sql:           "update accounts a set active = false from purge_flags f",
			wantHasJoin:   true,
			wantHasJoinOn: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			statement := extractPostgreSQLStatement(t, tt.sql)
			if statement.DML == nil {
				t.Fatalf("expected DML payload, got %#v", statement)
			}
			if statement.DML.HasJoin != tt.wantHasJoin {
				t.Fatalf("HasJoin = %v, want %v", statement.DML.HasJoin, tt.wantHasJoin)
			}
			if statement.DML.HasJoinOn != tt.wantHasJoinOn {
				t.Fatalf("HasJoinOn = %v, want %v", statement.DML.HasJoinOn, tt.wantHasJoinOn)
			}
		})
	}
}
