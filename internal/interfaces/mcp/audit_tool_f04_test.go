package mcpapi

import (
	"context"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
	publicapi "github.com/Fanduzi/DeltaScope/pkg/deltascope"
)

type f04MCPClient struct {
	metadataOnlyClient
	edges []spec.InboundForeignKey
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
