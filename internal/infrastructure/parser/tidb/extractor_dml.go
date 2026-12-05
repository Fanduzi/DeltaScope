package tidbparser

import (
	"strings"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
	"github.com/pingcap/tidb/pkg/parser/ast"
	"github.com/pingcap/tidb/pkg/parser/opcode"
)

func extractInsert(stmt *ast.InsertStmt) *spec.DML {
	join := tableRefsJoin(stmt.Table)
	tables := extractMutationTables(join)
	if len(tables) == 0 && stmt.Table != nil && stmt.Table.TableRefs != nil {
		tables = extractMutationTables(stmt.Table.TableRefs)
	}
	return &spec.DML{Operation: spec.DMLOperationInsert, Tables: tables, MutationTargets: tables, InsertRows: len(stmt.Lists), IsReplace: stmt.IsReplace, IsInsertSelect: stmt.Select != nil, HasOnDuplicate: len(stmt.OnDuplicate) > 0, HasReturning: len(stmt.Returning) > 0, HasSubquery: nodeHasSubquery(stmt), HasJoin: joinExists(join), HasJoinOn: joinHasOn(join)}
}

func extractUpdate(stmt *ast.UpdateStmt) *spec.DML {
	join := tableRefsJoin(stmt.TableRefs)
	tables := extractUpdateMutationTables(stmt, join)
	hasSubquery := nodeHasSubquery(stmt)
	isSingleTable := len(tables) == 1 && !joinExists(join)
	shape, lookupColumns, matchedKeyName, matchedKeyKind := extractMutationPredicateShape(stmt.Where, join, isSingleTable)
	return &spec.DML{Operation: spec.DMLOperationUpdate, Tables: tables, MutationTargets: tables, HasWhere: stmt.Where != nil, HasLimit: stmt.Limit != nil, HasOrderBy: stmt.Order != nil, HasSubquery: hasSubquery, HasJoin: joinExists(join), HasJoinOn: joinHasOn(join), HasReturning: len(stmt.Returning) > 0, PredicateShape: shape, LookupColumns: lookupColumns, MatchedKeyName: matchedKeyName, MatchedKeyKind: matchedKeyKind, IsSingleTable: isSingleTable}
}

func extractDelete(stmt *ast.DeleteStmt) *spec.DML {
	join := tableRefsJoin(stmt.TableRefs)
	tables := extractDeleteMutationTables(stmt, join)
	hasSubquery := nodeHasSubquery(stmt)
	isSingleTable := len(tables) == 1 && !joinExists(join)
	shape, lookupColumns, matchedKeyName, matchedKeyKind := extractMutationPredicateShape(stmt.Where, join, isSingleTable)
	return &spec.DML{Operation: spec.DMLOperationDelete, Tables: tables, MutationTargets: tables, HasWhere: stmt.Where != nil, HasLimit: stmt.Limit != nil, HasOrderBy: stmt.Order != nil, HasSubquery: hasSubquery, HasJoin: joinExists(join), HasJoinOn: joinHasOn(join), HasReturning: len(stmt.Returning) > 0, PredicateShape: shape, LookupColumns: lookupColumns, MatchedKeyName: matchedKeyName, MatchedKeyKind: matchedKeyKind, IsSingleTable: isSingleTable}
}

func tableRefsJoin(tableRefs *ast.TableRefsClause) *ast.Join {
	if tableRefs == nil {
		return nil
	}
	return tableRefs.TableRefs
}

func extractMutationTables(join *ast.Join) []spec.Table {
	refs := extractMutationTableRefs(join)
	tables := make([]spec.Table, 0, len(refs))
	for _, ref := range refs {
		tables = append(tables, ref.table)
	}
	return tables
}

type mutationTableRef struct {
	table spec.Table
	alias string
}

func extractMutationTableRefs(join *ast.Join) []mutationTableRef {
	if join == nil {
		return nil
	}
	refs := make([]mutationTableRef, 0, 2)
	collectMutationTableRefs(join, &refs)
	return refs
}

func collectMutationTableRefs(node ast.ResultSetNode, refs *[]mutationTableRef) {
	switch typed := node.(type) {
	case nil:
		return
	case *ast.Join:
		collectMutationTableRefs(typed.Left, refs)
		collectMutationTableRefs(typed.Right, refs)
	case *ast.TableSource:
		if table, ok := typed.Source.(*ast.TableName); ok {
			appendMutationTableRef(refs, mutationTableRef{
				table: spec.Table{Schema: table.Schema.L, Name: table.Name.L},
				alias: typed.AsName.L,
			})
			return
		}
		collectMutationTableRefs(typed.Source, refs)
	case *ast.TableName:
		appendMutationTableRef(refs, mutationTableRef{table: spec.Table{Schema: typed.Schema.L, Name: typed.Name.L}})
	}
}

func appendMutationTableRef(refs *[]mutationTableRef, ref mutationTableRef) {
	if ref.table.Name == "" || containsTableRefs(*refs, ref.table.Schema, ref.table.Name) {
		return
	}
	*refs = append(*refs, ref)
}

func containsTableRefs(items []mutationTableRef, schema string, name string) bool {
	for _, item := range items {
		if strings.EqualFold(item.table.Schema, schema) && strings.EqualFold(item.table.Name, name) {
			return true
		}
	}
	return false
}

