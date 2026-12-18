// Package httpapi verifies HTTP request binding and response mapping.
package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	appaudit "github.com/Fanduzi/DeltaScope/internal/application/audit"
	auditmeta "github.com/Fanduzi/DeltaScope/internal/application/auditmeta"
	"github.com/Fanduzi/DeltaScope/internal/application/online"
	"github.com/Fanduzi/DeltaScope/internal/domain/policy"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
	"github.com/Fanduzi/DeltaScope/internal/infrastructure/runtimeconfig"
	"github.com/Fanduzi/DeltaScope/pkg/deltascope"
	"github.com/gin-gonic/gin"
	"golang.org/x/time/rate"
)

type fakeMetadataClient struct{}

func (c *fakeMetadataClient) LoadInstanceFacts(ctx context.Context, dialect spec.Dialect, schema string) (*deltascope.InstanceFacts, error) {
	return &deltascope.InstanceFacts{}, nil
}
func (c *fakeMetadataClient) LoadTableSnapshot(ctx context.Context, dialect spec.Dialect, schema string, table string) (*deltascope.TableSnapshot, error) {
	return &deltascope.TableSnapshot{Options: map[string]string{"cache_status": "disable"}}, nil
}
func (c *fakeMetadataClient) DetectDialect(ctx context.Context) (spec.Dialect, error) {
	return spec.DialectMySQL, nil
}
func (c *fakeMetadataClient) FindSchemasForTable(ctx context.Context, table string) ([]string, error) {
	return []string{"app"}, nil
}
func (c *fakeMetadataClient) Close() error { return nil }

func TestHandlerHealthz(t *testing.T) {
	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if rec.Body.String() == "" {
		t.Fatalf("expected health body")
	}
}

func TestHandlerVersion(t *testing.T) {
	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/version", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte("test-build")) {
		t.Fatalf("expected version payload, got %q", rec.Body.String())
	}
}

func TestHandlerRulesListReturnsCatalogJSON(t *testing.T) {
	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/v1/rules", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	rules, ok := payload["rules"].([]any)
	if !ok || len(rules) == 0 {
		t.Fatalf("expected non-empty rules array, got %#v", payload["rules"])
	}
	if count, ok := payload["count"].(float64); !ok || int(count) != len(rules) {
		t.Fatalf("expected count to match rules length, got %#v", payload["count"])
	}
	firstRule, ok := rules[0].(map[string]any)
	if !ok || firstRule["rule_id"] == "" {
		t.Fatalf("expected first rule object with rule_id, got %#v", rules[0])
	}
}

func TestHandlerRulesSearchFiltersByQuery(t *testing.T) {
	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/v1/rules?query=where", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if payload["query"] != "where" {
		t.Fatalf("expected query echo, got %#v", payload["query"])
	}
	rules, ok := payload["rules"].([]any)
	if !ok || len(rules) == 0 {
		t.Fatalf("expected filtered rules array, got %#v", payload["rules"])
	}
	for _, item := range rules {
		ruleValue, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("expected rule object, got %#v", item)
		}
		text := strings.ToLower(ruleValue["rule_id"].(string) + " " + ruleValue["summary"].(string) + " " + ruleValue["description"].(string))
		if !strings.Contains(text, "where") {
			t.Fatalf("expected filtered rule to match query, got %#v", ruleValue)
		}
	}
}

func TestHandlerRuleShowReturnsOneRule(t *testing.T) {
	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/v1/rules/dml.where.require", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if payload["rule_id"] != "dml.where.require" {
		t.Fatalf("expected requested rule_id, got %#v", payload["rule_id"])
	}
	if payload["summary"] == "" {
		t.Fatalf("expected rule summary, got %#v", payload)
	}
}

func TestHandlerRuleShowReturnsNotFoundForUnknownRule(t *testing.T) {
	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/v1/rules/not.real.rule", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d: %s", rec.Code, rec.Body.String())
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte(`"not_found"`)) {
		t.Fatalf("expected not_found error code, got %q", rec.Body.String())
	}
}

func TestHandlerCapabilitiesReturnsSurfaceSummary(t *testing.T) {
	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/v1/capabilities", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if payload["transport"] != "http" {
		t.Fatalf("expected http transport, got %#v", payload["transport"])
	}
	endpoints, ok := payload["endpoints"].([]any)
	if !ok || len(endpoints) == 0 {
		t.Fatalf("expected endpoints array, got %#v", payload["endpoints"])
	}
	expected := map[string]bool{
		"POST /v1/audit":          false,
		"GET /v1/rules":           false,
		"GET /v1/rules/{rule_id}": false,
		"GET /v1/capabilities":    false,
	}
	for _, item := range endpoints {
		value, ok := item.(string)
		if ok {
			if _, exists := expected[value]; exists {
				expected[value] = true
			}
		}
	}
	for endpoint, seen := range expected {
		if !seen {
			t.Fatalf("expected endpoint %q in capabilities payload, got %#v", endpoint, endpoints)
		}
	}
	dialects, ok := payload["dialects"].([]any)
	if !ok {
		t.Fatalf("expected dialects array, got %#v", payload["dialects"])
	}
	foundPostgreSQL := false
	foundClickHouse := false
	for _, item := range dialects {
		if item == "postgresql" {
			foundPostgreSQL = true
		}
		if item == "clickhouse" {
			foundClickHouse = true
		}
	}
	if !foundPostgreSQL {
		t.Fatalf("expected capabilities payload to include postgresql, got %#v", dialects)
	}
	if !foundClickHouse {
		t.Fatalf("expected capabilities payload to include clickhouse, got %#v", dialects)
	}
	structuredErrors, ok := payload["structured_errors"].([]any)
	if !ok {
		t.Fatalf("expected structured_errors array, got %#v", payload["structured_errors"])
	}
	foundIdentityError := false
	foundAuthenticationError := false
	for _, item := range structuredErrors {
		if item == "identity_error" {
			foundIdentityError = true
		}
		if item == "authentication_failed" {
			foundAuthenticationError = true
		}
	}
	if !foundIdentityError {
		t.Fatalf("expected capabilities payload to include identity_error, got %#v", structuredErrors)
	}
	if !foundAuthenticationError {
		t.Fatalf("expected capabilities payload to include authentication_failed, got %#v", structuredErrors)
	}
}

func TestHandlerAuditReturnsJSONResult(t *testing.T) {
	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(`{"sql":"delete from users","dialect":"mysql"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if payload["verdict"] == "" {
		t.Fatalf("expected verdict in response, got %+v", payload)
	}
	if _, ok := payload["fail_on_triggered"]; ok {
		t.Fatalf("HTTP Result JSON must not include fail_on_triggered, got %+v", payload["fail_on_triggered"])
	}
	contextValue, ok := payload["context"].(map[string]any)
	if !ok {
		t.Fatalf("expected context object, got %#v", payload["context"])
	}
	if contextValue["mode"] != "offline" {
		t.Fatalf("expected offline mode, got %#v", contextValue["mode"])
	}
	statements, ok := payload["statements"].([]any)
	if !ok || len(statements) == 0 {
		t.Fatalf("expected statements array, got %#v", payload["statements"])
	}
	statement, ok := statements[0].(map[string]any)
	if !ok {
		t.Fatalf("expected first statement object, got %#v", statements[0])
	}
	impact, ok := statement["impact"].(map[string]any)
	if !ok {
		t.Fatalf("expected statement impact object, got %#v", statement["impact"])
	}
	if impact["risk_level"] != "high" {
		t.Fatalf("expected high risk level, got %#v", impact["risk_level"])
	}
	if impact["confidence"] != "high" {
		t.Fatalf("expected high confidence, got %#v", impact["confidence"])
	}
	if impact["source"] != "shape" {
		t.Fatalf("expected shape source, got %#v", impact["source"])
	}
	if ratio, ok := impact["estimated_ratio"].(float64); !ok || ratio != 1 {
		t.Fatalf("expected estimated_ratio 1, got %#v", impact["estimated_ratio"])
	}
	reasonCodes, ok := impact["reason_codes"].([]any)
	if !ok || len(reasonCodes) != 1 || reasonCodes[0] != "missing_where" {
		t.Fatalf("expected missing_where reason code, got %#v", impact["reason_codes"])
	}
}

func TestHandlerAuditDenylistChecksEveryMultiTargetDrop(t *testing.T) {
	t.Parallel()

	configPath := filepath.Join(t.TempDir(), "denylist-only.yaml")
	var builder strings.Builder
	builder.WriteString("rules:\n")
	ruleIDs := make([]string, 0, len(policy.Default().Rules))
	for id := range policy.Default().Rules {
		ruleIDs = append(ruleIDs, id)
	}
	sort.Strings(ruleIDs)
	for _, id := range ruleIDs {
		if id == "ddl.table.denylist.forbid" {
			continue
		}
		fmt.Fprintf(&builder, "  %s:\n    enabled: false\n", strconv.Quote(id))
	}
	builder.WriteString("  \"ddl.table.denylist.forbid\":\n    enabled: true\n    level: blocker\n    params:\n      tables: [sensitive]\n")
	if err := os.WriteFile(configPath, []byte(builder.String()), 0o600); err != nil {
		t.Fatalf("write denylist policy: %v", err)
	}

	handler, err := NewHandler(configPath, "test-build")
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	cases := []struct {
		name    string
		sql     string
		blocked bool
	}{
		{name: "single", sql: "DROP TABLE sensitive", blocked: true},
		{name: "second", sql: "DROP TABLE harmless, sensitive", blocked: true},
		{name: "all_allowed", sql: "DROP TABLE harmless, other", blocked: false},
		{name: "rename_source", sql: "RENAME TABLE harmless TO harmless_old, sensitive TO sensitive_old", blocked: true},
		{name: "rename_destination", sql: "RENAME TABLE harmless TO harmless_old, other TO sensitive", blocked: true},
	}
	for _, dialect := range []string{"mysql", "tidb"} {
		for _, tc := range cases {
			tc := tc
			t.Run(dialect+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				body, err := json.Marshal(map[string]any{"sql": tc.sql, "dialect": dialect})
				if err != nil {
					t.Fatalf("marshal request: %v", err)
				}
				req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBuffer(body))
				req.Header.Set("Content-Type", "application/json")
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)

				if rec.Code != http.StatusOK {
					t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
				}
				var payload map[string]any
				if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
					t.Fatalf("decode response: %v", err)
				}
				statements, ok := payload["statements"].([]any)
				if !ok || len(statements) != 1 {
					t.Fatalf("expected exactly 1 statement, got %#v", payload["statements"])
				}
				var denylist []any
				statement := statements[0].(map[string]any)
				rawFindings, _ := statement["findings"].([]any)
				for _, raw := range rawFindings {
					finding := raw.(map[string]any)
					if finding["rule_id"] == "ddl.table.denylist.forbid" {
						denylist = append(denylist, finding)
					}
				}
				wantCount := 0
				wantVerdict := "pass"
				if tc.blocked {
					wantCount = 1
					wantVerdict = "reject"
				}
				if len(denylist) != wantCount {
					t.Fatalf("expected %d denylist findings, got %#v", wantCount, statement["findings"])
				}
				if payload["verdict"] != wantVerdict {
					t.Fatalf("expected verdict %q, got %#v", wantVerdict, payload["verdict"])
				}
				if !tc.blocked {
					return
				}
				finding := denylist[0].(map[string]any)
				metadata, ok := finding["metadata"].(map[string]any)
				if !ok || metadata["table"] != "sensitive" {
					t.Fatalf("expected metadata.table sensitive, got %#v", finding["metadata"])
				}
				location, ok := finding["location"].(map[string]any)
				if !ok || location["line"] != float64(1) {
					t.Fatalf("expected line 1 location, got %#v", finding["location"])
				}
			})
		}
	}
}

func TestHandlerAuditReturnsLegacyConnectionRejection(t *testing.T) {
	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(`{"sql":"SELECT 1","connection":{"host":"localhost"}}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", rec.Code, rec.Body.String())
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte(`"invalid_request"`)) {
		t.Fatalf("expected invalid_request code, got %q", rec.Body.String())
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte("connection_id")) {
		t.Fatalf("expected hint about connection_id in message, got %q", rec.Body.String())
	}
}

