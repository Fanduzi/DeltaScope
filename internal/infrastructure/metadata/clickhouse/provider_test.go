// Package clickhousemeta verifies read-only ClickHouse metadata queries and connection config.
package clickhousemeta

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func TestConnectionConfigHelpers(t *testing.T) {
	t.Parallel()

	cfg := ConnectionConfig{}
	if got := cfg.Address(); got != "127.0.0.1:9000" {
		t.Fatalf("Address() = %q, want 127.0.0.1:9000", got)
	}
	if got := cfg.DatabaseName(); got != "default" {
		t.Fatalf("DatabaseName() = %q, want default", got)
	}
	if got := cfg.userName(); got != "default" {
		t.Fatalf("userName() = %q, want default", got)
	}
	if tlsCfg, err := cfg.tlsConfig(); err != nil || tlsCfg != nil {
		t.Fatalf("tlsConfig() = %v, %v; want nil, nil", tlsCfg, err)
	}

	pool := x509.NewCertPool()
	tlsEnabled := ConnectionConfig{
		Host:     "ch.internal.example",
		Port:     9440,
		Database: "analytics",
		User:     "auditor",
		TLSMode:  "enabled",
		CACert:   pool,
	}
	if got := tlsEnabled.Address(); got != "ch.internal.example:9440" {
		t.Fatalf("Address() = %q, want ch.internal.example:9440", got)
	}
	if got := tlsEnabled.DatabaseName(); got != "analytics" {
		t.Fatalf("DatabaseName() = %q, want analytics", got)
	}
	tlsCfg, err := tlsEnabled.tlsConfig()
	if err != nil {
		t.Fatalf("tlsConfig() error: %v", err)
	}
	if tlsCfg == nil || tlsCfg.InsecureSkipVerify || tlsCfg.MinVersion != tls.VersionTLS12 || tlsCfg.ServerName != "ch.internal.example" || tlsCfg.RootCAs != pool {
		t.Fatalf("unexpected tls config: %+v", tlsCfg)
	}

	invalidTLS := ConnectionConfig{TLSMode: "insecure"}
	if _, err := invalidTLS.tlsConfig(); err == nil {
		t.Fatal("expected invalid tls_mode to fail")
	}

	if _, err := OpenDBContext(context.Background(), ConnectionConfig{Socket: "/tmp/ch.sock"}); err == nil {
		t.Fatal("expected unix socket connection to be rejected for ClickHouse")
	}
}

func TestDetectDialect(t *testing.T) {
	t.Parallel()

	db := openStubDB(t, map[string]stubResult{
		"select version()": {
			columns: []string{"version"},
			rows:    [][]driver.Value{{"26.8.1.42"}},
		},
	})
	defer db.Close()

	provider := NewProvider(db)
	got, err := provider.DetectDialect(context.Background())
	if err != nil {
		t.Fatalf("DetectDialect() error: %v", err)
	}
	if got != spec.DialectClickHouse {
		t.Fatalf("DetectDialect() = %q, want %q", got, spec.DialectClickHouse)
	}
}

func TestDetectDialectEmptyBannerFails(t *testing.T) {
	t.Parallel()

	db := openStubDB(t, map[string]stubResult{
		"select version()": {
			columns: []string{"version"},
			rows:    [][]driver.Value{{"   "}},
		},
	})
	defer db.Close()

	provider := NewProvider(db)
	if _, err := provider.DetectDialect(context.Background()); err == nil {
		t.Fatal("expected error for empty ClickHouse version banner")
	}
}

func TestFindSchemasForTable(t *testing.T) {
	t.Parallel()

	db := openStubDB(t, map[string]stubResult{
		"from system.tables": {
			columns: []string{"database"},
			rows:    [][]driver.Value{{"analytics"}, {"staging"}},
		},
	})
	defer db.Close()

	provider := NewProvider(db)
	schemas, err := provider.FindSchemasForTable(context.Background(), "Events")
	if err != nil {
		t.Fatalf("FindSchemasForTable() error: %v", err)
	}
	if len(schemas) != 2 || schemas[0] != "analytics" || schemas[1] != "staging" {
		t.Fatalf("FindSchemasForTable() = %#v, want [analytics staging]", schemas)
	}
}

