//go:build postgresql

// Package postgresql extracts query access facts from PostgreSQL AST.
package postgresql

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	pg_query "github.com/pganalyze/pg_query_go/v6"
	"google.golang.org/protobuf/reflect/protopath"
	"google.golang.org/protobuf/reflect/protorange"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// QueryAccessExtractor extracts query access facts from PostgreSQL AST.
type QueryAccessExtractor struct{}

// ExtractQueryAccess parses SQL and extracts query access facts.
func (e *QueryAccessExtractor) ExtractQueryAccess(ctx context.Context, sql string, dialect string, defaultSchema string) (*QueryAccessFacts, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("extract cancelled: %w", err)
	}

	result, err := pg_query.Parse(sql)
	if err != nil {
		return &QueryAccessFacts{ReadClassification: "indeterminate"}, nil
	}

	stmts := result.GetStmts()
	if len(stmts) == 0 {
		return &QueryAccessFacts{ReadClassification: "indeterminate"}, nil
	}

	facts := &QueryAccessFacts{}
	deps := dependencyCollector{facts: facts, seen: make(map[OperandColumnRef]int)}
	var collector effectCollector

	classifications := make([]string, 0, len(stmts))
	for _, rawStmt := range stmts {
		if rawStmt == nil || rawStmt.GetStmt() == nil {
			classifications = append(classifications, "indeterminate")
			continue
		}
		node := rawStmt.GetStmt()
		classifications = append(classifications, classifyStatement(node, facts))
		collectEffects(node, &collector, defaultSchema, nil)

		// Extract relations/columns/outputs from SELECT or EXPLAIN inner query.
		// Skip EXPLAIN ANALYZE (classified as not_read_only because it executes).
		sel := node.GetSelectStmt()
		if sel == nil {
			if explain := node.GetExplainStmt(); explain != nil && !explainHasAnalyze(explain) {
				if inner := explain.GetQuery(); inner != nil {
					sel = inner.GetSelectStmt()
				}
			}
		}
		if sel != nil {
			deps.publish(deps.collectSelect(sel, nil, nil, "projection"))
		}
	}

	facts.ReadClassification = foldClassifications(classifications)
	facts.Relations = deduplicateRelations(facts.Relations)
	facts.ReasonCodes = collector.reasonCodes()
	facts.EffectCandidates = collector.candidates
	if len(stmts) == 1 {
		facts.ExactCountIntegerOneStatement = exactCountIntegerOneStatement(stmts[0].GetStmt())
	}

	return facts, nil
}

// effectReasonFlags tracks which unproven effect kinds appear in the statement tree.
// Codes are presence-only; they never capture operator/function/cast spellings.
type effectReasonFlags struct {
	operator             bool
	function             bool
	cast                 bool
	unsupportedTraversal bool
}

func (f effectReasonFlags) toReasonCodes() []string {
	var codes []string
	// Deterministic emission order (application will re-sort alphabetically).
	if f.unsupportedTraversal {
		codes = append(codes, "unsupported_traversal")
	}
	if f.cast {
		codes = append(codes, "unproven_cast_effect")
	}
	if f.function {
		codes = append(codes, "unproven_function_effect")
	}
	if f.operator {
		codes = append(codes, "unproven_operator_effect")
	}
	return codes
}

// collectEffects is the single auditable effect traversal for raw parse trees.
// It records:
//   - bounded public reason presence flags (unproven_*), and
//   - internal EffectCandidate facts for future identity resolution.
//
// Prefer extending this walker over adding ad-hoc field checks elsewhere.
// Structural BoolExpr (AND/OR/NOT) is not a catalog candidate; only children are walked.
func collectEffects(node *pg_query.Node, c *effectCollector, defaultSchema string, cteNames map[string]bool) {
	if node == nil || c == nil {
		return
	}
	switch n := node.GetNode().(type) {
	case *pg_query.Node_SelectStmt:
		collectSelectEffects(n.SelectStmt, c, defaultSchema, cteNames)
	case *pg_query.Node_ExplainStmt:
		if n.ExplainStmt.GetQuery() != nil {
			collectEffects(n.ExplainStmt.GetQuery(), c, defaultSchema, cteNames)
		}
	default:
		collectNodeEffects(node, c, nil, defaultSchema, cteNames)
	}
}

