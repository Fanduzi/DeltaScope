// Package httpapi verifies ClickHouse HTTP audit and query-access endpoints.
package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	auditmeta "github.com/Fanduzi/DeltaScope/internal/application/auditmeta"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
	"github.com/Fanduzi/DeltaScope/internal/infrastructure/runtimeconfig"
)

func TestHandlerAuditClickHouseOffline(t *testing.T) {
	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req := httptest.NewRequest(
		http.MethodPost,
		"/v1/audit",
		bytes.NewBufferString(`{"sql":"CREATE TABLE analytics.events (id UInt64) ENGINE = MergeTree();","dialect":"clickhouse"}`),
	)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "ddl.ch.table.order_by.require") {
		t.Fatalf("expected ddl.ch.table.order_by.require, got %s", rec.Body.String())
	}
}

func TestHandlerAuditClickHouseRegistryConnection(t *testing.T) {
	t.Setenv("CH_HTTP_TEST_PW", "secret")
	reg, err := runtimeconfig.ValidateAndBuildRegistry(runtimeconfig.Config{
		Metadata: runtimeconfig.MetadataConfig{
			Connections: []runtimeconfig.ConnectionConfig{
				{
					ID:          "ch_analytics",
					Dialect:     "clickhouse",
					Host:        "127.0.0.1",
					Port:        9000,
					User:        "deltascope",
					Database:    "analytics",
					PasswordEnv: "CH_HTTP_TEST_PW",
					Purposes:    []string{"audit", "query_access"},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("build registry: %v", err)
	}

	prev := prepareHTTPMetadataAudit
	t.Cleanup(func() { prepareHTTPMetadataAudit = prev })
	prepareHTTPMetadataAudit = func(_ context.Context, req auditmeta.Request) (*auditmeta.PreparedAudit, error) {
		if req.Connection.Dialect != spec.DialectClickHouse || req.RequestedDialect != spec.DialectClickHouse {
			t.Fatalf("unexpected dialect in prepare request: %+v", req)
		}
		client := &metadataAuditTestClient{
			version:       "ClickHouse 26.8.1.42",
			detectDialect: spec.DialectClickHouse,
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
			SchemaSource:  "database",
		}, nil
	}

	handler, err := NewHandler("", "test-build", WithRegistry(reg))
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	req := httptest.NewRequest(
		http.MethodPost,
		"/v1/audit",
		bytes.NewBufferString(`{"sql":"ALTER TABLE events ADD COLUMN event_id UInt64;","dialect":"clickhouse","connection_id":"ch_analytics"}`),
	)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "ddl.ch.alter.add_column.exists.forbid") {
		t.Fatalf("expected duplicate column blocker, got %s", rec.Body.String())
	}
}

func TestHandlerQueryAccessClickHouseOfflineAndOnlineFailClosed(t *testing.T) {
	t.Setenv("CH_HTTP_QA_PW", "secret")
	reg, err := runtimeconfig.ValidateAndBuildRegistry(runtimeconfig.Config{
		Metadata: runtimeconfig.MetadataConfig{
			Connections: []runtimeconfig.ConnectionConfig{
				{
					ID:          "ch_analytics",
					Dialect:     "clickhouse",
					Host:        "127.0.0.1",
					Port:        9000,
					User:        "deltascope",
					Database:    "analytics",
					PasswordEnv: "CH_HTTP_QA_PW",
					Purposes:    []string{"query_access"},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("build registry: %v", err)
	}

	handler, err := NewHandler("", "test-build", WithRegistry(reg))
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	// Offline ClickHouse Query Access succeeds.
	offlineReq := httptest.NewRequest(
		http.MethodPost,
		"/v1/query-access/analyze",
		bytes.NewBufferString(`{"sql":"SELECT event_id FROM analytics.events WHERE tenant = 'acme'","dialect":"clickhouse"}`),
	)
	offlineReq.Header.Set("Content-Type", "application/json")
	offlineRec := httptest.NewRecorder()
	handler.ServeHTTP(offlineRec, offlineReq)
	if offlineRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for offline ClickHouse QA, got %d: %s", offlineRec.Code, offlineRec.Body.String())
	}
	var qaResp map[string]any
	if err := json.Unmarshal(offlineRec.Body.Bytes(), &qaResp); err != nil {
		t.Fatalf("decode QA response: %v", err)
	}
	if qaResp["admission"] != "admissible" {
		t.Fatalf("expected admissible, got %#v", qaResp)
	}

	// Online ClickHouse Query Access fails closed with bounded error.
	onlineReq := httptest.NewRequest(
		http.MethodPost,
		"/v1/query-access/analyze",
		bytes.NewBufferString(`{"sql":"SELECT event_id FROM analytics.events","connection_id":"ch_analytics"}`),
	)
	onlineReq.Header.Set("Content-Type", "application/json")
	onlineRec := httptest.NewRecorder()
	handler.ServeHTTP(onlineRec, onlineReq)
	if onlineRec.Code == http.StatusOK {
		t.Fatalf("expected online ClickHouse Query Access to fail closed, got 200: %s", onlineRec.Body.String())
	}
}
