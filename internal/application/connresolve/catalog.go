// Package connresolve turns caller connection input into a ready-to-open configuration.
package connresolve

import (
	"errors"
	"strings"
)

// ErrCatalogConflict indicates MySQL/TiDB catalog hints disagree.
var ErrCatalogConflict = errors.New("MySQL/TiDB database, schema, and default schema must match when set; use one catalog value")

// BindMySQLTiDBCatalog canonicalizes single-catalog (MySQL/TiDB/ClickHouse)
// database, connection schema, and request default hints into one catalog and
// one qualifier. Multi-schema dialects (such as PostgreSQL) return database
// and requested schema unchanged.
func BindMySQLTiDBCatalog(dialect, database, connectionSchema, requestedSchema string) (string, string, error) {
	dialect = strings.ToLower(strings.TrimSpace(dialect))
	database = strings.TrimSpace(database)
	connectionSchema = strings.TrimSpace(connectionSchema)
	requestedSchema = strings.TrimSpace(requestedSchema)
	if dialect != "mysql" && dialect != "tidb" && dialect != "clickhouse" {
		return database, requestedSchema, nil
	}

	if database != "" && connectionSchema != "" && database != connectionSchema {
		return "", "", ErrCatalogConflict
	}
	catalog := database
	if catalog == "" {
		catalog = connectionSchema
	}
	if catalog != "" && requestedSchema != "" && catalog != requestedSchema {
		return "", "", ErrCatalogConflict
	}
	if requestedSchema != "" {
		return catalog, requestedSchema, nil
	}
	return catalog, catalog, nil
}
