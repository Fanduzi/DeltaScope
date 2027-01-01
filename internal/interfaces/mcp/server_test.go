// Package mcpapi verifies the MCP interface bootstrap and tool surface.
package mcpapi

import (
	"context"
	"encoding/json"
	"iter"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	appaudit "github.com/Fanduzi/DeltaScope/internal/application/audit"
	auditmeta "github.com/Fanduzi/DeltaScope/internal/application/auditmeta"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestNewServerExposesCoreTools(t *testing.T) {
	t.Parallel()

	server := NewServer(Config{Version: "test-version"})

	session, err := connectClientSession(context.Background(), server)
	if err != nil {
		t.Fatalf("connect session: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	got, err := collectToolNames(context.Background(), session.Tools(context.Background(), nil))
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}

	want := []string{"audit_sql", "describe_rule", "get_capabilities", "list_rules"}
	if !slices.Equal(got, want) {
		t.Fatalf("tool names mismatch:\nwant: %#v\ngot:  %#v", want, got)
	}
}

func TestNewServerPublishesOutputSchemasForCoreTools(t *testing.T) {
	t.Parallel()

	server := NewServer(Config{Version: "test-version"})

	session, err := connectClientSession(context.Background(), server)
	if err != nil {
		t.Fatalf("connect session: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	tools, err := collectTools(context.Background(), session.Tools(context.Background(), nil))
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}

	required := map[string][]string{
		"audit_sql":        {"verdict", "context"},
		"describe_rule":    {"rule_id", "summary"},
		"list_rules":       {"count", "total", "rules", "dialect", "level", "kind", "category", "preset", "offset", "limit", "has_more"},
		"get_capabilities": {"dialects", "audit_modes", "query_access"},
	}

	for name, props := range required {
		tool, ok := tools[name]
		if !ok {
			t.Fatalf("missing tool %q", name)
		}
		if tool.OutputSchema == nil {
			t.Fatalf("tool %q missing output schema", name)
		}
		schema, ok := tool.OutputSchema.(map[string]any)
		if !ok {
			t.Fatalf("tool %q output schema type = %T", name, tool.OutputSchema)
		}
		propertyMap, ok := schema["properties"].(map[string]any)
		if !ok {
			t.Fatalf("tool %q schema missing properties: %#v", name, tool.OutputSchema)
		}
		for _, prop := range props {
			if _, ok := propertyMap[prop]; !ok {
				t.Fatalf("tool %q schema missing property %q: %#v", name, prop, propertyMap)
			}
		}
	}

	listSchema, ok := tools["list_rules"].OutputSchema.(map[string]any)
	if !ok {
		t.Fatalf("list_rules output schema type = %T", tools["list_rules"].OutputSchema)
	}
	listProps, ok := listSchema["properties"].(map[string]any)
	if !ok {
		t.Fatalf("list_rules schema missing properties: %#v", listSchema)
	}
	rulesProp, ok := listProps["rules"].(map[string]any)
	if !ok {
		t.Fatalf("list_rules schema missing rules: %#v", listProps)
	}
	ruleItems, ok := rulesProp["items"].(map[string]any)
	if !ok {
		t.Fatalf("list_rules rules missing items: %#v", rulesProp)
	}
	ruleProps, ok := ruleItems["properties"].(map[string]any)
	if !ok {
		t.Fatalf("list_rules rule items missing properties: %#v", ruleItems)
	}
	for _, prop := range []string{"rule_id", "level", "dialect", "kind", "summary"} {
		if _, ok := ruleProps[prop]; !ok {
			t.Fatalf("list_rules compact row missing %q: %#v", prop, ruleProps)
		}
	}
	for _, prop := range []string{"description", "why", "risk", "suggestion", "config_example", "trigger_example"} {
		if _, ok := ruleProps[prop]; ok {
			t.Fatalf("list_rules compact row still publishes full-body field %q", prop)
		}
	}

	capabilitiesSchema, ok := tools["get_capabilities"].OutputSchema.(map[string]any)
	if !ok {
		t.Fatalf("get_capabilities output schema type = %T", tools["get_capabilities"].OutputSchema)
	}
	capabilitiesProps, ok := capabilitiesSchema["properties"].(map[string]any)
	if !ok {
		t.Fatalf("get_capabilities schema missing properties: %#v", capabilitiesSchema)
	}
	queryAccessSchema, ok := capabilitiesProps["query_access"].(map[string]any)
	if !ok {
		t.Fatalf("get_capabilities schema missing query_access: %#v", capabilitiesProps)
	}
	queryAccessProps, ok := queryAccessSchema["properties"].(map[string]any)
	if !ok {
		t.Fatalf("get_capabilities query_access missing properties: %#v", queryAccessSchema)
	}
	for _, prop := range []string{"available", "surfaces"} {
		if _, ok := queryAccessProps[prop]; !ok {
			t.Fatalf("get_capabilities query_access missing %q: %#v", prop, queryAccessProps)
		}
	}

	auditTool := tools["audit_sql"]
	auditSchema, ok := auditTool.OutputSchema.(map[string]any)
	if !ok {
		t.Fatalf("audit_sql output schema type = %T", auditTool.OutputSchema)
	}
	properties, ok := auditSchema["properties"].(map[string]any)
	if !ok {
		t.Fatalf("audit_sql schema missing properties: %#v", auditTool.OutputSchema)
	}
	statements, ok := properties["statements"].(map[string]any)
	if !ok {
		t.Fatalf("audit_sql schema missing statements property: %#v", properties)
	}
	items, ok := statements["items"].(map[string]any)
	if !ok {
		t.Fatalf("audit_sql schema statements missing items: %#v", statements)
	}
	statementProps, ok := items["properties"].(map[string]any)
	if !ok {
		t.Fatalf("audit_sql schema statement items missing properties: %#v", items)
	}
	impactSchema, ok := statementProps["impact"].(map[string]any)
	if !ok {
		t.Fatalf("audit_sql schema missing impact property: %#v", statementProps)
	}
	impactProps, ok := impactSchema["properties"].(map[string]any)
	if !ok {
		t.Fatalf("audit_sql schema impact object missing properties: %#v", impactSchema)
	}
	for _, prop := range []string{"estimated_rows", "estimated_ratio", "risk_level", "confidence", "source", "reason_codes"} {
		if _, ok := impactProps[prop]; !ok {
			t.Fatalf("audit_sql schema impact missing property %q: %#v", prop, impactProps)
		}
	}
}

func TestAuditSQLInputSchemaIncludesConnectionDatabase(t *testing.T) {
	t.Parallel()

	session, err := connectClientSession(context.Background(), NewServer(Config{Version: "test-version"}))
	if err != nil {
		t.Fatalf("connect session: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	tools, err := collectTools(context.Background(), session.Tools(context.Background(), nil))
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	schema, err := json.Marshal(tools["audit_sql"].InputSchema)
	if err != nil {
		t.Fatalf("marshal audit_sql input schema: %v", err)
	}
	if !strings.Contains(string(schema), `"database"`) || !strings.Contains(string(schema), `"schema"`) {
		t.Fatalf("audit_sql input schema must advertise separate database/schema fields: %s", schema)
	}
	if !strings.Contains(string(schema), `"tls_mode"`) || !strings.Contains(string(schema), `"tls_ca_file"`) {
		t.Fatalf("audit_sql input schema must advertise tls_mode and tls_ca_file fields: %s", schema)
	}

	listTool := tools["list_rules"]
	if !strings.Contains(listTool.Description, "dialect") || !strings.Contains(listTool.Description, "limit/offset") {
		t.Fatalf("list_rules description should guide filtering and pagination, got %q", listTool.Description)
	}
	listInputSchema, ok := listTool.InputSchema.(map[string]any)
	if !ok {
		t.Fatalf("list_rules input schema type = %T", listTool.InputSchema)
	}
	listProps, ok := listInputSchema["properties"].(map[string]any)
	if !ok {
		t.Fatalf("list_rules input schema missing properties: %#v", listInputSchema)
	}
	for _, field := range []string{"query", "dialect", "level", "kind", "category", "preset", "limit", "offset"} {
		if _, ok := listProps[field]; !ok {
			t.Fatalf("list_rules input schema missing %q: %#v", field, listProps)
		}
	}
}

func TestGetCapabilitiesConnectionInputsMatchAuditSQLSchema(t *testing.T) {
	t.Parallel()

	session, err := connectClientSession(context.Background(), NewServer(Config{Version: "test-version"}))
	if err != nil {
		t.Fatalf("connect session: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	tools, err := collectTools(context.Background(), session.Tools(context.Background(), nil))
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	auditTool, ok := tools["audit_sql"]
	if !ok {
		t.Fatal("tools/list missing audit_sql")
	}
	inputSchema, ok := auditTool.InputSchema.(map[string]any)
	if !ok {
		t.Fatalf("audit_sql input schema type = %T", auditTool.InputSchema)
	}
	inputProperties, ok := inputSchema["properties"].(map[string]any)
	if !ok {
		t.Fatalf("audit_sql input schema missing properties: %#v", inputSchema)
	}
	connectionSchema, ok := inputProperties["connection"].(map[string]any)
	if !ok {
		t.Fatalf("audit_sql input schema missing connection: %#v", inputProperties)
	}
	connectionProperties, ok := connectionSchema["properties"].(map[string]any)
	if !ok {
		t.Fatalf("audit_sql connection schema missing properties: %#v", connectionSchema)
	}
	fromSchema := make([]string, 0, len(connectionProperties))
	for name := range connectionProperties {
		fromSchema = append(fromSchema, "connection."+name)
	}

	result, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{Name: "get_capabilities"})
	if err != nil {
		t.Fatalf("call get_capabilities: %v", err)
	}
	if result.IsError {
		t.Fatalf("get_capabilities returned tool error: %#v", result)
	}
	capabilities, ok := result.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("get_capabilities structured content type = %T", result.StructuredContent)
	}
	values, ok := capabilities["connection_inputs"].([]any)
	if !ok {
		t.Fatalf("get_capabilities connection_inputs = %#v", capabilities["connection_inputs"])
	}
	fromCapabilities := make([]string, 0, len(values))
	for _, value := range values {
		input, ok := value.(string)
		if !ok {
			t.Fatalf("get_capabilities connection input type = %T", value)
		}
		fromCapabilities = append(fromCapabilities, input)
	}

	want := slices.Clone(fromSchema)
	got := slices.Clone(fromCapabilities)
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("connection input mismatch:\naudit_sql schema: %q\nget_capabilities: %q", want, got)
	}
}

func TestAuditSQLToolReturnsOfflineAuditResultWithContext(t *testing.T) {
	t.Parallel()

	server := NewServer(Config{Version: "test-version"})

	session, err := connectClientSession(context.Background(), server)
	if err != nil {
		t.Fatalf("connect session: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	result, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
		Name:      "audit_sql",
		Arguments: map[string]any{"sql": "delete from users"},
	})
	if err != nil {
		t.Fatalf("call audit_sql: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success result, got tool error: %#v", result)
	}

	body, ok := result.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("expected structured map result, got %T", result.StructuredContent)
	}
	if body["verdict"] != "reject" {
		t.Fatalf("expected reject verdict, got %#v", body["verdict"])
	}

	contextValue, ok := body["context"].(map[string]any)
	if !ok {
		t.Fatalf("expected context map, got %T", body["context"])
	}
	if contextValue["mode"] != "offline" {
		t.Fatalf("expected offline mode, got %#v", contextValue["mode"])
	}
	if contextValue["dialect"] != "mysql" {
		t.Fatalf("expected mysql dialect, got %#v", contextValue["dialect"])
	}
	if contextValue["dialect_source"] != "default" {
		t.Fatalf("expected default dialect source, got %#v", contextValue["dialect_source"])
	}
	if contextValue["metadata_source"] != "none" {
		t.Fatalf("expected none metadata source, got %#v", contextValue["metadata_source"])
	}
	statements, ok := body["statements"].([]any)
	if !ok || len(statements) == 0 {
		t.Fatalf("expected statements array, got %#v", body["statements"])
	}
	statement, ok := statements[0].(map[string]any)
	if !ok {
		t.Fatalf("expected statement object, got %#v", statements[0])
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

	for _, key := range []string{"summary", "statements", "explanation"} {
		if _, ok := body[key]; !ok {
			t.Fatalf("expected key %q in body: %#v", key, maps.Keys(body))
		}
	}
}

func TestAuditSQLToolReturnsStatementImpact(t *testing.T) {
	t.Parallel()

	server := NewServer(Config{Version: "test-version"})

	session, err := connectClientSession(context.Background(), server)
	if err != nil {
		t.Fatalf("connect session: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	result, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
		Name:      "audit_sql",
		Arguments: map[string]any{"sql": "delete from users"},
	})
	if err != nil {
		t.Fatalf("call audit_sql: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success result, got tool error: %#v", result)
	}

	body, ok := result.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("expected structured map result, got %T", result.StructuredContent)
	}
	statements, ok := body["statements"].([]any)
	if !ok || len(statements) == 0 {
		t.Fatalf("expected statements array, got %#v", body["statements"])
	}
	statement, ok := statements[0].(map[string]any)
	if !ok {
		t.Fatalf("expected statement object, got %#v", statements[0])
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

func TestAuditSQLToolReturnsMetadataAwareContextForDirectConnection(t *testing.T) {
	previous := prepareMetadataAudit
	prepareMetadataAudit = func(_ context.Context, request auditmeta.Request) (*auditmeta.PreparedAudit, error) {
		return &auditmeta.PreparedAudit{
			Client:        metadataOnlyClient{},
			Dialect:       spec.DialectTiDB,
			Schema:        "app",
			DialectSource: "detected",
			SchemaSource:  "request",
		}, nil
	}
	t.Cleanup(func() { prepareMetadataAudit = previous })

	server := NewServer(Config{Version: "test-version"})
	session, err := connectClientSession(context.Background(), server)
	if err != nil {
		t.Fatalf("connect session: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	result, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
		Name: "audit_sql",
		Arguments: map[string]any{
			"sql": "delete from users",
			"connection": map[string]any{
				"host":     "127.0.0.1",
				"port":     3306,
				"user":     "root",
				"password": "secret",
				"schema":   "app",
			},
		},
	})
	if err != nil {
		t.Fatalf("call audit_sql: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success result, got tool error: %#v", result)
	}

	body := result.StructuredContent.(map[string]any)
	contextValue := body["context"].(map[string]any)
	if contextValue["mode"] != "metadata-aware" {
		t.Fatalf("expected metadata-aware mode, got %#v", contextValue["mode"])
	}
	if contextValue["dialect"] != "tidb" {
		t.Fatalf("expected tidb dialect, got %#v", contextValue["dialect"])
	}
	if contextValue["schema"] != "app" {
		t.Fatalf("expected app schema, got %#v", contextValue["schema"])
	}
	if contextValue["metadata_source"] != "direct" {
		t.Fatalf("expected direct metadata source, got %#v", contextValue["metadata_source"])
	}
	if contextValue["note"] != nil {
		t.Fatalf("metadata-aware context must omit offline existence note, got %#v", contextValue["note"])
	}
	if contextValue["unproven"] != nil {
		t.Fatalf("metadata-aware context must omit unproven, got %#v", contextValue["unproven"])
	}
}

func TestAuditSQLToolRejectsExplicitPostgreSQLMetadataAwareRequestsOnUnsupportedBuild(t *testing.T) {
	if _, err := appaudit.Parse(context.Background(), "SELECT 1", spec.DialectPostgreSQL); err == nil {
		t.Skip("skipping: real PG parser available, capability boundary test requires stub build")
	}
	previous := prepareMetadataAudit
	client := metadataOnlyClientWithDialect{dialect: spec.DialectPostgreSQL}
	prepareMetadataAudit = func(ctx context.Context, request auditmeta.Request) (*auditmeta.PreparedAudit, error) {
		return auditmeta.Prepare(ctx, auditmeta.Request{
			SQL:                  request.SQL,
			Connection:           request.Connection,
			RequestedDialect:     request.RequestedDialect,
			ExplicitDialect:      request.ExplicitDialect,
			ExplicitSchema:       request.ExplicitSchema,
			ExplicitSchemaSource: request.ExplicitSchemaSource,
			SchemaHint:           request.SchemaHint,
			OpenClient: func(auditmeta.ConnectionConfig) (auditmeta.Client, error) {
				return client, nil
			},
		})
	}
	t.Cleanup(func() { prepareMetadataAudit = previous })

	server := NewServer(Config{Version: "test-version"})
	session, err := connectClientSession(context.Background(), server)
	if err != nil {
		t.Fatalf("connect session: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	result, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
		Name: "audit_sql",
		Arguments: map[string]any{
			"sql":     "insert into users(id) values (1) returning id;",
			"dialect": "postgresql",
			"connection": map[string]any{
				"host":     "127.0.0.1",
				"port":     5432,
				"user":     "root",
				"password": "secret",
			},
		},
	})
	if err != nil {
		t.Fatalf("expected tool error result, got protocol error: %v", err)
	}
	if !result.IsError {
		t.Fatal("expected tool error result")
	}
	body := result.StructuredContent.(map[string]any)
	message, ok := body["message"].(string)
	if !ok || message == "" {
		t.Fatalf("expected non-empty message, got %#v", body["message"])
	}
	if !strings.Contains(message, "PG-capable") {
		t.Fatalf("expected capability-boundary wording, got %q", message)
	}
	if strings.Contains(strings.ToLower(message), "resolve schema targets:") {
		t.Fatalf("did not expect metadata parse wrapper wording, got %q", message)
	}
	if strings.Contains(strings.ToLower(message), "possible dialect mismatch") {
		t.Fatalf("did not expect mismatch wording, got %q", message)
	}
	if strings.Contains(strings.ToLower(message), "if you are auditing postgresql") {
		t.Fatalf("did not expect heuristic suggestion wording, got %q", message)
	}
}

func TestAuditSQLToolResolvesConnectionRefFromServerConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "connections.yaml")
	if err := os.WriteFile(path, []byte(`
connections:
  prod_readonly:
    host: 10.0.0.12
    port: 3306
    user: audit_bot
    schema: app
    dialect: mysql
    password: secret
`), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	previous := prepareMetadataAudit
	prepareMetadataAudit = func(_ context.Context, request auditmeta.Request) (*auditmeta.PreparedAudit, error) {
		if request.Connection.Host != "10.0.0.12" || request.Connection.User != "audit_bot" || request.Connection.Password != "secret" {
			t.Fatalf("unexpected prepared connection: %#v", request.Connection)
		}
		return &auditmeta.PreparedAudit{
			Client:        metadataOnlyClient{},
			Dialect:       spec.DialectMySQL,
			Schema:        "app",
			DialectSource: "detected",
			SchemaSource:  "config",
		}, nil
	}
	t.Cleanup(func() { prepareMetadataAudit = previous })

	server := NewServer(Config{Version: "test-version", ConnectionsPath: path})
	session, err := connectClientSession(context.Background(), server)
	if err != nil {
		t.Fatalf("connect session: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	result, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
		Name:      "audit_sql",
		Arguments: map[string]any{"sql": "delete from users", "connection_ref": "prod_readonly"},
	})
	if err != nil {
		t.Fatalf("call audit_sql: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success result, got tool error: %#v", result)
	}

	body := result.StructuredContent.(map[string]any)
	contextValue := body["context"].(map[string]any)
	if contextValue["metadata_source"] != "connection_ref" {
		t.Fatalf("expected connection_ref metadata source, got %#v", contextValue["metadata_source"])
	}
	if contextValue["schema_source"] != "config" {
		t.Fatalf("expected config schema source, got %#v", contextValue["schema_source"])
	}
}

func TestAuditSQLToolUsesConnectionRefSchemaHint(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "connections.yaml")
	if err := os.WriteFile(path, []byte(`
connections:
  prod_readonly:
    host: 10.0.0.12
    user: audit_bot
`), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	previous := prepareMetadataAudit
	var gotSchemaHint string
	prepareMetadataAudit = func(_ context.Context, request auditmeta.Request) (*auditmeta.PreparedAudit, error) {
		gotSchemaHint = request.SchemaHint
		return nil, &auditmeta.Error{
			Kind:    auditmeta.ErrorSchemaHintRequired,
			Message: `schema inference for table "users" is ambiguous; set connections.prod_readonly.schema in ` + path,
		}
	}
	t.Cleanup(func() { prepareMetadataAudit = previous })

	server := NewServer(Config{Version: "test-version", ConnectionsPath: path})
	session, err := connectClientSession(context.Background(), server)
	if err != nil {
		t.Fatalf("connect session: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	result, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
		Name:      "audit_sql",
		Arguments: map[string]any{"sql": "delete from users", "connection_ref": "prod_readonly"},
	})
	if err != nil {
		t.Fatalf("expected tool error result, got protocol error: %v", err)
	}
	if !result.IsError {
		t.Fatal("expected tool error result")
	}
	body := result.StructuredContent.(map[string]any)
	if body["code"] != "connection_invalid" {
		t.Fatalf("unexpected error code: %#v", body["code"])
	}
	if !strings.Contains(gotSchemaHint, `connections.prod_readonly.schema`) {
		t.Fatalf("unexpected schema hint: %q", gotSchemaHint)
	}
	if message := body["message"].(string); !strings.Contains(message, `connections.prod_readonly.schema`) || strings.Contains(message, path) {
		t.Fatalf("unexpected message: %q", message)
	}
	if text := requireAuditToolText(t, result); strings.Contains(text, path) {
		t.Fatal("MCP text exposed the server connections config path")
	}
}

func TestAuditSQLToolReturnsStructuredErrorForEmptySQL(t *testing.T) {
	server := NewServer(Config{Version: "test-version"})
	session, err := connectClientSession(context.Background(), server)
	if err != nil {
		t.Fatalf("connect session: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	result, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
		Name:      "audit_sql",
		Arguments: map[string]any{"sql": ""},
	})
	if err != nil {
		t.Fatalf("expected tool error result, got protocol error: %v", err)
	}
	if !result.IsError {
		t.Fatal("expected tool error result")
	}
	body := result.StructuredContent.(map[string]any)
	if body["code"] != "bad_request" {
		t.Fatalf("unexpected error code: %#v", body["code"])
	}
}

func TestAuditSQLToolRejectsUnsupportedDialectBeforeMetadataSetup(t *testing.T) {
	previous := prepareMetadataAudit
	prepareMetadataAudit = func(_ context.Context, request auditmeta.Request) (*auditmeta.PreparedAudit, error) {
		t.Fatal("expected unsupported dialect to fail before metadata setup")
		return nil, nil
	}
	t.Cleanup(func() { prepareMetadataAudit = previous })

	server := NewServer(Config{Version: "test-version"})
	session, err := connectClientSession(context.Background(), server)
	if err != nil {
		t.Fatalf("connect session: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	result, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
		Name: "audit_sql",
		Arguments: map[string]any{
			"sql":     "delete from users",
			"dialect": "postgres",
			"connection": map[string]any{
				"host": "127.0.0.1",
				"user": "root",
			},
		},
	})
	if err != nil {
		t.Fatalf("expected tool error result, got protocol error: %v", err)
	}
	if !result.IsError {
		t.Fatal("expected tool error result")
	}
	body := result.StructuredContent.(map[string]any)
	if body["code"] != "bad_request" {
		t.Fatalf("unexpected error code: %#v", body["code"])
	}
}

func TestAuditSQLToolRejectsExplicitPostgreSQLOfflineRequestsOnUnsupportedBuild(t *testing.T) {
	if _, err := appaudit.Parse(context.Background(), "SELECT 1", spec.DialectPostgreSQL); err == nil {
		t.Skip("skipping: real PG parser available, capability boundary test requires stub build")
	}
	server := NewServer(Config{Version: "test-version"})
	session, err := connectClientSession(context.Background(), server)
	if err != nil {
		t.Fatalf("connect session: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	result, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
		Name: "audit_sql",
		Arguments: map[string]any{
			"sql":     "insert into users(id) values (1) returning id;",
			"dialect": "postgresql",
		},
	})
	if err != nil {
		t.Fatalf("expected tool error result, got protocol error: %v", err)
	}
	if !result.IsError {
		t.Fatal("expected tool error result")
	}
	body := result.StructuredContent.(map[string]any)
	if body["code"] != "bad_request" {
		t.Fatalf("unexpected error code: %#v", body["code"])
	}
	message, ok := body["message"].(string)
	if !ok || message == "" {
		t.Fatalf("expected non-empty message, got %#v", body["message"])
	}
	if !strings.Contains(message, "PG-capable") {
		t.Fatalf("expected capability-boundary message, got %q", message)
	}
	if strings.Contains(strings.ToLower(message), "possible dialect mismatch") {
		t.Fatalf("did not expect mismatch wording, got %q", message)
	}
	if strings.Contains(strings.ToLower(message), "if you are auditing postgresql") {
		t.Fatalf("did not expect heuristic suggestion wording, got %q", message)
	}
}

func TestAuditSQLToolReturnsStructuredErrorForConflictingConnectionInputs(t *testing.T) {
	server := NewServer(Config{Version: "test-version"})
	session, err := connectClientSession(context.Background(), server)
	if err != nil {
		t.Fatalf("connect session: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	result, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
		Name: "audit_sql",
		Arguments: map[string]any{
			"sql":            "delete from users",
			"connection_ref": "prod",
			"connection": map[string]any{
				"host":     "127.0.0.1",
				"user":     "root",
				"password": "secret",
			},
		},
	})
	if err != nil {
		t.Fatalf("expected tool error result, got protocol error: %v", err)
	}
	if !result.IsError {
		t.Fatal("expected tool error result")
	}
	body := result.StructuredContent.(map[string]any)
	if body["code"] != "connection_invalid" {
		t.Fatalf("unexpected error code: %#v", body["code"])
	}
}

func TestAuditSQLToolReturnsStructuredErrorForSocketTCPConflict(t *testing.T) {
	server := NewServer(Config{Version: "test-version"})
	session, err := connectClientSession(context.Background(), server)
	if err != nil {
		t.Fatalf("connect session: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	result, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
		Name: "audit_sql",
		Arguments: map[string]any{
			"sql": "delete from users",
			"connection": map[string]any{
				"host":   "127.0.0.1",
				"port":   3306,
				"socket": "/tmp/mysql.sock",
				"user":   "root",
			},
		},
	})
	if err != nil {
		t.Fatalf("expected tool error result, got protocol error: %v", err)
	}
	if !result.IsError {
		t.Fatal("expected tool error result")
	}
	body := result.StructuredContent.(map[string]any)
	if body["code"] != "connection_invalid" {
		t.Fatalf("unexpected error code: %#v", body["code"])
	}
}

func TestAuditSQLToolReturnsStructuredErrorForPasswordFileReadFailure(t *testing.T) {
	server := NewServer(Config{Version: "test-version"})
	session, err := connectClientSession(context.Background(), server)
	if err != nil {
		t.Fatalf("connect session: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	result, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
		Name: "audit_sql",
		Arguments: map[string]any{
			"sql": "delete from users",
			"connection": map[string]any{
				"host":          "127.0.0.1",
				"user":          "root",
				"password_file": "/definitely/missing/secret.txt",
			},
		},
	})
	if err != nil {
		t.Fatalf("expected tool error result, got protocol error: %v", err)
	}
	if !result.IsError {
		t.Fatal("expected tool error result")
	}
	body := result.StructuredContent.(map[string]any)
	if body["code"] != "connection_invalid" {
		t.Fatalf("unexpected error code: %#v", body["code"])
	}
}

func TestAuditSQLToolReturnsStructuredErrorForEmptyDirectConnection(t *testing.T) {
	server := NewServer(Config{Version: "test-version"})
	session, err := connectClientSession(context.Background(), server)
	if err != nil {
		t.Fatalf("connect session: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	result, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
		Name: "audit_sql",
		Arguments: map[string]any{
			"sql":        "delete from users",
			"connection": map[string]any{},
		},
	})
	if err != nil {
		t.Fatalf("expected tool error result, got protocol error: %v", err)
	}
	if !result.IsError {
		t.Fatal("expected tool error result")
	}
	body := result.StructuredContent.(map[string]any)
	if body["code"] != "connection_invalid" {
		t.Fatalf("unexpected error code: %#v", body["code"])
	}
}

func TestAuditSQLToolReturnsStructuredErrorForMalformedConnectionRefConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "connections.yaml")
	if err := os.WriteFile(path, []byte("connections: ["), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	server := NewServer(Config{Version: "test-version", ConnectionsPath: path})
	session, err := connectClientSession(context.Background(), server)
	if err != nil {
		t.Fatalf("connect session: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	result, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
		Name:      "audit_sql",
		Arguments: map[string]any{"sql": "delete from users", "connection_ref": "prod"},
	})
	if err != nil {
		t.Fatalf("expected tool error result, got protocol error: %v", err)
	}
	if !result.IsError {
		t.Fatal("expected tool error result")
	}
	body := result.StructuredContent.(map[string]any)
	if body["code"] != "config_invalid" {
		t.Fatalf("unexpected error code: %#v", body["code"])
	}
}

func TestAuditSQLToolReturnsConnectionInvalidForMetadataSchemaHintError(t *testing.T) {
	previous := prepareMetadataAudit
	prepareMetadataAudit = func(_ context.Context, request auditmeta.Request) (*auditmeta.PreparedAudit, error) {
		return nil, &auditmeta.Error{
			Kind:    auditmeta.ErrorSchemaHintRequired,
			Message: `schema inference for table "users" is ambiguous; set connection.schema`,
		}
	}
	t.Cleanup(func() { prepareMetadataAudit = previous })

	server := NewServer(Config{Version: "test-version"})
	session, err := connectClientSession(context.Background(), server)
	if err != nil {
		t.Fatalf("connect session: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	result, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
		Name: "audit_sql",
		Arguments: map[string]any{
			"sql": "delete from users",
			"connection": map[string]any{
				"host": "127.0.0.1",
				"user": "root",
			},
		},
	})
	if err != nil {
		t.Fatalf("expected tool error result, got protocol error: %v", err)
	}
	if !result.IsError {
		t.Fatal("expected tool error result")
	}
	body := result.StructuredContent.(map[string]any)
	if body["code"] != "connection_invalid" {
		t.Fatalf("unexpected error code: %#v", body["code"])
	}
}

func TestAuditSQLToolReturnsConnectionInvalidForMetadataParseError(t *testing.T) {
	previous := prepareMetadataAudit
	prepareMetadataAudit = func(_ context.Context, request auditmeta.Request) (*auditmeta.PreparedAudit, error) {
		return nil, &auditmeta.Error{
			Kind:    auditmeta.ErrorInvalidSQL,
			Message: `resolve schema targets: parse sql`,
		}
	}
	t.Cleanup(func() { prepareMetadataAudit = previous })

	server := NewServer(Config{Version: "test-version"})
	session, err := connectClientSession(context.Background(), server)
	if err != nil {
		t.Fatalf("connect session: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	result, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
		Name: "audit_sql",
		Arguments: map[string]any{
			"sql": "delete from users",
			"connection": map[string]any{
				"host": "127.0.0.1",
				"user": "root",
			},
		},
	})
	if err != nil {
		t.Fatalf("expected tool error result, got protocol error: %v", err)
	}
	if !result.IsError {
		t.Fatal("expected tool error result")
	}
	body := result.StructuredContent.(map[string]any)
	if body["code"] != "bad_request" {
		t.Fatalf("unexpected error code: %#v", body["code"])
	}
}

func TestAuditSQLToolReturnsStructuredErrorForIncompleteDirectConnection(t *testing.T) {
	server := NewServer(Config{Version: "test-version"})
	session, err := connectClientSession(context.Background(), server)
	if err != nil {
		t.Fatalf("connect session: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	result, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
		Name: "audit_sql",
		Arguments: map[string]any{
			"sql": "delete from users",
			"connection": map[string]any{
				"schema": "app",
			},
		},
	})
	if err != nil {
		t.Fatalf("expected tool error result, got protocol error: %v", err)
	}
	if !result.IsError {
		t.Fatal("expected tool error result")
	}
	body := result.StructuredContent.(map[string]any)
	if body["code"] != "connection_invalid" {
		t.Fatalf("unexpected error code: %#v", body["code"])
	}
	const want = "connection must include host/user, socket/user, or connection_ref"
	if body["message"] != want || requireAuditToolText(t, result) != want {
		t.Fatal("expected both error fields to retain the bounded connection validation guidance")
	}
}

func TestAuditSQLToolPassesConnectionDatabaseAndConnectTimeout(t *testing.T) {
	previous := prepareMetadataAudit
	var capturedConfig auditmeta.ConnectionConfig
	prepareMetadataAudit = func(_ context.Context, request auditmeta.Request) (*auditmeta.PreparedAudit, error) {
		capturedConfig = request.Connection
		return &auditmeta.PreparedAudit{
			Client:        metadataOnlyClient{},
			Dialect:       spec.DialectMySQL,
			Schema:        "app",
			DialectSource: "detected",
			SchemaSource:  "request",
		}, nil
	}
	t.Cleanup(func() { prepareMetadataAudit = previous })

	server := NewServer(Config{Version: "test-version"})
	session, err := connectClientSession(context.Background(), server)
	if err != nil {
		t.Fatalf("connect session: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	result, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
		Name: "audit_sql",
		Arguments: map[string]any{
			"sql": "delete from users",
			"connection": map[string]any{
				"host":            "127.0.0.1",
				"port":            3306,
				"user":            "root",
				"password":        "secret",
				"database":        "analytics",
				"schema":          "app",
				"connect_timeout": "5s",
			},
		},
	})
	if err != nil {
		t.Fatalf("call audit_sql: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success result, got tool error: %#v", result)
	}
	if capturedConfig.ConnectTimeout != 5*time.Second {
		t.Fatalf("expected ConnectTimeout=5s, got %v", capturedConfig.ConnectTimeout)
	}
	if capturedConfig.Database != "analytics" {
		t.Fatalf("expected Database=analytics, got %q", capturedConfig.Database)
	}
}

func TestAuditSQLToolAcceptsZeroConnectionConnectTimeoutAsDefault(t *testing.T) {
	previous := prepareMetadataAudit
	var capturedConfig auditmeta.ConnectionConfig
	prepareMetadataAudit = func(_ context.Context, request auditmeta.Request) (*auditmeta.PreparedAudit, error) {
		capturedConfig = request.Connection
		return &auditmeta.PreparedAudit{
			Client:        metadataOnlyClient{},
			Dialect:       spec.DialectMySQL,
			Schema:        "app",
			DialectSource: "detected",
			SchemaSource:  "request",
		}, nil
	}
	t.Cleanup(func() { prepareMetadataAudit = previous })

	server := NewServer(Config{Version: "test-version"})
	session, err := connectClientSession(context.Background(), server)
	if err != nil {
		t.Fatalf("connect session: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	result, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
		Name: "audit_sql",
		Arguments: map[string]any{
			"sql": "delete from users",
			"connection": map[string]any{
				"host":            "127.0.0.1",
				"port":            3306,
				"user":            "root",
				"password":        "secret",
				"schema":          "app",
				"connect_timeout": "0s",
			},
		},
	})
	if err != nil {
		t.Fatalf("call audit_sql: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success result, got tool error: %#v", result)
	}
	if capturedConfig.ConnectTimeout != 0 {
		t.Fatalf("expected ConnectTimeout=0 for 0s, got %v", capturedConfig.ConnectTimeout)
	}
}

func TestAuditSQLToolRejectsInvalidConnectionConnectTimeout(t *testing.T) {
	previous := prepareMetadataAudit
	prepareMetadataAudit = func(_ context.Context, _ auditmeta.Request) (*auditmeta.PreparedAudit, error) {
		t.Fatal("expected prepare to not be called for invalid timeout")
		return nil, nil
	}
	t.Cleanup(func() { prepareMetadataAudit = previous })

	server := NewServer(Config{Version: "test-version"})
	session, err := connectClientSession(context.Background(), server)
	if err != nil {
		t.Fatalf("connect session: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	result, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
		Name: "audit_sql",
		Arguments: map[string]any{
			"sql": "delete from users",
			"connection": map[string]any{
				"host":            "127.0.0.1",
				"user":            "root",
				"password":        "secret",
				"connect_timeout": "not-a-duration",
			},
		},
	})
	if err != nil {
		t.Fatalf("expected tool error result, got protocol error: %v", err)
	}
	if !result.IsError {
		t.Fatal("expected tool error result")
	}
	body := result.StructuredContent.(map[string]any)
	if body["code"] != "connection_invalid" {
		t.Fatalf("unexpected error code: %#v", body["code"])
	}
}

func TestAuditSQLToolRejectsNegativeConnectionConnectTimeout(t *testing.T) {
	previous := prepareMetadataAudit
	prepareMetadataAudit = func(_ context.Context, _ auditmeta.Request) (*auditmeta.PreparedAudit, error) {
		t.Fatal("expected prepare to not be called for negative timeout")
		return nil, nil
	}
	t.Cleanup(func() { prepareMetadataAudit = previous })

	server := NewServer(Config{Version: "test-version"})
	session, err := connectClientSession(context.Background(), server)
	if err != nil {
		t.Fatalf("connect session: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	result, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
		Name: "audit_sql",
		Arguments: map[string]any{
			"sql": "delete from users",
			"connection": map[string]any{
				"host":            "127.0.0.1",
				"user":            "root",
				"password":        "secret",
				"connect_timeout": "-5s",
			},
		},
	})
	if err != nil {
		t.Fatalf("expected tool error result, got protocol error: %v", err)
	}
	if !result.IsError {
		t.Fatal("expected tool error result")
	}
	body := result.StructuredContent.(map[string]any)
	if body["code"] != "connection_invalid" {
		t.Fatalf("unexpected error code: %#v", body["code"])
	}
}

func TestMCPRuntimeMetadataTimeoutUsedWhenConnectionOmitsTimeout(t *testing.T) {
	previous := prepareMetadataAudit
	var capturedConfig auditmeta.ConnectionConfig
	prepareMetadataAudit = func(_ context.Context, request auditmeta.Request) (*auditmeta.PreparedAudit, error) {
		capturedConfig = request.Connection
		return &auditmeta.PreparedAudit{
			Client:        metadataOnlyClient{},
			Dialect:       spec.DialectMySQL,
			Schema:        "app",
			DialectSource: "detected",
			SchemaSource:  "request",
		}, nil
	}
	t.Cleanup(func() { prepareMetadataAudit = previous })

	server := NewServer(Config{
		Version:                "test-version",
		MetadataConnectTimeout: 7 * time.Second,
	})
	session, err := connectClientSession(context.Background(), server)
	if err != nil {
		t.Fatalf("connect session: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	result, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
		Name: "audit_sql",
		Arguments: map[string]any{
			"sql": "delete from users",
			"connection": map[string]any{
				"host":     "127.0.0.1",
				"port":     3306,
				"user":     "root",
				"password": "secret",
				"schema":   "app",
			},
		},
	})
	if err != nil {
		t.Fatalf("call audit_sql: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success result, got tool error: %#v", result)
	}
	if capturedConfig.ConnectTimeout != 7*time.Second {
		t.Fatalf("expected ConnectTimeout=7s from runtime default, got %v", capturedConfig.ConnectTimeout)
	}
}

func TestMCPConnectionConnectTimeoutOverridesRuntimeDefault(t *testing.T) {
	previous := prepareMetadataAudit
	var capturedConfig auditmeta.ConnectionConfig
	prepareMetadataAudit = func(_ context.Context, request auditmeta.Request) (*auditmeta.PreparedAudit, error) {
		capturedConfig = request.Connection
		return &auditmeta.PreparedAudit{
			Client:        metadataOnlyClient{},
			Dialect:       spec.DialectMySQL,
			Schema:        "app",
			DialectSource: "detected",
			SchemaSource:  "request",
		}, nil
	}
	t.Cleanup(func() { prepareMetadataAudit = previous })

	server := NewServer(Config{
		Version:                "test-version",
		MetadataConnectTimeout: 7 * time.Second,
	})
	session, err := connectClientSession(context.Background(), server)
	if err != nil {
		t.Fatalf("connect session: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	result, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
		Name: "audit_sql",
		Arguments: map[string]any{
			"sql": "delete from users",
			"connection": map[string]any{
				"host":            "127.0.0.1",
				"port":            3306,
				"user":            "root",
				"password":        "secret",
				"schema":          "app",
				"connect_timeout": "3s",
			},
		},
	})
	if err != nil {
		t.Fatalf("call audit_sql: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success result, got tool error: %#v", result)
	}
	if capturedConfig.ConnectTimeout != 3*time.Second {
		t.Fatalf("expected ConnectTimeout=3s from connection override, got %v", capturedConfig.ConnectTimeout)
	}
}

func TestMCPConnectionZeroConnectTimeoutDoesNotOverrideRuntimeDefault(t *testing.T) {
	previous := prepareMetadataAudit
	var capturedConfig auditmeta.ConnectionConfig
	prepareMetadataAudit = func(_ context.Context, request auditmeta.Request) (*auditmeta.PreparedAudit, error) {
		capturedConfig = request.Connection
		return &auditmeta.PreparedAudit{
			Client:        metadataOnlyClient{},
			Dialect:       spec.DialectMySQL,
			Schema:        "app",
			DialectSource: "detected",
			SchemaSource:  "request",
		}, nil
	}
	t.Cleanup(func() { prepareMetadataAudit = previous })

	server := NewServer(Config{
		Version:                "test-version",
		MetadataConnectTimeout: 7 * time.Second,
	})
	session, err := connectClientSession(context.Background(), server)
	if err != nil {
		t.Fatalf("connect session: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	result, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
		Name: "audit_sql",
		Arguments: map[string]any{
			"sql": "delete from users",
			"connection": map[string]any{
				"host":            "127.0.0.1",
				"port":            3306,
				"user":            "root",
				"password":        "secret",
				"schema":          "app",
				"connect_timeout": "0s",
			},
		},
	})
	if err != nil {
		t.Fatalf("call audit_sql: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success result, got tool error: %#v", result)
	}
	if capturedConfig.ConnectTimeout != 7*time.Second {
		t.Fatalf("expected ConnectTimeout=7s (0s should not override runtime default), got %v", capturedConfig.ConnectTimeout)
	}
}

func TestMCPRuntimeMetadataTimeoutUnsetKeepsZeroDefault(t *testing.T) {
	previous := prepareMetadataAudit
	var capturedConfig auditmeta.ConnectionConfig
	prepareMetadataAudit = func(_ context.Context, request auditmeta.Request) (*auditmeta.PreparedAudit, error) {
		capturedConfig = request.Connection
		return &auditmeta.PreparedAudit{
			Client:        metadataOnlyClient{},
			Dialect:       spec.DialectMySQL,
			Schema:        "app",
			DialectSource: "detected",
			SchemaSource:  "request",
		}, nil
	}
	t.Cleanup(func() { prepareMetadataAudit = previous })

	server := NewServer(Config{Version: "test-version"})
	session, err := connectClientSession(context.Background(), server)
	if err != nil {
		t.Fatalf("connect session: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	result, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
		Name: "audit_sql",
		Arguments: map[string]any{
			"sql": "delete from users",
			"connection": map[string]any{
				"host":     "127.0.0.1",
				"port":     3306,
				"user":     "root",
				"password": "secret",
				"schema":   "app",
			},
		},
	})
	if err != nil {
		t.Fatalf("call audit_sql: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success result, got tool error: %#v", result)
	}
	if capturedConfig.ConnectTimeout != 0 {
		t.Fatalf("expected ConnectTimeout=0 when both runtime and request omit, got %v", capturedConfig.ConnectTimeout)
	}
}

func TestMCPRejectsInvalidRequestConnectTimeoutStillBeforeOpen(t *testing.T) {
	previous := prepareMetadataAudit
	prepareMetadataAudit = func(_ context.Context, _ auditmeta.Request) (*auditmeta.PreparedAudit, error) {
		t.Fatal("expected prepare to not be called for invalid timeout")
		return nil, nil
	}
	t.Cleanup(func() { prepareMetadataAudit = previous })

	server := NewServer(Config{
		Version:                "test-version",
		MetadataConnectTimeout: 7 * time.Second,
	})
	session, err := connectClientSession(context.Background(), server)
	if err != nil {
		t.Fatalf("connect session: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	result, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
		Name: "audit_sql",
		Arguments: map[string]any{
			"sql": "delete from users",
			"connection": map[string]any{
				"host":            "127.0.0.1",
				"user":            "root",
				"password":        "secret",
				"connect_timeout": "not-a-duration",
			},
		},
	})
	if err != nil {
		t.Fatalf("expected tool error result, got protocol error: %v", err)
	}
	if !result.IsError {
		t.Fatal("expected tool error result")
	}
	body := result.StructuredContent.(map[string]any)
	if body["code"] != "connection_invalid" {
		t.Fatalf("unexpected error code: %#v", body["code"])
	}
}

func TestNewServerPublishesImplementationMetadata(t *testing.T) {
	t.Parallel()

	server := NewServer(Config{Version: "v9.9.9"})

	session, err := connectClientSession(context.Background(), server)
	if err != nil {
		t.Fatalf("connect session: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	info := session.InitializeResult().ServerInfo
	if info == nil {
		t.Fatal("expected initialize result server info")
	}
	if info.Name != "deltascope-mcp" {
		t.Fatalf("expected implementation name deltascope-mcp, got %q", info.Name)
	}
	if info.Version != "v9.9.9" {
		t.Fatalf("expected implementation version v9.9.9, got %q", info.Version)
	}
}

func connectClientSession(ctx context.Context, server *sdkmcp.Server) (*sdkmcp.ClientSession, error) {
	serverTransport, clientTransport := sdkmcp.NewInMemoryTransports()
	if _, err := server.Connect(ctx, serverTransport, nil); err != nil {
		return nil, err
	}
	client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "test-client", Version: "v0.0.1"}, nil)
	return client.Connect(ctx, clientTransport, nil)
}

func collectToolNames(_ context.Context, sequence iter.Seq2[*sdkmcp.Tool, error]) ([]string, error) {
	names := make([]string, 0)
	for tool, err := range sequence {
		if err != nil {
			return nil, err
		}
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	return names, nil
}

func collectTools(_ context.Context, sequence iter.Seq2[*sdkmcp.Tool, error]) (map[string]*sdkmcp.Tool, error) {
	tools := make(map[string]*sdkmcp.Tool)
	for tool, err := range sequence {
		if err != nil {
			return nil, err
		}
		tools[tool.Name] = tool
	}
	return tools, nil
}

type metadataOnlyClient struct{}

type metadataOnlyClientWithDialect struct {
	dialect spec.Dialect
}

func (metadataOnlyClient) LoadInstanceFacts(context.Context, spec.Dialect, string) (*spec.InstanceFacts, error) {
	return &spec.InstanceFacts{}, nil
}

func (metadataOnlyClientWithDialect) LoadInstanceFacts(context.Context, spec.Dialect, string) (*spec.InstanceFacts, error) {
	return &spec.InstanceFacts{}, nil
}

func (metadataOnlyClient) LoadTableSnapshot(context.Context, spec.Dialect, string, string) (*spec.TableSnapshot, error) {
	return &spec.TableSnapshot{Options: map[string]string{"cache_status": "disable"}}, nil
}

func (metadataOnlyClientWithDialect) LoadTableSnapshot(context.Context, spec.Dialect, string, string) (*spec.TableSnapshot, error) {
	return &spec.TableSnapshot{Options: map[string]string{"cache_status": "disable"}}, nil
}

func (metadataOnlyClient) DetectDialect(context.Context) (spec.Dialect, error) {
	return spec.DialectTiDB, nil
}

func (c metadataOnlyClientWithDialect) DetectDialect(context.Context) (spec.Dialect, error) {
	if c.dialect == "" {
		return spec.DialectTiDB, nil
	}
	return c.dialect, nil
}

func (metadataOnlyClient) FindSchemasForTable(context.Context, string) ([]string, error) {
	return nil, nil
}

func (metadataOnlyClientWithDialect) FindSchemasForTable(context.Context, string) ([]string, error) {
	return nil, nil
}

func (metadataOnlyClient) ResolveTableForIndex(context.Context, spec.Dialect, string, string) (string, error) {
	return "", nil
}

func (metadataOnlyClientWithDialect) ResolveTableForIndex(context.Context, spec.Dialect, string, string) (string, error) {
	return "", nil
}

func (metadataOnlyClient) Close() error { return nil }

func (metadataOnlyClientWithDialect) Close() error { return nil }

func TestAuditSQLToolDefaultPolicyDialectHygieneMySQLExcludesPostgreSQLRules(t *testing.T) {
	t.Parallel()

	server := NewServer(Config{Version: "test-version"})
	session, err := connectClientSession(context.Background(), server)
	if err != nil {
		t.Fatalf("connect session: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	result, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
		Name:      "audit_sql",
		Arguments: map[string]any{"sql": "CREATE TABLE smoke_users (id bigint unsigned NOT NULL AUTO_INCREMENT, name varchar(64) NOT NULL DEFAULT '', created_at datetime NOT NULL DEFAULT CURRENT_TIMESTAMP, updated_at datetime NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP, PRIMARY KEY (id)) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='smoke users';", "dialect": "mysql"},
	})
	if err != nil {
		t.Fatalf("call audit_sql: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success result, got tool error: %#v", result)
	}

	body, ok := result.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("expected structured content, got %T", result.StructuredContent)
	}
	assertMCPPayloadNoPGRuleIDs(t, body)
}

func TestAuditSQLToolDefaultPolicyDialectHygieneTiDBExcludesPostgreSQLRules(t *testing.T) {
	t.Parallel()

	server := NewServer(Config{Version: "test-version"})
	session, err := connectClientSession(context.Background(), server)
	if err != nil {
		t.Fatalf("connect session: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	result, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
		Name:      "audit_sql",
		Arguments: map[string]any{"sql": "CREATE TABLE smoke_users (id bigint unsigned NOT NULL AUTO_INCREMENT, name varchar(64) NOT NULL DEFAULT '', created_at datetime NOT NULL DEFAULT CURRENT_TIMESTAMP, updated_at datetime NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP, PRIMARY KEY (id)) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='smoke users';", "dialect": "tidb"},
	})
	if err != nil {
		t.Fatalf("call audit_sql: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success result, got tool error: %#v", result)
	}

	body, ok := result.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("expected structured content, got %T", result.StructuredContent)
	}
	assertMCPPayloadNoPGRuleIDs(t, body)
}

func assertMCPPayloadNoPGRuleIDs(t *testing.T, body map[string]any) {
	t.Helper()
	statements, ok := body["statements"].([]any)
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
				t.Errorf("MySQL/TiDB default MCP audit should not emit PG-only rule %q", ruleID)
			}
		}
	}
	globalFindings, ok := body["global_findings"].([]any)
	if !ok {
		return
	}
	for _, rawFinding := range globalFindings {
		finding, ok := rawFinding.(map[string]any)
		if !ok {
			continue
		}
		if ruleID, _ := finding["rule_id"].(string); strings.HasPrefix(ruleID, "ddl.pg.") {
			t.Errorf("MySQL/TiDB default MCP audit should not emit PG-only rule %q in global findings", ruleID)
		}
	}
}