func TestLoadInstanceFactsFramesVersionAndLoadsSystemCatalogs(t *testing.T) {
	t.Parallel()

	db := openStubDB(t, map[string]stubResult{
		"select version()": {
			columns: []string{"version"},
			rows:    [][]driver.Value{{"26.8.1.42"}},
		},
		"from system.clusters": {
			columns: []string{"cluster"},
			rows:    [][]driver.Value{{"prod_cluster"}, {"analytics_cluster"}},
		},
		"from system.databases": {
			columns: []string{"name", "engine"},
			rows: [][]driver.Value{
				{"default", "Atomic"},
				{"analytics", "Replicated"},
				{"legacy", "Ordinary"},
			},
		},
	})
	defer db.Close()

	provider := NewProvider(db)
	facts, err := provider.LoadInstanceFacts(context.Background(), spec.DialectClickHouse, "analytics")
	if err != nil {
		t.Fatalf("LoadInstanceFacts() error: %v", err)
	}
	if facts.Version != "ClickHouse 26.8.1.42" {
		t.Fatalf("facts.Version = %q, want %q", facts.Version, "ClickHouse 26.8.1.42")
	}
	identity := spec.ParseObservedVersion(facts.Version)
	if identity == nil || identity.Product != spec.VersionProductClickHouse || identity.Major != 26 || identity.Minor != 8 {
		t.Fatalf("ParseObservedVersion(%q) = %+v, want ClickHouse 26.8", facts.Version, identity)
	}
	if facts.ClickHouse == nil || !facts.ClickHouse.ClustersKnown || !facts.ClickHouse.DatabasesKnown {
		t.Fatalf("expected ClickHouse clusters and databases known, got %+v", facts.ClickHouse)
	}
	if !facts.ClickHouse.Clusters["prod_cluster"] || !facts.ClickHouse.Clusters["analytics_cluster"] {
		t.Fatalf("unexpected clusters: %#v", facts.ClickHouse.Clusters)
	}
	if facts.ClickHouse.Databases["analytics"] != "Replicated" || facts.ClickHouse.Databases["legacy"] != "Ordinary" {
		t.Fatalf("unexpected databases: %#v", facts.ClickHouse.Databases)
	}
}

func TestLoadInstanceFactsGracefulWhenClusterTableUnavailable(t *testing.T) {
	t.Parallel()

	db := openStubDB(t, map[string]stubResult{
		"select version()": {
			columns: []string{"version"},
			rows:    [][]driver.Value{{"ClickHouse 25.8.3.1"}},
		},
		"from system.clusters": {
			err: errors.New("permission denied"),
		},
		"from system.databases": {
			columns: []string{"name", "engine"},
			rows:    [][]driver.Value{{"default", "Atomic"}},
		},
	})
	defer db.Close()

	provider := NewProvider(db)
	facts, err := provider.LoadInstanceFacts(context.Background(), spec.DialectClickHouse, "default")
	if err != nil {
		t.Fatalf("LoadInstanceFacts() error: %v", err)
	}
	if facts.Version != "ClickHouse 25.8.3.1" {
		t.Fatalf("expected pre-prefixed version preserved, got %q", facts.Version)
	}
	if facts.ClickHouse.ClustersKnown {
		t.Fatalf("expected ClustersKnown=false when system.clusters fails")
	}
	if !facts.ClickHouse.DatabasesKnown || facts.ClickHouse.Databases["default"] != "Atomic" {
		t.Fatalf("expected DatabasesKnown=true, got %+v", facts.ClickHouse)
	}
}

func TestLoadTableSnapshotExistingAndCaseSensitiveColumns(t *testing.T) {
	t.Parallel()

	db := openStubDB(t, map[string]stubResult{
		"from system.tables": {
			columns: []string{"engine", "engine_full", "sorting_key", "primary_key", "partition_key", "comment", "total_rows", "total_bytes"},
			rows: [][]driver.Value{{
				"MergeTree",
				"MergeTree ORDER BY (tenant, EventID)",
				"tenant, EventID",
				"tenant",
				"toYYYYMM(created_at)",
				"Event log",
				int64(12000),
				int64(409600),
			}},
		},
		"from system.columns": {
			columns: []string{"name", "type", "default_kind", "default_expression", "comment", "compression_codec"},
			rows: [][]driver.Value{
				{"EventID", "UInt64", "", "", "event id", "CODEC(Delta, ZSTD)"},
				{"tenant", "LowCardinality(String)", "", "", "tenant key", ""},
				{"note", "Nullable(String)", "DEFAULT", "''", "optional note", ""},
			},
		},
		"from system.parts": {
			columns: []string{"count"},
			rows:    [][]driver.Value{{int64(42)}},
		},
	})
	defer db.Close()

	provider := NewProvider(db)
	snap, err := provider.LoadTableSnapshot(context.Background(), spec.DialectClickHouse, "analytics", "events")
	if err != nil {
		t.Fatalf("LoadTableSnapshot() error: %v", err)
	}
	if !snap.Exists || snap.Schema != "analytics" || snap.Table == nil || snap.Table.Name != "events" || snap.Table.Comment != "Event log" {
		t.Fatalf("unexpected table snapshot header: %+v", snap)
	}
	if snap.ClickHouse == nil || !snap.ClickHouse.ColumnsKnown || !snap.ClickHouse.ActivePartsKnown {
		t.Fatalf("expected ClickHouse columns and active parts known: %+v", snap.ClickHouse)
	}
	if snap.ClickHouse.ActiveParts != 42 || snap.ClickHouse.TotalRows != 12000 || snap.ClickHouse.TotalBytes != 409600 {
		t.Fatalf("unexpected stats: %+v", snap.ClickHouse)
	}
	if _, ok := snap.ClickHouse.Columns["EventID"]; !ok {
		t.Fatalf("expected exact case-sensitive column EventID, got %#v", snap.ClickHouse.Columns)
	}
	if _, ok := snap.ClickHouse.Columns["eventid"]; ok {
		t.Fatalf("column lookup must stay case-sensitive")
	}
	if !snap.ClickHouse.Columns["EventID"].HasCodec || !snap.ClickHouse.Columns["tenant"].IsLowCardinality || !snap.ClickHouse.Columns["note"].IsNullable {
		t.Fatalf("unexpected column metadata flags: %#v", snap.ClickHouse.Columns)
	}
}