// collectSelectEffects visits every expression-bearing field of a SelectStmt
// (set ops, CTEs, DISTINCT ON, target, FROM, WHERE, GROUP/HAVING, WINDOW,
// VALUES, ORDER BY, LIMIT/OFFSET).
func collectSelectEffects(sel *pg_query.SelectStmt, c *effectCollector, defaultSchema string, parentCTENames map[string]bool) {
	if sel == nil || c == nil {
		return
	}
	scope := buildSelectScope(sel, parentCTENames)
	if sel.GetLarg() != nil {
		collectSelectEffects(sel.GetLarg(), c, defaultSchema, scope.cteNames)
	}
	if sel.GetRarg() != nil {
		collectSelectEffects(sel.GetRarg(), c, defaultSchema, scope.cteNames)
	}
	if with := sel.GetWithClause(); with != nil {
		// Accumulate CTE names as we iterate so sibling CTEs see each other.
		// For recursive CTEs, the name must be in scope before the body.
		accumulatedCTENames := make(map[string]bool)
		for name := range parentCTENames {
			accumulatedCTENames[name] = true
		}
		for _, cteNode := range with.GetCtes() {
			if cteNode == nil {
				continue
			}
			cte := cteNode.GetCommonTableExpr()
			if cte == nil || cte.GetCtequery() == nil {
				continue
			}
			cteName := cte.GetCtename()
			accumulatedCTENames[cteName] = true
			collectEffects(cte.GetCtequery(), c, defaultSchema, accumulatedCTENames)
		}
	}
	for _, distinct := range sel.GetDistinctClause() {
		collectNodeEffects(distinct, c, scope, defaultSchema, scope.cteNames)
	}
	for _, target := range sel.GetTargetList() {
		collectNodeEffects(target, c, scope, defaultSchema, scope.cteNames)
	}
	for _, from := range sel.GetFromClause() {
		collectNodeEffects(from, c, scope, defaultSchema, scope.cteNames)
	}
	if sel.GetWhereClause() != nil {
		collectNodeEffects(sel.GetWhereClause(), c, scope, defaultSchema, scope.cteNames)
	}
	for _, group := range sel.GetGroupClause() {
		collectNodeEffects(group, c, scope, defaultSchema, scope.cteNames)
	}
	if sel.GetHavingClause() != nil {
		collectNodeEffects(sel.GetHavingClause(), c, scope, defaultSchema, scope.cteNames)
	}
	for _, window := range sel.GetWindowClause() {
		collectNodeEffects(window, c, scope, defaultSchema, scope.cteNames)
	}
	for _, values := range sel.GetValuesLists() {
		collectNodeEffects(values, c, scope, defaultSchema, scope.cteNames)
	}
	for _, sort := range sel.GetSortClause() {
		collectNodeEffects(sort, c, scope, defaultSchema, scope.cteNames)
	}
	if sel.GetLimitOffset() != nil {
		collectNodeEffects(sel.GetLimitOffset(), c, scope, defaultSchema, scope.cteNames)
	}
	if sel.GetLimitCount() != nil {
		collectNodeEffects(sel.GetLimitCount(), c, scope, defaultSchema, scope.cteNames)
	}
}

func selectHasUnprovenEffect(sel *pg_query.SelectStmt) bool {
	var c effectCollector
	collectSelectEffects(sel, &c, "", nil)
	return c.hasUnprovenEffect()
}

func collectWindowDefEffects(win *pg_query.WindowDef, c *effectCollector, scope *selectScope, defaultSchema string, cteNames map[string]bool) {
	if win == nil || c == nil {
		return
	}
	for _, part := range win.GetPartitionClause() {
		collectNodeEffects(part, c, scope, defaultSchema, cteNames)
	}
	for _, order := range win.GetOrderClause() {
		collectNodeEffects(order, c, scope, defaultSchema, cteNames)
	}
	if win.GetStartOffset() != nil {
		collectNodeEffects(win.GetStartOffset(), c, scope, defaultSchema, cteNames)
	}
	if win.GetEndOffset() != nil {
		collectNodeEffects(win.GetEndOffset(), c, scope, defaultSchema, cteNames)
	}
}

