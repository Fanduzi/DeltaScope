package clickhouseparser

import (
	"context"
	"fmt"
	"slices"
	"strings"

	chparser "github.com/AfterShip/clickhouse-sql-parser/parser"
)

// QueryAccessExtractor extracts parser-neutral offline Query Access facts from ClickHouse SQL.
type QueryAccessExtractor struct{}

// QueryAccessFacts holds offline extracted ClickHouse Query Access facts.
type QueryAccessFacts struct {
	ReadClassification string           `json:"read_classification"`
	Relations          []RelationFact   `json:"relations,omitempty"`
	ColumnReferences   []ColumnFact     `json:"column_references,omitempty"`
	Outputs            []OutputFact     `json:"outputs,omitempty"`
	Unresolved         []UnresolvedFact `json:"unresolved,omitempty"`
	ReasonCodes        []string         `json:"reason_codes,omitempty"`
}

// RelationFact describes one referenced relation (table, view, cte, derived).
type RelationFact struct {
	Schema string `json:"schema,omitempty"`
	Name   string `json:"name"`
	Alias  string `json:"alias,omitempty"`
	Kind   string `json:"kind"`
}

// ColumnFact describes one referenced column and its usage contexts.
type ColumnFact struct {
	Schema string   `json:"schema,omitempty"`
	Table  string   `json:"table"`
	Column string   `json:"column"`
	Usages []string `json:"usages"`
}

// OutputFact describes one projected output column in SELECT declaration order.
type OutputFact struct {
	Name    string   `json:"name"`
	Sources []string `json:"sources"`
}

// UnresolvedFact records one bounded unresolved item.
type UnresolvedFact struct {
	Reference string `json:"reference"`
	Reason    string `json:"reason"`
}

type chSourceRef struct {
	Schema string
	Table  string
	Column string
}

func (r chSourceRef) key() string {
	if r.Table == "" {
		return r.Column
	}
	if r.Schema != "" {
		return r.Schema + "." + r.Table + "." + r.Column
	}
	return r.Table + "." + r.Column
}

type chSelectOutput struct {
	name    string
	sources []chSourceRef
}

type chStmtFacts struct {
	relations  []RelationFact
	columns    []ColumnFact
	outputs    []chSelectOutput
	unresolved []UnresolvedFact
	reasons    []string
}

func (f *chStmtFacts) mergeDeps(child chStmtFacts) {
	f.relations = append(f.relations, child.relations...)
	f.columns = append(f.columns, child.columns...)
	f.unresolved = append(f.unresolved, child.unresolved...)
	f.reasons = append(f.reasons, child.reasons...)
}

type chScopeEntry struct {
	schema  string
	name    string
	alias   string
	kind    string // table, cte, derived
	lineage map[string][]chSourceRef
}

type chScope struct {
	defaultSchema string
	parent        *chScope
	ctes          map[string]map[string][]chSourceRef
	scalarAliases map[string][]chSourceRef
	entries       []chScopeEntry
	byAlias       map[string]chScopeEntry
	byName        map[string][]chScopeEntry
}

func newCHScope(defaultSchema string, parent *chScope) *chScope {
	return &chScope{
		defaultSchema: defaultSchema,
		parent:        parent,
		ctes:          make(map[string]map[string][]chSourceRef),
		byAlias:       make(map[string]chScopeEntry),
		byName:        make(map[string][]chScopeEntry),
	}
}

func (s *chScope) addEntry(e chScopeEntry) {
	s.entries = append(s.entries, e)
	if e.alias != "" {
		s.byAlias[e.alias] = e
	}
	s.byName[e.name] = append(s.byName[e.name], e)
}

func (s *chScope) lookupCTE(name string) (map[string][]chSourceRef, bool) {
	for cur := s; cur != nil; cur = cur.parent {
		if lin, ok := cur.ctes[name]; ok {
			return lin, true
		}
	}
	return nil, false
}

func (s *chScope) lookupRelation(ref string) (chScopeEntry, bool, bool) {
	for cur := s; cur != nil; cur = cur.parent {
		if e, ok := cur.byAlias[ref]; ok {
			return e, true, false
		}
		if matches := cur.byName[ref]; len(matches) == 1 {
			return matches[0], true, false
		} else if len(matches) > 1 {
			return chScopeEntry{}, false, true
		}
	}
	return chScopeEntry{}, false, false
}

