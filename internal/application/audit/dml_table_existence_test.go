// Package audit verifies metadata-aware DML table-existence behavior.
package audit

import (
	"context"
	"errors"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/policy"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func TestAuditMetadataDMLMissingTargetTableBlocksMySQLAndTiDB(t *testing.T) {
	t.Parallel()

	cases := []struct {
		dialect spec.Dialect
		sql     string
	}{
		{dialect: spec.DialectMySQL, sql: "INSERT INTO missing_users (id) VALUES (1)"},
		{dialect: spec.DialectMySQL, sql: "UPDATE missing_users SET name = 'x' WHERE id = 1"},
		{dialect: spec.DialectMySQL, sql: "DELETE FROM missing_users WHERE id = 1"},
		{dialect: spec.DialectTiDB, sql: "INSERT INTO missing_users (id) VALUES (1)"},
		{dialect: spec.DialectTiDB, sql: "UPDATE missing_users SET name = 'x' WHERE id = 1"},
		{dialect: spec.DialectTiDB, sql: "DELETE FROM missing_users WHERE id = 1"},
	}

	for _, tc := range cases {
		t.Run(string(tc.dialect)+"/"+tc.sql[:6], func(t *testing.T) {
			t.Parallel()
			result, err := AuditSQL(context.Background(), Request{
				SQL:              tc.sql,
				Dialect:          tc.dialect,
				Schema:           "app",
				MetadataProvider: &fakeMetadataProvider{snapshot: &spec.TableSnapshot{Options: map[string]string{"cache_status": "disable"}, Schema: "app", Exists: false}},
			})
			if err != nil {
				t.Fatalf("audit: %v", err)
			}

			for _, finding := range result.Statements[0].Findings {
				if finding.RuleID == "dml.table.exists.require" {
					return
				}
			}
			t.Fatalf("expected dml.table.exists.require finding, got %#v", result.Statements[0].Findings)
		})
	}
}

func TestAuditMetadataDMLUsesQualifiedTargetSchema(t *testing.T) {
	t.Parallel()

	provider := &dmlTableMetadataProvider{
		snapshots: map[string]*spec.TableSnapshot{
			"tenant_a.missing_users": {Schema: "tenant_a", Exists: false},
			"app.missing_users":      {Schema: "app", Exists: true},
		},
	}
	result, err := AuditSQL(context.Background(), Request{
		SQL:              "UPDATE tenant_a.missing_users SET name = 'x' WHERE id = 1",
		Dialect:          spec.DialectMySQL,
		Schema:           "app",
		MetadataProvider: provider,
	})
	if err != nil {
		t.Fatalf("audit: %v", err)
	}
	if len(provider.snapshotCalls) != 1 || provider.snapshotCalls[0] != "tenant_a.missing_users" {
		t.Fatalf("snapshot calls = %#v, want tenant_a.missing_users", provider.snapshotCalls)
	}
	if !hasDMLTableExistenceFinding(result.Statements[0].Findings) {
		t.Fatalf("expected missing qualified target finding, got %#v", result.Statements[0].Findings)
	}
}

func TestAuditMetadataDMLUsesResolvedSchemaForUnqualifiedTarget(t *testing.T) {
	t.Parallel()

	provider := &dmlTableMetadataProvider{
		snapshots: map[string]*spec.TableSnapshot{
			"app.missing_users": {Schema: "app", Exists: false},
		},
	}
	result, err := AuditSQL(context.Background(), Request{
		SQL:              "DELETE FROM missing_users WHERE id = 1",
		Dialect:          spec.DialectTiDB,
		Schema:           "app",
		MetadataProvider: provider,
	})
	if err != nil {
		t.Fatalf("audit: %v", err)
	}
	if len(provider.snapshotCalls) != 1 || provider.snapshotCalls[0] != "app.missing_users" {
		t.Fatalf("snapshot calls = %#v, want app.missing_users", provider.snapshotCalls)
	}
	if !hasDMLTableExistenceFinding(result.Statements[0].Findings) {
		t.Fatalf("expected missing unqualified target finding, got %#v", result.Statements[0].Findings)
	}
}

