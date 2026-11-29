// Package httpapi verifies the F04 parent-side inbound directory seam at the
// HTTP adapter wrapper — the SDK looks the method up on the public Dialect
// type, so a spec.Dialect signature would be silently skipped.
package httpapi

import (
	"context"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
	"github.com/Fanduzi/DeltaScope/pkg/deltascope"
)

type f04HTTPClient struct {
	metadataAuditTestClient
	edges []spec.InboundForeignKey
}

func (c *f04HTTPClient) LoadInboundForeignKeys(context.Context, spec.Dialect, string, string) ([]spec.InboundForeignKey, error) {
	return c.edges, nil
}

func TestF04HTTPForwardsInboundForeignKeyDirectory(t *testing.T) {
	t.Parallel()
	client := &f04HTTPClient{edges: []spec.InboundForeignKey{{Schema: "app", Table: "child", ReferencedColumns: []string{"k"}}}}
	got, err := publicMetadataProvider{client: client}.
		LoadInboundForeignKeys(context.Background(), deltascope.DialectMySQL, "app", "parent")
	if err != nil {
		t.Fatalf("forwarded read: %v", err)
	}
	if len(got) != 1 || got[0].Table != "child" || got[0].ReferencedColumns[0] != "k" {
		t.Fatalf("forwarded directory = %#v, want app.child referenced [k]", got)
	}
	plain := &metadataAuditTestClient{}
	absent, err := publicMetadataProvider{client: plain}.
		LoadInboundForeignKeys(context.Background(), deltascope.DialectMySQL, "app", "parent")
	if err != nil || absent != nil {
		t.Fatalf("client without the seam = (%#v, %v), want an unread nil", absent, err)
	}
}
