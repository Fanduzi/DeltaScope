package tidbparser

import (
	"context"
	"testing"
)

// TestMySQLRoutineParameterModeling pins the declared direction, name and type
// of each routine parameter. The audit rules consume the name (shadowing and
// PREPARE resolution) while direction and type are declaration facts, so a
// regression that dropped either would otherwise stay invisible: the existing
// golden case only asserts zero findings and complete coverage.
func TestMySQLRoutineParameterModeling(t *testing.T) {
	for _, test := range []struct {
		name string
		sql  string
		want []struct{ direction, name, varType string }
	}{
		{
			name: "procedure directions and types",
			sql:  "CREATE PROCEDURE d.p(IN a INT, OUT b VARCHAR(32), INOUT c DECIMAL(10,2)) SELECT 1",
			want: []struct{ direction, name, varType string }{
				{"in", "a", "int"},
				{"out", "b", "varchar(32)"},
				{"inout", "c", "decimal(10,2)"},
			},
		},
		{
			name: "procedure parameter without a direction keyword",
			sql:  "CREATE PROCEDURE d.p(a INT) SELECT 1",
			want: []struct{ direction, name, varType string }{{"", "a", "int"}},
		},
		{
			name: "function parameters carry no direction",
			sql:  "CREATE FUNCTION d.f(x INT, y VARCHAR(8)) RETURNS INT RETURN 1",
			want: []struct{ direction, name, varType string }{{"", "x", "int"}, {"", "y", "varchar(8)"}},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			parsed, err := New().Parse(context.Background(), test.sql)
			if err != nil || len(parsed.Statements) != 1 {
				t.Fatalf("parse %q returned %v, %v", test.sql, parsed, err)
			}
			routine, ok := parsed.Statements[0].(*routineStatement)
			if !ok || routine.declaration == nil {
				t.Fatalf("expected modeled routine, got %T", parsed.Statements[0])
			}
			got := routine.declaration.Params
			if len(got) != len(test.want) {
				t.Fatalf("parameters = %d (%+v), want %d", len(got), got, len(test.want))
			}
			for i, want := range test.want {
				if got[i].Direction != want.direction || got[i].Name != want.name || got[i].VarType != want.varType {
					t.Fatalf("parameter %d = {direction:%q name:%q type:%q}, want {direction:%q name:%q type:%q}",
						i, got[i].Direction, got[i].Name, got[i].VarType, want.direction, want.name, want.varType)
				}
			}
			if !routine.declaration.ParamsPresent {
				t.Fatalf("ParamsPresent = false for %q", test.sql)
			}
		})
	}
}
