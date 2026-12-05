package audit

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func pgTestCreateTable(schema, name string) spec.Statement {
	return spec.Statement{
		Dialect: spec.DialectPostgreSQL,
		Kind:    spec.KindDDL,
		Line:    1,
		Column:  1,
		DDL: &spec.DDL{
			Operation: spec.DDLOperationCreateTable,
			Table:     &spec.Table{Schema: schema, Name: name},
		},
	}
}

func pgTestAlterTable(schema, name string, actions ...spec.Alter) spec.Statement {
	if len(actions) == 0 {
		actions = []spec.Alter{{Action: "add_column", Name: "c"}}
	}
	return spec.Statement{
		Dialect: spec.DialectPostgreSQL,
		Kind:    spec.KindDDL,
		Line:    1,
		Column:  1,
		DDL: &spec.DDL{
			Operation: spec.DDLOperationAlterTable,
			Table:     &spec.Table{Schema: schema, Name: name},
			Alter:     actions,
		},
	}
}

func pgTestDropTable(cascade bool, targets ...spec.Table) spec.Statement {
	ddl := &spec.DDL{
		Operation: spec.DDLOperationDropTable,
		Targets:   targets,
	}
	if len(targets) > 0 {
		t := targets[0]
		ddl.Table = &t
	}
	destructive := &spec.PGDestructiveTable{Cascade: cascade}
	for _, target := range targets {
		destructive.Targets = append(destructive.Targets, spec.PGDestructiveTableTarget{Table: target})
	}
	ddl.PGDestructiveTable = destructive
	return spec.Statement{
		Dialect: spec.DialectPostgreSQL,
		Kind:    spec.KindDDL,
		Line:    1,
		Column:  1,
		DDL:     ddl,
	}
}

func pgTestDML(op spec.DMLOperation, targets ...spec.Table) spec.Statement {
	return spec.Statement{
		Dialect: spec.DialectPostgreSQL,
		Kind:    spec.KindDML,
		Line:    1,
		Column:  1,
		DML: &spec.DML{
			Operation:       op,
			Tables:          targets,
			MutationTargets: targets,
		},
	}
}

func assertProspectiveSnapshot(t *testing.T, stmt spec.Statement, wantExists bool, wantSchema, wantTable string) {
	t.Helper()
	if stmt.Metadata == nil || stmt.Metadata.TargetTable == nil {
		t.Fatalf("expected prospective TargetTable (%v %s.%s), got metadata=%+v", wantExists, wantSchema, wantTable, stmt.Metadata)
	}
	got := stmt.Metadata.TargetTable
	if !got.Prospective {
		t.Fatalf("expected Prospective=true, got %+v", got)
	}
	if got.Exists != wantExists {
		t.Fatalf("TargetTable.Exists = %v, want %v", got.Exists, wantExists)
	}
	if got.Schema != wantSchema {
		t.Fatalf("TargetTable.Schema = %q, want %q", got.Schema, wantSchema)
	}
	if got.Table == nil || got.Table.Schema != wantSchema || got.Table.Name != wantTable {
		t.Fatalf("TargetTable.Table = %+v, want {%q %q}", got.Table, wantSchema, wantTable)
	}
	if got.PGRelation != (spec.PGRelationState{}) || got.PGColumns != nil || got.PGConstraints != nil ||
		got.PrimaryKey != nil || got.Indexes != nil || got.Constraints != nil || got.Options != nil {
		t.Fatalf("prospective snapshot must never carry live catalog/member/option proof, got %+v", got)
	}
	if wantExists && (!got.PrimaryKeyUnknown || !got.IndexesUnknown || !got.ConstraintsUnknown) {
		t.Fatalf("prospective present snapshot must mark member collections unknown, got %+v", got)
	}
	if !wantExists && (got.Columns != nil || got.PGProspectiveColumnsKnown || got.PGProspectiveDropDepRisk) {
		t.Fatalf("prospective absent snapshot must not carry column proof, got %+v", got)
	}
}

func TestPGProspectiveCloneAndJSONOmission(t *testing.T) {
	t.Parallel()

	snap := &spec.TableSnapshot{
		Schema:                    "public",
		Exists:                    true,
		Table:                     &spec.Table{Schema: "public", Name: "t"},
		Prospective:               true,
		Columns:                   []spec.Column{{Name: "t"}},
		PGProspectiveColumnsKnown: true,
		PGProspectiveDropDepRisk:  true,
	}
	cloned := cloneTableSnapshot(snap)
	if !cloned.Prospective || !cloned.PGProspectiveColumnsKnown || !cloned.PGProspectiveDropDepRisk {
		t.Fatalf("cloneTableSnapshot lost prospective column facts: %+v", cloned)
	}
	if !reflect.DeepEqual(snap, cloned) {
		t.Fatalf("clone mismatch:\n got %+v\nwant %+v", cloned, snap)
	}

	rawSnap, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("marshal TableSnapshot: %v", err)
	}
	for _, forbidden := range []string{"Prospective", "prospective", "PGProspectiveColumnsKnown", "PGProspectiveDropDepRisk", "DropDepRisk"} {
		if strings.Contains(string(rawSnap), forbidden) {
			t.Fatalf("prospective fields must not serialize into JSON: %s", rawSnap)
		}
	}

	ddl := &spec.DDL{
		Operation:        spec.DDLOperationCreateTable,
		Table:            &spec.Table{Name: "tmp"},
		PGTableTemporary: true,
	}
	rawDDL, err := json.Marshal(ddl)
	if err != nil {
		t.Fatalf("marshal DDL: %v", err)
	}
	if strings.Contains(string(rawDDL), "PGTableTemporary") || strings.Contains(string(rawDDL), "temporary") {
		t.Fatalf("PGTableTemporary must not serialize into JSON: %s", rawDDL)
	}

	rawExtraDDL, err := json.Marshal(&spec.DDL{
		Operation:     spec.DDLOperationDropSchema,
		ObjectName:    "app",
		PGDropSchemas: []string{"app", "archive"},
		PGDropCascade: true,
		Alter: []spec.Alter{{
			Action:            "attach_partition",
			Name:              "p1",
			PGPartitionTarget: &spec.PGDestructiveTableTarget{Table: spec.Table{Schema: "app", Name: "p1"}},
		}},
	})
	if err != nil {
		t.Fatalf("marshal extra DDL: %v", err)
	}
	for _, forbidden := range []string{"PGDropSchemas", "PGDropCascade", "PGPartitionTarget", "archive"} {
		if strings.Contains(string(rawExtraDDL), forbidden) {
			t.Fatalf("private DDL field %q leaked into JSON: %s", forbidden, rawExtraDDL)
		}
	}

	rawDML, err := json.Marshal(&spec.DML{
		Operation:                spec.DMLOperationInsert,
		Tables:                   []spec.Table{{Schema: "public", Name: "t"}},
		PGTargetCatalogQualified: true,
	})
	if err != nil {
		t.Fatalf("marshal DML: %v", err)
	}
	if strings.Contains(string(rawDML), "PGTargetCatalogQualified") || strings.Contains(string(rawDML), "catalog") {
		t.Fatalf("PGTargetCatalogQualified must not serialize into JSON: %s", rawDML)
	}

	rawMeta, err := json.Marshal(&spec.Metadata{
		Schema:        "public",
		PGTargetStale: true,
	})
	if err != nil {
		t.Fatalf("marshal Metadata: %v", err)
	}
	if strings.Contains(string(rawMeta), "PGTargetStale") || strings.Contains(string(rawMeta), "stale") {
		t.Fatalf("PGTargetStale must not serialize into JSON: %s", rawMeta)
	}
}

