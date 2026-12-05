//go:build postgresql

package audit

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/report"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func pgProspectivePolicy(t *testing.T, extra map[string]string) string {
	t.Helper()
	rules := map[string]string{
		"ddl.table.exists.create.forbid": "",
		"ddl.table.exists.alter.require": "",
		"dml.table.exists.require":       "",
	}
	for id, cfg := range extra {
		rules[id] = cfg
	}
	return t05PolicyPath(t, rules)
}

func pgHasFinding(result report.Result, stmtIndex int, ruleID string) bool {
	if stmtIndex < 0 || stmtIndex >= len(result.Statements) {
		return false
	}
	for _, f := range result.Statements[stmtIndex].Findings {
		if f.RuleID == ruleID {
			return true
		}
	}
	return false
}

func pgHasGapReason(result report.Result, stmtIndex int, reason string) bool {
	if stmtIndex < 0 || stmtIndex >= len(result.Statements) {
		return false
	}
	for _, g := range result.Statements[stmtIndex].EvidenceGaps {
		if g.ReasonCode == reason {
			return true
		}
	}
	return false
}

func TestPGProspectiveOnlineCreateAlterDMLFlow(t *testing.T) {
	t.Parallel()

	policy := pgProspectivePolicy(t, nil)
	absent := &spec.TableSnapshot{
		Schema: "public",
		Exists: false,
		Table:  &spec.Table{Schema: "public", Name: "orders"},
	}
	absentBefore := cloneTableSnapshot(absent)
	provider := &dmlTableMetadataProvider{snapshots: map[string]*spec.TableSnapshot{
		"public.orders": absent,
	}}

	result, err := AuditSQL(context.Background(), Request{
		SQL: `
CREATE TABLE orders (id INT PRIMARY KEY);
ALTER TABLE orders ADD COLUMN total INT;
INSERT INTO orders VALUES (1, 100);
UPDATE orders SET total = 200 WHERE id = 1;
DELETE FROM orders WHERE id = 1;
`,
		Dialect:          spec.DialectPostgreSQL,
		Schema:           "public",
		ConfigPath:       policy,
		MetadataProvider: provider,
	})
	if err != nil {
		t.Fatalf("audit: %v", err)
	}
	if result.Verdict != report.VerdictPass {
		t.Fatalf("verdict = %s, want pass; statements=%+v", result.Verdict, result.Statements)
	}
	for i, s := range result.Statements {
		if len(s.Findings) != 0 || len(s.EvidenceGaps) != 0 {
			t.Fatalf("statement %d expected zero findings/gaps, got findings=%+v gaps=%+v", i, s.Findings, s.EvidenceGaps)
		}
	}
	if !reflect.DeepEqual(absent, absentBefore) {
		t.Fatalf("provider snapshot mutated:\n got %+v\nwant %+v", absent, absentBefore)
	}
}

func TestPGProspectiveDuplicateCreateAndIfNotExists(t *testing.T) {
	t.Parallel()

	policy := pgProspectivePolicy(t, nil)

	for _, mode := range []string{"offline", "online"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			var provider MetadataProvider
			if mode == "online" {
				provider = &dmlTableMetadataProvider{snapshots: map[string]*spec.TableSnapshot{
					"public.t": {Schema: "public", Exists: false, Table: &spec.Table{Schema: "public", Name: "t"}},
				}}
			}

			dupRes, err := AuditSQL(context.Background(), Request{
				SQL:              "CREATE TABLE t (id INT); CREATE TABLE t (id INT);",
				Dialect:          spec.DialectPostgreSQL,
				Schema:           "public",
				ConfigPath:       policy,
				MetadataProvider: provider,
			})
			if err != nil {
				t.Fatalf("duplicate create audit: %v", err)
			}
			if pgHasFinding(dupRes, 0, "ddl.table.exists.create.forbid") {
				t.Fatalf("first create should not fire create.forbid: %+v", dupRes.Statements[0].Findings)
			}
			if !pgHasFinding(dupRes, 1, "ddl.table.exists.create.forbid") {
				t.Fatalf("second duplicate create must fire create.forbid: %+v", dupRes.Statements[1].Findings)
			}
			if dupRes.Verdict != report.VerdictReject {
				t.Fatalf("verdict = %s, want reject", dupRes.Verdict)
			}

			ineRes, err := AuditSQL(context.Background(), Request{
				SQL:              "CREATE TABLE t (id INT); CREATE TABLE IF NOT EXISTS t (id INT);",
				Dialect:          spec.DialectPostgreSQL,
				Schema:           "public",
				ConfigPath:       policy,
				MetadataProvider: provider,
			})
			if err != nil {
				t.Fatalf("if-not-exists audit: %v", err)
			}
			if pgHasFinding(ineRes, 1, "ddl.table.exists.create.forbid") {
				t.Fatalf("CREATE TABLE IF NOT EXISTS must not fire create.forbid: %+v", ineRes.Statements[1].Findings)
			}
			if ineRes.Verdict != report.VerdictPass {
				t.Fatalf("verdict = %s, want pass", ineRes.Verdict)
			}
		})
	}
}

func TestPGProspectiveDropRecreateAndPostDropBlockers(t *testing.T) {
	t.Parallel()

	policy := pgProspectivePolicy(t, map[string]string{
		"ddl.table.drop.rows.max_count":     "      limit: 100\n",
		"ddl.table.truncate.rows.max_count": "      limit: 100\n",
	})

	t.Run("online drop then recreate passes without false blocker", func(t *testing.T) {
		t.Parallel()
		provider := &dmlTableMetadataProvider{snapshots: map[string]*spec.TableSnapshot{
			"public.users": {Schema: "public", Exists: true, Table: &spec.Table{Schema: "public", Name: "users"}},
		}}
		res, err := AuditSQL(context.Background(), Request{
			SQL:              "DROP TABLE users; CREATE TABLE users (id INT);",
			Dialect:          spec.DialectPostgreSQL,
			Schema:           "public",
			ConfigPath:       policy,
			MetadataProvider: provider,
		})
		if err != nil {
			t.Fatalf("audit: %v", err)
		}
		if pgHasFinding(res, 1, "ddl.table.exists.create.forbid") {
			t.Fatalf("DROP then CREATE must not fire create.forbid: %+v", res.Statements[1].Findings)
		}
		if res.Verdict != report.VerdictPass {
			t.Fatalf("verdict = %s, want pass", res.Verdict)
		}
	})

	t.Run("online and offline drop blocks alter and dml including multi-target drop", func(t *testing.T) {
		t.Parallel()
		for _, online := range []bool{false, true} {
			var provider MetadataProvider
			if online {
				provider = &dmlTableMetadataProvider{snapshots: map[string]*spec.TableSnapshot{
					"public.a": {Schema: "public", Exists: true, Table: &spec.Table{Schema: "public", Name: "a"}, Options: map[string]string{"table_rows": "5000"}},
					"public.b": {Schema: "public", Exists: true, Table: &spec.Table{Schema: "public", Name: "b"}, Options: map[string]string{"table_rows": "5000"}},
				}}
			}
			res, err := AuditSQL(context.Background(), Request{
				SQL: `
DROP TABLE a, b;
ALTER TABLE a ADD COLUMN x INT;
INSERT INTO a VALUES (1);
UPDATE b SET id = 2 WHERE id = 1;
DELETE FROM b WHERE id = 1;
TRUNCATE TABLE a;
`,
				Dialect:          spec.DialectPostgreSQL,
				Schema:           "public",
				ConfigPath:       policy,
				MetadataProvider: provider,
			})
			if err != nil {
				t.Fatalf("online=%v audit: %v", online, err)
			}
			if !pgHasFinding(res, 1, "ddl.table.exists.alter.require") {
				t.Fatalf("online=%v: expected alter blocker after DROP TABLE a, b", online)
			}
			for _, idx := range []int{2, 3, 4} {
				if !pgHasFinding(res, idx, "dml.table.exists.require") {
					t.Fatalf("online=%v: expected dml blocker at stmt %d after DROP TABLE a, b", online, idx)
				}
			}
			if pgHasFinding(res, 5, "ddl.table.truncate.rows.max_count") {
				t.Fatalf("online=%v: dropped table must clear stale table_rows on TRUNCATE", online)
			}
		}
	})

	t.Run("drop table cascade marks dropped target absent and withholds unrelated snapshot", func(t *testing.T) {
		t.Parallel()
		provider := &dmlTableMetadataProvider{snapshots: map[string]*spec.TableSnapshot{
			"public.a": {Schema: "public", Exists: true, Table: &spec.Table{Schema: "public", Name: "a"}},
			"public.b": {Schema: "public", Exists: false, Table: &spec.Table{Schema: "public", Name: "b"}},
		}}
		res, err := AuditSQL(context.Background(), Request{
			SQL:              "DROP TABLE a CASCADE; ALTER TABLE a ADD COLUMN c INT; ALTER TABLE b ADD COLUMN c INT;",
			Dialect:          spec.DialectPostgreSQL,
			Schema:           "public",
			ConfigPath:       policy,
			MetadataProvider: provider,
		})
		if err != nil {
			t.Fatalf("audit: %v", err)
		}
		if !pgHasFinding(res, 1, "ddl.table.exists.alter.require") {
			t.Fatalf("explicitly dropped cascade target a must block alter: %+v", res.Statements[1].Findings)
		}
		if pgHasFinding(res, 2, "ddl.table.exists.alter.require") {
			t.Fatalf("unrelated table b after DROP CASCADE must withhold stale snapshot (no false blocker): %+v", res.Statements[2].Findings)
		}
	})
}

