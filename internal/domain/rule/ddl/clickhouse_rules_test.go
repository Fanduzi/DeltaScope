package ddl_test

import (
	"context"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/policy"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	ddlrules "github.com/Fanduzi/DeltaScope/internal/domain/rule/ddl"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
	chparser "github.com/Fanduzi/DeltaScope/internal/infrastructure/parser/clickhouse"
)

func evalCHDDL(t *testing.T, sql string, meta *spec.Metadata) []rule.Finding {
	t.Helper()
	parsed, err := chparser.New().Parse(context.Background(), sql)
	if err != nil {
		t.Fatalf("parse %q: %v", sql, err)
	}
	if len(parsed.Statements) != 1 {
		t.Fatalf("expected 1 statement, got %d", len(parsed.Statements))
	}
	stmt, err := parsed.Statements[0].Extractor.Extract(spec.DialectClickHouse, parsed.Statements[0].RawSQL)
	if err != nil {
		t.Fatalf("extract %q: %v", sql, err)
	}
	stmt.Metadata = meta

	reg := rule.NewRegistry()
	if err := ddlrules.Register(reg, policy.Default()); err != nil {
		t.Fatalf("register ddl: %v", err)
	}
	findings, err := reg.EvaluateStatement(context.Background(), stmt)
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	return findings
}

func hasRule(findings []rule.Finding, ruleID string) bool {
	for _, f := range findings {
		if f.RuleID == ruleID {
			return true
		}
	}
	return false
}

func TestClickHouseTableAndColumnGovernanceRules(t *testing.T) {
	cases := []struct {
		name     string
		sql      string
		wantRule string
	}{
		{
			name:     "engine require",
			sql:      "CREATE TABLE events (id UInt64)",
			wantRule: "ddl.ch.table.engine.require",
		},
		{
			name:     "engine allowlist",
			sql:      "CREATE TABLE events (id UInt64) ENGINE = Memory COMMENT 'tmp'",
			wantRule: "ddl.ch.table.engine.allowlist",
		},
		{
			name:     "order by tuple empty",
			sql:      "CREATE TABLE events (id UInt64) ENGINE = MergeTree() ORDER BY tuple()",
			wantRule: "ddl.ch.table.order_by.require",
		},
		{
			name:     "order by nullable",
			sql:      "CREATE TABLE events (id Nullable(UInt64)) ENGINE = MergeTree() ORDER BY id",
			wantRule: "ddl.ch.table.order_by.nullable.forbid",
		},
		{
			name:     "order by max count",
			sql:      "CREATE TABLE events (a UInt64, b UInt64, c UInt64, d UInt64, e UInt64) ENGINE = MergeTree() ORDER BY (a, b, c, d, e)",
			wantRule: "ddl.ch.table.order_by.columns.max_count",
		},
		{
			name:     "primary key prefix mismatch",
			sql:      "CREATE TABLE events (tenant String, ts DateTime) ENGINE = MergeTree() PRIMARY KEY (ts) ORDER BY (tenant, ts)",
			wantRule: "ddl.ch.table.primary_key.order_by_prefix.valid",
		},
		{
			name:     "partition by nullable",
			sql:      "CREATE TABLE events (id UInt64, dt Nullable(Date)) ENGINE = MergeTree() PARTITION BY dt ORDER BY id",
			wantRule: "ddl.ch.table.partition_by.nullable.forbid",
		},
		{
			name:     "partition by high cardinality",
			sql:      "CREATE TABLE events (user_id UInt64, ts DateTime) ENGINE = MergeTree() PARTITION BY user_id ORDER BY ts",
			wantRule: "ddl.ch.table.partition_by.high_cardinality.warn",
		},
		{
			name:     "replicated without on cluster",
			sql:      "CREATE TABLE events (id UInt64) ENGINE = ReplicatedMergeTree('/ch/t/{shard}', '{replica}') ORDER BY id",
			wantRule: "ddl.ch.table.replicated.cluster.warn",
		},
		{
			name:     "distributed missing sharding key",
			sql:      "CREATE TABLE events_all AS events ENGINE = Distributed('prod', 'analytics', 'events')",
			wantRule: "ddl.ch.distributed.sharding_key.require",
		},
		{
			name:     "nullable low cardinality invalid nesting",
			sql:      "CREATE TABLE events (id UInt64, s Nullable(LowCardinality(String))) ENGINE = MergeTree() ORDER BY id",
			wantRule: "ddl.ch.column.nullable_low_cardinality.invalid",
		},
		{
			name:     "nullable column warn",
			sql:      "CREATE TABLE events (id UInt64, note Nullable(String)) ENGINE = MergeTree() ORDER BY id",
			wantRule: "ddl.ch.column.nullable.warn",
		},
		{
			name:     "low cardinality uuid warn",
			sql:      "CREATE TABLE events (id UInt64, req LowCardinality(UUID)) ENGINE = MergeTree() ORDER BY id",
			wantRule: "ddl.ch.column.low_cardinality.type.warn",
		},
		{
			name:     "codec none warn",
			sql:      "CREATE TABLE events (id UInt64, body String CODEC(NONE)) ENGINE = MergeTree() ORDER BY id",
			wantRule: "ddl.ch.column.codec.none.warn",
		},
		{
			name:     "codec recommend notice",
			sql:      "CREATE TABLE events (id UInt64, ts DateTime) ENGINE = MergeTree() ORDER BY id",
			wantRule: "ddl.ch.column.codec.recommend.notice",
		},
		{
			name:     "float warn",
			sql:      "CREATE TABLE events (id UInt64, amount Float64) ENGINE = MergeTree() ORDER BY id",
			wantRule: "ddl.ch.column.float.warn",
		},
		{
			name:     "table comment require",
			sql:      "CREATE TABLE events (id UInt64 COMMENT 'id') ENGINE = MergeTree() ORDER BY id",
			wantRule: "ddl.ch.table.comment.require",
		},
		{
			name:     "column comment require",
			sql:      "CREATE TABLE events (id UInt64) ENGINE = MergeTree() ORDER BY id COMMENT 'events'",
			wantRule: "ddl.ch.column.comment.require",
		},
		{
			name:     "table naming pattern",
			sql:      "CREATE TABLE BadEvents (id UInt64) ENGINE = MergeTree() ORDER BY id",
			wantRule: "ddl.ch.table.name.pattern.require",
		},
		{
			name:     "column naming pattern",
			sql:      "CREATE TABLE events (BadCol UInt64) ENGINE = MergeTree() ORDER BY BadCol",
			wantRule: "ddl.ch.column.name.pattern.require",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			findings := evalCHDDL(t, tc.sql, nil)
			if !hasRule(findings, tc.wantRule) {
				t.Fatalf("expected rule %s in findings for %q, got %+v", tc.wantRule, tc.sql, findings)
			}
		})
	}
}

