package postgresqlmeta

import (
	"context"
	"database/sql/driver"
	"strings"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

// F10: the cascade dependents read counts the persistent relations TRUNCATE
// ... CASCADE empties beyond the authored targets, and stays unobserved when
// any reached relation cannot be vouched.
func TestResolvePGTruncateCascadeDependents(t *testing.T) {
	targets := []spec.PGDestructiveTableTarget{{Table: spec.Table{Schema: "app", Name: "cascade_src"}}}
	for _, tc := range []struct {
		name  string
		value driver.Value
		known bool
		want  int
	}{
		{name: "proven dependents", value: int64(2), known: true, want: 2},
		{name: "proven zero", value: int64(0), known: true},
		{name: "unobservable closure", value: nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, log := openTestDB(t, map[string]testQueryResult{
				"select refs.conrelid from cascade c": {columns: []string{"dependents"}, rows: [][]driver.Value{{tc.value}}},
			})
			defer db.Close()
			got, err := NewProvider(db).ResolveObject(context.Background(), spec.DialectPostgreSQL,
				spec.ObjectLookupRequest{Type: "truncate_cascade_dependents", PGDestructiveTargets: targets})
			if err != nil || (got != nil) != tc.known {
				t.Fatalf("observation=%+v error=%v", got, err)
			}
			query := log.Queries()
			if len(query) != 1 || strings.Contains(query[0], targets[0].Table.Name) ||
				!strings.Contains(query[0], "not h.inhdetachpending") ||
				!strings.Contains(query[0], "fk.oid OPERATOR(pg_catalog.=) scope.parent") {
				t.Fatal(query)
			}
			if !tc.known {
				return
			}
			facts := got.PGTruncateCascadeDependents
			if facts == nil || !facts.Matches(targets) || facts.Dependents != tc.want {
				t.Fatalf("facts=%+v", facts)
			}
		})
	}
}
