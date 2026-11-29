// Package mysqlmeta verifies the F04 parent-side inbound foreign-key read.
package mysqlmeta

import (
	"context"
	"database/sql/driver"
	"errors"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

// testInboundDirectoryFragment is the stub key for the standalone DROP INDEX
// parent-side directory — its ORDER BY names the constraint column, so it
// never collides with the shared key_column_usage fragment or the TiDB
// reverse-edge projection.
const testInboundDirectoryFragment = "order by k.table_schema, k.table_name, k.constraint_name"

func TestF04LoadInboundForeignKeys(t *testing.T) {
	t.Parallel()
	db := openTestDB(t, map[string]testQueryResult{
		testInboundDirectoryFragment: {
			columns: []string{"table_schema", "table_name", "constraint_name", "referenced_column_name"},
			rows: [][]driver.Value{
				{"app", "c", "fk_c", "k"},
				{"app", "c", "fk_c", "id"},
				{"app", "c2", "fk_c2", "k"},
			},
		},
	})
	edges, err := NewProvider(db).LoadInboundForeignKeys(context.Background(), spec.DialectMySQL, "app", "p")
	if err != nil {
		t.Fatalf("LoadInboundForeignKeys: %v", err)
	}
	if len(edges) != 2 {
		t.Fatalf("edges = %#v, want two child constraints", edges)
	}
	if edges[0].Schema != "app" || edges[0].Table != "c" || len(edges[0].ReferencedColumns) != 2 ||
		edges[0].ReferencedColumns[0] != "k" || edges[0].ReferencedColumns[1] != "id" {
		t.Fatalf("edges[0] = %#v, want app.c referenced [k id] in ordinal order", edges[0])
	}
	if edges[1].Table != "c2" || len(edges[1].ReferencedColumns) != 1 || edges[1].ReferencedColumns[0] != "k" {
		t.Fatalf("edges[1] = %#v, want app.c2 referenced [k]", edges[1])
	}
}

func TestF04LoadInboundForeignKeysErrorPropagates(t *testing.T) {
	t.Parallel()
	sentinel := errors.New("catalog read failed")
	db := openTestDB(t, map[string]testQueryResult{
		testInboundDirectoryFragment: {queryErr: sentinel},
	})
	if _, err := NewProvider(db).LoadInboundForeignKeys(context.Background(), spec.DialectTiDB, "app", "p"); !errors.Is(err, sentinel) {
		t.Fatalf("err = %v, want the catalog failure", err)
	}
}