func collectNodeEffects(node *pg_query.Node, c *effectCollector, scope *selectScope, defaultSchema string, cteNames map[string]bool) {
	if node == nil || c == nil {
		return
	}
	// No early-exit on flags: candidates must be complete for every effect node.
	switch n := node.GetNode().(type) {
	case *pg_query.Node_AExpr:
		recordOperatorCandidate(c, n.AExpr, scope)
		if n.AExpr.GetLexpr() != nil {
			collectNodeEffects(n.AExpr.GetLexpr(), c, scope, defaultSchema, cteNames)
		}
		if n.AExpr.GetRexpr() != nil {
			collectNodeEffects(n.AExpr.GetRexpr(), c, scope, defaultSchema, cteNames)
		}
	case *pg_query.Node_TypeCast:
		recordCastCandidate(c, n.TypeCast)
		if n.TypeCast.GetArg() != nil {
			collectNodeEffects(n.TypeCast.GetArg(), c, scope, defaultSchema, cteNames)
		}
	case *pg_query.Node_FuncCall:
		recordFunctionCandidate(c, n.FuncCall, scope)
		for _, arg := range n.FuncCall.GetArgs() {
			collectNodeEffects(arg, c, scope, defaultSchema, cteNames)
		}
		for _, order := range n.FuncCall.GetAggOrder() {
			collectNodeEffects(order, c, scope, defaultSchema, cteNames)
		}
		if n.FuncCall.GetAggFilter() != nil {
			collectNodeEffects(n.FuncCall.GetAggFilter(), c, scope, defaultSchema, cteNames)
		}
		if n.FuncCall.GetOver() != nil {
			collectWindowDefEffects(n.FuncCall.GetOver(), c, scope, defaultSchema, cteNames)
		}
	case *pg_query.Node_RangeFunction:
		for _, fn := range n.RangeFunction.GetFunctions() {
			collectNodeEffects(fn, c, scope, defaultSchema, cteNames)
		}
		if !c.flags.function {
			recordSyntheticFunctionCandidate(c, nil, 0, nil)
		}
	case *pg_query.Node_RangeTableFunc:
		recordSyntheticFunctionCandidate(c, nil, 0, nil)
		collectNodeEffects(n.RangeTableFunc.GetDocexpr(), c, scope, defaultSchema, cteNames)
		collectNodeEffects(n.RangeTableFunc.GetRowexpr(), c, scope, defaultSchema, cteNames)
		for _, ns := range n.RangeTableFunc.GetNamespaces() {
			collectNodeEffects(ns, c, scope, defaultSchema, cteNames)
		}
		for _, col := range n.RangeTableFunc.GetColumns() {
			collectNodeEffects(col, c, scope, defaultSchema, cteNames)
		}
	case *pg_query.Node_RangeTableSample:
		c.flags.unsupportedTraversal = true
		return
	case *pg_query.Node_ResTarget:
		if n.ResTarget.GetVal() != nil {
			collectNodeEffects(n.ResTarget.GetVal(), c, scope, defaultSchema, cteNames)
		}
	case *pg_query.Node_SelectStmt:
		collectSelectEffects(n.SelectStmt, c, defaultSchema, cteNames)
	case *pg_query.Node_SubLink:
		if n.SubLink.GetSubselect() != nil {
			collectNodeEffects(n.SubLink.GetSubselect(), c, scope, defaultSchema, cteNames)
		}
		if n.SubLink.GetTestexpr() != nil {
			collectNodeEffects(n.SubLink.GetTestexpr(), c, scope, defaultSchema, cteNames)
		}
	case *pg_query.Node_BoolExpr:
		for _, arg := range n.BoolExpr.GetArgs() {
			collectNodeEffects(arg, c, scope, defaultSchema, cteNames)
		}
	case *pg_query.Node_NullTest:
		if n.NullTest.GetArg() != nil {
			collectNodeEffects(n.NullTest.GetArg(), c, scope, defaultSchema, cteNames)
		}
	case *pg_query.Node_BooleanTest:
		if n.BooleanTest.GetArg() != nil {
			collectNodeEffects(n.BooleanTest.GetArg(), c, scope, defaultSchema, cteNames)
		}
	case *pg_query.Node_CoalesceExpr:
		args := n.CoalesceExpr.GetArgs()
		allColumns := len(args) >= 2
		var kinds []OperandKindHint
		var colRefs []OperandColumnRef
		for _, arg := range args {
			kind := operandKindHint(arg)
			kinds = append(kinds, kind)
			if kind != OperandKindColumn {
				allColumns = false
			}
			if ref, ok := operandColumnRef(arg, scope); ok {
				colRefs = append(colRefs, ref)
			}
		}
		if allColumns && len(colRefs) == len(args) {
			recordCoalesceSyntheticCandidate(c, len(args), kinds, colRefs)
		}
		for _, arg := range args {
			collectNodeEffects(arg, c, scope, defaultSchema, cteNames)
		}
	case *pg_query.Node_CaseExpr:
		caseExpr := n.CaseExpr
		if caseExpr.GetArg() != nil {
			collectNodeEffects(caseExpr.GetArg(), c, scope, defaultSchema, cteNames)
		}
		if caseExpr.GetDefresult() != nil {
			collectNodeEffects(caseExpr.GetDefresult(), c, scope, defaultSchema, cteNames)
		}
		for _, arg := range caseExpr.GetArgs() {
			if caseWhen := arg.GetCaseWhen(); caseWhen != nil {
				collectNodeEffects(caseWhen.GetExpr(), c, scope, defaultSchema, cteNames)
				collectNodeEffects(caseWhen.GetResult(), c, scope, defaultSchema, cteNames)
			}
		}
	case *pg_query.Node_ArrayExpr:
		for _, elem := range n.ArrayExpr.GetElements() {
			collectNodeEffects(elem, c, scope, defaultSchema, cteNames)
		}
	case *pg_query.Node_AArrayExpr:
		for _, elem := range n.AArrayExpr.GetElements() {
			collectNodeEffects(elem, c, scope, defaultSchema, cteNames)
		}
	case *pg_query.Node_RowExpr:
		for _, arg := range n.RowExpr.GetArgs() {
			collectNodeEffects(arg, c, scope, defaultSchema, cteNames)
		}
	case *pg_query.Node_MinMaxExpr:
		for _, arg := range n.MinMaxExpr.GetArgs() {
			collectNodeEffects(arg, c, scope, defaultSchema, cteNames)
		}
	case *pg_query.Node_AIndirection:
		if n.AIndirection.GetArg() != nil {
			collectNodeEffects(n.AIndirection.GetArg(), c, scope, defaultSchema, cteNames)
		}
		for _, ind := range n.AIndirection.GetIndirection() {
			collectNodeEffects(ind, c, scope, defaultSchema, cteNames)
		}
	case *pg_query.Node_CollateClause:
		if n.CollateClause.GetArg() != nil {
			collectNodeEffects(n.CollateClause.GetArg(), c, scope, defaultSchema, cteNames)
		}
	case *pg_query.Node_GroupingFunc:
		args := n.GroupingFunc.GetArgs()
		kinds := make([]OperandKindHint, 0, len(args))
		for _, arg := range args {
			kinds = append(kinds, operandKindHint(arg))
		}
		recordSyntheticFunctionCandidate(c, []string{"grouping"}, len(args), kinds)
		for _, arg := range args {
			collectNodeEffects(arg, c, scope, defaultSchema, cteNames)
		}
	case *pg_query.Node_XmlExpr:
		args := n.XmlExpr.GetArgs()
		named := n.XmlExpr.GetNamedArgs()
		kinds := make([]OperandKindHint, 0, len(args)+len(named))
		for _, arg := range args {
			kinds = append(kinds, operandKindHint(arg))
		}
		for _, arg := range named {
			kinds = append(kinds, operandKindHint(arg))
		}
		recordSyntheticFunctionCandidate(c, nil, len(args)+len(named), kinds)
		for _, arg := range args {
			collectNodeEffects(arg, c, scope, defaultSchema, cteNames)
		}
		for _, arg := range named {
			collectNodeEffects(arg, c, scope, defaultSchema, cteNames)
		}
	case *pg_query.Node_JoinExpr:
		join := n.JoinExpr
		if len(join.GetUsingClause()) > 0 {
			c.flags.unsupportedTraversal = true
		}
		collectNodeEffects(join.GetLarg(), c, scope, defaultSchema, cteNames)
		collectNodeEffects(join.GetRarg(), c, scope, defaultSchema, cteNames)
		if join.GetQuals() != nil {
			collectNodeEffects(join.GetQuals(), c, scope, defaultSchema, cteNames)
		}
	case *pg_query.Node_RangeSubselect:
		if n.RangeSubselect.GetSubquery() != nil {
			collectNodeEffects(n.RangeSubselect.GetSubquery(), c, scope, defaultSchema, cteNames)
		}
	case *pg_query.Node_SortBy:
		if n.SortBy.GetNode() != nil {
			collectNodeEffects(n.SortBy.GetNode(), c, scope, defaultSchema, cteNames)
		}
	case *pg_query.Node_WindowDef:
		collectWindowDefEffects(n.WindowDef, c, scope, defaultSchema, cteNames)
	case *pg_query.Node_List:
		for _, item := range n.List.GetItems() {
			collectNodeEffects(item, c, scope, defaultSchema, cteNames)
		}
	case *pg_query.Node_SqlvalueFunction:
		// SQLValueFunction (current_user, session_user, current_database, etc.)
		// reads session/context state — not a pure function of AST operands.
		// Must be treated as an unproven effect for Query Access admission.
		recordSQLValueFunctionCandidate(c, n.SqlvalueFunction)
	case *pg_query.Node_ColumnRef, *pg_query.Node_AConst, *pg_query.Node_RangeVar,
		*pg_query.Node_ParamRef, *pg_query.Node_AStar,
		*pg_query.Node_String_, *pg_query.Node_Integer, *pg_query.Node_Float,
		*pg_query.Node_Boolean, *pg_query.Node_BitString:
		return
	case *pg_query.Node_InsertStmt, *pg_query.Node_UpdateStmt, *pg_query.Node_DeleteStmt,
		*pg_query.Node_CreateStmt, *pg_query.Node_AlterTableStmt, *pg_query.Node_DropStmt,
		*pg_query.Node_IndexStmt, *pg_query.Node_TruncateStmt, *pg_query.Node_ViewStmt:
		// Statement-level nodes that cannot appear in expression contexts.
		// They are classified separately by classifyStatement.
		return
	default:
		// Fail-closed: any node type not explicitly handled above may contain
		// expression subnodes with operators/functions/casts. Emitting
		// unsupported_traversal prevents promotion to admissible. Do NOT
		// recurse — we don't know the node's structure.
		c.flags.unsupportedTraversal = true
	}
}

