package deltascope

import (
	"context"
	"testing"
)

// F04: the public metadata wrapper must forward the optional parent-side
// inbound foreign-key directory, and a provider without the seam must leave
// it unread rather than proving it empty.

type f04SDKProvider struct{ edges []InboundForeignKey }

func (f04SDKProvider) LoadInstanceFacts(context.Context, Dialect, string) (*InstanceFacts, error) {
	return &InstanceFacts{}, nil
}
func (f04SDKProvider) LoadTableSnapshot(context.Context, Dialect, string, string) (*TableSnapshot, error) {
	return nil, nil
}
func (p f04SDKProvider) LoadInboundForeignKeys(context.Context, Dialect, string, string) ([]InboundForeignKey, error) {
	return p.edges, nil
}

type f04SDKPlainProvider struct{}

func (f04SDKPlainProvider) LoadInstanceFacts(context.Context, Dialect, string) (*InstanceFacts, error) {
	return &InstanceFacts{}, nil
}
func (f04SDKPlainProvider) LoadTableSnapshot(context.Context, Dialect, string, string) (*TableSnapshot, error) {
	return nil, nil
}

func TestF04SDKForwardsInboundForeignKeyDirectory(t *testing.T) {
	t.Parallel()
	edges := []InboundForeignKey{{Schema: "app", Table: "child", ReferencedColumns: []string{"k"}}}
	got, err := publicMetadataProvider{provider: f04SDKProvider{edges: edges}}.
		LoadInboundForeignKeys(context.Background(), "mysql", "app", "parent")
	if err != nil {
		t.Fatalf("forwarded read: %v", err)
	}
	if len(got) != 1 || got[0].Schema != "app" || got[0].Table != "child" || got[0].ReferencedColumns[0] != "k" {
		t.Fatalf("forwarded directory = %#v, want app.child referenced [k]", got)
	}
	absent, err := publicMetadataProvider{provider: f04SDKPlainProvider{}}.
		LoadInboundForeignKeys(context.Background(), "mysql", "app", "parent")
	if err != nil || absent != nil {
		t.Fatalf("provider without the seam = (%#v, %v), want an unread nil", absent, err)
	}
	empty, err := publicMetadataProvider{}.LoadInboundForeignKeys(context.Background(), "mysql", "app", "parent")
	if err != nil || empty != nil {
		t.Fatalf("nil provider = (%#v, %v), want an unread nil", empty, err)
	}
}