func TestAuditMetadataDMLUsesMutationTargetFromJoinedUpdate(t *testing.T) {
	t.Parallel()

	provider := &dmlTableMetadataProvider{
		snapshots: map[string]*spec.TableSnapshot{
			"app.users": {Schema: "app", Exists: false},
		},
	}
	result, err := AuditSQL(context.Background(), Request{
		SQL:              "UPDATE orders o JOIN users u ON u.id = o.user_id SET u.name = 'x' WHERE o.id = 1",
		Dialect:          spec.DialectMySQL,
		Schema:           "app",
		MetadataProvider: provider,
	})
	if err != nil {
		t.Fatalf("audit: %v", err)
	}
	if len(provider.snapshotCalls) != 1 || provider.snapshotCalls[0] != "app.users" {
		t.Fatalf("snapshot calls = %#v, want app.users", provider.snapshotCalls)
	}
	if !hasDMLTableExistenceFinding(result.Statements[0].Findings) {
		t.Fatalf("expected missing mutation target finding, got %#v", result.Statements[0].Findings)
	}
}

func TestAuditMixedUpdateKeepsKnownTarget(t *testing.T) {
	t.Parallel()
	config := writeIsolatedPolicy(t, map[string]policy.RulePolicy{
		"dml.table.denylist.forbid": {Enabled: true, Params: map[string]any{"tables": []string{"audit_log"}}},
	})
	for _, dialect := range []spec.Dialect{spec.DialectMySQL, spec.DialectTiDB} {
		t.Run(string(dialect), func(t *testing.T) {
			provider := &dmlTableMetadataProvider{snapshots: map[string]*spec.TableSnapshot{
				"app.audit_log": {Schema: "app", Exists: true},
			}}
			result, err := AuditSQL(context.Background(), Request{
				SQL:              "UPDATE audit_log l JOIN users u ON l.uid=u.id SET l.reviewed=1, last_seen=1 WHERE u.id=1",
				Dialect:          dialect,
				Schema:           "app",
				ConfigPath:       config,
				MetadataProvider: provider,
			})
			if err != nil {
				t.Fatal(err)
			}
			if len(provider.snapshotCalls) != 1 || provider.snapshotCalls[0] != "app.audit_log" {
				t.Errorf("snapshot calls = %v, want only app.audit_log", provider.snapshotCalls)
			}
			findings := result.Statements[0].Findings
			if len(findings) != 1 || findings[0].RuleID != "dml.table.denylist.forbid" || findings[0].Metadata["table"] != "audit_log" {
				t.Errorf("expected audit_log denylist finding, got %+v", findings)
			}
		})
	}
}

func TestEnrichMetadataKeepsRequestSchemaForPostgreSQLAndDDL(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		dialect   spec.Dialect
		statement spec.Statement
	}{
		{
			name:    "postgresql dml",
			dialect: spec.DialectPostgreSQL,
			statement: spec.Statement{
				Kind:    spec.KindDML,
				Dialect: spec.DialectPostgreSQL,
				DML:     &spec.DML{Operation: spec.DMLOperationUpdate, Tables: []spec.Table{{Schema: "tenant_a", Name: "users"}}},
			},
		},
		{
			name:    "mysql ddl",
			dialect: spec.DialectMySQL,
			statement: spec.Statement{
				Kind:    spec.KindDDL,
				Dialect: spec.DialectMySQL,
				DDL:     &spec.DDL{Operation: spec.DDLOperationAlterTable, Table: &spec.Table{Schema: "tenant_a", Name: "users"}, Alter: []spec.Alter{{Action: "add_column", Name: "email"}}},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			provider := &dmlTableMetadataProvider{
				snapshots: map[string]*spec.TableSnapshot{
					"app.users":      {Schema: "app", Exists: true},
					"tenant_a.users": {Schema: "tenant_a", Exists: true},
				},
			}
			enriched, err := enrichStatementsWithMetadata(context.Background(), tc.dialect, &MetadataRequest{
				Schema:   "app",
				Provider: provider,
			}, []spec.Statement{tc.statement}, nil)
			if err != nil {
				t.Fatalf("enrich: %v", err)
			}
			// A DML statement's explicit schema qualifier wins over the request
			// schema for provider reads on every dialect; DDL keeps the request
			// schema for provider reads (legacy contract).
			wantCall := "tenant_a.users"
			wantMetadataSchema := "app"
			if tc.statement.DML != nil {
				wantMetadataSchema = "tenant_a"
			}
			if len(provider.snapshotCalls) != 1 || provider.snapshotCalls[0] != wantCall {
				t.Fatalf("snapshot calls = %#v, want %s", provider.snapshotCalls, wantCall)
			}
			if enriched[0].Metadata == nil || enriched[0].Metadata.Schema != wantMetadataSchema {
				t.Fatalf("metadata schema = %#v, want %s", enriched[0].Metadata, wantMetadataSchema)
			}
		})
	}
}

