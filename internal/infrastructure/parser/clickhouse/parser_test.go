package clickhouseparser

import (
	"context"
	"strings"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func parseAndExtractOne(t *testing.T, sql string) spec.Statement {
	t.Helper()
	res, err := New().Parse(context.Background(), sql)
	if err != nil {
		t.Fatalf("Parse(%q) unexpected error: %v", sql, err)
	}
	if len(res.Statements) != 1 {
		t.Fatalf("Parse(%q) returned %d statements, want 1", sql, len(res.Statements))
	}
	stmt, err := res.Statements[0].Extractor.Extract(spec.DialectClickHouse, res.Statements[0].RawSQL)
	if err != nil {
		t.Fatalf("Extract(%q) unexpected error: %v", sql, err)
	}
	return stmt
}

func TestParseCreateTableMergeTree(t *testing.T) {
	sql := `CREATE TABLE analytics.events ON CLUSTER prod_cluster (
		event_id UInt64 CODEC(Delta, ZSTD(3)) COMMENT 'event id',
		tenant LowCardinality(String) COMMENT 'tenant',
		bad_wrap Nullable(LowCardinality(String)),
		created_at DateTime COMMENT 'created time',
		payload Nullable(String) CODEC(NONE)
	) ENGINE = ReplicatedMergeTree('/clickhouse/tables/{shard}/events', '{replica}')
	PARTITION BY toYYYYMM(created_at)
	PRIMARY KEY (tenant, created_at)
	ORDER BY (tenant, created_at, event_id)
	TTL created_at + INTERVAL 30 DAY
	SETTINGS index_granularity = 8192
	COMMENT 'events table'`

	stmt := parseAndExtractOne(t, sql)
	if stmt.Kind != spec.KindDDL || stmt.DDL == nil || stmt.DDL.ClickHouse == nil {
		t.Fatalf("expected ClickHouse DDL statement, got %+v", stmt)
	}
	ch := stmt.DDL.ClickHouse
	if stmt.DDL.Table == nil || stmt.DDL.Table.Schema != "analytics" || stmt.DDL.Table.Name != "events" {
		t.Fatalf("unexpected table target: %+v", stmt.DDL.Table)
	}
	if ch.OnCluster != "prod_cluster" {
		t.Fatalf("OnCluster = %q, want prod_cluster", ch.OnCluster)
	}
	if ch.EngineFamily != "replicated_mergetree" || ch.EngineName != "ReplicatedMergeTree" {
		t.Fatalf("unexpected engine: family=%q name=%q", ch.EngineFamily, ch.EngineName)
	}
	if !ch.HasOrderBy || len(ch.OrderByColumns) != 3 {
		t.Fatalf("unexpected order by: has=%v cols=%v", ch.HasOrderBy, ch.OrderByColumns)
	}
	if !ch.HasPrimaryKey || len(ch.PrimaryKeyColumns) != 2 {
		t.Fatalf("unexpected primary key: has=%v cols=%v", ch.HasPrimaryKey, ch.PrimaryKeyColumns)
	}
	if !ch.HasPartitionBy || !ch.PartitionByHasFunc {
		t.Fatalf("unexpected partition by: has=%v func=%v expr=%q", ch.HasPartitionBy, ch.PartitionByHasFunc, ch.PartitionByExpr)
	}
	if !ch.HasTTL {
		t.Fatalf("expected HasTTL=true")
	}
	if ch.TableComment != "events table" {
		t.Fatalf("TableComment = %q, want 'events table'", ch.TableComment)
	}
	if len(ch.Columns) != 5 {
		t.Fatalf("len(Columns) = %d, want 5", len(ch.Columns))
	}
	if !ch.Columns[0].HasCodec || ch.Columns[0].CodecIsNone {
		t.Fatalf("col[0] codec unexpected: %+v", ch.Columns[0])
	}
	if !ch.Columns[1].IsLowCardinality || ch.Columns[1].InvalidNullableLowCardOrder {
		t.Fatalf("col[1] low cardinality unexpected: %+v", ch.Columns[1])
	}
	if !ch.Columns[2].IsNullable || !ch.Columns[2].IsLowCardinality || !ch.Columns[2].InvalidNullableLowCardOrder {
		t.Fatalf("col[2] expected InvalidNullableLowCardOrder=true, got %+v", ch.Columns[2])
	}
	if !ch.Columns[4].IsNullable || !ch.Columns[4].CodecIsNone {
		t.Fatalf("col[4] expected nullable + CodecIsNone=true, got %+v", ch.Columns[4])
	}
}

func TestParseCreateTableDistributedAndRedaction(t *testing.T) {
	distSQL := `CREATE TABLE analytics.events_all ON CLUSTER prod_cluster AS analytics.events ENGINE = Distributed('prod_cluster', 'analytics', 'events', rand())`
	stmt := parseAndExtractOne(t, distSQL)
	ch := stmt.DDL.ClickHouse
	if ch.EngineFamily != "distributed" || ch.Distributed == nil {
		t.Fatalf("expected distributed engine, got %+v", ch)
	}
	if ch.Distributed.Cluster != "prod_cluster" || ch.Distributed.RemoteDatabase != "analytics" || ch.Distributed.RemoteTable != "events" || !ch.Distributed.HasShardingKey {
		t.Fatalf("unexpected distributed args: %+v", ch.Distributed)
	}

	extSQL := `CREATE TABLE ext_mysql (id UInt64) ENGINE = MySQL('10.0.0.1:3306', 'db', 'tbl', 'admin', 'super-secret-pass')`
	extStmt := parseAndExtractOne(t, extSQL)
	if !extStmt.SensitiveSQL() {
		t.Fatalf("expected external table engine SQL to be sensitive")
	}
	if strings.Contains(extStmt.PublicSQL(), "super-secret-pass") {
		t.Fatalf("PublicSQL leaked secret: %s", extStmt.PublicSQL())
	}

	userSQL := `CREATE USER alice IDENTIFIED WITH sha256_password BY 'top-secret-pw'`
	userStmt := parseAndExtractOne(t, userSQL)
	if !userStmt.SensitiveSQL() || strings.Contains(userStmt.PublicSQL(), "top-secret-pw") {
		t.Fatalf("CREATE USER must redact secret: %s", userStmt.PublicSQL())
	}
	if userStmt.Unsupported == nil || strings.Contains(userStmt.Unsupported.SQL, "top-secret-pw") {
		t.Fatalf("CREATE USER unsupported detail leaked secret: %+v", userStmt.Unsupported)
	}
}

func TestParseAlterMutationsAndObjects(t *testing.T) {
	mutSQL := `ALTER TABLE events ON CLUSTER prod DELETE WHERE 1 = 1`
	stmt := parseAndExtractOne(t, mutSQL)
	if len(stmt.DDL.ClickHouse.AlterActions) != 1 {
		t.Fatalf("expected 1 alter action, got %+v", stmt.DDL.ClickHouse.AlterActions)
	}
	act := stmt.DDL.ClickHouse.AlterActions[0]
	if act.Kind != spec.CHAlterDeleteMutation || !act.HasWhere || !act.WhereAlwaysTrue {
		t.Fatalf("unexpected delete mutation action: %+v", act)
	}

	mvToSQL := `CREATE MATERIALIZED VIEW mv_events TO analytics.events_hourly AS SELECT * FROM analytics.events FINAL`
	mvToStmt := parseAndExtractOne(t, mvToSQL)
	mvTo := mvToStmt.DDL.ClickHouse.MaterializedView
	if mvTo == nil || !mvTo.HasToTable || mvTo.ToTable != "events_hourly" || mvTo.Populate || !mvTo.SelectHasStar || !mvTo.SelectHasFinal {
		t.Fatalf("unexpected materialized view TO facts: %+v", mvTo)
	}

	mvPopSQL := `CREATE MATERIALIZED VIEW mv_pop ENGINE = MergeTree() ORDER BY id POPULATE AS SELECT id FROM analytics.events`
	mvPopStmt := parseAndExtractOne(t, mvPopSQL)
	mvPop := mvPopStmt.DDL.ClickHouse.MaterializedView
	if mvPop == nil || mvPop.HasToTable || !mvPop.HasEngine || !mvPop.Populate {
		t.Fatalf("unexpected materialized view POPULATE facts: %+v", mvPop)
	}

	optSQL := `OPTIMIZE TABLE analytics.events ON CLUSTER prod FINAL DEDUPLICATE`
	optStmt := parseAndExtractOne(t, optSQL)
	opt := optStmt.DDL.ClickHouse.Optimize
	if opt == nil || !opt.Final || !opt.Deduplicate || opt.OnCluster != "prod" {
		t.Fatalf("unexpected optimize facts: %+v", opt)
	}
}

func TestParseDeleteInsertSelect(t *testing.T) {
	delSQL := `DELETE FROM analytics.events WHERE true`
	delStmt := parseAndExtractOne(t, delSQL)
	if delStmt.Kind != spec.KindDML || delStmt.DML == nil || delStmt.DML.Operation != spec.DMLOperationDelete {
		t.Fatalf("unexpected delete stmt: %+v", delStmt)
	}
	if delStmt.DML.ClickHouse == nil || !delStmt.DML.ClickHouse.WhereAlwaysTrue {
		t.Fatalf("expected WhereAlwaysTrue on DELETE WHERE true: %+v", delStmt.DML.ClickHouse)
	}

	insSQL := `INSERT INTO analytics.events VALUES (1, 'a')`
	insStmt := parseAndExtractOne(t, insSQL)
	if insStmt.DML == nil || insStmt.DML.Operation != spec.DMLOperationInsert || insStmt.DML.ClickHouse.HasColumnList {
		t.Fatalf("unexpected insert stmt: %+v", insStmt.DML)
	}

	selFinalSQL := `SELECT * FROM analytics.events FINAL`
	selFinalStmt := parseAndExtractOne(t, selFinalSQL)
	selFinal := selFinalStmt.DML.ClickHouseSelect
	if selFinal == nil || !selFinal.HasSelectStar || !selFinal.HasFinal {
		t.Fatalf("unexpected select FINAL facts: %+v", selFinal)
	}

	selExtSQL := `SELECT id FROM s3('https://bucket.s3.amazonaws.com/data.parquet')`
	selExtStmt := parseAndExtractOne(t, selExtSQL)
	selExt := selExtStmt.DML.ClickHouseSelect
	if selExt == nil || len(selExt.ExternalTableFunctions) != 1 || selExt.ExternalTableFunctions[0] != "s3" {
		t.Fatalf("unexpected select external table function facts: %+v", selExt)
	}
}
