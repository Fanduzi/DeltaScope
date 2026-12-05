//go:build postgresql

package mcpapi

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/application/auditmeta"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

type pgProspectiveMCPClient struct {
	*mcpMetadataAuditTestClient
	snapshots     map[string]*spec.TableSnapshot
	snapshotCalls []string
}

func (c *pgProspectiveMCPClient) LoadTableSnapshot(_ context.Context, _ spec.Dialect, schema, table string) (*spec.TableSnapshot, error) {
	c.tableCalls = append(c.tableCalls, table)
	c.snapshotCalls = append(c.snapshotCalls, schema+"."+table)
	if snap, ok := c.snapshots[schema+"."+table]; ok {
		return snap, nil
	}
	return &spec.TableSnapshot{
		Schema: schema,
		Exists: false,
		Table:  &spec.Table{Schema: schema, Name: table},
	}, nil
}

func (c *pgProspectiveMCPClient) LoadPlanEstimate(context.Context, spec.Statement) (*spec.ImpactEstimate, error) {
	c.planCalls++
	rows := int64(100000)
	ratio := 1.0
	return &spec.ImpactEstimate{
		EstimatedRows:  &rows,
		EstimatedRatio: &ratio,
		RiskLevel:      spec.ImpactRiskHigh,
		Confidence:     spec.ImpactConfidenceHigh,
		Source:         spec.ImpactSourcePlan,
		ReasonCodes:    []string{"planner_estimate"},
	}, nil
}

func findMCPStatementFinding(statements []any, idx int, ruleID string) (map[string]any, bool) {
	stmt := statements[idx].(map[string]any)
	findings, _ := stmt["findings"].([]any)
	for _, item := range findings {
		f := item.(map[string]any)
		if f["rule_id"] == ruleID {
			return f, true
		}
	}
	return nil, false
}

func mcpFindingMetadata(f map[string]any) map[string]any {
	meta, _ := f["metadata"].(map[string]any)
	return meta
}

func mcpFindingStatementIndex(f map[string]any) int {
	raw, exists := f["statement_index"]
	if !exists {
		return 0 // statement_index uses json:",omitempty" so index 0 is omitted.
	}
	num, ok := raw.(float64)
	if !ok {
		return -1
	}
	return int(num)
}

func assertNoPGProspectiveMCPJSONLeak(t *testing.T, rawJSON string) {
	t.Helper()
	for _, token := range []string{
		`"prospective"`,
		`"Prospective"`,
		"pg_prospective_columns_known",
		"PGProspectiveColumnsKnown",
		"pg_prospective_drop_dep_risk",
		"PGProspectiveDropDepRisk",
		"pg_target_stale",
		"PGTargetStale",
		"pg_table_temporary",
		"PGTableTemporary",
		"pg_drop_cascade",
		"PGDropCascade",
		"pg_partition_target",
		"PGPartitionTarget",
		"pg_target_catalog_qualified",
		"PGTargetCatalogQualified",
		"pg_foreign_key",
		"PGForeignKey",
		"pg_drop_schemas",
		"PGDropSchemas",
		"pg_drop_relations",
		"PGDropRelations",
	} {
		if strings.Contains(rawJSON, token) {
			t.Fatalf("MCP structured output leaked internal marker %q:\n%s", token, rawJSON)
		}
	}
	var decoded any
	if err := json.Unmarshal([]byte(rawJSON), &decoded); err != nil {
		t.Fatalf("decode MCP JSON: %v", err)
	}
	forbiddenKeys := map[string]struct{}{
		"prospective":                  {},
		"pg_prospective_columns_known": {},
		"pgprospectivecolumnsknown":    {},
		"pg_prospective_drop_dep_risk": {},
		"pgprospectivedropdeprisk":     {},
		"pg_target_stale":              {},
		"pgtargetstale":                {},
		"pg_table_temporary":           {},
		"pgtabletemporary":             {},
		"pg_drop_cascade":              {},
		"pgdropcascade":                {},
		"pg_partition_target":          {},
		"pgpartitiontarget":            {},
		"pg_target_catalog_qualified":  {},
		"pgtargetcatalogqualified":     {},
		"pg_foreign_key":               {},
		"pgforeignkey":                 {},
		"pg_drop_schemas":              {},
		"pgdropschemas":                {},
		"pg_drop_relations":            {},
		"pgdroprelations":              {},
	}
	var walk func(any)
	walk = func(node any) {
		switch typed := node.(type) {
		case map[string]any:
			for k, v := range typed {
				if _, bad := forbiddenKeys[strings.ToLower(k)]; bad {
					t.Fatalf("MCP structured output contains internal key %q:\n%s", k, rawJSON)
				}
				walk(v)
			}
		case []any:
			for _, item := range typed {
				walk(item)
			}
		}
	}
	walk(decoded)
}