func foldClassifications(classifications []string) string {
	hasIndeterminate := false
	for _, c := range classifications {
		switch c {
		case "not_read_only":
			return "not_read_only"
		case "indeterminate":
			hasIndeterminate = true
		}
	}
	if hasIndeterminate {
		return "indeterminate"
	}
	return "read_only"
}

func classifyStatement(node *pg_query.Node, facts *QueryAccessFacts) string {
	if node == nil {
		return "indeterminate"
	}
	switch n := node.GetNode().(type) {
	case *pg_query.Node_SelectStmt:
		sel := n.SelectStmt
		writes, wildcard := collectSelectBarriers(sel, facts)
		if writes {
			return "not_read_only"
		}
		if wildcard {
			return "indeterminate"
		}
		// Single effect traversal: operator / function / cast anywhere in the SELECT
		// (including LIMIT/OFFSET, VALUES, window, aggregate FILTER, DISTINCT ON).
		if selectHasUnprovenEffect(sel) {
			return "indeterminate"
		}
		return "read_only"
	case *pg_query.Node_ExplainStmt:
		if explainHasAnalyze(n.ExplainStmt) {
			return "not_read_only"
		}
		inner := n.ExplainStmt.GetQuery()
		if inner.GetSelectStmt() != nil {
			return classifyStatement(inner, facts)
		}
		return "indeterminate"
	case *pg_query.Node_InsertStmt, *pg_query.Node_UpdateStmt, *pg_query.Node_DeleteStmt,
		*pg_query.Node_CreateStmt, *pg_query.Node_AlterTableStmt, *pg_query.Node_DropStmt,
		*pg_query.Node_IndexStmt, *pg_query.Node_TruncateStmt, *pg_query.Node_ViewStmt:
		return "not_read_only"
	default:
		return "indeterminate"
	}
}

func explainHasAnalyze(explain *pg_query.ExplainStmt) bool {
	if explain == nil {
		return false
	}
	for _, opt := range explain.GetOptions() {
		if defElem := opt.GetDefElem(); defElem != nil && defElem.GetDefname() == "analyze" {
			return true
		}
	}
	return false
}

