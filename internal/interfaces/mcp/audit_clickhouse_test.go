// Package mcpapi verifies ClickHouse MCP audit_sql and rule catalog behavior.
package mcpapi

import (
	"context"
	"strings"
	"testing"

	auditmeta "github.com/Fanduzi/DeltaScope/internal/application/auditmeta"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func TestMCPAuditSQLClickHouseOfflineAndRuleDiscovery(t *testing.T) {
	t.Parallel()

	session := newRuleToolSession(t)
	result := callRuleTool(t, session, "audit_sql", map[string]any{
		"sql":     "CREATE TABLE analytics.events (id UInt64) ENGINE = MergeTree();",
		"dialect": "clickhouse",
	})
	body := requireStructuredMap(t, result)
	if body["verdict"] != "reject" {
		t.Fatalf("expected reject verdict, got %#v", body["verdict"])
	}
	text := requireToolText(t, result)
	if !strings.Contains(text, "ddl.ch.table.order_by.require") {
		t.Fatalf("expected ddl.ch.table.order_by.require in MCP text, got %s", text)
	}

	descResult := callRuleTool(t, session, "describe_rule", map[string]any{
		"rule_id": "ddl.ch.table.order_by.require",
	})
	descBody := requireStructuredMap(t, descResult)
	if descBody["rule_id"] != "ddl.ch.table.order_by.require" {
		t.Fatalf("unexpected describe_rule response: %#v", descBody)
	}
}

type clickhouseTestClient struct {
	version  string
	snapshot *spec.TableSnapshot
}

func (c *clickhouseTestClient) LoadInstanceFacts(context.Context, spec.Dialect, string) (*spec.InstanceFacts, error) {
	return &spec.InstanceFacts{Version: c.version}, nil
}

func (c *clickhouseTestClient) LoadTableSnapshot(context.Context, spec.Dialect, string, string) (*spec.TableSnapshot, error) {
	return c.snapshot, nil
}

func (c *clickhouseTestClient) DetectDialect(context.Context) (spec.Dialect, error) {
	return spec.DialectClickHouse, nil
}

func (c *clickhouseTestClient) FindSchemasForTable(context.Context, string) ([]string, error) {
	return []string{"analytics"}, nil
}

func (c *clickhouseTestClient) Close() error { return nil }

func TestMCPAuditSQLClickHouseMetadataAware(t *testing.T) {
	prev := prepareMetadataAudit
	t.Cleanup(func() { prepareMetadataAudit = prev })

	prepareMetadataAudit = func(_ context.Context, req auditmeta.Request) (*auditmeta.PreparedAudit, error) {
		if req.RequestedDialect != spec.DialectClickHouse || req.Connection.Dialect != spec.DialectClickHouse {
			t.Fatalf("unexpected clickhouse prepare request: %+v", req)
		}
		client := &clickhouseTestClient{
			version: "ClickHouse 26.8.1.42",
			snapshot: &spec.TableSnapshot{
				Schema: "analytics",
				Exists: true,
				ClickHouse: &spec.ClickHouseTableSnapshot{
					Engine:       "MergeTree",
					ColumnsKnown: true,
					Columns:      map[string]spec.ClickHouseColumn{"event_id": {Name: "event_id", RawType: "UInt64"}},
				},
			},
		}
		return &auditmeta.PreparedAudit{
			Client:        client,
			Dialect:       spec.DialectClickHouse,
			Schema:        "analytics",
			DialectSource: "detected",
			SchemaSource:  "request",
		}, nil
	}

	session := newRuleToolSession(t)
	result := callRuleTool(t, session, "audit_sql", map[string]any{
		"sql":     "ALTER TABLE events ADD COLUMN event_id UInt64;",
		"dialect": "clickhouse",
		"connection": map[string]any{
			"host":    "127.0.0.1",
			"port":    9000,
			"user":    "deltascope",
			"schema":  "analytics",
			"dialect": "clickhouse",
		},
	})
	body := requireStructuredMap(t, result)
	if body["verdict"] != "reject" {
		t.Fatalf("expected reject verdict, got %#v", body["verdict"])
	}
	text := requireToolText(t, result)
	if !strings.Contains(text, "ddl.ch.alter.add_column.exists.forbid") {
		t.Fatalf("expected duplicate column blocker in MCP text, got %s", text)
	}
}
