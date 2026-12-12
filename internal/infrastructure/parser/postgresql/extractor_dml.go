//go:build postgresql

// Package postgresql extracts PostgreSQL DML into normalized statement facts.
package postgresql

import (
	"strings"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
	pg_query "github.com/pganalyze/pg_query_go/v6"
	"google.golang.org/protobuf/reflect/protopath"
	"google.golang.org/protobuf/reflect/protorange"
	"google.golang.org/protobuf/reflect/protoreflect"
)

func pgHasModifyingCTE(with *pg_query.WithClause) bool {
	if with == nil {
		return false
	}
	// Walk the entire WITH subtree so nested queries cannot hide writes.
	found := false
	_ = protorange.Range(with.ProtoReflect(), func(path protopath.Values) error {
		if msg, ok := path.Index(-1).Value.Interface().(protoreflect.Message); ok {
			switch msg.Interface().(type) {
			case *pg_query.InsertStmt, *pg_query.UpdateStmt, *pg_query.DeleteStmt, *pg_query.MergeStmt:
				found = true
				return protorange.Terminate
			}
		}
		return nil
	})
	return found
}

func extractInsert(stmt *pg_query.InsertStmt) *spec.DML {
	relation := stmt.GetRelation()
	tables := singleTableSlice(tableFromRangeVar(relation))
	rows := len(stmt.GetSelectStmt().GetSelectStmt().GetValuesLists())
	return &spec.DML{
		Operation:                spec.DMLOperationInsert,
		Tables:                   tables,
		MutationTargets:          tables,
		InsertRows:               rows,
		IsInsertSelect:           stmt.GetSelectStmt() != nil && rows == 0,
		HasOnDuplicate:           false,
		PGTargetCatalogQualified: relation.GetCatalogname() != "",
	}
}

func extractUpdate(stmt *pg_query.UpdateStmt) *spec.DML {
	fromClause := stmt.GetFromClause()
	hasJoin := len(fromClause) > 0
	hasJoinOn := hasJoin && pgMutationJoinSatisfied(stmt.GetRelation(), fromClause, stmt.GetWhereClause())
	return extractMutationDML(spec.DMLOperationUpdate, stmt.GetRelation(), stmt.GetWhereClause(), hasJoin, hasJoinOn)
}

func extractDelete(stmt *pg_query.DeleteStmt) *spec.DML {
	usingClause := stmt.GetUsingClause()
	hasJoin := len(usingClause) > 0
	hasJoinOn := hasJoin && pgMutationJoinSatisfied(stmt.GetRelation(), usingClause, stmt.GetWhereClause())
	return extractMutationDML(spec.DMLOperationDelete, stmt.GetRelation(), stmt.GetWhereClause(), hasJoin, hasJoinOn)
}

// pgMutationJoinSatisfied reports whether a PostgreSQL UPDATE ... FROM or
// DELETE ... USING statement both (1) carries an explicit condition (ON, USING,
// or NATURAL) on every explicit JoinExpr inside FROM/USING, and (2) links the
// mutation target to the FROM/USING sources in WHERE so a source-only filter
// (e.g. DELETE FROM accounts a USING flags f WHERE f.enabled) cannot admit an
// all-row Cartesian mutation.
func pgMutationJoinSatisfied(relation *pg_query.RangeVar, clause []*pg_query.Node, where *pg_query.Node) bool {
	if where == nil || !pgClauseJoinsHaveCondition(clause) {
		return false
	}
	// Each conditioned join tree is one source component. WHERE comparisons
	// add undirected edges; independent filters and OR arms cannot add one.
	components := make(map[string]int)
	collectPGRelationQualifiers(relation, components, 0)
	for i, node := range clause {
		collectPGClauseQualifiers(node, components, i+1)
	}
	edges := make([][]int, len(clause)+1)
	collectPGJoinEdges(where, components, edges, len(clause) == 1 && clause[0].GetJoinExpr() == nil)
	seen := map[int]bool{0: true}
	queue := []int{0}
	for len(queue) > 0 {
		for _, next := range edges[queue[0]] {
			if !seen[next] {
				seen[next] = true
				queue = append(queue, next)
			}
		}
		queue = queue[1:]
	}
	return len(seen) == len(edges)
}