func TestPGProspectiveCreateOverlayTargetsAndNonMutation(t *testing.T) {
	t.Parallel()

	preBatch := &spec.TableSnapshot{
		Schema:        "public",
		Exists:        false,
		Table:         &spec.Table{Schema: "public", Name: "t"},
		PGRelation:    spec.PGRelationState{Name: "t"},
		PGConstraints: []spec.PGConstraintState{},
		Options:       map[string]string{"table_rows": "999"},
	}
	preBatchCopy := cloneTableSnapshot(preBatch)

	createPart := spec.Statement{
		Dialect: spec.DialectPostgreSQL,
		Kind:    spec.KindDDL,
		DDL: &spec.DDL{
			Operation: spec.DDLOperationCreatePartitionedTable,
			Table:     &spec.Table{Schema: "app", Name: "events"},
		},
	}
	createDefPart := spec.Statement{
		Dialect: spec.DialectPostgreSQL,
		Kind:    spec.KindDDL,
		DDL: &spec.DDL{
			Operation: spec.DDLOperationCreateDefaultPartition,
			Table:     &spec.Table{Schema: "app", Name: "events_default"},
		},
	}
	createIdx := spec.Statement{
		Dialect: spec.DialectPostgreSQL,
		Kind:    spec.KindDDL,
		DDL: &spec.DDL{
			Operation: spec.DDLOperationCreateIndex,
			Table:     &spec.Table{Name: "t"},
		},
	}
	truncateStmt := spec.Statement{
		Dialect: spec.DialectPostgreSQL,
		Kind:    spec.KindDDL,
		DDL: &spec.DDL{
			Operation: spec.DDLOperationTruncateTable,
			Table:     &spec.Table{Name: "t"},
		},
		Metadata: &spec.Metadata{Schema: "public", TargetTable: preBatch},
	}
	multiTargetDML := pgTestDML(spec.DMLOperationDelete, spec.Table{Name: "t"}, spec.Table{Name: "other"})
	multiTargetDML.Metadata = &spec.Metadata{Schema: "public", TargetTable: preBatch}

	statements := []spec.Statement{
		func() spec.Statement {
			s := pgTestCreateTable("", "t")
			s.Metadata = &spec.Metadata{Schema: "public", TargetTable: preBatch}
			return s
		}(),
		func() spec.Statement {
			s := pgTestAlterTable("", "t")
			s.Metadata = &spec.Metadata{Schema: "public", TargetTable: preBatch}
			return s
		}(),
		createIdx,
		truncateStmt,
		pgTestDML(spec.DMLOperationInsert, spec.Table{Name: "t"}),
		pgTestDML(spec.DMLOperationUpdate, spec.Table{Name: "t"}),
		pgTestDML(spec.DMLOperationDelete, spec.Table{Name: "t"}),
		multiTargetDML,
		createPart,
		pgTestAlterTable("app", "events"),
		createDefPart,
		pgTestAlterTable("app", "events_default"),
	}

	snapshots := map[[2]string]*spec.TableSnapshot{{"public", "t"}: preBatch}
	session := &pgEnrichmentSession{
		request:     &MetadataRequest{Schema: "public"},
		statements:  statements,
		snapshots:   snapshots,
		prospective: newPGProspectiveState("public", snapshots),
	}
	applyPGProspectiveState(session, nil)

	// Untracked first statement keeps exact pre-batch snapshot pointer.
	if statements[0].Metadata.TargetTable != preBatch {
		t.Fatalf("statement 0 must retain exact pre-batch snapshot")
	}
	// Statements 1..6 get prospective presence on public.t.
	for _, idx := range []int{1, 2, 3, 4, 5, 6} {
		assertProspectiveSnapshot(t, statements[idx], true, "public", "t")
	}
	// Multi-target DML is not overlaid.
	if statements[7].Metadata.TargetTable != preBatch {
		t.Fatalf("multi-target DML must not be overlaid with single-target prospective snapshot")
	}
	// Partitioned root and default partition creations establish prospective presence.
	assertProspectiveSnapshot(t, statements[9], true, "app", "events")
	assertProspectiveSnapshot(t, statements[11], true, "app", "events_default")
	// Pre-batch provider snapshot must never be mutated.
	if !reflect.DeepEqual(preBatch, preBatchCopy) {
		t.Fatalf("provider snapshot mutated:\n got %+v\nwant %+v", preBatch, preBatchCopy)
	}
}

func TestPGProspectiveDropAndCascadeTransitions(t *testing.T) {
	t.Parallel()

	snapA := &spec.TableSnapshot{Schema: "public", Exists: true, Table: &spec.Table{Schema: "public", Name: "a"}, Options: map[string]string{"table_rows": "5000"}}
	snapB := &spec.TableSnapshot{Schema: "public", Exists: true, Table: &spec.Table{Schema: "public", Name: "b"}, Options: map[string]string{"table_rows": "5000"}}

	t.Run("cascade marks dropped target absent and contaminates unrelated tables", func(t *testing.T) {
		t.Parallel()
		statements := []spec.Statement{
			pgTestCreateTable("", "b"),
			pgTestDropTable(true, spec.Table{Name: "a"}),
			func() spec.Statement {
				s := pgTestAlterTable("", "a")
				s.Metadata = &spec.Metadata{Schema: "public", TargetTable: snapA}
				return s
			}(),
			func() spec.Statement {
				s := pgTestAlterTable("", "b")
				s.Metadata = &spec.Metadata{Schema: "public", TargetTable: snapB}
				return s
			}(),
			pgTestCreateTable("", "b"),
			pgTestAlterTable("", "b"),
		}
		snapshots := map[[2]string]*spec.TableSnapshot{{"public", "a"}: snapA, {"public", "b"}: snapB}
		session := &pgEnrichmentSession{
			request:     &MetadataRequest{Schema: "public"},
			statements:  statements,
			snapshots:   snapshots,
			prospective: newPGProspectiveState("public", snapshots),
		}
		applyPGProspectiveState(session, nil)

		assertProspectiveSnapshot(t, statements[2], false, "public", "a")
		if statements[3].Metadata.TargetTable != nil {
			t.Fatalf("DROP CASCADE must withhold stale pre-batch snapshot on unrelated table b, got %+v", statements[3].Metadata.TargetTable)
		}
		// Explicitly re-establishing b after CASCADE restores prospective presence for b.
		assertProspectiveSnapshot(t, statements[5], true, "public", "b")
	})

	t.Run("later contamination clears previously dropped cascade target", func(t *testing.T) {
		t.Parallel()
		unsupported := spec.Statement{
			Dialect:     spec.DialectPostgreSQL,
			Kind:        spec.KindUnknown,
			Unsupported: &spec.UnsupportedDetail{Feature: "unknown"},
		}
		statements := []spec.Statement{
			pgTestDropTable(true, spec.Table{Name: "a"}),
			unsupported,
			func() spec.Statement {
				s := pgTestAlterTable("", "a")
				s.Metadata = &spec.Metadata{Schema: "public", TargetTable: snapA}
				return s
			}(),
		}
		session := &pgEnrichmentSession{
			request:     &MetadataRequest{Schema: "public"},
			statements:  statements,
			prospective: newPGProspectiveState("public", nil),
		}
		applyPGProspectiveState(session, nil)

		if statements[2].Metadata.TargetTable != nil {
			t.Fatalf("later contamination must clear cascade target a to unknown (nil), got %+v", statements[2].Metadata.TargetTable)
		}
	})
}