func TestClickHouseMVAlterAndLifecycleRules(t *testing.T) {
	cases := []struct {
		name     string
		sql      string
		wantRule string
	}{
		{"mv missing to table", "CREATE MATERIALIZED VIEW mv_e ENGINE = MergeTree() ORDER BY id AS SELECT id FROM events", "ddl.ch.mv.to_table.require"},
		{"mv populate forbid", "CREATE MATERIALIZED VIEW mv_e ENGINE = MergeTree() ORDER BY id POPULATE AS SELECT id FROM events", "ddl.ch.mv.populate.forbid"},
		{"mv select star", "CREATE MATERIALIZED VIEW mv_e TO events_agg AS SELECT * FROM events", "ddl.ch.mv.select_star.forbid"},
		{"alter delete mutation", "ALTER TABLE events DELETE WHERE tenant = 'a'", "ddl.ch.alter.mutation.delete.forbid"},
		{"alter update mutation", "ALTER TABLE events UPDATE status = 'ok' WHERE tenant = 'a'", "ddl.ch.alter.mutation.update.warn"},
		{"alter mutation tautological where", "ALTER TABLE events UPDATE status = 'ok' WHERE 1 = 1", "ddl.ch.alter.mutation.where.require"},
		{"alter drop column", "ALTER TABLE events DROP COLUMN payload", "ddl.ch.alter.drop_column.warn"},
		{"alter modify column", "ALTER TABLE events MODIFY COLUMN amount Decimal(18, 4)", "ddl.ch.alter.modify_column.warn"},
		{"alter drop partition", "ALTER TABLE events DROP PARTITION '202501'", "ddl.ch.alter.drop_partition.forbid"},
		{"alter modify order by", "ALTER TABLE events MODIFY ORDER BY (tenant, id)", "ddl.ch.alter.modify_order_by.warn"},
		{"alter remove ttl", "ALTER TABLE events REMOVE TTL", "ddl.ch.alter.ttl.change.warn"},
		{"drop table", "DROP TABLE events SYNC", "ddl.ch.table.drop.forbid"},
		{"truncate table", "TRUNCATE TABLE events", "ddl.ch.table.truncate.forbid"},
		{"drop database", "DROP DATABASE analytics", "ddl.ch.database.drop.forbid"},
		{"database ordinary engine", "CREATE DATABASE legacy ENGINE = Ordinary", "ddl.ch.database.engine.ordinary.forbid"},
		{"optimize final", "OPTIMIZE TABLE events FINAL", "ddl.ch.optimize.final.forbid"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			findings := evalCHDDL(t, tc.sql, nil)
			if !hasRule(findings, tc.wantRule) {
				t.Fatalf("expected rule %s in findings for %q, got %+v", tc.wantRule, tc.sql, findings)
			}
		})
	}
}