func TestHandlerAuditRejectsConnectionRefAsInvalidRequest(t *testing.T) {
	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	tests := []struct {
		name    string
		payload string
	}{
		{
			name:    "connection_ref_only",
			payload: `{"sql":"SELECT 1","connection_ref":"prod_readonly"}`,
		},
		{
			name:    "connection_ref_with_connection_id",
			payload: `{"sql":"SELECT 1","connection_id":"local_mysql","connection_ref":"prod_readonly"}`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(tc.payload))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected 400, got %d: %s", rec.Code, rec.Body.String())
			}
			body := rec.Body.String()
			if bytes.Contains(rec.Body.Bytes(), []byte(`"invalid_json"`)) {
				t.Fatalf("connection_ref must not be classified as invalid_json, got %q", body)
			}
			if !bytes.Contains(rec.Body.Bytes(), []byte(`"invalid_request"`)) {
				t.Fatalf("expected invalid_request code, got %q", body)
			}
			if !strings.Contains(body, "connection_id") {
				t.Fatalf("expected message to name connection_id, got %q", body)
			}
			if !strings.Contains(body, "connection_ref") {
				t.Fatalf("expected message to name connection_ref, got %q", body)
			}
		})
	}
}

func TestHandlerAuditMalformedJSONWithConnectionRefRemainsInvalidJSON(t *testing.T) {
	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(`{"sql":"SELECT 1","connection_ref":`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", rec.Code, rec.Body.String())
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte(`"invalid_json"`)) {
		t.Fatalf("expected invalid_json for malformed JSON, got %q", rec.Body.String())
	}
	if bytes.Contains(rec.Body.Bytes(), []byte(`"invalid_request"`)) {
		t.Fatalf("malformed JSON must not be classified as invalid_request, got %q", rec.Body.String())
	}
}

func TestHandlerAuditRejectsLegacyConnectionWithCredentials(t *testing.T) {
	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(`{"sql":"SELECT 1","connection":{"host":"localhost","user":"root","password":"secret123"}}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", rec.Code, rec.Body.String())
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte(`"invalid_request"`)) {
		t.Fatalf("expected invalid_request code, got %q", rec.Body.String())
	}
	body := rec.Body.String()
	if strings.Contains(body, "secret123") {
		t.Fatalf("response must not leak password, got %q", body)
	}
}

func TestHandlerAuditConnectionNotFoundForNonexistentID(t *testing.T) {
	t.Setenv("TEST_DB_PASSWORD", "secret")
	t.Setenv("TEST_API_SECRET", "key-value")
	cfg := runtimeconfig.Config{
		HTTP: runtimeconfig.HTTPConfig{
			Auth: runtimeconfig.AuthConfig{
				Enabled: true,
				Keys:    []runtimeconfig.APIKeyConfig{{ID: "k1", SecretEnv: "TEST_API_SECRET"}},
			},
		},
		Metadata: runtimeconfig.MetadataConfig{
			Connections: []runtimeconfig.ConnectionConfig{
				{ID: "exists", Dialect: "mysql", Host: "127.0.0.1", Port: 3306, User: "root", PasswordEnv: "TEST_DB_PASSWORD", Purposes: []string{"audit"}, AllowedAPIKeyIDs: []string{"k1"}},
			},
		},
	}
	reg, err := runtimeconfig.ValidateAndBuildRegistry(cfg)
	if err != nil {
		t.Fatalf("build registry: %v", err)
	}

	handler, err := NewHandler("", "test-build", WithRegistry(reg))
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(`{"sql":"SELECT 1","connection_id":"nonexistent"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-Key", "key-value")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d: %s", rec.Code, rec.Body.String())
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte(`"connection_not_found"`)) {
		t.Fatalf("expected connection_not_found code, got %q", rec.Body.String())
	}
	body := rec.Body.String()
	if strings.Contains(body, "nonexistent") {
		t.Fatalf("response must not leak connection ID, got %q", body)
	}
}

func TestHandlerAuditMetadataAwareWithRegistryConnection(t *testing.T) {
	t.Setenv("TEST_DB_PASSWORD", "secret")
	t.Setenv("TEST_API_SECRET", "key-value")
	cfg := runtimeconfig.Config{
		HTTP: runtimeconfig.HTTPConfig{
			Auth: runtimeconfig.AuthConfig{
				Enabled: true,
				Keys:    []runtimeconfig.APIKeyConfig{{ID: "k1", SecretEnv: "TEST_API_SECRET"}},
			},
		},
		Metadata: runtimeconfig.MetadataConfig{
			Connections: []runtimeconfig.ConnectionConfig{
				{ID: "mydb", Dialect: "mysql", Host: "127.0.0.1", Port: 3306, User: "root", PasswordEnv: "TEST_DB_PASSWORD", Schema: "app", Purposes: []string{"audit"}, AllowedAPIKeyIDs: []string{"k1"}},
			},
		},
	}
	reg, err := runtimeconfig.ValidateAndBuildRegistry(cfg)
	if err != nil {
		t.Fatalf("build registry: %v", err)
	}

	previous := prepareHTTPMetadataAudit
	prepareHTTPMetadataAudit = func(_ context.Context, request auditmeta.Request) (*auditmeta.PreparedAudit, error) {
		if request.Connection.Host != "127.0.0.1" || request.Connection.User != "root" || request.Connection.Password != "secret" {
			t.Fatalf("unexpected connection config: %#v", request.Connection)
		}
		return &auditmeta.PreparedAudit{
			Client:        &metadataAuditTestClient{},
			Dialect:       spec.DialectMySQL,
			Schema:        "app",
			DialectSource: "detected",
			SchemaSource:  "request",
		}, nil
	}
	t.Cleanup(func() { prepareHTTPMetadataAudit = previous })

	handler, err := NewHandler("", "test-build", WithRegistry(reg), WithAuditFunc(func(_ context.Context, request deltascope.Request) (deltascope.Result, error) {
		if request.Schema != "app" {
			t.Fatalf("expected schema app, got %#v", request.Schema)
		}
		if request.MetadataProvider == nil {
			t.Fatalf("expected metadata provider")
		}
		return deltascope.Result{Verdict: deltascope.VerdictReject}, nil
	}))
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(`{"sql":"delete from users","connection_id":"mydb"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-Key", "key-value")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	contextValue, ok := payload["context"].(map[string]any)
	if !ok {
		t.Fatalf("expected context object, got %#v", payload["context"])
	}
	if contextValue["mode"] != "metadata-aware" {
		t.Fatalf("expected metadata-aware mode, got %#v", contextValue["mode"])
	}
	if contextValue["metadata_source"] != "registry" {
		t.Fatalf("expected registry metadata source, got %#v", contextValue["metadata_source"])
	}
	if contextValue["note"] != nil {
		t.Fatalf("metadata-aware context must omit offline existence note, got %#v", contextValue["note"])
	}
	if contextValue["unproven"] != nil {
		t.Fatalf("metadata-aware context must omit unproven, got %#v", contextValue["unproven"])
	}
}

func TestHandlerAuditNotAuthorizedForDisallowedPrincipal(t *testing.T) {
	t.Setenv("TEST_DB_PASSWORD", "secret")
	t.Setenv("TEST_API_SECRET", "key-value")
	t.Setenv("TEST_OTHER_SECRET", "other-value")
	cfg := runtimeconfig.Config{
		HTTP: runtimeconfig.HTTPConfig{
			Auth: runtimeconfig.AuthConfig{
				Enabled: true,
				Keys: []runtimeconfig.APIKeyConfig{
					{ID: "k1", SecretEnv: "TEST_API_SECRET"},
					{ID: "other-key", SecretEnv: "TEST_OTHER_SECRET"},
				},
			},
		},
		Metadata: runtimeconfig.MetadataConfig{
			Connections: []runtimeconfig.ConnectionConfig{
				{ID: "mydb", Dialect: "mysql", Host: "127.0.0.1", Port: 3306, User: "root", PasswordEnv: "TEST_DB_PASSWORD", Purposes: []string{"audit"}, AllowedAPIKeyIDs: []string{"other-key"}},
			},
		},
	}
	reg, err := runtimeconfig.ValidateAndBuildRegistry(cfg)
	if err != nil {
		t.Fatalf("build registry: %v", err)
	}

	handler, err := NewHandler("", "test-build", WithRegistry(reg))
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(`{"sql":"SELECT 1","connection_id":"mydb"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-Key", "key-value")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d: %s", rec.Code, rec.Body.String())
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte(`"not_authorized"`)) {
		t.Fatalf("expected not_authorized code, got %q", rec.Body.String())
	}
}

