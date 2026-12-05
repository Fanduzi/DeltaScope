//go:build postgresql

// Package audit verifies PostgreSQL stays off the MySQL/TiDB T05 ordered
// schema-state machine while applying Milestone 3 minimal prospective
// table-existence state without fabricating live PG17 catalog proof or
// emitting unknown_table_state gaps.
package audit

import (
	"context"
	"reflect"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/report"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

// C4 / M3-T1: PostgreSQL with a request schema and no provider stays off the
// MySQL/TiDB ordered-state pass (never deriving column/index/constraint shapes
// or live PG17 catalog fields), while overlaying minimal prospective
// table-existence state after in-batch CREATE TABLE.
func TestBatchStatePostgreSQLSchemaWithoutProviderStaysOnLegacyPath(t *testing.T) {
	t.Parallel()
	parsed, parseErr := parseSQL(context.Background(),
		"CREATE TABLE t (id INT PRIMARY KEY); ALTER TABLE t ADD COLUMN c INT;", spec.DialectPostgreSQL)
	if parseErr != nil || len(parsed.Statements) != 2 {
		t.Fatalf("parse: err=%v statements=%d", parseErr, len(parsed.Statements))
	}
	statements, err := Extract(context.Background(), parsed)
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	enriched, err := enrichStatementsWithMetadata(context.Background(), spec.DialectPostgreSQL,
		&MetadataRequest{Schema: "public"}, statements, parsed.failures)
	if err != nil {
		t.Fatalf("enrich: %v", err)
	}
	if enriched[0].Metadata == nil || enriched[0].Metadata.Schema != "public" || enriched[0].Metadata.TargetTable != nil {
		t.Fatalf("untouched PostgreSQL statement 0 must keep schema with nil TargetTable, got %+v", enriched[0].Metadata)
	}
	if enriched[1].Metadata == nil || enriched[1].Metadata.Schema != "public" {
		t.Fatalf("PostgreSQL metadata schema must stay attached, got %+v", enriched[1].Metadata)
	}
	target := enriched[1].Metadata.TargetTable
	if target == nil || !target.Prospective || !target.Exists || target.Schema != "public" || target.Table == nil || target.Table.Name != "t" {
		t.Fatalf("statement 1 must carry minimal prospective table presence, got %+v", target)
	}
	if target.PGRelation != (spec.PGRelationState{}) || target.PGColumns != nil || target.PGConstraints != nil ||
		target.Indexes != nil || target.Constraints != nil || target.Options != nil {
		t.Fatalf("prospective snapshot must never fabricate live PG17 catalog or member fields, got %+v", target)
	}
	if !target.PGProspectiveColumnsKnown || len(target.Columns) != 1 || target.Columns[0].Name != "id" || target.PGProspectiveDropDepRisk {
		t.Fatalf("statement 1 must carry only the batch CREATE TABLE column id, got %+v", target.Columns)
	}
}

// C4 / M3-T1: PostgreSQL with provider stays off the MySQL/TiDB ordered-state
// pass, overlays minimal prospective existence after CREATE TABLE without
// deriving column shapes or live PG17 catalog fields, and never mutates the
// provider cache.
func TestBatchStatePostgreSQLProviderStaysOnLegacyPath(t *testing.T) {
	t.Parallel()
	parsed, parseErr := parseSQL(context.Background(),
		"CREATE TABLE t (id INT PRIMARY KEY); ALTER TABLE t ADD COLUMN c INT;", spec.DialectPostgreSQL)
	if parseErr != nil || len(parsed.Statements) != 2 {
		t.Fatalf("parse: err=%v statements=%d", parseErr, len(parsed.Statements))
	}
	statements, err := Extract(context.Background(), parsed)
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	snapshot := &spec.TableSnapshot{
		Exists:  true,
		Table:   &spec.Table{Schema: "public", Name: "t"},
		Columns: []spec.Column{{Name: "id", Type: "int"}},
	}
	snapshotBefore := cloneTableSnapshot(snapshot)
	provider := &dmlTableMetadataProvider{snapshots: map[string]*spec.TableSnapshot{
		"public.t": snapshot,
	}}
	enriched, err := enrichStatementsWithMetadata(context.Background(), spec.DialectPostgreSQL,
		&MetadataRequest{Schema: "public", Provider: provider}, statements, parsed.failures)
	if err != nil {
		t.Fatalf("enrich: %v", err)
	}
	if enriched[0].Metadata == nil || enriched[0].Metadata.TargetTable == nil || enriched[0].Metadata.TargetTable.Prospective || len(enriched[0].Metadata.TargetTable.Columns) != 1 {
		t.Fatalf("statement 0 must keep exact pre-batch provider snapshot, got %+v", enriched[0].Metadata)
	}
	if enriched[1].Metadata == nil || enriched[1].Metadata.TargetTable == nil {
		t.Fatalf("statement 1 must keep existing table metadata when CREATE TABLE hits an already-existing live table, got %+v", enriched[1].Metadata)
	}
	target := enriched[1].Metadata.TargetTable
	if target.Prospective || !target.Exists {
		t.Fatalf("duplicate CREATE TABLE on an existing live table must preserve pre-batch live snapshot, got %+v", target)
	}
	if got := len(target.Columns); got != 1 || target.Columns[0].Name != "id" {
		t.Fatalf("PostgreSQL must not derive column c on pre-existing live table, got %+v", target.Columns)
	}
	if target.PGRelation != (spec.PGRelationState{}) || target.PGColumns != nil || target.PGConstraints != nil {
		t.Fatalf("post-DDL live snapshot must withhold stale PG17 catalog proof, got %+v", target)
	}
	if !reflect.DeepEqual(snapshot, snapshotBefore) {
		t.Fatalf("provider snapshot mutated:\n got %+v\nwant %+v", snapshot, snapshotBefore)
	}
}

// C4/R2: PostgreSQL keeps its full pre-T05 result contract — the new
// unknown_table_state gap projection is MySQL/TiDB-only. Every request
// shape runs the real AuditSQL path so findings, gaps, coverage, and the
// verdict are pinned together, not just the enrichment seam.
func TestBatchStatePostgreSQLResultContractKeepsLegacyShape(t *testing.T) {
	t.Parallel()

	existencePolicy := t05PolicyPath(t, map[string]string{
		"ddl.table.exists.create.forbid": "",
		"ddl.table.exists.alter.require": "",
	})
	provider := &dmlTableMetadataProvider{snapshots: map[string]*spec.TableSnapshot{
		"public.t": {
			Exists:  true,
			Table:   &spec.Table{Schema: "public", Name: "t"},
			Columns: []spec.Column{{Name: "id", Type: "int"}},
		},
		"public.gone": {
			Exists:  false,
			Table:   &spec.Table{Schema: "public", Name: "gone"},
			Columns: []spec.Column{},
		},
	}}

	t.Run("no request metadata emits no new gaps", func(t *testing.T) {
		t.Parallel()
		result, err := AuditSQL(context.Background(), Request{
			SQL:        "CREATE TABLE t (id INT PRIMARY KEY); ALTER TABLE t ADD COLUMN c INT;",
			Dialect:    spec.DialectPostgreSQL,
			ConfigPath: existencePolicy,
		})
		if err != nil {
			t.Fatalf("audit: %v", err)
		}
		for i := range result.Statements {
			if len(result.Statements[i].EvidenceGaps) != 0 {
				t.Fatalf("PostgreSQL statement %d must not report ordered-state gaps, got %+v", i, result.Statements[i].EvidenceGaps)
			}
			if len(result.Statements[i].Findings) != 0 {
				t.Fatalf("PostgreSQL statement %d must stay clean without a provider, got %+v", i, result.Statements[i].Findings)
			}
		}
		if result.Verdict != report.VerdictPass {
			t.Fatalf("verdict must stay pass, got %s", result.Verdict)
		}
	})

	t.Run("schema-only request emits no new gaps", func(t *testing.T) {
		t.Parallel()
		result, err := AuditSQL(context.Background(), Request{
			SQL:        "CREATE TABLE t (id INT PRIMARY KEY); ALTER TABLE t ADD COLUMN c INT;",
			Dialect:    spec.DialectPostgreSQL,
			Schema:     "public",
			ConfigPath: existencePolicy,
		})
		if err != nil {
			t.Fatalf("audit: %v", err)
		}
		for i := range result.Statements {
			if len(result.Statements[i].EvidenceGaps) != 0 {
				t.Fatalf("PostgreSQL schema-only statement %d must not report gaps, got %+v", i, result.Statements[i].EvidenceGaps)
			}
		}
		if result.Verdict != report.VerdictPass {
			t.Fatalf("verdict must stay pass, got %s", result.Verdict)
		}
	})

	t.Run("provider-backed findings stay intact", func(t *testing.T) {
		t.Parallel()
		result, err := AuditSQL(context.Background(), Request{
			SQL:              "CREATE TABLE t (id INT PRIMARY KEY); ALTER TABLE gone ADD COLUMN c INT;",
			Dialect:          spec.DialectPostgreSQL,
			Schema:           "public",
			ConfigPath:       existencePolicy,
			MetadataProvider: provider,
		})
		if err != nil {
			t.Fatalf("audit: %v", err)
		}
		// The legacy real findings still fire against provider facts.
		create := t05FindingsByRule(result, 0, "ddl.table.exists.create.forbid")
		if len(create) != 1 || create[0].Level != rule.LevelBlocker {
			t.Fatalf("existing-table create must keep its PG blocker, got %+v", result.Statements[0].Findings)
		}
		alter := t05FindingsByRule(result, 1, "ddl.table.exists.alter.require")
		if len(alter) != 1 || alter[0].Level != rule.LevelBlocker {
			t.Fatalf("absent-table alter must keep its PG blocker, got %+v", result.Statements[1].Findings)
		}
		for i := range result.Statements {
			if len(result.Statements[i].EvidenceGaps) != 0 {
				t.Fatalf("provider-backed PostgreSQL statement %d must not report gaps, got %+v", i, result.Statements[i].EvidenceGaps)
			}
		}
	})
}