// Walk structural barriers independently of which expression shapes have effect proofs.
func collectSelectBarriers(root *pg_query.SelectStmt, facts *QueryAccessFacts) (writes, wildcard bool) {
	_ = protorange.Range(root.ProtoReflect(), func(path protopath.Values) error {
		msg, ok := path.Index(-1).Value.Interface().(protoreflect.Message)
		if !ok {
			return nil
		}
		switch node := msg.Interface().(type) {
		case *pg_query.SelectStmt:
			writes = writes || len(node.GetLockingClause()) > 0 || node.GetIntoClause() != nil
		case *pg_query.InsertStmt, *pg_query.UpdateStmt, *pg_query.DeleteStmt, *pg_query.MergeStmt:
			writes = true // Data-modifying CTE.
		case *pg_query.A_Star:
			wildcard = true
			key := "*"
			if binding := enclosingStarBinding(path); binding != nil && binding.Resolved && binding.Schema != "" {
				key = formatSourceKey(binding.Schema, binding.Table, "*")
				facts.ColumnReferences = append(facts.ColumnReferences, ColumnRefFacts{Schema: binding.Schema, Table: binding.Table, Column: "*", Usages: []string{"projection"}})
			}
			facts.Unresolved = append(facts.Unresolved, UnresolvedFacts{Reference: key, Reason: "unresolved_wildcard"})
		}
		return nil
	})
	return writes, wildcard
}

// Only a column star bound in its own SELECT can be expanded from table metadata.
func enclosingStarBinding(path protopath.Values) *ColumnRefResult {
	var ref *pg_query.ColumnRef
	for i := path.Len() - 2; i >= 0; i-- {
		msg, ok := path.Index(i).Value.Interface().(protoreflect.Message)
		if !ok {
			continue
		}
		switch n := msg.Interface().(type) {
		case *pg_query.ColumnRef:
			ref = n
		case *pg_query.SelectStmt:
			if ref == nil {
				return nil
			}
			if len(ref.GetFields()) == 1 && (len(n.GetFromClause()) != 1 || n.GetFromClause()[0].GetRangeVar() == nil) {
				return nil // A join, function or subquery can add fields beyond one physical table.
			}
			return resolveColumnRef(ref, buildSelectScope(n, nil))
		}
	}
	return nil
}

// relationFromRangeVar extracts relation information from a RangeVar.
// For unqualified relations, Schema is left empty so the resolver can use
// the session's search_path instead of defaultSchema. Qualified relations
// keep their explicit schemaname.
func relationFromRangeVar(r *pg_query.RangeVar, _ string) RelationFacts {
	return RelationFacts{
		Schema: r.GetSchemaname(),
		Name:   r.GetRelname(),
		Alias:  r.GetAlias().GetAliasname(),
		Kind:   "table",
	}
}

// ColumnRefResult holds the resolved components of a column reference.
type ColumnRefResult struct {
	Table    string
	Column   string
	QualRef  string
	Schema   string
	Kind     string // "base_table", "cte", "derived"
	Resolved bool
	binding  *scopeBinding
}

type scopeBinding struct {
	Schema   string
	Table    string
	Alias    string
	Kind     string
	colnames []*pg_query.Node
	derived  *pg_query.RangeSubselect
	outputs  []selectOutput
}

type selectScope struct {
	parent   *selectScope
	bindings []scopeBinding
	cteNames map[string]bool
	ctes     map[string][]selectOutput
}

func buildSelectScope(sel *pg_query.SelectStmt, parentCTENames map[string]bool) *selectScope {
	scope := &selectScope{cteNames: make(map[string]bool)}
	maps.Copy(scope.cteNames, parentCTENames)
	for _, node := range sel.GetWithClause().GetCtes() {
		scope.cteNames[node.GetCommonTableExpr().GetCtename()] = true
	}
	for _, from := range sel.GetFromClause() {
		scope.addRange(from)
	}
	return scope
}

func (scope *selectScope) addRange(node *pg_query.Node) {
	switch n := node.GetNode().(type) {
	case *pg_query.Node_RangeVar:
		rv := n.RangeVar
		b := scopeBinding{Schema: rv.GetSchemaname(), Table: rv.GetRelname(), Alias: rv.GetAlias().GetAliasname(), colnames: rv.GetAlias().GetColnames(), Kind: "base_table"}
		if b.Schema == "" && scope.cteNames[b.Table] {
			b.Kind = "cte"
		}
		scope.bindings = append(scope.bindings, b)
	case *pg_query.Node_JoinExpr:
		scope.addRange(n.JoinExpr.GetLarg())
		scope.addRange(n.JoinExpr.GetRarg())
	case *pg_query.Node_RangeSubselect:
		alias := n.RangeSubselect.GetAlias()
		scope.bindings = append(scope.bindings, scopeBinding{Alias: alias.GetAliasname(), colnames: alias.GetColnames(), Kind: "derived", derived: n.RangeSubselect})
	case *pg_query.Node_RangeTableSample:
		scope.addRange(n.RangeTableSample.GetRelation())
	}
}

