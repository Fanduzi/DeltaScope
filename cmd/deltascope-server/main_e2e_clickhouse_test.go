//go:build e2e

// Package main verifies Docker-backed HTTP metadata-aware end-to-end behavior for ClickHouse.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

const (
	chHTTPAuditConnectionID = "ch-http-audit"
	chHTTPPasswordEnv       = "DELTASCOPE_CH_HTTP_PASSWORD"
	chHTTPPassword          = "deltascope_pw"
)

func TestRunServesMetadataAwareAuditOverRealClickHouse(t *testing.T) {
	ctx := context.Background()
	baseURL, harness := startHTTPServerClickHouse(t)

	t.Run("duplicate_create_table", func(t *testing.T) {
		body := postAuditRequest(t, ctx, baseURL, map[string]any{
			"sql":           "CREATE TABLE analytics.events (event_id UInt64 COMMENT 'id') ENGINE = MergeTree() ORDER BY event_id COMMENT 'dup';",
			"connection_id": chHTTPAuditConnectionID,
		})
		assertHTTPAuditNoCredentialLeak(t, harness, body, "127.0.0.1:19000", chHTTPPassword)

		contextValue := mustContext(t, body)
		if got := contextValue["mode"]; got != "metadata-aware" {
			t.Fatalf("unexpected audit mode: %#v", got)
		}
		if got := contextValue["dialect"]; got != "clickhouse" {
			t.Fatalf("unexpected dialect: %#v", got)
		}
		if got := contextValue["schema"]; got != "analytics" {
			t.Fatalf("unexpected schema: %#v", got)
		}
		if got := contextValue["metadata_source"]; got != "registry" {
			t.Fatalf("unexpected metadata source: %#v", got)
		}
		assertFindingPresent(t, body, "ddl.ch.table.create.exists.forbid")
	})

	t.Run("case_sensitive_duplicate_column", func(t *testing.T) {
		body := postAuditRequest(t, ctx, baseURL, map[string]any{
			"sql":           "ALTER TABLE analytics.Events ADD COLUMN EventID UInt64 COMMENT 'dup';",
			"connection_id": chHTTPAuditConnectionID,
		})
		assertFindingPresent(t, body, "ddl.ch.alter.add_column.exists.forbid")
	})

	t.Run("unknown_cluster_and_missing_distributed_local_table", func(t *testing.T) {
		body := postAuditRequest(t, ctx, baseURL, map[string]any{
			"sql":           "CREATE TABLE analytics.events_dist_bad (event_id UInt64 COMMENT 'id') ENGINE = Distributed(ghost_cluster, analytics, missing_local, rand()) COMMENT 'bad';",
			"connection_id": chHTTPAuditConnectionID,
		})
		assertFindingPresent(t, body, "ddl.ch.cluster.exists.require")
		assertFindingPresent(t, body, "ddl.ch.distributed.local_table.exists.require")
	})

	t.Run("capabilities_and_offline_query_access", func(t *testing.T) {
		capReq, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/v1/capabilities", nil)
		if err != nil {
			t.Fatalf("new capabilities request: %v", err)
		}
		capResp, err := http.DefaultClient.Do(capReq)
		if err != nil {
			t.Fatalf("get capabilities: %v", err)
		}
		defer capResp.Body.Close()
		if capResp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 for /v1/capabilities, got %d", capResp.StatusCode)
		}
		var capBody map[string]any
		if err := json.NewDecoder(capResp.Body).Decode(&capBody); err != nil {
			t.Fatalf("decode capabilities: %v", err)
		}
		rawCap, _ := json.Marshal(capBody)
		if !strings.Contains(string(rawCap), `"clickhouse"`) {
			t.Fatalf("expected clickhouse in /v1/capabilities: %s", string(rawCap))
		}

		// Offline ClickHouse Query Access succeeds.
		qaReq, err := http.NewRequestWithContext(
			ctx,
			http.MethodPost,
			baseURL+"/v1/query-access/analyze",
			bytes.NewBufferString(`{"sql":"SELECT EventID, TenantName FROM analytics.Events WHERE TenantName = 'acme'","dialect":"clickhouse"}`),
		)
		if err != nil {
			t.Fatalf("new QA request: %v", err)
		}
		qaReq.Header.Set("Content-Type", "application/json")
		qaResp, err := http.DefaultClient.Do(qaReq)
		if err != nil {
			t.Fatalf("post offline QA: %v", err)
		}
		defer qaResp.Body.Close()
		if qaResp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 for offline ClickHouse QA, got %d", qaResp.StatusCode)
		}
		var qaBody map[string]any
		if err := json.NewDecoder(qaResp.Body).Decode(&qaBody); err != nil {
			t.Fatalf("decode QA response: %v", err)
		}
		if qaBody["admission"] != "admissible" {
			t.Fatalf("expected admissible, got %#v", qaBody)
		}

		// Online ClickHouse Query Access fails closed cleanly.
		onlineQAReq, err := http.NewRequestWithContext(
			ctx,
			http.MethodPost,
			baseURL+"/v1/query-access/analyze",
			bytes.NewBufferString(fmt.Sprintf(`{"sql":"SELECT EventID FROM analytics.Events","connection_id":%q}`, chHTTPAuditConnectionID)),
		)
		if err != nil {
			t.Fatalf("new online QA request: %v", err)
		}
		onlineQAReq.Header.Set("Content-Type", "application/json")
		onlineQAResp, err := http.DefaultClient.Do(onlineQAReq)
		if err != nil {
			t.Fatalf("post online QA: %v", err)
		}
		defer onlineQAResp.Body.Close()
		if onlineQAResp.StatusCode == http.StatusOK {
			t.Fatalf("expected online ClickHouse QA to fail closed, got 200")
		}
	})
}

func startHTTPServerClickHouse(t *testing.T) (string, *httpServerHarness) {
	t.Helper()
	t.Setenv(chHTTPPasswordEnv, chHTTPPassword)
	config := fmt.Sprintf(`metadata:
  connections:
    - id: %s
      dialect: clickhouse
      host: 127.0.0.1
      port: 19000
      user: deltascope
      password_env: %s
      database: analytics
      purposes: [audit, query_access]
`, chHTTPAuditConnectionID, chHTTPPasswordEnv)
	return startHTTPServerWithRuntimeConfig(t, config)
}
