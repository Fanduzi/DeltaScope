package clickhousemeta

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	appaudit "github.com/Fanduzi/DeltaScope/internal/application/audit"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

// Provider loads read-only ClickHouse metadata facts from system.* tables.
type Provider struct {
	db *sql.DB
}

// NewProvider builds a ClickHouse metadata provider over an existing *sql.DB.
func NewProvider(db *sql.DB) *Provider {
	return &Provider{db: db}
}

var _ appaudit.MetadataProvider = (*Provider)(nil)

// DetectDialect queries ClickHouse version() and returns spec.DialectClickHouse.
func (p *Provider) DetectDialect(ctx context.Context) (spec.Dialect, error) {
	var version string
	if err := p.db.QueryRowContext(ctx, `SELECT version()`).Scan(&version); err != nil {
		return "", fmt.Errorf("query clickhouse version: %w", err)
	}
	if strings.TrimSpace(version) == "" {
		return "", fmt.Errorf("clickhouse version banner was empty")
	}
	return spec.DialectClickHouse, nil
}

// FindSchemasForTable lists ClickHouse databases containing the exact case-sensitive table name.
func (p *Provider) FindSchemasForTable(ctx context.Context, table string) ([]string, error) {
	rows, err := p.db.QueryContext(ctx, `
		SELECT DISTINCT database
		FROM system.tables
		WHERE name = ?
		  AND database NOT IN ('system', 'INFORMATION_SCHEMA', 'information_schema')
		ORDER BY database
	`, table)
	if err != nil {
		return nil, fmt.Errorf("query clickhouse databases for table %s: %w", table, err)
	}
	defer rows.Close()

	databases := make([]string, 0)
	for rows.Next() {
		var db string
		if err := rows.Scan(&db); err != nil {
			return nil, fmt.Errorf("scan clickhouse database for table %s: %w", table, err)
		}
		databases = append(databases, db)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate clickhouse databases for table %s: %w", table, err)
	}
	return databases, nil
}

// LoadInstanceFacts reads ClickHouse server version, clusters, and database engines.
func (p *Provider) LoadInstanceFacts(ctx context.Context, _ spec.Dialect, _ string) (*spec.InstanceFacts, error) {
	var rawVersion string
	if err := p.db.QueryRowContext(ctx, `SELECT version()`).Scan(&rawVersion); err != nil {
		return nil, fmt.Errorf("query clickhouse version: %w", err)
	}

	versionBanner := strings.TrimSpace(rawVersion)
	if versionBanner != "" && !strings.HasPrefix(strings.ToLower(versionBanner), "clickhouse") {
		versionBanner = "ClickHouse " + versionBanner
	}

	chFacts := &spec.ClickHouseInstanceFacts{}

	// Load cluster names from system.clusters.
	clusterRows, err := p.db.QueryContext(ctx, `SELECT DISTINCT cluster FROM system.clusters`)
	if err == nil {
		clusters := make(map[string]bool)
		for clusterRows.Next() {
			var name string
			if scanErr := clusterRows.Scan(&name); scanErr != nil {
				_ = clusterRows.Close()
				return nil, fmt.Errorf("scan clickhouse cluster: %w", scanErr)
			}
			if name != "" {
				clusters[name] = true
			}
		}
		if iterErr := clusterRows.Err(); iterErr != nil {
			_ = clusterRows.Close()
			return nil, fmt.Errorf("iterate clickhouse clusters: %w", iterErr)
		}
		_ = clusterRows.Close()
		chFacts.ClustersKnown = true
		chFacts.Clusters = clusters
	}

	// Load databases and their engines (Atomic, Ordinary, Replicated) from system.databases.
	dbRows, err := p.db.QueryContext(ctx, `SELECT name, engine FROM system.databases`)
	if err == nil {
		dbs := make(map[string]string)
		for dbRows.Next() {
			var name, engine string
			if scanErr := dbRows.Scan(&name, &engine); scanErr != nil {
				_ = dbRows.Close()
				return nil, fmt.Errorf("scan clickhouse database: %w", scanErr)
			}
			if name != "" {
				dbs[name] = engine
			}
		}
		if iterErr := dbRows.Err(); iterErr != nil {
			_ = dbRows.Close()
			return nil, fmt.Errorf("iterate clickhouse databases: %w", iterErr)
		}
		_ = dbRows.Close()
		chFacts.DatabasesKnown = true
		chFacts.Databases = dbs
	}

	return &spec.InstanceFacts{
		Version:    versionBanner,
		ClickHouse: chFacts,
	}, nil
}
