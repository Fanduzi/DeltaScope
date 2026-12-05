//go:build postgresql

package audit

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/report"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

// pgProspectiveColumnPolicy enables only the prospective column/existence
// rules so a matrix row's findings and gaps stay exact.
func pgProspectiveColumnPolicy(t *testing.T) string {
	t.Helper()
	return pgProspectivePolicy(t, map[string]string{
		"ddl.alter.add_column.exists.forbid":           "",
		"ddl.alter.drop_column.exists.require":         "",
		"ddl.alter.rename_column.exists.require":       "",
		"ddl.alter.rename_column.target.exists.forbid": "",
		"ddl.create_index.columns.exists.require":      "",
	})
}

func pgFindingRuleIDs(statement report.StatementResult) []string {
	ids := make([]string, 0, len(statement.Findings))
	for _, finding := range statement.Findings {
		ids = append(ids, finding.RuleID)
	}
	return ids
}

func pgGapKeys(statement report.StatementResult) []string {
	keys := make([]string, 0, len(statement.EvidenceGaps))
	for _, gap := range statement.EvidenceGaps {
		keys = append(keys, gap.ReasonCode+"|"+strings.Join(gap.RequiredFacts, ","))
	}
	return keys
}

func pgProspectiveEnriched(t *testing.T, sql string, request *MetadataRequest) []spec.Statement {
	t.Helper()
	parsed, parseErr := parseSQL(context.Background(), sql, spec.DialectPostgreSQL)
	if parseErr != nil {
		t.Fatalf("parse: %v", parseErr)
	}
	statements, err := Extract(context.Background(), parsed)
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	enriched, err := enrichStatementsWithMetadata(context.Background(), spec.DialectPostgreSQL, request, statements, parsed.failures)
	if err != nil {
		t.Fatalf("enrich: %v", err)
	}
	return enriched
}

func assertPGProspectiveTarget(t *testing.T, statement spec.Statement, wantColumns []string, wantKnown, wantRisk bool) {
	t.Helper()
	target := statement.Metadata.TargetTable
	if target == nil || !target.Prospective || !target.Exists {
		t.Fatalf("expected prospective present target, got %+v", target)
	}
	if target.PGProspectiveColumnsKnown != wantKnown {
		t.Fatalf("PGProspectiveColumnsKnown = %v, want %v (%+v)", target.PGProspectiveColumnsKnown, wantKnown, target)
	}
	if got := pgColumnNames(target); !slices.Equal(got, wantColumns) {
		t.Fatalf("columns = %v, want %v", got, wantColumns)
	}
	if target.PGProspectiveDropDepRisk != wantRisk {
		t.Fatalf("PGProspectiveDropDepRisk = %v, want %v", target.PGProspectiveDropDepRisk, wantRisk)
	}
	if target.PGRelation != (spec.PGRelationState{}) || target.PGColumns != nil || target.PGConstraints != nil ||
		target.PrimaryKey != nil || target.Indexes != nil || target.Constraints != nil || target.Options != nil {
		t.Fatalf("prospective snapshot must not fabricate live PG17 catalog proof, got %+v", target)
	}
	if !target.PrimaryKeyUnknown || !target.IndexesUnknown || !target.ConstraintsUnknown {
		t.Fatalf("prospective present target must keep member collections unknown, got %+v", target)
	}
}

type pgProspectiveColumnScenario struct {
	name           string
	sql            string
	stmt           int
	findings       []string
	gaps           []string
	columns        []string
	columnsKnown   bool
	columnsUnknown bool
	dropDepRisk    bool
}

