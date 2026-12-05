package audit

import (
	"context"
	"reflect"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func pgConstraintMetadataStatement(schema, table, action string, snapshot *spec.TableSnapshot) spec.Statement {
	return spec.Statement{Dialect: spec.DialectPostgreSQL, Kind: spec.KindDDL, Line: 1, Column: 1,
		DDL:      &spec.DDL{Operation: spec.DDLOperationAlterTable, Table: &spec.Table{Schema: schema, Name: table}, Alter: []spec.Alter{{Action: action, Name: "ck"}}},
		Metadata: &spec.Metadata{Schema: schema, TargetTable: snapshot}}
}

func TestPGConstraintMetadataFreshness(t *testing.T) {
	for _, name := range []string{"same target", "other target", "other schema", "quoted identity", "unsupported", "drop cascade", "drop table", "rename", "omitted targets", "read only", "prior failure", "later failure"} {
		t.Run(name, func(t *testing.T) {
			source := &spec.TableSnapshot{Schema: "app", Exists: true, Table: &spec.Table{Name: "t"}, PGConstraints: []spec.PGConstraintState{{Name: "ck", Type: "c", Validated: true}}, PGColumns: &spec.PGColumnCatalog{Ordinary: true, Columns: []spec.PGColumnState{}}}
			first := pgConstraintMetadataStatement("app", "t", "add_constraint", source)
			second := pgConstraintMetadataStatement("app", "t", "validate_constraint", source)
			second.Line = 3
			wantStale := true
			var failures []parseFailure
			switch name {
			case "other target":
				first.DDL.Table.Name = "u"
				wantStale = false
			case "other schema":
				first.DDL.Table.Schema = "other"
				first.Metadata.Schema = "other"
				wantStale = false
			case "quoted identity":
				first.DDL.Table.Name = "T"
				wantStale = false
			case "unsupported":
				first.Unsupported = &spec.UnsupportedDetail{Feature: "unknown"}
			case "drop cascade":
				first.DDL.Alter[0].Action = "drop_constraint"
				first.DDL.Alter[0].Options = map[string]string{"cascade": "true"}
			case "drop table":
				first.DDL.Operation = spec.DDLOperationDropTable
			case "rename":
				first.DDL.Alter[0].Action = "rename_table"
			case "omitted targets":
				first.DDL.OmittedTargets = 1
			case "read only":
				first.Kind = spec.KindDML
				first.DDL = nil
				wantStale = false
			case "prior failure", "later failure":
				first.Kind = spec.KindDML
				first.DDL = nil
				line := 2
				if name == "later failure" {
					line = 4
					wantStale = false
				}
				failures = []parseFailure{{Line: line, Column: 1}}
			}
			if name == "drop cascade" || name == "drop table" || name == "rename" || name == "unsupported" || name == "omitted targets" {
				first.DDL.Table.Name = "unrelated"
			}
			statements := []spec.Statement{first, second}
			invalidateStalePGTargetCatalogs(statements, failures)
			if (statements[1].Metadata.TargetTable.PGConstraints == nil) != wantStale || (statements[1].Metadata.TargetTable.PGColumns == nil) != wantStale {
				t.Fatalf("stale=%v expected=%v", statements[1].Metadata.TargetTable.PGConstraints == nil, wantStale)
			}
			if statements[0].Metadata.TargetTable.PGConstraints == nil || statements[0].Metadata.TargetTable.PGColumns == nil || source.PGColumns == nil || len(source.PGConstraints) != 1 || !source.PGConstraints[0].Validated {
				t.Fatal("provider or earlier statement mutated")
			}
		})
	}
}

func TestPGConstraintFailureOrdering(t *testing.T) {
	for _, tc := range []struct {
		failures                 []parseFailure
		prefixStale, targetStale bool
	}{
		{[]parseFailure{{Line: 5, Column: 1}, {Line: 2, Column: 1}}, false, true},
		{[]parseFailure{{Line: 5, Column: 1}, {Line: 4, Column: 1}}, false, false},
		{[]parseFailure{{Line: 5, Column: 1}, {Line: 0}}, true, true},
		{[]parseFailure{{NextStatement: 4}, {NextStatement: 2}}, false, true},
		{[]parseFailure{{Line: 2, Column: 1}, {NextStatement: 4}}, false, true},
	} {
		source := &spec.TableSnapshot{Schema: "app", Exists: true, Table: &spec.Table{Name: "t"}, PGConstraints: []spec.PGConstraintState{}, PGColumns: &spec.PGColumnCatalog{Ordinary: true, Columns: []spec.PGColumnState{}}}
		prefix := pgConstraintMetadataStatement("app", "t", "", source)
		prefix.Kind, prefix.DDL = spec.KindDML, nil
		target := pgConstraintMetadataStatement("app", "t", "validate_constraint", source)
		target.Line = 3
		statements := []spec.Statement{prefix, target}
		freshPrefix := invalidateStalePGTargetCatalogs(statements, tc.failures)
		if (statements[0].Metadata.TargetTable.PGConstraints == nil) != tc.prefixStale || (statements[1].Metadata.TargetTable.PGConstraints == nil) != tc.targetStale || (statements[0].Metadata.TargetTable.PGColumns == nil) != tc.prefixStale || (statements[1].Metadata.TargetTable.PGColumns == nil) != tc.targetStale || source.PGConstraints == nil || source.PGColumns == nil {
			t.Fatalf("lost earliest-failure/prefix proof: %+v", tc)
		}
		// Verify prospective state agrees on exact cutoff.
		cutoff := firstPGParseFailureCutoff(statements, tc.failures)
		if tc.prefixStale && (freshPrefix != 0 || cutoff != 0) {
			t.Fatalf("expected cutoff=0 freshPrefix=0, got cutoff=%d freshPrefix=%d", cutoff, freshPrefix)
		}
		if !tc.prefixStale && tc.targetStale && (freshPrefix != 1 || cutoff != 1) {
			t.Fatalf("expected cutoff=1 freshPrefix=1, got cutoff=%d freshPrefix=%d", cutoff, freshPrefix)
		}
	}
}

type pgCutoffSpyProvider struct {
	fakeMetadataProvider
	objectCalls []spec.ObjectLookupRequest
}

func (p *pgCutoffSpyProvider) ResolveObject(_ context.Context, _ spec.Dialect, req spec.ObjectLookupRequest) (*spec.ObjectSnapshot, error) {
	p.objectCalls = append(p.objectCalls, req)
	return nil, nil
}

func TestPGParseFailureCutoffAgreementAndFreshPrefixResolver(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name     string
		failures []parseFailure
		wantCut  int
	}{
		{
			name:     "unsorted NextStatement 4 then 2",
			failures: []parseFailure{{NextStatement: 4}, {NextStatement: 2}},
			wantCut:  1,
		},
		{
			name:     "line 2 earlier than NextStatement 4",
			failures: []parseFailure{{Line: 2, Column: 1}, {NextStatement: 4}},
			wantCut:  1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s0 := spec.Statement{
				Dialect: spec.DialectPostgreSQL,
				Kind:    spec.KindDML,
				Line:    1,
				Column:  1,
				DML:     &spec.DML{Operation: spec.DMLOperationInsert, Tables: []spec.Table{{Schema: "app", Name: "t"}}},
			}
			// Statement 1 would trigger a fresh-prefix ObjectResolver lookup (create_schema)
			// if freshPrefix were not cut off at index 1.
			s1 := spec.Statement{
				Dialect: spec.DialectPostgreSQL,
				Kind:    spec.KindDDL,
				Line:    3,
				Column:  1,
				DDL: &spec.DDL{
					Operation:      spec.DDLOperationCreateSchema,
					ObjectName:     "s_after",
					ObjectType:     "schema",
					PGCreateSchema: &spec.PGCreateSchemaTarget{Name: "s_after"},
				},
			}
			s2 := spec.Statement{
				Dialect: spec.DialectPostgreSQL,
				Kind:    spec.KindDDL,
				Line:    5,
				Column:  1,
				DDL:     &spec.DDL{Operation: spec.DDLOperationAlterTable, Table: &spec.Table{Schema: "app", Name: "t"}, Alter: []spec.Alter{{Action: "add_column", Name: "c"}}},
			}
			stmts := []spec.Statement{s0, s1, s2}
			if got := firstPGParseFailureCutoff(stmts, tc.failures); got != tc.wantCut {
				t.Fatalf("firstPGParseFailureCutoff = %d, want %d", got, tc.wantCut)
			}

			spy := &pgCutoffSpyProvider{
				fakeMetadataProvider: fakeMetadataProvider{
					instance: &spec.InstanceFacts{Version: "PostgreSQL 17.7"},
					snapshot: &spec.TableSnapshot{
						Schema:        "app",
						Exists:        true,
						Table:         &spec.Table{Schema: "app", Name: "t"},
						PGRelation:    spec.PGRelationState{Name: "t", Kind: "r"},
						PGConstraints: []spec.PGConstraintState{{Name: "ck", Type: "c"}},
						PGColumns:     &spec.PGColumnCatalog{Ordinary: true},
					},
				},
			}
			enriched, err := enrichStatementsWithMetadata(context.Background(), spec.DialectPostgreSQL, &MetadataRequest{Schema: "app", Provider: spy}, stmts, tc.failures)
			if err != nil {
				t.Fatalf("enrich: %v", err)
			}
			// Fresh-prefix PG17 create_schema lookup on s1 must NOT fire past cutoff.
			for _, call := range spy.objectCalls {
				if call.Type == "pg_create_schema" {
					t.Fatalf("fresh-prefix resolver must not run past failure cutoff, got call=%+v", call)
				}
			}
			// Prospective state must also withhold stale TargetTable on s2 past cutoff.
			if enriched[2].Metadata == nil || enriched[2].Metadata.TargetTable != nil || !enriched[2].Metadata.PGTargetStale {
				t.Fatalf("expected s2 TargetTable withheld with PGTargetStale=true past cutoff, got %+v", enriched[2].Metadata)
			}
		})
	}
}

