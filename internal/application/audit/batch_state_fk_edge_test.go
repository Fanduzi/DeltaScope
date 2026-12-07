package audit

import (
	"context"
	"slices"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func TestDropInboundEdgesDoesNotMutatePriorParentSnapshot(t *testing.T) {
	t.Parallel()
	state := newBatchState(spec.DialectMySQL, "app", nil)
	child := spec.Table{Schema: "app", Name: "child"}
	parentKey := state.keyFor("app", spec.Table{Name: "parent"})
	childKey := state.keyFor("app", child)
	parentShape := &spec.TableSnapshot{
		Schema:       "app",
		Exists:       true,
		Table:        &spec.Table{Schema: "app", Name: "parent"},
		ReferencedBy: []spec.Table{child, {Schema: "app", Name: "other_child"}},
	}
	priorStatement := spec.Statement{Metadata: &spec.Metadata{TargetTable: parentShape}}
	state.entries[parentKey] = &batchTableEntry{state: tablePresent, shape: parentShape}
	childShape := &spec.TableSnapshot{Constraints: []spec.Constraint{{
		Type:             "foreign_key",
		ReferencedSchema: "app",
		ReferencedTable:  "parent",
	}}}
	if err := state.dropInboundEdges(context.Background(), childKey, child, childShape); err != nil {
		t.Fatal(err)
	}
	priorEdges := priorStatement.Metadata.TargetTable.ReferencedBy
	if len(priorEdges) != 2 || priorEdges[0] != child || priorEdges[1].Name != "other_child" {
		t.Fatalf("prior parent snapshot was mutated: %+v", priorEdges)
	}
	if got := state.entries[parentKey].shape.ReferencedBy; len(got) != 1 || got[0].Name != "other_child" {
		t.Fatalf("published parent snapshot has wrong edges: %+v", got)
	}
}

func TestBatchChildDropKeepsEarlierStatementSnapshot(t *testing.T) {
	t.Parallel()
	parent := presentTable("golden", "parent", "id")
	child := spec.Table{Schema: "golden", Name: "child"}
	otherChild := spec.Table{Schema: "golden", Name: "other_child"}
	parent.ReferencedBy = []spec.Table{child, otherChild}
	provider := &t05PresentProvider{snapshots: map[string]*spec.TableSnapshot{
		"golden.parent": parent,
		"golden.child":  t05A3NamedDependent("golden", "child", "golden", "parent"),
	}}
	statements := enrichA3(t, "UPDATE parent SET id=1 WHERE id=2; DROP TABLE child; UPDATE parent SET id=1 WHERE id=2;", spec.DialectMySQL, provider)
	if len(statements) != 3 {
		t.Fatalf("got %d statements, want 3", len(statements))
	}
	for _, probe := range []struct {
		index int
		want  []spec.Table
	}{{0, []spec.Table{child, otherChild}}, {2, []spec.Table{otherChild}}} {
		metadata := statements[probe.index].Metadata
		if metadata == nil || metadata.TargetTable == nil {
			t.Fatalf("statement %d has no target snapshot", probe.index)
		}
		if got := metadata.TargetTable.ReferencedBy; !slices.Equal(got, probe.want) {
			t.Errorf("statement %d inbound edges = %v, want %v", probe.index, got, probe.want)
		}
	}
}