// The nearest matching range wins. An alias hides its original table name.
func (scope *selectScope) lookup(schema, qualifier string) *scopeBinding {
	for s := scope; s != nil; s = s.parent {
		var match *scopeBinding
		for i := range s.bindings {
			b := &s.bindings[i]
			if qualifier != "" {
				if b.Alias != "" {
					if schema != "" || b.Alias != qualifier {
						continue
					}
				} else if b.Table != qualifier || (schema != "" && schema != b.Schema) {
					continue
				}
			}
			if match != nil {
				return nil
			}
			match = b
		}
		if match != nil {
			return match
		}
	}
	return nil
}

func resolveColumnRef(ref *pg_query.ColumnRef, scope *selectScope) *ColumnRefResult {
	fields := ref.GetFields()
	if len(fields) == 0 || len(fields) > 3 {
		return nil
	}
	last := fields[len(fields)-1]
	result := &ColumnRefResult{Column: stringNodeValue(last)}
	if last.GetAStar() != nil {
		result.Column = "*"
	}
	var schema, qualifier string
	if len(fields) >= 2 {
		qualifier = stringNodeValue(fields[len(fields)-2])
		result.QualRef = qualifier
	}
	if len(fields) == 3 {
		schema = stringNodeValue(fields[0])
		result.QualRef = schema + "." + qualifier
	}
	if b := scope.lookup(schema, qualifier); b != nil {
		result.binding = b
		result.Schema, result.Table, result.Kind = b.Schema, b.Table, b.Kind
		result.Resolved = b.Kind == "base_table" && len(b.colnames) == 0
	}
	return result
}

// Keep identity structured until publication. Dots can be part of any identifier.
type selectOutput struct {
	name       string
	sources    []OperandColumnRef
	incomplete bool
	wildcard   bool
}

type dependencyCollector struct {
	facts *QueryAccessFacts
	seen  map[OperandColumnRef]int
}

func (c *dependencyCollector) publish(outputs []selectOutput) {
	for _, out := range outputs {
		if out.incomplete {
			c.facts.IncompleteOutputLineage = true
			continue
		}
		if len(outputs) == 1 && len(out.sources) == 0 && out.name == "" {
			continue // An unnamed literal has no permission-bearing inputs.
		}
		fact := OutputFacts{Name: out.name}
		for _, src := range out.sources {
			if src.Table == "" && !out.wildcard {
				c.facts.IncompleteOutputLineage = true
			}
			fact.Sources = append(fact.Sources, formatSourceKey(src.Schema, src.Table, src.Column))
		}
		c.facts.Outputs = append(c.facts.Outputs, fact)
	}
}

func (c *dependencyCollector) unresolved(ref, reason string) {
	c.facts.Unresolved = append(c.facts.Unresolved, UnresolvedFacts{Reference: ref, Reason: reason})
}

func (c *dependencyCollector) addColumn(src OperandColumnRef, qual, usage string) {
	if i, ok := c.seen[src]; ok {
		col := &c.facts.ColumnReferences[i]
		if !slices.Contains(col.Usages, usage) {
			col.Usages = append(col.Usages, usage)
		}
		return
	}
	c.seen[src] = len(c.facts.ColumnReferences)
	c.facts.ColumnReferences = append(c.facts.ColumnReferences, ColumnRefFacts{
		Schema: src.Schema, Table: src.Table, Column: src.Column, QualRef: qual, Usages: []string{usage},
	})
}

func renameOutputs(outputs []selectOutput, aliases []*pg_query.Node) []selectOutput {
	if len(aliases) == 0 {
		return outputs
	}
	renamed := slices.Clone(outputs)
	for i, alias := range aliases {
		if i >= len(renamed) {
			break
		}
		renamed[i].name = stringNodeValue(alias)
	}
	return renamed
}