func TestPGProspectiveRenameAndSetSchemaEndToEnd(t *testing.T) {
	t.Parallel()

	policy := pgProspectivePolicy(t, nil)

	t.Run("rename moves table existence online", func(t *testing.T) {
		t.Parallel()
		provider := &dmlTableMetadataProvider{snapshots: map[string]*spec.TableSnapshot{
			"public.old_tbl": {Schema: "public", Exists: true, Table: &spec.Table{Schema: "public", Name: "old_tbl"}},
			"public.new_tbl": {Schema: "public", Exists: false, Table: &spec.Table{Schema: "public", Name: "new_tbl"}},
		}}
		res, err := AuditSQL(context.Background(), Request{
			SQL: `
ALTER TABLE old_tbl RENAME TO new_tbl;
ALTER TABLE old_tbl ADD COLUMN x INT;
ALTER TABLE new_tbl ADD COLUMN y INT;
INSERT INTO new_tbl VALUES (1);
`,
			Dialect:          spec.DialectPostgreSQL,
			Schema:           "public",
			ConfigPath:       policy,
			MetadataProvider: provider,
		})
		if err != nil {
			t.Fatalf("audit: %v", err)
		}
		if !pgHasFinding(res, 1, "ddl.table.exists.alter.require") {
			t.Fatalf("old_tbl after rename must block alter: %+v", res.Statements[1].Findings)
		}
		if pgHasFinding(res, 2, "ddl.table.exists.alter.require") || pgHasFinding(res, 3, "dml.table.exists.require") {
			t.Fatalf("new_tbl after rename must pass alter/insert: alter=%+v insert=%+v", res.Statements[2].Findings, res.Statements[3].Findings)
		}
	})

	t.Run("set schema moves table existence across schemas", func(t *testing.T) {
		t.Parallel()
		provider := &dmlTableMetadataProvider{snapshots: map[string]*spec.TableSnapshot{
			"public.t":  {Schema: "public", Exists: true, Table: &spec.Table{Schema: "public", Name: "t"}},
			"archive.t": {Schema: "archive", Exists: false, Table: &spec.Table{Schema: "archive", Name: "t"}},
		}}
		res, err := AuditSQL(context.Background(), Request{
			SQL: `
ALTER TABLE public.t SET SCHEMA archive;
ALTER TABLE public.t ADD COLUMN x INT;
ALTER TABLE archive.t ADD COLUMN y INT;
`,
			Dialect:          spec.DialectPostgreSQL,
			Schema:           "public",
			ConfigPath:       policy,
			MetadataProvider: provider,
		})
		if err != nil {
			t.Fatalf("audit: %v", err)
		}
		if !pgHasFinding(res, 1, "ddl.table.exists.alter.require") {
			t.Fatalf("public.t after SET SCHEMA archive must block alter")
		}
		if pgHasFinding(res, 2, "ddl.table.exists.alter.require") {
			t.Fatalf("archive.t after SET SCHEMA archive must pass alter")
		}
	})

	t.Run("rename IF EXISTS absent source is no-op while occupied dest fails closed", func(t *testing.T) {
		t.Parallel()
		provider := &dmlTableMetadataProvider{snapshots: map[string]*spec.TableSnapshot{
			"public.missing": {Schema: "public", Exists: false, Table: &spec.Table{Schema: "public", Name: "missing"}},
			"public.dst":     {Schema: "public", Exists: false, Table: &spec.Table{Schema: "public", Name: "dst"}},
		}}
		res, err := AuditSQL(context.Background(), Request{
			SQL:              "ALTER TABLE IF EXISTS missing RENAME TO dst; ALTER TABLE dst ADD COLUMN c INT;",
			Dialect:          spec.DialectPostgreSQL,
			Schema:           "public",
			ConfigPath:       policy,
			MetadataProvider: provider,
		})
		if err != nil {
			t.Fatalf("audit: %v", err)
		}
		if !pgHasFinding(res, 1, "ddl.table.exists.alter.require") {
			t.Fatalf("IF EXISTS rename of absent source must be no-op so absent dst still blocks")
		}

		occProvider := &dmlTableMetadataProvider{snapshots: map[string]*spec.TableSnapshot{
			"public.src": {Schema: "public", Exists: true, Table: &spec.Table{Schema: "public", Name: "src"}},
			"public.occ": {Schema: "public", Exists: true, Table: &spec.Table{Schema: "public", Name: "occ"}},
		}}
		occRes, err := AuditSQL(context.Background(), Request{
			SQL:              "ALTER TABLE src RENAME TO occ; ALTER TABLE src ADD COLUMN c INT; CREATE TABLE occ (id INT);",
			Dialect:          spec.DialectPostgreSQL,
			Schema:           "public",
			ConfigPath:       policy,
			MetadataProvider: occProvider,
		})
		if err != nil {
			t.Fatalf("occupied audit: %v", err)
		}
		if pgHasFinding(occRes, 1, "ddl.table.exists.alter.require") || pgHasFinding(occRes, 2, "ddl.table.exists.create.forbid") {
			t.Fatalf("occupied destination rename must fail closed (withholding stale snapshots), got stmt1=%+v stmt2=%+v", occRes.Statements[1].Findings, occRes.Statements[2].Findings)
		}
	})
}

func TestPGProspectiveCaseTempCatalogAndContamination(t *testing.T) {
	t.Parallel()

	policy := pgProspectivePolicy(t, nil)

	t.Run("case-sensitive and schema isolation", func(t *testing.T) {
		t.Parallel()
		provider := &dmlTableMetadataProvider{snapshots: map[string]*spec.TableSnapshot{
			"public.Users": {Schema: "public", Exists: false, Table: &spec.Table{Schema: "public", Name: "Users"}},
			"public.users": {Schema: "public", Exists: false, Table: &spec.Table{Schema: "public", Name: "users"}},
			"app.t":        {Schema: "app", Exists: false, Table: &spec.Table{Schema: "app", Name: "t"}},
			"public.t":     {Schema: "public", Exists: false, Table: &spec.Table{Schema: "public", Name: "t"}},
		}}
		res, err := AuditSQL(context.Background(), Request{
			SQL: `
CREATE TABLE "Users" (id INT);
ALTER TABLE "Users" ADD COLUMN a INT;
ALTER TABLE users ADD COLUMN b INT;
CREATE TABLE app.t (id INT);
ALTER TABLE app.t ADD COLUMN c INT;
ALTER TABLE t ADD COLUMN d INT;
`,
			Dialect:          spec.DialectPostgreSQL,
			Schema:           "public",
			ConfigPath:       policy,
			MetadataProvider: provider,
		})
		if err != nil {
			t.Fatalf("audit: %v", err)
		}
		if pgHasFinding(res, 1, "ddl.table.exists.alter.require") {
			t.Fatalf("quoted Users must match created Users")
		}
		if !pgHasFinding(res, 2, "ddl.table.exists.alter.require") {
			t.Fatalf("lowercase users must stay distinct from quoted Users and still block")
		}
		if pgHasFinding(res, 4, "ddl.table.exists.alter.require") {
			t.Fatalf("app.t must match created app.t")
		}
		if !pgHasFinding(res, 5, "ddl.table.exists.alter.require") {
			t.Fatalf("unqualified public.t must stay distinct from app.t and still block")
		}
	})

	t.Run("temp, pg_temp, and catalog-qualified creates do not mutate permanent schema and temp shadows unqualified", func(t *testing.T) {
		t.Parallel()
		provider := &dmlTableMetadataProvider{snapshots: map[string]*spec.TableSnapshot{
			"public.t": {Schema: "public", Exists: false, Table: &spec.Table{Schema: "public", Name: "t"}},
		}}
		res, err := AuditSQL(context.Background(), Request{
			SQL: `
CREATE TEMP TABLE t (id INT);
CREATE TABLE pg_temp_3.t (id INT);
CREATE TABLE mydb.public.t (id INT);
ALTER TABLE public.t ADD COLUMN c INT;
ALTER TABLE t ADD COLUMN d INT;
`,
			Dialect:          spec.DialectPostgreSQL,
			Schema:           "public",
			ConfigPath:       policy,
			MetadataProvider: provider,
		})
		if err != nil {
			t.Fatalf("audit: %v", err)
		}
		if !pgHasFinding(res, 3, "ddl.table.exists.alter.require") {
			t.Fatalf("temp/pg_temp/catalog-qualified creates must not satisfy qualified permanent public.t existence")
		}
		if pgHasFinding(res, 4, "ddl.table.exists.alter.require") {
			t.Fatalf("unqualified ALTER TABLE t after CREATE TEMP TABLE t must fail closed (zero false blocker), got %+v", res.Statements[4].Findings)
		}
	})

	t.Run("parse failure, unsupported, drop schema, alter schema rename contaminate", func(t *testing.T) {
		t.Parallel()
		provider := &dmlTableMetadataProvider{snapshots: map[string]*spec.TableSnapshot{
			"public.t": {Schema: "public", Exists: true, Table: &spec.Table{Schema: "public", Name: "t"}},
			"app.t":    {Schema: "app", Exists: true, Table: &spec.Table{Schema: "app", Name: "t"}},
		}}

		// Parse failure contaminates subsequent statements (withholding stale snapshot).
		pfRes, err := AuditSQL(context.Background(), Request{
			SQL:              "DROP TABLE t;\nNOT VALID SQL !!!;\nALTER TABLE t ADD COLUMN c INT;",
			Dialect:          spec.DialectPostgreSQL,
			Schema:           "public",
			ConfigPath:       policy,
			MetadataProvider: provider,
		})
		if err == nil || len(pfRes.Diagnostics) == 0 {
			t.Fatalf("expected parse error and diagnostic, got err=%v diagnostics=%+v", err, pfRes.Diagnostics)
		}
		if len(pfRes.Statements) != 2 {
			t.Fatalf("expected 2 parsed statements around failure, got %d", len(pfRes.Statements))
		}
		if pgHasFinding(pfRes, 1, "ddl.table.exists.alter.require") {
			t.Fatalf("parse failure must contaminate state and withhold TargetTable, got %+v", pfRes.Statements[1].Findings)
		}

		// Unsupported statement (CREATE TABLE AS SELECT) contaminates state.
		unsupRes, err := AuditSQL(context.Background(), Request{
			SQL:              "DROP TABLE t; CREATE TABLE x AS SELECT 1; ALTER TABLE t ADD COLUMN c INT;",
			Dialect:          spec.DialectPostgreSQL,
			Schema:           "public",
			ConfigPath:       policy,
			MetadataProvider: provider,
		})
		if err != nil && !errors.Is(err, ErrUnsupportedStatement) {
			t.Fatalf("unsupported audit: %v", err)
		}
		if pgHasFinding(unsupRes, 2, "ddl.table.exists.alter.require") {
			t.Fatalf("unsupported statement must contaminate state, got %+v", unsupRes.Statements[2].Findings)
		}

		// DROP SCHEMA app invalidates app.t while leaving public.t intact; DROP SCHEMA CASCADE contaminates all.
		dsRes, err := AuditSQL(context.Background(), Request{
			SQL: `
DROP TABLE public.t;
DROP TABLE app.t;
DROP SCHEMA app;
ALTER TABLE app.t ADD COLUMN a INT;
ALTER TABLE public.t ADD COLUMN b INT;
DROP SCHEMA other CASCADE;
ALTER TABLE public.t ADD COLUMN c INT;
`,
			Dialect:          spec.DialectPostgreSQL,
			Schema:           "public",
			ConfigPath:       policy,
			MetadataProvider: provider,
		})
		if err != nil {
			t.Fatalf("drop schema audit: %v", err)
		}
		if pgHasFinding(dsRes, 3, "ddl.table.exists.alter.require") {
			t.Fatalf("DROP SCHEMA app must invalidate app.t to unknown")
		}
		if !pgHasFinding(dsRes, 4, "ddl.table.exists.alter.require") {
			t.Fatalf("DROP SCHEMA app (non-cascade) must preserve public.t absent blocker")
		}
		if pgHasFinding(dsRes, 6, "ddl.table.exists.alter.require") {
			t.Fatalf("DROP SCHEMA CASCADE must contaminate public.t to unknown")
		}

		// ALTER SCHEMA app RENAME TO archive invalidates both app and archive.
		asRes, err := AuditSQL(context.Background(), Request{
			SQL: `
DROP TABLE app.t;
ALTER SCHEMA app RENAME TO archive;
ALTER TABLE app.t ADD COLUMN a INT;
`,
			Dialect:          spec.DialectPostgreSQL,
			Schema:           "public",
			ConfigPath:       policy,
			MetadataProvider: provider,
		})
		if err != nil {
			t.Fatalf("alter schema audit: %v", err)
		}
		if pgHasFinding(asRes, 2, "ddl.table.exists.alter.require") {
			t.Fatalf("ALTER SCHEMA RENAME must invalidate app.t to unknown")
		}
	})
}