func TestPGProspectiveRenameAndSetSchemaMatrix(t *testing.T) {
	t.Parallel()

	presentSnap := func(schema, name string) *spec.TableSnapshot {
		return &spec.TableSnapshot{Schema: schema, Exists: true, Table: &spec.Table{Schema: schema, Name: name}}
	}
	absentSnap := func(schema, name string) *spec.TableSnapshot {
		return &spec.TableSnapshot{Schema: schema, Exists: false, Table: &spec.Table{Schema: schema, Name: name}}
	}

	t.Run("unconditional rename and set_schema", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name      string
			setup     []spec.Statement
			snapshots map[[2]string]*spec.TableSnapshot
			alter     spec.Statement
			checkSrc  spec.Statement
			checkDst  spec.Statement
			wantSrc   pgProspectiveStatus
			wantDst   pgProspectiveStatus
		}{
			{
				name:     "rename present to absent moves existence",
				setup:    []spec.Statement{pgTestCreateTable("", "old")},
				alter:    pgTestAlterTable("", "old", spec.Alter{Action: "rename_table", Name: "old", Options: map[string]string{"new_name": "new"}}),
				checkSrc: pgTestAlterTable("", "old"),
				checkDst: pgTestAlterTable("", "new"),
				wantSrc:  pgProspectiveAbsent,
				wantDst:  pgProspectivePresent,
			},
			{
				name:     "rename absent source fails closed to unknown",
				setup:    []spec.Statement{pgTestDropTable(false, spec.Table{Name: "old"})},
				alter:    pgTestAlterTable("", "old", spec.Alter{Action: "rename_table", Name: "old", Options: map[string]string{"new_name": "new"}}),
				checkSrc: pgTestAlterTable("", "old"),
				checkDst: pgTestAlterTable("", "new"),
				wantSrc:  pgProspectiveUnknown,
				wantDst:  pgProspectiveUnknown,
			},
			{
				name:      "rename into provider-occupied destination fails closed",
				snapshots: map[[2]string]*spec.TableSnapshot{{"public", "old"}: presentSnap("public", "old"), {"public", "new"}: presentSnap("public", "new")},
				alter:     pgTestAlterTable("", "old", spec.Alter{Action: "rename_table", Name: "old", Options: map[string]string{"new_name": "new"}}),
				checkSrc:  pgTestAlterTable("", "old"),
				checkDst:  pgTestAlterTable("", "new"),
				wantSrc:   pgProspectiveUnknown,
				wantDst:   pgProspectiveUnknown,
			},
			{
				name:     "self rename is no-op",
				setup:    []spec.Statement{pgTestCreateTable("", "old")},
				alter:    pgTestAlterTable("", "old", spec.Alter{Action: "rename_table", Name: "old", Options: map[string]string{"new_name": "old"}}),
				checkSrc: pgTestAlterTable("", "old"),
				checkDst: pgTestAlterTable("", "old"),
				wantSrc:  pgProspectivePresent,
				wantDst:  pgProspectivePresent,
			},
			{
				name:     "set_schema moves table across schemas",
				setup:    []spec.Statement{pgTestCreateTable("public", "t")},
				alter:    pgTestAlterTable("public", "t", spec.Alter{Action: "set_schema", Options: map[string]string{"new_schema": "archive"}}),
				checkSrc: pgTestAlterTable("public", "t"),
				checkDst: pgTestAlterTable("archive", "t"),
				wantSrc:  pgProspectiveAbsent,
				wantDst:  pgProspectivePresent,
			},
			{
				name:     "set_schema to pg_temp fails closed on source",
				setup:    []spec.Statement{pgTestCreateTable("public", "t")},
				alter:    pgTestAlterTable("public", "t", spec.Alter{Action: "set_schema", Options: map[string]string{"new_schema": "pg_temp"}}),
				checkSrc: pgTestAlterTable("public", "t"),
				checkDst: pgTestAlterTable("public", "unrelated"),
				wantSrc:  pgProspectiveUnknown,
				wantDst:  pgProspectiveUntracked,
			},
			{
				name:     "multi-action alter containing rename marks source and dest unknown",
				setup:    []spec.Statement{pgTestCreateTable("", "old")},
				alter:    pgTestAlterTable("", "old", spec.Alter{Action: "add_column", Name: "c"}, spec.Alter{Action: "rename_table", Name: "old", Options: map[string]string{"new_name": "new"}}),
				checkSrc: pgTestAlterTable("", "old"),
				checkDst: pgTestAlterTable("", "new"),
				wantSrc:  pgProspectiveUnknown,
				wantDst:  pgProspectiveUnknown,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				stmts := append([]spec.Statement{}, tc.setup...)
				stmts = append(stmts, tc.alter)
				srcCheck := tc.checkSrc
				srcCheck.Metadata = &spec.Metadata{Schema: "public", TargetTable: presentSnap("public", srcCheck.DDL.Table.Name)}
				dstCheck := tc.checkDst
				dstSchema := dstCheck.DDL.Table.Schema
				if dstSchema == "" {
					dstSchema = "public"
				}
				dstCheck.Metadata = &spec.Metadata{Schema: dstSchema, TargetTable: absentSnap(dstSchema, dstCheck.DDL.Table.Name)}
				stmts = append(stmts, srcCheck, dstCheck)

				session := &pgEnrichmentSession{
					request:     &MetadataRequest{Schema: "public"},
					statements:  stmts,
					snapshots:   tc.snapshots,
					prospective: newPGProspectiveState("public", tc.snapshots),
				}
				applyPGProspectiveState(session, nil)

				assertStatus := func(label string, s spec.Statement, orig *spec.TableSnapshot, want pgProspectiveStatus) {
					t.Helper()
					switch want {
					case pgProspectiveUntracked:
						if s.Metadata.TargetTable != orig {
							t.Fatalf("%s: want untracked original snapshot, got %+v", label, s.Metadata.TargetTable)
						}
					case pgProspectivePresent:
						if s.Metadata.TargetTable == nil || !s.Metadata.TargetTable.Prospective || !s.Metadata.TargetTable.Exists {
							t.Fatalf("%s: want prospective present, got %+v", label, s.Metadata.TargetTable)
						}
					case pgProspectiveAbsent:
						if s.Metadata.TargetTable == nil || !s.Metadata.TargetTable.Prospective || s.Metadata.TargetTable.Exists {
							t.Fatalf("%s: want prospective absent, got %+v", label, s.Metadata.TargetTable)
						}
					case pgProspectiveUnknown:
						if s.Metadata.TargetTable != nil {
							t.Fatalf("%s: want withheld nil snapshot, got %+v", label, s.Metadata.TargetTable)
						}
					}
				}
				assertStatus("source", stmts[len(stmts)-2], srcCheck.Metadata.TargetTable, tc.wantSrc)
				assertStatus("dest", stmts[len(stmts)-1], dstCheck.Metadata.TargetTable, tc.wantDst)
			})
		}
	})

	t.Run("IF EXISTS rename truth table", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name      string
			setup     []spec.Statement
			snapshots map[[2]string]*spec.TableSnapshot
			wantSrc   pgProspectiveStatus
			wantDst   pgProspectiveStatus
		}{
			{
				name:    "absent source is no-op",
				setup:   []spec.Statement{pgTestDropTable(false, spec.Table{Name: "old"})},
				wantSrc: pgProspectiveAbsent,
				wantDst: pgProspectiveUntracked,
			},
			{
				name:      "provider absent source is no-op",
				snapshots: map[[2]string]*spec.TableSnapshot{{"public", "old"}: absentSnap("public", "old")},
				wantSrc:   pgProspectiveUntracked,
				wantDst:   pgProspectiveUntracked,
			},
			{
				name:    "present source and free dest moves existence",
				setup:   []spec.Statement{pgTestCreateTable("", "old")},
				wantSrc: pgProspectiveAbsent,
				wantDst: pgProspectivePresent,
			},
			{
				name:    "present source and occupied dest fails closed",
				setup:   []spec.Statement{pgTestCreateTable("", "old"), pgTestCreateTable("", "new")},
				wantSrc: pgProspectiveUnknown,
				wantDst: pgProspectiveUnknown,
			},
			{
				name:    "untracked source offline fails closed",
				wantSrc: pgProspectiveUnknown,
				wantDst: pgProspectiveUnknown,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				rename := pgTestAlterTable("", "old", spec.Alter{Action: "rename_table", Name: "old", Options: map[string]string{"new_name": "new"}})
				rename.DDL.PGTableIfExists = true
				srcCheck := pgTestAlterTable("", "old")
				origSrc := presentSnap("public", "old")
				srcCheck.Metadata = &spec.Metadata{Schema: "public", TargetTable: origSrc}
				dstCheck := pgTestAlterTable("", "new")
				origDst := absentSnap("public", "new")
				dstCheck.Metadata = &spec.Metadata{Schema: "public", TargetTable: origDst}

				stmts := append([]spec.Statement{}, tc.setup...)
				stmts = append(stmts, rename, srcCheck, dstCheck)
				session := &pgEnrichmentSession{
					request:     &MetadataRequest{Schema: "public"},
					statements:  stmts,
					snapshots:   tc.snapshots,
					prospective: newPGProspectiveState("public", tc.snapshots),
				}
				applyPGProspectiveState(session, nil)

				gotSrc := stmts[len(stmts)-2].Metadata.TargetTable
				gotDst := stmts[len(stmts)-1].Metadata.TargetTable
				check := func(label string, got, orig *spec.TableSnapshot, want pgProspectiveStatus) {
					t.Helper()
					switch want {
					case pgProspectiveUntracked:
						if got != orig {
							t.Fatalf("%s: expected untracked snapshot, got %+v", label, got)
						}
					case pgProspectivePresent:
						if got == nil || !got.Prospective || !got.Exists {
							t.Fatalf("%s: expected prospective present, got %+v", label, got)
						}
					case pgProspectiveAbsent:
						if got == nil || !got.Prospective || got.Exists {
							t.Fatalf("%s: expected prospective absent, got %+v", label, got)
						}
					case pgProspectiveUnknown:
						if got != nil {
							t.Fatalf("%s: expected withheld nil snapshot, got %+v", label, got)
						}
					}
				}
				check("source", gotSrc, origSrc, tc.wantSrc)
				check("dest", gotDst, origDst, tc.wantDst)
			})
		}
	})
}