func extractUpdateMutationTables(stmt *ast.UpdateStmt, join *ast.Join) []spec.Table {
	refs := extractMutationTableRefs(join)
	if !joinExists(join) {
		return mutationTablesFromRefs(refs)
	}

	targetQualifiers := make([]string, 0, len(stmt.List))
	for _, assignment := range stmt.List {
		if assignment == nil || assignment.Column == nil || strings.TrimSpace(assignment.Column.Table.L) == "" {
			return nil
		}
		qualifier := assignment.Column.Table.L
		if assignment.Column.Schema.L != "" {
			qualifier = assignment.Column.Schema.L + "." + qualifier
		}
		if !containsStringFold(targetQualifiers, qualifier) {
			targetQualifiers = append(targetQualifiers, qualifier)
		}
	}
	if len(targetQualifiers) == 0 {
		return nil
	}

	tables := make([]spec.Table, 0, len(targetQualifiers))
	for _, ref := range refs {
		for _, qualifier := range targetQualifiers {
			if mutationTableRefMatches(ref, qualifier) {
				tables = append(tables, ref.table)
				break
			}
		}
	}
	if len(tables) != len(targetQualifiers) {
		return nil
	}
	return tables
}

func extractDeleteMutationTables(stmt *ast.DeleteStmt, join *ast.Join) []spec.Table {
	if stmt.Tables == nil || len(stmt.Tables.Tables) == 0 {
		return extractMutationTables(join)
	}
	tables := make([]spec.Table, 0, len(stmt.Tables.Tables))
	for _, table := range stmt.Tables.Tables {
		if table == nil || table.Name.L == "" || containsTable(tables, table.Schema.L, table.Name.L) {
			continue
		}
		tables = append(tables, spec.Table{Schema: table.Schema.L, Name: table.Name.L})
	}
	return tables
}

func mutationTablesFromRefs(refs []mutationTableRef) []spec.Table {
	tables := make([]spec.Table, 0, len(refs))
	for _, ref := range refs {
		tables = append(tables, ref.table)
	}
	return tables
}

func mutationTableRefMatches(ref mutationTableRef, qualifier string) bool {
	if strings.EqualFold(ref.alias, qualifier) || strings.EqualFold(ref.table.Name, qualifier) {
		return true
	}
	return ref.table.Schema != "" && strings.EqualFold(ref.table.Schema+"."+ref.table.Name, qualifier)
}

func containsStringFold(values []string, value string) bool {
	for _, item := range values {
		if strings.EqualFold(item, value) {
			return true
		}
	}
	return false
}

func containsTable(items []spec.Table, schema string, name string) bool {
	for _, item := range items {
		if strings.EqualFold(item.Schema, schema) && strings.EqualFold(item.Name, name) {
			return true
		}
	}
	return false
}

func joinHasOn(join *ast.Join) bool {
	if join == nil {
		return false
	}
	if join.On != nil {
		return true
	}
	if left, ok := join.Left.(*ast.Join); ok && joinHasOn(left) {
		return true
	}
	if right, ok := join.Right.(*ast.Join); ok && joinHasOn(right) {
		return true
	}
	return false
}

func joinExists(join *ast.Join) bool {
	if join == nil {
		return false
	}
	return join.Right != nil
}

func extractMutationPredicateShape(where ast.ExprNode, join *ast.Join, isSingleTable bool) (spec.PredicateShape, []string, string, spec.IndexKind) {
	switch {
	case joinExists(join):
		return spec.PredicateShapeJoin, nil, "", spec.IndexKindUnknown
	case where == nil:
		return spec.PredicateShapeMissingWhere, nil, "", spec.IndexKindUnknown
	case nodeHasSubquery(where):
		return spec.PredicateShapeSubquery, nil, "", spec.IndexKindUnknown
	case predicateIsIDLiteralEquality(where, isSingleTable):
		return spec.PredicateShapeUniqueEquality, []string{"id"}, "PRIMARY", spec.IndexKindPrimary
	default:
		return spec.PredicateShapeUnknown, nil, "", spec.IndexKindUnknown
	}
}

func predicateIsIDLiteralEquality(where ast.ExprNode, isSingleTable bool) bool {
	if !isSingleTable {
		return false
	}
	predicate, ok := unwrapParenthesesExpr(where).(*ast.BinaryOperationExpr)
	if !ok || predicate.Op != opcode.EQ {
		return false
	}
	left := unwrapParenthesesExpr(predicate.L)
	right := unwrapParenthesesExpr(predicate.R)
	return (exprIsIDColumnRef(left) && exprIsLiteralValue(right)) || (exprIsIDColumnRef(right) && exprIsLiteralValue(left))
}

func unwrapParenthesesExpr(expr ast.ExprNode) ast.ExprNode {
	current := expr
	for {
		grouped, ok := current.(*ast.ParenthesesExpr)
		if !ok || grouped == nil {
			return current
		}
		current = grouped.Expr
	}
}

func exprIsIDColumnRef(expr ast.ExprNode) bool {
	column, ok := unwrapParenthesesExpr(expr).(*ast.ColumnNameExpr)
	return ok && column != nil && column.Name != nil && strings.EqualFold(column.Name.Name.L, "id")
}

func exprIsLiteralValue(expr ast.ExprNode) bool {
	switch typed := unwrapParenthesesExpr(expr).(type) {
	case nil:
		return false
	case ast.ValueExpr:
		return true
	case *ast.UnaryOperationExpr:
		return exprIsLiteralValue(typed.V)
	default:
		return false
	}
}

func nodeHasSubquery(node ast.Node) bool {
	found := false
	if node == nil {
		return false
	}
	node.Accept(subqueryVisitor{found: &found})
	return found
}

type subqueryVisitor struct {
	found *bool
}

func (v subqueryVisitor) Enter(in ast.Node) (ast.Node, bool) {
	if _, ok := in.(*ast.SubqueryExpr); ok {
		*v.found = true
		return in, true
	}
	return in, false
}

func (v subqueryVisitor) Leave(in ast.Node) (ast.Node, bool) {
	return in, true
}