func TestClickHouseMetadataRules(t *testing.T) {
	// Missing table
	findings := evalCHDDL(t, "ALTER TABLE missing_events ADD COLUMN c String", &spec.Metadata{
		Schema:      "analytics",
		TargetTable: &spec.TableSnapshot{Schema: "analytics", Exists: false},
	})
	if !hasRule(findings, "ddl.ch.table.exists.require") {
		t.Fatalf("expected ddl.ch.table.exists.require, got %+v", findings)
	}

	// Existing table on CREATE TABLE without IF NOT EXISTS
	findings = evalCHDDL(t, "CREATE TABLE events (id UInt64) ENGINE = MergeTree() ORDER BY id", &spec.Metadata{
		Schema:      "analytics",
		TargetTable: &spec.TableSnapshot{Schema: "analytics", Exists: true},
	})
	if !hasRule(findings, "ddl.ch.table.create.exists.forbid") {
		t.Fatalf("expected ddl.ch.table.create.exists.forbid, got %+v", findings)
	}

	// Column existence (case-sensitive!)
	existingTableMeta := &spec.Metadata{
		Schema: "analytics",
		TargetTable: &spec.TableSnapshot{
			Schema: "analytics",
			Exists: true,
			ClickHouse: &spec.ClickHouseTableSnapshot{
				ColumnsKnown:     true,
				Columns:          map[string]spec.ClickHouseColumn{"event_id": {Name: "event_id"}},
				ActivePartsKnown: true,
				ActiveParts:      450,
			},
		},
	}
	findings = evalCHDDL(t, "ALTER TABLE events DROP COLUMN Event_ID", existingTableMeta)
	if !hasRule(findings, "ddl.ch.alter.column.exists.require") {
		t.Fatalf("expected case-sensitive ddl.ch.alter.column.exists.require, got %+v", findings)
	}
	if !hasRule(findings, "ddl.ch.parts.active.max_count") {
		t.Fatalf("expected ddl.ch.parts.active.max_count for 450 active parts, got %+v", findings)
	}

	findings = evalCHDDL(t, "ALTER TABLE events ADD COLUMN event_id UInt64", existingTableMeta)
	if !hasRule(findings, "ddl.ch.alter.add_column.exists.forbid") {
		t.Fatalf("expected ddl.ch.alter.add_column.exists.forbid, got %+v", findings)
	}

	// Cluster existence
	findings = evalCHDDL(t, "CREATE TABLE events ON CLUSTER missing_cluster (id UInt64) ENGINE = MergeTree() ORDER BY id", &spec.Metadata{
		Schema: "analytics",
		Instance: &spec.InstanceFacts{
			ClickHouse: &spec.ClickHouseInstanceFacts{
				ClustersKnown: true,
				Clusters:      map[string]bool{"prod_cluster": true},
			},
		},
	})
	if !hasRule(findings, "ddl.ch.cluster.exists.require") {
		t.Fatalf("expected ddl.ch.cluster.exists.require, got %+v", findings)
	}

	// Distributed local table existence
	findings = evalCHDDL(t, "CREATE TABLE events_all AS events ENGINE = Distributed('prod_cluster', 'analytics', 'events_local', rand())", &spec.Metadata{
		Schema: "analytics",
		TargetTable: &spec.TableSnapshot{
			Schema: "analytics",
			Exists: false,
			ClickHouse: &spec.ClickHouseTableSnapshot{
				LocalTargetTable: &spec.ClickHouseLocalTableSnapshot{
					Database: "analytics",
					Table:    "events_local",
					Exists:   false,
				},
			},
		},
	})
	if !hasRule(findings, "ddl.ch.distributed.local_table.exists.require") {
		t.Fatalf("expected ddl.ch.distributed.local_table.exists.require, got %+v", findings)
	}
}
