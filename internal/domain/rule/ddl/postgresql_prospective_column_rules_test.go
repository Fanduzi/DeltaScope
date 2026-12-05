package ddl

import (
	"context"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func pgProspectiveColumnStatement(columns []string, alter spec.Alter) spec.Statement {
	snapshot := &spec.TableSnapshot{
		Schema: "public", Exists: true, Table: &spec.Table{Schema: "public", Name: "t"},
		Prospective: true, PGProspectiveColumnsKnown: true,
		PrimaryKeyUnknown: true, IndexesUnknown: true, ConstraintsUnknown: true,
	}
	for _, name := range columns {
		snapshot.Columns = append(snapshot.Columns, spec.Column{Name: name})
	}
	return spec.Statement{
		Dialect: spec.DialectPostgreSQL, Kind: spec.KindDDL,
		DDL: &spec.DDL{
			Operation: spec.DDLOperationAlterTable,
			Table:     &spec.Table{Name: "t"},
			Alter:     []spec.Alter{alter},
		},
		Metadata: &spec.Metadata{Schema: "public", TargetTable: snapshot},
	}
}

func pgProspectiveIndexStatement(columns []string, include []string, exists bool) spec.Statement {
	snapshot := &spec.TableSnapshot{
		Schema: "public", Exists: exists, Table: &spec.Table{Schema: "public", Name: "t"},
		Prospective: true, PGProspectiveColumnsKnown: true,
		PrimaryKeyUnknown: true, IndexesUnknown: true, ConstraintsUnknown: true,
	}
	if exists {
		for _, name := range columns {
			snapshot.Columns = append(snapshot.Columns, spec.Column{Name: name})
		}
	}
	return spec.Statement{
		Dialect: spec.DialectPostgreSQL, Kind: spec.KindDDL,
		DDL: &spec.DDL{
			Operation: spec.DDLOperationCreateIndex,
			Table:     &spec.Table{Name: "t"},
			Indexes:   []spec.Index{{Name: "idx", Columns: columns, IncludedColumns: include}},
		},
		Metadata: &spec.Metadata{Schema: "public", TargetTable: snapshot},
	}
}

func TestPGProspectiveColumnIdentityTarget(t *testing.T) {
	t.Parallel()

	columns := []string{"id", "Email"}
	for _, tc := range []struct {
		name, action, source, destination, ruleID, reason, missing string
		guard, depRisk                                             bool
	}{
		{name: "add absent", action: "add_column", source: "next", ruleID: ruleIDAlterAddColumnExistsForbid},
		{name: "add present", action: "add_column", source: "Email", ruleID: ruleIDAlterAddColumnExistsForbid, reason: "column_already_exists"},
		{name: "add present guarded", action: "add_column", source: "Email", ruleID: ruleIDAlterAddColumnExistsForbid, guard: true},
		{name: "add exact-case distinct", action: "add_column", source: "email", ruleID: ruleIDAlterAddColumnExistsForbid},
		{name: "add system", action: "add_column", source: "ctid", ruleID: ruleIDAlterAddColumnExistsForbid, reason: "system_column_name_conflict"},
		{name: "rename source present", action: "rename_column", source: "Email", ruleID: ruleIDAlterRenameColumnExistsRequire},
		{name: "rename source exact-case miss", action: "rename_column", source: "email", ruleID: ruleIDAlterRenameColumnExistsRequire, reason: "column_absent"},
		{name: "rename source system", action: "rename_column", source: "ctid", ruleID: ruleIDAlterRenameColumnExistsRequire, reason: "system_column_inapplicable"},
		{name: "rename target absent", action: "rename_column", source: "Email", destination: "mail", ruleID: ruleIDAlterRenameColumnTargetExistsForbid},
		{name: "rename target occupied", action: "rename_column", source: "Email", destination: "id", ruleID: ruleIDAlterRenameColumnTargetExistsForbid, reason: "column_already_exists"},
		{name: "rename target self", action: "rename_column", source: "id", destination: "id", ruleID: ruleIDAlterRenameColumnTargetExistsForbid, reason: "column_already_exists"},
		{name: "rename target system", action: "rename_column", source: "id", destination: "ctid", ruleID: ruleIDAlterRenameColumnTargetExistsForbid, reason: "system_column_name_conflict"},
		{name: "rename target absent source", action: "rename_column", source: "missing", destination: "id", ruleID: ruleIDAlterRenameColumnTargetExistsForbid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			alter := spec.Alter{Action: tc.action, Name: tc.source}
			if tc.action == "rename_column" {
				alter.Column = &spec.AlterColumn{Definition: &spec.Column{Name: tc.destination}}
			}
			alter.PGAddColumnIfNotExists = tc.guard
			statement := pgProspectiveColumnStatement(columns, alter)
			statement.Metadata.TargetTable.PGProspectiveDropDepRisk = tc.depRisk
			reason, missing := pgColumnIdentityTarget(statement, 0, tc.ruleID)
			if reason != tc.reason || missing != tc.missing {
				t.Fatalf("reason=%q missing=%q, want %q/%q", reason, missing, tc.reason, tc.missing)
			}
			if tc.action == "add_column" && pgAddColumnNoop(statement, 0) != (tc.guard && tc.reason == "") {
				t.Fatalf("unexpected add-column no-op answer")
			}
		})
	}
}

