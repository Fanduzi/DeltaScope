package clickhouseparser

import (
	"sort"
	"strings"

	chparser "github.com/AfterShip/clickhouse-sql-parser/parser"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

var externalTableFunctions = map[string]struct{}{
	"url":                     {},
	"s3":                      {},
	"s3cluster":               {},
	"remote":                  {},
	"remotesecure":            {},
	"file":                    {},
	"filecluster":             {},
	"hdfs":                    {},
	"hdfscluster":             {},
	"mysql":                   {},
	"postgresql":              {},
	"jdbc":                    {},
	"odbc":                    {},
	"mongodb":                 {},
	"executable":              {},
	"input":                   {},
	"azureblobstorage":        {},
	"azureblobstoragecluster": {},
	"gcs":                     {},
	"iceberg":                 {},
	"deltalake":               {},
	"hudi":                    {},
}

func extractDelete(stmt *spec.Statement, n *chparser.DeleteClause) {
	tbl := extractTableIdentifier(n.Table)
	var tables []spec.Table
	if tbl != nil {
		tables = []spec.Table{*tbl}
	}
	stmt.DML = &spec.DML{
		Operation:       spec.DMLOperationDelete,
		Tables:          tables,
		MutationTargets: tables,
		HasWhere:        n.WhereExpr != nil,
		IsSingleTable:   len(tables) == 1,
		ClickHouse: &spec.ClickHouseDML{
			OnCluster:       extractClusterName(n.OnCluster),
			WhereAlwaysTrue: isTautologicalWhereExpr(n.WhereExpr),
		},
	}
}

func extractInsert(stmt *spec.Statement, n *chparser.InsertStmt) {
	var tables []spec.Table
	var function string
	switch tblNode := n.Table.(type) {
	case *chparser.TableIdentifier:
		if tbl := extractTableIdentifier(tblNode); tbl != nil {
			tables = []spec.Table{*tbl}
		}
	case *chparser.TableFunctionExpr:
		function = tableFunctionName(tblNode)
	case *chparser.FunctionExpr:
		function = tblNode.Name.Name
	}

	chDML := &spec.ClickHouseDML{
		Sensitive:     isExternalTableFunction(function),
		HasColumnList: n.ColumnNames != nil && len(n.ColumnNames.ColumnNames) > 0,
	}
	if n.SelectExpr != nil {
		sel := inspectSelectQuery(n.SelectExpr)
		chDML.Sensitive = chDML.Sensitive || len(sel.ExternalTableFunctions) > 0
		chDML.SelectHasStar = sel.HasSelectStar
		chDML.SelectHasFinal = sel.HasFinal
	}

	stmt.DML = &spec.DML{
		Operation:       spec.DMLOperationInsert,
		Tables:          tables,
		MutationTargets: tables,
		InsertRows:      len(n.Values),
		IsInsertSelect:  n.SelectExpr != nil,
		IsSingleTable:   len(tables) == 1,
		ClickHouse:      chDML,
	}
}

func extractSelect(stmt *spec.Statement, n *chparser.SelectQuery) {
	sel := inspectSelectQuery(n)
	stmt.DML = &spec.DML{
		Operation:        spec.DMLOperationSelect,
		Tables:           sel.Tables,
		HasJoin:          sel.HasJoin,
		HasLimit:         sel.HasLimit,
		HasOrderBy:       sel.HasOrderBy,
		ClickHouseSelect: sel,
	}
}

func inspectSelectQuery(q *chparser.SelectQuery) *spec.ClickHouseSelect {
	out := &spec.ClickHouseSelect{}
	if q == nil {
		return out
	}

	extFnSet := make(map[string]struct{})
	tableSet := make(map[spec.Table]struct{})

	// Walk visits both sides of each CTE and all nested queries. Returning false would skip siblings.
	chparser.Walk(q, func(node chparser.Expr) bool {
		var fn string
		switch v := node.(type) {
		case *chparser.SelectQuery:
			out.HasPrewhere = out.HasPrewhere || v.Prewhere != nil
			out.HasLimit = out.HasLimit || v.Limit != nil
			out.HasOrderBy = out.HasOrderBy || v.OrderBy != nil
		case *chparser.SelectItem:
			out.HasSelectStar = out.HasSelectStar || selectItemIsStar(v.Expr)
		case *chparser.JoinTableExpr:
			out.HasFinal = out.HasFinal || v.HasFinal
		case *chparser.TableExpr:
			out.HasFinal = out.HasFinal || v.HasFinal
		case *chparser.JoinExpr:
			out.HasJoin = true
			for _, mod := range v.Modifiers {
				if strings.EqualFold(mod, "GLOBAL") {
					out.HasGlobalJoin = true
				}
			}
		case *chparser.GlobalInOperation:
			out.HasGlobalJoin = true
		case *chparser.TableIdentifier:
			if tbl := extractTableIdentifier(v); tbl != nil {
				if _, ok := tableSet[*tbl]; !ok {
					tableSet[*tbl] = struct{}{}
					out.Tables = append(out.Tables, *tbl)
				}
			}
		case *chparser.TableFunctionExpr:
			fn = tableFunctionName(v)
		case *chparser.FunctionExpr:
			fn = v.Name.Name
		}
		if fn != "" && isExternalTableFunction(fn) {
			extFnSet[strings.ToLower(fn)] = struct{}{}
		}
		return true
	})

	if len(extFnSet) > 0 {
		out.ExternalTableFunctions = make([]string, 0, len(extFnSet))
		for fn := range extFnSet {
			out.ExternalTableFunctions = append(out.ExternalTableFunctions, fn)
		}
		sort.Strings(out.ExternalTableFunctions)
	}
	return out
}

func selectItemIsStar(expr chparser.Expr) bool {
	if expr == nil {
		return false
	}
	switch v := expr.(type) {
	case *chparser.Ident:
		return v.Name == "*"
	case *chparser.NestedIdentifier:
		return (v.Ident != nil && v.Ident.Name == "*") || (v.DotIdent != nil && v.DotIdent.Name == "*")
	case *chparser.ColumnExpr:
		return selectItemIsStar(v.Expr)
	default:
		trimmed := strings.TrimSpace(chparser.Format(expr))
		return trimmed == "*" || strings.HasSuffix(trimmed, ".*")
	}
}

func tableFunctionName(tf *chparser.TableFunctionExpr) string {
	if tf == nil || tf.Name == nil {
		return ""
	}
	if id, ok := tf.Name.(*chparser.Ident); ok {
		return unquoteIdent(id.Name)
	}
	return trimSQLStringOrIdent(chparser.Format(tf.Name))
}

func isExternalTableFunction(name string) bool {
	_, ok := externalTableFunctions[strings.ToLower(strings.TrimSpace(name))]
	return ok
}

// isTautologicalWhereExpr detects obvious always-true ClickHouse mutation/delete
// predicates such as WHERE 1, WHERE true, WHERE 1 = 1, or WHERE 'a' = 'a'.
func isTautologicalWhereExpr(expr chparser.Expr) bool {
	switch v := unwrapPredicate(expr).(type) {
	case *chparser.WhereClause:
		return isTautologicalWhereExpr(v.Expr)
	case *chparser.BoolLiteral:
		return strings.EqualFold(v.Literal, "true")
	case *chparser.NumberLiteral:
		return v.Literal == "1"
	case *chparser.Ident:
		return strings.EqualFold(v.Name, "true")
	case *chparser.BinaryOperation:
		if v.Operation == chparser.TokenKindSingleEQ || v.Operation == chparser.TokenKindDoubleEQ {
			left, right := unwrapPredicate(v.LeftExpr), unwrapPredicate(v.RightExpr)
			return isConstantLiteralExpr(left) && isConstantLiteralExpr(right) && chparser.Format(left) == chparser.Format(right)
		}
	}
	return false
}

func unwrapPredicate(expr chparser.Expr) chparser.Expr {
	switch v := expr.(type) {
	case *chparser.ColumnExpr:
		return unwrapPredicate(v.Expr)
	case *chparser.ParamExprList:
		if v.Items != nil && len(v.Items.Items) == 1 {
			return unwrapPredicate(v.Items.Items[0])
		}
	}
	return expr
}

func isConstantLiteralExpr(expr chparser.Expr) bool {
	switch expr.(type) {
	case *chparser.NumberLiteral, *chparser.StringLiteral, *chparser.BoolLiteral:
		return true
	default:
		return false
	}
}
