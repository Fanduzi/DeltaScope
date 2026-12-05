package audit

import (
	"reflect"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func pgColumnNames(snapshot *spec.TableSnapshot) []string {
	if snapshot == nil || snapshot.Columns == nil {
		return nil
	}
	names := make([]string, len(snapshot.Columns))
	for i, column := range snapshot.Columns {
		names[i] = column.Name
	}
	return names
}

func pgStateCreate(schema, name string, columns ...spec.Column) spec.Statement {
	return spec.Statement{
		Dialect: spec.DialectPostgreSQL,
		Kind:    spec.KindDDL,
		DDL: &spec.DDL{
			Operation: spec.DDLOperationCreateTable,
			Table:     &spec.Table{Schema: schema, Name: name},
			Columns:   columns,
		},
	}
}

func pgStateAlter(schema, name string, actions ...spec.Alter) spec.Statement {
	return spec.Statement{
		Dialect: spec.DialectPostgreSQL,
		Kind:    spec.KindDDL,
		DDL: &spec.DDL{
			Operation: spec.DDLOperationAlterTable,
			Table:     &spec.Table{Schema: schema, Name: name},
			Alter:     actions,
		},
	}
}

func pgStateApply(state *pgProspectiveState, statements []spec.Statement) []spec.Statement {
	for i := range statements {
		state.overlayStatement(&statements[i], nil)
		state.advance(statements[i])
	}
	return statements
}

func pgStateColumns(t *testing.T, statement spec.Statement) ([]string, bool, bool) {
	t.Helper()
	if statement.Metadata == nil || statement.Metadata.TargetTable == nil {
		t.Fatalf("expected prospective target metadata, got %+v", statement.Metadata)
	}
	target := statement.Metadata.TargetTable
	return pgColumnNames(target), target.PGProspectiveColumnsKnown, target.PGProspectiveDropDepRisk
}

func TestPGProspectiveColumnsCreateAdmission(t *testing.T) {
	t.Parallel()

	type createCase struct {
		name        string
		columns     []spec.Column
		mutate      func(*spec.DDL)
		ifNotExists bool
		wantKnown   bool
		want        []string
	}
	cases := []createCase{
		{name: "plain ordinary", columns: []spec.Column{{Name: "id"}, {Name: "Email"}}, wantKnown: true, want: []string{"id", "Email"}},
		{name: "zero columns", wantKnown: true, want: []string{}},
		{name: "duplicate exact", columns: []spec.Column{{Name: "id"}, {Name: "id"}}},
		{name: "case-distinct names stay distinct", columns: []spec.Column{{Name: "id"}, {Name: "ID"}}, wantKnown: true, want: []string{"id", "ID"}},
		{name: "system column", columns: []spec.Column{{Name: "ctid"}}},
		{name: "empty name", columns: []spec.Column{{Name: ""}}},
		{name: "like", columns: []spec.Column{{Name: "id"}}, mutate: func(d *spec.DDL) { d.PGCreateLike = []spec.PGCreateLikeSource{{}} }},
		{name: "inherits", columns: []spec.Column{{Name: "id"}}, mutate: func(d *spec.DDL) { d.PGCreateInheritance = &spec.PGCreateInheritance{} }},
		{name: "of type", columns: []spec.Column{{Name: "id"}}, mutate: func(d *spec.DDL) { d.PGCreateTyped = &spec.PGCreateTyped{} }},
		{name: "expression refusal", columns: []spec.Column{{Name: "id"}}, mutate: func(d *spec.DDL) { d.PGCreateExpression = &spec.PGCreateExpressionRefusal{} }},
		{name: "if not exists unknown pre-state", columns: []spec.Column{{Name: "id"}}, ifNotExists: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			create := pgStateCreate("app", "t", tc.columns...)
			if tc.ifNotExists {
				create.DDL.Options = map[string]string{"if_not_exists": "true"}
			}
			if tc.mutate != nil {
				tc.mutate(create.DDL)
			}
			alter := pgStateAlter("app", "t", spec.Alter{Action: "add_column", Name: "next"})
			state := newPGProspectiveState("app", nil)
			applied := pgStateApply(state, []spec.Statement{create, alter})
			got, known, _ := pgStateColumns(t, applied[1])
			if known != tc.wantKnown || (tc.wantKnown && !reflect.DeepEqual(got, tc.want)) {
				t.Fatalf("columns=%v known=%v, want %v/%v", got, known, tc.want, tc.wantKnown)
			}
			if !tc.wantKnown && got != nil {
				t.Fatalf("unadmitted columns must stay nil, got %v", got)
			}
		})
	}

	t.Run("if not exists admitted when provably absent", func(t *testing.T) {
		t.Parallel()
		snapshots := map[[2]string]*spec.TableSnapshot{
			{"app", "t"}: {Schema: "app", Exists: false, Table: &spec.Table{Schema: "app", Name: "t"}},
		}
		create := pgStateCreate("app", "t", spec.Column{Name: "id"})
		create.DDL.Options = map[string]string{"if_not_exists": "true"}
		alter := pgStateAlter("app", "t", spec.Alter{Action: "add_column", Name: "next"})
		state := newPGProspectiveState("app", snapshots)
		applied := pgStateApply(state, []spec.Statement{create, alter})
		got, known, _ := pgStateColumns(t, applied[1])
		if !known || !reflect.DeepEqual(got, []string{"id"}) {
			t.Fatalf("columns=%v known=%v, want [id]/true", got, known)
		}
	})

	t.Run("partitioned and default partition never admit columns", func(t *testing.T) {
		t.Parallel()
		for _, op := range []spec.DDLOperation{spec.DDLOperationCreatePartitionedTable, spec.DDLOperationCreateDefaultPartition} {
			create := pgStateCreate("app", "t", spec.Column{Name: "id"})
			create.DDL.Operation = op
			alter := pgStateAlter("app", "t", spec.Alter{Action: "add_column", Name: "next"})
			state := newPGProspectiveState("app", nil)
			applied := pgStateApply(state, []spec.Statement{create, alter})
			got, known, _ := pgStateColumns(t, applied[1])
			if known || got != nil {
				t.Fatalf("%s admitted columns: %v/%v", op, got, known)
			}
		}
	})
}