func TestPGProspectiveColumnGuardsFallBack(t *testing.T) {
	t.Parallel()

	base := func() spec.Statement {
		return pgProspectiveColumnStatement([]string{"id"}, spec.Alter{Action: "add_column", Name: "id"})
	}
	mutations := map[string]func(*spec.Statement){
		"not prospective": func(s *spec.Statement) { s.Metadata.TargetTable.Prospective = false },
		"columns unknown": func(s *spec.Statement) { s.Metadata.TargetTable.PGProspectiveColumnsKnown = false },
		"table absent":    func(s *spec.Statement) { s.Metadata.TargetTable.Exists = false },
		"table if exists": func(s *spec.Statement) { s.DDL.PGTableIfExists = true },
		"catalog":         func(s *spec.Statement) { s.DDL.PGTableCatalogQualified = true },
		"temporary":       func(s *spec.Statement) { s.DDL.PGTableTemporary = true },
		"multi-action": func(s *spec.Statement) {
			s.DDL.Alter = append(s.DDL.Alter, spec.Alter{Action: "drop_column", Name: "id"})
		},
		"no target table": func(s *spec.Statement) { s.Metadata.TargetTable = nil },
		"no metadata":     func(s *spec.Statement) { s.Metadata = nil },
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			statement := base()
			mutate(&statement)
			if _, bound := pgProspectiveColumnsBound(statement); bound {
				t.Fatalf("%s must not admit the prospective column path", name)
			}
			if reason, _ := pgColumnIdentityTarget(statement, 0, ruleIDAlterAddColumnExistsForbid); reason != "" {
				t.Fatalf("%s must not resolve a finding from prospective columns: %q", name, reason)
			}
			if noop := pgAddColumnNoop(statement, 0); noop {
				t.Fatalf("%s must not claim a prospective no-op", name)
			}
			if _, _, missing := pgDropColumnTarget(statement, 0); missing == "" {
				t.Fatalf("%s must not resolve DROP COLUMN from prospective columns", name)
			}
		})
	}

	t.Run("live catalog still answers", func(t *testing.T) {
		t.Parallel()
		statement := base()
		statement.Metadata.TargetTable.Prospective = false
		statement.Metadata.Instance = &spec.InstanceFacts{Version: "PostgreSQL 17.7"}
		statement.Metadata.TargetTable.PGColumns = &spec.PGColumnCatalog{Ordinary: true, Columns: []spec.PGColumnState{{Name: "id"}}}
		reason, missing := pgColumnIdentityTarget(statement, 0, ruleIDAlterAddColumnExistsForbid)
		if reason != "column_already_exists" || missing != "" {
			t.Fatalf("live catalog path regressed: %q/%q", reason, missing)
		}
	})
}

func TestPGProspectiveDropColumnTarget(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, column, guard, cascade string
		depRisk, wantNoop            bool
		wantReason, wantMissing      string
	}{
		{name: "present", column: "id", guard: "false", cascade: "false"},
		{name: "present cascade", column: "id", guard: "false", cascade: "true"},
		{name: "present dependency", column: "id", guard: "false", cascade: "false", depRisk: true, wantMissing: "column.pg_dependencies"},
		{name: "present dependency cascade", column: "id", guard: "false", cascade: "true", depRisk: true},
		{name: "present dependency missing cascade", column: "id", guard: "false", depRisk: true, wantMissing: "column.pg_dependencies"},
		{name: "missing name", column: "", guard: "false", cascade: "false", wantMissing: "target_table.pg_columns"},
		{name: "absent", column: "missing", guard: "false", cascade: "false", wantReason: "column_absent"},
		{name: "absent if exists", column: "missing", guard: "true", cascade: "false", wantNoop: true},
		{name: "absent dependency if exists", column: "missing", guard: "true", cascade: "false", depRisk: true, wantNoop: true},
		{name: "system", column: "ctid", guard: "false", cascade: "false", wantReason: "system_column_inapplicable"},
		{name: "missing guard", column: "id", wantMissing: "column.if_exists"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			alter := spec.Alter{Action: "drop_column", Name: tc.column}
			if tc.guard != "" || tc.cascade != "" {
				alter.Options = map[string]string{"if_exists": tc.guard, "cascade": tc.cascade}
			}
			statement := pgProspectiveColumnStatement([]string{"id"}, alter)
			statement.Metadata.TargetTable.PGProspectiveDropDepRisk = tc.depRisk
			noop, reason, missing := pgDropColumnTarget(statement, 0)
			if noop != tc.wantNoop || reason != tc.wantReason || missing != tc.wantMissing {
				t.Fatalf("noop=%v reason=%q missing=%q, want %v/%q/%q", noop, reason, missing, tc.wantNoop, tc.wantReason, tc.wantMissing)
			}
			gaps := pgDropColumnEvidenceGaps(statement)
			if tc.wantMissing == "" && len(gaps) != 0 {
				t.Fatalf("expected no gaps, got %+v", gaps)
			}
			if tc.wantMissing != "" && len(gaps) != 1 {
				t.Fatalf("expected one gap for %q, got %+v", tc.wantMissing, gaps)
			}
		})
	}
}