func TestPGConstraintMetadataInvalidatesPartitionChildOnAttachDetach(t *testing.T) {
	t.Parallel()

	for _, action := range []string{"attach_partition", "detach_partition"} {
		t.Run(action+"_qualified_child_invalidated_unrelated_preserved", func(t *testing.T) {
			t.Parallel()
			parentSnap := &spec.TableSnapshot{Schema: "app", Exists: true, Table: &spec.Table{Name: "p"}, PGConstraints: []spec.PGConstraintState{{Name: "ck_p", Type: "c"}}, PGColumns: &spec.PGColumnCatalog{Ordinary: true}}
			childSnap := &spec.TableSnapshot{Schema: "app", Exists: true, Table: &spec.Table{Name: "c"}, PGConstraints: []spec.PGConstraintState{{Name: "ck_c", Type: "c"}}, PGColumns: &spec.PGColumnCatalog{Ordinary: true}}
			otherSnap := &spec.TableSnapshot{Schema: "app", Exists: true, Table: &spec.Table{Name: "other"}, PGConstraints: []spec.PGConstraintState{{Name: "ck_o", Type: "c"}}, PGColumns: &spec.PGColumnCatalog{Ordinary: true}}

			alterParent := spec.Statement{
				Dialect: spec.DialectPostgreSQL,
				Kind:    spec.KindDDL,
				Line:    1,
				Column:  1,
				DDL: &spec.DDL{
					Operation: spec.DDLOperationAlterTable,
					Table:     &spec.Table{Schema: "app", Name: "p"},
					Alter: []spec.Alter{{
						Action:            action,
						Name:              "c",
						PGPartitionTarget: &spec.PGDestructiveTableTarget{Table: spec.Table{Schema: "app", Name: "c"}},
					}},
				},
				Metadata: &spec.Metadata{Schema: "app", TargetTable: parentSnap},
			}
			checkChild := pgConstraintMetadataStatement("app", "c", "validate_constraint", childSnap)
			checkChild.Line = 2
			checkOther := pgConstraintMetadataStatement("app", "other", "validate_constraint", otherSnap)
			checkOther.Line = 3

			stmts := []spec.Statement{alterParent, checkChild, checkOther}
			invalidateStalePGTargetCatalogs(stmts, nil)

			if stmts[1].Metadata.TargetTable.PGConstraints != nil || stmts[1].Metadata.TargetTable.PGColumns != nil {
				t.Fatalf("%s must invalidate child PGConstraints and PGColumns", action)
			}
			if stmts[2].Metadata.TargetTable.PGConstraints == nil || stmts[2].Metadata.TargetTable.PGColumns == nil {
				t.Fatalf("%s with qualified child must preserve unrelated table catalog proof", action)
			}
		})

		t.Run(action+"_unresolved_child_sets_all_stale", func(t *testing.T) {
			t.Parallel()
			parentSnap := &spec.TableSnapshot{Schema: "app", Exists: true, Table: &spec.Table{Name: "p"}, PGConstraints: []spec.PGConstraintState{{Name: "ck_p", Type: "c"}}, PGColumns: &spec.PGColumnCatalog{Ordinary: true}}
			otherSnap := &spec.TableSnapshot{Schema: "app", Exists: true, Table: &spec.Table{Name: "other"}, PGConstraints: []spec.PGConstraintState{{Name: "ck_o", Type: "c"}}, PGColumns: &spec.PGColumnCatalog{Ordinary: true}}

			for _, target := range []*spec.PGDestructiveTableTarget{
				nil,
				{Table: spec.Table{Schema: "app", Name: "c"}, CatalogQualified: true},
				{Table: spec.Table{Name: "c"}}, // unqualified child on schema-qualified parent
			} {
				alterParent := spec.Statement{
					Dialect: spec.DialectPostgreSQL,
					Kind:    spec.KindDDL,
					Line:    1,
					Column:  1,
					DDL: &spec.DDL{
						Operation: spec.DDLOperationAlterTable,
						Table:     &spec.Table{Schema: "app", Name: "p"},
						Alter:     []spec.Alter{{Action: action, Name: "c", PGPartitionTarget: target}},
					},
					Metadata: &spec.Metadata{Schema: "app", TargetTable: parentSnap},
				}
				checkOther := pgConstraintMetadataStatement("app", "other", "validate_constraint", otherSnap)
				checkOther.Line = 2

				stmts := []spec.Statement{alterParent, checkOther}
				invalidateStalePGTargetCatalogs(stmts, nil)
				if stmts[1].Metadata.TargetTable.PGConstraints != nil || stmts[1].Metadata.TargetTable.PGColumns != nil {
					t.Fatalf("%s with unresolved child %+v must set allStale", action, target)
				}
			}
		})
	}
}