func TestPGProspectiveColumnsAlterTransitions(t *testing.T) {
	t.Parallel()

	create := func() spec.Statement {
		return pgStateCreate("app", "t",
			spec.Column{Name: "id"}, spec.Column{Name: "email"}, spec.Column{Name: "Email"})
	}
	cases := []struct {
		name      string
		alter     spec.Alter
		want      []string
		wantKnown bool
		wantRisk  bool
		wantAlter spec.Statement
	}{
		{name: "add absent", alter: spec.Alter{Action: "add_column", Name: "created"}, want: []string{"id", "email", "Email", "created"}, wantKnown: true},
		{name: "add exact duplicate", alter: spec.Alter{Action: "add_column", Name: "Email"}, want: []string{"id", "email", "Email"}, wantKnown: true},
		{name: "add exact case distinct", alter: spec.Alter{Action: "add_column", Name: "EMAIL"}, want: []string{"id", "email", "Email", "EMAIL"}, wantKnown: true},
		{name: "add system", alter: spec.Alter{Action: "add_column", Name: "xmin"}, want: []string{"id", "email", "Email"}, wantKnown: true},
		{name: "drop present", alter: spec.Alter{Action: "drop_column", Name: "email", Options: map[string]string{"if_exists": "false", "cascade": "false"}}, want: []string{"id", "Email"}, wantKnown: true},
		{name: "drop absent", alter: spec.Alter{Action: "drop_column", Name: "missing", Options: map[string]string{"if_exists": "false", "cascade": "false"}}, want: []string{"id", "email", "Email"}, wantKnown: true},
		{name: "drop exact-case miss", alter: spec.Alter{Action: "drop_column", Name: "EMAIL", Options: map[string]string{"if_exists": "true", "cascade": "false"}}, want: []string{"id", "email", "Email"}, wantKnown: true},
		{name: "drop system", alter: spec.Alter{Action: "drop_column", Name: "ctid", Options: map[string]string{"if_exists": "false", "cascade": "false"}}, want: []string{"id", "email", "Email"}, wantKnown: true},
		{name: "rename present", alter: spec.Alter{Action: "rename_column", Name: "email", Column: &spec.AlterColumn{Definition: &spec.Column{Name: "mail"}}}, want: []string{"id", "mail", "Email"}, wantKnown: true},
		{name: "rename exact-case", alter: spec.Alter{Action: "rename_column", Name: "email", Column: &spec.AlterColumn{Definition: &spec.Column{Name: "EMAIL"}}}, want: []string{"id", "EMAIL", "Email"}, wantKnown: true},
		{name: "rename self", alter: spec.Alter{Action: "rename_column", Name: "email", Column: &spec.AlterColumn{Definition: &spec.Column{Name: "email"}}}, want: []string{"id", "email", "Email"}, wantKnown: true},
		{name: "rename occupied", alter: spec.Alter{Action: "rename_column", Name: "email", Column: &spec.AlterColumn{Definition: &spec.Column{Name: "Email"}}}, want: []string{"id", "email", "Email"}, wantKnown: true},
		{name: "rename absent", alter: spec.Alter{Action: "rename_column", Name: "missing", Column: &spec.AlterColumn{Definition: &spec.Column{Name: "x"}}}, want: []string{"id", "email", "Email"}, wantKnown: true},
		{name: "rename system", alter: spec.Alter{Action: "rename_column", Name: "ctid", Column: &spec.AlterColumn{Definition: &spec.Column{Name: "x"}}}, want: []string{"id", "email", "Email"}, wantKnown: true},
		{name: "safe set default", alter: spec.Alter{Action: "set_default", Name: "email"}, want: []string{"id", "email", "Email"}, wantKnown: true},
		{name: "safe set data type", alter: spec.Alter{Action: "set_data_type", Name: "email"}, want: []string{"id", "email", "Email"}, wantKnown: true},
		{name: "safe add constraint", alter: spec.Alter{Action: "add_constraint", Name: "ck"}, want: []string{"id", "email", "Email"}, wantKnown: true},
		{name: "unmodeled action invalidates", alter: spec.Alter{Action: "enable_trigger"}},
		{name: "multi-action invalidates", wantAlter: spec.Statement{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			alter := pgStateAlter("app", "t", tc.alter)
			if tc.name == "multi-action invalidates" {
				alter = pgStateAlter("app", "t",
					spec.Alter{Action: "add_column", Name: "a"},
					spec.Alter{Action: "drop_column", Name: "id", Options: map[string]string{"if_exists": "false", "cascade": "false"}})
			}
			probe := pgStateAlter("app", "t", spec.Alter{Action: "set_default", Name: "id"})
			state := newPGProspectiveState("app", nil)
			applied := pgStateApply(state, []spec.Statement{create(), alter, probe})
			got, known, _ := pgStateColumns(t, applied[2])
			if known != tc.wantKnown || (tc.wantKnown && !reflect.DeepEqual(got, tc.want)) {
				t.Fatalf("columns=%v known=%v, want %v/%v", got, known, tc.want, tc.wantKnown)
			}
		})
	}

	t.Run("dependency risk fails closed on drop", func(t *testing.T) {
		t.Parallel()
		withGenerated := pgStateCreate("app", "g",
			spec.Column{Name: "a"},
			spec.Column{Name: "b", GeneratedWhen: "s"})
		drop := pgStateAlter("app", "g", spec.Alter{Action: "drop_column", Name: "a", Options: map[string]string{"if_exists": "false", "cascade": "false"}})
		probe := pgStateAlter("app", "g", spec.Alter{Action: "set_default", Name: "a"})
		state := newPGProspectiveState("app", nil)
		applied := pgStateApply(state, []spec.Statement{withGenerated, drop, probe})
		if _, known, _ := pgStateColumns(t, applied[1]); !known || !applied[1].Metadata.TargetTable.PGProspectiveDropDepRisk {
			t.Fatalf("generated column must raise dependency risk on the drop statement: %+v", applied[1].Metadata.TargetTable)
		}
		if got, known, _ := pgStateColumns(t, applied[2]); known || got != nil {
			t.Fatalf("risky drop must invalidate tracked columns, got %v/%v", got, known)
		}

		unreferenced := pgStateCreate("app", "u", spec.Column{Name: "a"})
		dropSafe := pgStateAlter("app", "u", spec.Alter{Action: "drop_column", Name: "a", Options: map[string]string{"if_exists": "false", "cascade": "false"}})
		probeSafe := pgStateAlter("app", "u", spec.Alter{Action: "set_default", Name: "b"})
		state = newPGProspectiveState("app", nil)
		appliedSafe := pgStateApply(state, []spec.Statement{unreferenced, dropSafe, probeSafe})
		if got, known, _ := pgStateColumns(t, appliedSafe[2]); !known || !reflect.DeepEqual(got, []string{}) {
			t.Fatalf("safe drop must keep a known empty set, got %v/%v", got, known)
		}
	})

	t.Run("foreign key marks referenced table at risk", func(t *testing.T) {
		t.Parallel()
		parent := pgStateCreate("app", "parent", spec.Column{Name: "id"})
		child := pgStateCreate("app", "child", spec.Column{Name: "parent_id"})
		child.DDL.Constraints = []spec.Constraint{{
			Type: "foreign_key", ReferencedSchema: "app", ReferencedTable: "parent", ReferencedColumns: []string{"id"},
		}}
		drop := pgStateAlter("app", "parent", spec.Alter{Action: "drop_column", Name: "id", Options: map[string]string{"if_exists": "false", "cascade": "false"}})
		state := newPGProspectiveState("app", nil)
		applied := pgStateApply(state, []spec.Statement{parent, child, drop})
		if applied[2].Metadata.TargetTable == nil || !applied[2].Metadata.TargetTable.PGProspectiveDropDepRisk {
			t.Fatalf("referenced parent must carry dependency risk on drop, got %+v", applied[2].Metadata.TargetTable)
		}
	})

	t.Run("add column inline foreign key marks the referenced table", func(t *testing.T) {
		t.Parallel()
		parent := pgStateCreate("app", "parent", spec.Column{Name: "id"})
		child := pgStateCreate("app", "child", spec.Column{Name: "pid"})
		add := pgStateAlter("app", "child", spec.Alter{Action: "add_column", Name: "parent_id", PGForeignKey: &spec.PGForeignKeySelection{
			Reference: spec.Table{Schema: "app", Name: "parent"}, Columns: []string{"parent_id"}, ReferencedColumns: []string{"id"},
		}})
		drop := pgStateAlter("app", "parent", spec.Alter{Action: "drop_column", Name: "id", Options: map[string]string{"if_exists": "false", "cascade": "false"}})
		applied := pgStateApply(newPGProspectiveState("app", nil), []spec.Statement{parent, child, add, drop})
		if applied[3].Metadata.TargetTable == nil || !applied[3].Metadata.TargetTable.PGProspectiveDropDepRisk {
			t.Fatalf("inline ADD COLUMN foreign key must mark the referenced table, got %+v", applied[3].Metadata.TargetTable)
		}
	})

	t.Run("unqualified foreign key contaminates dependency risk", func(t *testing.T) {
		t.Parallel()
		parent := pgStateCreate("app", "parent", spec.Column{Name: "id"})
		child := pgStateCreate("app", "child", spec.Column{Name: "parent_id"})
		child.DDL.Constraints = []spec.Constraint{{Type: "foreign_key", ReferencedTable: "parent"}}
		other := pgStateCreate("app", "other", spec.Column{Name: "x"})
		drop := pgStateAlter("app", "other", spec.Alter{Action: "drop_column", Name: "x", Options: map[string]string{"if_exists": "false", "cascade": "false"}})
		state := newPGProspectiveState("app", nil)
		applied := pgStateApply(state, []spec.Statement{parent, child, other, drop})
		if applied[3].Metadata.TargetTable == nil || !applied[3].Metadata.TargetTable.PGProspectiveDropDepRisk {
			t.Fatalf("unqualified reference must fail closed for every table, got %+v", applied[3].Metadata.TargetTable)
		}
	})

	t.Run("dependent object creation raises global risk", func(t *testing.T) {
		t.Parallel()
		for _, op := range []spec.DDLOperation{
			spec.DDLOperationCreateView, spec.DDLOperationCreateMaterializedView,
			spec.DDLOperationCreateRule, spec.DDLOperationCreateTrigger, spec.DDLOperationCreatePolicy,
			spec.DDLOperationCreateStatistics, spec.DDLOperationCreatePublication,
			spec.DDLOperationAlterPublication, spec.DDLOperationCreateFunction,
			spec.DDLOperationCreateProcedure, spec.DDLOperationAlterPolicy,
		} {
			create := pgStateCreate("app", "t", spec.Column{Name: "id"})
			dependent := spec.Statement{Dialect: spec.DialectPostgreSQL, Kind: spec.KindDDL, DDL: &spec.DDL{Operation: op, ObjectName: "d"}}
			drop := pgStateAlter("app", "t", spec.Alter{Action: "drop_column", Name: "id", Options: map[string]string{"if_exists": "false", "cascade": "false"}})
			state := newPGProspectiveState("app", nil)
			applied := pgStateApply(state, []spec.Statement{create, dependent, drop})
			if applied[2].Metadata.TargetTable == nil || !applied[2].Metadata.TargetTable.PGProspectiveDropDepRisk {
				t.Fatalf("%s must raise global dependency risk, got %+v", op, applied[2].Metadata.TargetTable)
			}
		}
	})

	t.Run("refused or guarded duplicate add skips inline foreign key", func(t *testing.T) {
		t.Parallel()
		for _, add := range []spec.Alter{
			{Action: "add_column", Name: "pid"},
			{Action: "add_column", Name: "pid", PGAddColumnIfNotExists: true},
			{Action: "add_column", Name: "ctid"},
		} {
			add.PGForeignKey = &spec.PGForeignKeySelection{Reference: spec.Table{Schema: "app", Name: "parent"}}
			parent := pgStateCreate("app", "parent", spec.Column{Name: "id"})
			child := pgStateCreate("app", "child", spec.Column{Name: "pid"})
			alter := pgStateAlter("app", "child", add)
			probe := pgStateAlter("app", "parent", spec.Alter{Action: "drop_column", Name: "id"})
			applied := pgStateApply(newPGProspectiveState("app", nil), []spec.Statement{parent, child, alter, probe})
			if _, known, risk := pgStateColumns(t, applied[3]); !known || risk {
				t.Fatalf("ADD COLUMN %s must leave the referenced table known and risk-free, got known=%v risk=%v", add.Name, known, risk)
			}
		}
	})
}

