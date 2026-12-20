//go:build e2e

// Package main verifies Docker-backed MCP metadata-aware end-to-end behavior for ClickHouse.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

func readClickHouseMCPE2EFixture(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join("..", "..", "testdata", "e2e", "clickhouse", name)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture %s: %v", path, err)
	}
	return string(data)
}

func TestRunServesMetadataAwareAuditOverRealClickHouse(t *testing.T) {
	ctx := context.Background()

	t.Run("offline_and_direct_connection_metadata_rules", func(t *testing.T) {
		cmd := createMCPServerCommand(t)
		client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "test-client", Version: "v0.0.1"}, nil)
		session, err := client.Connect(ctx, &sdkmcp.CommandTransport{Command: cmd}, nil)
		if err != nil {
			t.Fatalf("connect stdio mcp server: %v", err)
		}
		t.Cleanup(func() { _ = session.Close() })

		// Offline clean migration fixture — mode=offline, pass verdict, zero DB connection
		offlineRes, err := session.CallTool(ctx, &sdkmcp.CallToolParams{
			Name: "audit_sql",
			Arguments: map[string]any{
				"sql":     readClickHouseMCPE2EFixture(t, "01_offline_clean_migration.sql"),
				"dialect": "clickhouse",
			},
		})
		if err != nil || offlineRes == nil || offlineRes.IsError {
			t.Fatalf("call offline audit_sql: err=%v res=%#v", err, offlineRes)
		}
		offlineBody, ok := offlineRes.StructuredContent.(map[string]any)
		if !ok {
			t.Fatalf("expected structured body, got %T", offlineRes.StructuredContent)
		}
		offlineCtx, _ := offlineBody["context"].(map[string]any)
		if offlineCtx["mode"] != "offline" || offlineCtx["dialect"] != "clickhouse" || offlineBody["verdict"] != "pass" {
			t.Fatalf("unexpected offline MCP audit result: verdict=%v ctx=%#v", offlineBody["verdict"], offlineCtx)
		}

		// Live table lifecycle fixture (duplicate create + missing alter)
		res, err := session.CallTool(ctx, &sdkmcp.CallToolParams{
			Name: "audit_sql",
			Arguments: map[string]any{
				"sql":     readClickHouseMCPE2EFixture(t, "04_metadata_table_lifecycle.sql"),
				"dialect": "clickhouse",
				"connection": map[string]any{
					"host":     "127.0.0.1",
					"port":     19000,
					"user":     "deltascope",
					"password": "deltascope_pw",
					"database": "analytics",
					"dialect":  "clickhouse",
				},
			},
		})
		if err != nil || res == nil || res.IsError {
			t.Fatalf("call audit_sql over stdio: err=%v res=%#v", err, res)
		}
		body, ok := res.StructuredContent.(map[string]any)
		if !ok {
			t.Fatalf("expected structured body, got %T", res.StructuredContent)
		}
		ctxVal, ok := body["context"].(map[string]any)
		if !ok {
			t.Fatalf("expected context object, got %#v", body["context"])
		}
		if ctxVal["mode"] != "metadata-aware" || ctxVal["dialect"] != "clickhouse" || ctxVal["schema"] != "analytics" {
			t.Fatalf("unexpected audit context: %#v", ctxVal)
		}
		assertClickHouseMCPFinding(t, body, "ddl.ch.table.create.exists.forbid")
		assertClickHouseMCPFinding(t, body, "ddl.ch.table.exists.require")

		// Intentional casing errors fixture across column/table/database/cluster/distributed
		caseRes, err := session.CallTool(ctx, &sdkmcp.CallToolParams{
			Name: "audit_sql",
			Arguments: map[string]any{
				"sql":     readClickHouseMCPE2EFixture(t, "05_metadata_casing_errors.sql"),
				"dialect": "clickhouse",
				"connection": map[string]any{
					"host":     "127.0.0.1",
					"port":     19000,
					"user":     "deltascope",
					"password": "deltascope_pw",
					"database": "analytics",
					"dialect":  "clickhouse",
				},
			},
		})
		if err != nil || caseRes == nil || caseRes.IsError {
			t.Fatalf("call audit_sql casing errors: err=%v res=%#v", err, caseRes)
		}
		caseBody := caseRes.StructuredContent.(map[string]any)
		assertClickHouseMCPStmtCaseMismatch(t, caseBody, 0, "ddl.ch.alter.column.exists.require", "column", []string{"EventID"})
		assertClickHouseMCPStmtCaseMismatch(t, caseBody, 1, "ddl.ch.alter.column.exists.require", "column", []string{"TenantName"})
		assertClickHouseMCPStmtCaseMismatch(t, caseBody, 2, "ddl.ch.table.exists.require", "table", []string{"Events", "events"})
		assertClickHouseMCPStmtCaseMismatch(t, caseBody, 3, "ddl.ch.table.exists.require", "database", []string{"analytics"})
		assertClickHouseMCPStmtCaseMismatch(t, caseBody, 4, "ddl.ch.cluster.exists.require", "cluster", []string{"prod_cluster"})
		assertClickHouseMCPStmtCaseMismatch(t, caseBody, 5, "ddl.ch.distributed.local_table.exists.require", "local_table", []string{"Events", "events"})

		// Unknown cluster + missing distributed local table
		distRes, err := session.CallTool(ctx, &sdkmcp.CallToolParams{
			Name: "audit_sql",
			Arguments: map[string]any{
				"sql":     readClickHouseMCPE2EFixture(t, "07_metadata_cluster_and_distributed_bad.sql"),
				"dialect": "clickhouse",
				"connection": map[string]any{
					"host":     "127.0.0.1",
					"port":     19000,
					"user":     "deltascope",
					"password": "deltascope_pw",
					"database": "analytics",
					"dialect":  "clickhouse",
				},
			},
		})
		if err != nil || distRes == nil || distRes.IsError {
			t.Fatalf("call audit_sql distributed: err=%v res=%#v", err, distRes)
		}
		distBody := distRes.StructuredContent.(map[string]any)
		assertClickHouseMCPFinding(t, distBody, "ddl.ch.cluster.exists.require")
		assertClickHouseMCPFinding(t, distBody, "ddl.ch.distributed.local_table.exists.require")

		// Capabilities & rule catalog include clickhouse
		capRes, err := session.CallTool(ctx, &sdkmcp.CallToolParams{
			Name:      "get_capabilities",
			Arguments: map[string]any{},
		})
		if err != nil || capRes == nil || capRes.IsError {
			t.Fatalf("call get_capabilities: err=%v res=%#v", err, capRes)
		}
		capBytes, _ := json.Marshal(capRes.StructuredContent)
		if !strings.Contains(string(capBytes), `"clickhouse"`) {
			t.Fatalf("expected clickhouse in MCP get_capabilities: %s", string(capBytes))
		}
	})

	t.Run("connection_ref", func(t *testing.T) {
		home := t.TempDir()
		configDir := filepath.Join(home, ".config", "deltascope")
		if err := os.MkdirAll(configDir, 0o755); err != nil {
			t.Fatalf("mkdir config dir: %v", err)
		}
		configPath := filepath.Join(configDir, "connections.yaml")
		if err := os.WriteFile(configPath, []byte(`
connections:
  ch_analytics:
    host: 127.0.0.1
    port: 19000
    user: deltascope
    database: analytics
    dialect: clickhouse
    password: deltascope_pw
`), 0o600); err != nil {
			t.Fatalf("write connections config: %v", err)
		}

		cmd := createMCPServerCommand(t)
		cmd.Env = append(cmd.Env, "HOME="+home)

		client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "test-client", Version: "v0.0.1"}, nil)
		session, err := client.Connect(ctx, &sdkmcp.CommandTransport{Command: cmd}, nil)
		if err != nil {
			t.Fatalf("connect stdio mcp server: %v", err)
		}
		t.Cleanup(func() { _ = session.Close() })

		res, err := session.CallTool(ctx, &sdkmcp.CallToolParams{
			Name: "audit_sql",
			Arguments: map[string]any{
				"sql":            readClickHouseMCPE2EFixture(t, "06_metadata_exact_case_controls.sql"),
				"connection_ref": "ch_analytics",
			},
		})
		if err != nil || res == nil || res.IsError {
			t.Fatalf("call audit_sql via connection_ref: err=%v res=%#v", err, res)
		}
		body := res.StructuredContent.(map[string]any)
		ctxVal := body["context"].(map[string]any)
		if ctxVal["mode"] != "metadata-aware" || ctxVal["dialect"] != "clickhouse" || ctxVal["metadata_source"] != "connection_ref" {
			t.Fatalf("unexpected context: %#v", ctxVal)
		}
		assertClickHouseMCPFinding(t, body, "ddl.ch.alter.add_column.exists.forbid")
	})
}

