// Package httpapi verifies metadata-aware HTTP audit execution wiring.
package httpapi

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	auditmeta "github.com/Fanduzi/DeltaScope/internal/application/auditmeta"
	"github.com/Fanduzi/DeltaScope/internal/application/online"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
	"github.com/Fanduzi/DeltaScope/internal/infrastructure/runtimeconfig"
	"github.com/Fanduzi/DeltaScope/pkg/deltascope"
)

type metadataAuditTestClient struct {
	version        string
	closed         bool
	detectDialect  spec.Dialect
	tableCalls     []string
	indexCalls     []string
	indexSchemas   []string
	indexDialects  []spec.Dialect
	indexTable     string
	snapshot       *spec.TableSnapshot
	objectSnapshot *spec.ObjectSnapshot
	objectCalls    []spec.ObjectLookupRequest
}

func (c *metadataAuditTestClient) LoadInstanceFacts(_ context.Context, dialect spec.Dialect, _ string) (*spec.InstanceFacts, error) {
	if c.version != "" {
		return &spec.InstanceFacts{Version: c.version}, nil
	}
	// Mirror real servers: a TiDB endpoint reports its compatibility banner,
	// anything else is a plain MySQL banner.
	version := "8.0.36"
	if dialect == spec.DialectTiDB {
		version = "8.0.11-TiDB-v8.5.0"
	}
	return &spec.InstanceFacts{Version: version}, nil
}

func (c *metadataAuditTestClient) LoadTableSnapshot(_ context.Context, _ spec.Dialect, _ string, table string) (*spec.TableSnapshot, error) {
	c.tableCalls = append(c.tableCalls, table)
	if c.snapshot != nil {
		return c.snapshot, nil
	}
	return &spec.TableSnapshot{Options: map[string]string{"cache_status": "disable"}, Exists: true}, nil
}

func (c *metadataAuditTestClient) DetectDialect(context.Context) (spec.Dialect, error) {
	if c.detectDialect == "" {
		return spec.DialectMySQL, nil
	}
	return c.detectDialect, nil
}

func (c *metadataAuditTestClient) FindSchemasForTable(context.Context, string) ([]string, error) {
	return []string{"app"}, nil
}

func (c *metadataAuditTestClient) ResolveTableForIndex(_ context.Context, dialect spec.Dialect, schema string, index string) (string, error) {
	c.indexCalls = append(c.indexCalls, index)
	c.indexDialects = append(c.indexDialects, dialect)
	c.indexSchemas = append(c.indexSchemas, schema)
	return c.indexTable, nil
}

func (c *metadataAuditTestClient) Close() error {
	c.closed = true
	return nil
}

func (c *metadataAuditTestClient) ResolveObject(_ context.Context, _ spec.Dialect, req spec.ObjectLookupRequest) (*spec.ObjectSnapshot, error) {
	c.objectCalls = append(c.objectCalls, req)
	return c.objectSnapshot, nil
}

func newTestRegistry(t *testing.T, connID string, opts ...func(*runtimeconfig.ConnectionConfig)) *runtimeconfig.Registry {
	t.Helper()
	t.Setenv("TEST_DB_PASSWORD", "secret")
	t.Setenv("TEST_API_KEY_SECRET", "test-key-value")

	conn := runtimeconfig.ConnectionConfig{
		ID:               connID,
		Dialect:          "mysql",
		Host:             "127.0.0.1",
		Port:             3306,
		User:             "root",
		PasswordEnv:      "TEST_DB_PASSWORD",
		Schema:           "app",
		Purposes:         []string{"audit"},
		AllowedAPIKeyIDs: []string{"default-key"},
	}
	for _, opt := range opts {
		opt(&conn)
	}

	cfg := runtimeconfig.Config{
		HTTP: runtimeconfig.HTTPConfig{
			Auth: runtimeconfig.AuthConfig{
				Enabled: true,
				Keys:    []runtimeconfig.APIKeyConfig{{ID: "default-key", SecretEnv: "TEST_API_KEY_SECRET"}},
			},
		},
		Metadata: runtimeconfig.MetadataConfig{
			Connections: []runtimeconfig.ConnectionConfig{conn},
		},
	}
	reg, err := runtimeconfig.ValidateAndBuildRegistry(cfg)
	if err != nil {
		t.Fatalf("build registry: %v", err)
	}
	return reg
}