func TestPGProspectiveColumnProofInvalidationScope(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name        string
		advance     func(*pgProspectiveState)
		wantArchive bool
		wantOther   bool
	}{
		{"qualified inheritance", func(s *pgProspectiveState) {
			create := pgStateCreate("app", "child")
			create.DDL.PGCreateInheritance = &spec.PGCreateInheritance{Parents: []spec.PGDestructiveTableTarget{
				{Table: spec.Table{Schema: "app", Name: "parent"}},
			}}
			s.advance(create)
		}, true, true},
		{"ambiguous inheritance", func(s *pgProspectiveState) {
			s.tempShadowed["parent"] = true
			s.invalidateInheritanceParents([]spec.PGDestructiveTableTarget{{Table: spec.Table{Name: "parent"}}})
		}, false, true},
		{"catalog-qualified inheritance", func(s *pgProspectiveState) {
			s.invalidateInheritanceParents([]spec.PGDestructiveTableTarget{{Table: spec.Table{Schema: "app", Name: "parent"}, CatalogQualified: true}})
		}, false, true},
		{"unnamed inheritance", func(s *pgProspectiveState) {
			s.invalidateInheritanceParents([]spec.PGDestructiveTableTarget{{}})
		}, false, false},
		{"multi-action inherit on untracked child", func(s *pgProspectiveState) {
			s.advance(pgStateAlter("app", "existing_child", spec.Alter{Action: "add_column", Name: "extra"}, spec.Alter{Action: "add_inherit", Name: "parent"}))
		}, false, true},
		{"unresolved attach by name", func(s *pgProspectiveState) {
			s.advance(pgStateAlter("app", "root", spec.Alter{Action: "attach_partition", Name: "parent"}))
		}, false, true},
		{"unresolved attach without name", func(s *pgProspectiveState) {
			s.advance(pgStateAlter("app", "root", spec.Alter{Action: "attach_partition"}))
		}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			state := newPGProspectiveState("app", nil)
			targets := map[pgTableKey]bool{
				{schema: "app", table: "parent"}:     false,
				{schema: "archive", table: "parent"}: tc.wantArchive,
				{schema: "app", table: "other"}:      tc.wantOther,
			}
			for key := range targets {
				state.advance(pgStateCreate(key.schema, key.table, spec.Column{Name: "id", GeneratedWhen: "always"}))
			}
			tc.advance(state)
			for key, want := range targets {
				_, known := state.prospectiveColumns[key]
				if known != want || state.columnDepRisk[key] != want || state.lookup(key) != pgProspectivePresent {
					t.Errorf("%+v column proof = %v, risk = %v, want both %v and table present", key, known, state.columnDepRisk[key], want)
				}
			}
		})
	}
}