// TestPGProspectiveColumnTrackingMatrix runs the column-identity, DROP COLUMN
// and CREATE INDEX matrix online and offline against real pg_query parsing.
func TestPGProspectiveColumnTrackingMatrix(t *testing.T) {
	t.Parallel()

	scenarios := []pgProspectiveColumnScenario{
		{
			name: "add valid", sql: "CREATE TABLE t (id INT); ALTER TABLE t ADD COLUMN c INT;",
			stmt: 1, columns: []string{"id"}, columnsKnown: true,
		},
		{
			name: "add duplicate", sql: "CREATE TABLE t (id INT); ALTER TABLE t ADD COLUMN id INT;",
			stmt: 1, findings: []string{"ddl.alter.add_column.exists.forbid"},
			columns: []string{"id"}, columnsKnown: true,
		},
		{
			name: "add if not exists no-op", sql: "CREATE TABLE t (id INT); ALTER TABLE t ADD COLUMN IF NOT EXISTS id INT;",
			stmt: 1, columns: []string{"id"}, columnsKnown: true,
		},
		{
			name: "add system column", sql: "CREATE TABLE t (id INT); ALTER TABLE t ADD COLUMN ctid INT;",
			stmt: 1, findings: []string{"ddl.alter.add_column.exists.forbid"},
			columns: []string{"id"}, columnsKnown: true,
		},
		{
			name: "drop valid", sql: "CREATE TABLE t (id INT, email TEXT); ALTER TABLE t DROP COLUMN email;",
			stmt: 1, columns: []string{"id", "email"}, columnsKnown: true,
		},
		{
			name: "drop absent", sql: "CREATE TABLE t (id INT); ALTER TABLE t DROP COLUMN missing;",
			stmt: 1, findings: []string{"ddl.alter.drop_column.exists.require"},
			columns: []string{"id"}, columnsKnown: true,
		},
		{
			name: "drop absent if exists no-op", sql: "CREATE TABLE t (id INT); ALTER TABLE t DROP COLUMN IF EXISTS missing;",
			stmt: 1, columns: []string{"id"}, columnsKnown: true,
		},
		{
			name: "drop system column", sql: "CREATE TABLE t (id INT); ALTER TABLE t DROP COLUMN ctid;",
			stmt: 1, findings: []string{"ddl.alter.drop_column.exists.require"},
			columns: []string{"id"}, columnsKnown: true,
		},
		{
			name: "drop restrict with view dependency", sql: "CREATE TABLE t (id INT); CREATE VIEW v AS SELECT id FROM t; ALTER TABLE t DROP COLUMN id;",
			stmt: 2, gaps: []string{"unproven_column_target|column.pg_dependencies"},
			columns: []string{"id"}, columnsKnown: true, dropDepRisk: true,
		},
		{
			name: "drop restrict with foreign key dependency", sql: "CREATE TABLE parent (id INT); CREATE TABLE child (id INT, parent_id INT REFERENCES parent(id)); ALTER TABLE parent DROP COLUMN id;",
			stmt: 2, gaps: []string{"unproven_column_target|column.pg_dependencies"},
			columns: []string{"id"}, columnsKnown: true, dropDepRisk: true,
		},
		{
			name: "drop restrict with generated column dependency", sql: "CREATE TABLE t (a INT, b INT GENERATED ALWAYS AS (a * 2) STORED); ALTER TABLE t DROP COLUMN a;",
			stmt: 1, gaps: []string{"unproven_column_target|column.pg_dependencies"},
			columns: []string{"a", "b"}, columnsKnown: true, dropDepRisk: true,
		},
		{
			name: "drop restrict with policy dependency", sql: "CREATE TABLE t (a INT); CREATE POLICY p ON t USING (true); ALTER TABLE t DROP COLUMN a;",
			stmt: 2, gaps: []string{"unproven_column_target|column.pg_dependencies"},
			columns: []string{"a"}, columnsKnown: true, dropDepRisk: true,
		},
		{
			name: "add column inline foreign key marks referenced table", sql: "CREATE TABLE parent (id INT); CREATE TABLE child (pid INT); ALTER TABLE child ADD COLUMN parent_id INT REFERENCES parent(id); ALTER TABLE parent DROP COLUMN id;",
			stmt: 3, gaps: []string{"unproven_column_target|column.pg_dependencies"},
			columns: []string{"id"}, columnsKnown: true, dropDepRisk: true,
		},
		{
			name: "drop restrict with foreign key from a pre-existing child", sql: `
CREATE TABLE public.parent (id INT PRIMARY KEY);
ALTER TABLE existing_child ADD CONSTRAINT fk FOREIGN KEY (pid) REFERENCES public.parent(id);
ALTER TABLE public.parent DROP COLUMN id;`,
			stmt: 2, gaps: []string{"unproven_column_target|column.pg_dependencies"},
			columns: []string{"id"}, columnsKnown: true, dropDepRisk: true,
		},
		{
			name: "drop restrict with foreign key from a multi-action alter", sql: `
CREATE TABLE public.parent (id INT PRIMARY KEY);
CREATE TABLE public.child (id INT);
ALTER TABLE public.child ADD COLUMN pid INT, ADD CONSTRAINT fk FOREIGN KEY (pid) REFERENCES public.parent(id);
ALTER TABLE public.parent DROP COLUMN id;`,
			stmt: 3, gaps: []string{"unproven_column_target|column.pg_dependencies"},
			columns: []string{"id"}, columnsKnown: true, dropDepRisk: true,
		},
		{
			name: "drop restrict with foreign key from conditional create", sql: `
CREATE TABLE public.parent (id INT PRIMARY KEY);
CREATE TABLE IF NOT EXISTS public.child (id INT, pid INT REFERENCES public.parent(id));
ALTER TABLE public.parent DROP COLUMN id;`,
			stmt: 2, gaps: []string{"unproven_column_target|column.pg_dependencies"},
			columns: []string{"id"}, columnsKnown: true, dropDepRisk: true,
		},
		{
			name: "drop restrict with multiple references on one added column", sql: `
CREATE TABLE public.first_parent (id INT PRIMARY KEY);
CREATE TABLE public.second_parent (id INT PRIMARY KEY);
CREATE TABLE public.child (id INT);
ALTER TABLE public.child ADD COLUMN pid INT REFERENCES public.first_parent(id) REFERENCES public.second_parent(id);
ALTER TABLE public.second_parent DROP COLUMN id;`,
			stmt: 4, gaps: []string{"unproven_column_target|column.pg_dependencies"},
			columns: []string{"id"}, columnsKnown: true, dropDepRisk: true,
		},
		{
			name: "drop restrict with create statistics dependency", sql: `
CREATE TABLE public.users (id BIGINT PRIMARY KEY, email TEXT);
CREATE STATISTICS public.users_stats ON id, email FROM public.users;
ALTER TABLE public.users DROP COLUMN email;`,
			stmt: 2, gaps: []string{"unproven_column_target|column.pg_dependencies"},
			columns: []string{"id", "email"}, columnsKnown: true, dropDepRisk: true,
		},
		{
			name: "drop restrict with create publication dependency", sql: `
CREATE TABLE public.users (id BIGINT PRIMARY KEY, email TEXT);
CREATE PUBLICATION users_pub FOR TABLE public.users (id, email);
ALTER TABLE public.users DROP COLUMN email;`,
			stmt: 2, gaps: []string{"unproven_column_target|column.pg_dependencies"},
			columns: []string{"id", "email"}, columnsKnown: true, dropDepRisk: true,
		},
		{
			name: "add on an attached partition", sql: `
CREATE TABLE public.part (id INT);
CREATE TABLE public.root (id INT, PRIMARY KEY (id)) PARTITION BY RANGE (id);
ALTER TABLE public.root ATTACH PARTITION public.part FOR VALUES FROM (1) TO (100);
ALTER TABLE public.part ADD COLUMN extra INT;`,
			stmt: 3, gaps: []string{"unproven_column_identity|instance.version"}, columnsUnknown: true,
		},
		{
			name: "add only on a parent after create inherits", sql: `
CREATE TABLE public.parent (id INT);
CREATE TABLE public.child (extra TEXT) INHERITS (public.parent);
ALTER TABLE ONLY public.parent ADD COLUMN z INT;`,
			stmt: 2, gaps: []string{"unproven_column_identity|instance.version"}, columnsUnknown: true,
		},
		{
			name: "add only on a parent after alter inherit", sql: `
CREATE TABLE public.parent (name TEXT);
CREATE TABLE public.child (name TEXT);
ALTER TABLE public.child INHERIT public.parent;
ALTER TABLE ONLY public.parent ADD COLUMN z INT;`,
			stmt: 3, gaps: []string{"unproven_column_identity|instance.version"}, columnsUnknown: true,
		},
		{
			name: "rename on a parent after alter inherit", sql: `
CREATE TABLE public.parent (name TEXT);
CREATE TABLE public.child (name TEXT);
ALTER TABLE public.child INHERIT public.parent;
ALTER TABLE public.parent RENAME COLUMN name TO extra;`,
			stmt: 3, gaps: []string{"unproven_column_identity|instance.version", "unproven_column_identity|instance.version"}, columnsUnknown: true,
		},
		{
			name: "add only on a parent after foreign table inherits", sql: `
CREATE TABLE public.parent (id INT);
CREATE FOREIGN TABLE public.child (extra TEXT) INHERITS (public.parent) SERVER foreign_server;
ALTER TABLE ONLY public.parent ADD COLUMN z INT;`,
			stmt: 2, gaps: []string{"unproven_column_identity|instance.version"}, columnsUnknown: true,
		},
		{
			name: "drop beside an identity column", sql: `
CREATE TABLE public.users (id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY, email TEXT);
ALTER TABLE public.users DROP COLUMN email;
CREATE INDEX users_id_idx ON public.users (id);`,
			stmt: 1, columns: []string{"id", "email"}, columnsKnown: true,
		},
		{
			name: "rename valid case change", sql: "CREATE TABLE t (id INT, email TEXT); ALTER TABLE t RENAME COLUMN email TO \"Email\";",
			stmt: 1, columns: []string{"id", "email"}, columnsKnown: true,
		},
		{
			name: "rename absent source", sql: "CREATE TABLE t (id INT); ALTER TABLE t RENAME COLUMN missing TO x;",
			stmt: 1, findings: []string{"ddl.alter.rename_column.exists.require"},
			columns: []string{"id"}, columnsKnown: true,
		},
		{
			name: "rename occupied destination", sql: "CREATE TABLE t (id INT, email TEXT); ALTER TABLE t RENAME COLUMN email TO id;",
			stmt: 1, findings: []string{"ddl.alter.rename_column.target.exists.forbid"},
			columns: []string{"id", "email"}, columnsKnown: true,
		},
		{
			name: "rename self", sql: "CREATE TABLE t (id INT); ALTER TABLE t RENAME COLUMN id TO id;",
			stmt: 1, findings: []string{"ddl.alter.rename_column.target.exists.forbid"},
			columns: []string{"id"}, columnsKnown: true,
		},
		{
			name: "rename system source", sql: "CREATE TABLE t (id INT); ALTER TABLE t RENAME COLUMN ctid TO x;",
			stmt: 1, findings: []string{"ddl.alter.rename_column.exists.require"},
			columns: []string{"id"}, columnsKnown: true,
		},
		{
			name: "create index valid", sql: "CREATE TABLE t (id INT, email TEXT); CREATE INDEX idx ON t (email);",
			stmt: 1, columns: []string{"id", "email"}, columnsKnown: true,
		},
		{
			name: "create index missing column", sql: "CREATE TABLE t (id INT); CREATE INDEX idx ON t (missing);",
			stmt: 1, findings: []string{"ddl.create_index.columns.exists.require"},
			columns: []string{"id"}, columnsKnown: true,
		},
		{
			name: "create index case mismatch", sql: "CREATE TABLE t (email TEXT); CREATE INDEX idx ON t (\"Email\");",
			stmt: 1, findings: []string{"ddl.create_index.columns.exists.require"},
			columns: []string{"email"}, columnsKnown: true,
		},
		{
			name: "create index include column missing", sql: "CREATE TABLE t (a INT); CREATE INDEX idx ON t (a) INCLUDE (c);",
			stmt: 1, findings: []string{"ddl.create_index.columns.exists.require"},
			columns: []string{"a"}, columnsKnown: true,
		},
		{
			name: "create expression index has no false blocker", sql: "CREATE TABLE t (a INT); CREATE INDEX idx ON t (lower(a));",
			stmt: 1, columns: []string{"a"}, columnsKnown: true,
		},
		{
			name: "create index on dropped table", sql: "CREATE TABLE t (a INT); DROP TABLE t; CREATE INDEX idx ON t (a);",
			stmt: 2, findings: []string{"ddl.create_index.columns.exists.require"},
		},
		{
			name: "create index sees post-drop columns", sql: "CREATE TABLE t (a INT, b INT); ALTER TABLE t DROP COLUMN b; CREATE INDEX idx ON t (b);",
			stmt: 2, findings: []string{"ddl.create_index.columns.exists.require"},
		},
		{
			name: "create index sees post-add columns", sql: "CREATE TABLE t (a INT); ALTER TABLE t ADD COLUMN c INT; CREATE INDEX idx ON t (c);",
			stmt: 2, columns: []string{"a", "c"}, columnsKnown: true,
		},
		{
			name: "create index sees post-rename columns", sql: "CREATE TABLE t (a INT); ALTER TABLE t RENAME COLUMN a TO x; CREATE INDEX idx ON t (x);",
			stmt: 2, columns: []string{"x"}, columnsKnown: true,
		},
	}

	request := func() *MetadataRequest { return &MetadataRequest{Schema: "public"} }
	for _, mode := range []string{"offline", "online"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			policy := pgProspectiveColumnPolicy(t)
			for _, scenario := range scenarios {
				t.Run(scenario.name, func(t *testing.T) {
					t.Parallel()
					var req *MetadataRequest
					var provider MetadataProvider
					if mode == "online" {
						provider = &dmlTableMetadataProvider{snapshots: map[string]*spec.TableSnapshot{}}
						req = request()
						req.Provider = provider
					}
					result, err := AuditSQL(context.Background(), Request{
						SQL: scenario.sql, Dialect: spec.DialectPostgreSQL, Schema: "public",
						ConfigPath: policy, MetadataProvider: provider,
					})
					if err != nil {
						t.Fatalf("audit: %v", err)
					}
					statement := result.Statements[scenario.stmt]
					if got := pgFindingRuleIDs(statement); !slices.Equal(got, scenario.findings) {
						t.Fatalf("statement %d findings = %v, want %v (%+v)", scenario.stmt, got, scenario.findings, statement.Findings)
					}
					if got := pgGapKeys(statement); !slices.Equal(got, scenario.gaps) {
						t.Fatalf("statement %d gaps = %v, want %v", scenario.stmt, got, scenario.gaps)
					}
					for i := range result.Statements {
						if pgHasGapReason(result, i, "unknown_table_state") {
							t.Fatalf("statement %d must never emit unknown_table_state on PostgreSQL: %+v", i, result.Statements[i].EvidenceGaps)
						}
					}
					enriched := pgProspectiveEnriched(t, scenario.sql, req)
					if scenario.columnsKnown || scenario.columnsUnknown {
						assertPGProspectiveTarget(t, enriched[scenario.stmt], scenario.columns, scenario.columnsKnown, scenario.dropDepRisk)
					}
					encoded, err := json.Marshal(result)
					if err != nil {
						t.Fatalf("marshal: %v", err)
					}
					if strings.Contains(string(encoded), "PGProspectiveColumnsKnown") || strings.Contains(string(encoded), "PGProspectiveDropDepRisk") {
						t.Fatalf("prospective column fields leaked into public JSON: %s", encoded)
					}
				})
			}
		})
	}
}

