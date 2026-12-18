package spec

import "testing"

func TestClickHouseVersionIdentity(t *testing.T) {
	if got := VersionProductForDialect(DialectClickHouse); got != VersionProductClickHouse {
		t.Fatalf("VersionProductForDialect(clickhouse) = %q, want %q", got, VersionProductClickHouse)
	}

	observed := ParseObservedVersion("ClickHouse 26.8.1.42")
	if observed == nil {
		t.Fatalf("expected non-nil observed ClickHouse version")
	}
	if observed.Product != VersionProductClickHouse || observed.Version != "26.8.1" || !observed.ValidatedRange {
		t.Fatalf("unexpected observed version: %+v", observed)
	}

	unvalidated := ParseObservedVersion("ClickHouse 23.1.2.3")
	if unvalidated == nil || unvalidated.Product != VersionProductClickHouse || unvalidated.ValidatedRange {
		t.Fatalf("expected unvalidated ClickHouse 23.1.2, got %+v", unvalidated)
	}

	// Numeric MySQL banner must remain MySQL, never ClickHouse.
	mysqlObserved := ParseObservedVersion("8.4.10")
	if mysqlObserved == nil || mysqlObserved.Product != VersionProductMySQL {
		t.Fatalf("expected MySQL product for 8.4.10, got %+v", mysqlObserved)
	}
}
