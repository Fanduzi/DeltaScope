//go:build e2e

// Package main verifies Docker-backed HTTP metadata-aware end-to-end behavior for ClickHouse.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	chHTTPAuditConnectionID = "ch-http-audit"
	chHTTPPasswordEnv       = "DELTASCOPE_CH_HTTP_PASSWORD"
	chHTTPPassword          = "deltascope_pw"
)

func readClickHouseE2EFixture(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join("..", "..", "testdata", "e2e", "clickhouse", name)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture %s: %v", path, err)
	}
	return string(data)
}

func assertHTTPStmtCaseMismatch(t *testing.T, body map[string]any, stmtIdx int, ruleID string, wantScope string, wantCandidates []string) {
	t.Helper()
	statements, ok := body["statements"].([]any)
	if !ok || stmtIdx >= len(statements) {
		t.Fatalf("missing statement[%d] in body: %#v", stmtIdx, body)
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
			t.Fatalf("statement[%d] %s: unexpected case_mismatch metadata: %#v", stmtIdx, ruleID, meta)
		}
		rawCandidates, _ := meta["case_mismatch_candidates"].([]any)
		got := make([]string, 0, len(rawCandidates))
		for _, c := range rawCandidates {
			if s, ok := c.(string); ok {
				got = append(got, s)
			}
		}
		if !slices.Equal(got, wantCandidates) {
			t.Fatalf("statement[%d] %s: candidates = %#v, want %#v", stmtIdx, ruleID, got, wantCandidates)
		}
		msg, _ := f["message"].(string)
		for _, c := range wantCandidates {
			if !strings.Contains(msg, fmt.Sprintf("%q", c)) {
				t.Fatalf("statement[%d] %s: expected quoted candidate %q in message %q", stmtIdx, ruleID, c, msg)
			}
		}
		return
	}
	t.Fatalf("statement[%d] missing rule %s in findings: %#v", stmtIdx, ruleID, findings)
}

func TestRunServesMetadataAwareAuditOverRealClickHouse(t *testing.T) {
	ctx := context.Background()
	baseURL, harness := startHTTPServerClickHouse(t)

	t.Run("offline_clean_migration_fixture", func(t *testing.T) {
		body := postAuditRequest(t, ctx, baseURL, map[string]any{
			"sql":     readClickHouseE2EFixture(t, "01_offline_clean_migration.sql"),
			"dialect": "clickhouse",
		})
		contextValue := mustContext(t, body)
		if got := contextValue["mode"]; got != "offline" {
			t.Fatalf("unexpected audit mode: %#v", got)
		}
		if got := contextValue["dialect"]; got != "clickhouse" {
			t.Fatalf("unexpected dialect: %#v", got)
		}
		if got := body["verdict"]; got != "pass" {
			t.Fatalf("expected pass verdict for clean offline migration, got %#v", got)
		}
	})

	t.Run("table_lifecycle_fixture", func(t *testing.T) {
		body := postAuditRequest(t, ctx, baseURL, map[string]any{
			"sql":           readClickHouseE2EFixture(t, "04_metadata_table_lifecycle.sql"),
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
		assertFindingPresent(t, body, "ddl.ch.table.exists.require")
	})

	t.Run("casing_errors_fixture", func(t *testing.T) {
		body := postAuditRequest(t, ctx, baseURL, map[string]any{
			"sql":           readClickHouseE2EFixture(t, "05_metadata_casing_errors.sql"),
			"connection_id": chHTTPAuditConnectionID,
		})
		assertHTTPStmtCaseMismatch(t, body, 0, "ddl.ch.alter.column.exists.require", "column", []string{"EventID"})
		assertHTTPStmtCaseMismatch(t, body, 1, "ddl.ch.alter.column.exists.require", "column", []string{"TenantName"})
		assertHTTPStmtCaseMismatch(t, body, 2, "ddl.ch.table.exists.require", "table", []string{"Events", "events"})
		assertHTTPStmtCaseMismatch(t, body, 3, "ddl.ch.table.exists.require", "database", []string{"analytics"})
		assertHTTPStmtCaseMismatch(t, body, 4, "ddl.ch.cluster.exists.require", "cluster", []string{"prod_cluster"})
		assertHTTPStmtCaseMismatch(t, body, 5, "ddl.ch.distributed.local_table.exists.require", "local_table", []string{"Events", "events"})
	})

	t.Run("exact_case_duplicate_control_fixture", func(t *testing.T) {
		body := postAuditRequest(t, ctx, baseURL, map[string]any{
			"sql":           readClickHouseE2EFixture(t, "06_metadata_exact_case_controls.sql"),
			"connection_id": chHTTPAuditConnectionID,
		})
		assertFindingPresent(t, body, "ddl.ch.alter.add_column.exists.forbid")
	})

	t.Run("unknown_cluster_and_missing_distributed_local_table", func(t *testing.T) {
		body := postAuditRequest(t, ctx, baseURL, map[string]any{
			"sql":           readClickHouseE2EFixture(t, "07_metadata_cluster_and_distributed_bad.sql"),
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
		qaPayload, _ := json.Marshal(map[string]any{
			"sql":     readClickHouseE2EFixture(t, "11_query_access_read.sql"),
			"dialect": "clickhouse",
		})
		qaReq, err := http.NewRequestWithContext(
			ctx,
			http.MethodPost,
			baseURL+"/v1/query-access/analyze",
			bytes.NewReader(qaPayload),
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