func TestPGProspectiveColumnsMoveAndInvalidation(t *testing.T) {
	t.Parallel()

	t.Run("rename table moves columns", func(t *testing.T) {
		t.Parallel()
		rename := pgStateAlter("app", "t", spec.Alter{Action: "rename_table", Options: map[string]string{"new_name": "t2"}})
		probe := pgStateAlter("app", "t2", spec.Alter{Action: "set_default", Name: "x"})
		state := newPGProspectiveState("app", nil)
		applied := pgStateApply(state, []spec.Statement{pgStateCreate("app", "t", spec.Column{Name: "a"}), rename, probe})
		if got, known, _ := pgStateColumns(t, applied[2]); !known || !reflect.DeepEqual(got, []string{"a"}) {
			t.Fatalf("rename must move columns, got %v/%v", got, known)
		}
		if got, known, _ := pgStateColumns(t, applied[1]); !known || !reflect.DeepEqual(got, []string{"a"}) {
			t.Fatalf("rename statement overlay must show the pre-move columns, got %v/%v", got, known)
		}
	})

	t.Run("set schema moves columns", func(t *testing.T) {
		t.Parallel()
		move := pgStateAlter("app", "t", spec.Alter{Action: "set_schema", Options: map[string]string{"new_schema": "archive"}})
		probe := pgStateAlter("archive", "t", spec.Alter{Action: "set_default", Name: "x"})
		state := newPGProspectiveState("app", nil)
		applied := pgStateApply(state, []spec.Statement{pgStateCreate("app", "t", spec.Column{Name: "a"}), move, probe})
		if got, known, _ := pgStateColumns(t, applied[2]); !known || !reflect.DeepEqual(got, []string{"a"}) {
			t.Fatalf("set schema must move columns, got %v/%v", got, known)
		}
	})

	t.Run("schema and name invalidation clear columns", func(t *testing.T) {
		t.Parallel()
		state := newPGProspectiveState("app", nil)
		create := pgStateCreate("app", "t", spec.Column{Name: "a"})
		state.advance(create)
		if _, ok := state.prospectiveColumns[pgTableKey{schema: "app", table: "t"}]; !ok {
			t.Fatal("create must track columns")
		}
		state.invalidateName("t")
		if len(state.prospectiveColumns) != 0 || len(state.columnDepRisk) != 0 {
			t.Fatalf("invalidateName must clear columns, got %+v", state.prospectiveColumns)
		}
		state.advance(create)
		state.invalidateSchema("app")
		if len(state.prospectiveColumns) != 0 {
			t.Fatalf("invalidateSchema must clear columns, got %+v", state.prospectiveColumns)
		}
		state.advance(create)
		state.contaminateAll()
		if len(state.prospectiveColumns) != 0 || !state.allColumnDepRisk {
			t.Fatalf("contaminateAll must clear columns and raise global risk, got %+v risk=%v", state.prospectiveColumns, state.allColumnDepRisk)
		}
	})

	t.Run("overlay never aliases internal columns", func(t *testing.T) {
		t.Parallel()
		create := pgStateCreate("app", "t", spec.Column{Name: "a"})
		first := pgStateAlter("app", "t", spec.Alter{Action: "set_default", Name: "a"})
		second := pgStateAlter("app", "t", spec.Alter{Action: "set_default", Name: "a"})
		state := newPGProspectiveState("app", nil)
		applied := pgStateApply(state, []spec.Statement{create, first, second})
		applied[1].Metadata.TargetTable.Columns[0].Name = "mutated"
		if got, _, _ := pgStateColumns(t, applied[2]); !reflect.DeepEqual(got, []string{"a"}) {
			t.Fatalf("overlay columns must be fresh slices, got %v", got)
		}
	})
}