func TestAuditSQLToolReturnsSourceLocationInFindings(t *testing.T) {
	t.Parallel()

	server := NewServer(Config{Version: "test-version"})
	session, err := connectClientSession(context.Background(), server)
	if err != nil {
		t.Fatalf("connect session: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	sql := `create table ok_users (
  id bigint unsigned not null auto_increment comment 'id',
  name varchar(32) not null default '' comment 'name',
  created_at datetime not null default current_timestamp comment 'created',
  updated_at datetime not null default current_timestamp on update current_timestamp comment 'updated',
  primary key (id)
) comment='ok users';

delete from users;`

	result, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
		Name:      "audit_sql",
		Arguments: map[string]any{"sql": sql},
	})
	if err != nil {
		t.Fatalf("call audit_sql: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success result, got tool error: %#v", result)
	}

	body, ok := result.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("expected structured map result, got %T", result.StructuredContent)
	}

	statements, _ := body["statements"].([]any)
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

func TestAuditSQLToolDatabaseSchemaLifecycleRules(t *testing.T) {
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
			server := NewServer(Config{Version: "test-version"})
			session, err := connectClientSession(context.Background(), server)
			if err != nil {
				t.Fatalf("connect session: %v", err)
			}
			t.Cleanup(func() { _ = session.Close() })

			result, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
				Name:      "audit_sql",
				Arguments: map[string]any{"sql": tt.sql, "dialect": tt.dialect},
			})
			if err != nil {
				t.Fatalf("call audit_sql: %v", err)
			}
			if result.IsError {
				t.Fatalf("expected success result, got tool error: %#v", result)
			}

			body, ok := result.StructuredContent.(map[string]any)
			if !ok {
				t.Fatalf("expected structured content, got %T", result.StructuredContent)
			}
			statements, ok := body["statements"].([]any)
			if !ok || len(statements) != 1 {
				t.Fatalf("expected one statement, got %#v", body["statements"])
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
					t.Fatalf("MySQL/TiDB MCP audit must not emit PG rule %q", ruleID)
				}
			}
			if !found {
				t.Fatalf("expected rule_id %q, got %#v", tt.wantRuleID, findings)
			}
		})
	}
}
