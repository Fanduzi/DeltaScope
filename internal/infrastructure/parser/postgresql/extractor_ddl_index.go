//go:build postgresql

package postgresql

import (
	"strconv"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
	pg_query "github.com/pganalyze/pg_query_go/v6"
)

func extractIndexStmt(statement spec.Statement, stmt *pg_query.IndexStmt) spec.Statement {
	if stmt == nil {
		return unsupportedStatement(statement, "create_index", "postgresql create index statement payload is missing")
	}
	columns := indexColumnsFromIndexParams(stmt.GetIndexParams())
	kind := spec.IndexKindSecondary
	if stmt.GetUnique() {
		kind = spec.IndexKindUnique
	}

	accessMethod := stmt.GetAccessMethod()
	if accessMethod == "" {
		accessMethod = "btree"
	}

	exprCount := expressionIndexElemCount(stmt.GetIndexParams())
	includedColumns := indexElemNames(stmt.GetIndexIncludingParams())

	statement.DDL = &spec.DDL{
		Operation:               spec.DDLOperationCreateIndex,
		Table:                   tableFromRangeVar(stmt.GetRelation()),
		PGTableCatalogQualified: stmt.GetRelation().GetCatalogname() != "",
		Indexes: []spec.Index{
			{
				Name:               stmt.GetIdxname(),
				Kind:               kind,
				Columns:            columns,
				AccessMethod:       accessMethod,
				IncludedColumns:    includedColumns,
				PGNullsNotDistinct: stmt.GetNullsNotDistinct(),
				HasPredicate:       stmt.GetWhereClause() != nil,
				HasExpressionKeys:  exprCount > 0,
				ExpressionCount:    exprCount,
			},
		},
		Options: map[string]string{
			"concurrently": strconv.FormatBool(stmt.GetConcurrent()),
		},
	}
	if table := statement.DDL.Table; table != nil && !stmt.GetConcurrent() && len(stmt.GetIndexParams()) == 1 {
		if key := stmt.GetIndexParams()[0].GetIndexElem(); key != nil && key.GetName() != "" && key.GetExpr() == nil {
			hasParameters := len(key.GetOpclassopts()) != 0
			plain := pgPlainOpclassShape(stmt, key)
			if names := key.GetOpclass(); len(names) == 2 && (!hasParameters || plain) {
				target := &spec.PGIndexOpclassTarget{
					Table:  spec.PGDestructiveTableTarget{Table: *table, CatalogQualified: stmt.GetRelation().GetCatalogname() != ""},
					Column: key.GetName(), Method: accessMethod,
					Schema: stringNodeValue(names[0]), Name: stringNodeValue(names[1]),
					HasUnprovenClauses: !plain,
				}
				if hasParameters {
					target.HasParameters = true
					target.IndexName = stmt.GetIdxname()
					target.IfNotExists = stmt.GetIfNotExists()
				}
				statement.DDL.PGIndexOpclass = target
			}
		}
	}
	return statement
}

func pgPlainOpclassShape(stmt *pg_query.IndexStmt, key *pg_query.IndexElem) bool {
	return !stmt.GetUnique() && !stmt.GetNullsNotDistinct() && len(stmt.GetIndexIncludingParams()) == 0 &&
		stmt.GetWhereClause() == nil && len(stmt.GetOptions()) == 0 && stmt.GetTableSpace() == "" &&
		len(key.GetCollation()) == 0 && key.GetOrdering() == pg_query.SortByDir_SORTBY_DEFAULT &&
		key.GetNullsOrdering() == pg_query.SortByNulls_SORTBY_NULLS_DEFAULT
}

func extractRefreshMatViewStmt(statement spec.Statement, stmt *pg_query.RefreshMatViewStmt) spec.Statement {
	if stmt == nil || stmt.GetRelation() == nil {
		return unsupportedStatement(statement, "refresh_materialized_view", "postgresql refresh materialized view target is missing")
	}
	statement.DDL = &spec.DDL{
		Operation:       spec.DDLOperationRefreshMaterializedView,
		PGRefreshTarget: spec.PGRefreshTarget{Schema: stmt.GetRelation().GetSchemaname(), Name: stmt.GetRelation().GetRelname(), CatalogQualified: stmt.GetRelation().GetCatalogname() != ""},
		ObjectName:      rangeVarName(stmt.GetRelation()),
		ObjectType:      "materialized_view",
		Options: map[string]string{
			"concurrently": strconv.FormatBool(stmt.GetConcurrent()),
			"with_no_data": strconv.FormatBool(stmt.GetSkipData()),
		},
	}
	return statement
}

func expressionIndexElemCount(params []*pg_query.Node) int {
	count := 0
	for _, n := range params {
		elem := n.GetIndexElem()
		if elem == nil || elem.GetExpr() != nil {
			count++
		}
	}
	return count
}

func indexElemNames(nodes []*pg_query.Node) []string {
	var names []string
	for _, n := range nodes {
		elem := n.GetIndexElem()
		if elem != nil && elem.GetName() != "" {
			names = append(names, elem.GetName())
		}
	}
	return names
}

func indexColumnsFromIndexParams(params []*pg_query.Node) []string {
	return indexElemNames(params)
}
