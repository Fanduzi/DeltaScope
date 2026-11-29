// Package httpapi verifies the F04 parent-side inbound directory seam at the
// HTTP adapter wrapper — the SDK looks the method up on the public Dialect
// type, so a spec.Dialect signature would be silently skipped.
package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/application/auditmeta"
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

func TestF04HTTPAuditParentIndex(t *testing.T) {
	client := &f04HTTPClient{edges: []spec.InboundForeignKey{{Schema: "app", Table: "private_child", ReferencedColumns: []string{"k"}}}}
	client.snapshot = &spec.TableSnapshot{Exists: true, Schema: "app", Table: &spec.Table{Name: "p"},
		Indexes: []spec.Index{{Name: "ref_key", Kind: spec.IndexKindUnique, Columns: []string{"k"}}}}
	previous := prepareHTTPMetadataAudit
	t.Cleanup(func() { prepareHTTPMetadataAudit = previous })
	prepareHTTPMetadataAudit = func(context.Context, auditmeta.Request) (*auditmeta.PreparedAudit, error) {
		return &auditmeta.PreparedAudit{Client: client, Dialect: spec.DialectMySQL, Schema: "app"}, nil
	}
	h, err := NewHandler("", "test", WithRegistry(newTestRegistry(t, "f04")))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []int{1, 0} {
		if want == 0 {
			client.snapshot.Indexes = append(client.snapshot.Indexes, spec.Index{Name: "backup", Kind: spec.IndexKindUnique, Columns: []string{"k"}})
		}
		req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(`{"connection_id":"f04","sql":"DROP INDEX ref_key ON app.p"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-API-Key", "test-key-value")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var result auditResponse
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &result) != nil || len(result.Statements) != 1 || bytes.Contains(rec.Body.Bytes(), []byte("private_child")) {
			t.Fatalf("unexpected HTTP response, status %d", rec.Code)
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