func (s *chScope) visibleEntries() []chScopeEntry {
	if len(s.entries) > 0 {
		return s.entries
	}
	if s.parent != nil {
		return s.parent.visibleEntries()
	}
	return nil
}

// ExtractQueryAccess extracts ClickHouse offline Query Access facts.
func (e *QueryAccessExtractor) ExtractQueryAccess(ctx context.Context, sql string, _ string, defaultSchema string) (*QueryAccessFacts, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("extract cancelled: %w", err)
	}
	if strings.TrimSpace(sql) == "" {
		return &QueryAccessFacts{
			ReadClassification: "indeterminate",
			ReasonCodes:        []string{"zero_statements"},
		}, nil
	}

	stmts, parseErr := chparser.NewParser(sql).ParseStmts()
	if parseErr != nil {
		return &QueryAccessFacts{
			ReadClassification: "indeterminate",
			ReasonCodes:        []string{"parse_failure"},
		}, nil
	}
	if len(stmts) == 0 {
		return &QueryAccessFacts{
			ReadClassification: "indeterminate",
			ReasonCodes:        []string{"zero_statements"},
		}, nil
	}

	var all chStmtFacts
	var outputs []OutputFact
	if len(stmts) > 1 {
		all.reasons = append(all.reasons, "multi_statement")
	}

	for _, stmt := range stmts {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("extract cancelled: %w", err)
		}
		facts := analyzeCHQAStatement(stmt, newCHScope(defaultSchema, nil))
		all.mergeDeps(facts)
		for _, out := range facts.outputs {
			of := OutputFact{Name: out.name}
			for _, src := range out.sources {
				of.Sources = append(of.Sources, src.key())
			}
			outputs = append(outputs, of)
		}
	}

	classification := "read_only"
	if slices.Contains(all.reasons, "write_operation") {
		classification = "not_read_only"
	} else if len(all.reasons) > 0 || len(all.unresolved) > 0 {
		classification = "indeterminate"
	}

	return &QueryAccessFacts{
		ReadClassification: classification,
		Relations:          all.relations,
		ColumnReferences:   dedupeCHColumns(all.columns),
		Outputs:            outputs,
		Unresolved:         all.unresolved,
		ReasonCodes:        all.reasons,
	}, nil
}

func dedupeCHColumns(in []ColumnFact) []ColumnFact {
	if len(in) <= 1 {
		return in
	}
	type colKey struct {
		schema string
		table  string
		column string
	}
	idx := make(map[colKey]int, len(in))
	out := make([]ColumnFact, 0, len(in))
	for _, c := range in {
		k := colKey{schema: c.Schema, table: c.Table, column: c.Column}
		if pos, ok := idx[k]; ok {
			for _, u := range c.Usages {
				if !slices.Contains(out[pos].Usages, u) {
					out[pos].Usages = append(out[pos].Usages, u)
				}
			}
			continue
		}
		idx[k] = len(out)
		out = append(out, ColumnFact{
			Schema: c.Schema,
			Table:  c.Table,
			Column: c.Column,
			Usages: append([]string(nil), c.Usages...),
		})
	}
	return out
}

func analyzeCHQAStatement(stmt chparser.Expr, scope *chScope) chStmtFacts {
	switch n := stmt.(type) {
	case *chparser.SelectQuery:
		return analyzeCHSelectQuery(n, scope)
	case *chparser.InsertStmt,
		*chparser.DeleteClause,
		*chparser.CreateTable,
		*chparser.AlterTable,
		*chparser.DropStmt,
		*chparser.DropDatabase,
		*chparser.TruncateTable,
		*chparser.RenameStmt,
		*chparser.OptimizeStmt,
		*chparser.CreateDatabase,
		*chparser.CreateMaterializedView,
		*chparser.CreateView,
		*chparser.CreateLiveView,
		*chparser.CreateDictionary,
		*chparser.CreateFunction,
		*chparser.CreateRole,
		*chparser.CreateUser,
		*chparser.AlterRole,
		*chparser.DropUserOrRole,
		*chparser.CreateNamedCollection,
		*chparser.GrantPrivilegeStmt,
		*chparser.SystemStmt,
		*chparser.UseStmt,
		*chparser.SetStmt:
		return chStmtFacts{reasons: []string{"write_operation"}}
	case *chparser.ExplainStmt:
		if n.Statement != nil {
			if sel, ok := n.Statement.(*chparser.SelectQuery); ok {
				return analyzeCHSelectQuery(sel, scope)
			}
		}
		return chStmtFacts{reasons: []string{"unsupported_traversal"}}
	default:
		return chStmtFacts{reasons: []string{"unsupported_traversal"}}
	}
}