func registerPGQualifier(out map[string]int, name string, component int) {
	if name == "" {
		return
	}
	if previous, ok := out[name]; ok && previous != component {
		component = -1 // Ambiguous across components, so it cannot prove a link.
	}
	out[name] = component
}

func collectPGRelationQualifiers(relation *pg_query.RangeVar, out map[string]int, component int) {
	if alias := relation.GetAlias().GetAliasname(); alias != "" {
		registerPGQualifier(out, alias, component)
		return
	}
	name := relation.GetRelname()
	registerPGQualifier(out, name, component)
	if schema := relation.GetSchemaname(); schema != "" {
		name = schema + "." + name
		registerPGQualifier(out, name, component)
		if catalog := relation.GetCatalogname(); catalog != "" {
			registerPGQualifier(out, catalog+"."+name, component)
		}
	}
}

func collectPGClauseQualifiers(node *pg_query.Node, out map[string]int, component int) {
	if node == nil {
		return
	}
	if rv := node.GetRangeVar(); rv != nil {
		collectPGRelationQualifiers(rv, out, component)
		return
	}
	if rs := node.GetRangeSubselect(); rs != nil {
		if alias := rs.GetAlias().GetAliasname(); alias != "" {
			registerPGQualifier(out, alias, component)
		}
		return
	}
	if rf := node.GetRangeFunction(); rf != nil {
		if alias := rf.GetAlias().GetAliasname(); alias != "" {
			registerPGQualifier(out, alias, component)
		}
		return
	}
	if je := node.GetJoinExpr(); je != nil {
		if alias := je.GetAlias().GetAliasname(); alias != "" {
			registerPGQualifier(out, alias, component)
			return
		}
		collectPGClauseQualifiers(je.GetLarg(), out, component)
		collectPGClauseQualifiers(je.GetRarg(), out, component)
	}
}

func collectPGJoinEdges(node *pg_query.Node, components map[string]int, edges [][]int, singleSource bool) {
	if b := node.GetBoolExpr(); b != nil && b.GetBoolop() == pg_query.BoolExprType_AND_EXPR {
		for _, arg := range b.GetArgs() {
			collectPGJoinEdges(arg, components, edges, singleSource)
		}
		return
	}
	expr := node.GetAExpr()
	if expr == nil || len(expr.GetName()) != 1 {
		return
	}
	switch expr.GetKind() {
	case pg_query.A_Expr_Kind_AEXPR_OP, pg_query.A_Expr_Kind_AEXPR_DISTINCT, pg_query.A_Expr_Kind_AEXPR_NOT_DISTINCT:
	default:
		return
	}
	switch stringNodeValue(expr.GetName()[0]) {
	case "=", "<>", "<", "<=", ">", ">=":
	default:
		return
	}
	lq, lc := pgJoinColumn(expr.GetLexpr())
	rq, rc := pgJoinColumn(expr.GetRexpr())
	if lc == "" || rc == "" {
		return
	}
	left, lok := components[lq]
	right, rok := components[rq]
	if left < 0 || right < 0 {
		return
	}
	if !lok || !rok {
		// Preserve the offline single-source heuristic, but only within
		// one comparison, never across filters or multiple sources.
		if !singleSource || (!lok && lq != "") || (!rok && rq != "") || (lq == "" && rq == "" && lc == rc) {
			return
		}
		left, right = 0, 1
	}
	edges[left] = append(edges[left], right)
	edges[right] = append(edges[right], left)
}

func pgJoinColumn(node *pg_query.Node) (qualifier, column string) {
	for node.GetTypeCast() != nil {
		node = node.GetTypeCast().GetArg()
	}
	fields := node.GetColumnRef().GetFields()
	if len(fields) == 0 || len(fields) > 4 {
		return "", ""
	}
	qualifier = strings.Join(stringValuesFromNodes(fields[:len(fields)-1]), ".")
	return qualifier, stringNodeValue(fields[len(fields)-1])
}

