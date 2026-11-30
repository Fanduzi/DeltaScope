package ddl

import (
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func TestPGIndexOpclassCatalogBinding(t *testing.T) {
	target := spec.PGIndexOpclassTarget{
		Table: spec.PGDestructiveTableTarget{Table: spec.Table{Schema: "app", Name: "t"}}, Column: "i", Method: "brin", Schema: "pg_catalog", Name: "int4_minmax_ops", HasParameters: true, IndexName: "Probe", IfNotExists: true,
	}
	for _, tc := range []struct {
		name, observedName, destination, support, reason, gap string
	}{
		{name: "different quoted index name", observedName: "probe", destination: "occupied", support: "absent", gap: "index.opclass_catalog"},
		{name: "vacant with no parameter support", observedName: "Probe", destination: "vacant", support: "absent", reason: "index_opclass_parameters_unsupported"},
		{name: "guard applies after input checks", observedName: "Probe", destination: "occupied", support: "absent"},
		{name: "unobserved destination", observedName: "Probe", support: "absent", gap: "index.opclass_parameter_destination"},
		{name: "unobserved support", observedName: "Probe", destination: "vacant", gap: "index.opclass_parameters"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			observed := target
			observed.IndexName = tc.observedName
			s := spec.Statement{DDL: &spec.DDL{PGIndexOpclass: &target},
				Metadata: &spec.Metadata{Instance: &spec.InstanceFacts{Version: "PostgreSQL 17.7"}, PGIndexOpclass: &spec.PGIndexOpclassState{
					Target: observed, Exists: true, InputCompatibility: "compatible", DestinationStatus: tc.destination, ParameterSupport: tc.support,
				}}}
			if reason, gap := assessPGIndexOpclass(s); reason != tc.reason || gap != tc.gap {
				t.Fatalf("assessment = (%q, %q), want (%q, %q)", reason, gap, tc.reason, tc.gap)
			}
		})
	}
}