func TestPGProspectiveContaminationAndSchemaInvalidation(t *testing.T) {
	t.Parallel()

	snap := func(schema, name string) *spec.TableSnapshot {
		return &spec.TableSnapshot{Schema: schema, Exists: true, Table: &spec.Table{Schema: schema, Name: name}}
	}

	t.Run("parse failure ordering NextStatement and line-column", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name     string
			failures []parseFailure
			wantS1   bool // true means prospective present survives; false means withheld (unknown)
		}{
			{
				name:     "earlier line contaminates later statement",
				failures: []parseFailure{{Line: 5, Column: 1}, {Line: 2, Column: 1}},
				wantS1:   false,
			},
			{
				name:     "later line preserves earlier prefix",
				failures: []parseFailure{{Line: 5, Column: 1}},
				wantS1:   true,
			},
			{
				name:     "unknown line contaminates all",
				failures: []parseFailure{{Line: 0, Column: 0}},
				wantS1:   false,
			},
			{
				name:     "NextStatement 2 contaminates statement index 1",
				failures: []parseFailure{{NextStatement: 4}, {NextStatement: 2}},
				wantS1:   false,
			},
			{
				name:     "NextStatement 3 preserves statement index 1",
				failures: []parseFailure{{NextStatement: 3}},
				wantS1:   true,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				s0 := pgTestCreateTable("", "t")
				s0.Line = 1
				s1 := pgTestAlterTable("", "t")
				s1.Line = 3
				s1.Metadata = &spec.Metadata{Schema: "public", TargetTable: snap("public", "t")}
				stmts := []spec.Statement{s0, s1}
				session := &pgEnrichmentSession{
					request:     &MetadataRequest{Schema: "public"},
					statements:  stmts,
					prospective: newPGProspectiveState("public", nil),
				}
				applyPGProspectiveState(session, tc.failures)

				if tc.wantS1 {
					assertProspectiveSnapshot(t, stmts[1], true, "public", "t")
				} else if stmts[1].Metadata.TargetTable != nil {
					t.Fatalf("expected parse failure to withhold TargetTable, got %+v", stmts[1].Metadata.TargetTable)
				}
			})
		}
	})

	t.Run("drop schema non-cascade vs cascade and alter schema rename vs set_owner", func(t *testing.T) {
		t.Parallel()
		sPub := pgTestCreateTable("public", "keep")
		sApp := pgTestCreateTable("app", "gone")
		dropApp := spec.Statement{
			Dialect: spec.DialectPostgreSQL,
			Kind:    spec.KindDDL,
			DDL:     &spec.DDL{Operation: spec.DDLOperationDropSchema, ObjectName: "app", ObjectType: "schema", Options: map[string]string{"if_exists": "false"}},
		}
		checkApp := pgTestAlterTable("app", "gone")
		checkApp.Metadata = &spec.Metadata{Schema: "app", TargetTable: snap("app", "gone")}
		checkPub := pgTestAlterTable("public", "keep")
		checkPub.Metadata = &spec.Metadata{Schema: "public", TargetTable: snap("public", "keep")}
		ownerApp := spec.Statement{
			Dialect: spec.DialectPostgreSQL,
			Kind:    spec.KindDDL,
			DDL:     &spec.DDL{Operation: spec.DDLOperationAlterSchema, ObjectName: "public", ObjectType: "schema", Options: map[string]string{"action": "set_owner", "owner": "admin"}},
		}
		checkPubAfterOwner := pgTestAlterTable("public", "keep")
		renamePub := spec.Statement{
			Dialect: spec.DialectPostgreSQL,
			Kind:    spec.KindDDL,
			DDL:     &spec.DDL{Operation: spec.DDLOperationAlterSchema, ObjectName: "public", ObjectType: "schema", Options: map[string]string{"action": "rename", "new_name": "archive"}},
		}
		checkPubAfterRename := pgTestAlterTable("public", "keep")
		checkPubAfterRename.Metadata = &spec.Metadata{Schema: "public", TargetTable: snap("public", "keep")}
		checkArchiveAfterRename := pgTestAlterTable("archive", "existing")
		checkArchiveAfterRename.Metadata = &spec.Metadata{Schema: "archive", TargetTable: snap("archive", "existing")}

		stmts := []spec.Statement{
			sPub, sApp, dropApp, checkApp, checkPub, ownerApp, checkPubAfterOwner, renamePub, checkPubAfterRename, checkArchiveAfterRename,
		}
		session := &pgEnrichmentSession{
			request:     &MetadataRequest{Schema: "public"},
			statements:  stmts,
			prospective: newPGProspectiveState("public", nil),
		}
		applyPGProspectiveState(session, nil)

		if stmts[3].Metadata.TargetTable != nil {
			t.Fatalf("DROP SCHEMA app must invalidate app.gone, got %+v", stmts[3].Metadata.TargetTable)
		}
		assertProspectiveSnapshot(t, stmts[4], true, "public", "keep")
		assertProspectiveSnapshot(t, stmts[6], true, "public", "keep")
		if stmts[8].Metadata.TargetTable != nil {
			t.Fatalf("ALTER SCHEMA RENAME must invalidate old schema public, got %+v", stmts[8].Metadata.TargetTable)
		}
		if stmts[9].Metadata.TargetTable != nil {
			t.Fatalf("ALTER SCHEMA RENAME must invalidate new schema archive, got %+v", stmts[9].Metadata.TargetTable)
		}
	})

	t.Run("temp, pg_temp, catalog-qualified, case-sensitive isolation", func(t *testing.T) {
		t.Parallel()
		tempCreate := pgTestCreateTable("", "t")
		tempCreate.DDL.PGTableTemporary = true
		pgTempCreate := pgTestCreateTable("pg_temp", "t")
		catCreate := pgTestCreateTable("public", "t")
		catCreate.DDL.PGTableCatalogQualified = true
		upperCreate := pgTestCreateTable("public", "Users")

		checkPermT := pgTestAlterTable("public", "t")
		origPermT := snap("public", "t")
		checkPermT.Metadata = &spec.Metadata{Schema: "public", TargetTable: origPermT}
		checkLowerUsers := pgTestAlterTable("public", "users")
		origLowerUsers := snap("public", "users")
		checkLowerUsers.Metadata = &spec.Metadata{Schema: "public", TargetTable: origLowerUsers}
		checkUpperUsers := pgTestAlterTable("public", "Users")

		stmts := []spec.Statement{tempCreate, pgTempCreate, catCreate, upperCreate, checkPermT, checkLowerUsers, checkUpperUsers}
		session := &pgEnrichmentSession{
			request:     &MetadataRequest{Schema: "public"},
			statements:  stmts,
			prospective: newPGProspectiveState("public", nil),
		}
		applyPGProspectiveState(session, nil)

		if stmts[4].Metadata.TargetTable != origPermT {
			t.Fatalf("temp/pg_temp/catalog-qualified creates must not touch permanent public.t")
		}
		if stmts[5].Metadata.TargetTable != origLowerUsers {
			t.Fatalf("case-sensitive Users must not match lowercase users")
		}
		assertProspectiveSnapshot(t, stmts[6], true, "public", "Users")
	})
}

func TestPGProspectiveOfflinePreservesUntouchedStatementsAndTargetVersion(t *testing.T) {
	t.Parallel()

	version := &spec.VersionIdentity{Product: "postgresql", Version: "17.7"}
	statements := []spec.Statement{
		pgTestAlterTable("", "untouched"),
		pgTestCreateTable("", "created"),
		pgTestAlterTable("", "created"),
	}
	originalCopy := append([]spec.Statement(nil), statements...)

	enriched, err := enrichStatementsWithMetadata(context.Background(), spec.DialectPostgreSQL, nil, statements, nil)
	if err != nil {
		t.Fatalf("offline nil-request enrich: %v", err)
	}
	if !reflect.DeepEqual(statements, originalCopy) {
		t.Fatal("offline enrichment must not mutate caller statements slice")
	}
	if enriched[0].Metadata != nil || enriched[1].Metadata != nil {
		t.Fatalf("untouched offline statements must keep nil metadata, got [0]=%+v [1]=%+v", enriched[0].Metadata, enriched[1].Metadata)
	}
	assertProspectiveSnapshot(t, enriched[2], true, "", "created")

	enrichedWithVersion, err := enrichStatementsWithMetadata(context.Background(), spec.DialectPostgreSQL, &MetadataRequest{TargetVersion: version}, statements, nil)
	if err != nil {
		t.Fatalf("offline version-request enrich: %v", err)
	}
	if enrichedWithVersion[0].Metadata == nil || enrichedWithVersion[0].Metadata.TargetTable != nil || enrichedWithVersion[0].Metadata.Version != version {
		t.Fatalf("untouched statement with TargetVersion must keep nil TargetTable and Version, got %+v", enrichedWithVersion[0].Metadata)
	}
	if enrichedWithVersion[2].Metadata == nil || enrichedWithVersion[2].Metadata.Version != version {
		t.Fatalf("derived statement must preserve TargetVersion, got %+v", enrichedWithVersion[2].Metadata)
	}
	assertProspectiveSnapshot(t, enrichedWithVersion[2], true, "", "created")
}