func TestPGProspectiveNeverFabricatesPG17CatalogProofOrOfflineGaps(t *testing.T) {
	t.Parallel()

	policy := pgProspectivePolicy(t, map[string]string{
		"ddl.alter.add_column.exists.forbid": "",
	})
	pg17Provider := &fakeMetadataProvider{
		instance: &spec.InstanceFacts{Version: "PostgreSQL 17.7"},
		snapshot: &spec.TableSnapshot{
			Schema:     "public",
			Exists:     false,
			Table:      &spec.Table{Schema: "public", Name: "t"},
			PGRelation: spec.PGRelationState{Name: "t"},
		},
	}

	res, err := AuditSQL(context.Background(), Request{
		SQL: `
CREATE TABLE public.t (id INT);
ALTER TABLE public.t ADD COLUMN c INT;
ALTER TABLE IF EXISTS public.t ADD COLUMN d INT;
`,
		Dialect:          spec.DialectPostgreSQL,
		Schema:           "public",
		ConfigPath:       policy,
		MetadataProvider: pg17Provider,
	})
	if err != nil {
		t.Fatalf("audit: %v", err)
	}
	// Statement 1: prospective presence satisfies ddl.table.exists.alter.require and
	// the batch's own exact column names settle the ADD identity check, while every
	// live PG17 catalog field stays empty.
	if pgHasFinding(res, 1, "ddl.table.exists.alter.require") {
		t.Fatalf("prospective presence must avoid false alter blocker on stmt 1: %+v", res.Statements[1].Findings)
	}
	if len(res.Statements[1].Findings) != 0 || pgHasGapReason(res, 1, "unproven_column_identity") {
		t.Fatalf("plain batch-created ordinary table must resolve ADD from its own columns, got findings=%+v gaps=%+v", res.Statements[1].Findings, res.Statements[1].EvidenceGaps)
	}
	// Statement 2: ALTER TABLE IF EXISTS requires live pg_class PGRelation proof;
	// prospective presence must NEVER satisfy pgAlterRelation!
	if !pgHasGapReason(res, 2, "unproven_alter_table_relation") || !pgHasGapReason(res, 2, "unproven_column_identity") {
		t.Fatalf("ALTER TABLE IF EXISTS must still owe live relation and column proof on stmt 2, got gaps=%+v", res.Statements[2].EvidenceGaps)
	}
	enriched := pgProspectiveEnriched(t, `
CREATE TABLE public.t (id INT);
ALTER TABLE public.t ADD COLUMN c INT;
`, &MetadataRequest{Schema: "public", Provider: pg17Provider})
	assertPGProspectiveTarget(t, enriched[1], []string{"id"}, true, false)
	// Never emit MySQL/TiDB unknown_table_state gaps on PostgreSQL.
	for i := range res.Statements {
		if pgHasGapReason(res, i, "unknown_table_state") {
			t.Fatalf("statement %d must never emit unknown_table_state gap on PostgreSQL: %+v", i, res.Statements[i].EvidenceGaps)
		}
	}

	// Untouched offline PG statements keep 0 findings, 0 unknown_table_state gaps, and clean JSON.
	offlineRes, err := AuditSQL(context.Background(), Request{
		SQL:        "ALTER TABLE untouched ADD COLUMN c INT;",
		Dialect:    spec.DialectPostgreSQL,
		ConfigPath: pgProspectivePolicy(t, nil),
	})
	if err != nil {
		t.Fatalf("offline audit: %v", err)
	}
	if offlineRes.Verdict != report.VerdictPass || len(offlineRes.Statements[0].Findings) != 0 || len(offlineRes.Statements[0].EvidenceGaps) != 0 {
		t.Fatalf("untouched offline statement must stay clean with zero gaps, got %+v", offlineRes.Statements[0])
	}
	if offlineRes.Statements[0].Coverage.Status != report.CoverageComplete {
		t.Fatalf("untouched offline statement coverage = %s, want complete", offlineRes.Statements[0].Coverage.Status)
	}

	encoded, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("marshal result: %v", err)
	}
	if strings.Contains(string(encoded), "Prospective") || strings.Contains(string(encoded), "PGTableTemporary") {
		t.Fatalf("internal prospective fields leaked into public JSON: %s", encoded)
	}

	// Confirm duplicate offline create fires blocker with LevelBlocker and zero gaps.
	dupOffline, err := AuditSQL(context.Background(), Request{
		SQL:        "CREATE TABLE t (id INT); CREATE TABLE t (id INT);",
		Dialect:    spec.DialectPostgreSQL,
		ConfigPath: pgProspectivePolicy(t, nil),
	})
	if err != nil {
		t.Fatalf("offline duplicate create audit: %v", err)
	}
	foundBlocker := false
	for _, f := range dupOffline.Statements[1].Findings {
		if f.RuleID == "ddl.table.exists.create.forbid" && f.Level == rule.LevelBlocker {
			foundBlocker = true
		}
	}
	if !foundBlocker {
		t.Fatalf("expected blocker ddl.table.exists.create.forbid on offline duplicate create, got %+v", dupOffline.Statements[1].Findings)
	}

	// Non-ordinary, guarded and multi-action shapes still owe unproven column
	// evidence: only a plain ordinary in-batch CREATE TABLE admits exact names.
	for name, sql := range map[string]string{
		"like":                    "CREATE TABLE t (LIKE src INCLUDING ALL); ALTER TABLE t ADD COLUMN c INT;",
		"inherits":                "CREATE TABLE t (id INT) INHERITS (parent); ALTER TABLE t ADD COLUMN c INT;",
		"of type":                 "CREATE TABLE t OF app.composite_type; ALTER TABLE t ADD COLUMN c INT;",
		"partitioned":             "CREATE TABLE t (id INT) PARTITION BY RANGE (id); ALTER TABLE t ADD COLUMN c INT;",
		"multi-action":            "CREATE TABLE t (id INT); ALTER TABLE t ADD COLUMN c INT, ADD COLUMN d INT;",
		"if exists":               "CREATE TABLE t (id INT); ALTER TABLE IF EXISTS t ADD COLUMN c INT;",
		"if not exists untracked": "CREATE TABLE IF NOT EXISTS t (id INT); ALTER TABLE t ADD COLUMN c INT;",
	} {
		t.Run(name, func(t *testing.T) {
			nonOrdinary, err := AuditSQL(context.Background(), Request{
				SQL:        sql,
				Dialect:    spec.DialectPostgreSQL,
				Schema:     "public",
				ConfigPath: policy,
			})
			if err != nil && !errors.Is(err, ErrUnsupportedStatement) {
				t.Fatalf("audit: %v", err)
			}
			if !pgHasGapReason(nonOrdinary, 1, "unproven_column_identity") &&
				!pgHasGapReason(nonOrdinary, 1, "unproven_alter_table_relation") {
				t.Fatalf("%s must still owe unproven column/relation evidence, got gaps=%+v", name, nonOrdinary.Statements[1].EvidenceGaps)
			}
			if pgHasGapReason(nonOrdinary, 1, "unknown_table_state") {
				t.Fatalf("%s must never emit unknown_table_state on PostgreSQL: %+v", name, nonOrdinary.Statements[1].EvidenceGaps)
			}
		})
	}
}

