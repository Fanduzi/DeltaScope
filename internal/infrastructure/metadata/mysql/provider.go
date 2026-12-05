// Package mysqlmeta implements metadata-aware audit adapters over the MySQL protocol.
package mysqlmeta

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	gomysql "github.com/go-sql-driver/mysql"

	appaudit "github.com/Fanduzi/DeltaScope/internal/application/audit"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

// DefaultConnectTimeout is the default timeout for initial metadata connection.
const DefaultConnectTimeout = 5 * time.Second

// ConnectionConfig describes one MySQL-compatible metadata connection.
type ConnectionConfig struct {
	Host           string
	Port           int
	Socket         string
	User           string
	Password       string
	Database       string
	ConnectTimeout time.Duration
	TLSMode        string         // "disabled" (default) or "enabled"
	CACert         *x509.CertPool // pre-parsed CA pool; only used when tls_mode=enabled
}

// connectTimeout returns the configured timeout, defaulting to DefaultConnectTimeout when zero.
func (c ConnectionConfig) connectTimeout() time.Duration {
	if c.ConnectTimeout <= 0 {
		return DefaultConnectTimeout
	}
	return c.ConnectTimeout
}

// Network reports the driver network name for the connection.
func (c ConnectionConfig) Network() string {
	if strings.TrimSpace(c.Socket) != "" {
		return "unix"
	}
	return "tcp"
}

// Address reports the driver address for the connection.
func (c ConnectionConfig) Address() string {
	if strings.TrimSpace(c.Socket) != "" {
		return strings.TrimSpace(c.Socket)
	}
	host := strings.TrimSpace(c.Host)
	if host == "" {
		host = "127.0.0.1"
	}
	port := c.Port
	if port == 0 {
		port = 3306
	}
	return net.JoinHostPort(host, strconv.Itoa(port))
}

// mysqlConfig builds a go-sql-driver/mysql Config from this connection config.
// When TLS is enabled, the TLS config is set directly on the driver config
// rather than using RegisterTLSConfig, avoiding global state accumulation.
func (c ConnectionConfig) mysqlConfig() *gomysql.Config {
	cfg := gomysql.NewConfig()
	cfg.Net = c.Network()
	cfg.Addr = c.Address()
	cfg.User = c.User
	cfg.Passwd = c.Password
	cfg.Collation = "utf8mb4_general_ci"
	cfg.Timeout = c.connectTimeout()
	cfg.InterpolateParams = true

	if strings.TrimSpace(c.Database) != "" {
		cfg.DBName = strings.TrimSpace(c.Database)
	}

	tlsMode := strings.ToLower(strings.TrimSpace(c.TLSMode))
	if tlsMode == "enabled" {
		host := strings.TrimSpace(c.Host)
		if host == "" {
			host = "127.0.0.1"
		}
		tlsCfg := &tls.Config{
			ServerName:         host,
			InsecureSkipVerify: false,
		}
		if c.CACert != nil {
			tlsCfg.RootCAs = c.CACert
		}
		cfg.TLS = tlsCfg
	}

	return cfg
}

func (c ConnectionConfig) DSN() string {
	return c.mysqlConfig().FormatDSN()
}

// OpenDBContext connects to a MySQL-compatible database for metadata reads,
// respecting the caller's context for cancellation and applying the configured
// connect timeout as a deadline. The caller is responsible for closing the
// returned *sql.DB.
func OpenDBContext(ctx context.Context, config ConnectionConfig) (*sql.DB, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	connector, err := gomysql.NewConnector(config.mysqlConfig())
	if err != nil {
		return nil, fmt.Errorf("create metadata connector: %w", err)
	}
	db := sql.OpenDB(connector)

	db.SetMaxOpenConns(25)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(5 * time.Minute)
	db.SetConnMaxIdleTime(1 * time.Minute)

	timeoutCtx, cancel := context.WithTimeout(ctx, config.connectTimeout())
	defer cancel()
	if err := db.PingContext(timeoutCtx); err != nil {
		db.Close()
		return nil, fmt.Errorf("ping metadata connection: %w", err)
	}

	return db, nil
}

// OpenDB connects to a MySQL-compatible database for metadata reads using a
// background context. The caller is responsible for closing the returned *sql.DB.
func OpenDB(config ConnectionConfig) (*sql.DB, error) {
	return OpenDBContext(context.Background(), config)
}