func analyzeCHSelectQuery(sq *chparser.SelectQuery, parent *chScope) chStmtFacts {
	if sq == nil {
		return chStmtFacts{}
	}
	if sq.InnerQuery != nil {
		facts := analyzeCHSelectQuery(sq.InnerQuery, parent)
		mergeSetOps(&facts, sq, parent)
		return facts
	}

	scope := newCHScope(parent.defaultSchema, parent)
	var facts chStmtFacts

	// 1. CTEs: support both standard `WITH name AS (SELECT ...)` (Expr=name, Alias=SelectQuery)
	// and ClickHouse-native `WITH (SELECT ...) AS name` (Expr=SubQuery, Alias=name).
	var scalars []*chparser.CTEStmt
	if sq.With != nil {
		for _, cte := range sq.With.CTEs {
			if cte == nil {
				continue
			}
			var cteName string
			var sub *chparser.SelectQuery
			if s := extractSubquerySelect(cte.Alias); s != nil {
				sub = s
				if cte.Expr != nil {
					cteName = trimSQLStringOrIdent(chparser.Format(cte.Expr))
				}
			} else if s := extractSubquerySelect(cte.Expr); s != nil {
				sub = s
				cteName = extractCTEAlias(cte)
			}
			if sub != nil {
				subFacts := analyzeCHSelectQuery(sub, scope)
				facts.mergeDeps(subFacts)
				lin := buildLineageMap(subFacts.outputs)
				if cteName != "" {
					scope.ctes[cteName] = lin
					facts.relations = append(facts.relations, RelationFact{
						Name: cteName,
						Kind: "cte",
					})
				}
			} else {
				scalars = append(scalars, cte)
			}
		}
	}

	// 2. FROM / JOIN sources
	if sq.From != nil && sq.From.Expr != nil {
		analyzeCHFromExpr(sq.From.Expr, scope, &facts)
	}

	// Scalar WITH expressions can reference columns from this query's FROM clause.
	if len(scalars) > 0 {
		scope.scalarAliases = make(map[string][]chSourceRef, len(scalars))
		for _, cte := range scalars {
			sources := analyzeCHExpr(cte.Expr, scope, "projection", &facts)
			scope.scalarAliases[extractCTEAlias(cte)] = sources
		}
	}

	// 3. SELECT projection items (preserve declaration order!)
	for _, item := range sq.SelectItems {
		if item == nil {
			continue
		}
		if len(item.Modifiers) > 0 {
			facts.reasons = append(facts.reasons, "function_call")
		}
		if selectItemIsStar(item.Expr) {
			ref := strings.TrimSpace(chparser.Format(item.Expr))
			if ref == "" {
				ref = "*"
			}
			facts.unresolved = append(facts.unresolved, UnresolvedFact{
				Reference: ref,
				Reason:    "schema_unavailable",
			})
			facts.outputs = append(facts.outputs, chSelectOutput{name: ref})
			continue
		}
		sources := analyzeCHExpr(item.Expr, scope, "projection", &facts)
		outName := deriveSelectItemName(item)
		facts.outputs = append(facts.outputs, chSelectOutput{
			name:    outName,
			sources: dedupeCHSources(sources),
		})
	}

	// 4. Clauses: DISTINCT ON, PREWHERE, WHERE, GROUP BY, HAVING, WINDOW, ORDER BY, LIMIT BY, LIMIT
	if sq.DistinctOn != nil {
		for _, id := range sq.DistinctOn.Idents {
			analyzeCHExpr(id, scope, "distinct_on", &facts)
		}
	}
	if sq.Prewhere != nil {
		analyzeCHExpr(sq.Prewhere.Expr, scope, "filter", &facts)
	}
	if sq.Where != nil {
		analyzeCHExpr(sq.Where.Expr, scope, "filter", &facts)
	}
	if sq.GroupBy != nil {
		analyzeCHExpr(sq.GroupBy.Expr, scope, "grouping", &facts)
	}
	if sq.Having != nil {
		analyzeCHExpr(sq.Having.Expr, scope, "having", &facts)
	}
	if sq.Window != nil {
		facts.reasons = append(facts.reasons, "function_call")
	}
	if sq.OrderBy != nil {
		for _, item := range sq.OrderBy.Items {
			analyzeCHExpr(item, scope, "ordering", &facts)
		}
	}
	if sq.LimitBy != nil {
		analyzeCHExpr(sq.LimitBy.Limit, scope, "limit", &facts)
		analyzeCHExpr(sq.LimitBy.ByExpr, scope, "limit", &facts)
	}
	if sq.Limit != nil {
		analyzeCHExpr(sq.Limit, scope, "limit", &facts)
	}

	// 5. Set operations (UNION ALL / UNION DISTINCT / EXCEPT / INTERSECT)
	mergeSetOps(&facts, sq, parent)

	return facts
}