func TestPGProspectiveMoveUnknownEndpointsAndNonTableOccupancy(t *testing.T) {
	t.Parallel()

	presentSnap := func(schema, name string) *spec.TableSnapshot {
		return &spec.TableSnapshot{Schema: schema, Exists: true, Table: &spec.Table{Schema: schema, Name: name}}
	}
	absentSnap := func(schema, name string) *spec.TableSnapshot {
		return &spec.TableSnapshot{Schema: schema, Exists: false, Table: &spec.Table{Schema: schema, Name: name}}
	}
	seqSnap := func(schema, name string) *spec.TableSnapshot {
		return &spec.TableSnapshot{Schema: schema, Exists: false, PGRelation: spec.PGRelationState{Name: name, Kind: "S"}}
	}

	// Empty requestSchema must NOT consult provider misses under key.schema == "".
	t.Run("empty requestSchema ignores empty-schema snapshot misses", func(t *testing.T) {
		t.Parallel()
		state := newPGProspectiveState("", map[[2]string]*spec.TableSnapshot{
			{"", "old"}: absentSnap("", "old"),
		})
		if got := state.effectivePreState(pgTableKey{schema: "", table: "old"}); got != pgProspectiveUntracked {
			t.Fatalf("empty schema must not read snapshot misses, got %v", got)
		}
	})

	// Test both rename_table and set_schema, unconditional and IF EXISTS, for:
	// - unknown source (from prior schema invalidation or non-table sequence occupant)
	// - unknown dest (from prior schema invalidation or non-table sequence occupant)
	for _, action := range []string{"rename_table", "set_schema"} {
		for _, ifExists := range []bool{false, true} {
			for _, tc := range []struct {
				name      string
				setup     []spec.Statement
				snapshots map[[2]string]*spec.TableSnapshot
			}{
				{
					name: "unknown_source_from_contamination",
					setup: []spec.Statement{
						{Dialect: spec.DialectPostgreSQL, Kind: spec.KindDDL, DDL: &spec.DDL{
							Operation: spec.DDLOperationDropSchema, ObjectName: "src_s", ObjectType: "schema",
						}},
					},
				},
				{
					name: "unknown_dest_from_contamination",
					setup: func() []spec.Statement {
						if action == "rename_table" {
							// Contaminate whole schema, then re-establish ONLY source so dest stays unknown.
							return []spec.Statement{
								{Dialect: spec.DialectPostgreSQL, Kind: spec.KindDDL, DDL: &spec.DDL{
									Operation: spec.DDLOperationDropSchema, ObjectName: "src_s", ObjectType: "schema",
								}},
								pgTestCreateTable("src_s", "old"),
							}
						}
						return []spec.Statement{
							pgTestCreateTable("src_s", "old"),
							{Dialect: spec.DialectPostgreSQL, Kind: spec.KindDDL, DDL: &spec.DDL{
								Operation: spec.DDLOperationDropSchema, ObjectName: "dst_s", ObjectType: "schema",
							}},
						}
					}(),
				},
				{
					name: "non_table_sequence_occupant_at_source",
					snapshots: map[[2]string]*spec.TableSnapshot{
						{"src_s", "old"}: seqSnap("src_s", "old"),
						{"src_s", "new"}: absentSnap("src_s", "new"),
						{"dst_s", "old"}: absentSnap("dst_s", "old"),
					},
				},
				{
					name: "non_table_sequence_occupant_at_dest",
					setup: []spec.Statement{
						pgTestCreateTable("src_s", "old"),
					},
					snapshots: map[[2]string]*spec.TableSnapshot{
						{"src_s", "new"}: seqSnap("src_s", "new"),
						{"dst_s", "old"}: seqSnap("dst_s", "old"),
					},
				},
			} {
				label := action + "_" + tc.name
				if ifExists {
					label += "_if_exists"
				}
				t.Run(label, func(t *testing.T) {
					t.Parallel()
					var alter spec.Statement
					var checkDst spec.Statement
					if action == "rename_table" {
						alter = pgTestAlterTable("src_s", "old", spec.Alter{
							Action:  "rename_table",
							Name:    "old",
							Options: map[string]string{"new_name": "new"},
						})
						checkDst = pgTestAlterTable("src_s", "new")
						checkDst.Metadata = &spec.Metadata{Schema: "src_s", TargetTable: absentSnap("src_s", "new")}
					} else {
						alter = pgTestAlterTable("src_s", "old", spec.Alter{
							Action:  "set_schema",
							Options: map[string]string{"new_schema": "dst_s"},
						})
						checkDst = pgTestAlterTable("dst_s", "old")
						checkDst.Metadata = &spec.Metadata{Schema: "dst_s", TargetTable: absentSnap("dst_s", "old")}
					}
					alter.DDL.PGTableIfExists = ifExists
					checkSrc := pgTestAlterTable("src_s", "old")
					checkSrc.Metadata = &spec.Metadata{Schema: "src_s", TargetTable: presentSnap("src_s", "old")}

					stmts := append([]spec.Statement{}, tc.setup...)
					stmts = append(stmts, alter, checkSrc, checkDst)
					session := &pgEnrichmentSession{
						request:     &MetadataRequest{Schema: "src_s"},
						statements:  stmts,
						snapshots:   tc.snapshots,
						prospective: newPGProspectiveState("src_s", tc.snapshots),
					}
					applyPGProspectiveState(session, nil)

					gotSrc := stmts[len(stmts)-2]
					gotDst := stmts[len(stmts)-1]
					if gotSrc.Metadata.TargetTable != nil || !gotSrc.Metadata.PGTargetStale {
						t.Fatalf("source must fail closed to unknown (nil TargetTable, PGTargetStale=true), got %+v", gotSrc.Metadata)
					}
					if gotDst.Metadata.TargetTable != nil || !gotDst.Metadata.PGTargetStale {
						t.Fatalf("dest must fail closed to unknown (nil TargetTable, PGTargetStale=true), got %+v", gotDst.Metadata)
					}
				})
			}
		}
	}
}

