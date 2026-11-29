package cli

import (
	"context"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

// F04 regression: the CLI metadata wrapper must forward the optional
// LoadInboundForeignKeys channel. Without it the standalone DROP INDEX bind
// never sees the parent-side directory on the real CLI path, so a sole
// referenced key silently passes while the native server refuses 1553.

type f04FakeClient struct{ edges []spec.InboundForeignKey }

func (f04FakeClient) LoadInstanceFacts(context.Context, spec.Dialect, string) (*spec.InstanceFacts, error) {
	return &spec.InstanceFacts{}, nil
}
func (f04FakeClient) LoadTableSnapshot(context.Context, spec.Dialect, string, string) (*spec.TableSnapshot, error) {
	return nil, nil
}
func (f04FakeClient) DetectDialect(context.Context) (spec.Dialect, error) {
	return spec.DialectMySQL, nil
}
func (f04FakeClient) FindSchemasForTable(context.Context, string) ([]string, error) {
	return nil, nil
}
func (f04FakeClient) Close() error { return nil }

func (c f04FakeClient) LoadInboundForeignKeys(context.Context, spec.Dialect, string, string) ([]spec.InboundForeignKey, error) {
	return c.edges, nil
}

// f04PlainClient omits the optional seam — the wrapper must answer nil
// rather than fabricating an empty directory.
type f04PlainClient struct{}

func (f04PlainClient) LoadInstanceFacts(context.Context, spec.Dialect, string) (*spec.InstanceFacts, error) {
	return &spec.InstanceFacts{}, nil
}
func (f04PlainClient) LoadTableSnapshot(context.Context, spec.Dialect, string, string) (*spec.TableSnapshot, error) {
	return nil, nil
}
func (f04PlainClient) DetectDialect(context.Context) (spec.Dialect, error) {
	return spec.DialectMySQL, nil
}
func (f04PlainClient) FindSchemasForTable(context.Context, string) ([]string, error) {
	return nil, nil
}
func (f04PlainClient) Close() error { return nil }

func TestF04CLIForwardsInboundForeignKeyDirectory(t *testing.T) {
	t.Parallel()
	edges := []spec.InboundForeignKey{{Schema: "app", Table: "child", ReferencedColumns: []string{"k"}}}
	got, err := cliMetadataProvider{client: f04FakeClient{edges: edges}}.
		LoadInboundForeignKeys(context.Background(), spec.DialectMySQL, "app", "parent")
	if err != nil {
		t.Fatalf("forwarded read: %v", err)
	}
	if len(got) != 1 || got[0].Table != "child" || len(got[0].ReferencedColumns) != 1 || got[0].ReferencedColumns[0] != "k" {
		t.Fatalf("forwarded directory = %#v, want app.child referenced [k]", got)
	}
	absent, err := cliMetadataProvider{client: f04PlainClient{}}.
		LoadInboundForeignKeys(context.Background(), spec.DialectMySQL, "app", "parent")
	if err != nil || absent != nil {
		t.Fatalf("client without the seam = (%#v, %v), want an unread nil", absent, err)
	}
}