func (c *dependencyCollector) collectSelect(sel *pg_query.SelectStmt, parent *selectScope, inherited map[string][]selectOutput, usage string) []selectOutput {
	ctes := make(map[string][]selectOutput)
	maps.Copy(ctes, inherited)
	for _, node := range sel.GetWithClause().GetCtes() {
		cte := node.GetCommonTableExpr()
		name, body := cte.GetCtename(), cte.GetCtequery()
		c.facts.Relations = append(c.facts.Relations, RelationFacts{Name: name, Kind: "cte"})
		if sel.GetWithClause().GetRecursive() {
			ctes[name] = nil
		}
		var outputs []selectOutput
		if sub := body.GetSelectStmt(); sub != nil {
			outputs = c.collectSelect(sub, parent, ctes, "projection")
		} else {
			outputs = c.collectReturning(body)
		}
		ctes[name] = renameOutputs(outputs, cte.GetAliascolnames())
	}
	names := make(map[string]bool, len(ctes))
	for name := range ctes {
		names[name] = true
	}
	scope := buildSelectScope(sel, names)
	scope.parent, scope.ctes = parent, ctes
	for i := range scope.bindings {
		b := &scope.bindings[i]
		switch b.Kind {
		case "base_table":
			c.facts.Relations = append(c.facts.Relations, RelationFacts{Schema: b.Schema, Name: b.Table, Alias: b.Alias, Kind: "table"})
		case "cte":
			b.outputs = renameOutputs(ctes[b.Table], b.colnames)
		case "derived":
			outer := parent
			if b.derived.GetLateral() {
				outer = &selectScope{parent: parent, bindings: scope.bindings[:i]}
			}
			outputs := c.collectSelect(b.derived.GetSubquery().GetSelectStmt(), outer, ctes, "projection")
			b.outputs = renameOutputs(outputs, b.colnames)
		}
	}
	for _, from := range sel.GetFromClause() {
		c.collectJoin(from, scope)
	}
	var outputs []selectOutput
	if sel.GetOp() != pg_query.SetOperation_SETOP_NONE {
		left := c.collectSelect(sel.GetLarg(), parent, ctes, usage)
		right := c.collectSelect(sel.GetRarg(), parent, ctes, usage)
		outputs = mergeOutputs(left, right)
		// A set operation's ORDER BY sees the result names from its left branch.
		scope.bindings = []scopeBinding{{Kind: "derived", outputs: outputs}}
	} else {
		for _, target := range sel.GetTargetList() {
			r := target.GetResTarget()
			out := c.expression(r.GetVal(), scope, usage)
			if r.GetName() != "" {
				out.name = r.GetName()
			}
			outputs = append(outputs, out)
		}
		for i, row := range sel.GetValuesLists() {
			var values []selectOutput
			for j, value := range row.GetList().GetItems() {
				out := c.expression(value, scope, usage)
				out.name = fmt.Sprintf("column%d", j+1)
				values = append(values, out)
			}
			if i == 0 {
				outputs = values
			} else {
				outputs = mergeOutputs(outputs, values)
			}
		}
	}
	for _, distinct := range sel.GetDistinctClause() {
		c.expression(distinct, scope, "distinct_on")
	}
	c.expression(sel.GetWhereClause(), scope, "filter")
	for _, group := range sel.GetGroupClause() {
		c.expression(group, scope, "grouping")
	}
	c.expression(sel.GetHavingClause(), scope, "having")
	for _, win := range sel.GetWindowClause() {
		c.window(win.GetWindowDef(), scope)
	}
	for _, order := range sel.GetSortClause() {
		c.expression(order.GetSortBy().GetNode(), scope, "ordering")
	}
	c.expression(sel.GetLimitCount(), scope, "limit")
	c.expression(sel.GetLimitOffset(), scope, "limit")
	return outputs
}

func (c *dependencyCollector) collectJoin(node *pg_query.Node, scope *selectScope) {
	if join := node.GetJoinExpr(); join != nil {
		c.collectJoin(join.GetLarg(), scope)
		c.collectJoin(join.GetRarg(), scope)
		c.expression(join.GetQuals(), scope, "join")
		if len(join.GetUsingClause()) > 0 {
			c.unresolved("join_using", "unsupported_traversal")
		}
	}
}

// Set operations and VALUES rows align by position, with names from the first row.
func mergeOutputs(left, right []selectOutput) []selectOutput {
	if len(left) != len(right) || len(left) == 0 {
		return []selectOutput{{incomplete: true}}
	}
	for i, out := range right {
		if left[i].wildcard || out.wildcard {
			return []selectOutput{{incomplete: true, wildcard: true}}
		}
		left[i].incomplete = left[i].incomplete || out.incomplete
		for _, source := range out.sources {
			if !slices.Contains(left[i].sources, source) {
				left[i].sources = append(left[i].sources, source)
			}
		}
	}
	return left
}

func (c *dependencyCollector) column(ref *pg_query.ColumnRef, scope *selectScope, usage string) selectOutput {
	r := resolveColumnRef(ref, scope)
	if r == nil {
		c.unresolved("column", "ambiguous_reference")
		return selectOutput{incomplete: true}
	}
	out := selectOutput{name: r.Column}
	src := OperandColumnRef{Schema: r.Schema, Table: r.Table, Column: r.Column}
	fields := ref.GetFields()
	if fields[len(fields)-1].GetAStar() != nil {
		out.wildcard = true
		if len(fields) > 1 {
			out.name = stringNodeValue(fields[len(fields)-2]) + ".*"
		} else if r.Schema == "" {
			src.Table = ""
		}
		out.sources = []OperandColumnRef{src}
		return out // Structural wildcard barriers are recorded before extraction.
	}
	switch {
	case r.Resolved:
		out.sources = []OperandColumnRef{src}
	case r.binding == nil && r.QualRef == "":
		// Metadata can still disambiguate an unqualified column.
		out.sources = []OperandColumnRef{src}
	case r.binding == nil || r.Kind == "base_table":
		c.unresolved("column", "unresolved_alias")
		return selectOutput{incomplete: true}
	default:
		var found bool
		for _, candidate := range r.binding.outputs {
			if candidate.wildcard {
				return selectOutput{incomplete: true, wildcard: true}
			}
			if candidate.name == r.Column {
				if found {
					c.unresolved("column", "ambiguous_reference")
					return selectOutput{incomplete: true}
				}
				out, found = candidate, true
			}
		}
		if !found || out.incomplete {
			c.unresolved("column", "unresolved_alias")
			return selectOutput{incomplete: true}
		}
	}
	for _, source := range out.sources {
		c.addColumn(source, r.QualRef, usage)
	}
	return out
}

func (c *dependencyCollector) window(win *pg_query.WindowDef, scope *selectScope) {
	for _, part := range win.GetPartitionClause() {
		c.expression(part, scope, "window")
	}
	for _, order := range win.GetOrderClause() {
		c.expression(order.GetSortBy().GetNode(), scope, "ordering")
	}
	c.expression(win.GetStartOffset(), scope, "window")
	c.expression(win.GetEndOffset(), scope, "window")
}