func TestAuditMetadataDMLDoesNotCheckInsertSelectSourceTables(t *testing.T) {
	t.Parallel()

	provider := &dmlTableMetadataProvider{
		snapshots: map[string]*spec.TableSnapshot{
			"app.archive_users": {Schema: "app", Exists: true},
		},
	}
	result, err := AuditSQL(context.Background(), Request{
		SQL:              "INSERT INTO archive_users SELECT id FROM missing_source_users",
		Dialect:          spec.DialectMySQL,
		Schema:           "app",
		MetadataProvider: provider,
	})
	if err != nil {
		t.Fatalf("audit: %v", err)
	}
	if len(provider.snapshotCalls) != 1 || provider.snapshotCalls[0] != "app.archive_users" {
		t.Fatalf("snapshot calls = %#v, want only app.archive_users", provider.snapshotCalls)
	}
	if hasDMLTableExistenceFinding(result.Statements[0].Findings) {
		t.Fatalf("source-table absence must not produce a target existence finding: %#v", result.Statements[0].Findings)
	}
}

func TestOrderedDMLBindsTemporaryShadow(t *testing.T) {
	const sql = `CREATE TABLE IF NOT EXISTS users (catalog_id INT);
CREATE TEMPORARY TABLE users (id INT PRIMARY KEY);
UPDATE users SET id=2 WHERE id=1; DELETE FROM users WHERE id=2; INSERT INTO users VALUES (3);
DROP TEMPORARY TABLE users; DELETE FROM users WHERE catalog_id=1;`
	for _, dialect := range []spec.Dialect{spec.DialectMySQL, spec.DialectTiDB} {
		t.Run(string(dialect), func(t *testing.T) {
			provider := &fakeMetadataProvider{snapshot: &spec.TableSnapshot{
				Exists: true, Table: &spec.Table{Name: "users"}, Columns: []spec.Column{{Name: "catalog_id"}}, Options: map[string]string{"table_rows": "1000"},
			}}
			statements := t14r1Enrich(t, dialect, sql, provider)
			for _, stmt := range statements[2:5] {
				snap := stmt.Metadata.TargetTable
				if snap == nil || !snap.Temporary || len(snap.Columns) != 1 || snap.Columns[0].Name != "id" || supportsPlannerImpact(stmt) {
					t.Fatalf("%s must only see temporary users: %+v", stmt.RawSQL, snap)
				}
			}
			snap := statements[6].Metadata.TargetTable
			if snap == nil || snap.Temporary || snap.Options["table_rows"] != "1000" || snap.Columns[0].Name != "catalog_id" || len(provider.tableCalls) != 1 {
				t.Fatalf("shadowed catalog snapshot was changed: %+v, reads %v", snap, provider.tableCalls)
			}
		})
	}
}

func TestAuditMetadataDMLLookupFailureRemainsAnError(t *testing.T) {
	t.Parallel()

	wantErr := errors.New("metadata lookup timed out")
	result, err := AuditSQL(context.Background(), Request{
		SQL:              "DELETE FROM users WHERE id = 1",
		Dialect:          spec.DialectTiDB,
		Schema:           "app",
		MetadataProvider: &dmlTableMetadataProvider{snapshotErr: wantErr},
	})
	if err == nil || !errors.Is(err, wantErr) {
		t.Fatalf("expected metadata lookup error %v, got result=%#v err=%v", wantErr, result, err)
	}
}

type dmlTableMetadataProvider struct {
	snapshots     map[string]*spec.TableSnapshot
	snapshotCalls []string
	snapshotErr   error
}

func (p *dmlTableMetadataProvider) LoadInstanceFacts(context.Context, spec.Dialect, string) (*spec.InstanceFacts, error) {
	return &spec.InstanceFacts{}, nil
}

func (p *dmlTableMetadataProvider) LoadTableSnapshot(_ context.Context, _ spec.Dialect, schema, table string) (*spec.TableSnapshot, error) {
	key := schema + "." + table
	p.snapshotCalls = append(p.snapshotCalls, key)
	if p.snapshotErr != nil {
		return nil, p.snapshotErr
	}
	return p.snapshots[key], nil
}

func hasDMLTableExistenceFinding(findings []rule.Finding) bool {
	for _, finding := range findings {
		if finding.RuleID == "dml.table.exists.require" {
			return true
		}
	}
	return false
}