func mergeSetOps(facts *chStmtFacts, sq *chparser.SelectQuery, parent *chScope) {
	for _, next := range []*chparser.SelectQuery{sq.UnionAll, sq.UnionDistinct, sq.Except, sq.Intersect} {
		if next == nil {
			continue
		}
		right := analyzeCHSelectQuery(next, parent)
		facts.mergeDeps(right)
		for i := range facts.outputs {
			if i < len(right.outputs) {
				facts.outputs[i].sources = dedupeCHSources(append(facts.outputs[i].sources, right.outputs[i].sources...))
			}
		}
	}
}

func analyzeCHFromExpr(expr chparser.Expr, scope *chScope, facts *chStmtFacts) {
	if expr == nil {
		return
	}
	switch v := expr.(type) {
	case *chparser.JoinExpr:
		analyzeCHFromExpr(v.Left, scope, facts)
		analyzeCHFromExpr(v.Right, scope, facts)
		if v.Constraints != nil {
			analyzeCHJoinConstraints(v.Constraints, scope, facts)
		}
	case *chparser.JoinTableExpr:
		if v.Table != nil {
			analyzeCHTableExpr(v.Table, scope, facts)
		}
	case *chparser.TableExpr:
		analyzeCHTableExpr(v, scope, facts)
	case *chparser.TableIdentifier:
		registerTableIdentifier(v, "", scope, facts)
	case *chparser.SubQuery:
		analyzeCHDerivedSubquery(v.Select, "", scope, facts)
	case *chparser.TableFunctionExpr:
		registerTableFunction(v, scope, facts)
	default:
		facts.reasons = append(facts.reasons, "unsupported_traversal")
	}
}

func analyzeCHTableExpr(te *chparser.TableExpr, scope *chScope, facts *chStmtFacts) {
	if te == nil {
		return
	}
	alias := ""
	if te.Alias != nil && te.Alias.Alias != nil {
		alias = trimSQLStringOrIdent(chparser.Format(te.Alias.Alias))
	}
	target := te.Expr
	if ae, ok := target.(*chparser.AliasExpr); ok {
		if ae.Alias != nil && alias == "" {
			alias = trimSQLStringOrIdent(chparser.Format(ae.Alias))
		}
		target = ae.Expr
	}
	switch inner := target.(type) {
	case *chparser.TableIdentifier:
		registerTableIdentifier(inner, alias, scope, facts)
	case *chparser.SubQuery:
		analyzeCHDerivedSubquery(inner.Select, alias, scope, facts)
	case *chparser.SelectQuery:
		analyzeCHDerivedSubquery(inner, alias, scope, facts)
	case *chparser.TableFunctionExpr:
		registerTableFunction(inner, scope, facts)
	case *chparser.TableExpr:
		analyzeCHTableExpr(inner, scope, facts)
	default:
		facts.reasons = append(facts.reasons, "unsupported_traversal")
	}
}

