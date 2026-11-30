//go:build postgresql

package deltascope

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

type pgDestructiveSDKProvider struct {
	fakeMetadataProvider
	cascadeCount int
	cascadeReads int
}

func (p *pgDestructiveSDKProvider) LoadTableSnapshot(_ context.Context, _ Dialect, schema, table string) (*TableSnapshot, error) {
	p.tableCalls = append(p.tableCalls, schema+"/"+table)
	if table == "small" || table == "big" {
		rows := map[string]string{"small": "1", "big": "130"}
		return &TableSnapshot{Schema: schema, Exists: true, Table: &Table{Name: table}, PGRelation: PGRelationState{Name: table, Kind: "r"}, Options: map[string]string{"table_rows": rows[table]}}, nil
	}
	if table == "absent" {
		return &TableSnapshot{Schema: schema, PGRelation: PGRelationState{Name: table}}, nil
	}
	if table == "partition_root" {
		return &TableSnapshot{Schema: schema, Table: &Table{Name: table}, Exists: true, PGRelation: PGRelationState{Name: table, Kind: "p"}}, nil
	}
	return &TableSnapshot{Schema: schema, Table: &Table{Name: table}, Exists: true, PGRelation: PGRelationState{Name: table, Kind: "v"}}, nil
}

func (p *pgDestructiveSDKProvider) ResolveObject(_ context.Context, _ spec.Dialect, request spec.ObjectLookupRequest) (*spec.ObjectSnapshot, error) {
	if request.Type == "truncate_cascade_dependents" {
		p.cascadeReads++
		return &spec.ObjectSnapshot{PGTruncateCascadeDependents: &spec.PGTruncateCascadeDependents{Targets: request.PGDestructiveTargets, Dependents: p.cascadeCount}}, nil
	}
	if request.Type == "truncate_references" && len(request.PGDestructiveTargets) > 0 {
		return &spec.ObjectSnapshot{PGDestructiveReferences: &spec.PGDestructiveReferences{Targets: request.PGDestructiveTargets, BlockedPosition: 1}}, nil
	}
	return nil, nil
}

func TestAuditPGDestructiveOrderedExactTargets(t *testing.T) {
	p := &pgDestructiveSDKProvider{fakeMetadataProvider: fakeMetadataProvider{instance: &InstanceFacts{Version: "PostgreSQL 17.7"}}}
	result, err := Audit(context.Background(), Request{SQL: `DROP TABLE IF EXISTS app.absent, " Exact.Schema "." V ", " Exact.Schema "." V "`, Dialect: DialectPostgreSQL, MetadataProvider: p})
	if err != nil || result.Verdict != VerdictReject || !slices.Equal(p.tableCalls, []string{"app/absent", " Exact.Schema / V "}) {
		t.Fatalf("result=%+v calls=%v err=%v", result, p.tableCalls, err)
	}
	count := 0
	for _, statement := range result.Statements {
		for _, finding := range statement.Findings {
			if finding.RuleID == "ddl.table.drop.exists.require" {
				count++
				if finding.Metadata["table"] != " V " || finding.Metadata["reason_code"] != "relation_wrong_kind" {
					t.Fatal(finding)
				}
			}
		}
	}
	body, err := json.Marshal(result)
	if err != nil || count != 1 || strings.Contains(string(body), "PGDestructiveTableRelations") {
		t.Fatalf("result=%s count=%d err=%v", body, count, err)
	}
}

func TestAuditPGTruncateSecondTargetRowLimit(t *testing.T) {
	p := &pgDestructiveSDKProvider{fakeMetadataProvider: fakeMetadataProvider{instance: &InstanceFacts{Version: "PostgreSQL 17.7"}}}
	result, err := Audit(context.Background(), Request{SQL: "TRUNCATE app.small, app.big, app.big", Dialect: DialectPostgreSQL, MetadataProvider: p})
	if err != nil || !slices.Equal(p.tableCalls, []string{"app/small", "app/big"}) {
		t.Fatalf("calls=%v err=%v", p.tableCalls, err)
	}
	count := 0
	for _, f := range result.Statements[0].Findings {
		if f.RuleID == "ddl.table.truncate.rows.max_count" {
			count++
			if f.Metadata["table"] != "big" || f.Metadata["table_rows"] != 130 || f.Metadata["limit"] != 100 {
				t.Fatal(f)
			}
		}
	}
	if count != 1 {
		t.Fatalf("expected one threshold finding, got %d", count)
	}
}