func (c *dependencyCollector) expression(node *pg_query.Node, scope *selectScope, usage string) selectOutput {
	if node == nil {
		return selectOutput{}
	}
	walk := func(nodes ...*pg_query.Node) {
		for _, child := range nodes {
			c.expression(child, scope, usage)
		}
	}
	switch n := node.GetNode().(type) {
	case *pg_query.Node_AConst:
		return selectOutput{}
	case *pg_query.Node_ColumnRef:
		return c.column(n.ColumnRef, scope, usage)
	case *pg_query.Node_SubLink:
		walk(n.SubLink.GetTestexpr())
		outputs := c.collectSelect(n.SubLink.GetSubselect().GetSelectStmt(), scope, scope.ctes, usage)
		if n.SubLink.GetSubLinkType() == pg_query.SubLinkType_EXPR_SUBLINK && len(outputs) == 1 && !outputs[0].wildcard {
			return outputs[0]
		}
	case *pg_query.Node_AExpr:
		walk(n.AExpr.GetLexpr(), n.AExpr.GetRexpr())
	case *pg_query.Node_BoolExpr:
		walk(n.BoolExpr.GetArgs()...)
	case *pg_query.Node_BooleanTest:
		walk(n.BooleanTest.GetArg())
	case *pg_query.Node_NullTest:
		walk(n.NullTest.GetArg())
	case *pg_query.Node_TypeCast:
		walk(n.TypeCast.GetArg())
	case *pg_query.Node_CoalesceExpr:
		walk(n.CoalesceExpr.GetArgs()...)
	case *pg_query.Node_CaseExpr:
		walk(n.CaseExpr.GetArg(), n.CaseExpr.GetDefresult())
		for _, arg := range n.CaseExpr.GetArgs() {
			walk(arg.GetCaseWhen().GetExpr(), arg.GetCaseWhen().GetResult())
		}
	case *pg_query.Node_ArrayExpr:
		walk(n.ArrayExpr.GetElements()...)
	case *pg_query.Node_AArrayExpr:
		walk(n.AArrayExpr.GetElements()...)
	case *pg_query.Node_List:
		walk(n.List.GetItems()...)
	case *pg_query.Node_RowExpr:
		walk(n.RowExpr.GetArgs()...)
	case *pg_query.Node_FuncCall:
		walk(n.FuncCall.GetArgs()...)
		c.expression(n.FuncCall.GetAggFilter(), scope, "filter")
		for _, order := range n.FuncCall.GetAggOrder() {
			c.expression(order.GetSortBy().GetNode(), scope, "ordering")
		}
		c.window(n.FuncCall.GetOver(), scope)
	case *pg_query.Node_MinMaxExpr:
		walk(n.MinMaxExpr.GetArgs()...)
	case *pg_query.Node_AIndirection:
		walk(n.AIndirection.GetArg())
		walk(n.AIndirection.GetIndirection()...)
	case *pg_query.Node_CollateClause:
		walk(n.CollateClause.GetArg())
	case *pg_query.Node_GroupingFunc:
		walk(n.GroupingFunc.GetArgs()...)
	case *pg_query.Node_XmlExpr:
		walk(n.XmlExpr.GetArgs()...)
		walk(n.XmlExpr.GetNamedArgs()...)
	}
	// Traversing an expression proves its dependencies, not its output lineage.
	return selectOutput{incomplete: true}
}

func (c *dependencyCollector) collectReturning(node *pg_query.Node) []selectOutput {
	var rv *pg_query.RangeVar
	var returning []*pg_query.Node
	switch n := node.GetNode().(type) {
	case *pg_query.Node_DeleteStmt:
		rv, returning = n.DeleteStmt.GetRelation(), n.DeleteStmt.GetReturningList()
	case *pg_query.Node_UpdateStmt:
		rv, returning = n.UpdateStmt.GetRelation(), n.UpdateStmt.GetReturningList()
	case *pg_query.Node_InsertStmt:
		rv, returning = n.InsertStmt.GetRelation(), n.InsertStmt.GetReturningList()
	default:
		return nil
	}
	c.facts.Relations = append(c.facts.Relations, relationFromRangeVar(rv, ""))
	var outputs []selectOutput
	for _, ret := range returning {
		target := ret.GetResTarget()
		fields := target.GetVal().GetColumnRef().GetFields()
		if len(fields) == 0 {
			outputs = append(outputs, selectOutput{incomplete: true})
			continue
		}
		col := stringNodeValue(fields[len(fields)-1])
		name := target.GetName()
		if name == "" {
			name = col
		}
		outputs = append(outputs, selectOutput{name: name, sources: []OperandColumnRef{{Schema: rv.GetSchemaname(), Table: rv.GetRelname(), Column: col}}})
	}
	return outputs
}

func formatSourceKey(schema, table, column string) string {
	if table == "" {
		return column
	}
	if schema == "" {
		return table + "." + column
	}
	return strings.Join([]string{schema, table, column}, ".")
}

func deduplicateRelations(relations []RelationFacts) []RelationFacts {
	seen := make(map[[2]string]bool)
	result := make([]RelationFacts, 0, len(relations))
	for _, r := range relations {
		key := [2]string{r.Schema, r.Name}
		if !seen[key] {
			seen[key] = true
			result = append(result, r)
		}
	}
	return result
}
