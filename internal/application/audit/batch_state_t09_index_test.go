// Package audit verifies the T09 index state chain end to end.
package audit

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/report"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

// t09Provider serves fixed per-table snapshots. Each table gets a
// nine-column shape with a vouched (possibly empty) index set — nil Indexes
// is never used here, so "known empty" and "unknown" stay distinct.
type t09Provider struct {
	tables map[string]*spec.TableSnapshot
	calls  []string
}

func (p *t09Provider) LoadInstanceFacts(context.Context, spec.Dialect, string) (*spec.InstanceFacts, error) {
	return &spec.InstanceFacts{}, nil
}

func (p *t09Provider) LoadTableSnapshot(_ context.Context, _ spec.Dialect, schema, table string) (*spec.TableSnapshot, error) {
	p.calls = append(p.calls, schema+"."+table)
	if snap, ok := p.tables[strings.ToLower(table)]; ok {
		return snap, nil
	}
	return &spec.TableSnapshot{Options: map[string]string{"cache_status": "disable"}, Exists: false, Table: &spec.Table{Schema: schema, Name: table}}, nil
}

func t09Table(name string, indexes ...spec.Index) *spec.TableSnapshot {
	columns := make([]spec.Column, 0, 9)
	for _, col := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i"} {
		columns = append(columns, spec.Column{Name: col, Type: "int"})
	}
	return &spec.TableSnapshot{Options: map[string]string{"cache_status": "disable"}, Exists: true,
		Table:   &spec.Table{Name: name},
		Columns: columns,
		Indexes: indexes,
	}
}

func t09Audit(t *testing.T, dialect spec.Dialect, sql string, provider MetadataProvider, rules map[string]string) report.Result {
	t.Helper()
	result, err := AuditSQL(context.Background(), Request{
		SQL:              sql,
		Dialect:          dialect,
		Schema:           "golden",
		ConfigPath:       t05A7Policy(t, rules),
		MetadataProvider: provider,
	})
	if err != nil {
		t.Fatalf("audit: %v", err)
	}
	return result
}

// ADD INDEX publishes the index; a later same-name standalone CREATE INDEX
// must hit ddl.alter.add_index.exists.forbid — proof the transition reached
// the ordered state.
func TestT09AddIndexVisibleToLaterCreateIndex(t *testing.T) {
	t.Parallel()
	for _, dialect := range []spec.Dialect{spec.DialectMySQL, spec.DialectTiDB} {
		dialect := dialect
		t.Run(string(dialect), func(t *testing.T) {
			t.Parallel()
			provider := &t09Provider{tables: map[string]*spec.TableSnapshot{"t": t09Table("t")}}
			result := t09Audit(t, dialect,
				"ALTER TABLE t ADD INDEX idx_dup(a);\nCREATE INDEX idx_dup ON t(a);",
				provider,
				map[string]string{"ddl.alter.add_index.exists.forbid": ""},
			)
			if got := t05FindingsByRule(result, 0, "ddl.alter.add_index.exists.forbid"); len(got) != 0 {
				t.Fatalf("stmt0 fresh add must not collide, got %+v", got)
			}
			findings := t05FindingsByRule(result, 1, "ddl.alter.add_index.exists.forbid")
			if len(findings) != 1 || findings[0].Metadata["name"] != "idx_dup" {
				t.Fatalf("stmt1 same-name CREATE INDEX must report the published index, got %+v", result.Statements[1].Findings)
			}
		})
	}
}

func TestT09StandaloneDropReportsDependencyFromOrderedState(t *testing.T) {
	t.Parallel()
	parent := t09Table("p", spec.Index{Name: "uq_a", Kind: spec.IndexKindUnique, Columns: []string{"a"}})
	parent.Constraints = []spec.Constraint{}
	child := t09Table("c", spec.Index{Name: "idx_a", Kind: spec.IndexKindSecondary, Columns: []string{"a"}})
	child.Constraints = []spec.Constraint{{Name: "fk_c", Type: "foreign_key", Columns: []string{"a"}, ReferencedTable: "p", ReferencedColumns: []string{"a"}}}
	provider := &t09Provider{tables: map[string]*spec.TableSnapshot{"p": parent, "c": child}}
	const warning = "ddl.drop_index.foreign_key.warn"
	result := t09Audit(t, spec.DialectMySQL,
		"DROP INDEX idx_a ON c; DROP INDEX uq_a ON p;",
		provider, map[string]string{warning: ""})
	for i := range result.Statements {
		if findings := t05FindingsByRule(result, i, warning); len(findings) != 1 {
			t.Fatalf("statement %d: got %+v, want one dependency warning", i, findings)
		}
	}
}