func TestPGProspectiveCreateIndexColumns(t *testing.T) {
	t.Parallel()

	ruleUnderTest := createIndexColumnsExistRule{ruleID: ruleIDCreateIndexColumnsExistRequire, required: true, level: rule.LevelBlocker}

	evaluate := func(t *testing.T, statement spec.Statement) []rule.Finding {
		t.Helper()
		if !ruleUnderTest.AppliesTo(statement) {
			t.Fatalf("expected PG prospective CREATE INDEX to apply")
		}
		findings, err := ruleUnderTest.Evaluate(context.Background(), statement)
		if err != nil {
			t.Fatalf("evaluate: %v", err)
		}
		if gaps := ruleUnderTest.EvidenceGaps(statement); len(gaps) != 0 {
			t.Fatalf("PG prospective CREATE INDEX must never emit unknown_table_state gaps: %+v", gaps)
		}
		return findings
	}

	for _, tc := range []struct {
		name    string
		columns []string
		include []string
	}{
		{name: "valid key", columns: []string{"id"}},
		{name: "valid exact case", columns: []string{"Email"}},
		{name: "missing key", columns: []string{"missing"}},
		{name: "case mismatch", columns: []string{"email"}},
		{name: "missing include", columns: []string{"id"}, include: []string{"missing"}},
		{name: "expression index", columns: nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			statement := pgProspectiveIndexStatement([]string{"id", "Email"}, tc.include, true)
			statement.DDL.Indexes[0].Columns = tc.columns
			findings := evaluate(t, statement)
			wantFindings := 0
			if tc.name == "missing key" || tc.name == "case mismatch" || tc.name == "missing include" {
				wantFindings = 1
			}
			if len(findings) != wantFindings {
				t.Fatalf("findings=%+v, want %d", findings, wantFindings)
			}
			if wantFindings == 1 && findings[0].Level != rule.LevelBlocker {
				t.Fatalf("expected blocker, got %s", findings[0].Level)
			}
		})
	}

	t.Run("absent table emits one table_not_found blocker", func(t *testing.T) {
		t.Parallel()
		statement := pgProspectiveIndexStatement(nil, nil, false)
		findings := evaluate(t, statement)
		if len(findings) != 1 || findings[0].Metadata["reason"] != "table_not_found" {
			t.Fatalf("findings=%+v, want one table_not_found", findings)
		}
	})

	t.Run("non-prospective PG stays out", func(t *testing.T) {
		t.Parallel()
		statement := pgProspectiveIndexStatement([]string{"missing"}, nil, true)
		statement.Metadata.TargetTable.Prospective = false
		if ruleUnderTest.AppliesTo(statement) {
			t.Fatal("non-prospective PG CREATE INDEX must stay on its legacy contract")
		}
	})

	t.Run("unknown prospective columns stay out", func(t *testing.T) {
		t.Parallel()
		statement := pgProspectiveIndexStatement([]string{"missing"}, nil, true)
		statement.Metadata.TargetTable.PGProspectiveColumnsKnown = false
		if ruleUnderTest.AppliesTo(statement) {
			t.Fatal("prospective target without proven columns must stay out")
		}
	})

	t.Run("mysql applies unchanged", func(t *testing.T) {
		t.Parallel()
		statement := pgProspectiveIndexStatement([]string{"id"}, nil, true)
		statement.Dialect = spec.DialectMySQL
		statement.DDL.Alter = []spec.Alter{{Action: "create_index", Name: "idx"}}
		if !ruleUnderTest.AppliesTo(statement) {
			t.Fatal("MySQL CREATE INDEX applicability regressed")
		}
	})
}

func TestPGProspectiveHasColumnExactCase(t *testing.T) {
	t.Parallel()

	snapshot := &spec.TableSnapshot{Columns: []spec.Column{{Name: "Email"}, {Name: "id"}}}
	for _, tc := range []struct {
		name string
		want bool
	}{
		{"Email", true}, {"email", false}, {"id", true}, {"", false},
	} {
		if got := pgProspectiveHasColumn(snapshot, tc.name); got != tc.want {
			t.Fatalf("pgProspectiveHasColumn(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}
	if pgProspectiveHasColumn(nil, "id") {
		t.Fatal("nil snapshot must not claim a column")
	}
}
