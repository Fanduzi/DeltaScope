package mcpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/application/auditmeta"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
	publicapi "github.com/Fanduzi/DeltaScope/pkg/deltascope"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

type f04MCPClient struct {
	metadataOnlyClient
	edges    []spec.InboundForeignKey
	snapshot *spec.TableSnapshot
}

func (c f04MCPClient) LoadTableSnapshot(context.Context, spec.Dialect, string, string) (*spec.TableSnapshot, error) {
	return c.snapshot, nil
}

func TestF04MCPAuditParentIndex(t *testing.T) {
	client := f04MCPClient{edges: []spec.InboundForeignKey{{Schema: "app", Table: "private_child", ReferencedColumns: []string{"k"}}},
		snapshot: &spec.TableSnapshot{Exists: true, Schema: "app", Table: &spec.Table{Name: "p"}, Indexes: []spec.Index{{Name: "ref_key", Kind: spec.IndexKindUnique, Columns: []string{"k"}}}}}
	previous := prepareMetadataAudit
	t.Cleanup(func() { prepareMetadataAudit = previous })
	prepareMetadataAudit = func(context.Context, auditmeta.Request) (*auditmeta.PreparedAudit, error) {
		return &auditmeta.PreparedAudit{Client: client, Dialect: spec.DialectMySQL, Schema: "app"}, nil
	}
	ctx := context.Background()
	session, err := connectClientSession(ctx, NewServer(Config{Version: "test"}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	for _, want := range []int{1, 0} {
		if want == 0 {
			client.snapshot.Indexes = append(client.snapshot.Indexes, spec.Index{Name: "backup", Kind: spec.IndexKindUnique, Columns: []string{"k"}})
		}
		reply, err := session.CallTool(ctx, &sdkmcp.CallToolParams{Name: "audit_sql", Arguments: map[string]any{
			"sql": "DROP INDEX ref_key ON app.p", "dialect": "mysql", "connection": map[string]any{"host": "127.0.0.1", "user": "tester", "schema": "app"}}})
		if err != nil || reply.IsError {
			t.Fatalf("audit_sql reply=%v err=%v", reply, err)
		}
		raw, err := json.Marshal(reply)
		if err != nil || bytes.Contains(raw, []byte("private_child")) {
			t.Fatal("invalid or unredacted MCP reply")
		}
		raw, err = json.Marshal(reply.StructuredContent)
		var result publicapi.Result
		if err != nil || json.Unmarshal(raw, &result) != nil || len(result.Statements) != 1 {
			t.Fatal("expected one audited statement")
		}
		count := 0
		for _, f := range result.Statements[0].Findings {
			if f.RuleID == "ddl.drop_index.foreign_key.warn" && f.Level == "warning" {
				count++
			}
		}
		if count != want {
			t.Fatalf("dependency warnings = %d, want %d", count, want)
		}
	}
}

func (c f04MCPClient) LoadInboundForeignKeys(context.Context, spec.Dialect, string, string) ([]spec.InboundForeignKey, error) {
	return c.edges, nil
}

func TestF04MCPForwardsInboundForeignKeyDirectory(t *testing.T) {
	t.Parallel()
	client := f04MCPClient{edges: []spec.InboundForeignKey{{Schema: "app", Table: "child", ReferencedColumns: []string{"k"}}}}
	got, err := publicMetadataProvider{client: client}.
		LoadInboundForeignKeys(context.Background(), publicapi.DialectMySQL, "app", "parent")
	if err != nil {
		t.Fatalf("forwarded read: %v", err)
	}
	if len(got) != 1 || got[0].Table != "child" || got[0].ReferencedColumns[0] != "k" {
		t.Fatalf("forwarded directory = %#v, want app.child referenced [k]", got)
	}
	absent, err := publicMetadataProvider{client: metadataOnlyClient{}}.
		LoadInboundForeignKeys(context.Background(), publicapi.DialectMySQL, "app", "parent")
	if err != nil || absent != nil {
		t.Fatalf("client without the seam = (%#v, %v), want an unread nil", absent, err)
	}
}