func assertNoPGProspectiveMCPTextLeak(t *testing.T, text string) {
	t.Helper()
	lower := strings.ToLower(text)
	for _, token := range []string{
		"prospective",
		"pg_prospective_columns_known",
		"pgprospectivecolumnsknown",
		"pg_prospective_drop_dep_risk",
		"pgprospectivedropdeprisk",
		"pg_target_stale",
		"pgtargetstale",
		"pg_table_temporary",
		"pgtabletemporary",
		"pg_drop_cascade",
		"pgdropcascade",
		"pg_partition_target",
		"pgpartitiontarget",
		"pg_target_catalog_qualified",
		"pgtargetcatalogqualified",
		"pg_foreign_key",
		"pgforeignkey",
		"pg_drop_schemas",
		"pgdropschemas",
		"pg_drop_relations",
		"pgdroprelations",
	} {
		if strings.Contains(lower, token) {
			t.Fatalf("MCP compact tool text leaked internal marker %q:\n%s", token, text)
		}
	}
}

func callPGProspectiveMCPAudit(t *testing.T, args map[string]any) (map[string]any, string) {
	t.Helper()
	session, err := connectClientSession(context.Background(), NewServer(Config{Version: "test"}))
	if err != nil {
		t.Fatal(err)
	}
	res, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
		Name:      "audit_sql",
		Arguments: args,
	})
	if closeErr := session.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil || res.IsError {
		t.Fatalf("result=%+v err=%v", res, err)
	}
	rawJSON := marshalAuditStructuredJSON(t, res)
	assertNoPGProspectiveMCPJSONLeak(t, rawJSON)
	assertNoPGProspectiveMCPTextLeak(t, requireAuditToolText(t, res))
	return requireAuditStructuredMap(t, res), rawJSON
}