// DROP INDEX removes the published index; a later re-add of the freed name
// stays silent.
func TestT09AddDropReaddIndexChain(t *testing.T) {
	t.Parallel()
	for _, dialect := range []spec.Dialect{spec.DialectMySQL, spec.DialectTiDB} {
		dialect := dialect
		t.Run(string(dialect), func(t *testing.T) {
			t.Parallel()
			provider := &t09Provider{tables: map[string]*spec.TableSnapshot{"t": t09Table("t")}}
			result := t09Audit(t, dialect,
				"ALTER TABLE t ADD INDEX idx_a(a);\nDROP INDEX idx_a ON t;\nCREATE INDEX idx_a ON t(a);",
				provider,
				map[string]string{
					"ddl.alter.add_index.exists.forbid":   "",
					"ddl.alter.drop_index.exists.require": "",
				},
			)
			for i := 0; i < 3; i++ {
				if got := t05FindingsByRule(result, i, "ddl.alter.add_index.exists.forbid"); len(got) != 0 {
					t.Fatalf("stmt%d must not report a name collision after drop freed it, got %+v", i, got)
				}
			}
			if got := t05FindingsByRule(result, 1, "ddl.alter.drop_index.exists.require"); len(got) != 0 {
				t.Fatalf("stmt1 standalone DROP INDEX on the published index must see it, got %+v", got)
			}
		})
	}
}

// RENAME INDEX frees the old name and publishes the new one: a later CREATE
// with the old name stays silent, and a later DROP of the new name succeeds.
func TestT09RenameIndexPublishesNewName(t *testing.T) {
	t.Parallel()
	for _, dialect := range []spec.Dialect{spec.DialectMySQL, spec.DialectTiDB} {
		dialect := dialect
		t.Run(string(dialect), func(t *testing.T) {
			t.Parallel()
			provider := &t09Provider{tables: map[string]*spec.TableSnapshot{"t": t09Table("t")}}
			result := t09Audit(t, dialect,
				"ALTER TABLE t ADD INDEX idx_old(a);\nALTER TABLE t RENAME INDEX idx_old TO idx_new;\nDROP INDEX idx_new ON t;\nCREATE INDEX idx_old ON t(a);",
				provider,
				map[string]string{
					"ddl.alter.add_index.exists.forbid":     "",
					"ddl.alter.drop_index.exists.require":   "",
					"ddl.alter.rename_index.exists.require": "",
				},
			)
			if got := t05FindingsByRule(result, 1, "ddl.alter.rename_index.exists.require"); len(got) != 0 {
				t.Fatalf("rename premise must see the published idx_old, got %+v", got)
			}
			if got := t05FindingsByRule(result, 2, "ddl.alter.drop_index.exists.require"); len(got) != 0 {
				t.Fatalf("drop must see the renamed idx_new, got %+v", got)
			}
			if got := t05FindingsByRule(result, 3, "ddl.alter.add_index.exists.forbid"); len(got) != 0 {
				t.Fatalf("freed idx_old name must be addable again, got %+v", got)
			}
		})
	}
}

// A unique index added through CONSTRAINT syntax publishes to the shared
// index set, so a later ALTER ADD INDEX on the same ordered columns trips
// the previously deferred unique-overlap rule.
func TestT09ConstraintUniqueFeedsLaterOverlap(t *testing.T) {
	t.Parallel()
	for _, dialect := range []spec.Dialect{spec.DialectMySQL, spec.DialectTiDB} {
		dialect := dialect
		t.Run(string(dialect), func(t *testing.T) {
			t.Parallel()
			provider := &t09Provider{tables: map[string]*spec.TableSnapshot{"t": t09Table("t")}}
			result := t09Audit(t, dialect,
				"ALTER TABLE t ADD CONSTRAINT uq_ab UNIQUE(a,b);\nALTER TABLE t ADD INDEX s_ab(a,b);",
				provider,
				map[string]string{"ddl.alter.add_index.redundant_unique_overlap.forbid": ""},
			)
			findings := t05FindingsByRule(result, 1, "ddl.alter.add_index.redundant_unique_overlap.forbid")
			if len(findings) != 1 || findings[0].Metadata["index"] != "s_ab" {
				t.Fatalf("stmt1 secondary overlapping the published unique must fire, got %+v", result.Statements[1].Findings)
			}
		})
	}
}

