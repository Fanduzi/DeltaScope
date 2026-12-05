//go:build postgresql

// Package postgresql extracts PostgreSQL DML into normalized statement facts.
package postgresql

import (
	"strings"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
	pg_query "github.com/pganalyze/pg_query_go/v6"
)

func extractInsert(stmt *pg_query.InsertStmt) *spec.DML {
	relation := stmt.GetRelation()
	tables := singleTableSlice(tableFromRangeVar(relation))
	return &spec.DML{
		Operation:                spec.DMLOperationInsert,
		Tables:                   tables,
		MutationTargets:          tables,
		IsInsertSelect:           isInsertSelect(stmt),
		HasOnDuplicate:           false,
		PGTargetCatalogQualified: relation.GetCatalogname() != "",
	}
}

func isInsertSelect(stmt *pg_query.InsertStmt) bool {
	if stmt == nil || stmt.GetSelectStmt() == nil {
		return false
	}
	selectStmt := stmt.GetSelectStmt().GetSelectStmt()
	if selectStmt == nil {
		return true
	}
	return len(selectStmt.GetValuesLists()) == 0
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
	targetQual := pgRelationEffectiveQualifier(relation)
	sourceQuals := make(map[string]struct{})
	for _, node := range clause {
		collectPGClauseQualifiers(node, sourceQuals)
	}
	var refs pgWhereQualifierSummary
	collectPGWhereQualifiers(where, targetQual, sourceQuals, &refs)
	if refs.targetQualified && refs.sourceQualified {
		return true
	}
	// When column references are unqualified, require either a pairing with a
	// qualified opposite side or at least two distinct unqualified columns
	// (e.g. WHERE id = src_id), rejecting single-column source-only predicates.
	if refs.targetQualified && refs.unqualifiedCount >= 1 {
		return true
	}
	if refs.sourceQualified && refs.unqualifiedCount >= 1 {
		return true
	}
	return refs.unqualifiedCount >= 2
}

func pgRelationEffectiveQualifier(relation *pg_query.RangeVar) string {
	if relation == nil {
		return ""
	}
	if alias := relation.GetAlias().GetAliasname(); alias != "" {
		return strings.ToLower(alias)
	}
	return strings.ToLower(relation.GetRelname())
}

func collectPGClauseQualifiers(node *pg_query.Node, out map[string]struct{}) {
	if node == nil {
		return
	}
	if rv := node.GetRangeVar(); rv != nil {
		if q := pgRelationEffectiveQualifier(rv); q != "" {
			out[q] = struct{}{}
		}
		return
	}
	if rs := node.GetRangeSubselect(); rs != nil {
		if alias := rs.GetAlias().GetAliasname(); alias != "" {
			out[strings.ToLower(alias)] = struct{}{}
		}
		return
	}
	if rf := node.GetRangeFunction(); rf != nil {
		if alias := rf.GetAlias().GetAliasname(); alias != "" {
			out[strings.ToLower(alias)] = struct{}{}
		}
		return
	}
	if je := node.GetJoinExpr(); je != nil {
		if alias := je.GetAlias().GetAliasname(); alias != "" {
			out[strings.ToLower(alias)] = struct{}{}
		}
		collectPGClauseQualifiers(je.GetLarg(), out)
		collectPGClauseQualifiers(je.GetRarg(), out)
	}
}

type pgWhereQualifierSummary struct {
	targetQualified  bool
	sourceQualified  bool
	unqualifiedCount int
	unqualifiedSeen  map[string]struct{}
}

func collectPGWhereQualifiers(node *pg_query.Node, targetQual string, sourceQuals map[string]struct{}, summary *pgWhereQualifierSummary) {
	if node == nil {
		return
	}
	if colRef := node.GetColumnRef(); colRef != nil {
		fields := colRef.GetFields()
		switch len(fields) {
		case 0:
			return
		case 1:
			col := strings.ToLower(stringNodeValue(fields[0]))
			if col == "" {
				return
			}
			if summary.unqualifiedSeen == nil {
				summary.unqualifiedSeen = make(map[string]struct{})
			}
			if _, ok := summary.unqualifiedSeen[col]; !ok {
				summary.unqualifiedSeen[col] = struct{}{}
				summary.unqualifiedCount++
			}
		default:
			qual := strings.ToLower(stringNodeValue(fields[len(fields)-2]))
			if qual == "" {
				return
			}
			if targetQual != "" && qual == targetQual {
				summary.targetQualified = true
			}
			if _, ok := sourceQuals[qual]; ok {
				summary.sourceQualified = true
			}
		}
		return
	}
	if expr := node.GetAExpr(); expr != nil {
		collectPGWhereQualifiers(expr.GetLexpr(), targetQual, sourceQuals, summary)
		collectPGWhereQualifiers(expr.GetRexpr(), targetQual, sourceQuals, summary)
		return
	}
	if boolExpr := node.GetBoolExpr(); boolExpr != nil {
		for _, arg := range boolExpr.GetArgs() {
			collectPGWhereQualifiers(arg, targetQual, sourceQuals, summary)
		}
		return
	}
	if fn := node.GetFuncCall(); fn != nil {
		for _, arg := range fn.GetArgs() {
			collectPGWhereQualifiers(arg, targetQual, sourceQuals, summary)
		}
		return
	}
	if cast := node.GetTypeCast(); cast != nil {
		collectPGWhereQualifiers(cast.GetArg(), targetQual, sourceQuals, summary)
		return
	}
	if nt := node.GetNullTest(); nt != nil {
		collectPGWhereQualifiers(nt.GetArg(), targetQual, sourceQuals, summary)
		return
	}
	if bt := node.GetBooleanTest(); bt != nil {
		collectPGWhereQualifiers(bt.GetArg(), targetQual, sourceQuals, summary)
		return
	}
	if c := node.GetCoalesceExpr(); c != nil {
		for _, arg := range c.GetArgs() {
			collectPGWhereQualifiers(arg, targetQual, sourceQuals, summary)
		}
		return
	}
	if list := node.GetList(); list != nil {
		for _, item := range list.GetItems() {
			collectPGWhereQualifiers(item, targetQual, sourceQuals, summary)
		}
		return
	}
	if row := node.GetRowExpr(); row != nil {
		for _, arg := range row.GetArgs() {
			collectPGWhereQualifiers(arg, targetQual, sourceQuals, summary)
		}
		return
	}
	if sl := node.GetSubLink(); sl != nil {
		collectPGWhereQualifiers(sl.GetTestexpr(), targetQual, sourceQuals, summary)
		return
	}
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