func TestHandlerAuditNoLeakDriverErrorWithPassword(t *testing.T) {
	previous := prepareHTTPMetadataAudit
	prepareHTTPMetadataAudit = func(_ context.Context, _ auditmeta.Request) (*auditmeta.PreparedAudit, error) {
		return nil, &auditmeta.Error{
			Kind:    auditmeta.ErrorConnectionOpen,
			Message: "open metadata connection: password=secret123 tcp(10.0.0.1:3306)",
			Err:     fmt.Errorf("dial tcp: password=secret123 tcp(10.0.0.1:3306)"),
		}
	}
	t.Cleanup(func() { prepareHTTPMetadataAudit = previous })

	t.Setenv("TEST_DB_PASSWORD", "secret")
	t.Setenv("TEST_API_SECRET", "key-value")
	cfg := runtimeconfig.Config{
		HTTP: runtimeconfig.HTTPConfig{
			Auth: runtimeconfig.AuthConfig{
				Enabled: true,
				Keys:    []runtimeconfig.APIKeyConfig{{ID: "k1", SecretEnv: "TEST_API_SECRET"}},
			},
		},
		Metadata: runtimeconfig.MetadataConfig{
			Connections: []runtimeconfig.ConnectionConfig{
				{ID: "mydb", Dialect: "mysql", Host: "127.0.0.1", Port: 3306, User: "root", PasswordEnv: "TEST_DB_PASSWORD", Purposes: []string{"audit"}, AllowedAPIKeyIDs: []string{"k1"}},
			},
		},
	}
	reg, err := runtimeconfig.ValidateAndBuildRegistry(cfg)
	if err != nil {
		t.Fatalf("build registry: %v", err)
	}

	handler, err := NewHandler("", "test-build", WithRegistry(reg))
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(`{"sql":"SELECT 1","connection_id":"mydb"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-Key", "key-value")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	body := rec.Body.String()
	for _, leak := range []string{"secret123", "10.0.0.1", "password=", "tcp("} {
		if strings.Contains(body, leak) {
			t.Fatalf("response must not leak %q, got %q", leak, body)
		}
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte(`"connection_failed"`)) {
		t.Fatalf("expected connection_failed code, got %q", body)
	}
}

func TestHandlerAuditNoLeakDSNInError(t *testing.T) {
	previous := prepareHTTPMetadataAudit
	prepareHTTPMetadataAudit = func(_ context.Context, _ auditmeta.Request) (*auditmeta.PreparedAudit, error) {
		return nil, &auditmeta.Error{
			Kind:    auditmeta.ErrorConnectionOpen,
			Message: "open metadata connection: mysql://user:pass@host/db",
			Err:     fmt.Errorf("mysql://user:pass@host/db"),
		}
	}
	t.Cleanup(func() { prepareHTTPMetadataAudit = previous })

	t.Setenv("TEST_DB_PASSWORD", "secret")
	t.Setenv("TEST_API_SECRET", "key-value")
	cfg := runtimeconfig.Config{
		HTTP: runtimeconfig.HTTPConfig{
			Auth: runtimeconfig.AuthConfig{
				Enabled: true,
				Keys:    []runtimeconfig.APIKeyConfig{{ID: "k1", SecretEnv: "TEST_API_SECRET"}},
			},
		},
		Metadata: runtimeconfig.MetadataConfig{
			Connections: []runtimeconfig.ConnectionConfig{
				{ID: "mydb", Dialect: "mysql", Host: "127.0.0.1", Port: 3306, User: "root", PasswordEnv: "TEST_DB_PASSWORD", Purposes: []string{"audit"}, AllowedAPIKeyIDs: []string{"k1"}},
			},
		},
	}
	reg, err := runtimeconfig.ValidateAndBuildRegistry(cfg)
	if err != nil {
		t.Fatalf("build registry: %v", err)
	}

	handler, err := NewHandler("", "test-build", WithRegistry(reg))
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(`{"sql":"SELECT 1","connection_id":"mydb"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-Key", "key-value")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	body := rec.Body.String()
	for _, leak := range []string{"user", "pass", "mysql://"} {
		if strings.Contains(body, leak) {
			t.Fatalf("response must not leak DSN component %q, got %q", leak, body)
		}
	}
}

func TestHandlerAuditNoLeakConnectionIDInNotFound(t *testing.T) {
	t.Setenv("TEST_DB_PASSWORD", "secret")
	t.Setenv("TEST_API_SECRET", "key-value")
	cfg := runtimeconfig.Config{
		HTTP: runtimeconfig.HTTPConfig{
			Auth: runtimeconfig.AuthConfig{
				Enabled: true,
				Keys:    []runtimeconfig.APIKeyConfig{{ID: "k1", SecretEnv: "TEST_API_SECRET"}},
			},
		},
		Metadata: runtimeconfig.MetadataConfig{
			Connections: []runtimeconfig.ConnectionConfig{
				{ID: "exists", Dialect: "mysql", Host: "127.0.0.1", Port: 3306, User: "root", PasswordEnv: "TEST_DB_PASSWORD", Purposes: []string{"audit"}, AllowedAPIKeyIDs: []string{"k1"}},
			},
		},
	}
	reg, err := runtimeconfig.ValidateAndBuildRegistry(cfg)
	if err != nil {
		t.Fatalf("build registry: %v", err)
	}

	handler, err := NewHandler("", "test-build", WithRegistry(reg))
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(`{"sql":"SELECT 1","connection_id":"my-secret-conn-id"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-Key", "key-value")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	body := rec.Body.String()
	if strings.Contains(body, "my-secret-conn-id") {
		t.Fatalf("response must not leak connection ID, got %q", body)
	}
	if !strings.Contains(body, "connection not found") {
		t.Fatalf("expected 'connection not found' message, got %q", body)
	}
}

func TestHandlerAuditOfflineBehaviorPreserved(t *testing.T) {
	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(`{"sql":"SELECT 1","dialect":"mysql"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	contextValue, ok := payload["context"].(map[string]any)
	if !ok {
		t.Fatalf("expected context object, got %#v", payload["context"])
	}
	if contextValue["mode"] != "offline" {
		t.Fatalf("expected offline mode, got %#v", contextValue["mode"])
	}
}

func TestHandlerAuditMissingAPIKeyWhenAuthEnabled(t *testing.T) {
	t.Setenv("TEST_DB_PASSWORD", "secret")
	t.Setenv("TEST_API_SECRET", "key-value")
	cfg := runtimeconfig.Config{
		HTTP: runtimeconfig.HTTPConfig{
			Auth: runtimeconfig.AuthConfig{
				Enabled: true,
				Keys:    []runtimeconfig.APIKeyConfig{{ID: "k1", SecretEnv: "TEST_API_SECRET"}},
			},
		},
		Metadata: runtimeconfig.MetadataConfig{
			Connections: []runtimeconfig.ConnectionConfig{
				{ID: "mydb", Dialect: "mysql", Host: "127.0.0.1", Port: 3306, User: "root", PasswordEnv: "TEST_DB_PASSWORD", Purposes: []string{"audit"}, AllowedAPIKeyIDs: []string{"k1"}},
			},
		},
	}
	reg, err := runtimeconfig.ValidateAndBuildRegistry(cfg)
	if err != nil {
		t.Fatalf("build registry: %v", err)
	}

	handler, err := NewHandler("", "test-build", WithRegistry(reg))
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(`{"sql":"SELECT 1","connection_id":"mydb"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d: %s", rec.Code, rec.Body.String())
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte(`"auth_required"`)) {
		t.Fatalf("expected auth_required code, got %q", rec.Body.String())
	}
}

func TestMapAuditErrorConnectionNotFound(t *testing.T) {
	status, code := mapAuditError(online.ErrConnectionNotFound)
	if status != http.StatusNotFound || code != "connection_not_found" {
		t.Fatalf("unexpected mapping: status=%d code=%s", status, code)
	}
}

func TestMapAuditErrorMessageBoundedForOnlineErrors(t *testing.T) {
	msg := mapAuditErrorMessage(online.ErrConnectionNotFound)
	if msg != "connection not found" {
		t.Fatalf("expected bounded message, got %q", msg)
	}
}

func TestMapAuditErrorMessageBoundedForAuditmetaErrors(t *testing.T) {
	err := &auditmeta.Error{Kind: auditmeta.ErrorConnectionOpen, Message: "open metadata connection: password=secret"}
	msg := mapAuditErrorMessage(err)
	if msg != "connection failed" {
		t.Fatalf("expected bounded message 'connection failed', got %q", msg)
	}
	if strings.Contains(msg, "secret") {
		t.Fatalf("message must not leak secrets, got %q", msg)
	}
}

func TestHandlerAuditRejectsExplicitPostgreSQLMetadataAwareRequestsOnUnsupportedBuild(t *testing.T) {
	if _, err := appaudit.Parse(context.Background(), "SELECT 1", spec.DialectPostgreSQL); err == nil {
		t.Skip("skipping: real PG parser available, capability boundary test requires stub build")
	}

	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(`{"sql":"insert into users(id) values (1) returning id;","dialect":"postgresql","connection":{"host":"127.0.0.1","port":5432,"user":"root","password":"secret"}}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", rec.Code, rec.Body.String())
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte(`"invalid_request"`)) {
		t.Fatalf("expected invalid_request code for legacy connection field, got %q", rec.Body.String())
	}
	body := rec.Body.String()
	if strings.Contains(body, "secret") {
		t.Fatalf("response must not leak password, got %q", body)
	}
}

func TestMapAuditErrorConnectionOpen(t *testing.T) {
	status, code := mapAuditError(&auditmeta.Error{Kind: auditmeta.ErrorConnectionOpen, Message: "open metadata connection: boom"})
	if status != http.StatusBadGateway || code != "connection_failed" {
		t.Fatalf("unexpected connection open mapping: status=%d code=%s", status, code)
	}
}

func TestMapAuditErrorSchemaHintRequired(t *testing.T) {
	status, code := mapAuditError(&auditmeta.Error{Kind: auditmeta.ErrorSchemaHintRequired, Message: "set schema"})
	if status != http.StatusBadRequest || code != "schema_required" {
		t.Fatalf("unexpected schema hint mapping: status=%d code=%s", status, code)
	}
}

func TestMapAuditErrorPlainTextConnectionMessageFallsBackToBadRequest(t *testing.T) {
	status, code := mapAuditError(errors.New("connection must include at least one non-password field"))
	if status != http.StatusBadRequest || code != "bad_request" {
		t.Fatalf("expected plain text connection message to avoid special classification: status=%d code=%s", status, code)
	}
}

func TestHandlerAuditAcceptsPostgreSQLOfflineRequests(t *testing.T) {
	var captured deltascope.Request

	handler, err := NewHandler("", "test-build", WithAuditFunc(func(_ context.Context, request deltascope.Request) (deltascope.Result, error) {
		captured = request
		return deltascope.Result{Verdict: deltascope.VerdictPass}, nil
	}))
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(`{"sql":"drop index idx_name;","dialect":"postgresql"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if captured.Dialect != deltascope.DialectPostgreSQL {
		t.Fatalf("expected postgresql dialect in public audit request, got %#v", captured.Dialect)
	}
	if captured.MetadataProvider != nil {
		t.Fatalf("expected offline postgresql request to avoid metadata provider")
	}

	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	contextValue, ok := payload["context"].(map[string]any)
	if !ok {
		t.Fatalf("expected context object, got %#v", payload["context"])
	}
	if contextValue["mode"] != "offline" {
		t.Fatalf("expected offline mode, got %#v", contextValue["mode"])
	}
	if contextValue["dialect"] != "postgresql" {
		t.Fatalf("expected postgresql dialect in context, got %#v", contextValue["dialect"])
	}
	if contextValue["metadata_source"] != "none" {
		t.Fatalf("expected metadata source none, got %#v", contextValue["metadata_source"])
	}
}

func TestHandlerAuditRejectsExplicitPostgreSQLOfflineRequestsOnUnsupportedBuild(t *testing.T) {
	if _, err := appaudit.Parse(context.Background(), "SELECT 1", spec.DialectPostgreSQL); err == nil {
		t.Skip("skipping: real PG parser available, capability boundary test requires stub build")
	}
	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(`{"sql":"insert into users(id) values (1) returning id;","dialect":"postgresql"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", rec.Code, rec.Body.String())
	}

	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	errPayload, ok := payload["error"].(map[string]any)
	if !ok {
		t.Fatalf("expected error envelope, got %#v", payload)
	}
	if errPayload["code"] != "bad_request" {
		t.Fatalf("expected bad_request code, got %#v", errPayload["code"])
	}
	message, ok := errPayload["message"].(string)
	if !ok || message == "" {
		t.Fatalf("expected non-empty error message, got %#v", errPayload["message"])
	}
	if !strings.Contains(message, "PG-capable") {
		t.Fatalf("expected capability-boundary message, got %q", message)
	}
}

func TestHandlerAuditReturnsFindingExplanationFields(t *testing.T) {
	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(`{"sql":"delete from users","dialect":"mysql"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	finding, explanation := firstFindingByRuleID(t, payload, "dml.where.require")
	if finding["rule_id"] != "dml.where.require" {
		t.Fatalf("expected canonical where-rule finding, got %#v", finding["rule_id"])
	}
	assertExplanationFieldString(t, explanation, "summary")
	assertExplanationFieldString(t, explanation, "why")
	assertExplanationFieldString(t, explanation, "risk")
	assertExplanationFieldString(t, explanation, "suggestion")
}

func TestWriteJSONSerializesFindingExplanationMetadataFields(t *testing.T) {
	rec := httptest.NewRecorder()
	writeJSON(rec, http.StatusOK, deltascope.Result{
		Statements: []deltascope.StatementResult{{
			Index: 0,
			Kind:  "ddl",
			Findings: []deltascope.Finding{{
				RuleID:  "ddl.table.exists.create.forbid",
				Level:   deltascope.LevelBlocker,
				Message: "table already exists",
				Explanation: &deltascope.FindingExplanation{
					Summary:    "Forbid create existing table",
					Why:        "Live metadata says the target table already exists.",
					Risk:       "Re-running the statement can fail or mask drift.",
					Suggestion: "Use IF NOT EXISTS or reconcile with the live schema first.",
					Metadata: &deltascope.ExplanationMetadata{
						Status: "limited",
						Note:   "metadata unavailable",
					},
				},
			}},
		}},
	})

	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	_, explanation := firstFindingByRuleID(t, payload, "ddl.table.exists.create.forbid")
	metadata, ok := explanation["metadata"].(map[string]any)
	if !ok {
		t.Fatalf("expected explanation metadata object, got %#v", explanation["metadata"])
	}
	assertExplanationFieldString(t, metadata, "status")
	assertExplanationFieldString(t, metadata, "note")
}

func TestWriteJSONSerializesStatementImpact(t *testing.T) {
	estimatedRows := int64(12)
	estimatedRatio := 0.25

	rec := httptest.NewRecorder()
	writeJSON(rec, http.StatusOK, deltascope.Result{
		Statements: []deltascope.StatementResult{{
			Index: 0,
			Kind:  "dml",
			Impact: &deltascope.Impact{
				EstimatedRows:  &estimatedRows,
				EstimatedRatio: &estimatedRatio,
				RiskLevel:      deltascope.ImpactRiskMedium,
				Confidence:     deltascope.ImpactConfidenceHigh,
				Source:         deltascope.ImpactSourceMetadata,
				ReasonCodes:    []string{"indexed_range"},
			},
		}},
	})

	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	statements, ok := payload["statements"].([]any)
	if !ok || len(statements) != 1 {
		t.Fatalf("expected one statement, got %#v", payload["statements"])
	}
	statement, ok := statements[0].(map[string]any)
	if !ok {
		t.Fatalf("expected statement object, got %#v", statements[0])
	}
	impact, ok := statement["impact"].(map[string]any)
	if !ok || impact["risk_level"] != "medium" || impact["confidence"] != "high" || impact["source"] != "metadata" {
		t.Fatalf("expected statement impact object, got %#v", statement["impact"])
	}
	if rows, ok := impact["estimated_rows"].(float64); !ok || rows != 12 {
		t.Fatalf("expected estimated_rows 12, got %#v", impact["estimated_rows"])
	}
	reasonCodes, ok := impact["reason_codes"].([]any)
	if !ok || len(reasonCodes) != 1 || reasonCodes[0] != "indexed_range" {
		t.Fatalf("expected indexed_range reason code, got %#v", impact["reason_codes"])
	}
}

func TestWriteJSONOmitsFindingExplanationWhenAbsent(t *testing.T) {
	rec := httptest.NewRecorder()
	writeJSON(rec, http.StatusOK, deltascope.Result{
		Statements: []deltascope.StatementResult{{
			Index: 0,
			Kind:  "dml",
			Findings: []deltascope.Finding{{
				RuleID:  "custom.rule",
				Level:   deltascope.LevelWarning,
				Message: "custom finding",
			}},
		}},
	})

	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	finding := firstFindingWithoutExplanationByRuleID(t, payload, "custom.rule")
	if _, ok := finding["explanation"]; ok {
		t.Fatalf("expected explanation to be omitted, got %#v", finding["explanation"])
	}
}

func TestHandlerAuditRejectsInvalidJSON(t *testing.T) {
	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(`{"sql":`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte(`"invalid_json"`)) {
		t.Fatalf("expected invalid_json code, got %q", rec.Body.String())
	}
}

func TestHandlerAuditRejectsEmptySQL(t *testing.T) {
	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(`{"sql":"   "}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte(`"bad_request"`)) {
		t.Fatalf("expected bad_request code, got %q", rec.Body.String())
	}
}

func TestHandlerAuditRejectsOversizedRequestBody(t *testing.T) {
	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	oversizedSQL := strings.Repeat("a", 1<<20)
	body := bytes.NewBufferString(`{"sql":"` + oversizedSQL + `"}`)
	req := httptest.NewRequest(http.MethodPost, "/v1/audit", body)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for oversized body, got %d", rec.Code)
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte(`"invalid_json"`)) {
		t.Fatalf("expected invalid_json code, got %q", rec.Body.String())
	}
}

func TestNewHandlerRejectsInvalidConfigPath(t *testing.T) {
	if _, err := NewHandler("/tmp/deltascope-missing-config.yaml", "test-build"); err == nil {
		t.Fatalf("expected invalid config path to fail")
	}
}

func TestHandlerAuditRejectsMissingAPIKeyWhenAuthEnabled(t *testing.T) {
	handler, err := NewHandler("", "test-build", WithAuthConfig(AuthConfig{
		Enabled: true,
		Keys:    []string{"ds_test_key"},
	}))
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(`{"sql":"delete from users","dialect":"mysql"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d: %s", rec.Code, rec.Body.String())
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte(`"auth_required"`)) {
		t.Fatalf("expected auth_required code, got %q", rec.Body.String())
	}
}

func TestHandlerAuditRejectsInvalidAPIKeyWhenAuthEnabled(t *testing.T) {
	handler, err := NewHandler("", "test-build", WithAuthConfig(AuthConfig{
		Enabled: true,
		Keys:    []string{"ds_test_key"},
	}))
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(`{"sql":"delete from users","dialect":"mysql"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-Key", "wrong_key")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d: %s", rec.Code, rec.Body.String())
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte(`"auth_invalid"`)) {
		t.Fatalf("expected auth_invalid code, got %q", rec.Body.String())
	}
}

func TestHandlerAuditAllowsValidAPIKeyWhenAuthEnabled(t *testing.T) {
	handler, err := NewHandler("", "test-build", WithAuthConfig(AuthConfig{
		Enabled: true,
		Keys:    []string{"ds_test_key"},
	}))
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(`{"sql":"delete from users","dialect":"mysql"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-Key", "ds_test_key")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestHandlerHealthzBypassesAuthWhenAllowPathConfigured(t *testing.T) {
	handler, err := NewHandler("", "test-build", WithAuthConfig(AuthConfig{
		Enabled:    true,
		Keys:       []string{"ds_test_key"},
		AllowPaths: []string{"/healthz"},
	}))
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
}

func newTestRegistryAuthDisabled(t *testing.T, connID string, purposes []string) *runtimeconfig.Registry {
	t.Helper()
	t.Setenv("TEST_AUTH_DISABLED_DB_PASSWORD", "secret")

	cfg := runtimeconfig.Config{
		HTTP: runtimeconfig.HTTPConfig{
			Auth: runtimeconfig.AuthConfig{Enabled: false},
		},
		Metadata: runtimeconfig.MetadataConfig{
			Connections: []runtimeconfig.ConnectionConfig{
				{
					ID:          connID,
					Dialect:     "mysql",
					Host:        "127.0.0.1",
					Port:        3306,
					User:        "root",
					PasswordEnv: "TEST_AUTH_DISABLED_DB_PASSWORD",
					Schema:      "app",
					Purposes:    purposes,
				},
			},
		},
	}
	reg, err := runtimeconfig.ValidateAndBuildRegistry(cfg)
	if err != nil {
		t.Fatalf("build registry: %v", err)
	}
	return reg
}

func TestHandlerAuditAllowsRequestWithoutAPIKeyWhenAuthDisabled(t *testing.T) {
	reg := newTestRegistryAuthDisabled(t, "mydb", []string{"audit"})

	handler, err := NewHandler("", "test-build", WithRegistry(reg))
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(`{"sql":"delete from users","dialect":"mysql"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code == http.StatusUnauthorized || rec.Code == http.StatusForbidden {
		t.Fatalf("auth disabled: expected non-auth error, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestHandlerQueryAccessAllowsRequestWithoutAPIKeyWhenAuthDisabled(t *testing.T) {
	reg := newTestRegistryAuthDisabled(t, "mydb", []string{"query_access"})

	handler, err := NewHandler("", "test-build", WithRegistry(reg))
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/query-access/analyze", bytes.NewBufferString(`{"sql":"SELECT id FROM users","dialect":"mysql"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code == http.StatusUnauthorized || rec.Code == http.StatusForbidden {
		t.Fatalf("auth disabled: expected non-auth error, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestHandlerAuditConnectionIDWorksWithAuthDisabled(t *testing.T) {
	reg := newTestRegistryAuthDisabled(t, "mydb", []string{"audit"})

	previous := prepareHTTPMetadataAudit
	prepareHTTPMetadataAudit = func(_ context.Context, request auditmeta.Request) (*auditmeta.PreparedAudit, error) {
		return &auditmeta.PreparedAudit{
			Client:        &fakeMetadataClient{},
			Dialect:       spec.DialectMySQL,
			Schema:        "app",
			DialectSource: "detected",
			SchemaSource:  "registry",
		}, nil
	}
	t.Cleanup(func() { prepareHTTPMetadataAudit = previous })

	handler, err := NewHandler("", "test-build", WithRegistry(reg))
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(`{"sql":"SELECT 1","connection_id":"mydb"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var response map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	contextObj, ok := response["context"].(map[string]any)
	if !ok {
		t.Fatalf("expected context in response, got %v", response)
	}
	if contextObj["mode"] != "metadata-aware" {
		t.Fatalf("expected mode metadata-aware, got %v", contextObj["mode"])
	}
	if contextObj["metadata_source"] != "registry" {
		t.Fatalf("expected metadata_source registry, got %v", contextObj["metadata_source"])
	}
}

func TestHandlerAuditConnectionIDWrongPurposeDeniedWithAuthDisabled(t *testing.T) {
	reg := newTestRegistryAuthDisabled(t, "mydb", []string{"query_access"})

	handler, err := NewHandler("", "test-build", WithRegistry(reg))
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(`{"sql":"SELECT 1","connection_id":"mydb"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for wrong purpose, got %d: %s", rec.Code, rec.Body.String())
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte(`"purpose_not_allowed"`)) {
		t.Fatalf("expected purpose_not_allowed code, got %s", rec.Body.String())
	}
}

func TestHandlerHealthzSetsRequestIDHeader(t *testing.T) {
	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	requestID := rec.Header().Get("X-Request-ID")
	if requestID == "" {
		t.Fatalf("expected X-Request-ID header to be set")
	}
	if matched, _ := regexp.MatchString(`^req-[a-f0-9]{24}$`, requestID); !matched {
		t.Fatalf("unexpected request id format: %q", requestID)
	}
}

func TestRecoveryMiddlewareReturnsJSONEnvelopeOnPanic(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	router := gin.New()
	router.Use(recoveryMiddleware(log.New(io.Discard, "", 0)))
	router.GET("/panic", func(c *gin.Context) {
		panic("boom")
	})

	req := httptest.NewRequest(http.MethodGet, "/panic", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d: %s", rec.Code, rec.Body.String())
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte(`"internal_error"`)) {
		t.Fatalf("expected internal_error code, got %q", rec.Body.String())
	}
}

func TestHandlerAuditContainsWorkerPanic(t *testing.T) {
	var logs bytes.Buffer
	const secret = "private panic detail"
	handler, err := NewHandler("", "test-build",
		WithMiddlewareConfig(MiddlewareConfig{Logger: log.New(&logs, "", 0)}),
		WithAuditFunc(func(context.Context, deltascope.Request) (deltascope.Result, error) { panic(secret) }),
	)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/audit", strings.NewReader(`{"sql":"SELECT 1"}`)))
	var payload errorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusInternalServerError || payload.Error != (serviceError{"internal_error", "internal server error"}) {
		t.Fatalf("unexpected panic response: %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(logs.String(), "audit panic recovered") || strings.Contains(logs.String(), secret) || strings.Contains(rec.Body.String(), secret) {
		t.Fatal("panic must be logged without disclosing its payload")
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("health after panic: %d", rec.Code)
	}
}

func TestHandlerAuditUnclosedIdentifierReturnsDiagnostic(t *testing.T) {
	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/audit", strings.NewReader("{\"sql\":\"ALTER TABLE `\"}")))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"classification":"parser_error"`) {
		t.Fatalf("expected parser diagnostic, got %d: %s", rec.Code, rec.Body)
	}
}

func TestHandlerAuditReturnsTimeoutWhenRequestDeadlineExceeded(t *testing.T) {
	handler, err := NewHandler(
		"",
		"test-build",
		WithMiddlewareConfig(MiddlewareConfig{RequestTimeout: 5 * time.Millisecond}),
		WithAuditFunc(func(ctx context.Context, _ deltascope.Request) (deltascope.Result, error) {
			select {
			case <-time.After(100 * time.Millisecond):
				return deltascope.Result{}, nil
			case <-ctx.Done():
				return deltascope.Result{}, ctx.Err()
			}
		}),
	)
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(`{"sql":"delete from users","dialect":"mysql"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusGatewayTimeout {
		t.Fatalf("expected 504, got %d: %s", rec.Code, rec.Body.String())
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte(`"timeout"`)) {
		t.Fatalf("expected timeout code, got %q", rec.Body.String())
	}
}

func TestMapAuditErrorTimeout(t *testing.T) {
	status, code := mapAuditError(context.DeadlineExceeded)
	if status != http.StatusGatewayTimeout || code != "timeout" {
		t.Fatalf("unexpected timeout mapping: status=%d code=%s", status, code)
	}
}

func TestMapAuditErrorWrappedTimeout(t *testing.T) {
	status, code := mapAuditError(&auditmeta.Error{
		Kind:    auditmeta.ErrorConnectionOpen,
		Message: "open metadata connection: context deadline exceeded",
		Err:     context.DeadlineExceeded,
	})
	if status != http.StatusGatewayTimeout || code != "timeout" {
		t.Fatalf("unexpected wrapped timeout mapping: status=%d code=%s", status, code)
	}
}

func TestMapAuditErrorCanceled(t *testing.T) {
	status, code := mapAuditError(context.Canceled)
	if status != 499 || code != "canceled" {
		t.Fatalf("unexpected canceled mapping: status=%d code=%s", status, code)
	}
}

func TestMapAuditErrorWrappedCanceled(t *testing.T) {
	status, code := mapAuditError(&auditmeta.Error{
		Kind:    auditmeta.ErrorDialectDetect,
		Message: "detect dialect: context canceled",
		Err:     context.Canceled,
	})
	if status != 499 || code != "canceled" {
		t.Fatalf("unexpected wrapped canceled mapping: status=%d code=%s", status, code)
	}
}

func TestMapAuditErrorEmptySQL(t *testing.T) {
	status, code := mapAuditError(appaudit.ErrEmptySQL)
	if status != http.StatusBadRequest || code != "bad_request" {
		t.Fatalf("unexpected bad request mapping: status=%d code=%s", status, code)
	}
}

func TestHandlerMetricsEndpoint(t *testing.T) {
	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	primeReq := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	primeRec := httptest.NewRecorder()
	handler.ServeHTTP(primeRec, primeReq)
	if primeRec.Code != http.StatusOK {
		t.Fatalf("prime request expected 200, got %d: %s", primeRec.Code, primeRec.Body.String())
	}

	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `deltascope_http_requests_total{method="GET",path="/healthz",status="ok"} 1`) {
		t.Fatalf("expected metrics payload, got %q", rec.Body.String())
	}
}

func TestHandlerMetricsBoundUnmatchedLabels(t *testing.T) {
	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatal(err)
	}
	for i, method := range []string{"GET", "GET", "CUSTOM-A", "CUSTOM-B"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(method, fmt.Sprintf("/missing-%d", i), nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected unmatched request, got %d", rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body := rec.Body.String()
	for _, method := range []string{"GET", "OTHER"} {
		labels := fmt.Sprintf(`{method=%q,path="unmatched",status="not_found"} 2`, method)
		for _, metric := range []string{"deltascope_http_requests_total", "deltascope_http_request_duration_seconds_count"} {
			if !strings.Contains(body, metric+labels+"\n") {
				t.Errorf("missing aggregate %s%s", metric, labels)
			}
		}
	}
	if strings.Contains(body, "/missing-") || strings.Contains(body, "CUSTOM-") {
		t.Fatal("metrics contain raw unmatched labels")
	}
}

func TestNewServerTransportTimeouts(t *testing.T) {
	server, err := NewServer(":0", "", "test-build")
	if err != nil {
		t.Fatal(err)
	}
	if server.ReadHeaderTimeout != 10*time.Second || server.ReadTimeout != 30*time.Second ||
		server.WriteTimeout != 60*time.Second || server.IdleTimeout != 120*time.Second {
		t.Fatalf("unexpected transport timeouts: header=%v read=%v write=%v idle=%v", server.ReadHeaderTimeout, server.ReadTimeout, server.WriteTimeout, server.IdleTimeout)
	}
}

func TestHandlerAuditRateLimitByAPIKey(t *testing.T) {
	handler, err := NewHandler(
		"",
		"test-build",
		WithAuthConfig(AuthConfig{
			Enabled: true,
			Keys:    []string{"ds_test_key"},
		}),
		WithMiddlewareConfig(MiddlewareConfig{
			RateLimit: RateLimitConfig{
				Enabled: true,
				RPS:     1,
				Burst:   1,
				KeyBy:   "api-key",
			},
		}),
	)
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req1 := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(`{"sql":"delete from users","dialect":"mysql"}`))
	req1.Header.Set("Content-Type", "application/json")
	req1.Header.Set("X-API-Key", "ds_test_key")
	rec1 := httptest.NewRecorder()
	handler.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("first request expected 200, got %d: %s", rec1.Code, rec1.Body.String())
	}

	req2 := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(`{"sql":"delete from users","dialect":"mysql"}`))
	req2.Header.Set("Content-Type", "application/json")
	req2.Header.Set("X-API-Key", "ds_test_key")
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)

	if rec2.Code != http.StatusTooManyRequests {
		t.Fatalf("second request expected 429, got %d: %s", rec2.Code, rec2.Body.String())
	}
	if !bytes.Contains(rec2.Body.Bytes(), []byte(`"rate_limited"`)) {
		t.Fatalf("expected rate_limited code, got %q", rec2.Body.String())
	}
}

func TestHandlerAuditRateLimitByIPIgnoresForwardedForWhenNoTrustedProxies(t *testing.T) {
	handler, err := NewHandler(
		"",
		"test-build",
		WithMiddlewareConfig(MiddlewareConfig{
			RateLimit: RateLimitConfig{
				Enabled: true,
				RPS:     1,
				Burst:   1,
				KeyBy:   "ip",
			},
		}),
	)
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req1 := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(`{"sql":"delete from users","dialect":"mysql"}`))
	req1.Header.Set("Content-Type", "application/json")
	req1.Header.Set("X-Forwarded-For", "198.51.100.10")
	req1.RemoteAddr = "10.0.0.2:20001"
	rec1 := httptest.NewRecorder()
	handler.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("first request expected 200, got %d: %s", rec1.Code, rec1.Body.String())
	}

	req2 := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(`{"sql":"delete from users","dialect":"mysql"}`))
	req2.Header.Set("Content-Type", "application/json")
	req2.Header.Set("X-Forwarded-For", "203.0.113.20")
	req2.RemoteAddr = "10.0.0.2:20002"
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusTooManyRequests {
		t.Fatalf("second request expected 429 when remote ip is same, got %d: %s", rec2.Code, rec2.Body.String())
	}
}

func TestRequestRateLimitKeyIPUsesForwardedClientIP(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	rec := httptest.NewRecorder()
	ctx, engine := gin.CreateTestContext(rec)
	if err := engine.SetTrustedProxies([]string{"0.0.0.0/0", "::/0"}); err != nil {
		t.Fatalf("set trusted proxies: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/v1/audit", nil)
	req.RemoteAddr = "10.0.0.2:12345"
	req.Header.Set("X-Forwarded-For", "203.0.113.8")
	ctx.Request = req

	got := requestRateLimitKey(ctx, "ip")
	if got != "203.0.113.8" {
		t.Fatalf("expected forwarded client ip, got %q", got)
	}
}

func TestLimiterStoreCleansExpiredEntries(t *testing.T) {
	store := newLimiterStore(rate.Limit(1), 1)
	store.ttl = time.Millisecond
	store.cleanupInterval = time.Millisecond
	store.nextCleanup = time.Now().Add(-time.Second)
	store.entries["stale"] = limiterEntry{
		limiter:  rate.NewLimiter(rate.Limit(1), 1),
		lastSeen: time.Now().Add(-time.Hour),
	}

	_ = store.Allow("fresh")

	store.mu.Lock()
	_, exists := store.entries["stale"]
	store.mu.Unlock()
	if exists {
		t.Fatalf("expected stale limiter entry to be evicted")
	}
}

func TestHandlerAuditDefaultPolicyDialectHygieneMySQLExcludesPostgreSQLRules(t *testing.T) {
	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(`{"sql":"CREATE TABLE smoke_users (id bigint unsigned NOT NULL AUTO_INCREMENT, name varchar(64) NOT NULL DEFAULT '', created_at datetime NOT NULL DEFAULT CURRENT_TIMESTAMP, updated_at datetime NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP, PRIMARY KEY (id)) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='smoke users';","dialect":"mysql"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	assertHTTPPayloadNoPGRuleIDs(t, payload)
}

func TestHandlerAuditDefaultPolicyDialectHygieneTiDBExcludesPostgreSQLRules(t *testing.T) {
	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(`{"sql":"CREATE TABLE smoke_users (id bigint unsigned NOT NULL AUTO_INCREMENT, name varchar(64) NOT NULL DEFAULT '', created_at datetime NOT NULL DEFAULT CURRENT_TIMESTAMP, updated_at datetime NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP, PRIMARY KEY (id)) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='smoke users';","dialect":"tidb"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	assertHTTPPayloadNoPGRuleIDs(t, payload)
}

func assertHTTPPayloadNoPGRuleIDs(t *testing.T, payload map[string]any) {
	t.Helper()
	statements, ok := payload["statements"].([]any)
	if !ok {
		return
	}
	for _, rawStmt := range statements {
		stmt, ok := rawStmt.(map[string]any)
		if !ok {
			continue
		}
		findings, ok := stmt["findings"].([]any)
		if !ok {
			continue
		}
		for _, rawFinding := range findings {
			finding, ok := rawFinding.(map[string]any)
			if !ok {
				continue
			}
			if ruleID, _ := finding["rule_id"].(string); strings.HasPrefix(ruleID, "ddl.pg.") {
				t.Errorf("MySQL/TiDB default HTTP audit should not emit PG-only rule %q", ruleID)
			}
		}
	}
	globalFindings, ok := payload["global_findings"].([]any)
	if !ok {
		return
	}
	for _, rawFinding := range globalFindings {
		finding, ok := rawFinding.(map[string]any)
		if !ok {
			continue
		}
		if ruleID, _ := finding["rule_id"].(string); strings.HasPrefix(ruleID, "ddl.pg.") {
			t.Errorf("MySQL/TiDB default HTTP audit should not emit PG-only rule %q in global findings", ruleID)
		}
	}
}

func firstFindingByRuleID(t *testing.T, payload map[string]any, ruleID string) (map[string]any, map[string]any) {
	t.Helper()
	statements, ok := payload["statements"].([]any)
	if !ok {
		t.Fatalf("expected statements array, got %#v", payload["statements"])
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
			if !ok {
				continue
			}
			if finding["rule_id"] != ruleID {
				continue
			}
			explanation, ok := finding["explanation"].(map[string]any)
			if !ok {
				t.Fatalf("expected explanation on rule %q, got %#v", ruleID, finding["explanation"])
			}
			return finding, explanation
		}
	}
	t.Fatalf("expected finding for rule %q, got %#v", ruleID, payload)
	return nil, nil
}

func firstFindingWithoutExplanationByRuleID(t *testing.T, payload map[string]any, ruleID string) map[string]any {
	t.Helper()
	statements, ok := payload["statements"].([]any)
	if !ok {
		t.Fatalf("expected statements array, got %#v", payload["statements"])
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
			if !ok {
				continue
			}
			if finding["rule_id"] == ruleID {
				return finding
			}
		}
	}
	t.Fatalf("expected finding for rule %q, got %#v", ruleID, payload)
	return nil
}

func TestHandlerReadyz(t *testing.T) {
	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("expected JSON body: %v", err)
	}
	if body["status"] != "ready" {
		t.Fatalf("expected status=ready, got %q", body["status"])
	}
}

func TestAccessLogMiddlewareEmitsJSON(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var buf strings.Builder
	logger := log.New(&buf, "", 0)

	r := gin.New()
	r.Use(accessLogMiddleware(logger))
	r.GET("/ping", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	line := strings.TrimSpace(buf.String())
	if line == "" {
		t.Fatal("expected access log output, got empty")
	}
	var entry map[string]any
	if err := json.Unmarshal([]byte(line), &entry); err != nil {
		t.Fatalf("expected JSON log line, got %q: %v", line, err)
	}
	for _, key := range []string{"method", "path", "status", "duration_ms", "request_id"} {
		if _, ok := entry[key]; !ok {
			t.Fatalf("missing JSON log field %q in %q", key, line)
		}
	}
}

func assertExplanationFieldString(t *testing.T, object map[string]any, key string) string {
	t.Helper()
	value, ok := object[key].(string)
	if !ok || value == "" {
		t.Fatalf("expected non-empty %q field, got %#v", key, object[key])
	}
	return value
}

func TestHandlerAuditReturnsSourceLocationInFindings(t *testing.T) {
	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	sql := `create table ok_users (
  id bigint unsigned not null auto_increment comment 'id',
  name varchar(32) not null default '' comment 'name',
  created_at datetime not null default current_timestamp comment 'created',
  updated_at datetime not null default current_timestamp on update current_timestamp comment 'updated',
  primary key (id)
) comment='ok users';

delete from users;`

	body, _ := json.Marshal(map[string]string{"sql": sql, "dialect": "mysql"})
	req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	statements, _ := payload["statements"].([]any)
	if len(statements) < 2 {
		t.Fatalf("expected at least 2 statements, got %d", len(statements))
	}

	deleteStmt, _ := statements[1].(map[string]any)
	findings, _ := deleteStmt["findings"].([]any)

	var whereFinding map[string]any
	for _, f := range findings {
		finding, _ := f.(map[string]any)
		if finding["rule_id"] == "dml.where.require" {
			whereFinding = finding
			break
		}
	}
	if whereFinding == nil {
		t.Fatal("expected dml.where.require finding in delete statement")
	}

	loc, _ := whereFinding["location"].(map[string]any)
	if loc == nil {
		t.Fatal("expected location object in dml.where.require finding")
	}
	line, _ := loc["line"].(float64)
	if line != 9 {
		t.Errorf("expected location.line=9, got %v", loc["line"])
	}
	column, _ := loc["column"].(float64)
	if column != 1 {
		t.Errorf("expected location.column=1, got %v", loc["column"])
	}
}

func TestHandlerAuditPostgreSQLAdvancedIndexFormsSupportedAndCovered(t *testing.T) {
	if _, err := appaudit.Parse(context.Background(), "SELECT 1", spec.DialectPostgreSQL); err != nil {
		t.Skip("skipping: PG-capable build required for advanced index normalization test")
	}
	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(`{"sql":"CREATE INDEX idx_users_active_email ON users (email) WHERE active = true","dialect":"postgresql"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	if unsupported, ok := payload["unsupported"].([]any); ok && len(unsupported) != 0 {
		t.Fatalf("expected no unsupported details, got %#v", unsupported)
	}

	contextValue, ok := payload["context"].(map[string]any)
	if !ok {
		t.Fatalf("expected context object, got %#v", payload["context"])
	}
	if contextValue["mode"] != "offline" {
		t.Fatalf("expected offline mode, got %#v", contextValue["mode"])
	}
	if contextValue["dialect"] != "postgresql" {
		t.Fatalf("expected postgresql dialect, got %#v", contextValue["dialect"])
	}

	statements, ok := payload["statements"].([]any)
	if !ok || len(statements) != 1 {
		t.Fatalf("expected one statement, got %#v", payload["statements"])
	}
	statement, ok := statements[0].(map[string]any)
	if !ok {
		t.Fatalf("expected statement object, got %#v", statements[0])
	}

	findings, ok := statement["findings"].([]any)
	if !ok || len(findings) == 0 {
		t.Fatalf("expected at least one finding, got %#v", statement["findings"])
	}
	found := false
	for _, item := range findings {
		finding, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if finding["rule_id"] == "ddl.pg.create_index.concurrently.require" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected finding with rule_id ddl.pg.create_index.concurrently.require, got %#v", findings)
	}
}

func TestHandlerAuditPostgreSQLAlterTableUnsupportedActionRuleCoverage(t *testing.T) {
	if _, err := appaudit.Parse(context.Background(), "SELECT 1", spec.DialectPostgreSQL); err != nil {
		t.Skip("skipping: PG-capable build required for alter table unsupported action rule coverage test")
	}
	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	tests := []struct {
		name       string
		sql        string
		wantRuleID string
	}{
		{
			name:       "set_schema_advisory",
			sql:        `ALTER TABLE users SET SCHEMA archive;`,
			wantRuleID: "ddl.pg.alter.set_schema.advisory",
		},
		{
			name:       "disable_trigger_warn",
			sql:        `ALTER TABLE users DISABLE TRIGGER trg_users_audit;`,
			wantRuleID: "ddl.pg.alter.disable_trigger.warn",
		},
		{
			name:       "disable_trigger_all_warn",
			sql:        `ALTER TABLE users DISABLE TRIGGER ALL;`,
			wantRuleID: "ddl.pg.alter.disable_trigger.warn",
		},
		{
			name:       "replica_identity_full_warn",
			sql:        `ALTER TABLE users REPLICA IDENTITY FULL;`,
			wantRuleID: "ddl.pg.alter.replica_identity_full.warn",
		},
		{
			name:       "replica_identity_using_index_notice",
			sql:        `ALTER TABLE users REPLICA IDENTITY USING INDEX users_pkey;`,
			wantRuleID: "ddl.pg.alter.replica_identity_using_index.notice",
		},
		{
			name:       "detach_partition_warn",
			sql:        `ALTER TABLE measurement DETACH PARTITION measurement_y2026m04;`,
			wantRuleID: "ddl.pg.alter.detach_partition.warn",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := `{"sql":"` + strings.ReplaceAll(tt.sql, `"`, `\"`) + `","dialect":"postgresql"}`
			req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
			}

			var payload map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if unsupported, ok := payload["unsupported"].([]any); ok && len(unsupported) != 0 {
				t.Fatalf("expected no unsupported details, got %#v", unsupported)
			}

			statements, ok := payload["statements"].([]any)
			if !ok || len(statements) != 1 {
				t.Fatalf("expected one statement, got %#v", payload["statements"])
			}
			statement, ok := statements[0].(map[string]any)
			if !ok {
				t.Fatalf("expected statement object, got %#v", statements[0])
			}

			findings, ok := statement["findings"].([]any)
			if !ok || len(findings) == 0 {
				t.Fatalf("expected at least one finding, got %#v", statement["findings"])
			}
			found := false
			for _, item := range findings {
				finding, ok := item.(map[string]any)
				if !ok {
					continue
				}
				if finding["rule_id"] == tt.wantRuleID {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("expected finding with rule_id %s, got %#v", tt.wantRuleID, findings)
			}
		})
	}
}

func TestHandlerAuditPostgreSQLRefreshMaterializedViewRuleCoverage(t *testing.T) {
	if _, err := appaudit.Parse(context.Background(), "SELECT 1", spec.DialectPostgreSQL); err != nil {
		t.Skip("skipping: PG-capable build required for refresh materialized view rule coverage test")
	}
	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	t.Run("basic_refresh_concurrently_warn", func(t *testing.T) {
		body := `{"sql":"REFRESH MATERIALIZED VIEW mv_stats;","dialect":"postgresql"}`
		req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
		}

		var payload map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		if unsupported, ok := payload["unsupported"].([]any); ok && len(unsupported) != 0 {
			t.Fatalf("expected no unsupported, got %#v", unsupported)
		}
		statements, ok := payload["statements"].([]any)
		if !ok || len(statements) != 1 {
			t.Fatalf("expected one statement, got %#v", payload["statements"])
		}
		statement, ok := statements[0].(map[string]any)
		if !ok {
			t.Fatalf("expected statement object, got %#v", statements[0])
		}
		findings, ok := statement["findings"].([]any)
		if !ok || len(findings) == 0 {
			t.Fatalf("expected findings, got %#v", statement["findings"])
		}
		found := false
		for _, item := range findings {
			finding, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if finding["rule_id"] == "ddl.pg.refresh_materialized_view.concurrently.warn" {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("expected concurrently.warn, got %#v", findings)
		}
	})

	t.Run("with_no_data_both_rules", func(t *testing.T) {
		body := `{"sql":"REFRESH MATERIALIZED VIEW mv_stats WITH NO DATA;","dialect":"postgresql"}`
		req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
		}

		var payload map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		statements, ok := payload["statements"].([]any)
		if !ok || len(statements) != 1 {
			t.Fatalf("expected one statement, got %#v", payload["statements"])
		}
		statement, ok := statements[0].(map[string]any)
		if !ok {
			t.Fatalf("expected statement object, got %#v", statements[0])
		}
		findings, ok := statement["findings"].([]any)
		if !ok || len(findings) < 2 {
			t.Fatalf("expected at least 2 findings, got %#v", statement["findings"])
		}
		var foundConcurrent, foundNoData bool
		for _, item := range findings {
			finding, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if finding["rule_id"] == "ddl.pg.refresh_materialized_view.concurrently.warn" {
				foundConcurrent = true
			}
			if finding["rule_id"] == "ddl.pg.refresh_materialized_view.no_data.notice" {
				foundNoData = true
			}
		}
		if !foundConcurrent {
			t.Fatalf("expected concurrently.warn, got %#v", findings)
		}
		if !foundNoData {
			t.Fatalf("expected no_data.notice, got %#v", findings)
		}
	})
}

func TestHandlerAuditPostgreSQLAlterTableGapRuleCoverage(t *testing.T) {
	if _, err := appaudit.Parse(context.Background(), "SELECT 1", spec.DialectPostgreSQL); err != nil {
		t.Skip("skipping: PG-capable build required for alter table gap rule coverage test")
	}
	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	tests := []struct {
		name       string
		sql        string
		wantRuleID string
	}{
		{
			name:       "drop_column_advisory",
			sql:        `ALTER TABLE users DROP COLUMN email;`,
			wantRuleID: "ddl.pg.alter.drop_column.advisory",
		},
		{
			name:       "validate_constraint_advisory",
			sql:        `ALTER TABLE users VALIDATE CONSTRAINT chk_price;`,
			wantRuleID: "ddl.pg.alter.validate_constraint.advisory",
		},
		{
			name:       "add_column_nullable_notice",
			sql:        `ALTER TABLE users ADD COLUMN bio text;`,
			wantRuleID: "ddl.pg.alter.add_column.nullable.notice",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := `{"sql":"` + strings.ReplaceAll(tt.sql, `"`, `\"`) + `","dialect":"postgresql"}`
			req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
			}

			var payload map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if unsupported, ok := payload["unsupported"].([]any); ok && len(unsupported) != 0 {
				t.Fatalf("expected no unsupported details, got %#v", unsupported)
			}

			statements, ok := payload["statements"].([]any)
			if !ok || len(statements) != 1 {
				t.Fatalf("expected one statement, got %#v", payload["statements"])
			}
			statement, ok := statements[0].(map[string]any)
			if !ok {
				t.Fatalf("expected statement object, got %#v", statements[0])
			}

			findings, ok := statement["findings"].([]any)
			if !ok || len(findings) == 0 {
				t.Fatalf("expected at least one finding, got %#v", statement["findings"])
			}
			found := false
			for _, item := range findings {
				finding, ok := item.(map[string]any)
				if !ok {
					continue
				}
				if finding["rule_id"] == tt.wantRuleID {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("expected finding with rule_id %s, got %#v", tt.wantRuleID, findings)
			}
		})
	}
}

func TestHandlerAuditPostgreSQLAlterTableLoggedStateRuleCoverage(t *testing.T) {
	if _, err := appaudit.Parse(context.Background(), "SELECT 1", spec.DialectPostgreSQL); err != nil {
		t.Skip("skipping: PG-capable build required for alter table logged state rule coverage test")
	}
	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	tests := []struct {
		name       string
		sql        string
		wantRuleID string
	}{
		{
			name:       "set_logged_notice",
			sql:        `ALTER TABLE users SET LOGGED;`,
			wantRuleID: "ddl.pg.alter.set_logged.notice",
		},
		{
			name:       "set_unlogged_notice",
			sql:        `ALTER TABLE users SET UNLOGGED;`,
			wantRuleID: "ddl.pg.alter.set_unlogged.notice",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := `{"sql":"` + strings.ReplaceAll(tt.sql, `"`, `\"`) + `","dialect":"postgresql"}`
			req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
			}

			var payload map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if unsupported, ok := payload["unsupported"].([]any); ok && len(unsupported) != 0 {
				t.Fatalf("expected no unsupported details, got %#v", unsupported)
			}

			statements, ok := payload["statements"].([]any)
			if !ok || len(statements) != 1 {
				t.Fatalf("expected one statement, got %#v", payload["statements"])
			}
			statement, ok := statements[0].(map[string]any)
			if !ok {
				t.Fatalf("expected statement object, got %#v", statements[0])
			}

			findings, ok := statement["findings"].([]any)
			if !ok || len(findings) == 0 {
				t.Fatalf("expected at least one finding, got %#v", statement["findings"])
			}
			found := false
			for _, item := range findings {
				finding, ok := item.(map[string]any)
				if !ok {
					continue
				}
				if finding["rule_id"] == tt.wantRuleID {
					found = true
					if finding["level"] != "notice" {
						t.Errorf("expected level notice, got %v", finding["level"])
					}
					break
				}
			}
			if !found {
				t.Fatalf("expected finding with rule_id %s, got %#v", tt.wantRuleID, findings)
			}
		})
	}
}

func TestHandlerAuditPostgreSQLAlterTableStorageLayoutRuleCoverage(t *testing.T) {
	if _, err := appaudit.Parse(context.Background(), "SELECT 1", spec.DialectPostgreSQL); err != nil {
		t.Skip("skipping: PG-capable build required for alter table storage layout rule coverage test")
	}
	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	tests := []struct {
		name       string
		sql        string
		wantRuleID string
		wantLevel  string
	}{
		{
			name:       "set_tablespace_notice",
			sql:        `ALTER TABLE users SET TABLESPACE fastspace;`,
			wantRuleID: "ddl.pg.alter.set_tablespace.notice",
			wantLevel:  "notice",
		},
		{
			name:       "set_access_method_heap_warn",
			sql:        `ALTER TABLE users SET ACCESS METHOD heap;`,
			wantRuleID: "ddl.pg.alter.set_access_method.warn",
			wantLevel:  "warning",
		},
		{
			name:       "set_access_method_default_warn",
			sql:        `ALTER TABLE users SET ACCESS METHOD DEFAULT;`,
			wantRuleID: "ddl.pg.alter.set_access_method.warn",
			wantLevel:  "warning",
		},
		{
			name:       "enable_replica_trigger_notice",
			sql:        `ALTER TABLE users ENABLE REPLICA TRIGGER sync_trigger;`,
			wantRuleID: "ddl.pg.alter.enable_replica_trigger.notice",
			wantLevel:  "notice",
		},
		{
			name:       "enable_always_trigger_notice",
			sql:        `ALTER TABLE users ENABLE ALWAYS TRIGGER audit_trigger;`,
			wantRuleID: "ddl.pg.alter.enable_always_trigger.notice",
			wantLevel:  "notice",
		},
		{
			name:       "enable_rule_notice",
			sql:        `ALTER TABLE users ENABLE RULE route_rule;`,
			wantRuleID: "ddl.pg.alter.enable_rule.notice",
			wantLevel:  "notice",
		},
		{
			name:       "disable_rule_warn",
			sql:        `ALTER TABLE users DISABLE RULE route_rule;`,
			wantRuleID: "ddl.pg.alter.disable_rule.warn",
			wantLevel:  "warning",
		},
		{
			name:       "enable_replica_rule_notice",
			sql:        `ALTER TABLE users ENABLE REPLICA RULE route_rule;`,
			wantRuleID: "ddl.pg.alter.enable_replica_rule.notice",
			wantLevel:  "notice",
		},
		{
			name:       "enable_always_rule_notice",
			sql:        `ALTER TABLE users ENABLE ALWAYS RULE route_rule;`,
			wantRuleID: "ddl.pg.alter.enable_always_rule.notice",
			wantLevel:  "notice",
		},
		{
			name:       "set_reloptions_warn",
			sql:        `ALTER TABLE users SET (fillfactor = 70);`,
			wantRuleID: "ddl.pg.alter.set_reloptions.warn",
			wantLevel:  "warning",
		},
		{
			name:       "reset_reloptions_notice",
			sql:        `ALTER TABLE users RESET (fillfactor);`,
			wantRuleID: "ddl.pg.alter.reset_reloptions.notice",
			wantLevel:  "notice",
		},
		// Bounded residual: column attribute rules
		{
			name:       "set_column_statistics_notice",
			sql:        `ALTER TABLE users ALTER COLUMN email SET STATISTICS 100;`,
			wantRuleID: "ddl.pg.alter.set_column_statistics.notice",
			wantLevel:  "notice",
		},
		{
			name:       "set_column_options_notice",
			sql:        `ALTER TABLE users ALTER COLUMN email SET (n_distinct = -1);`,
			wantRuleID: "ddl.pg.alter.set_column_options.notice",
			wantLevel:  "notice",
		},
		{
			name:       "reset_column_options_notice",
			sql:        `ALTER TABLE users ALTER COLUMN email RESET (n_distinct);`,
			wantRuleID: "ddl.pg.alter.reset_column_options.notice",
			wantLevel:  "notice",
		},
		{
			name:       "set_column_storage_notice",
			sql:        `ALTER TABLE users ALTER COLUMN bio SET STORAGE EXTERNAL;`,
			wantRuleID: "ddl.pg.alter.set_column_storage.notice",
			wantLevel:  "notice",
		},
		{
			name:       "set_column_compression_notice",
			sql:        `ALTER TABLE users ALTER COLUMN bio SET COMPRESSION lz4;`,
			wantRuleID: "ddl.pg.alter.set_column_compression.notice",
			wantLevel:  "notice",
		},
		// Bounded residual: cluster/finalize rules
		{
			name:       "cluster_on_notice",
			sql:        `ALTER TABLE users CLUSTER ON users_email_idx;`,
			wantRuleID: "ddl.pg.alter.cluster_on.notice",
			wantLevel:  "notice",
		},
		{
			name:       "set_without_cluster_notice",
			sql:        `ALTER TABLE users SET WITHOUT CLUSTER;`,
			wantRuleID: "ddl.pg.alter.set_without_cluster.notice",
			wantLevel:  "notice",
		},
		{
			name:       "detach_partition_finalize_notice",
			sql:        `ALTER TABLE measurement DETACH PARTITION measurement_y2026m04 FINALIZE;`,
			wantRuleID: "ddl.pg.alter.detach_partition_finalize.notice",
			wantLevel:  "notice",
		},
		// Table relationship rules
		{
			name:       "add_inherit_notice",
			sql:        `ALTER TABLE child_users INHERIT users;`,
			wantRuleID: "ddl.pg.alter.add_inherit.notice",
			wantLevel:  "notice",
		},
		{
			name:       "drop_inherit_notice",
			sql:        `ALTER TABLE child_users NO INHERIT users;`,
			wantRuleID: "ddl.pg.alter.drop_inherit.notice",
			wantLevel:  "notice",
		},
		{
			name:       "add_of_type_notice",
			sql:        `ALTER TABLE users OF user_type;`,
			wantRuleID: "ddl.pg.alter.add_of_type.notice",
			wantLevel:  "notice",
		},
		{
			name:       "drop_of_type_notice",
			sql:        `ALTER TABLE users NOT OF;`,
			wantRuleID: "ddl.pg.alter.drop_of_type.notice",
			wantLevel:  "notice",
		},
		{
			name:       "constraint_deferrable_notice",
			sql:        `ALTER TABLE orders ALTER CONSTRAINT orders_user_id_fkey DEFERRABLE;`,
			wantRuleID: "ddl.pg.alter.constraint_deferrable.notice",
			wantLevel:  "notice",
		},
		{
			name:       "constraint_initially_deferred_notice",
			sql:        `ALTER TABLE orders ALTER CONSTRAINT orders_user_id_fkey INITIALLY DEFERRED;`,
			wantRuleID: "ddl.pg.alter.constraint_initially_deferred.notice",
			wantLevel:  "notice",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := `{"sql":"` + strings.ReplaceAll(tt.sql, `"`, `\"`) + `","dialect":"postgresql"}`
			req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
			}

			var payload map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if unsupported, ok := payload["unsupported"].([]any); ok && len(unsupported) != 0 {
				t.Fatalf("expected no unsupported details, got %#v", unsupported)
			}

			statements, ok := payload["statements"].([]any)
			if !ok || len(statements) != 1 {
				t.Fatalf("expected one statement, got %#v", payload["statements"])
			}
			statement, ok := statements[0].(map[string]any)
			if !ok {
				t.Fatalf("expected statement object, got %#v", statements[0])
			}

			findings, ok := statement["findings"].([]any)
			if !ok || len(findings) == 0 {
				t.Fatalf("expected at least one finding, got %#v", statement["findings"])
			}
			found := false
			for _, item := range findings {
				finding, ok := item.(map[string]any)
				if !ok {
					continue
				}
				if finding["rule_id"] == tt.wantRuleID {
					found = true
					if finding["level"] != tt.wantLevel {
						t.Errorf("expected level %s, got %v", tt.wantLevel, finding["level"])
					}
					break
				}
			}
			if !found {
				t.Fatalf("expected finding with rule_id %s, got %#v", tt.wantRuleID, findings)
			}
		})
	}
}

func TestHandlerAuditPostgreSQLTypeLifecycleRuleCoverage(t *testing.T) {
	if _, err := appaudit.Parse(context.Background(), "SELECT 1", spec.DialectPostgreSQL); err != nil {
		t.Skip("skipping: PG-capable build required for type lifecycle rule coverage test")
	}
	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	tests := []struct {
		name        string
		sql         string
		wantRuleIDs []string
	}{
		{
			name:        "create_type_enum_notice",
			sql:         `CREATE TYPE color AS ENUM ('red', 'green', 'blue');`,
			wantRuleIDs: []string{"ddl.pg.create_type.enum.notice"},
		},
		{
			name:        "alter_type_add_value_with_position",
			sql:         `ALTER TYPE color ADD VALUE 'yellow' AFTER 'green';`,
			wantRuleIDs: []string{"ddl.pg.alter_type.add_value.advisory", "ddl.pg.alter_type.add_value.position.notice"},
		},
		{
			name:        "drop_type_cascade",
			sql:         `DROP TYPE IF EXISTS color CASCADE;`,
			wantRuleIDs: []string{"ddl.pg.drop_type.advisory", "ddl.pg.drop_type.cascade.warn"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := `{"sql":"` + strings.ReplaceAll(tt.sql, `"`, `\"`) + `","dialect":"postgresql"}`
			req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
			}

			var payload map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if unsupported, ok := payload["unsupported"].([]any); ok && len(unsupported) != 0 {
				t.Fatalf("expected no unsupported details, got %#v", unsupported)
			}

			statements, ok := payload["statements"].([]any)
			if !ok || len(statements) != 1 {
				t.Fatalf("expected one statement, got %#v", payload["statements"])
			}
			statement, ok := statements[0].(map[string]any)
			if !ok {
				t.Fatalf("expected statement object, got %#v", statements[0])
			}

			findings, ok := statement["findings"].([]any)
			if !ok || len(findings) == 0 {
				t.Fatalf("expected at least one finding, got %#v", statement["findings"])
			}

			wantRuleIDs := map[string]bool{}
			for _, id := range tt.wantRuleIDs {
				wantRuleIDs[id] = false
			}
			for _, item := range findings {
				finding, ok := item.(map[string]any)
				if !ok {
					continue
				}
				ruleID, _ := finding["rule_id"].(string)
				if _, expected := wantRuleIDs[ruleID]; expected {
					wantRuleIDs[ruleID] = true
				}
			}
			for ruleID, found := range wantRuleIDs {
				if !found {
					t.Fatalf("expected finding with rule_id %s, got %#v", ruleID, findings)
				}
			}
		})
	}
}

func TestHandlerAuditPostgreSQLCompositeTypeLifecycleRuleCoverage(t *testing.T) {
	if _, err := appaudit.Parse(context.Background(), "SELECT 1", spec.DialectPostgreSQL); err != nil {
		t.Skip("skipping: PG-capable build required for composite type lifecycle rule coverage test")
	}
	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	tests := []struct {
		name        string
		sql         string
		wantRuleIDs []string
	}{
		{
			name:        "create_type_composite_notice",
			sql:         `CREATE TYPE address AS (street text, city text);`,
			wantRuleIDs: []string{"ddl.pg.create_type.composite.notice"},
		},
		{
			name:        "alter_type_composite_rename_notice",
			sql:         `ALTER TYPE address RENAME TO mailing_address;`,
			wantRuleIDs: []string{"ddl.pg.alter_type.composite_rename.notice"},
		},
		{
			name:        "alter_type_composite_set_schema_notice",
			sql:         `ALTER TYPE address SET SCHEMA archive;`,
			wantRuleIDs: []string{"ddl.pg.alter_type.composite_set_schema.notice"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := `{"sql":"` + strings.ReplaceAll(tt.sql, `"`, `\"`) + `","dialect":"postgresql"}`
			req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
			}

			var payload map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if unsupported, ok := payload["unsupported"].([]any); ok && len(unsupported) != 0 {
				t.Fatalf("expected no unsupported details, got %#v", unsupported)
			}

			statements, ok := payload["statements"].([]any)
			if !ok || len(statements) != 1 {
				t.Fatalf("expected one statement, got %#v", payload["statements"])
			}
			statement, ok := statements[0].(map[string]any)
			if !ok {
				t.Fatalf("expected statement object, got %#v", statements[0])
			}

			findings, ok := statement["findings"].([]any)
			if !ok || len(findings) == 0 {
				t.Fatalf("expected at least one finding, got %#v", statement["findings"])
			}

			wantRuleIDs := map[string]bool{}
			for _, id := range tt.wantRuleIDs {
				wantRuleIDs[id] = false
			}
			for _, item := range findings {
				finding, ok := item.(map[string]any)
				if !ok {
					continue
				}
				ruleID, _ := finding["rule_id"].(string)
				if _, expected := wantRuleIDs[ruleID]; expected {
					wantRuleIDs[ruleID] = true
				}
			}
			for ruleID, found := range wantRuleIDs {
				if !found {
					t.Fatalf("expected finding with rule_id %s, got %#v", ruleID, findings)
				}
			}
		})
	}
}

func TestHandlerAuditPostgreSQLDomainLifecycleRuleCoverage(t *testing.T) {
	if _, err := appaudit.Parse(context.Background(), "SELECT 1", spec.DialectPostgreSQL); err != nil {
		t.Skip("skipping: PG-capable build required for domain lifecycle rule coverage test")
	}
	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	tests := []struct {
		name        string
		sql         string
		wantRuleIDs []string
	}{
		{
			name:        "create_domain_notice",
			sql:         `CREATE DOMAIN email AS text CHECK (VALUE <> '');`,
			wantRuleIDs: []string{"ddl.pg.create_domain.notice"},
		},
		{
			name:        "alter_domain_add_constraint",
			sql:         `ALTER DOMAIN email ADD CONSTRAINT email_not_empty CHECK (VALUE <> '');`,
			wantRuleIDs: []string{"ddl.pg.alter_domain.constraint.notice"},
		},
		{
			name:        "alter_domain_rename",
			sql:         `ALTER DOMAIN email RENAME TO contact_email;`,
			wantRuleIDs: []string{"ddl.pg.alter_domain.rename.notice"},
		},
		{
			name:        "drop_domain_cascade",
			sql:         `DROP DOMAIN IF EXISTS email CASCADE;`,
			wantRuleIDs: []string{"ddl.pg.drop_domain.advisory", "ddl.pg.drop_domain.cascade.warn"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := `{"sql":"` + strings.ReplaceAll(tt.sql, `"`, `\"`) + `","dialect":"postgresql"}`
			req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
			}

			var payload map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if unsupported, ok := payload["unsupported"].([]any); ok && len(unsupported) != 0 {
				t.Fatalf("expected no unsupported details, got %#v", unsupported)
			}

			statements, ok := payload["statements"].([]any)
			if !ok || len(statements) != 1 {
				t.Fatalf("expected one statement, got %#v", payload["statements"])
			}
			statement, ok := statements[0].(map[string]any)
			if !ok {
				t.Fatalf("expected statement object, got %#v", statements[0])
			}

			findings, ok := statement["findings"].([]any)
			if !ok || len(findings) == 0 {
				t.Fatalf("expected at least one finding, got %#v", statement["findings"])
			}

			wantRuleIDs := map[string]bool{}
			for _, id := range tt.wantRuleIDs {
				wantRuleIDs[id] = false
			}
			for _, item := range findings {
				finding, ok := item.(map[string]any)
				if !ok {
					continue
				}
				ruleID, _ := finding["rule_id"].(string)
				if _, expected := wantRuleIDs[ruleID]; expected {
					wantRuleIDs[ruleID] = true
				}
			}
			for ruleID, found := range wantRuleIDs {
				if !found {
					t.Fatalf("expected finding with rule_id %s, got %#v", ruleID, findings)
				}
			}
		})
	}
}

func TestHandlerAuditPostgreSQLTablePrivilegeDCLRuleCoverage(t *testing.T) {
	if _, err := appaudit.Parse(context.Background(), "SELECT 1", spec.DialectPostgreSQL); err != nil {
		t.Skip("skipping: PG-capable build required for table privilege DCL rule coverage test")
	}
	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	tests := []struct {
		name        string
		sql         string
		wantRuleIDs []string
	}{
		{
			name:        "grant_select_notice",
			sql:         `GRANT SELECT ON TABLE users TO analyst;`,
			wantRuleIDs: []string{"ddl.pg.grant.table_privilege.notice"},
		},
		{
			name:        "grant_all_duplicate",
			sql:         `GRANT ALL PRIVILEGES ON TABLE users TO analyst;`,
			wantRuleIDs: []string{"ddl.pg.grant.table_privilege.notice", "ddl.pg.grant.table_privilege.all.warn"},
		},
		{
			name:        "revoke_all_cascade_duplicate",
			sql:         `REVOKE ALL PRIVILEGES ON TABLE users FROM analyst CASCADE;`,
			wantRuleIDs: []string{"ddl.pg.revoke.table_privilege.notice", "ddl.pg.revoke.table_privilege.cascade.warn"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := `{"sql":"` + strings.ReplaceAll(tt.sql, `"`, `\"`) + `","dialect":"postgresql"}`
			req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
			}

			var payload map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if unsupported, ok := payload["unsupported"].([]any); ok && len(unsupported) != 0 {
				t.Fatalf("expected no unsupported details, got %#v", unsupported)
			}

			statements, ok := payload["statements"].([]any)
			if !ok || len(statements) != 1 {
				t.Fatalf("expected one statement, got %#v", payload["statements"])
			}
			statement, ok := statements[0].(map[string]any)
			if !ok {
				t.Fatalf("expected statement object, got %#v", statements[0])
			}

			findings, ok := statement["findings"].([]any)
			if !ok || len(findings) == 0 {
				t.Fatalf("expected at least one finding, got %#v", statement["findings"])
			}

			wantRuleIDs := map[string]bool{}
			for _, id := range tt.wantRuleIDs {
				wantRuleIDs[id] = false
			}
			for _, item := range findings {
				finding, ok := item.(map[string]any)
				if !ok {
					continue
				}
				ruleID, _ := finding["rule_id"].(string)
				if _, expected := wantRuleIDs[ruleID]; expected {
					wantRuleIDs[ruleID] = true
				}
			}
			for ruleID, found := range wantRuleIDs {
				if !found {
					t.Fatalf("expected finding with rule_id %s, got %#v", ruleID, findings)
				}
			}
		})
	}
}

func TestHandlerAuditPostgreSQLExtensionLifecycleRuleCoverage(t *testing.T) {
	if _, err := appaudit.Parse(context.Background(), "SELECT 1", spec.DialectPostgreSQL); err != nil {
		t.Skip("skipping: PG-capable build required for extension lifecycle rule coverage test")
	}
	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	tests := []struct {
		name        string
		sql         string
		wantRuleIDs []string
	}{
		{
			name:        "create_extension_notice",
			sql:         `CREATE EXTENSION pg_trgm;`,
			wantRuleIDs: []string{"ddl.pg.create_extension.notice"},
		},
		{
			name:        "create_extension_cascade",
			sql:         `CREATE EXTENSION pg_trgm CASCADE;`,
			wantRuleIDs: []string{"ddl.pg.create_extension.notice", "ddl.pg.create_extension.cascade.warn"},
		},
		{
			name:        "alter_extension_update_notice",
			sql:         `ALTER EXTENSION pg_trgm UPDATE;`,
			wantRuleIDs: []string{"ddl.pg.alter_extension.update.notice"},
		},
		{
			name:        "alter_extension_set_schema_notice",
			sql:         `ALTER EXTENSION pg_trgm SET SCHEMA extensions;`,
			wantRuleIDs: []string{"ddl.pg.alter_extension.set_schema.notice"},
		},
		{
			name:        "drop_extension_cascade",
			sql:         `DROP EXTENSION IF EXISTS pg_trgm CASCADE;`,
			wantRuleIDs: []string{"ddl.pg.drop_extension.advisory", "ddl.pg.drop_extension.cascade.warn"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := `{"sql":"` + strings.ReplaceAll(tt.sql, `"`, `\"`) + `","dialect":"postgresql"}`
			req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
			}

			var payload map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if unsupported, ok := payload["unsupported"].([]any); ok && len(unsupported) != 0 {
				t.Fatalf("expected no unsupported details, got %#v", unsupported)
			}

			statements, ok := payload["statements"].([]any)
			if !ok || len(statements) != 1 {
				t.Fatalf("expected one statement, got %#v", payload["statements"])
			}
			statement, ok := statements[0].(map[string]any)
			if !ok {
				t.Fatalf("expected statement object, got %#v", statements[0])
			}

			findings, ok := statement["findings"].([]any)
			if !ok || len(findings) == 0 {
				t.Fatalf("expected at least one finding, got %#v", statement["findings"])
			}

			wantRuleIDs := map[string]bool{}
			for _, id := range tt.wantRuleIDs {
				wantRuleIDs[id] = false
			}
			for _, item := range findings {
				finding, ok := item.(map[string]any)
				if !ok {
					continue
				}
				ruleID, _ := finding["rule_id"].(string)
				if _, expected := wantRuleIDs[ruleID]; expected {
					wantRuleIDs[ruleID] = true
				}
			}
			for ruleID, found := range wantRuleIDs {
				if !found {
					t.Fatalf("expected finding with rule_id %s, got %#v", ruleID, findings)
				}
			}
		})
	}
}

func TestHandlerAuditDatabaseSchemaLifecycleRules(t *testing.T) {
	tests := []struct {
		name       string
		sql        string
		dialect    string
		wantRuleID string
	}{
		{
			name:       "mysql_create_database_notice",
			sql:        "CREATE DATABASE app;",
			dialect:    "mysql",
			wantRuleID: "ddl.database.create.notice",
		},
		{
			name:       "mysql_drop_database_warn",
			sql:        "DROP DATABASE app;",
			dialect:    "mysql",
			wantRuleID: "ddl.database.drop.warn",
		},
		{
			name:       "tidb_create_database_notice",
			sql:        "CREATE DATABASE app;",
			dialect:    "tidb",
			wantRuleID: "ddl.database.create.notice",
		},
		{
			name:       "tidb_drop_database_warn",
			sql:        "DROP DATABASE app;",
			dialect:    "tidb",
			wantRuleID: "ddl.database.drop.warn",
		},
		{
			name:       "tidb_create_schema_synonym_notice",
			sql:        "CREATE SCHEMA app;",
			dialect:    "tidb",
			wantRuleID: "ddl.database.create.notice",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler, err := NewHandler("", "test-build")
			if err != nil {
				t.Fatalf("new handler: %v", err)
			}

			body := `{"sql":"` + tt.sql + `","dialect":"` + tt.dialect + `"}`
			req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
			}

			var payload map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			statements, ok := payload["statements"].([]any)
			if !ok || len(statements) != 1 {
				t.Fatalf("expected one statement, got %#v", payload["statements"])
			}
			statement, _ := statements[0].(map[string]any)
			findings, ok := statement["findings"].([]any)
			if !ok || len(findings) < 1 {
				t.Fatalf("expected at least one finding, got %#v", statement["findings"])
			}

			found := false
			for _, item := range findings {
				finding, ok := item.(map[string]any)
				if !ok {
					continue
				}
				ruleID, _ := finding["rule_id"].(string)
				if ruleID == tt.wantRuleID {
					found = true
				}
				if strings.HasPrefix(ruleID, "ddl.pg.") {
					t.Fatalf("MySQL/TiDB HTTP audit must not emit PG rule %q", ruleID)
				}
			}
			if !found {
				t.Fatalf("expected rule_id %q, got %#v", tt.wantRuleID, findings)
			}
		})
	}
}