func registerTableIdentifier(id *chparser.TableIdentifier, alias string, scope *chScope, facts *chStmtFacts) {
	tbl := extractTableIdentifier(id)
	if tbl == nil {
		return
	}
	// Check if this unqualified identifier references a CTE in scope.
	if tbl.Schema == "" {
		if lin, isCTE := scope.lookupCTE(tbl.Name); isCTE {
			scope.addEntry(chScopeEntry{
				name:    tbl.Name,
				alias:   alias,
				kind:    "cte",
				lineage: lin,
			})
			return
		}
	}
	schema := tbl.Schema
	if schema == "" {
		schema = scope.defaultSchema
	}
	scope.addEntry(chScopeEntry{
		schema: schema,
		name:   tbl.Name,
		alias:  alias,
		kind:   "table",
	})
	facts.relations = append(facts.relations, RelationFact{
		Schema: schema,
		Name:   tbl.Name,
		Alias:  alias,
		Kind:   "table",
	})
}

func analyzeCHDerivedSubquery(sub *chparser.SelectQuery, alias string, scope *chScope, facts *chStmtFacts) {
	if sub == nil {
		facts.reasons = append(facts.reasons, "unsupported_traversal")
		return
	}
	subFacts := analyzeCHSelectQuery(sub, scope)
	facts.mergeDeps(subFacts)
	name := alias
	if name == "" {
		name = "derived"
	}
	scope.addEntry(chScopeEntry{
		name:    name,
		alias:   alias,
		kind:    "derived",
		lineage: buildLineageMap(subFacts.outputs),
	})
	facts.relations = append(facts.relations, RelationFact{
		Name:  name,
		Alias: alias,
		Kind:  "derived",
	})
}

func registerTableFunction(tf *chparser.TableFunctionExpr, scope *chScope, facts *chStmtFacts) {
	// Any table function (external s3/url/remote/file/mysql/postgresql OR built-in
	// numbers/cluster/etc.) stays fail-closed in offline Query Access.
	facts.reasons = append(facts.reasons, "function_call")
	if tf != nil && tf.Args != nil {
		for _, arg := range tf.Args.Args {
			analyzeCHExpr(arg, scope, "filter", facts)
		}
	}
}

func analyzeCHJoinConstraints(c chparser.Expr, scope *chScope, facts *chStmtFacts) {
	switch v := c.(type) {
	case *chparser.OnClause:
		if v.On != nil {
			for _, item := range v.On.Items {
				analyzeCHExpr(item, scope, "join", facts)
			}
		}
	case *chparser.UsingClause:
		if v.Using != nil {
			for _, item := range v.Using.Items {
				analyzeCHUsingColumn(item, scope, facts)
			}
		}
	case *chparser.JoinConstraintClause:
		if v.On != nil {
			for _, item := range v.On.Items {
				analyzeCHExpr(item, scope, "join", facts)
			}
		}
		if v.Using != nil {
			for _, item := range v.Using.Items {
				analyzeCHUsingColumn(item, scope, facts)
			}
		}
	default:
		analyzeCHExpr(c, scope, "join", facts)
	}
}

func analyzeCHUsingColumn(expr chparser.Expr, scope *chScope, facts *chStmtFacts) {
	colName := ""
	switch v := expr.(type) {
	case *chparser.Ident:
		colName = unquoteIdent(v.Name)
	case *chparser.ColumnExpr:
		if v.Expr != nil {
			analyzeCHUsingColumn(v.Expr, scope, facts)
			return
		}
	case *chparser.NestedIdentifier:
		if v.DotIdent == nil && v.Ident != nil {
			colName = unquoteIdent(v.Ident.Name)
		}
	}
	if colName == "" {
		return
	}
	// USING (col) binds to every visible joined relation in scope.
	for _, entry := range scope.entries {
		resolveColumnFromEntry(entry, colName, "join", facts)
	}
}

