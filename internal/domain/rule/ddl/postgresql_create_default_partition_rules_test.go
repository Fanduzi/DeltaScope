package ddl

import (
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func TestPGDefaultPartitionCatalogBinding(t *testing.T) {
	target := spec.PGDestructiveTableTarget{Table: spec.Table{Schema: "app", Name: "dst"}}
	parent := spec.PGDestructiveTableTarget{Table: spec.Table{Schema: "app", Name: "Parent"}}
	for _, tc := range []struct {
		name, observedParent     string
		destinationExists, guard bool
		reason, gap              string
	}{
		{name: "occupied slot", observedParent: "Parent", reason: "default_partition_occupied"},
		{name: "case-distinct parent", observedParent: "parent", gap: "create_table.partition_catalog"},
		{name: "occupied guarded destination", observedParent: "Parent", destinationExists: true, guard: true},
		{name: "occupied unguarded destination", observedParent: "Parent", destinationExists: true, gap: "create_table.partition_destination"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			observed := parent
			observed.Table.Name = tc.observedParent
			s := spec.Statement{DDL: &spec.DDL{PGCreateDefaultPartition: &spec.PGCreateDefaultPartition{Target: target, Parent: parent, IfNotExists: tc.guard}},
				Metadata: &spec.Metadata{Instance: &spec.InstanceFacts{Version: "PostgreSQL 17.7"}, PGCreateDefaultPartition: &spec.PGCreateDefaultPartitionState{
					Target: target, Parent: observed, SchemaExists: true, TargetExists: tc.destinationExists, ParentKind: "p", ParentPersistence: "p", Strategy: "l", DefaultSlot: "occupied",
				}}}
			if reason, gap := assessPGCreateDefaultPartition(s); reason != tc.reason || gap != tc.gap {
				t.Fatalf("assessment = (%q, %q), want (%q, %q)", reason, gap, tc.reason, tc.gap)
			}
		})
	}
}