// The same index name on two different tables never collides — state entries
// are keyed by table identity.
func TestT09IndexNamesAreTableScoped(t *testing.T) {
	t.Parallel()
	for _, dialect := range []spec.Dialect{spec.DialectMySQL, spec.DialectTiDB} {
		dialect := dialect
		t.Run(string(dialect), func(t *testing.T) {
			t.Parallel()
			provider := &t09Provider{tables: map[string]*spec.TableSnapshot{
				"t": t09Table("t", spec.Index{Name: "idx_a", Kind: spec.IndexKindSecondary, Columns: []string{"a"}}),
				"u": t09Table("u"),
			}}
			result := t09Audit(t, dialect,
				"ALTER TABLE u ADD INDEX idx_a(a);",
				provider,
				map[string]string{"ddl.alter.add_index.exists.forbid": ""},
			)
			if got := t05FindingsByRule(result, 0, "ddl.alter.add_index.exists.forbid"); len(got) != 0 {
				t.Fatalf("idx_a on t must not collide with idx_a on u, got %+v", got)
			}
		})
	}
}

// t09InboundProvider adds the F04 parent-side directory seam to the fixed
// snapshot provider: the snapshot loader stays child-side, so only this read
// can prove a parent-only inbound dependency.
type t09InboundProvider struct {
	*t09Provider
	edges map[string][]spec.InboundForeignKey
	err   error
}

func (p *t09InboundProvider) LoadInboundForeignKeys(_ context.Context, _ spec.Dialect, _, table string) ([]spec.InboundForeignKey, error) {
	if p.err != nil {
		return nil, p.err
	}
	return p.edges[strings.ToLower(table)], nil
}

// A parent-only catalog read proves the inbound dependency when the target is
// the sole eligible referenced key — the native 1553 binding — and stays
// silent when an alternate member covers the same columns.
func TestT09StandaloneDropReportsParentOnlyDependency(t *testing.T) {
	t.Parallel()
	const warning = "ddl.drop_index.foreign_key.warn"
	sole := t09Table("p", spec.Index{Name: "ref_key", Kind: spec.IndexKindUnique, Columns: []string{"k"}})
	sole.Constraints = []spec.Constraint{}
	alternate := t09Table("p", spec.Index{Name: "ref_key", Kind: spec.IndexKindUnique, Columns: []string{"k"}},
		spec.Index{Name: "spare_key", Kind: spec.IndexKindSecondary, Columns: []string{"k", "id"}})
	alternate.Constraints = []spec.Constraint{}
	cases := []struct {
		name  string
		table *spec.TableSnapshot
		want  int
	}{
		{name: "sole referenced key", table: sole, want: 1},
		{name: "alternate coverer", table: alternate, want: 0},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			provider := &t09InboundProvider{
				t09Provider: &t09Provider{tables: map[string]*spec.TableSnapshot{"p": tc.table}},
				edges:       map[string][]spec.InboundForeignKey{"p": {{Schema: "golden", Table: "c", ReferencedColumns: []string{"k"}}}},
			}
			result := t09Audit(t, spec.DialectMySQL, "DROP INDEX ref_key ON p;", provider, map[string]string{warning: ""})
			if got := t05FindingsByRule(result, 0, warning); len(got) != tc.want {
				t.Fatalf("findings = %+v, want %d dependency warning(s)", got, tc.want)
			}
		})
	}
}