func analyzeCHExpr(expr chparser.Expr, scope *chScope, usage string, facts *chStmtFacts) []chSourceRef {
	if expr == nil {
		return nil
	}
	switch v := expr.(type) {
	case *chparser.NumberLiteral, *chparser.StringLiteral, *chparser.BoolLiteral, *chparser.NullLiteral, *chparser.NotNullLiteral:
		return nil
	case *chparser.IntervalExpr:
		return analyzeCHExpr(v.Expr, scope, usage, facts)
	case *chparser.LimitClause:
		analyzeCHExpr(v.Limit, scope, usage, facts)
		analyzeCHExpr(v.Offset, scope, usage, facts)
		return nil
	case *chparser.ColumnExpr:
		return analyzeCHExpr(v.Expr, scope, usage, facts)
	case *chparser.OrderExpr:
		sources := analyzeCHExpr(v.Expr, scope, usage, facts)
		if fill := v.Fill; fill != nil {
			for _, bound := range []chparser.Expr{fill.From, fill.To, fill.Step, fill.Staleness} {
				analyzeCHExpr(bound, scope, usage, facts)
			}
		}
		return sources
	case *chparser.AliasExpr:
		return analyzeCHExpr(v.Expr, scope, usage, facts)
	case *chparser.Ident:
		name := unquoteIdent(v.Name)
		if name == "" || name == "*" {
			return nil
		}
		return resolveUnqualifiedColumn(name, scope, usage, facts)
	case *chparser.Path:
		switch len(v.Fields) {
		case 1:
			return resolveUnqualifiedColumn(unquoteIdent(v.Fields[0].Name), scope, usage, facts)
		case 2:
			return resolveQualifiedColumn(unquoteIdent(v.Fields[0].Name), unquoteIdent(v.Fields[1].Name), scope, usage, facts)
		case 3:
			dbName := unquoteIdent(v.Fields[0].Name)
			tblName := unquoteIdent(v.Fields[1].Name)
			colName := unquoteIdent(v.Fields[2].Name)
			for _, e := range scope.entries {
				if e.schema == dbName && e.name == tblName {
					return resolveColumnFromEntry(e, colName, usage, facts)
				}
			}
			facts.unresolved = append(facts.unresolved, UnresolvedFact{
				Reference: "qualified_column", Reason: "ambiguous_reference",
			})
			return nil
		default:
			facts.reasons = append(facts.reasons, "unsupported_traversal")
			return nil
		}
	case *chparser.NestedIdentifier:
		if v.Ident == nil {
			return nil
		}
		if v.DotIdent != nil {
			return resolveQualifiedColumn(unquoteIdent(v.Ident.Name), unquoteIdent(v.DotIdent.Name), scope, usage, facts)
		}
		return resolveUnqualifiedColumn(unquoteIdent(v.Ident.Name), scope, usage, facts)
	case *chparser.BinaryOperation:
		left := analyzeCHExpr(v.LeftExpr, scope, usage, facts)
		// GLOBAL variants also use the IN operator. A bare RHS can name a physical table.
		if v.Operation == "IN" || v.Operation == "NOT IN" {
			switch v.RightExpr.(type) {
			case *chparser.Ident, *chparser.Path, *chparser.NestedIdentifier, *chparser.TableIdentifier:
				facts.reasons = append(facts.reasons, "unsupported_traversal")
				return left
			}
		}
		right := analyzeCHExpr(v.RightExpr, scope, usage, facts)
		return append(left, right...)
	case *chparser.TernaryOperation:
		a := analyzeCHExpr(v.Condition, scope, usage, facts)
		b := analyzeCHExpr(v.TrueExpr, scope, usage, facts)
		c := analyzeCHExpr(v.FalseExpr, scope, usage, facts)
		return append(append(a, b...), c...)
	case *chparser.OperationExpr:
		return nil
	case *chparser.UnaryExpr:
		return analyzeCHExpr(v.Expr, scope, usage, facts)
	case *chparser.NotExpr:
		return analyzeCHExpr(v.Expr, scope, usage, facts)
	case *chparser.NegateExpr:
		return analyzeCHExpr(v.Expr, scope, usage, facts)
	case *chparser.IsNullExpr:
		return analyzeCHExpr(v.Expr, scope, usage, facts)
	case *chparser.IsNotNullExpr:
		return analyzeCHExpr(v.Expr, scope, usage, facts)
	case *chparser.BetweenClause:
		a := analyzeCHExpr(v.Expr, scope, usage, facts)
		b := analyzeCHExpr(v.Between, scope, usage, facts)
		c := analyzeCHExpr(v.And, scope, usage, facts)
		return append(append(a, b...), c...)
	case *chparser.GlobalInOperation:
		return analyzeCHExpr(v.Expr, scope, usage, facts)
	case *chparser.IndexOperation:
		a := analyzeCHExpr(v.Object, scope, usage, facts)
		b := analyzeCHExpr(v.Index, scope, usage, facts)
		return append(a, b...)
	case *chparser.CaseExpr:
		var out []chSourceRef
		out = append(out, analyzeCHExpr(v.Expr, scope, usage, facts)...)
		for _, w := range v.Whens {
			if w != nil {
				out = append(out, analyzeCHExpr(w.When, scope, usage, facts)...)
				out = append(out, analyzeCHExpr(w.Then, scope, usage, facts)...)
			}
		}
		out = append(out, analyzeCHExpr(v.Else, scope, usage, facts)...)
		return out
	case *chparser.CastExpr:
		facts.reasons = append(facts.reasons, "function_call")
		return analyzeCHExpr(v.Expr, scope, usage, facts)
	case *chparser.FunctionExpr:
		facts.reasons = append(facts.reasons, "function_call")
		var out []chSourceRef
		if v.Params != nil {
			if v.Params.Items != nil {
				for _, item := range v.Params.Items.Items {
					out = append(out, analyzeCHExpr(item, scope, usage, facts)...)
				}
			}
			if v.Params.ColumnArgList != nil {
				for _, item := range v.Params.ColumnArgList.Items {
					out = append(out, analyzeCHExpr(item, scope, usage, facts)...)
				}
			}
		}
		return out
	case *chparser.WindowFunctionExpr:
		facts.reasons = append(facts.reasons, "function_call")
		var out []chSourceRef
		out = append(out, analyzeCHExpr(v.Function, scope, usage, facts)...)
		if v.OverExpr != nil {
			out = append(out, analyzeCHExpr(v.OverExpr, scope, "window", facts)...)
		}
		return out
	case *chparser.ColumnExprList:
		var out []chSourceRef
		for _, item := range v.Items {
			out = append(out, analyzeCHExpr(item, scope, usage, facts)...)
		}
		return out
	case *chparser.ColumnArgList:
		var out []chSourceRef
		for _, item := range v.Items {
			out = append(out, analyzeCHExpr(item, scope, usage, facts)...)
		}
		return out
	case *chparser.SubQuery:
		subFacts := analyzeCHSelectQuery(v.Select, scope)
		facts.mergeDeps(subFacts)
		if len(subFacts.outputs) == 1 {
			return subFacts.outputs[0].sources
		}
		return nil
	case *chparser.SelectQuery:
		subFacts := analyzeCHSelectQuery(v, scope)
		facts.mergeDeps(subFacts)
		if len(subFacts.outputs) == 1 {
			return subFacts.outputs[0].sources
		}
		return nil
	default:
		// Any unrecognized expression form fails closed rather than dropping dependencies.
		facts.reasons = append(facts.reasons, "unsupported_traversal")
		return nil
	}
}

