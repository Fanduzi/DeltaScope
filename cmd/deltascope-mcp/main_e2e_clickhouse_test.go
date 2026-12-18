//go:build e2e

// Package main verifies Docker-backed MCP metadata-aware end-to-end behavior for ClickHouse.
package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestRunServesMetadataAwareAuditOverRealClickHouse(t *testing.T) {
	ctx := context.Background()

	t.Run("direct_connection_metadata_rules", func(t *testing.T) {
		cmd := createMCPServerCommand(t)
		client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "test-client", Version: "v0.0.1"}, nil)
		session, err := client.Connect(ctx, &sdkmcp.CommandTransport{Command: cmd}, nil)
		if err != nil {
			t.Fatalf("connect stdio mcp server: %v", err)
		}
		t.Cleanup(func() { _ = session.Close() })

		// Duplicate CREATE TABLE on analytics.events
		res, err := session.CallTool(ctx, &sdkmcp.CallToolParams{
			Name: "audit_sql",
			Arguments: map[string]any{
				"sql":     "CREATE TABLE analytics.events (event_id UInt64 COMMENT 'id') ENGINE = MergeTree() ORDER BY event_id COMMENT 'dup';",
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
		if err != nil {
			t.Fatalf("call audit_sql over stdio: %v", err)
		}
		if res == nil || res.IsError {
			t.Fatalf("expected successful tool result, got %#v", res)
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

		// Case-sensitive missing column on analytics.Events
		colRes, err := session.CallTool(ctx, &sdkmcp.CallToolParams{
			Name: "audit_sql",
			Arguments: map[string]any{
				"sql":     "ALTER TABLE analytics.Events DROP COLUMN eventid;",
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
		if err != nil || colRes == nil || colRes.IsError {
			t.Fatalf("call audit_sql drop wrong-case col: err=%v res=%#v", err, colRes)
		}
		assertClickHouseMCPFinding(t, colRes.StructuredContent.(map[string]any), "ddl.ch.alter.column.exists.require")

		// Unknown cluster + missing distributed local table
		distRes, err := session.CallTool(ctx, &sdkmcp.CallToolParams{
			Name: "audit_sql",
			Arguments: map[string]any{
				"sql":     "CREATE TABLE analytics.dist_bad (event_id UInt64 COMMENT 'id') ENGINE = Distributed(ghost_cluster, analytics, missing_local, rand()) COMMENT 'bad';",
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
				"sql":            "ALTER TABLE analytics.Events ADD COLUMN EventID UInt64 COMMENT 'dup';",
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