type pgPlannerSpyProvider struct {
	dmlTableMetadataProvider
	planCalls int
	planRows  int64
}

func (p *pgPlannerSpyProvider) LoadPlanEstimate(_ context.Context, _ spec.Statement) (*spec.ImpactEstimate, error) {
	p.planCalls++
	rows := p.planRows
	return &spec.ImpactEstimate{
		EstimatedRows: &rows,
		Source:        spec.ImpactSourcePlan,
		RiskLevel:     spec.ImpactRiskHigh,
		Confidence:    spec.ImpactConfidenceMedium,
		ReasonCodes:   []string{"explain_rows"},
	}, nil
}

type pgObjectSpyProvider struct {
	dmlTableMetadataProvider
	instance *spec.InstanceFacts
	resolve  func(spec.ObjectLookupRequest) (*spec.ObjectSnapshot, error)
}

func (p *pgObjectSpyProvider) LoadInstanceFacts(_ context.Context, _ spec.Dialect, _ string) (*spec.InstanceFacts, error) {
	return p.instance, nil
}

func (p *pgObjectSpyProvider) ResolveObject(_ context.Context, _ spec.Dialect, req spec.ObjectLookupRequest) (*spec.ObjectSnapshot, error) {
	if p.resolve != nil {
		return p.resolve(req)
	}
	return nil, nil
}