func resolveQualifiedColumn(relRef, colName string, scope *chScope, usage string, facts *chStmtFacts) []chSourceRef {
	entry, found, ambiguous := scope.lookupRelation(relRef)
	if ambiguous {
		facts.unresolved = append(facts.unresolved, UnresolvedFact{
			Reference: "unqualified_column",
			Reason:    "ambiguous_reference",
		})
		return nil
	}
	if !found {
		facts.unresolved = append(facts.unresolved, UnresolvedFact{
			Reference: "unqualified_column",
			Reason:    "ambiguous_reference",
		})
		return nil
	}
	return resolveColumnFromEntry(entry, colName, usage, facts)
}

func resolveUnqualifiedColumn(colName string, scope *chScope, usage string, facts *chStmtFacts) []chSourceRef {
	for cur := scope; cur != nil; cur = cur.parent {
		if sources, ok := cur.scalarAliases[colName]; ok {
			for _, src := range sources {
				facts.columns = append(facts.columns, ColumnFact{Schema: src.Schema, Table: src.Table, Column: src.Column, Usages: []string{usage}})
			}
			return slices.Clone(sources)
		}
	}
	entries := scope.visibleEntries()
	if len(entries) == 1 {
		return resolveColumnFromEntry(entries[0], colName, usage, facts)
	}
	if len(entries) == 0 {
		if scope.scalarAliases != nil {
			facts.unresolved = append(facts.unresolved, UnresolvedFact{Reference: "unqualified_column", Reason: "ambiguous_reference"})
		}
		return nil
	}
	// Multiple visible tables/CTEs without qualifier -> keep table empty so metadata
	// resolver can disambiguate if supplied, or service.go fails closed with ambiguous_reference.
	facts.columns = append(facts.columns, ColumnFact{
		Column: colName,
		Usages: []string{usage},
	})
	return []chSourceRef{{Column: colName}}
}

