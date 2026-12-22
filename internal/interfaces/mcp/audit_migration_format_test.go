package mcpapi

import (
	"context"
	"strings"
	"testing"

	appaudit "github.com/Fanduzi/DeltaScope/internal/application/audit"
	auditmeta "github.com/Fanduzi/DeltaScope/internal/application/auditmeta"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPAuditSQLMigrationFormatContract(t *testing.T) {
	gooseSQL := "-- header\n-- +goose Up\nCREATE TABLE items (id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT 'id', PRIMARY KEY (id)) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='items';\nDELETE FROM items;\n-- +goose Down\nDROP TABLE items;\n"

	t.Run("offline goose and none modes", func(t *testing.T) {
		session := newRuleToolSession(t)

		gooseRes, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
			Name: "audit_sql",
			Arguments: map[string]any{
				"sql":              gooseSQL,
				"dialect":          "mysql",
				"preset":           "safety",
				"migration_format": "goose",
			},
		})
		if err != nil {
			t.Fatalf("CallTool(goose): %v", err)
		}
		if gooseRes.IsError {
			t.Fatalf("unexpected tool error: %#v", gooseRes)
		}
		body := requireStructuredMap(t, gooseRes)
		summary, _ := body["summary"].(map[string]any)
		if summary["statements"] != float64(2) || summary["blockers"] != float64(1) {
			t.Fatalf("unexpected summary under goose: %#v", summary)
		}

		noneRes, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
			Name: "audit_sql",
			Arguments: map[string]any{
				"sql":              gooseSQL,
				"dialect":          "mysql",
				"preset":           "safety",
				"migration_format": "none",
			},
		})
		if err != nil {
			t.Fatalf("CallTool(none): %v", err)
		}
		noneBody := requireStructuredMap(t, noneRes)
		noneSummary, _ := noneBody["summary"].(map[string]any)
		if noneSummary["statements"] != float64(3) {
			t.Fatalf("expected 3 statements under migration_format=none, got %#v", noneSummary)
		}
	})

	t.Run("invalid migration_format fails preflight with bad_request before connection_ref lookup", func(t *testing.T) {
		session := newRuleToolSession(t)
		res, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
			Name: "audit_sql",
			Arguments: map[string]any{
				"sql":              "SELECT 1;",
				"dialect":          "mysql",
				"migration_format": "flyway",
				"connection_ref":   "nonexistent_ref",
			},
		})
		if err != nil {
			t.Fatalf("CallTool: %v", err)
		}
		if !res.IsError {
			t.Fatal("expected tool error for invalid migration_format")
		}
		errBody := requireToolErrorBody(t, res)
		if errBody["code"] != "bad_request" || !strings.Contains(errBody["message"].(string), "unsupported migration_format") {
			t.Fatalf("unexpected error body: %#v", errBody)
		}
	})

	t.Run("malformed directive returns bounded bad_request without echoing SQL payload", func(t *testing.T) {
		const secret = "MCP_DIRECTIVE_SECRET_339"
		session := newRuleToolSession(t)
		res, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
			Name: "audit_sql",
			Arguments: map[string]any{
				"sql":     "-- migrate:up\nSELECT 1;\n-- migrate:dwon " + secret + "\nDROP TABLE items;\n",
				"dialect": "mysql",
			},
		})
		if err != nil {
			t.Fatalf("CallTool: %v", err)
		}
		if !res.IsError {
			t.Fatal("expected tool error for malformed directive")
		}
		errBody := requireToolErrorBody(t, res)
		msg, _ := errBody["message"].(string)
		if errBody["code"] != "bad_request" || !strings.HasPrefix(msg, "malformed migration directive") {
			t.Fatalf("unexpected error body: %#v", errBody)
		}
		if strings.Contains(msg, secret) || strings.Contains(requireToolText(t, res), secret) {
			t.Fatalf("MCP error leaked secret payload: %#v", errBody)
		}
	})

	t.Run("metadata-aware MCP forwards MigrationFormat to auditmeta.Prepare", func(t *testing.T) {
		prev := prepareMetadataAudit
		t.Cleanup(func() { prepareMetadataAudit = prev })

		var capturedFormat appaudit.MigrationFormat
		prepareMetadataAudit = func(_ context.Context, req auditmeta.Request) (*auditmeta.PreparedAudit, error) {
			capturedFormat = req.MigrationFormat
			return &auditmeta.PreparedAudit{
				Client:        stubMCPMetadataClient{},
				Dialect:       spec.DialectMySQL,
				Schema:        "app",
				DialectSource: "detected",
				SchemaSource:  "request",
			}, nil
		}

		tool := newAuditSQLTool(Config{})
		res, _, err := tool(context.Background(), nil, AuditSQLParams{
			SQL:             "-- migrate:up\nSELECT 1;\n-- migrate:down\nDROP TABLE items;\n",
			Dialect:         "mysql",
			MigrationFormat: "dbmate",
			Connection: &ConnectionInput{
				Host:   "127.0.0.1",
				Port:   3306,
				User:   "readonly",
				Schema: "app",
			},
		})
		if err != nil {
			t.Fatalf("tool call: %v", err)
		}
		// SELECT 1 is an unsupported statement on MySQL, proving it reached audit after Prepare
		if res == nil || capturedFormat != appaudit.MigrationFormatDbmate {
			t.Fatalf("capturedFormat = %q, want dbmate", capturedFormat)
		}
	})
}

type stubMCPMetadataClient struct{}

func (stubMCPMetadataClient) LoadInstanceFacts(context.Context, spec.Dialect, string) (*spec.InstanceFacts, error) {
	return &spec.InstanceFacts{}, nil
}

func (stubMCPMetadataClient) LoadTableSnapshot(context.Context, spec.Dialect, string, string) (*spec.TableSnapshot, error) {
	return nil, nil
}

func (stubMCPMetadataClient) DetectDialect(context.Context) (spec.Dialect, error) {
	return spec.DialectMySQL, nil
}

func (stubMCPMetadataClient) FindSchemasForTable(context.Context, string) ([]string, error) {
	return []string{"app"}, nil
}

func (stubMCPMetadataClient) Close() error { return nil }