func TestAuditPGTruncateCascadeFreshness(t *testing.T) {
	const id = "ddl.table.truncate.cascade.warn"
	const truncate = "TRUNCATE app.big CASCADE"
	for _, tc := range []struct {
		name, sql                          string
		catalogCount, wantReads, wantCount int
		wantGap                            bool
	}{
		{name: "fresh positive", sql: truncate, catalogCount: 2, wantReads: 1, wantCount: 2},
		{name: "fresh zero", sql: truncate, wantReads: 1},
		{name: "add foreign key", sql: "ALTER TABLE app.small ADD CONSTRAINT fk FOREIGN KEY (id) REFERENCES app.big(id); " + truncate, wantGap: true},
		{name: "drop foreign key", sql: "ALTER TABLE app.small DROP CONSTRAINT fk; " + truncate, catalogCount: 1, wantGap: true},
		{name: "invalid ONLY", sql: "TRUNCATE ONLY app.partition_root CASCADE", catalogCount: 5},
		{name: "previously selected ONLY", sql: "TRUNCATE app.partition_root, ONLY app.partition_root CASCADE", catalogCount: 1, wantReads: 1, wantCount: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider := &pgDestructiveSDKProvider{fakeMetadataProvider: fakeMetadataProvider{instance: &InstanceFacts{Version: "PostgreSQL 17.7"}}, cascadeCount: tc.catalogCount}
			result, err := Audit(context.Background(), Request{SQL: tc.sql, Dialect: DialectPostgreSQL, MetadataProvider: provider})
			if err != nil || len(result.Statements) == 0 {
				t.Fatalf("audit: %+v, %v", result, err)
			}
			last := result.Statements[len(result.Statements)-1]
			var warned, gap bool
			for _, f := range last.Findings {
				if f.RuleID == id {
					warned = true
					if f.Level != "warning" || len(f.Metadata) != 1 || f.Metadata["dependents"] != tc.wantCount {
						t.Fatalf("unexpected cascade finding: %+v", f)
					}
				}
			}
			for _, g := range last.EvidenceGaps {
				if g.RuleID == id {
					if g.ReasonCode != "unproven_pg_truncate_cascade_dependents" || !slices.Equal(g.RequiredFacts, []string{"target_table.pg_truncate_cascade_dependents"}) {
						t.Fatal(g)
					}
					gap = true
				}
			}
			if warned != (tc.wantCount > 0) || gap != tc.wantGap || provider.cascadeReads != tc.wantReads {
				t.Fatalf("warned=%v gap=%v reads=%d; want warned=%v gap=%v reads=%d", warned, gap, provider.cascadeReads, tc.wantCount > 0, tc.wantGap, tc.wantReads)
			}
		})
	}
}

func TestAuditPGTruncateInheritedReference(t *testing.T) {
	p := &pgDestructiveSDKProvider{fakeMetadataProvider: fakeMetadataProvider{instance: &InstanceFacts{Version: "PostgreSQL 17.7"}}}
	result, err := Audit(context.Background(), Request{SQL: "TRUNCATE app.partition_root", Dialect: DialectPostgreSQL, MetadataProvider: p})
	if err != nil || result.Verdict != VerdictReject {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	for _, finding := range result.Statements[0].Findings {
		if finding.RuleID == "ddl.table.truncate.inbound_fk" && finding.Metadata["reason_code"] == "truncate_referenced_by_external_foreign_key" {
			return
		}
	}
	t.Fatalf("missing inbound reference finding: %+v", result.Statements[0].Findings)
}