// Provider loads metadata facts through a MySQL-compatible SQL connection.
type Provider struct {
	db *sql.DB
}

// NewProvider builds a metadata provider on top of an existing SQL handle.
func NewProvider(db *sql.DB) *Provider {
	return &Provider{db: db}
}

// DetectDialect reads server version information and classifies the SQL dialect.
func (p *Provider) DetectDialect(ctx context.Context) (spec.Dialect, error) {
	var version string
	if err := p.db.QueryRowContext(ctx, `select version()`).Scan(&version); err != nil {
		return "", fmt.Errorf("query server version: %w", err)
	}
	return detectDialectFromVersion(version), nil
}

// FindSchemasForTable lists schemas that currently contain the named table.
func (p *Provider) FindSchemasForTable(ctx context.Context, table string) ([]string, error) {
	rows, err := p.db.QueryContext(ctx, `
		select table_schema
		from information_schema.tables
		where table_name = ?
		order by table_schema
	`, table)
	if err != nil {
		return nil, fmt.Errorf("query schemas for table %s: %w", table, err)
	}
	defer rows.Close()

	schemas := make([]string, 0)
	for rows.Next() {
		var schema string
		if err := rows.Scan(&schema); err != nil {
			return nil, fmt.Errorf("scan schema for table %s: %w", table, err)
		}
		schemas = append(schemas, schema)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate schemas for table %s: %w", table, err)
	}
	return schemas, nil
}

var _ appaudit.MetadataProvider = (*Provider)(nil)
var _ appaudit.MySQLSRSDependencyReader = (*Provider)(nil)