func TestPGProspectiveTempShadowingSearchPathAndThreePartDML(t *testing.T) {
	t.Parallel()

	for _, schema := range []string{"pg_temp", "pg_toast_temp", "pg_temp_3", "pg_toast_temp_12"} {
		if !isPGTempSchema(schema) {
			t.Fatalf("isPGTempSchema(%q) = false, want true", schema)
		}
	}
	for _, schema := range []string{"", "public", "pg_temporary", "my_pg_temp"} {
		if isPGTempSchema(schema) {
			t.Fatalf("isPGTempSchema(%q) = true, want false", schema)
		}
	}

	t.Run("temp table shadows unqualified drop while preserving qualified permanent table", func(t *testing.T) {
		t.Parallel()
		createTemp := pgTestCreateTable("", "t")
		createTemp.DDL.PGTableTemporary = true
		unqualAlter := pgTestAlterTable("", "t")
		unqualAlter.Metadata = &spec.Metadata{Schema: "public", TargetTable: &spec.TableSnapshot{Schema: "public", Exists: false, Table: &spec.Table{Schema: "public", Name: "t"}}}

		stmts := []spec.Statement{
			pgTestCreateTable("public", "t"),
			createTemp,
			pgTestDropTable(false, spec.Table{Name: "t"}),
			unqualAlter,
			pgTestDML(spec.DMLOperationInsert, spec.Table{Schema: "public", Name: "t"}),
		}
		session := &pgEnrichmentSession{
			request:     &MetadataRequest{Schema: "public"},
			statements:  stmts,
			prospective: newPGProspectiveState("public", nil),
		}
		applyPGProspectiveState(session, nil)

		if stmts[3].Metadata.TargetTable != nil || !stmts[3].Metadata.PGTargetStale {
			t.Fatalf("unqualified statement under temp shadowing must fail closed with PGTargetStale=true, got %+v", stmts[3].Metadata)
		}
		assertProspectiveSnapshot(t, stmts[4], true, "public", "t")
	})

	t.Run("unqualified rename of temp-shadowed table shadows new name too", func(t *testing.T) {
		t.Parallel()
		createPgTempN := pgTestCreateTable("pg_temp_5", "t")
		renameTemp := pgTestAlterTable("", "t", spec.Alter{Action: "rename_table", Name: "t", Options: map[string]string{"new_name": "t2"}})
		stmts := []spec.Statement{
			pgTestCreateTable("public", "t2"),
			createPgTempN,
			renameTemp,
			pgTestDropTable(false, spec.Table{Name: "t2"}),
			pgTestDML(spec.DMLOperationInsert, spec.Table{Schema: "public", Name: "t2"}),
		}
		session := &pgEnrichmentSession{
			request:     &MetadataRequest{Schema: "public"},
			statements:  stmts,
			prospective: newPGProspectiveState("public", nil),
		}
		applyPGProspectiveState(session, nil)
		assertProspectiveSnapshot(t, stmts[4], true, "public", "t2")
	})

	t.Run("searchPathUncertain prevents unqualified drop from mutating requestSchema table", func(t *testing.T) {
		t.Parallel()
		setSearchPath := spec.Statement{
			Dialect:     spec.DialectPostgreSQL,
			Kind:        spec.KindUnknown,
			Unsupported: &spec.UnsupportedDetail{Feature: "unknown"},
		}
		insertQual := pgTestDML(spec.DMLOperationInsert, spec.Table{Schema: "a", Name: "t"})
		insertQual.Metadata = &spec.Metadata{Schema: "a", TargetTable: &spec.TableSnapshot{Schema: "a", Exists: true, Table: &spec.Table{Schema: "a", Name: "t"}}}

		stmts := []spec.Statement{
			setSearchPath,
			pgTestDropTable(false, spec.Table{Name: "t"}),
			insertQual,
		}
		session := &pgEnrichmentSession{
			request:     &MetadataRequest{Schema: "a"},
			statements:  stmts,
			prospective: newPGProspectiveState("a", nil),
		}
		applyPGProspectiveState(session, nil)

		if stmts[2].Metadata.TargetTable != nil || !stmts[2].Metadata.PGTargetStale {
			t.Fatalf("after uncertain search_path + unqualified DROP TABLE t, qualified a.t must stay unknown (not absent), got %+v", stmts[2].Metadata)
		}
	})

	t.Run("3-part catalog-qualified DML skips overlay", func(t *testing.T) {
		t.Parallel()
		catInsert := pgTestDML(spec.DMLOperationInsert, spec.Table{Schema: "public", Name: "t"})
		catInsert.DML.PGTargetCatalogQualified = true

		stmts := []spec.Statement{
			pgTestDropTable(false, spec.Table{Schema: "public", Name: "t"}),
			catInsert,
		}
		session := &pgEnrichmentSession{
			request:     &MetadataRequest{Schema: "public"},
			statements:  stmts,
			prospective: newPGProspectiveState("public", nil),
		}
		applyPGProspectiveState(session, nil)

		if stmts[1].Metadata != nil {
			t.Fatalf("3-part DML must skip 2-part prospective overlay, got metadata=%+v", stmts[1].Metadata)
		}
	})
}

func TestPGProspectiveProvenNativeRefusalsOnDropAndCreate(t *testing.T) {
	t.Parallel()

	t.Run("unguarded multi-target drop with absent target atomically preserves existing target", func(t *testing.T) {
		t.Parallel()
		snapshots := map[[2]string]*spec.TableSnapshot{
			{"app", "missing"}:  {Schema: "app", Exists: false, Table: &spec.Table{Schema: "app", Name: "missing"}},
			{"app", "existing"}: {Schema: "app", Exists: true, Table: &spec.Table{Schema: "app", Name: "existing"}},
		}
		checkExisting := pgTestAlterTable("app", "existing")
		origSnap := snapshots[[2]string{"app", "existing"}]
		checkExisting.Metadata = &spec.Metadata{Schema: "app", TargetTable: origSnap}

		stmts := []spec.Statement{
			pgTestDropTable(false, spec.Table{Schema: "app", Name: "missing"}, spec.Table{Schema: "app", Name: "existing"}),
			checkExisting,
		}
		session := &pgEnrichmentSession{
			request:     &MetadataRequest{Schema: "app"},
			statements:  stmts,
			snapshots:   snapshots,
			prospective: newPGProspectiveState("app", snapshots),
		}
		applyPGProspectiveState(session, nil)

		if stmts[1].Metadata.TargetTable != origSnap {
			t.Fatalf("unguarded DROP TABLE app.missing, app.existing must preserve app.existing pre-state, got %+v", stmts[1].Metadata.TargetTable)
		}
	})

	t.Run("guarded multi-target drop with absent target still drops existing target", func(t *testing.T) {
		t.Parallel()
		snapshots := map[[2]string]*spec.TableSnapshot{
			{"app", "missing"}:  {Schema: "app", Exists: false, Table: &spec.Table{Schema: "app", Name: "missing"}},
			{"app", "existing"}: {Schema: "app", Exists: true, Table: &spec.Table{Schema: "app", Name: "existing"}},
		}
		dropStmt := pgTestDropTable(false, spec.Table{Schema: "app", Name: "missing"}, spec.Table{Schema: "app", Name: "existing"})
		dropStmt.DDL.PGDestructiveTable.IfExists = true
		stmts := []spec.Statement{
			dropStmt,
			pgTestAlterTable("app", "existing"),
		}
		session := &pgEnrichmentSession{
			request:     &MetadataRequest{Schema: "app"},
			statements:  stmts,
			snapshots:   snapshots,
			prospective: newPGProspectiveState("app", snapshots),
		}
		applyPGProspectiveState(session, nil)
		assertProspectiveSnapshot(t, stmts[1], false, "app", "existing")
	})

	t.Run("drop refused by PGDestructiveTableTargetResult wrong kind preserves pre-state even with IF EXISTS", func(t *testing.T) {
		t.Parallel()
		dropStmt := pgTestDropTable(false, spec.Table{Schema: "app", Name: "v"}, spec.Table{Schema: "app", Name: "existing"})
		dropStmt.DDL.PGDestructiveTable.IfExists = true
		dropStmt.Metadata = &spec.Metadata{
			Schema:   "app",
			Instance: &spec.InstanceFacts{Version: "PostgreSQL 17.7"},
			PGDestructiveTableRelations: []spec.PGDestructiveTableRelation{
				{Schema: "app", Relation: spec.PGRelationState{Name: "v", Kind: "v"}},
				{Schema: "app", Relation: spec.PGRelationState{Name: "existing", Kind: "r"}},
			},
		}
		stmts := []spec.Statement{
			pgTestCreateTable("app", "existing"),
			dropStmt,
			pgTestAlterTable("app", "existing"),
		}
		session := &pgEnrichmentSession{
			request:     &MetadataRequest{Schema: "app"},
			statements:  stmts,
			prospective: newPGProspectiveState("app", nil),
		}
		applyPGProspectiveState(session, nil)
		assertProspectiveSnapshot(t, stmts[2], true, "app", "existing")
	})

	t.Run("refused default partition preserves pre-state", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name  string
			state spec.PGCreateDefaultPartitionState
		}{
			{name: "parent_absent", state: spec.PGCreateDefaultPartitionState{SchemaExists: true, ParentKind: ""}},
			{name: "parent_ordinary", state: spec.PGCreateDefaultPartitionState{SchemaExists: true, ParentKind: "r"}},
			{name: "parent_hash", state: spec.PGCreateDefaultPartitionState{SchemaExists: true, ParentKind: "p", Strategy: "h"}},
			{name: "default_occupied", state: spec.PGCreateDefaultPartitionState{SchemaExists: true, ParentKind: "p", Strategy: "r", DefaultSlot: "occupied"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				target := spec.PGDestructiveTableTarget{Table: spec.Table{Schema: "app", Name: "p_def"}}
				parent := spec.PGDestructiveTableTarget{Table: spec.Table{Schema: "app", Name: "p"}}
				state := tc.state
				state.Target = target
				state.Parent = parent

				createDef := spec.Statement{
					Dialect: spec.DialectPostgreSQL,
					Kind:    spec.KindDDL,
					DDL: &spec.DDL{
						Operation:                spec.DDLOperationCreateDefaultPartition,
						Table:                    &spec.Table{Schema: "app", Name: "p_def"},
						PGCreateDefaultPartition: &spec.PGCreateDefaultPartition{Target: target, Parent: parent},
					},
					Metadata: &spec.Metadata{
						Schema:                   "app",
						PGCreateDefaultPartition: &state,
					},
				}
				absentSnap := &spec.TableSnapshot{Schema: "app", Exists: false, Table: &spec.Table{Schema: "app", Name: "p_def"}}
				checkChild := pgTestAlterTable("app", "p_def")
				checkChild.Metadata = &spec.Metadata{Schema: "app", TargetTable: absentSnap}

				stmts := []spec.Statement{createDef, checkChild}
				session := &pgEnrichmentSession{
					request:     &MetadataRequest{Schema: "app"},
					statements:  stmts,
					prospective: newPGProspectiveState("app", nil),
				}
				applyPGProspectiveState(session, nil)

				if stmts[1].Metadata.TargetTable != absentSnap {
					t.Fatalf("refused default partition (%s) must preserve absent pre-state, got %+v", tc.name, stmts[1].Metadata.TargetTable)
				}
			})
		}
	})

	t.Run("create table refused by absent schema or non-table sequence occupant", func(t *testing.T) {
		t.Parallel()
		createMissingSchema := pgTestCreateTable("missing_schema", "t")
		createMissingSchema.Metadata = &spec.Metadata{
			Schema: "missing_schema",
			PGCreateDestination: &spec.PGCreateDestinationState{
				Target:       spec.PGDestructiveTableTarget{Table: spec.Table{Schema: "missing_schema", Name: "t"}},
				SchemaExists: false,
			},
		}
		checkMissingSchema := pgTestAlterTable("missing_schema", "t")
		absentSnap := &spec.TableSnapshot{Schema: "missing_schema", Exists: false, Table: &spec.Table{Schema: "missing_schema", Name: "t"}}
		checkMissingSchema.Metadata = &spec.Metadata{Schema: "missing_schema", TargetTable: absentSnap}

		seqSnap := &spec.TableSnapshot{Schema: "app", Exists: false, PGRelation: spec.PGRelationState{Name: "seq_name", Kind: "S"}}
		createOnSeq := pgTestCreateTable("app", "seq_name")
		checkOnSeq := pgTestAlterTable("app", "seq_name")
		checkOnSeq.Metadata = &spec.Metadata{Schema: "app", TargetTable: seqSnap}

		snapshots := map[[2]string]*spec.TableSnapshot{{"app", "seq_name"}: seqSnap}
		stmts := []spec.Statement{createMissingSchema, checkMissingSchema, createOnSeq, checkOnSeq}
		session := &pgEnrichmentSession{
			request:     &MetadataRequest{Schema: "app"},
			statements:  stmts,
			snapshots:   snapshots,
			prospective: newPGProspectiveState("app", snapshots),
		}
		applyPGProspectiveState(session, nil)

		if stmts[1].Metadata.TargetTable != absentSnap {
			t.Fatalf("CREATE TABLE in absent schema must preserve pre-state, got %+v", stmts[1].Metadata.TargetTable)
		}
		if stmts[3].Metadata.TargetTable != nil || !stmts[3].Metadata.PGTargetStale {
			t.Fatalf("CREATE TABLE over sequence occupant must mark unknown, got %+v", stmts[3].Metadata)
		}
	})
}

