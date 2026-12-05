//go:build postgresql

package postgresql

import (
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func TestExtractCreateStmtProspectiveAttributes(t *testing.T) {
	t.Parallel()

	extract := func(sql string) spec.Statement {
		t.Helper()
		stmt := extractPostgreSQLStatement(t, sql)
		if stmt.DDL == nil {
			t.Fatalf("extract %q: expected non-nil DDL, got %+v", sql, stmt)
		}
		return stmt
	}

	plain := extract("CREATE TABLE t (id INT)")
	if plain.DDL.PGTableTemporary || plain.DDL.PGTableCatalogQualified || plain.DDL.Options != nil {
		t.Fatalf("plain CREATE TABLE must keep nil Options and false flags, got temp=%v cat=%v opts=%v",
			plain.DDL.PGTableTemporary, plain.DDL.PGTableCatalogQualified, plain.DDL.Options)
	}

	temp := extract("CREATE TEMP TABLE t (id INT)")
	if !temp.DDL.PGTableTemporary || temp.DDL.PGTableCatalogQualified || temp.DDL.Options != nil {
		t.Fatalf("CREATE TEMP TABLE expected temp=true cat=false opts=nil, got temp=%v cat=%v opts=%v",
			temp.DDL.PGTableTemporary, temp.DDL.PGTableCatalogQualified, temp.DDL.Options)
	}

	ine := extract("CREATE TABLE IF NOT EXISTS t (id INT)")
	if ine.DDL.PGTableTemporary || ine.DDL.PGTableCatalogQualified || ine.DDL.Options["if_not_exists"] != "true" {
		t.Fatalf("CREATE TABLE IF NOT EXISTS expected if_not_exists=true, got %+v", ine.DDL)
	}

	cat := extract("CREATE TABLE mydb.public.t (id INT)")
	if !cat.DDL.PGTableCatalogQualified || cat.DDL.PGTableTemporary || cat.DDL.Options != nil {
		t.Fatalf("catalog-qualified CREATE TABLE expected cat=true, got temp=%v cat=%v opts=%v",
			cat.DDL.PGTableTemporary, cat.DDL.PGTableCatalogQualified, cat.DDL.Options)
	}

	likeNoINE := extract("CREATE TABLE t (LIKE s)")
	if likeNoINE.DDL.Options["if_not_exists"] != "false" {
		t.Fatalf("CREATE TABLE LIKE without IF NOT EXISTS must preserve if_not_exists=false, got %v", likeNoINE.DDL.Options)
	}

	likeINE := extract("CREATE TABLE IF NOT EXISTS t (LIKE s)")
	if likeINE.DDL.Options["if_not_exists"] != "true" {
		t.Fatalf("CREATE TABLE IF NOT EXISTS LIKE must set if_not_exists=true, got %v", likeINE.DDL.Options)
	}

	partINE := extract("CREATE TABLE IF NOT EXISTS app.p (id INT, PRIMARY KEY (id)) PARTITION BY RANGE (id)")
	if partINE.DDL.Operation != spec.DDLOperationCreatePartitionedTable || partINE.DDL.Options["if_not_exists"] != "true" || partINE.DDL.PGTableCatalogQualified {
		t.Fatalf("partitioned CREATE TABLE IF NOT EXISTS unexpected DDL: %+v", partINE.DDL)
	}

	defPartINE := extract("CREATE TABLE IF NOT EXISTS app.p_def PARTITION OF app.p DEFAULT")
	if defPartINE.DDL.Operation != spec.DDLOperationCreateDefaultPartition || defPartINE.DDL.Options["if_not_exists"] != "true" || defPartINE.DDL.PGTableCatalogQualified {
		t.Fatalf("default partition CREATE TABLE IF NOT EXISTS unexpected DDL: %+v", defPartINE.DDL)
	}

	// Unsupported temporary and catalog-qualified partition forms stay on the explicit
	// partitioning unsupported boundary.
	for _, unsupportedSQL := range []string{
		"CREATE TEMP TABLE p (id INT, PRIMARY KEY (id)) PARTITION BY RANGE (id)",
		"CREATE TEMP TABLE app.p (id INT, PRIMARY KEY (id)) PARTITION BY RANGE (id)",
		"CREATE TABLE mydb.app.p (id INT, PRIMARY KEY (id)) PARTITION BY RANGE (id)",
		"CREATE TEMP TABLE p_def PARTITION OF app.p DEFAULT",
		"CREATE TEMP TABLE app.p_def PARTITION OF app.p DEFAULT",
		"CREATE TABLE mydb.app.p_def PARTITION OF app.p DEFAULT",
		"CREATE TABLE app.p_def PARTITION OF mydb.app.p DEFAULT",
	} {
		stmt := extractPostgreSQLStatement(t, unsupportedSQL)
		if stmt.Unsupported == nil || stmt.Unsupported.Feature != "partitioning" || stmt.DDL != nil {
			t.Fatalf("partition boundary %q: expected Unsupported(partitioning) with nil DDL, got %+v", unsupportedSQL, stmt)
		}
	}
}

func TestExtractPGProspectivePrivateDMLAlterAndDropFacts(t *testing.T) {
	t.Parallel()

	// 3-part catalog-qualified DML sets private PGTargetCatalogQualified while 2-part keeps it false.
	for _, tc := range []struct {
		sql     string
		wantCat bool
	}{
		{"INSERT INTO public.t VALUES (1)", false},
		{"INSERT INTO otherdb.public.t VALUES (1)", true},
		{"UPDATE public.t SET x = 1 WHERE id = 1", false},
		{"UPDATE otherdb.public.t SET x = 1 WHERE id = 1", true},
		{"DELETE FROM public.t WHERE id = 1", false},
		{"DELETE FROM otherdb.public.t WHERE id = 1", true},
	} {
		stmt := extractPostgreSQLStatement(t, tc.sql)
		if stmt.DML == nil {
			t.Fatalf("extract %q: expected non-nil DML", tc.sql)
		}
		if stmt.DML.PGTargetCatalogQualified != tc.wantCat {
			t.Fatalf("extract %q: PGTargetCatalogQualified = %v, want %v", tc.sql, stmt.DML.PGTargetCatalogQualified, tc.wantCat)
		}
	}

	// ATTACH/DETACH PARTITION populate private PGPartitionTarget with schema and catalog qualification.
	attach := extractPostgreSQLStatement(t, "ALTER TABLE app.p ATTACH PARTITION archive.p1 FOR VALUES FROM (1) TO (10)")
	if attach.DDL == nil || len(attach.DDL.Alter) != 1 || attach.DDL.Alter[0].PGPartitionTarget == nil {
		t.Fatalf("expected PGPartitionTarget on ATTACH PARTITION, got %+v", attach.DDL)
	}
	if got := *attach.DDL.Alter[0].PGPartitionTarget; got != (spec.PGDestructiveTableTarget{Table: spec.Table{Schema: "archive", Name: "p1"}}) {
		t.Fatalf("attach PGPartitionTarget = %+v", got)
	}

	detachCat := extractPostgreSQLStatement(t, "ALTER TABLE app.p DETACH PARTITION mydb.archive.p1")
	if detachCat.DDL == nil || len(detachCat.DDL.Alter) != 1 || detachCat.DDL.Alter[0].PGPartitionTarget == nil {
		t.Fatalf("expected PGPartitionTarget on DETACH PARTITION, got %+v", detachCat.DDL)
	}
	if got := *detachCat.DDL.Alter[0].PGPartitionTarget; got != (spec.PGDestructiveTableTarget{Table: spec.Table{Schema: "archive", Name: "p1"}, CatalogQualified: true}) {
		t.Fatalf("detach PGPartitionTarget = %+v", got)
	}

	// Multi-schema DROP SCHEMA retains every target in private PGDropSchemas while keeping ObjectName as first.
	dropSchemas := extractPostgreSQLStatement(t, "DROP SCHEMA app, archive RESTRICT")
	if dropSchemas.DDL == nil || dropSchemas.DDL.ObjectName != "app" {
		t.Fatalf("DROP SCHEMA ObjectName unexpected: %+v", dropSchemas.DDL)
	}
	if len(dropSchemas.DDL.PGDropSchemas) != 2 || dropSchemas.DDL.PGDropSchemas[0] != "app" || dropSchemas.DDL.PGDropSchemas[1] != "archive" {
		t.Fatalf("DROP SCHEMA PGDropSchemas = %v, want [app archive]", dropSchemas.DDL.PGDropSchemas)
	}

	// DROP INDEX CASCADE sets private PGDropCascade without changing public Options.
	dropIdxCascade := extractPostgreSQLStatement(t, "DROP INDEX app.idx_t CASCADE")
	if dropIdxCascade.DDL == nil || !dropIdxCascade.DDL.PGDropCascade || dropIdxCascade.DDL.Options != nil {
		t.Fatalf("DROP INDEX CASCADE unexpected DDL: %+v", dropIdxCascade.DDL)
	}

	// Multi-target DROP FOREIGN TABLE / INDEX / SEQUENCE / MATERIALIZED VIEW retain all targets in private PGDropRelations.
	for _, tc := range []struct {
		sql    string
		wantOp spec.DDLOperation
	}{
		{"DROP FOREIGN TABLE app.a, archive.b", spec.DDLOperationDropForeignTable},
		{"DROP INDEX app.a, archive.b", spec.DDLOperationDropIndex},
		{"DROP SEQUENCE app.a, archive.b", spec.DDLOperationDropSequence},
		{"DROP MATERIALIZED VIEW app.a, archive.b", spec.DDLOperationDropMaterializedView},
	} {
		stmt := extractPostgreSQLStatement(t, tc.sql)
		if stmt.DDL == nil || stmt.DDL.Operation != tc.wantOp {
			t.Fatalf("extract %q: unexpected DDL %+v", tc.sql, stmt.DDL)
		}
		if len(stmt.DDL.PGDropRelations) != 2 ||
			stmt.DDL.PGDropRelations[0] != (spec.PGDestructiveTableTarget{Table: spec.Table{Schema: "app", Name: "a"}}) ||
			stmt.DDL.PGDropRelations[1] != (spec.PGDestructiveTableTarget{Table: spec.Table{Schema: "archive", Name: "b"}}) {
			t.Fatalf("extract %q: PGDropRelations = %+v", tc.sql, stmt.DDL.PGDropRelations)
		}
	}

	// Exact pg_toast_temp schema on default-partition target or parent is rejected consistently with range root.
	for _, sql := range []string{
		"CREATE TABLE pg_toast_temp.p_def PARTITION OF app.parent DEFAULT",
		"CREATE TABLE app.p_def PARTITION OF pg_toast_temp.parent DEFAULT",
	} {
		stmt := extractPostgreSQLStatement(t, sql)
		if stmt.Unsupported == nil {
			t.Fatalf("extract %q: expected unsupported boundary for pg_toast_temp default partition, got DDL=%+v", sql, stmt.DDL)
		}
	}
}