// LoadInstanceFacts reads server-level variables that influence audit behavior.
// Facts that cannot be observed stay unknown (Known=false) rather than being
// back-filled with defaults — rules downgrade to bounded evidence gaps on them.
func (p *Provider) LoadInstanceFacts(ctx context.Context, _ spec.Dialect, _ string) (*spec.InstanceFacts, error) {
	rows, err := p.db.QueryContext(ctx, `
		show variables where Variable_name in
		('version','character_set_database','character_set_server','collation_server','default_collation_for_utf8mb4','innodb_large_prefix','innodb_default_row_format','innodb_adaptive_hash_index','innodb_page_size','tidb_enable_clustered_index','restrict_fk_on_non_standard_key','tidb_enable_check_constraint','tidb_enable_resource_control')
	`)
	if err != nil {
		return nil, fmt.Errorf("query instance facts: %w", err)
	}
	defer rows.Close()

	facts := &spec.InstanceFacts{}
	for rows.Next() {
		var name string
		var value string
		if err := rows.Scan(&name, &value); err != nil {
			return nil, fmt.Errorf("scan instance fact: %w", err)
		}
		switch strings.ToLower(name) {
		case "version":
			facts.Version = value
		case "character_set_database":
			facts.DefaultCharset = value
		case "character_set_server":
			facts.ServerCharset = strings.ToLower(strings.TrimSpace(value))
		case "collation_server":
			facts.ServerCollation = strings.ToLower(strings.TrimSpace(value))
		case "default_collation_for_utf8mb4":
			facts.DefaultCollationForUTF8MB4 = strings.ToLower(strings.TrimSpace(value))
		case "innodb_large_prefix":
			facts.InnoDBLargePrefixEnabled = normalizeOnOff(value)
			facts.InnoDBLargePrefixKnown = true
		case "innodb_default_row_format":
			facts.InnoDBDefaultRowFormat = strings.ToLower(value)
		case "innodb_adaptive_hash_index":
			facts.InnoDBAdaptiveHashEnabled = normalizeOnOff(value)
		case "innodb_page_size":
			if parsed, parseErr := strconv.Atoi(strings.TrimSpace(value)); parseErr == nil && parsed > 0 {
				facts.InnoDBPageSizeBytes = parsed
				facts.InnoDBPageSizeKnown = true
			}
		case "tidb_enable_clustered_index":
			// The session-scoped mode governs unstated-type PK storage on
			// TiDB (v8.5.0 pkg/ddl/create_table.go L1582-1593). MySQL never
			// returns the row, so only the TiDB arm below consumes it.
			facts.TiDBEnableClusteredIndex = strings.ToLower(strings.TrimSpace(value))
		case "restrict_fk_on_non_standard_key":
			// MySQL 8.4+'s non-standard referenced-key refusal gate —
			// absent on 5.7/8.0/TiDB so an unobserved answer is resolved
			// by dialect and version downstream, never by a guessed value.
			facts.RestrictNonStandardKey = normalizeOnOff(value)
			facts.RestrictNonStandardKeyKnown = true
		case "tidb_enable_check_constraint":
			// TiDB's CHECK storage/enforcement switch (v8.5.0) — OFF means
			// CHECK syntax parses but no member is stored or enforced.
			// MySQL never returns the row; unobserved stays Known=false.
			facts.TiDBEnableCheckConstraint = normalizeOnOff(value)
			facts.TiDBEnableCheckConstraintKnown = true
		case "tidb_enable_resource_control":
			// TiDB's resource-control gate (v8.5.0) — OFF refuses every
			// CREATE/ALTER/DROP RESOURCE GROUP before existence checks.
			// MySQL never returns the row; unobserved stays Known=false.
			facts.TiDBEnableResourceControl = normalizeOnOff(value)
			facts.TiDBEnableResourceControlKnown = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate instance facts: %w", err)
	}

	// TiDB's index-length bound is the tidb-server max-index-length config,
	// not a system variable. SHOW CONFIG is the supported read path. An
	// actual read failure propagates as a provider error; only a clean read
	// with no usable or no consistent value leaves the fact unknown so the
	// rule reports a bounded gap instead of assuming the 3072 default.
	if strings.Contains(strings.ToLower(facts.Version), "-tidb-") {
		value, known, cfgErr := p.loadTiDBMaxIndexLength(ctx)
		if cfgErr != nil {
			return nil, fmt.Errorf("load tidb max-index-length: %w", cfgErr)
		}
		if known {
			facts.TiDBMaxIndexLengthBytes = value
			facts.TiDBMaxIndexLengthKnown = true
		}
		alterPK, alterKnown, alterErr := p.loadTiDBAlterPrimaryKey(ctx)
		if alterErr != nil {
			return nil, fmt.Errorf("load tidb alter-primary-key: %w", alterErr)
		}
		if alterKnown {
			facts.TiDBAlterPrimaryKey = alterPK
			facts.TiDBAlterPrimaryKeyKnown = true
		}
		splitMax, splitKnown, splitErr := p.loadTiDBSplitRegionMaxNum(ctx)
		if splitErr != nil {
			return nil, fmt.Errorf("load tidb split-region-max-num: %w", splitErr)
		}
		if splitKnown {
			facts.TiDBSplitRegionMaxNum = splitMax
			facts.TiDBSplitRegionMaxNumKnown = true
		}
	} else {
		// A non-TiDB server never consults the clustered-index mode — an
		// unexpected row must not leak a TiDB fact onto MySQL facts.
		facts.TiDBEnableClusteredIndex = ""
	}
	return facts, nil
}

// loadTiDBMaxIndexLength reads the effective tidb-server max-index-length
// configuration via SHOW CONFIG and verifies every matching row — one row
// per tidb-server instance — never trusting the first row alone. Query,
// scan, and iteration failures return an error (provider errors never
// degrade into gaps); an unparsable or non-positive value marks the read
// unverifiable but the stream is still drained, so a later failure still
// surfaces as an error. A clean read ends in zero rows, an invalid value,
// or disagreeing instances → ok=false: the fact stays unknown rather than
// fabricating a bound.
func (p *Provider) loadTiDBMaxIndexLength(ctx context.Context) (value int, ok bool, err error) {
	rows, err := p.db.QueryContext(ctx, `
		show config where Type = 'tidb' and Name = 'max-index-length'
	`)
	if err != nil {
		return 0, false, fmt.Errorf("query tidb max-index-length: %w", err)
	}
	defer rows.Close()

	consistent := true
	for rows.Next() {
		var typ, instance, name, raw string
		if err := rows.Scan(&typ, &instance, &name, &raw); err != nil {
			return 0, false, fmt.Errorf("scan tidb max-index-length: %w", err)
		}
		parsed, parseErr := strconv.Atoi(strings.TrimSpace(raw))
		if parseErr != nil || parsed <= 0 {
			// An unusable value marks the read unverifiable but the stream
			// is still drained to its end: a later scan or iteration
			// failure remains a provider error, never an unknown fact.
			consistent = false
			continue
		}
		if !ok {
			value, ok = parsed, true
		} else if parsed != value {
			consistent = false
		}
	}
	if err := rows.Err(); err != nil {
		return 0, false, fmt.Errorf("iterate tidb max-index-length: %w", err)
	}
	if !consistent {
		return 0, false, nil
	}
	return value, ok, nil
}

// loadTiDBSplitRegionMaxNum reads the tidb-server split-region-max-num
// configuration via SHOW CONFIG — the REGIONS-count bound the SPLIT
// statement's BETWEEN form is checked against upstream. Same contract
// as loadTiDBMaxIndexLength: query, scan, and iteration failures
// propagate as provider errors, and every matching row (one per
// tidb-server instance) must carry the same positive value or the fact
// stays unknown so a BETWEEN form resolves to a bounded gap, never a
// guessed 1000 default (issue #102 T23-R8).
func (p *Provider) loadTiDBSplitRegionMaxNum(ctx context.Context) (value int, ok bool, err error) {
	rows, err := p.db.QueryContext(ctx, `
		show config where Type = 'tidb' and Name = 'split-region-max-num'
	`)
	if err != nil {
		return 0, false, fmt.Errorf("query tidb split-region-max-num: %w", err)
	}
	defer rows.Close()

	consistent := true
	for rows.Next() {
		var typ, instance, name, raw string
		if err := rows.Scan(&typ, &instance, &name, &raw); err != nil {
			return 0, false, fmt.Errorf("scan tidb split-region-max-num: %w", err)
		}
		if !strings.EqualFold(strings.TrimSpace(name), "split-region-max-num") {
			// The server-side WHERE already filters; the name guard keeps
			// a generic `show config` stub or a divergent row set from
			// leaking a different config's value into this fact.
			continue
		}
		parsed, parseErr := strconv.Atoi(strings.TrimSpace(raw))
		if parseErr != nil || parsed <= 0 {
			consistent = false
			continue
		}
		if !ok {
			value, ok = parsed, true
		} else if parsed != value {
			consistent = false
		}
	}
	if err := rows.Err(); err != nil {
		return 0, false, fmt.Errorf("iterate tidb split-region-max-num: %w", err)
	}
	if !consistent {
		return 0, false, nil
	}
	return value, ok, nil
}

// loadTiDBAlterPrimaryKey reads the effective tidb-server
// alter-primary-key configuration via SHOW CONFIG — the fact the int_only
// clustered mode defers to for a single-int PK (upstream: !AlterPrimaryKey
// && isSingleIntPK). Same contract as loadTiDBMaxIndexLength: query, scan,
// and iteration failures propagate as provider errors; every matching row
// (one per tidb-server instance) must parse and agree, otherwise the fact
// stays unknown so a declared unstated-type PK resolves to a bounded gap
// rather than a guessed handle answer.
func (p *Provider) loadTiDBAlterPrimaryKey(ctx context.Context) (value bool, ok bool, err error) {
	rows, err := p.db.QueryContext(ctx, `
		show config where Type = 'tidb' and Name = 'alter-primary-key'
	`)
	if err != nil {
		return false, false, fmt.Errorf("query tidb alter-primary-key: %w", err)
	}
	defer rows.Close()

	consistent := true
	for rows.Next() {
		var typ, instance, name, raw string
		if err := rows.Scan(&typ, &instance, &name, &raw); err != nil {
			return false, false, fmt.Errorf("scan tidb alter-primary-key: %w", err)
		}
		parsed, parseErr := strconv.ParseBool(strings.ToLower(strings.TrimSpace(raw)))
		if parseErr != nil {
			consistent = false
			continue
		}
		if !ok {
			value, ok = parsed, true
		} else if parsed != value {
			consistent = false
		}
	}
	if err := rows.Err(); err != nil {
		return false, false, fmt.Errorf("iterate tidb alter-primary-key: %w", err)
	}
	if !consistent {
		return false, false, nil
	}
	return value, ok, nil
}

func normalizeOnOff(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "on", "yes", "true":
		return true
	default:
		return false
	}
}

func charsetFromCollation(collation string) string {
	if idx := strings.Index(collation, "_"); idx > 0 {
		return collation[:idx]
	}
	return ""
}

func detectDialectFromVersion(version string) spec.Dialect {
	if strings.Contains(strings.ToLower(version), "tidb") {
		return spec.DialectTiDB
	}
	return spec.DialectMySQL
}

func ptrInt64(value int64) *int64 {
	return &value
}