func TestPGProspectiveSharedRelationNamespaceAndMultiDropSchema(t *testing.T) {
	t.Parallel()

	snap := func(schema, name string) *spec.TableSnapshot {
		return &spec.TableSnapshot{Schema: schema, Exists: true, Table: &spec.Table{Schema: schema, Name: name}}
	}

	t.Run("create view, foreign table, sequence, and index invalidate only target name", func(t *testing.T) {
		t.Parallel()
		createView := spec.Statement{
			Dialect: spec.DialectPostgreSQL,
			Kind:    spec.KindDDL,
			DDL:     &spec.DDL{Operation: spec.DDLOperationCreateView, ObjectName: "v", Table: &spec.Table{Schema: "app", Name: "v"}},
		}
		createFT := spec.Statement{
			Dialect: spec.DialectPostgreSQL,
			Kind:    spec.KindDDL,
			DDL:     &spec.DDL{Operation: spec.DDLOperationCreateForeignTable, ObjectName: "ft"},
		}
		createIdx := spec.Statement{
			Dialect: spec.DialectPostgreSQL,
			Kind:    spec.KindDDL,
			DDL: &spec.DDL{
				Operation: spec.DDLOperationCreateIndex,
				Table:     &spec.Table{Schema: "app", Name: "keep"},
				Indexes:   []spec.Index{{Name: "idx_conflict"}},
			},
		}
		checkV := pgTestDML(spec.DMLOperationInsert, spec.Table{Schema: "app", Name: "v"})
		checkV.Metadata = &spec.Metadata{Schema: "app", TargetTable: snap("app", "v")}
		checkFT := pgTestDML(spec.DMLOperationInsert, spec.Table{Schema: "app", Name: "ft"})
		checkFT.Metadata = &spec.Metadata{Schema: "app", TargetTable: snap("app", "ft")}
		checkIdx := pgTestDML(spec.DMLOperationInsert, spec.Table{Schema: "app", Name: "idx_conflict"})
		checkIdx.Metadata = &spec.Metadata{Schema: "app", TargetTable: snap("app", "idx_conflict")}
		checkKeep := pgTestDML(spec.DMLOperationInsert, spec.Table{Schema: "app", Name: "keep"})

		stmts := []spec.Statement{
			pgTestCreateTable("app", "keep"),
			pgTestDropTable(false, spec.Table{Schema: "app", Name: "v"}),
			pgTestDropTable(false, spec.Table{Schema: "app", Name: "ft"}),
			pgTestDropTable(false, spec.Table{Schema: "app", Name: "idx_conflict"}),
			createView,
			createFT,
			createIdx,
			checkV,
			checkFT,
			checkIdx,
			checkKeep,
		}
		session := &pgEnrichmentSession{
			request:     &MetadataRequest{Schema: "app"},
			statements:  stmts,
			prospective: newPGProspectiveState("app", nil),
		}
		applyPGProspectiveState(session, nil)

		for _, idx := range []int{7, 8, 9} {
			if stmts[idx].Metadata.TargetTable != nil || !stmts[idx].Metadata.PGTargetStale {
				t.Fatalf("stmt %d expected withheld unknown TargetTable, got %+v", idx, stmts[idx].Metadata)
			}
		}
		// CREATE INDEX idx_conflict ON app.keep must NEVER invalidate app.keep!
		assertProspectiveSnapshot(t, stmts[10], true, "app", "keep")
	})

	t.Run("multi-schema DROP SCHEMA invalidates every listed schema", func(t *testing.T) {
		t.Parallel()
		dropMulti := spec.Statement{
			Dialect: spec.DialectPostgreSQL,
			Kind:    spec.KindDDL,
			DDL: &spec.DDL{
				Operation:     spec.DDLOperationDropSchema,
				ObjectName:    "app",
				ObjectType:    "schema",
				PGDropSchemas: []string{"app", "archive"},
				Options:       map[string]string{"if_exists": "false"},
			},
		}
		checkApp := pgTestAlterTable("app", "t")
		checkApp.Metadata = &spec.Metadata{Schema: "app", TargetTable: snap("app", "t")}
		checkArchive := pgTestAlterTable("archive", "t")
		checkArchive.Metadata = &spec.Metadata{Schema: "archive", TargetTable: snap("archive", "t")}
		checkPublic := pgTestAlterTable("public", "t")

		stmts := []spec.Statement{
			pgTestCreateTable("app", "t"),
			pgTestCreateTable("archive", "t"),
			pgTestCreateTable("public", "t"),
			dropMulti,
			checkApp,
			checkArchive,
			checkPublic,
		}
		session := &pgEnrichmentSession{
			request:     &MetadataRequest{Schema: "public"},
			statements:  stmts,
			prospective: newPGProspectiveState("public", nil),
		}
		applyPGProspectiveState(session, nil)

		if stmts[4].Metadata.TargetTable != nil || stmts[5].Metadata.TargetTable != nil {
			t.Fatalf("DROP SCHEMA app, archive must invalidate both app and archive")
		}
		assertProspectiveSnapshot(t, stmts[6], true, "public", "t")
	})
}