func TestPGProspectiveAddBigintPrimaryKeyDefaultPolicy(t *testing.T) {
	t.Parallel()

	const sql = "CREATE TABLE users (id BIGINT); ALTER TABLE users ADD CONSTRAINT users_pkey PRIMARY KEY (id);"
	for _, mode := range []string{"offline", "online"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			request := Request{SQL: sql, Dialect: spec.DialectPostgreSQL, Schema: "public"}
			if mode == "online" {
				request.MetadataProvider = &dmlTableMetadataProvider{snapshots: map[string]*spec.TableSnapshot{}}
			}
			result, err := AuditSQL(context.Background(), request)
			if err != nil {
				t.Fatalf("audit: %v", err)
			}
			if len(result.Statements) != 2 {
				t.Fatalf("expected two statements, got %+v", result.Statements)
			}
			for i := range result.Statements {
				if pgHasFinding(result, i, "ddl.table.primary_key.bigint.require") {
					t.Fatalf("statement %d reported a false BIGINT blocker: %+v", i, result.Statements[i].Findings)
				}
			}
		})
	}
}

// TestPGProspectiveColumnStatePreservation pins RENAME TO / SET SCHEMA moves,
// empty tables, fail-closed invalidation, and untouched pre-existing tables.
func TestPGProspectiveColumnStatePreservation(t *testing.T) {
	t.Parallel()

	t.Run("drop beside identity preserves remaining columns", func(t *testing.T) {
		t.Parallel()
		for _, mode := range []string{"ALWAYS", "BY DEFAULT"} {
			sql := "CREATE TABLE public.users (id BIGINT GENERATED " + mode + " AS IDENTITY PRIMARY KEY, email TEXT); " +
				"ALTER TABLE public.users DROP COLUMN email; CREATE INDEX users_id_idx ON public.users (id);"
			enriched := pgProspectiveEnriched(t, sql, &MetadataRequest{Schema: "public"})
			assertPGProspectiveTarget(t, enriched[2], []string{"id"}, true, false)
		}
	})

	t.Run("rename table preserves columns", func(t *testing.T) {
		t.Parallel()
		enriched := pgProspectiveEnriched(t, "CREATE TABLE t (a INT); ALTER TABLE t RENAME TO t2; ALTER TABLE t2 ADD COLUMN b INT; CREATE INDEX idx ON t2 (a, b);", &MetadataRequest{Schema: "public"})
		assertPGProspectiveTarget(t, enriched[3], []string{"a", "b"}, true, false)
	})

	t.Run("set schema preserves columns", func(t *testing.T) {
		t.Parallel()
		enriched := pgProspectiveEnriched(t, "CREATE TABLE t (a INT); ALTER TABLE t SET SCHEMA app2; ALTER TABLE app2.t ADD COLUMN b INT; CREATE INDEX idx ON app2.t (a, b);", &MetadataRequest{Schema: "public"})
		target := enriched[3].Metadata.TargetTable
		if target == nil || !target.Prospective || target.Schema != "app2" {
			t.Fatalf("expected prospective target in app2, got %+v", target)
		}
		assertPGProspectiveTarget(t, enriched[3], []string{"a", "b"}, true, false)
	})

	t.Run("empty create table has known empty columns", func(t *testing.T) {
		t.Parallel()
		enriched := pgProspectiveEnriched(t, "CREATE TABLE empty_t (); ALTER TABLE empty_t DROP COLUMN IF EXISTS x;", &MetadataRequest{Schema: "public"})
		target := enriched[1].Metadata.TargetTable
		if target == nil || target.Columns == nil || len(target.Columns) != 0 || !target.PGProspectiveColumnsKnown {
			t.Fatalf("zero-column CREATE TABLE must carry a known empty column list, got %+v", target)
		}
	})

	t.Run("multi-action alter invalidates columns", func(t *testing.T) {
		t.Parallel()
		enriched := pgProspectiveEnriched(t, "CREATE TABLE t (a INT); ALTER TABLE t ADD COLUMN b INT, DROP COLUMN a; CREATE INDEX idx ON t (a);", &MetadataRequest{Schema: "public"})
		target := enriched[2].Metadata.TargetTable
		if target == nil || target.Columns != nil || target.PGProspectiveColumnsKnown {
			t.Fatalf("multi-action ALTER TABLE must invalidate prospective columns, got %+v", target)
		}
	})

	t.Run("unmodeled alter action invalidates columns", func(t *testing.T) {
		t.Parallel()
		enriched := pgProspectiveEnriched(t, "CREATE TABLE t (a INT); ALTER TABLE t ENABLE TRIGGER ALL; CREATE INDEX idx ON t (a);", &MetadataRequest{Schema: "public"})
		target := enriched[2].Metadata.TargetTable
		if target == nil || target.Columns != nil || target.PGProspectiveColumnsKnown {
			t.Fatalf("unmodeled ALTER TABLE action must invalidate prospective columns, got %+v", target)
		}
	})

	t.Run("pre-existing live table stays untouched", func(t *testing.T) {
		t.Parallel()
		live := &spec.TableSnapshot{
			Schema: "public", Exists: true, Table: &spec.Table{Schema: "public", Name: "existing"},
			Columns: []spec.Column{{Name: "live_id", Type: "int"}},
		}
		provider := &dmlTableMetadataProvider{snapshots: map[string]*spec.TableSnapshot{"public.existing": live}}
		enriched := pgProspectiveEnriched(t, "CREATE TABLE existing (id INT); ALTER TABLE existing ADD COLUMN c INT;",
			&MetadataRequest{Schema: "public", Provider: provider})
		for i, statement := range enriched {
			target := statement.Metadata.TargetTable
			if target == nil {
				continue
			}
			if target.Prospective || target.PGProspectiveColumnsKnown {
				t.Fatalf("statement %d touched a pre-existing live table prospectively: %+v", i, target)
			}
			if got := pgColumnNames(target); !reflect.DeepEqual(got, []string{"live_id"}) {
				t.Fatalf("statement %d live columns = %v, want live_id only", i, got)
			}
		}
	})

	t.Run("incompatible create shapes stay unknown", func(t *testing.T) {
		t.Parallel()
		for name, sql := range map[string]string{
			"like":                    "CREATE TABLE t (LIKE src INCLUDING ALL); ALTER TABLE t ADD COLUMN c INT;",
			"inherits":                "CREATE TABLE t (id INT) INHERITS (parent); ALTER TABLE t ADD COLUMN c INT;",
			"of type":                 "CREATE TABLE t OF app.composite_type; ALTER TABLE t ADD COLUMN c INT;",
			"partitioned":             "CREATE TABLE public.t (id INT, PRIMARY KEY (id)) PARTITION BY RANGE (id); ALTER TABLE public.t ADD COLUMN c INT;",
			"if not exists untracked": "CREATE TABLE IF NOT EXISTS t (id INT); ALTER TABLE t ADD COLUMN c INT;",
		} {
			enriched := pgProspectiveEnriched(t, sql, &MetadataRequest{Schema: "public"})
			target := enriched[1].Metadata.TargetTable
			if target == nil || target.Columns != nil || target.PGProspectiveColumnsKnown {
				t.Fatalf("%s: columns must stay unknown, got %+v", name, target)
			}
		}
	})
}