func TestPGProspectiveRemediationMatrixEndToEnd(t *testing.T) {
	t.Parallel()

	policy := pgProspectivePolicy(t, map[string]string{
		"ddl.table.truncate.rows.max_count": "      limit: 100\n",
		"dml.impact.rows.max_count":         "      value: 100\n",
	})

	t.Run("P2-1 unknown source/dest and non-table occupancy on rename and set_schema", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name string
			sql  string
		}{
			{
				name: "rename_unknown_source_unconditional",
				sql:  "DROP SCHEMA app RESTRICT; ALTER TABLE app.old RENAME TO dst; ALTER TABLE app.old ADD COLUMN c INT; CREATE TABLE app.dst (id INT);",
			},
			{
				name: "rename_unknown_source_if_exists",
				sql:  "DROP SCHEMA app RESTRICT; ALTER TABLE IF EXISTS app.old RENAME TO dst; ALTER TABLE app.old ADD COLUMN c INT; CREATE TABLE app.dst (id INT);",
			},
			{
				name: "rename_unknown_dest_unconditional",
				sql:  "DROP SCHEMA app RESTRICT; CREATE TABLE app.old (id INT); ALTER TABLE app.old RENAME TO dst; ALTER TABLE app.old ADD COLUMN c INT; CREATE TABLE app.dst (id INT);",
			},
			{
				name: "rename_unknown_dest_if_exists",
				sql:  "DROP SCHEMA app RESTRICT; CREATE TABLE app.old (id INT); ALTER TABLE IF EXISTS app.old RENAME TO dst; ALTER TABLE app.old ADD COLUMN c INT; CREATE TABLE app.dst (id INT);",
			},
			{
				name: "set_schema_unknown_source_unconditional",
				sql:  "DROP SCHEMA app RESTRICT; ALTER TABLE app.old SET SCHEMA archive; ALTER TABLE app.old ADD COLUMN c INT; CREATE TABLE archive.old (id INT);",
			},
			{
				name: "set_schema_unknown_source_if_exists",
				sql:  "DROP SCHEMA app RESTRICT; ALTER TABLE IF EXISTS app.old SET SCHEMA archive; ALTER TABLE app.old ADD COLUMN c INT; CREATE TABLE archive.old (id INT);",
			},
			{
				name: "set_schema_unknown_dest_unconditional",
				sql:  "CREATE TABLE app.old (id INT); DROP SCHEMA archive RESTRICT; ALTER TABLE app.old SET SCHEMA archive; ALTER TABLE app.old ADD COLUMN c INT; CREATE TABLE archive.old (id INT);",
			},
			{
				name: "set_schema_unknown_dest_if_exists",
				sql:  "CREATE TABLE app.old (id INT); DROP SCHEMA archive RESTRICT; ALTER TABLE IF EXISTS app.old SET SCHEMA archive; ALTER TABLE app.old ADD COLUMN c INT; CREATE TABLE archive.old (id INT);",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				provider := &dmlTableMetadataProvider{snapshots: map[string]*spec.TableSnapshot{
					"app.old":     {Schema: "app", Exists: false, Table: &spec.Table{Schema: "app", Name: "old"}},
					"app.dst":     {Schema: "app", Exists: true, Table: &spec.Table{Schema: "app", Name: "dst"}},
					"archive.old": {Schema: "archive", Exists: true, Table: &spec.Table{Schema: "archive", Name: "old"}},
				}}
				res, err := AuditSQL(context.Background(), Request{
					SQL:              tc.sql,
					Dialect:          spec.DialectPostgreSQL,
					Schema:           "app",
					ConfigPath:       policy,
					MetadataProvider: provider,
				})
				if err != nil {
					t.Fatalf("audit: %v", err)
				}
				n := len(res.Statements)
				if pgHasFinding(res, n-2, "ddl.table.exists.alter.require") || pgHasFinding(res, n-1, "ddl.table.exists.create.forbid") {
					t.Fatalf("unknown move must fail closed without stale findings, got src=%+v dst=%+v", res.Statements[n-2].Findings, res.Statements[n-1].Findings)
				}
			})
		}

		// Sequence occupancy at destination fails closed on rename.
		seqProvider := &dmlTableMetadataProvider{snapshots: map[string]*spec.TableSnapshot{
			"app.src": {Schema: "app", Exists: true, Table: &spec.Table{Schema: "app", Name: "src"}, PGRelation: spec.PGRelationState{Name: "src", Kind: "r"}},
			"app.seq": {Schema: "app", Exists: false, PGRelation: spec.PGRelationState{Name: "seq", Kind: "S"}},
		}}
		seqRes, err := AuditSQL(context.Background(), Request{
			SQL:              "ALTER TABLE app.src RENAME TO seq; ALTER TABLE app.src ADD COLUMN c INT; CREATE TABLE app.seq (id INT);",
			Dialect:          spec.DialectPostgreSQL,
			Schema:           "app",
			ConfigPath:       policy,
			MetadataProvider: seqProvider,
		})
		if err != nil {
			t.Fatalf("seq occupancy audit: %v", err)
		}
		if pgHasFinding(seqRes, 1, "ddl.table.exists.alter.require") || pgHasFinding(seqRes, 2, "ddl.table.exists.create.forbid") {
			t.Fatalf("rename into sequence occupant must fail closed, got stmt1=%+v stmt2=%+v", seqRes.Statements[1].Findings, seqRes.Statements[2].Findings)
		}
	})

	t.Run("P2-2 temp shadowing, search_path uncertainty, and 3-part DML isolation", func(t *testing.T) {
		t.Parallel()
		// 1. CREATE TABLE public.t; CREATE TEMP TABLE t; DROP TABLE t; INSERT INTO public.t -> PASSES!
		res1, err := AuditSQL(context.Background(), Request{
			SQL:        "CREATE TABLE public.t (id INT); CREATE TEMP TABLE t (id INT); DROP TABLE t; INSERT INTO public.t VALUES (1);",
			Dialect:    spec.DialectPostgreSQL,
			Schema:     "public",
			ConfigPath: policy,
		})
		if err != nil {
			t.Fatalf("temp shadowing pass audit: %v", err)
		}
		if res1.Verdict != report.VerdictPass || pgHasFinding(res1, 3, "dml.table.exists.require") {
			t.Fatalf("temp DROP TABLE t must not drop public.t, got verdict=%s findings=%+v", res1.Verdict, res1.Statements[3].Findings)
		}

		// 2. CREATE TEMP TABLE t; INSERT INTO public.t (with absent public.t online) -> public.t still blocks!
		absentPub := &dmlTableMetadataProvider{snapshots: map[string]*spec.TableSnapshot{
			"public.t": {Schema: "public", Exists: false, Table: &spec.Table{Schema: "public", Name: "t"}},
		}}
		res2, err := AuditSQL(context.Background(), Request{
			SQL:              "CREATE TEMP TABLE t (id INT); INSERT INTO public.t VALUES (1);",
			Dialect:          spec.DialectPostgreSQL,
			Schema:           "public",
			ConfigPath:       policy,
			MetadataProvider: absentPub,
		})
		if err != nil {
			t.Fatalf("temp vs absent public.t audit: %v", err)
		}
		if !pgHasFinding(res2, 1, "dml.table.exists.require") {
			t.Fatalf("qualified public.t must still block when absent online after CREATE TEMP TABLE t")
		}

		// 3. SET search_path TO b; DROP TABLE t; INSERT INTO a.t VALUES (1); (with Schema=a) -> zero false blocker!
		presentA := &dmlTableMetadataProvider{snapshots: map[string]*spec.TableSnapshot{
			"a.t": {Schema: "a", Exists: true, Table: &spec.Table{Schema: "a", Name: "t"}},
		}}
		res3, err := AuditSQL(context.Background(), Request{
			SQL:              "SET search_path TO b; DROP TABLE t; INSERT INTO a.t VALUES (1);",
			Dialect:          spec.DialectPostgreSQL,
			Schema:           "a",
			ConfigPath:       policy,
			MetadataProvider: presentA,
		})
		if err != nil && !errors.Is(err, ErrUnsupportedStatement) {
			t.Fatalf("search_path audit: %v", err)
		}
		if pgHasFinding(res3, 2, "dml.table.exists.require") {
			t.Fatalf("unqualified DROP TABLE t after SET search_path must not falsely block a.t, got %+v", res3.Statements[2].Findings)
		}

		// 4. 3-part DML INSERT INTO otherdb.public.t VALUES (1) must NOT consume 2-part public.t prospective projection!
		res4, err := AuditSQL(context.Background(), Request{
			SQL:        "DROP TABLE public.t; INSERT INTO otherdb.public.t VALUES (1);",
			Dialect:    spec.DialectPostgreSQL,
			Schema:     "public",
			ConfigPath: policy,
		})
		if err != nil {
			t.Fatalf("3-part DML audit: %v", err)
		}
		if pgHasFinding(res4, 1, "dml.table.exists.require") {
			t.Fatalf("3-part INSERT INTO otherdb.public.t must not consume 2-part public.t prospective absent projection")
		}
	})

	t.Run("P2-3 proven native refusals on multi-target DROP and default partition CREATE", func(t *testing.T) {
		t.Parallel()
		provider := &dmlTableMetadataProvider{snapshots: map[string]*spec.TableSnapshot{
			"app.missing":  {Schema: "app", Exists: false, Table: &spec.Table{Schema: "app", Name: "missing"}},
			"app.existing": {Schema: "app", Exists: true, Table: &spec.Table{Schema: "app", Name: "existing"}},
		}}
		// Unguarded multi-target DROP TABLE app.missing, app.existing atomically refuses -> app.existing stays intact!
		unguarded, err := AuditSQL(context.Background(), Request{
			SQL:              "DROP TABLE app.missing, app.existing; INSERT INTO app.existing VALUES (1);",
			Dialect:          spec.DialectPostgreSQL,
			Schema:           "app",
			ConfigPath:       policy,
			MetadataProvider: provider,
		})
		if err != nil {
			t.Fatalf("unguarded drop audit: %v", err)
		}
		if pgHasFinding(unguarded, 1, "dml.table.exists.require") {
			t.Fatalf("unguarded DROP TABLE app.missing, app.existing must preserve app.existing pre-state")
		}

		// Guarded DROP TABLE IF EXISTS app.missing, app.existing drops app.existing -> subsequent INSERT blocks!
		guarded, err := AuditSQL(context.Background(), Request{
			SQL:              "DROP TABLE IF EXISTS app.missing, app.existing; INSERT INTO app.existing VALUES (1);",
			Dialect:          spec.DialectPostgreSQL,
			Schema:           "app",
			ConfigPath:       policy,
			MetadataProvider: provider,
		})
		if err != nil {
			t.Fatalf("guarded drop audit: %v", err)
		}
		if !pgHasFinding(guarded, 1, "dml.table.exists.require") {
			t.Fatalf("guarded DROP TABLE IF EXISTS app.missing, app.existing must drop app.existing")
		}

		// Refused default partition (ParentKind == "") preserves absent pre-state.
		defPartProvider := &pgObjectSpyProvider{
			dmlTableMetadataProvider: dmlTableMetadataProvider{snapshots: map[string]*spec.TableSnapshot{
				"app.p_def": {Schema: "app", Exists: false, Table: &spec.Table{Schema: "app", Name: "p_def"}},
			}},
			instance: &spec.InstanceFacts{Version: "PostgreSQL 17.7"},
			resolve: func(req spec.ObjectLookupRequest) (*spec.ObjectSnapshot, error) {
				if req.Type == "pg_create_default_partition" {
					return &spec.ObjectSnapshot{
						PGCreateDefaultPartition: &spec.PGCreateDefaultPartitionState{
							Target:       spec.PGDestructiveTableTarget{Table: spec.Table{Schema: "app", Name: "p_def"}},
							Parent:       spec.PGDestructiveTableTarget{Table: spec.Table{Schema: "app", Name: "p"}},
							SchemaExists: true,
							TargetExists: false,
							ParentKind:   "",
						},
					}, nil
				}
				return nil, nil
			},
		}
		defRes, err := AuditSQL(context.Background(), Request{
			SQL:              "CREATE TABLE app.p_def PARTITION OF app.p DEFAULT; INSERT INTO app.p_def VALUES (1);",
			Dialect:          spec.DialectPostgreSQL,
			Schema:           "app",
			ConfigPath:       policy,
			MetadataProvider: defPartProvider,
		})
		if err != nil {
			t.Fatalf("refused default partition audit: %v", err)
		}
		if !pgHasFinding(defRes, 1, "dml.table.exists.require") {
			t.Fatalf("refused default partition (ParentKind=='') must preserve absent pre-state so INSERT blocks")
		}
	})

	t.Run("P2-4 shared pg_class namespace for views and foreign tables", func(t *testing.T) {
		t.Parallel()
		viewRes, err := AuditSQL(context.Background(), Request{
			SQL:        "DROP TABLE app.t; CREATE VIEW app.t AS SELECT id FROM app.base; INSERT INTO app.t VALUES (1);",
			Dialect:    spec.DialectPostgreSQL,
			Schema:     "app",
			ConfigPath: policy,
		})
		if err != nil {
			t.Fatalf("create view after drop audit: %v", err)
		}
		if pgHasFinding(viewRes, 2, "dml.table.exists.require") {
			t.Fatalf("DROP TABLE app.t; CREATE VIEW app.t; INSERT INTO app.t must emit zero false blockers, got %+v", viewRes.Statements[2].Findings)
		}

		ftRes, err := AuditSQL(context.Background(), Request{
			SQL:        "DROP TABLE app.t; CREATE FOREIGN TABLE app.t (id INT) SERVER srv; INSERT INTO app.t VALUES (1);",
			Dialect:    spec.DialectPostgreSQL,
			Schema:     "app",
			ConfigPath: policy,
		})
		if err != nil {
			t.Fatalf("create foreign table after drop audit: %v", err)
		}
		if pgHasFinding(ftRes, 2, "dml.table.exists.require") {
			t.Fatalf("DROP TABLE app.t; CREATE FOREIGN TABLE app.t; INSERT INTO app.t must emit zero false blockers, got %+v", ftRes.Statements[2].Findings)
		}
	})

	t.Run("P2-5 partitioned root drop and attach/detach partition", func(t *testing.T) {
		t.Parallel()
		// 1. CREATE partitioned root + CREATE default partition + DROP root (no CASCADE) + INSERT default partition -> BLOCKED!
		defDropRes, err := AuditSQL(context.Background(), Request{
			SQL: `
CREATE TABLE app.events (id INT, PRIMARY KEY (id)) PARTITION BY RANGE (id);
CREATE TABLE app.events_default PARTITION OF app.events DEFAULT;
DROP TABLE app.events;
INSERT INTO app.events_default VALUES (1);
`,
			Dialect:    spec.DialectPostgreSQL,
			Schema:     "app",
			ConfigPath: policy,
		})
		if err != nil {
			t.Fatalf("default partition drop root audit: %v", err)
		}
		if !pgHasFinding(defDropRes, 3, "dml.table.exists.require") {
			t.Fatalf("DROP partitioned root must block subsequent INSERT into default partition, got %+v", defDropRes.Statements[3].Findings)
		}

		// 2. ATTACH PARTITION + DROP root -> child blocked!
		attachDropRes, err := AuditSQL(context.Background(), Request{
			SQL: `
CREATE TABLE app.events (id INT, PRIMARY KEY (id)) PARTITION BY RANGE (id);
CREATE TABLE app.events_p1 (id INT);
ALTER TABLE app.events ATTACH PARTITION app.events_p1 FOR VALUES FROM (1) TO (10);
DROP TABLE app.events;
INSERT INTO app.events_p1 VALUES (1);
`,
			Dialect:    spec.DialectPostgreSQL,
			Schema:     "app",
			ConfigPath: policy,
		})
		if err != nil {
			t.Fatalf("attach then drop root audit: %v", err)
		}
		if !pgHasFinding(attachDropRes, 4, "dml.table.exists.require") {
			t.Fatalf("ATTACH PARTITION + DROP root must block subsequent INSERT into child, got %+v", attachDropRes.Statements[4].Findings)
		}

		// 3. DETACH PARTITION + DROP root -> detached child preserved!
		detachDropRes, err := AuditSQL(context.Background(), Request{
			SQL: `
CREATE TABLE app.events (id INT, PRIMARY KEY (id)) PARTITION BY RANGE (id);
CREATE TABLE app.events_p1 (id INT);
ALTER TABLE app.events ATTACH PARTITION app.events_p1 FOR VALUES FROM (1) TO (10);
ALTER TABLE app.events DETACH PARTITION app.events_p1;
DROP TABLE app.events;
INSERT INTO app.events_p1 VALUES (1);
`,
			Dialect:    spec.DialectPostgreSQL,
			Schema:     "app",
			ConfigPath: policy,
		})
		if err != nil {
			t.Fatalf("detach then drop root audit: %v", err)
		}
		if pgHasFinding(detachDropRes, 5, "dml.table.exists.require") {
			t.Fatalf("DETACH PARTITION + DROP root must preserve detached child, got %+v", detachDropRes.Statements[5].Findings)
		}
	})

	t.Run("P2-6 planner spy skipped and ImpactSourceShape preserved on prospective and stale targets", func(t *testing.T) {
		t.Parallel()
		newSpy := func() *pgPlannerSpyProvider {
			return &pgPlannerSpyProvider{
				dmlTableMetadataProvider: dmlTableMetadataProvider{snapshots: map[string]*spec.TableSnapshot{
					"app.t":     {Schema: "app", Exists: true, Table: &spec.Table{Schema: "app", Name: "t"}, Options: map[string]string{"table_rows": "50000"}},
					"app.other": {Schema: "app", Exists: true, Table: &spec.Table{Schema: "app", Name: "other"}},
				}},
				planRows: 50000,
			}
		}

		// Control: untouched UPDATE invokes planner and fires dml.impact.rows.max_count.
		controlSpy := newSpy()
		controlRes, err := AuditSQL(context.Background(), Request{
			SQL:              "UPDATE app.t SET id = 2 WHERE id = 1;",
			Dialect:          spec.DialectPostgreSQL,
			Schema:           "app",
			ConfigPath:       policy,
			MetadataProvider: controlSpy,
		})
		if err != nil {
			t.Fatalf("control audit: %v", err)
		}
		if controlSpy.planCalls != 1 || !pgHasFinding(controlRes, 0, "dml.impact.rows.max_count") {
			t.Fatalf("control expected planCalls=1 and dml.impact.rows.max_count, got calls=%d findings=%+v", controlSpy.planCalls, controlRes.Statements[0].Findings)
		}

		// Case 1: DROP TABLE app.t; CREATE TABLE app.t (...); UPDATE app.t ...
		recreateSpy := newSpy()
		recreateRes, err := AuditSQL(context.Background(), Request{
			SQL:              "DROP TABLE app.t; CREATE TABLE app.t (id INT); UPDATE app.t SET id = 2 WHERE id = 1;",
			Dialect:          spec.DialectPostgreSQL,
			Schema:           "app",
			ConfigPath:       policy,
			MetadataProvider: recreateSpy,
		})
		if err != nil {
			t.Fatalf("recreate audit: %v", err)
		}
		if recreateSpy.planCalls != 0 {
			t.Fatalf("recreated prospective target must never invoke LoadPlanEstimate, got %d calls", recreateSpy.planCalls)
		}
		if recreateRes.Statements[2].Impact == nil || recreateRes.Statements[2].Impact.Source != spec.ImpactSourceShape {
			t.Fatalf("recreated prospective target must preserve ImpactSourceShape, got %+v", recreateRes.Statements[2].Impact)
		}
		if pgHasFinding(recreateRes, 2, "dml.impact.rows.max_count") {
			t.Fatalf("recreated prospective target must not fire false dml.impact.rows.max_count, got %+v", recreateRes.Statements[2].Findings)
		}

		// Case 2: DROP TABLE app.other CASCADE; UPDATE app.t ...
		cascadeSpy := newSpy()
		cascadeRes, err := AuditSQL(context.Background(), Request{
			SQL:              "DROP TABLE app.other CASCADE; UPDATE app.t SET id = 2 WHERE id = 1;",
			Dialect:          spec.DialectPostgreSQL,
			Schema:           "app",
			ConfigPath:       policy,
			MetadataProvider: cascadeSpy,
		})
		if err != nil {
			t.Fatalf("cascade audit: %v", err)
		}
		if cascadeSpy.planCalls != 0 {
			t.Fatalf("stale target after DROP CASCADE must never invoke LoadPlanEstimate, got %d calls", cascadeSpy.planCalls)
		}
		if cascadeRes.Statements[1].Impact == nil || cascadeRes.Statements[1].Impact.Source != spec.ImpactSourceShape {
			t.Fatalf("stale target after DROP CASCADE must preserve ImpactSourceShape, got %+v", cascadeRes.Statements[1].Impact)
		}
		if pgHasFinding(cascadeRes, 1, "dml.impact.rows.max_count") {
			t.Fatalf("stale target after DROP CASCADE must not fire false dml.impact.rows.max_count, got %+v", cascadeRes.Statements[1].Findings)
		}
	})

	t.Run("P3-2 multi-schema DROP SCHEMA RESTRICT invalidates all listed schemas", func(t *testing.T) {
		t.Parallel()
		res, err := AuditSQL(context.Background(), Request{
			SQL: `
DROP TABLE app.t;
DROP TABLE archive.t;
DROP TABLE public.t;
DROP SCHEMA app, archive RESTRICT;
ALTER TABLE app.t ADD COLUMN a INT;
ALTER TABLE archive.t ADD COLUMN b INT;
ALTER TABLE public.t ADD COLUMN c INT;
`,
			Dialect:    spec.DialectPostgreSQL,
			Schema:     "public",
			ConfigPath: policy,
		})
		if err != nil {
			t.Fatalf("multi-schema drop audit: %v", err)
		}
		if pgHasFinding(res, 4, "ddl.table.exists.alter.require") || pgHasFinding(res, 5, "ddl.table.exists.alter.require") {
			t.Fatalf("DROP SCHEMA app, archive RESTRICT must invalidate both app and archive")
		}
		if !pgHasFinding(res, 6, "ddl.table.exists.alter.require") {
			t.Fatalf("DROP SCHEMA app, archive RESTRICT must preserve public.t absent blocker")
		}
	})

	t.Run("P3-4 multi-target TRUNCATE with previously dropped target in first and second positions", func(t *testing.T) {
		t.Parallel()
		newTruncProvider := func(rowsA, rowsB string) *pgObjectSpyProvider {
			return &pgObjectSpyProvider{
				dmlTableMetadataProvider: dmlTableMetadataProvider{snapshots: map[string]*spec.TableSnapshot{
					"app.a": {Schema: "app", Exists: true, Table: &spec.Table{Schema: "app", Name: "a"}, PGRelation: spec.PGRelationState{Name: "a", Kind: "r"}, Options: map[string]string{"table_rows": rowsA}},
					"app.b": {Schema: "app", Exists: true, Table: &spec.Table{Schema: "app", Name: "b"}, PGRelation: spec.PGRelationState{Name: "b", Kind: "r"}, Options: map[string]string{"table_rows": rowsB}},
				}},
				instance: &spec.InstanceFacts{Version: "PostgreSQL 17.7"},
			}
		}

		// Positive control: standalone multi-target TRUNCATE with 5000 rows on the 2nd target DOES fire the row-limit warning.
		positiveCtrl, err := AuditSQL(context.Background(), Request{
			SQL:              "TRUNCATE TABLE app.a, app.b;",
			Dialect:          spec.DialectPostgreSQL,
			Schema:           "app",
			ConfigPath:       policy,
			MetadataProvider: newTruncProvider("10", "5000"),
		})
		if err != nil {
			t.Fatalf("positive-control multi-target truncate audit: %v", err)
		}
		if !pgHasFinding(positiveCtrl, 0, "ddl.table.truncate.rows.max_count") {
			t.Fatalf("positive control: standalone multi-target TRUNCATE with 5000 rows on 2nd target must emit ddl.table.truncate.rows.max_count, got %+v", positiveCtrl.Statements[0].Findings)
		}

		// Dropped target in FIRST position (app.a had 5000 rows, app.b has 10 rows): zero stale truncate warning!
		firstDropped, err := AuditSQL(context.Background(), Request{
			SQL:              "DROP TABLE app.a; TRUNCATE TABLE app.a, app.b;",
			Dialect:          spec.DialectPostgreSQL,
			Schema:           "app",
			ConfigPath:       policy,
			MetadataProvider: newTruncProvider("5000", "10"),
		})
		if err != nil {
			t.Fatalf("first-position drop truncate audit: %v", err)
		}
		if pgHasFinding(firstDropped, 1, "ddl.table.truncate.rows.max_count") {
			t.Fatalf("dropped target in 1st TRUNCATE position must clear stale table_rows, got %+v", firstDropped.Statements[1].Findings)
		}

		// Dropped target in SECOND position (app.a has 10 rows, app.b had 5000 rows): zero stale truncate warning!
		secondDropped, err := AuditSQL(context.Background(), Request{
			SQL:              "DROP TABLE app.b; TRUNCATE TABLE app.a, app.b;",
			Dialect:          spec.DialectPostgreSQL,
			Schema:           "app",
			ConfigPath:       policy,
			MetadataProvider: newTruncProvider("10", "5000"),
		})
		if err != nil {
			t.Fatalf("second-position drop truncate audit: %v", err)
		}
		if pgHasFinding(secondDropped, 1, "ddl.table.truncate.rows.max_count") {
			t.Fatalf("dropped target in 2nd TRUNCATE position must not emit stale table_rows warning, got %+v", secondDropped.Statements[1].Findings)
		}
	})

	t.Run("re-review P2-1 bound PGTableNamespace refusal keeps source intact", func(t *testing.T) {
		t.Parallel()
		provider := &pgObjectSpyProvider{
			dmlTableMetadataProvider: dmlTableMetadataProvider{snapshots: map[string]*spec.TableSnapshot{
				"app.src": {
					Schema:     "app",
					Exists:     true,
					Table:      &spec.Table{Schema: "app", Name: "src"},
					PGRelation: spec.PGRelationState{Name: "src", Kind: "r", Heap: true},
					PGColumns:  &spec.PGColumnCatalog{Ordinary: true},
				},
			}},
			instance: &spec.InstanceFacts{Version: "PostgreSQL 17.7"},
			resolve: func(req spec.ObjectLookupRequest) (*spec.ObjectSnapshot, error) {
				if req.Type != "table_namespace" {
					return nil, nil
				}
				switch req.Name {
				case "dst":
					return &spec.ObjectSnapshot{
						PGTableNamespace: &spec.PGTableNamespace{
							Schema: "app", Table: "src", Action: "rename_table", Destination: "dst",
							SchemaExists: true, RelationConflict: true,
						},
					}, nil
				case "missing_schema":
					return &spec.ObjectSnapshot{
						PGTableNamespace: &spec.PGTableNamespace{
							Schema: "app", Table: "src", Action: "set_schema", Destination: "missing_schema",
							SchemaExists: false,
						},
					}, nil
				}
				return nil, nil
			},
		}
		renameRes, err := AuditSQL(context.Background(), Request{
			SQL:              "ALTER TABLE app.src RENAME TO dst; INSERT INTO app.src VALUES (1);",
			Dialect:          spec.DialectPostgreSQL,
			Schema:           "app",
			ConfigPath:       policy,
			MetadataProvider: provider,
		})
		if err != nil {
			t.Fatalf("namespace-conflict rename audit: %v", err)
		}
		if pgHasFinding(renameRes, 1, "dml.table.exists.require") {
			t.Fatalf("refused RENAME TO existing sequence must not mark app.src absent, got %+v", renameRes.Statements[1].Findings)
		}

		moveRes, err := AuditSQL(context.Background(), Request{
			SQL:              "ALTER TABLE app.src SET SCHEMA missing_schema; INSERT INTO app.src VALUES (1);",
			Dialect:          spec.DialectPostgreSQL,
			Schema:           "app",
			ConfigPath:       policy,
			MetadataProvider: provider,
		})
		if err != nil {
			t.Fatalf("missing-schema set_schema audit: %v", err)
		}
		if pgHasFinding(moveRes, 1, "dml.table.exists.require") {
			t.Fatalf("refused SET SCHEMA missing_schema must not mark app.src absent, got %+v", moveRes.Statements[1].Findings)
		}
	})

	t.Run("re-review P2-2 explicit pg_temp DML clears misleading live miss", func(t *testing.T) {
		t.Parallel()
		provider := &dmlTableMetadataProvider{snapshots: map[string]*spec.TableSnapshot{
			"pg_temp.t": {Schema: "pg_temp", Exists: false, Table: &spec.Table{Schema: "pg_temp", Name: "t"}},
		}}
		res, err := AuditSQL(context.Background(), Request{
			SQL:              "CREATE TEMP TABLE t (id INT); INSERT INTO pg_temp.t VALUES (1);",
			Dialect:          spec.DialectPostgreSQL,
			Schema:           "public",
			ConfigPath:       policy,
			MetadataProvider: provider,
		})
		if err != nil {
			t.Fatalf("pg_temp DML audit: %v", err)
		}
		if pgHasFinding(res, 1, "dml.table.exists.require") {
			t.Fatalf("explicit pg_temp DML must not emit false missing-table blocker from literal pg_temp lookup, got %+v", res.Statements[1].Findings)
		}
	})

	t.Run("re-review P2-3 DROP TABLE IF EXISTS with view fails closed without dropping keep", func(t *testing.T) {
		t.Parallel()
		res, err := AuditSQL(context.Background(), Request{
			SQL: `
CREATE TABLE app.base (id INT);
CREATE VIEW app.v AS SELECT id FROM app.base;
CREATE TABLE app.keep (id INT);
DROP TABLE IF EXISTS app.v, app.keep;
INSERT INTO app.keep VALUES (1);
`,
			Dialect:    spec.DialectPostgreSQL,
			Schema:     "app",
			ConfigPath: policy,
		})
		if err != nil {
			t.Fatalf("guarded drop with view audit: %v", err)
		}
		if pgHasFinding(res, 4, "dml.table.exists.require") {
			t.Fatalf("DROP TABLE IF EXISTS app.v, app.keep must fail closed on ambiguous view target instead of marking app.keep absent, got %+v", res.Statements[4].Findings)
		}
	})

	t.Run("re-review P2-4 default partition of ordinary batch parent is refused", func(t *testing.T) {
		t.Parallel()
		provider := &dmlTableMetadataProvider{snapshots: map[string]*spec.TableSnapshot{
			"app.p": {Schema: "app", Exists: false, Table: &spec.Table{Schema: "app", Name: "p"}},
			"app.c": {Schema: "app", Exists: false, Table: &spec.Table{Schema: "app", Name: "c"}},
		}}
		res, err := AuditSQL(context.Background(), Request{
			SQL: `
CREATE TABLE app.p (id INT);
CREATE TABLE app.c PARTITION OF app.p DEFAULT;
INSERT INTO app.c VALUES (1);
`,
			Dialect:          spec.DialectPostgreSQL,
			Schema:           "app",
			ConfigPath:       policy,
			MetadataProvider: provider,
		})
		if err != nil {
			t.Fatalf("default partition ordinary parent audit: %v", err)
		}
		if !pgHasFinding(res, 2, "dml.table.exists.require") {
			t.Fatalf("refused default partition on ordinary parent app.p must not mark app.c present, got %+v", res.Statements[2].Findings)
		}
	})

	t.Run("re-review P2-5 multi-target DROP FOREIGN TABLE invalidates later target and skips planner", func(t *testing.T) {
		t.Parallel()
		spy := &pgPlannerSpyProvider{
			dmlTableMetadataProvider: dmlTableMetadataProvider{snapshots: map[string]*spec.TableSnapshot{
				"app.a": {Schema: "app", Exists: true, Table: &spec.Table{Schema: "app", Name: "a"}, Options: map[string]string{"table_rows": "50000"}},
				"app.b": {Schema: "app", Exists: true, Table: &spec.Table{Schema: "app", Name: "b"}, Options: map[string]string{"table_rows": "50000"}},
			}},
			planRows: 50000,
		}
		res, err := AuditSQL(context.Background(), Request{
			SQL:              "DROP FOREIGN TABLE app.a, app.b; UPDATE app.b SET x = 1 WHERE status = 'old';",
			Dialect:          spec.DialectPostgreSQL,
			Schema:           "app",
			ConfigPath:       policy,
			MetadataProvider: spy,
		})
		if err != nil {
			t.Fatalf("multi-target drop foreign table audit: %v", err)
		}
		if spy.planCalls != 0 {
			t.Fatalf("second DROP FOREIGN TABLE target app.b must skip live planner, got %d calls", spy.planCalls)
		}
		if pgHasFinding(res, 1, "dml.impact.rows.max_count") {
			t.Fatalf("second DROP FOREIGN TABLE target app.b must not fire stale impact finding, got %+v", res.Statements[1].Findings)
		}
	})

	t.Run("re-review P2-6 CREATE IF NOT EXISTS on partitioned root and attaching pre-existing partitioned child", func(t *testing.T) {
		t.Parallel()
		// Case A: pre-existing partitioned root + CREATE TABLE IF NOT EXISTS must remain partitioned root on DROP.
		providerA := &dmlTableMetadataProvider{snapshots: map[string]*spec.TableSnapshot{
			"app.p":     {Schema: "app", Exists: true, Table: &spec.Table{Schema: "app", Name: "p"}, PGRelation: spec.PGRelationState{Name: "p", Kind: "p", PersistentPartitionRoot: true}},
			"app.child": {Schema: "app", Exists: true, Table: &spec.Table{Schema: "app", Name: "child"}, PGRelation: spec.PGRelationState{Name: "child", Kind: "r", AttachedPartition: true}, Options: map[string]string{"table_rows": "5000"}},
		}}
		resA, err := AuditSQL(context.Background(), Request{
			SQL: `
CREATE TABLE IF NOT EXISTS app.p (id INT);
DROP TABLE app.p;
TRUNCATE TABLE app.child;
`,
			Dialect:          spec.DialectPostgreSQL,
			Schema:           "app",
			ConfigPath:       policy,
			MetadataProvider: providerA,
		})
		if err != nil {
			t.Fatalf("if-not-exists partitioned root drop audit: %v", err)
		}
		if pgHasFinding(resA, 2, "ddl.table.truncate.rows.max_count") {
			t.Fatalf("CREATE IF NOT EXISTS on partitioned root must not downgrade root to ordinary and leave child table_rows stale, got %+v", resA.Statements[2].Findings)
		}

		// Case B: attaching pre-existing partitioned child to batch-created root invalidates grandchildren on DROP root.
		providerB := &dmlTableMetadataProvider{snapshots: map[string]*spec.TableSnapshot{
			"app.root":       {Schema: "app", Exists: false, Table: &spec.Table{Schema: "app", Name: "root"}},
			"app.sub":        {Schema: "app", Exists: true, Table: &spec.Table{Schema: "app", Name: "sub"}, PGRelation: spec.PGRelationState{Name: "sub", Kind: "p", PersistentPartitionRoot: true}},
			"app.grandchild": {Schema: "app", Exists: true, Table: &spec.Table{Schema: "app", Name: "grandchild"}, PGRelation: spec.PGRelationState{Name: "grandchild", Kind: "r", AttachedPartition: true}, Options: map[string]string{"table_rows": "5000"}},
		}}
		resB, err := AuditSQL(context.Background(), Request{
			SQL: `
CREATE TABLE app.root (id INT, PRIMARY KEY (id)) PARTITION BY RANGE (id);
ALTER TABLE app.root ATTACH PARTITION app.sub FOR VALUES FROM (1) TO (100);
DROP TABLE app.root;
TRUNCATE TABLE app.grandchild;
`,
			Dialect:          spec.DialectPostgreSQL,
			Schema:           "app",
			ConfigPath:       policy,
			MetadataProvider: providerB,
		})
		if err != nil {
			t.Fatalf("attach pre-existing partitioned child drop audit: %v", err)
		}
		if pgHasFinding(resB, 3, "ddl.table.truncate.rows.max_count") {
			t.Fatalf("dropping batch root with attached pre-existing partitioned child must invalidate grandchild table_rows, got %+v", resB.Statements[3].Findings)
		}
	})

	t.Run("re-review P2-7 TRUNCATE marks target stale for subsequent DML planner and impact", func(t *testing.T) {
		t.Parallel()
		spy := &pgPlannerSpyProvider{
			dmlTableMetadataProvider: dmlTableMetadataProvider{snapshots: map[string]*spec.TableSnapshot{
				"app.t": {Schema: "app", Exists: true, Table: &spec.Table{Schema: "app", Name: "t"}, PGRelation: spec.PGRelationState{Name: "t", Kind: "r"}, Options: map[string]string{"table_rows": "50000"}},
			}},
			planRows: 50000,
		}
		res, err := AuditSQL(context.Background(), Request{
			SQL:              "TRUNCATE TABLE app.t; DELETE FROM app.t WHERE status = 'old';",
			Dialect:          spec.DialectPostgreSQL,
			Schema:           "app",
			ConfigPath:       policy,
			MetadataProvider: spy,
		})
		if err != nil {
			t.Fatalf("truncate then delete audit: %v", err)
		}
		if spy.planCalls != 0 {
			t.Fatalf("DELETE after TRUNCATE must skip live EXPLAIN planner, got %d calls", spy.planCalls)
		}
		if res.Statements[1].Impact == nil || res.Statements[1].Impact.Source != spec.ImpactSourceShape {
			t.Fatalf("DELETE after TRUNCATE must preserve ImpactSourceShape, got %+v", res.Statements[1].Impact)
		}
		if pgHasFinding(res, 1, "dml.impact.rows.max_count") {
			t.Fatalf("DELETE after TRUNCATE must not fire stale pre-TRUNCATE dml.impact.rows.max_count, got %+v", res.Statements[1].Findings)
		}

		// Multi-target TRUNCATE with an FDW foreign table alongside an ordinary table must still mark the ordinary table stale.
		fdwSpy := &pgPlannerSpyProvider{
			dmlTableMetadataProvider: dmlTableMetadataProvider{snapshots: map[string]*spec.TableSnapshot{
				"app.ft": {Schema: "app", Exists: false, Table: &spec.Table{Schema: "app", Name: "ft"}, PGRelation: spec.PGRelationState{Name: "ft", Kind: "f"}},
				"app.t":  {Schema: "app", Exists: true, Table: &spec.Table{Schema: "app", Name: "t"}, PGRelation: spec.PGRelationState{Name: "t", Kind: "r"}, Options: map[string]string{"table_rows": "50000"}},
			}},
			planRows: 50000,
		}
		fdwRes, err := AuditSQL(context.Background(), Request{
			SQL:              "TRUNCATE TABLE app.ft, app.t; DELETE FROM app.t WHERE status = 'old';",
			Dialect:          spec.DialectPostgreSQL,
			Schema:           "app",
			ConfigPath:       policy,
			MetadataProvider: fdwSpy,
		})
		if err != nil {
			t.Fatalf("fdw multi-target truncate audit: %v", err)
		}
		if fdwSpy.planCalls != 0 || pgHasFinding(fdwRes, 1, "dml.impact.rows.max_count") {
			t.Fatalf("FDW foreign table in TRUNCATE target list must not abort stale invalidation for app.t: calls=%d findings=%+v", fdwSpy.planCalls, fdwRes.Statements[1].Findings)
		}

		// Non-ONLY TRUNCATE of an ordinary parent can also empty INHERITS children, so child DELETE skips live EXPLAIN.
		inheritSpy := &pgPlannerSpyProvider{
			dmlTableMetadataProvider: dmlTableMetadataProvider{snapshots: map[string]*spec.TableSnapshot{
				"app.parent": {Schema: "app", Exists: true, Table: &spec.Table{Schema: "app", Name: "parent"}, PGRelation: spec.PGRelationState{Name: "parent", Kind: "r"}, Options: map[string]string{"table_rows": "10"}},
				"app.child":  {Schema: "app", Exists: true, Table: &spec.Table{Schema: "app", Name: "child"}, PGRelation: spec.PGRelationState{Name: "child", Kind: "r"}, Options: map[string]string{"table_rows": "50000"}},
			}},
			planRows: 50000,
		}
		inheritRes, err := AuditSQL(context.Background(), Request{
			SQL:              "TRUNCATE TABLE app.parent; DELETE FROM app.child WHERE status = 'old';",
			Dialect:          spec.DialectPostgreSQL,
			Schema:           "app",
			ConfigPath:       policy,
			MetadataProvider: inheritSpy,
		})
		if err != nil {
			t.Fatalf("inherit parent truncate audit: %v", err)
		}
		if inheritSpy.planCalls != 0 || pgHasFinding(inheritRes, 1, "dml.impact.rows.max_count") {
			t.Fatalf("non-ONLY TRUNCATE of ordinary parent must skip live EXPLAIN on potential INHERITS child: calls=%d findings=%+v", inheritSpy.planCalls, inheritRes.Statements[1].Findings)
		}
	})

	t.Run("re-review P2-1 bound PGTableNamespace refusal for missing pg_temp_N schema preserves source", func(t *testing.T) {
		t.Parallel()
		provider := &pgObjectSpyProvider{
			dmlTableMetadataProvider: dmlTableMetadataProvider{snapshots: map[string]*spec.TableSnapshot{
				"app.src": {
					Schema:     "app",
					Exists:     true,
					Table:      &spec.Table{Schema: "app", Name: "src"},
					PGRelation: spec.PGRelationState{Name: "src", Kind: "r", Heap: true},
					PGColumns:  &spec.PGColumnCatalog{Ordinary: true},
				},
			}},
			instance: &spec.InstanceFacts{Version: "PostgreSQL 17.7"},
			resolve: func(req spec.ObjectLookupRequest) (*spec.ObjectSnapshot, error) {
				if req.Type == "table_namespace" && req.Name == "pg_temp_9" {
					return &spec.ObjectSnapshot{
						PGTableNamespace: &spec.PGTableNamespace{
							Schema: "app", Table: "src", Action: "set_schema", Destination: "pg_temp_9",
							SchemaExists: false,
						},
					}, nil
				}
				return nil, nil
			},
		}
		res, err := AuditSQL(context.Background(), Request{
			SQL:              "ALTER TABLE app.src SET SCHEMA pg_temp_9; CREATE TABLE app.src (id INT);",
			Dialect:          spec.DialectPostgreSQL,
			Schema:           "app",
			ConfigPath:       policy,
			MetadataProvider: provider,
		})
		if err != nil {
			t.Fatalf("missing pg_temp_9 set_schema audit: %v", err)
		}
		if !pgHasFinding(res, 1, "ddl.table.exists.create.forbid") {
			t.Fatalf("refused SET SCHEMA pg_temp_9 must preserve app.src so duplicate CREATE still blocks, got %+v", res.Statements[1].Findings)
		}
	})

	t.Run("v1.0.0 transaction and session SET control preserve or contaminate prospectively", func(t *testing.T) {
		t.Parallel()
		// 1. BEGIN + SET lock_timeout + COMMIT preserve prospective table/column state without unsupported findings.
		res1, err := AuditSQL(context.Background(), Request{
			SQL:        "BEGIN; SET lock_timeout = '2s'; CREATE TABLE app.t (id INT); SET statement_timeout = '5s'; ALTER TABLE app.t ADD COLUMN c TEXT; INSERT INTO app.t VALUES (1, 'ok'); COMMIT;",
			Dialect:    spec.DialectPostgreSQL,
			Schema:     "app",
			ConfigPath: policy,
		})
		if err != nil {
			t.Fatalf("transaction-wrapped PG migration failed: %v", err)
		}
		if res1.Coverage.Status != report.CoverageComplete || len(res1.Unsupported) != 0 {
			t.Fatalf("expected complete coverage with zero unsupported, got coverage=%s unsupported=%+v", res1.Coverage.Status, res1.Unsupported)
		}
		if pgHasFinding(res1, 4, "ddl.alter.add_column.exists.forbid") || pgHasFinding(res1, 5, "dml.table.exists.require") {
			t.Fatalf("unexpected finding across BEGIN/SET/COMMIT: %+v", res1.Statements)
		}

		// 2. ROLLBACK fails closed: a post-ROLLBACK CREATE TABLE must not be falsely rejected as duplicate.
		res2, err := AuditSQL(context.Background(), Request{
			SQL:        "BEGIN; CREATE TABLE app.t (id INT); ROLLBACK; CREATE TABLE app.t (id INT);",
			Dialect:    spec.DialectPostgreSQL,
			Schema:     "app",
			ConfigPath: policy,
		})
		if err != nil {
			t.Fatalf("rollback PG audit failed: %v", err)
		}
		if pgHasFinding(res2, 3, "ddl.table.exists.create.forbid") {
			t.Fatalf("ROLLBACK must invalidate prospective presence so re-create does not falsely block, got %+v", res2.Statements[3].Findings)
		}
	})
}