func TestPGProspectivePartitionedRootDropAndImpactPlannerSkip(t *testing.T) {
	t.Parallel()

	t.Run("batch partitioned root drop marks default partition absent while detached child survives", func(t *testing.T) {
		t.Parallel()
		createRoot := spec.Statement{
			Dialect: spec.DialectPostgreSQL,
			Kind:    spec.KindDDL,
			DDL:     &spec.DDL{Operation: spec.DDLOperationCreatePartitionedTable, Table: &spec.Table{Schema: "app", Name: "p"}},
		}
		createDef := spec.Statement{
			Dialect: spec.DialectPostgreSQL,
			Kind:    spec.KindDDL,
			DDL: &spec.DDL{
				Operation: spec.DDLOperationCreateDefaultPartition,
				Table:     &spec.Table{Schema: "app", Name: "p_def"},
				PGCreateDefaultPartition: &spec.PGCreateDefaultPartition{
					Target: spec.PGDestructiveTableTarget{Table: spec.Table{Schema: "app", Name: "p_def"}},
					Parent: spec.PGDestructiveTableTarget{Table: spec.Table{Schema: "app", Name: "p"}},
				},
			},
		}
		attachChild := pgTestAlterTable("app", "p", spec.Alter{
			Action:            "attach_partition",
			Name:              "p1",
			PGPartitionTarget: &spec.PGDestructiveTableTarget{Table: spec.Table{Schema: "app", Name: "p1"}},
		})
		detachChild := pgTestAlterTable("app", "p", spec.Alter{
			Action:            "detach_partition",
			Name:              "p1",
			PGPartitionTarget: &spec.PGDestructiveTableTarget{Table: spec.Table{Schema: "app", Name: "p1"}},
		})
		stmts := []spec.Statement{
			createRoot,
			createDef,
			pgTestCreateTable("app", "p1"),
			attachChild,
			detachChild,
			pgTestDropTable(false, spec.Table{Schema: "app", Name: "p"}),
			pgTestDML(spec.DMLOperationInsert, spec.Table{Schema: "app", Name: "p_def"}),
			pgTestDML(spec.DMLOperationInsert, spec.Table{Schema: "app", Name: "p1"}),
		}
		session := &pgEnrichmentSession{
			request:     &MetadataRequest{Schema: "app"},
			statements:  stmts,
			prospective: newPGProspectiveState("app", nil),
		}
		applyPGProspectiveState(session, nil)

		assertProspectiveSnapshot(t, stmts[6], false, "app", "p_def")
		assertProspectiveSnapshot(t, stmts[7], true, "app", "p1")
	})

	t.Run("unknown-kind drop invalidates AttachedPartition snapshot", func(t *testing.T) {
		t.Parallel()
		childSnap := &spec.TableSnapshot{
			Schema:     "app",
			Exists:     true,
			Table:      &spec.Table{Schema: "app", Name: "c"},
			PGRelation: spec.PGRelationState{Name: "c", Kind: "r", AttachedPartition: true},
		}
		rootSnap := &spec.TableSnapshot{Schema: "app", Exists: true, Table: &spec.Table{Schema: "app", Name: "maybe_root"}}
		checkChild := pgTestDML(spec.DMLOperationInsert, spec.Table{Schema: "app", Name: "c"})
		checkChild.Metadata = &spec.Metadata{Schema: "app", TargetTable: childSnap}

		snapshots := map[[2]string]*spec.TableSnapshot{
			{"app", "maybe_root"}: rootSnap,
			{"app", "c"}:          childSnap,
		}
		stmts := []spec.Statement{
			pgTestDropTable(false, spec.Table{Schema: "app", Name: "maybe_root"}),
			checkChild,
		}
		session := &pgEnrichmentSession{
			request:     &MetadataRequest{Schema: "app"},
			statements:  stmts,
			snapshots:   snapshots,
			prospective: newPGProspectiveState("app", snapshots),
		}
		applyPGProspectiveState(session, nil)

		if stmts[1].Metadata.TargetTable != nil || !stmts[1].Metadata.PGTargetStale {
			t.Fatalf("unknown-kind drop must invalidate AttachedPartition snapshot, got %+v", stmts[1].Metadata)
		}
	})

	t.Run("pre-batch partitioned root drop contaminates all while marking root absent and rename moves partition tracking", func(t *testing.T) {
		t.Parallel()
		rootSnap := &spec.TableSnapshot{Schema: "app", Exists: true, Table: &spec.Table{Schema: "app", Name: "root"}, PGRelation: spec.PGRelationState{Name: "root", Kind: "p"}}
		siblingSnap := &spec.TableSnapshot{Schema: "app", Exists: true, Table: &spec.Table{Schema: "app", Name: "sibling"}, PGRelation: spec.PGRelationState{Name: "sibling", Kind: "r"}}
		checkSibling := pgTestAlterTable("app", "sibling")
		checkSibling.Metadata = &spec.Metadata{Schema: "app", TargetTable: siblingSnap}
		snapshots := map[[2]string]*spec.TableSnapshot{
			{"app", "root"}:    rootSnap,
			{"app", "sibling"}: siblingSnap,
		}
		stmts := []spec.Statement{
			pgTestDropTable(false, spec.Table{Schema: "app", Name: "root"}),
			pgTestAlterTable("app", "root"),
			checkSibling,
		}
		session := &pgEnrichmentSession{
			request:     &MetadataRequest{Schema: "app"},
			statements:  stmts,
			snapshots:   snapshots,
			prospective: newPGProspectiveState("app", snapshots),
		}
		applyPGProspectiveState(session, nil)
		assertProspectiveSnapshot(t, stmts[1], false, "app", "root")
		if stmts[2].Metadata.TargetTable != nil || !stmts[2].Metadata.PGTargetStale {
			t.Fatalf("pre-batch partitioned root drop must contaminate sibling, got %+v", stmts[2].Metadata)
		}

		// Batch-created root renamed then dropped still marks its tracked child absent.
		createRoot := spec.Statement{
			Dialect: spec.DialectPostgreSQL,
			Kind:    spec.KindDDL,
			DDL:     &spec.DDL{Operation: spec.DDLOperationCreatePartitionedTable, Table: &spec.Table{Schema: "app", Name: "p"}},
		}
		createDef := spec.Statement{
			Dialect: spec.DialectPostgreSQL,
			Kind:    spec.KindDDL,
			DDL: &spec.DDL{
				Operation: spec.DDLOperationCreateDefaultPartition,
				Table:     &spec.Table{Schema: "app", Name: "p_def"},
				PGCreateDefaultPartition: &spec.PGCreateDefaultPartition{
					Target: spec.PGDestructiveTableTarget{Table: spec.Table{Schema: "app", Name: "p_def"}},
					Parent: spec.PGDestructiveTableTarget{Table: spec.Table{Schema: "app", Name: "p"}},
				},
			},
		}
		renameRoot := pgTestAlterTable("app", "p", spec.Alter{Action: "rename_table", Name: "p", Options: map[string]string{"new_name": "p_new"}})
		renameStmts := []spec.Statement{
			createRoot,
			createDef,
			renameRoot,
			pgTestDropTable(false, spec.Table{Schema: "app", Name: "p_new"}),
			pgTestDML(spec.DMLOperationInsert, spec.Table{Schema: "app", Name: "p_def"}),
		}
		renameSession := &pgEnrichmentSession{
			request:     &MetadataRequest{Schema: "app"},
			statements:  renameStmts,
			prospective: newPGProspectiveState("app", nil),
		}
		applyPGProspectiveState(renameSession, nil)
		assertProspectiveSnapshot(t, renameStmts[4], false, "app", "p_def")
	})

	t.Run("supportsPlannerImpact and refineImpactEstimateWithMetadata respect Prospective and PGTargetStale", func(t *testing.T) {
		t.Parallel()
		prospectiveUpdate := spec.Statement{
			Dialect: spec.DialectPostgreSQL,
			Kind:    spec.KindDML,
			DML:     &spec.DML{Operation: spec.DMLOperationUpdate, HasWhere: true, PredicateShape: spec.PredicateShapeUniqueEquality},
			Metadata: &spec.Metadata{
				Schema: "app",
				TargetTable: &spec.TableSnapshot{
					Schema:      "app",
					Exists:      true,
					Table:       &spec.Table{Schema: "app", Name: "t"},
					Prospective: true,
				},
			},
		}
		if supportsPlannerImpact(prospectiveUpdate) {
			t.Fatal("supportsPlannerImpact must return false for prospective TargetTable")
		}
		est := estimateStatementImpact(prospectiveUpdate)
		if est == nil || est.Source != spec.ImpactSourceShape {
			t.Fatalf("prospective TargetTable must preserve ImpactSourceShape, got %+v", est)
		}

		staleUpdate := spec.Statement{
			Dialect:  spec.DialectPostgreSQL,
			Kind:     spec.KindDML,
			DML:      &spec.DML{Operation: spec.DMLOperationUpdate, HasWhere: true, PredicateShape: spec.PredicateShapeUniqueEquality},
			Metadata: &spec.Metadata{Schema: "app", PGTargetStale: true},
		}
		if supportsPlannerImpact(staleUpdate) {
			t.Fatal("supportsPlannerImpact must return false when PGTargetStale is true")
		}
	})
}