// pgClauseJoinsHaveCondition reports whether every explicit JoinExpr inside a
// PostgreSQL UPDATE ... FROM or DELETE ... USING clause carries a join
// condition (ON, USING, or NATURAL).
func pgClauseJoinsHaveCondition(nodes []*pg_query.Node) bool {
	for _, node := range nodes {
		if !pgNodeJoinsHaveCondition(node) {
			return false
		}
	}
	return true
}

func pgNodeJoinsHaveCondition(node *pg_query.Node) bool {
	if node == nil {
		return true
	}
	joinExpr := node.GetJoinExpr()
	if joinExpr == nil {
		return true
	}
	if joinExpr.GetQuals() == nil && len(joinExpr.GetUsingClause()) == 0 && !joinExpr.GetIsNatural() {
		return false
	}
	return pgNodeJoinsHaveCondition(joinExpr.GetLarg()) && pgNodeJoinsHaveCondition(joinExpr.GetRarg())
}

func extractMutationDML(operation spec.DMLOperation, relation *pg_query.RangeVar, where *pg_query.Node, hasJoin, hasJoinOn bool) *spec.DML {
	tables := singleTableSlice(tableFromRangeVar(relation))
	isSingleTable := len(tables) == 1 && !hasJoin
	shape, lookupColumns, matchedKeyName, matchedKeyKind := extractMutationPredicateShape(where, hasJoin, isSingleTable)
	return &spec.DML{
		Operation:                operation,
		Tables:                   tables,
		MutationTargets:          tables,
		HasWhere:                 where != nil,
		HasJoin:                  hasJoin,
		HasJoinOn:                hasJoinOn,
		PredicateShape:           shape,
		LookupColumns:            lookupColumns,
		MatchedKeyName:           matchedKeyName,
		MatchedKeyKind:           matchedKeyKind,
		IsSingleTable:            isSingleTable,
		PGTargetCatalogQualified: relation.GetCatalogname() != "",
	}
}

func extractMutationPredicateShape(where *pg_query.Node, hasJoin, isSingleTable bool) (spec.PredicateShape, []string, string, spec.IndexKind) {
	switch {
	case hasJoin:
		return spec.PredicateShapeJoin, nil, "", spec.IndexKindUnknown
	case where == nil:
		return spec.PredicateShapeMissingWhere, nil, "", spec.IndexKindUnknown
	case predicateIsIDLiteralEquality(where, isSingleTable):
		return spec.PredicateShapeUniqueEquality, []string{"id"}, "PRIMARY", spec.IndexKindPrimary
	default:
		return spec.PredicateShapeUnknown, nil, "", spec.IndexKindUnknown
	}
}

func predicateIsIDLiteralEquality(where *pg_query.Node, isSingleTable bool) bool {
	if where == nil || !isSingleTable {
		return false
	}
	predicate := where.GetAExpr()
	if predicate == nil || predicate.GetKind() != pg_query.A_Expr_Kind_AEXPR_OP || len(predicate.GetName()) != 1 || stringNodeValue(predicate.GetName()[0]) != "=" {
		return false
	}
	left := predicate.GetLexpr()
	right := predicate.GetRexpr()
	return (exprIsIDColumnRef(left) && exprIsLiteralValue(right)) || (exprIsIDColumnRef(right) && exprIsLiteralValue(left))
}

func exprIsIDColumnRef(node *pg_query.Node) bool {
	if node == nil || node.GetColumnRef() == nil {
		return false
	}
	return strings.EqualFold(columnRefName(node.GetColumnRef()), "id")
}

func exprIsLiteralValue(node *pg_query.Node) bool {
	if node == nil {
		return false
	}
	if node.GetAConst() != nil || node.GetParamRef() != nil {
		return true
	}

	operator := node.GetAExpr()
	if operator == nil || operator.GetKind() != pg_query.A_Expr_Kind_AEXPR_OP || operator.GetLexpr() != nil || len(operator.GetName()) != 1 {
		return false
	}
	operatorName := stringNodeValue(operator.GetName()[0])
	return (operatorName == "-" || operatorName == "+") && exprIsLiteralValue(operator.GetRexpr())
}