func TestAuditSQLPGProspectiveLifecycleAndColumns(t *testing.T) {
	const batchSQL = `
CREATE TABLE orders (id BIGINT, "Email" TEXT, "Code" TEXT);
ALTER TABLE orders ADD COLUMN note TEXT;
ALTER TABLE orders RENAME COLUMN "Email" TO mail;
ALTER TABLE orders DROP COLUMN note;
CREATE INDEX idx_orders_mail ON orders (mail);
CREATE INDEX idx_orders_code_ok ON orders ("Code");
CREATE INDEX idx_orders_code_case ON orders (code);
CREATE INDEX idx_orders_missing ON orders (missing_col);
ALTER TABLE orders ADD CONSTRAINT orders_pkey PRIMARY KEY (id);
INSERT INTO orders (id, mail, "Code") VALUES (1, 'a@example.com', 'A1');
DROP TABLE orders;
INSERT INTO orders (id, mail, "Code") VALUES (2, 'b@example.com', 'A2');
`

	for _, mode := range []string{"offline", "online_mock_provider"} {
		t.Run(mode, func(t *testing.T) {
			args := map[string]any{
				"sql":     batchSQL,
				"dialect": "postgresql",
			}
			var mockClient *pgProspectiveMCPClient
			if mode == "online_mock_provider" {
				previous := prepareMetadataAudit
				t.Cleanup(func() { prepareMetadataAudit = previous })
				mockClient = &pgProspectiveMCPClient{
					mcpMetadataAuditTestClient: &mcpMetadataAuditTestClient{
						version:       "PostgreSQL 17.7",
						detectDialect: spec.DialectPostgreSQL,
					},
					snapshots: map[string]*spec.TableSnapshot{
						"public.orders": {
							Schema: "public",
							Exists: false,
							Table:  &spec.Table{Schema: "public", Name: "orders"},
						},
					},
				}
				prepareMetadataAudit = func(context.Context, auditmeta.Request) (*auditmeta.PreparedAudit, error) {
					return &auditmeta.PreparedAudit{
						Client:        mockClient,
						Dialect:       spec.DialectPostgreSQL,
						Schema:        "public",
						DialectSource: "request",
						SchemaSource:  "request",
					}, nil
				}
				args["connection"] = map[string]any{
					"host":     "127.0.0.1",
					"user":     "auditor",
					"database": "fixture",
					"schema":   "public",
				}
			}

			body, _ := callPGProspectiveMCPAudit(t, args)
			statements := body["statements"].([]any)
			if len(statements) != 12 {
				t.Fatalf("statements = %d, want 12", len(statements))
			}
			for i, item := range statements {
				stmt := item.(map[string]any)
				gaps, _ := stmt["evidence_gaps"].([]any)
				for _, rawGap := range gaps {
					gap := rawGap.(map[string]any)
					if gap["reason_code"] == "unknown_table_state" {
						t.Fatalf("statement %d emitted unknown_table_state gap on PostgreSQL: %+v", i, gap)
					}
				}
			}
			for _, idx := range []int{1, 2, 3, 8} {
				stmt := statements[idx].(map[string]any)
				gaps, _ := stmt["evidence_gaps"].([]any)
				for _, rawGap := range gaps {
					gap := rawGap.(map[string]any)
					if gap["reason_code"] == "unproven_column_identity" || gap["reason_code"] == "unproven_column_target" {
						t.Fatalf("prospectively resolved ALTER statement %d emitted %v gap: %+v", idx, gap["reason_code"], gap)
					}
				}
			}

			if f, ok := findMCPStatementFinding(statements, 0, "ddl.table.exists.create.forbid"); ok {
				t.Fatalf("CREATE TABLE orders reported false create.forbid: %+v", f)
			}
			for _, idx := range []int{1, 2, 3, 8} {
				if f, ok := findMCPStatementFinding(statements, idx, "ddl.table.exists.alter.require"); ok {
					t.Fatalf("statement %d reported false table_does_not_exist blocker: %+v", idx, f)
				}
			}
			if f, ok := findMCPStatementFinding(statements, 1, "ddl.alter.add_column.exists.forbid"); ok {
				t.Fatalf("ADD COLUMN note reported false duplicate blocker: %+v", f)
			}
			if f, ok := findMCPStatementFinding(statements, 2, "ddl.alter.rename_column.exists.require"); ok {
				t.Fatalf("RENAME COLUMN reported false missing-source blocker: %+v", f)
			}
			if f, ok := findMCPStatementFinding(statements, 2, "ddl.alter.rename_column.target.exists.forbid"); ok {
				t.Fatalf("RENAME COLUMN reported false occupied-target blocker: %+v", f)
			}
			if f, ok := findMCPStatementFinding(statements, 3, "ddl.alter.drop_column.exists.require"); ok {
				t.Fatalf("DROP COLUMN note reported false missing-column blocker: %+v", f)
			}
			if f, ok := findMCPStatementFinding(statements, 4, "ddl.create_index.columns.exists.require"); ok {
				t.Fatalf("valid CREATE INDEX on mail reported false blocker: %+v", f)
			}
			if f, ok := findMCPStatementFinding(statements, 5, "ddl.create_index.columns.exists.require"); ok {
				t.Fatalf("valid case-exact CREATE INDEX on \"Code\" reported false blocker: %+v", f)
			}
			if f, ok := findMCPStatementFinding(statements, 6, "ddl.create_index.columns.exists.require"); !ok ||
				f["level"] != "blocker" || mcpFindingStatementIndex(f) != 6 ||
				mcpFindingMetadata(f)["column"] != "code" || mcpFindingMetadata(f)["table"] != "orders" || mcpFindingMetadata(f)["exists"] != false {
				t.Fatalf("case-mismatched CREATE INDEX on code mismatch: %+v (all=%+v)", f, statements[6])
			}
			if f, ok := findMCPStatementFinding(statements, 7, "ddl.create_index.columns.exists.require"); !ok ||
				f["level"] != "blocker" || mcpFindingStatementIndex(f) != 7 ||
				mcpFindingMetadata(f)["column"] != "missing_col" || mcpFindingMetadata(f)["table"] != "orders" || mcpFindingMetadata(f)["exists"] != false {
				t.Fatalf("missing_col CREATE INDEX mismatch: %+v (all=%+v)", f, statements[7])
			}
			if f, ok := findMCPStatementFinding(statements, 8, "ddl.table.primary_key.bigint.require"); ok {
				t.Fatalf("ADD PRIMARY KEY (id) reported false BIGINT PK blocker: %+v", f)
			}
			if f, ok := findMCPStatementFinding(statements, 9, "dml.table.exists.require"); ok {
				t.Fatalf("pre-DROP INSERT reported false missing-table blocker: %+v", f)
			}
			if f, ok := findMCPStatementFinding(statements, 11, "dml.table.exists.require"); !ok ||
				f["level"] != "blocker" || mcpFindingStatementIndex(f) != 11 ||
				mcpFindingMetadata(f)["table"] != "orders" || mcpFindingMetadata(f)["exists"] != false {
				t.Fatalf("post-DROP INSERT dml.table.exists.require mismatch: %+v (all=%+v)", f, statements[11])
			}
			if mockClient != nil {
				if !mockClient.closed {
					t.Fatal("expected metadata client to be closed")
				}
				if !slices.Contains(mockClient.snapshotCalls, "public.orders") {
					t.Fatalf("expected public.orders snapshot lookup, got %v", mockClient.snapshotCalls)
				}
				if mockClient.planCalls != 0 {
					t.Fatalf("expected zero planner calls on prospective DML, got %d", mockClient.planCalls)
				}
			}
		})
	}

	t.Run("online_prospective_update_and_delete_skip_planner", func(t *testing.T) {
		previous := prepareMetadataAudit
		t.Cleanup(func() { prepareMetadataAudit = previous })
		mockClient := &pgProspectiveMCPClient{
			mcpMetadataAuditTestClient: &mcpMetadataAuditTestClient{
				version:       "PostgreSQL 17.7",
				detectDialect: spec.DialectPostgreSQL,
			},
			snapshots: map[string]*spec.TableSnapshot{
				"public.orders": {
					Schema: "public",
					Exists: false,
					Table:  &spec.Table{Schema: "public", Name: "orders"},
				},
			},
		}
		prepareMetadataAudit = func(context.Context, auditmeta.Request) (*auditmeta.PreparedAudit, error) {
			return &auditmeta.PreparedAudit{
				Client:        mockClient,
				Dialect:       spec.DialectPostgreSQL,
				Schema:        "public",
				DialectSource: "request",
				SchemaSource:  "request",
			}, nil
		}

		body, _ := callPGProspectiveMCPAudit(t, map[string]any{
			"sql": `
CREATE TABLE orders (id BIGINT PRIMARY KEY, note TEXT);
UPDATE orders SET note = 'updated' WHERE id = 1;
DELETE FROM orders WHERE id = 1;
`,
			"dialect": "postgresql",
			"connection": map[string]any{
				"host":     "127.0.0.1",
				"user":     "auditor",
				"database": "fixture",
				"schema":   "public",
			},
		})
		if !mockClient.closed {
			t.Fatal("expected metadata client to be closed")
		}
		if mockClient.planCalls != 0 {
			t.Fatalf("expected zero planner calls on prospective UPDATE/DELETE, got %d", mockClient.planCalls)
		}
		statements := body["statements"].([]any)
		if len(statements) != 3 {
			t.Fatalf("statements = %d, want 3", len(statements))
		}
		for _, idx := range []int{1, 2} {
			stmt := statements[idx].(map[string]any)
			impact, ok := stmt["impact"].(map[string]any)
			if !ok || impact["source"] != "shape" {
				t.Fatalf("statement %d expected impact.source=shape, got %+v", idx, stmt["impact"])
			}
			if f, ok := findMCPStatementFinding(statements, idx, "dml.table.exists.require"); ok {
				t.Fatalf("statement %d reported false dml.table.exists.require: %+v", idx, f)
			}
		}
	})

	t.Run("online_drop_then_recreate_preexisting", func(t *testing.T) {
		previous := prepareMetadataAudit
		t.Cleanup(func() { prepareMetadataAudit = previous })
		var activeClient *pgProspectiveMCPClient
		newSeededClient := func() *pgProspectiveMCPClient {
			return &pgProspectiveMCPClient{
				mcpMetadataAuditTestClient: &mcpMetadataAuditTestClient{
					version:       "PostgreSQL 17.7",
					detectDialect: spec.DialectPostgreSQL,
				},
				snapshots: map[string]*spec.TableSnapshot{
					"public.legacy_orders": {
						Schema: "public",
						Exists: true,
						Table:  &spec.Table{Schema: "public", Name: "legacy_orders"},
					},
				},
			}
		}
		prepareMetadataAudit = func(context.Context, auditmeta.Request) (*auditmeta.PreparedAudit, error) {
			activeClient = newSeededClient()
			return &auditmeta.PreparedAudit{
				Client:        activeClient,
				Dialect:       spec.DialectPostgreSQL,
				Schema:        "public",
				DialectSource: "request",
				SchemaSource:  "request",
			}, nil
		}

		conn := map[string]any{
			"host":     "127.0.0.1",
			"user":     "auditor",
			"database": "fixture",
			"schema":   "public",
		}

		// Positive pre-batch control: standalone CREATE TABLE must fire
		// ddl.table.exists.create.forbid against the seeded existing table.
		ctrlBody, _ := callPGProspectiveMCPAudit(t, map[string]any{
			"sql":        "CREATE TABLE legacy_orders (id BIGINT PRIMARY KEY);",
			"dialect":    "postgresql",
			"connection": conn,
		})
		if activeClient == nil || !activeClient.closed || !slices.Contains(activeClient.snapshotCalls, "public.legacy_orders") {
			t.Fatalf("control expected closed client with public.legacy_orders lookup, got %+v", activeClient)
		}
		ctrlStatements := ctrlBody["statements"].([]any)
		if len(ctrlStatements) != 1 {
			t.Fatalf("control statements = %d, want 1", len(ctrlStatements))
		}
		if f, ok := findMCPStatementFinding(ctrlStatements, 0, "ddl.table.exists.create.forbid"); !ok ||
			f["level"] != "blocker" || mcpFindingStatementIndex(f) != 0 {
			t.Fatalf("standalone CREATE TABLE control missing ddl.table.exists.create.forbid blocker: %+v", ctrlStatements[0])
		}

		// Recreate batch: DROP -> CREATE suppresses ddl.table.exists.create.forbid.
		activeClient = nil
		body, _ := callPGProspectiveMCPAudit(t, map[string]any{
			"sql":        "DROP TABLE legacy_orders; CREATE TABLE legacy_orders (id BIGINT PRIMARY KEY);",
			"dialect":    "postgresql",
			"connection": conn,
		})
		if activeClient == nil || !activeClient.closed || !slices.Contains(activeClient.snapshotCalls, "public.legacy_orders") {
			t.Fatalf("recreate expected closed client with public.legacy_orders lookup, got %+v", activeClient)
		}
		statements := body["statements"].([]any)
		if len(statements) != 2 {
			t.Fatalf("statements = %d, want 2", len(statements))
		}
		if f, ok := findMCPStatementFinding(statements, 1, "ddl.table.exists.create.forbid"); ok {
			t.Fatalf("DROP -> CREATE reported false create.forbid: %+v", f)
		}
	})

	t.Run("bounded_positive_gap_control", func(t *testing.T) {
		previous := prepareMetadataAudit
		t.Cleanup(func() { prepareMetadataAudit = previous })
		mockClient := &pgProspectiveMCPClient{
			mcpMetadataAuditTestClient: &mcpMetadataAuditTestClient{
				version:       "PostgreSQL 17.7",
				detectDialect: spec.DialectPostgreSQL,
			},
			snapshots: map[string]*spec.TableSnapshot{
				"public.t": {
					Schema: "public",
					Exists: false,
					Table:  &spec.Table{Schema: "public", Name: "t"},
				},
			},
		}
		prepareMetadataAudit = func(context.Context, auditmeta.Request) (*auditmeta.PreparedAudit, error) {
			return &auditmeta.PreparedAudit{
				Client:        mockClient,
				Dialect:       spec.DialectPostgreSQL,
				Schema:        "public",
				DialectSource: "request",
				SchemaSource:  "request",
			}, nil
		}

		body, rawJSON := callPGProspectiveMCPAudit(t, map[string]any{
			"sql":     "CREATE TABLE public.t (id INT); ALTER TABLE IF EXISTS public.t ADD COLUMN x INT;",
			"dialect": "postgresql",
			"connection": map[string]any{
				"host":     "127.0.0.1",
				"user":     "auditor",
				"database": "fixture",
				"schema":   "public",
			},
		})
		if !mockClient.closed {
			t.Fatal("expected metadata client to be closed")
		}
		statements := body["statements"].([]any)
		if len(statements) != 2 {
			t.Fatalf("statements = %d, want 2", len(statements))
		}
		stmt := statements[1].(map[string]any)
		gaps, _ := stmt["evidence_gaps"].([]any)
		hasRelGap, hasColGap := false, false
		for _, rawGap := range gaps {
			gap := rawGap.(map[string]any)
			switch gap["reason_code"] {
			case "unproven_alter_table_relation":
				hasRelGap = true
			case "unproven_column_identity":
				hasColGap = true
			case "unknown_table_state":
				t.Fatalf("unexpected unknown_table_state gap on PostgreSQL: %+v", gap)
			}
		}
		if !hasRelGap || !hasColGap {
			t.Fatalf("ALTER TABLE IF EXISTS positive gap control must serialize unproven_alter_table_relation and unproven_column_identity gaps, got %+v\nraw=%s", gaps, rawJSON)
		}
	})
}