func assertClickHouseMCPFinding(t *testing.T, body map[string]any, ruleID string) {
	t.Helper()
	statements, ok := body["statements"].([]any)
	if !ok {
		t.Fatalf("expected statements array, got %#v", body["statements"])
	}
	for _, rawStatement := range statements {
		statement, ok := rawStatement.(map[string]any)
		if !ok {
			continue
		}
		findings, ok := statement["findings"].([]any)
		if !ok {
			continue
		}
		for _, rawFinding := range findings {
			finding, ok := rawFinding.(map[string]any)
			if ok && finding["rule_id"] == ruleID {
				return
			}
		}
	}
	t.Fatalf("expected MCP finding %q, got %#v", ruleID, body)
}

func assertClickHouseMCPStmtCaseMismatch(t *testing.T, body map[string]any, stmtIdx int, ruleID string, wantScope string, wantCandidates []string) {
	t.Helper()
	statements, ok := body["statements"].([]any)
	if !ok || stmtIdx >= len(statements) {
		t.Fatalf("missing statement[%d] in MCP body: %#v", stmtIdx, body)
	}
	stmt, _ := statements[stmtIdx].(map[string]any)
	findings, _ := stmt["findings"].([]any)
	for _, raw := range findings {
		f, _ := raw.(map[string]any)
		if f["rule_id"] != ruleID {
			continue
		}
		meta, _ := f["metadata"].(map[string]any)
		if meta["case_mismatch"] != true || meta["case_mismatch_scope"] != wantScope {
			t.Fatalf("statement[%d] %s: unexpected MCP case_mismatch metadata: %#v", stmtIdx, ruleID, meta)
		}
		rawCandidates, _ := meta["case_mismatch_candidates"].([]any)
		got := make([]string, 0, len(rawCandidates))
		for _, c := range rawCandidates {
			if s, ok := c.(string); ok {
				got = append(got, s)
			}
		}
		if !slices.Equal(got, wantCandidates) {
			t.Fatalf("statement[%d] %s: MCP candidates = %#v, want %#v", stmtIdx, ruleID, got, wantCandidates)
		}
		msg, _ := f["message"].(string)
		for _, c := range wantCandidates {
			if !strings.Contains(msg, fmt.Sprintf("%q", c)) {
				t.Fatalf("statement[%d] %s: expected quoted candidate %q in MCP message %q", stmtIdx, ruleID, c, msg)
			}
		}
		return
	}
	t.Fatalf("statement[%d] missing MCP finding %q in %#v", stmtIdx, ruleID, findings)
}