// The directory read is not degraded into a silent pass: a failed catalog read
// aborts the audit like every other provider read.
func TestT09InboundDirectoryReadErrorAbortsAudit(t *testing.T) {
	t.Parallel()
	sentinel := errors.New("inbound directory unavailable")
	table := t09Table("p", spec.Index{Name: "ref_key", Kind: spec.IndexKindUnique, Columns: []string{"k"}})
	table.Constraints = []spec.Constraint{}
	provider := &t09InboundProvider{
		t09Provider: &t09Provider{tables: map[string]*spec.TableSnapshot{"p": table}},
		err:         sentinel,
	}
	if _, err := AuditSQL(context.Background(), Request{
		SQL:              "DROP INDEX ref_key ON p;",
		Dialect:          spec.DialectMySQL,
		Schema:           "golden",
		ConfigPath:       t05A7Policy(t, map[string]string{"ddl.drop_index.foreign_key.warn": ""}),
		MetadataProvider: provider,
	}); !errors.Is(err, sentinel) {
		t.Fatalf("err = %v, want the catalog failure", err)
	}
}

// F04 R2: the provider directory is a pre-batch catalog read. Once the batch
// itself removes the inbound foreign key, the directory is stale — the later
// standalone drop must not report a dependency the batch already discharged
// (nor keep the pre-state the native server would no longer refuse).
func TestT09StandaloneDropIgnoresStaleCatalogDirectoryAfterBatchForeignKeyDrop(t *testing.T) {
	t.Parallel()
	const warning = "ddl.drop_index.foreign_key.warn"
	parent := t09Table("p", spec.Index{Name: "ref_key", Kind: spec.IndexKindUnique, Columns: []string{"k"}})
	parent.Constraints = []spec.Constraint{}
	child := t09Table("c", spec.Index{Name: "support_key", Kind: spec.IndexKindSecondary, Columns: []string{"k"}})
	child.Constraints = []spec.Constraint{{Name: "fk_c", Type: "foreign_key", Columns: []string{"k"}, ReferencedTable: "p", ReferencedColumns: []string{"k"}}}
	provider := &t09InboundProvider{
		t09Provider: &t09Provider{tables: map[string]*spec.TableSnapshot{"p": parent, "c": child}},
		edges:       map[string][]spec.InboundForeignKey{"p": {{Schema: "golden", Table: "c", ReferencedColumns: []string{"k"}}}},
	}
	result := t09Audit(t, spec.DialectMySQL,
		"ALTER TABLE c DROP FOREIGN KEY fk_c; DROP INDEX ref_key ON p;",
		provider, map[string]string{warning: ""})
	if got := t05FindingsByRule(result, 1, warning); len(got) != 0 {
		t.Fatalf("stale catalog directory must not warn after the batch dropped the FK, got %+v", got)
	}
}

// F04 R2 contrast: skipping the batch-owned child must not silence another
// child whose pre-batch directory edge still proves the dependency.
func TestT09StandaloneDropKeepsUntouchedChildDependency(t *testing.T) {
	t.Parallel()
	const warning = "ddl.drop_index.foreign_key.warn"
	parent := t09Table("p", spec.Index{Name: "ref_key", Kind: spec.IndexKindUnique, Columns: []string{"k"}})
	parent.Constraints = []spec.Constraint{}
	dropped := t09Table("c", spec.Index{Name: "support_key", Kind: spec.IndexKindSecondary, Columns: []string{"k"}})
	dropped.Constraints = []spec.Constraint{{Name: "fk_c", Type: "foreign_key", Columns: []string{"k"}, ReferencedTable: "p", ReferencedColumns: []string{"k"}}}
	provider := &t09InboundProvider{
		t09Provider: &t09Provider{tables: map[string]*spec.TableSnapshot{"p": parent, "c": dropped}},
		edges: map[string][]spec.InboundForeignKey{"p": {
			{Schema: "golden", Table: "c", ReferencedColumns: []string{"k"}},
			{Schema: "golden", Table: "c2", ReferencedColumns: []string{"k"}},
		}},
	}
	result := t09Audit(t, spec.DialectMySQL,
		"ALTER TABLE c DROP FOREIGN KEY fk_c; DROP INDEX ref_key ON p;",
		provider, map[string]string{warning: ""})
	if got := t05FindingsByRule(result, 1, warning); len(got) != 1 {
		t.Fatalf("untouched child c2 still depends on the key, got %+v", got)
	}
}
