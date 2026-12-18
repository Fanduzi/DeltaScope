// Package connresolve turns caller connection input into a ready-to-open configuration.
package connresolve

import "strings"

const (
	postgresqlDefaultPort = 5432
	clickhouseDefaultPort = 9000
)

// ApplyPostgreSQLDefaultPort returns 5432 when dialect is postgresql and the
// caller did not set a port. Other dialects keep the configured port.
func ApplyPostgreSQLDefaultPort(dialect string, port int, portExplicit bool) int {
	if portExplicit {
		return port
	}
	if strings.EqualFold(strings.TrimSpace(dialect), "postgresql") {
		return postgresqlDefaultPort
	}
	return port
}

// ApplyDialectDefaultPort applies dialect-specific omitted-port defaults
// (5432 for postgresql, 9000 for clickhouse). Explicit ports are preserved.
func ApplyDialectDefaultPort(dialect string, port int, portExplicit bool) int {
	if portExplicit {
		return port
	}
	switch strings.ToLower(strings.TrimSpace(dialect)) {
	case "postgresql":
		return postgresqlDefaultPort
	case "clickhouse":
		return clickhouseDefaultPort
	default:
		return port
	}
}