func TestLoadTableSnapshotAbsentTableDefaultsSchema(t *testing.T) {
	t.Parallel()

	db := openStubDB(t, map[string]stubResult{
		"where database = ? and name = ?": {
			columns: []string{"engine", "engine_full", "sorting_key", "primary_key", "partition_key", "comment", "total_rows", "total_bytes"},
			rows:    nil,
		},
		"lower(name) = lower(?)": {
			columns: []string{"name"},
			rows:    nil,
		},
	})
	defer db.Close()

	provider := NewProvider(db)
	snap, err := provider.LoadTableSnapshot(context.Background(), spec.DialectClickHouse, "", "missing_events")
	if err != nil {
		t.Fatalf("LoadTableSnapshot() error: %v", err)
	}
	if snap.Exists || snap.Schema != "default" || snap.Table == nil || snap.Table.Name != "missing_events" {
		t.Fatalf("unexpected absent snapshot: %+v", snap)
	}
	if snap.ClickHouse != nil && len(snap.ClickHouse.CaseMismatchTables) != 0 {
		t.Fatalf("expected no case mismatch candidates, got %#v", snap.ClickHouse.CaseMismatchTables)
	}
}

func TestLoadTableSnapshotAbsentTableCollectsCaseMismatchCandidates(t *testing.T) {
	t.Parallel()

	db := openStubDB(t, map[string]stubResult{
		"where database = ? and name = ?": {
			columns: []string{"engine", "engine_full", "sorting_key", "primary_key", "partition_key", "comment", "total_rows", "total_bytes"},
			rows:    nil,
		},
		"lower(name) = lower(?)": {
			columns: []string{"name"},
			rows:    [][]driver.Value{{"Events"}, {"events"}},
		},
	})
	defer db.Close()

	provider := NewProvider(db)
	snap, err := provider.LoadTableSnapshot(context.Background(), spec.DialectClickHouse, "analytics", "EVENTS")
	if err != nil {
		t.Fatalf("LoadTableSnapshot() error: %v", err)
	}
	if snap.Exists || snap.ClickHouse == nil {
		t.Fatalf("expected absent snapshot with ClickHouse case mismatch candidates, got %+v", snap)
	}
	got := snap.ClickHouse.CaseMismatchTables
	if len(got) != 2 || got[0] != "Events" || got[1] != "events" {
		t.Fatalf("CaseMismatchTables = %#v, want [Events events]", got)
	}
}

// --- stub database/sql driver ---

type stubResult struct {
	columns []string
	rows    [][]driver.Value
	err     error
}

var (
	stubMu      sync.Mutex
	stubSeq     int
	stubResults = map[string]map[string]stubResult{}
)

func init() {
	sql.Register("clickhousemeta_stub", stubDriver{})
}

func openStubDB(t *testing.T, results map[string]stubResult) *sql.DB {
	t.Helper()
	stubMu.Lock()
	stubSeq++
	dsn := fmt.Sprintf("stub-%d", stubSeq)
	stubResults[dsn] = results
	stubMu.Unlock()

	t.Cleanup(func() {
		stubMu.Lock()
		delete(stubResults, dsn)
		stubMu.Unlock()
	})

	db, err := sql.Open("clickhousemeta_stub", dsn)
	if err != nil {
		t.Fatalf("open stub db: %v", err)
	}
	return db
}

type stubDriver struct{}

func (stubDriver) Open(name string) (driver.Conn, error) {
	stubMu.Lock()
	res := stubResults[name]
	stubMu.Unlock()
	return &stubConn{results: res}, nil
}

type stubConn struct {
	results map[string]stubResult
}

func (c *stubConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("not implemented") }
func (c *stubConn) Close() error                        { return nil }
func (c *stubConn) Begin() (driver.Tx, error)           { return nil, errors.New("not implemented") }

func (c *stubConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	norm := strings.ToLower(strings.Join(strings.Fields(query), " "))
	for fragment, res := range c.results {
		if strings.Contains(norm, fragment) {
			if res.err != nil {
				return nil, res.err
			}
			return &stubRows{columns: res.columns, rows: res.rows}, nil
		}
	}
	return nil, fmt.Errorf("unexpected query: %s", norm)
}

type stubRows struct {
	columns []string
	rows    [][]driver.Value
	idx     int
}

func (r *stubRows) Columns() []string { return r.columns }
func (r *stubRows) Close() error      { return nil }
func (r *stubRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}