func newTestRegistryWithAuth(t *testing.T, connID string, keyID string, allowedKeyIDs []string) *runtimeconfig.Registry {
	t.Helper()
	t.Setenv("TEST_DB_PASSWORD", "secret")
	t.Setenv("TEST_API_KEY_SECRET", "test-key-value")
	t.Setenv("TEST_OTHER_KEY_SECRET", "other-key-value")

	cfg := runtimeconfig.Config{
		HTTP: runtimeconfig.HTTPConfig{
			Auth: runtimeconfig.AuthConfig{
				Enabled: true,
				Keys: []runtimeconfig.APIKeyConfig{
					{ID: keyID, SecretEnv: "TEST_API_KEY_SECRET"},
					{ID: "other-key", SecretEnv: "TEST_OTHER_KEY_SECRET"},
				},
			},
		},
		Metadata: runtimeconfig.MetadataConfig{
			Connections: []runtimeconfig.ConnectionConfig{
				{
					ID:               connID,
					Dialect:          "mysql",
					Host:             "127.0.0.1",
					Port:             3306,
					User:             "root",
					PasswordEnv:      "TEST_DB_PASSWORD",
					Schema:           "app",
					Purposes:         []string{"audit"},
					AllowedAPIKeyIDs: allowedKeyIDs,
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

func TestExecuteAuditRequestReturnsOfflineContext(t *testing.T) {
	var captured deltascope.Request

	response, err := executeAuditRequest(context.Background(), auditRequest{
		SQL:     "delete from users",
		Dialect: deltascope.DialectMySQL,
	}, "", func(_ context.Context, request deltascope.Request) (deltascope.Result, error) {
		captured = request
		return deltascope.Result{Verdict: deltascope.VerdictReject}, nil
	}, MetadataConfig{}, nil, "")
	if err != nil {
		t.Fatalf("execute audit request: %v", err)
	}
	if response.Context == nil {
		t.Fatalf("expected additive context")
	}
	if response.Context.Mode != "offline" {
		t.Fatalf("expected offline mode, got %#v", response.Context.Mode)
	}
	if response.Context.MetadataSource != "none" {
		t.Fatalf("expected metadata source none, got %#v", response.Context.MetadataSource)
	}
	if captured.MetadataProvider != nil {
		t.Fatalf("expected offline request to avoid metadata provider")
	}
}

func TestExecuteAuditRequestReturnsMetadataAwareContextForRegistryConnection(t *testing.T) {
	previous := prepareHTTPMetadataAudit
	client := &metadataAuditTestClient{}
	prepareHTTPMetadataAudit = func(_ context.Context, request auditmeta.Request) (*auditmeta.PreparedAudit, error) {
		if request.Connection.Host != "127.0.0.1" || request.Connection.User != "root" || request.Connection.Password != "secret" {
			t.Fatalf("unexpected connection config: %#v", request.Connection)
		}
		return &auditmeta.PreparedAudit{
			Client:        client,
			Dialect:       spec.DialectMySQL,
			Schema:        "app",
			DialectSource: "detected",
			SchemaSource:  "request",
		}, nil
	}
	t.Cleanup(func() { prepareHTTPMetadataAudit = previous })

	reg := newTestRegistry(t, "test-conn")

	var captured deltascope.Request
	response, err := executeAuditRequest(context.Background(), auditRequest{
		SQL:          "delete from users",
		ConnectionID: "test-conn",
	}, "", func(ctx context.Context, request deltascope.Request) (deltascope.Result, error) {
		captured = request
		if request.MetadataProvider == nil {
			t.Fatalf("expected metadata provider")
		}
		if _, err := request.MetadataProvider.LoadInstanceFacts(ctx, request.Dialect, request.Schema); err != nil {
			t.Fatalf("load instance facts: %v", err)
		}
		return deltascope.Result{Verdict: deltascope.VerdictReject}, nil
	}, MetadataConfig{}, reg, "default-key")
	if err != nil {
		t.Fatalf("execute audit request: %v", err)
	}
	if response.Context == nil {
		t.Fatalf("expected additive context")
	}
	if response.Context.Mode != "metadata-aware" {
		t.Fatalf("expected metadata-aware mode, got %#v", response.Context.Mode)
	}
	if response.Context.MetadataSource != "registry" {
		t.Fatalf("expected registry metadata source, got %#v", response.Context.MetadataSource)
	}
	if captured.Schema != "app" {
		t.Fatalf("expected schema to flow to public audit request, got %#v", captured.Schema)
	}
	if captured.Dialect != deltascope.DialectMySQL {
		t.Fatalf("expected mysql dialect, got %#v", captured.Dialect)
	}
	if !client.closed {
		t.Fatalf("expected metadata client close to be called")
	}
}

func TestHandlerRegistryAuditDialect(t *testing.T) {
	registry := newTestRegistryAuthDisabled(t, "fixture", []string{"audit"})
	previous := prepareHTTPMetadataAudit
	t.Cleanup(func() { prepareHTTPMetadataAudit = previous })

	for _, tc := range []struct {
		name     string
		field    string
		detected spec.Dialect
		status   int
		code     string
	}{
		{"registry default", "", spec.DialectMySQL, http.StatusOK, ""},
		{"matching request", `,"dialect":"mysql"`, spec.DialectMySQL, http.StatusOK, ""},
		{"override", `,"dialect":" TiDB "`, spec.DialectTiDB, http.StatusOK, ""},
		{"live mismatch", `,"dialect":"postgresql"`, spec.DialectMySQL, http.StatusBadRequest, "dialect_mismatch"},
		{"invalid request", `,"dialect":"unknown"`, spec.DialectMySQL, http.StatusBadRequest, "bad_request"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &metadataAuditTestClient{detectDialect: tc.detected}
			opened := false
			prepareHTTPMetadataAudit = func(ctx context.Context, req auditmeta.Request) (*auditmeta.PreparedAudit, error) {
				req.OpenClient = func(conn auditmeta.ConnectionConfig) (auditmeta.Client, error) {
					opened = true
					if conn.Dialect != spec.DialectMySQL {
						t.Errorf("connection dialect = %q, want registry mysql", conn.Dialect)
					}
					return client, nil
				}
				return auditmeta.Prepare(ctx, req)
			}
			handler, err := NewHandler("", "test", WithRegistry(registry))
			if err != nil {
				t.Fatal(err)
			}
			status, body := postT04BAudit(t, handler, `{"sql":"SELECT 1","connection_id":"fixture"`+tc.field+`}`)
			if status != tc.status {
				t.Fatalf("status = %d, want %d: %v", status, tc.status, body)
			}
			if wantOpen := tc.code != "bad_request"; opened != wantOpen || client.closed != wantOpen {
				t.Fatalf("metadata opened = %t, closed = %t, want both %t", opened, client.closed, wantOpen)
			}
			if tc.code != "" {
				if got := body["error"].(map[string]any)["code"]; got != tc.code {
					t.Fatalf("code = %v, want %q", got, tc.code)
				}
				return
			}
			runContext := body["context"].(map[string]any)
			if runContext["dialect"] != string(tc.detected) || runContext["dialect_source"] != "detected" {
				t.Fatalf("unexpected audit context: %v", runContext)
			}
		})
	}
}

func TestHandlerRegistryAuditUsesPreflightPolicy(t *testing.T) {
	registry := newTestRegistryAuthDisabled(t, "fixture", []string{"audit"})
	dir := t.TempDir()
	path := filepath.Join(dir, "policy.yaml")
	if err := os.WriteFile(path, []byte("preset: safety\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", filepath.Join(dir, "missing-temp-dir"))

	previous := prepareHTTPMetadataAudit
	t.Cleanup(func() { prepareHTTPMetadataAudit = previous })
	prepared, audited := 0, 0
	prepareHTTPMetadataAudit = func(context.Context, auditmeta.Request) (*auditmeta.PreparedAudit, error) {
		prepared++
		// The current request must use the policy already validated before opening.
		if err := os.WriteFile(path, []byte("preset: ["), 0o600); err != nil {
			return nil, err
		}
		return &auditmeta.PreparedAudit{Client: &metadataAuditTestClient{}, Dialect: spec.DialectMySQL, Schema: "app"}, nil
	}
	handler, err := NewHandler(path, "test", WithRegistry(registry), WithAuditFunc(func(ctx context.Context, req deltascope.Request) (deltascope.Result, error) {
		audited++
		if req.ConfigPath != path || req.Preset != " safety " {
			t.Errorf("audit hook received config path %q and preset %q", req.ConfigPath, req.Preset)
		}
		return deltascope.Audit(ctx, req)
	}))
	if err != nil {
		t.Fatal(err)
	}

	const request = `{"sql":"SELECT 1","connection_id":"fixture","preset":" safety "}`
	status, body := postT04BAudit(t, handler, request)
	if status != http.StatusOK || body["verdict"] != "pass" {
		t.Fatalf("preflight snapshot: status = %d, body = %v", status, body)
	}

	status, body = postT04BAudit(t, handler, request)
	if status != http.StatusInternalServerError || body["error"].(map[string]any)["code"] != "config_invalid" {
		t.Fatalf("invalid YAML: status = %d, body = %v", status, body)
	}
	if err := os.WriteFile(path, []byte("preset: strict\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	status, body = postT04BAudit(t, handler, request)
	if status != http.StatusBadRequest || body["error"].(map[string]any)["code"] != "bad_request" {
		t.Fatalf("preset conflict: status = %d, body = %v", status, body)
	}
	if prepared != 1 || audited != 1 {
		t.Fatalf("prepared = %d, audited = %d, want one call each", prepared, audited)
	}
}

func TestExecuteAuditRequestReturnsConnectionNotFoundForMissingID(t *testing.T) {
	reg := newTestRegistry(t, "test-conn")

	_, err := executeAuditRequest(context.Background(), auditRequest{
		SQL:          "delete from users",
		ConnectionID: "nonexistent",
	}, "", func(context.Context, deltascope.Request) (deltascope.Result, error) {
		t.Fatalf("auditFn should not be called for missing connection")
		return deltascope.Result{}, nil
	}, MetadataConfig{}, reg, "")
	if err == nil {
		t.Fatalf("expected error for missing connection")
	}
	if !errors.Is(err, online.ErrConnectionNotFound) {
		t.Fatalf("expected ErrConnectionNotFound, got %v", err)
	}
}

func TestExecuteAuditRequestReturnsConnectionNotFoundWhenRegistryNil(t *testing.T) {
	_, err := executeAuditRequest(context.Background(), auditRequest{
		SQL:          "delete from users",
		ConnectionID: "test-conn",
	}, "", func(context.Context, deltascope.Request) (deltascope.Result, error) {
		t.Fatalf("auditFn should not be called when registry is nil")
		return deltascope.Result{}, nil
	}, MetadataConfig{}, nil, "")
	if err == nil {
		t.Fatalf("expected error when registry is nil")
	}
	if !errors.Is(err, online.ErrConnectionNotFound) {
		t.Fatalf("expected ErrConnectionNotFound, got %v", err)
	}
}

func TestExecuteAuditRequestReturnsNotAuthorizedWhenPrincipalNotAllowed(t *testing.T) {
	previous := prepareHTTPMetadataAudit
	prepareHTTPMetadataAudit = func(_ context.Context, _ auditmeta.Request) (*auditmeta.PreparedAudit, error) {
		t.Fatalf("prepare should not be called when principal is not authorized")
		return nil, nil
	}
	t.Cleanup(func() { prepareHTTPMetadataAudit = previous })

	reg := newTestRegistryWithAuth(t, "test-conn", "key-1", []string{"other-key"})

	_, err := executeAuditRequest(context.Background(), auditRequest{
		SQL:          "delete from users",
		ConnectionID: "test-conn",
	}, "", func(context.Context, deltascope.Request) (deltascope.Result, error) {
		t.Fatalf("auditFn should not be called when unauthorized")
		return deltascope.Result{}, nil
	}, MetadataConfig{}, reg, "key-1")
	if err == nil {
		t.Fatalf("expected authorization error")
	}
	if !errors.Is(err, online.ErrPrincipalNotAllowed) {
		t.Fatalf("expected ErrPrincipalNotAllowed, got %v", err)
	}
}

func TestExecuteAuditRequestAllowsAuthorizedPrincipal(t *testing.T) {
	previous := prepareHTTPMetadataAudit
	client := &metadataAuditTestClient{}
	prepareHTTPMetadataAudit = func(_ context.Context, request auditmeta.Request) (*auditmeta.PreparedAudit, error) {
		return &auditmeta.PreparedAudit{
			Client:        client,
			Dialect:       spec.DialectMySQL,
			Schema:        "app",
			DialectSource: "detected",
			SchemaSource:  "request",
		}, nil
	}
	t.Cleanup(func() { prepareHTTPMetadataAudit = previous })

	reg := newTestRegistryWithAuth(t, "test-conn", "key-1", []string{"key-1"})

	response, err := executeAuditRequest(context.Background(), auditRequest{
		SQL:          "delete from users",
		ConnectionID: "test-conn",
	}, "", func(_ context.Context, _ deltascope.Request) (deltascope.Result, error) {
		return deltascope.Result{Verdict: deltascope.VerdictReject}, nil
	}, MetadataConfig{}, reg, "key-1")
	if err != nil {
		t.Fatalf("execute audit request: %v", err)
	}
	if response.Context == nil {
		t.Fatalf("expected additive context")
	}
	if response.Context.Mode != "metadata-aware" {
		t.Fatalf("expected metadata-aware mode, got %#v", response.Context.Mode)
	}
}

func TestExecuteAuditRequestPassesRegistryConnectTimeout(t *testing.T) {
	previous := prepareHTTPMetadataAudit
	client := &metadataAuditTestClient{}
	var capturedConfig auditmeta.ConnectionConfig
	prepareHTTPMetadataAudit = func(_ context.Context, request auditmeta.Request) (*auditmeta.PreparedAudit, error) {
		capturedConfig = request.Connection
		return &auditmeta.PreparedAudit{
			Client:        client,
			Dialect:       spec.DialectMySQL,
			Schema:        "app",
			DialectSource: "detected",
			SchemaSource:  "request",
		}, nil
	}
	t.Cleanup(func() { prepareHTTPMetadataAudit = previous })

	reg := newTestRegistry(t, "test-conn", func(c *runtimeconfig.ConnectionConfig) {
		c.ConnectTimeout = "5s"
	})

	_, err := executeAuditRequest(context.Background(), auditRequest{
		SQL:          "delete from users",
		ConnectionID: "test-conn",
	}, "", func(_ context.Context, _ deltascope.Request) (deltascope.Result, error) {
		return deltascope.Result{Verdict: deltascope.VerdictReject}, nil
	}, MetadataConfig{}, reg, "default-key")
	if err != nil {
		t.Fatalf("execute audit request: %v", err)
	}
	if capturedConfig.ConnectTimeout != 5*time.Second {
		t.Fatalf("expected ConnectTimeout=5s, got %v", capturedConfig.ConnectTimeout)
	}
}

func TestExecuteAuditRequestUsesRuntimeDefaultWhenRegistryTimeoutUnset(t *testing.T) {
	previous := prepareHTTPMetadataAudit
	client := &metadataAuditTestClient{}
	var capturedConfig auditmeta.ConnectionConfig
	prepareHTTPMetadataAudit = func(_ context.Context, request auditmeta.Request) (*auditmeta.PreparedAudit, error) {
		capturedConfig = request.Connection
		return &auditmeta.PreparedAudit{
			Client:        client,
			Dialect:       spec.DialectMySQL,
			Schema:        "app",
			DialectSource: "detected",
			SchemaSource:  "request",
		}, nil
	}
	t.Cleanup(func() { prepareHTTPMetadataAudit = previous })

	reg := newTestRegistry(t, "test-conn")

	_, err := executeAuditRequest(context.Background(), auditRequest{
		SQL:          "delete from users",
		ConnectionID: "test-conn",
	}, "", func(_ context.Context, _ deltascope.Request) (deltascope.Result, error) {
		return deltascope.Result{Verdict: deltascope.VerdictReject}, nil
	}, MetadataConfig{ConnectTimeout: 7 * time.Second}, reg, "default-key")
	if err != nil {
		t.Fatalf("execute audit request: %v", err)
	}
	if capturedConfig.ConnectTimeout != 7*time.Second {
		t.Fatalf("expected ConnectTimeout=7s from runtime default, got %v", capturedConfig.ConnectTimeout)
	}
}

func TestExecuteAuditRequestRegistryTimeoutOverridesRuntimeDefault(t *testing.T) {
	previous := prepareHTTPMetadataAudit
	client := &metadataAuditTestClient{}
	var capturedConfig auditmeta.ConnectionConfig
	prepareHTTPMetadataAudit = func(_ context.Context, request auditmeta.Request) (*auditmeta.PreparedAudit, error) {
		capturedConfig = request.Connection
		return &auditmeta.PreparedAudit{
			Client:        client,
			Dialect:       spec.DialectMySQL,
			Schema:        "app",
			DialectSource: "detected",
			SchemaSource:  "request",
		}, nil
	}
	t.Cleanup(func() { prepareHTTPMetadataAudit = previous })

	reg := newTestRegistry(t, "test-conn", func(c *runtimeconfig.ConnectionConfig) {
		c.ConnectTimeout = "3s"
	})

	_, err := executeAuditRequest(context.Background(), auditRequest{
		SQL:          "delete from users",
		ConnectionID: "test-conn",
	}, "", func(_ context.Context, _ deltascope.Request) (deltascope.Result, error) {
		return deltascope.Result{Verdict: deltascope.VerdictReject}, nil
	}, MetadataConfig{ConnectTimeout: 7 * time.Second}, reg, "default-key")
	if err != nil {
		t.Fatalf("execute audit request: %v", err)
	}
	if capturedConfig.ConnectTimeout != 3*time.Second {
		t.Fatalf("expected ConnectTimeout=3s from registry override, got %v", capturedConfig.ConnectTimeout)
	}
}

func TestExecuteAuditRequestRequestSchemaOverridesRegistrySchema(t *testing.T) {
	previous := prepareHTTPMetadataAudit
	client := &metadataAuditTestClient{}
	var capturedRequest auditmeta.Request
	prepareHTTPMetadataAudit = func(_ context.Context, request auditmeta.Request) (*auditmeta.PreparedAudit, error) {
		capturedRequest = request
		return &auditmeta.PreparedAudit{
			Client:        client,
			Dialect:       spec.DialectMySQL,
			Schema:        "custom_schema",
			DialectSource: "detected",
			SchemaSource:  "request",
		}, nil
	}
	t.Cleanup(func() { prepareHTTPMetadataAudit = previous })

	reg := newTestRegistry(t, "test-conn")

	response, err := executeAuditRequest(context.Background(), auditRequest{
		SQL:          "delete from users",
		ConnectionID: "test-conn",
		Schema:       "custom_schema",
	}, "", func(_ context.Context, _ deltascope.Request) (deltascope.Result, error) {
		return deltascope.Result{Verdict: deltascope.VerdictReject}, nil
	}, MetadataConfig{}, reg, "default-key")
	if err != nil {
		t.Fatalf("execute audit request: %v", err)
	}
	if capturedRequest.ExplicitSchema != "custom_schema" {
		t.Fatalf("expected explicit schema custom_schema, got %q", capturedRequest.ExplicitSchema)
	}
	if response.Context.Schema != "custom_schema" {
		t.Fatalf("expected schema custom_schema in context, got %q", response.Context.Schema)
	}
}

func TestMapRegistryAuthorizeErrorMapsAllCases(t *testing.T) {
	tests := []struct {
		name     string
		input    error
		expected error
	}{
		{"connection_not_found", runtimeconfig.ErrConnectionNotFound, online.ErrConnectionNotFound},
		{"purpose_not_allowed", runtimeconfig.ErrPurposeNotAllowed, online.ErrPurposeNotAllowed},
		{"principal_not_allowed", runtimeconfig.ErrPrincipalNotAllowed, online.ErrPrincipalNotAllowed},
		{"passthrough", context.Canceled, context.Canceled},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := mapRegistryAuthorizeError(tt.input)
			if !errors.Is(got, tt.expected) {
				t.Fatalf("expected %v, got %v", tt.expected, got)
			}
		})
	}
}

func TestMySQLDropIndexDependencyThroughHTTP(t *testing.T) {
	client := &metadataAuditTestClient{version: "8.0.46", detectDialect: spec.DialectMySQL, snapshot: &spec.TableSnapshot{
		Schema: "app", Exists: true, Table: &spec.Table{Schema: "app", Name: "child"},
		Columns:     []spec.Column{{Name: "column_id", Type: "int"}},
		Indexes:     []spec.Index{{Name: "idx_child", Kind: spec.IndexKindSecondary, Columns: []string{"column_id"}}},
		Constraints: []spec.Constraint{{Type: "foreign_key", Name: "private_fk", Columns: []string{"column_id"}, ReferencedTable: "parent", ReferencedColumns: []string{"id"}}},
	}}
	registry := newTestRegistryAuthDisabled(t, "fixture", []string{"audit"})
	previous := prepareHTTPMetadataAudit
	prepareHTTPMetadataAudit = func(context.Context, auditmeta.Request) (*auditmeta.PreparedAudit, error) {
		return &auditmeta.PreparedAudit{Client: client, Dialect: spec.DialectMySQL, Schema: "app"}, nil
	}
	t.Cleanup(func() { prepareHTTPMetadataAudit = previous })
	handler, err := NewHandler("", "test", WithRegistry(registry))
	if err != nil {
		t.Fatal(err)
	}
	status, body := postT04BAudit(t, handler, `{"sql":"DROP INDEX idx_child ON app.child","dialect":"mysql","schema":"app","connection_id":"fixture"}`)
	if status != 200 || body["verdict"] != "review" {
		t.Fatalf("status=%d body=%v", status, body)
	}
	statements := body["statements"].([]any)
	for _, item := range statements[0].(map[string]any)["findings"].([]any) {
		if item.(map[string]any)["rule_id"] == "ddl.drop_index.foreign_key.warn" {
			return
		}
	}
	t.Fatal("missing FK index warning")
}
