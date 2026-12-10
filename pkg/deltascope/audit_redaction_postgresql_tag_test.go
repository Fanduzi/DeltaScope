//go:build postgresql

package deltascope_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/interfaces/cli"
	httpapi "github.com/Fanduzi/DeltaScope/internal/interfaces/http"
	mcpapi "github.com/Fanduzi/DeltaScope/internal/interfaces/mcp"
	"github.com/Fanduzi/DeltaScope/pkg/deltascope"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestPublicAuditCredentialRedaction(t *testing.T) {
	const marker = "credential_marker_168"
	ctx := context.Background()
	handler, err := httpapi.NewHandler("", "test")
	if err != nil {
		t.Fatal(err)
	}
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	server, err := mcpapi.NewServer(mcpapi.Config{Version: "test"}).Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	client, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "test"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	for _, tc := range []struct {
		dialect deltascope.Dialect
		sql     string
		headers []string
	}{
		{deltascope.DialectPostgreSQL, `CREATE SUBSCRIPTION sub CONNECTION 'password=credential_marker_168' PUBLICATION pub;
ALTER SUBSCRIPTION sub CONNECTION 'password=credential_marker_168';
CREATE SERVER srv FOREIGN DATA WRAPPER postgres_fdw OPTIONS (secret 'credential_marker_168');
ALTER SERVER srv OPTIONS (SET secret 'credential_marker_168');
CREATE USER MAPPING FOR CURRENT_USER SERVER srv OPTIONS (password 'credential_marker_168');
ALTER USER MAPPING FOR CURRENT_USER SERVER srv OPTIONS (SET password 'credential_marker_168');`, []string{"CREATE SUBSCRIPTION", "ALTER SUBSCRIPTION", "CREATE SERVER", "ALTER SERVER", "CREATE USER MAPPING", "ALTER USER MAPPING"}},
		{deltascope.DialectMySQL, `CREATE PROCEDURE p() BEGIN CREATE SERVER srv FOREIGN DATA WRAPPER mysql OPTIONS (PASSWORD 'credential_marker_168'); END;`, []string{"CREATE PROCEDURE"}},
	} {
		t.Run(string(tc.dialect), func(t *testing.T) {
			result, err := deltascope.Audit(ctx, deltascope.Request{Dialect: tc.dialect, SQL: tc.sql})
			if err != nil && !errors.Is(err, deltascope.ErrUnsupportedStatement) {
				t.Fatal(err)
			}
			if len(result.Statements) != len(tc.headers) {
				t.Fatalf("got %d statements, want %d", len(result.Statements), len(tc.headers))
			}
			for i, st := range result.Statements {
				want := tc.headers[i] + " <redacted>"
				if st.RawSQL != want || st.NormalizedSQL != want {
					t.Fatalf("statement %d missing fixed redaction", i)
				}
			}
			for _, u := range result.Unsupported {
				if !strings.Contains(u.SQL, "<redacted>") {
					t.Fatal("unsupported entry missing redaction")
				}
			}
			sdk, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			var stdout, stderr strings.Builder
			cli.Execute(ctx, []string{"audit", "--dialect", string(tc.dialect), "--sql", tc.sql}, strings.NewReader(""), &stdout, &stderr)
			if !strings.Contains(stdout.String(), "## ") {
				t.Fatal("missing Markdown report")
			}
			args := map[string]string{"sql": tc.sql, "dialect": string(tc.dialect)}
			reqBody, err := json.Marshal(args)
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewReader(reqBody))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			tool, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "audit_sql", Arguments: args})
			if err != nil {
				t.Fatal(err)
			}
			structured, err := json.Marshal(tool.StructuredContent)
			if err != nil {
				t.Fatal(err)
			}
			for name, text := range map[string]string{"sdk": string(sdk), "Markdown": stdout.String() + stderr.String(), "http": rec.Body.String(), "mcp": string(structured)} {
				if strings.Contains(text, marker) {
					t.Errorf("%s leaked the marker", name)
				}
				if name != "Markdown" && (!strings.Contains(text, "raw_sql") || !strings.Contains(text, "redacted")) {
					t.Errorf("%s missing redacted audit results", name)
				}
			}
		})
	}
}