func TestPGConstraintMetadataIdentityCache(t *testing.T) {
	p := &fakeMetadataProvider{instance: &spec.InstanceFacts{Version: "PostgreSQL 17.7"}, snapshot: &spec.TableSnapshot{Exists: true, Table: &spec.Table{Name: "t"}, PGConstraints: []spec.PGConstraintState{}}}
	var statements []spec.Statement
	for _, id := range [][2]string{{"app", "t"}, {"app", "T"}, {"a.b", "c"}, {"a", "b.c"}, {"app", "t"}} {
		statements = append(statements, pgConstraintMetadataStatement(id[0], id[1], "validate_constraint", nil))
	}
	enriched, err := enrichStatementsWithMetadata(context.Background(), spec.DialectPostgreSQL, &MetadataRequest{Schema: "fallback", Provider: p}, statements, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(p.tableCalls, []string{"t", "T", "c", "b.c"}) || !reflect.DeepEqual(p.tableSchemas, []string{"app", "app", "a.b", "a"}) {
		t.Fatalf("calls=%v schemas=%v", p.tableCalls, p.tableSchemas)
	}
	if enriched[0].Metadata.Schema != "app" || enriched[4].Metadata.TargetTable.PGConstraints != nil || p.snapshot.PGConstraints == nil {
		t.Fatal("binding/freshness or cache immutability failed")
	}
}

func TestPGConstraintMetadataClonePreservesProof(t *testing.T) {
	for _, members := range [][]spec.PGConstraintState{nil, {}, {{Name: "ck", Type: "c", Validated: true}}} {
		s := &spec.TableSnapshot{PGConstraints: members}
		cloned := cloneTableSnapshot(s)
		if !reflect.DeepEqual(s, cloned) {
			t.Fatalf("clone lost proof: %+v", cloned)
		}
		if len(cloned.PGConstraints) > 0 {
			cloned.PGConstraints[0].Validated = false
			if !s.PGConstraints[0].Validated {
				t.Fatal("clone aliases catalog")
			}
		}
	}
}
