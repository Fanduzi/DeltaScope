//go:build postgresql

package postgresqlmeta

import (
	"strings"

	pg_query "github.com/pganalyze/pg_query_go/v6"
)

func isPlainMutationExplain(query string) bool {
	if strings.ContainsRune(query, 0) {
		return false
	}
	parsed, err := pg_query.Parse(query)
	if err != nil || len(parsed.GetStmts()) != 1 {
		return false
	}
	explain := parsed.GetStmts()[0].GetStmt().GetExplainStmt()
	if explain == nil || len(explain.GetOptions()) != 0 {
		return false
	}
	mutation := explain.GetQuery()
	return mutation.GetUpdateStmt() != nil || mutation.GetDeleteStmt() != nil
}
