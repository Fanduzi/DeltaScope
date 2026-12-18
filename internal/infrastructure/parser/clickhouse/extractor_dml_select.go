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
	if ti, ok := n.Table.(*chparser.TableIdentifier); ok {
		if tbl := extractTableIdentifier(ti); tbl != nil {
			tables = []spec.Table{*tbl}
		}
	} else if tf, ok := n.Table.(*chparser.TableFunctionExpr); ok {
		// INSERT INTO FUNCTION s3(...) / url(...) — may embed credentials.
		fnName := tableFunctionName(tf)
		if isExternalTableFunction(fnName) {
			stmt.DDL = &spec.DDL{
				ClickHouse: &spec.ClickHouseDDL{
					Sensitive:      true,
					RedactedAction: "INSERT INTO FUNCTION <redacted>",
				},
			}
		}
	}

	chDML := &spec.ClickHouseDML{
		HasColumnList: n.ColumnNames != nil && len(n.ColumnNames.ColumnNames) > 0,
	}
	if n.SelectExpr != nil {
		sel := inspectSelectQuery(n.SelectExpr)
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

	var walkSelect func(sq *chparser.SelectQuery)
	walkSelect = func(sq *chparser.SelectQuery) {
		if sq == nil {
			return
		}
		if sq.InnerQuery != nil {
			walkSelect(sq.InnerQuery)
		}
		if sq.With != nil {
			for _, cte := range sq.With.CTEs {
				if cte != nil {
					chparser.Walk(cte.Expr, func(node chparser.Expr) bool {
						if sub, ok := node.(*chparser.SelectQuery); ok {
							walkSelect(sub)
							return false
						}
						return true
					})
				}
			}
		}
		for _, item := range sq.SelectItems {
			if item == nil {
				continue
			}
			if selectItemIsStar(item.Expr) {
				out.HasSelectStar = true
			}
			chparser.Walk(item.Expr, func(node chparser.Expr) bool {
				if sub, ok := node.(*chparser.SelectQuery); ok {
					walkSelect(sub)
					return false
				}
				return true
			})
		}
		if sq.From != nil && sq.From.Expr != nil {
			chparser.Walk(sq.From.Expr, func(node chparser.Expr) bool {
				switch v := node.(type) {
				case *chparser.SelectQuery:
					walkSelect(v)
					return false
				case *chparser.JoinTableExpr:
					if v.HasFinal {
						out.HasFinal = true
					}
				case *chparser.TableExpr:
					if v.HasFinal {
						out.HasFinal = true
					}
				case *chparser.JoinExpr:
					out.HasJoin = true
					for _, mod := range v.Modifiers {
						if strings.EqualFold(mod, "GLOBAL") {
							out.HasGlobalJoin = true
						}
					}
				case *chparser.TableIdentifier:
					if tbl := extractTableIdentifier(v); tbl != nil {
						if _, ok := tableSet[*tbl]; !ok {
							tableSet[*tbl] = struct{}{}
							out.Tables = append(out.Tables, *tbl)
						}
					}
				case *chparser.TableFunctionExpr:
					fn := tableFunctionName(v)
					if isExternalTableFunction(fn) {
						extFnSet[strings.ToLower(fn)] = struct{}{}
					}
				}
				return true
			})
		}
		if sq.Prewhere != nil {
			out.HasPrewhere = true
		}
		if sq.Limit != nil {
			out.HasLimit = true
		}
		if sq.OrderBy != nil {
			out.HasOrderBy = true
		}
		// Walk WHERE/PREWHERE/HAVING for subqueries or GLOBAL IN.
		for _, clause := range []chparser.Expr{sq.Where, sq.Prewhere, sq.Having} {
			if clause == nil {
				continue
			}
			chparser.Walk(clause, func(node chparser.Expr) bool {
				switch v := node.(type) {
				case *chparser.SelectQuery:
					walkSelect(v)
					return false
				case *chparser.GlobalInOperation:
					out.HasGlobalJoin = true
				}
				return true
			})
		}
		walkSelect(sq.UnionAll)
		walkSelect(sq.UnionDistinct)
		walkSelect(sq.Except)
		walkSelect(sq.Intersect)
	}

	walkSelect(q)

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
	if expr == nil {
		return false
	}
	switch v := expr.(type) {
	case *chparser.ColumnExpr:
		return isTautologicalWhereExpr(v.Expr)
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
			left := strings.TrimSpace(chparser.Format(v.LeftExpr))
			right := strings.TrimSpace(chparser.Format(v.RightExpr))
			if left != "" && left == right && isConstantLiteralExpr(v.LeftExpr) && isConstantLiteralExpr(v.RightExpr) {
				return true
			}
		}
	}
	return false
}

func isConstantLiteralExpr(expr chparser.Expr) bool {
	switch v := expr.(type) {
	case *chparser.ColumnExpr:
		return isConstantLiteralExpr(v.Expr)
	case *chparser.NumberLiteral, *chparser.StringLiteral, *chparser.BoolLiteral:
		return true
	default:
		return false
	}
}