func resolveColumnFromEntry(entry chScopeEntry, colName, usage string, facts *chStmtFacts) []chSourceRef {
	if entry.kind == "cte" || entry.kind == "derived" {
		if sources, ok := entry.lineage[colName]; ok && len(sources) > 0 {
			for _, src := range sources {
				facts.columns = append(facts.columns, ColumnFact{
					Schema: src.Schema,
					Table:  src.Table,
					Column: src.Column,
					Usages: []string{usage},
				})
			}
			return sources
		}
		facts.unresolved = append(facts.unresolved, UnresolvedFact{
			Reference: "unqualified_column",
			Reason:    "ambiguous_reference",
		})
		return nil
	}

	ref := chSourceRef{
		Schema: entry.schema,
		Table:  entry.name,
		Column: colName,
	}
	facts.columns = append(facts.columns, ColumnFact{
		Schema: entry.schema,
		Table:  entry.name,
		Column: colName,
		Usages: []string{usage},
	})
	return []chSourceRef{ref}
}

func extractCTEAlias(cte *chparser.CTEStmt) string {
	if cte == nil || cte.Alias == nil {
		return ""
	}
	return trimSQLStringOrIdent(chparser.Format(cte.Alias))
}

func extractSubquerySelect(expr chparser.Expr) *chparser.SelectQuery {
	switch v := expr.(type) {
	case *chparser.SubQuery:
		return v.Select
	case *chparser.SelectQuery:
		return v
	case *chparser.ColumnExpr:
		return extractSubquerySelect(v.Expr)
	default:
		return nil
	}
}

func buildLineageMap(outputs []chSelectOutput) map[string][]chSourceRef {
	lin := make(map[string][]chSourceRef, len(outputs))
	for _, out := range outputs {
		if out.name != "" && len(out.sources) > 0 {
			lin[out.name] = dedupeCHSources(append(lin[out.name], out.sources...))
		}
	}
	return lin
}

func deriveSelectItemName(item *chparser.SelectItem) string {
	if item.Alias != nil {
		return unquoteIdent(item.Alias.Name)
	}
	switch v := item.Expr.(type) {
	case *chparser.Ident:
		return unquoteIdent(v.Name)
	case *chparser.Path:
		if len(v.Fields) > 0 {
			return unquoteIdent(v.Fields[len(v.Fields)-1].Name)
		}
	case *chparser.NestedIdentifier:
		if v.DotIdent != nil {
			return unquoteIdent(v.DotIdent.Name)
		}
		if v.Ident != nil {
			return unquoteIdent(v.Ident.Name)
		}
	case *chparser.ColumnExpr:
		if v.Alias != nil {
			return unquoteIdent(v.Alias.Name)
		}
		if id, ok := v.Expr.(*chparser.Ident); ok {
			return unquoteIdent(id.Name)
		}
		if nid, ok := v.Expr.(*chparser.NestedIdentifier); ok {
			if nid.DotIdent != nil {
				return unquoteIdent(nid.DotIdent.Name)
			}
			if nid.Ident != nil {
				return unquoteIdent(nid.Ident.Name)
			}
		}
	case *chparser.AliasExpr:
		if v.Alias != nil {
			return trimSQLStringOrIdent(chparser.Format(v.Alias))
		}
	}
	return ""
}

func dedupeCHSources(in []chSourceRef) []chSourceRef {
	if len(in) <= 1 {
		return in
	}
	seen := make(map[chSourceRef]struct{}, len(in))
	out := make([]chSourceRef, 0, len(in))
	for _, s := range in {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}
