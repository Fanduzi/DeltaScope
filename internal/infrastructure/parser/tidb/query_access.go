// Package tidbparser extracts query access facts from TiDB AST nodes.
package tidbparser

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/pingcap/tidb/pkg/parser"
	"github.com/pingcap/tidb/pkg/parser/ast"
	_ "github.com/pingcap/tidb/pkg/parser/test_driver"
)

type QueryAccessExtractor struct{}

type QueryAccessFacts struct {
	ReadClassification string            `json:"read_classification"`
	Relations          []RelationFact    `json:"relations,omitempty"`
	ColumnReferences   []ColumnFact      `json:"column_references,omitempty"`
	Outputs            []OutputFact      `json:"outputs,omitempty"`
	Unresolved         []UnresolvedFact  `json:"unresolved,omitempty"`
	ReasonCodes        []string          `json:"reason_codes,omitempty"`
	EffectCandidates   []EffectCandidate `json:"-"`
}

type RelationFact struct {
	Schema string `json:"schema,omitempty"`
	Name   string `json:"name"`
	Alias  string `json:"alias,omitempty"`
	Kind   string `json:"kind"`
}

type ColumnFact struct {
	Schema string   `json:"schema,omitempty"`
	Table  string   `json:"table"`
	Column string   `json:"column"`
	Usages []string `json:"usages"`
}

type OutputFact struct {
	Name    string   `json:"name"`
	Sources []string `json:"sources"`
}

type UnresolvedFact struct {
	Reference string `json:"reference"`
	Reason    string `json:"reason"`
}

type selectOutput struct {
	name    string
	sources []OperandColumnRef
}

type statementFacts struct {
	relations  []RelationFact
	columns    []ColumnFact
	outputs    []selectOutput
	unresolved []UnresolvedFact
	reasons    []string
}

// Nested queries contribute all dependencies, but only their caller can decide
// which outputs contribute to the enclosing projection.
func (f *statementFacts) mergeDependencies(child statementFacts) {
	f.relations = append(f.relations, child.relations...)
	f.columns = append(f.columns, child.columns...)
	f.unresolved = append(f.unresolved, child.unresolved...)
	f.reasons = append(f.reasons, child.reasons...)
}

func (e *QueryAccessExtractor) ExtractQueryAccess(ctx context.Context, sql string, dialect string, defaultSchema string) (*QueryAccessFacts, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("extract cancelled: %w", err)
	}

	parsed, _, parseErr := parser.New().Parse(sql, "", "")
	if parseErr != nil {
		return &QueryAccessFacts{
			ReadClassification: "indeterminate",
			ReasonCodes:        []string{"parse_failure"},
		}, nil
	}

	if len(parsed) == 0 {
		return &QueryAccessFacts{
			ReadClassification: "indeterminate",
			ReasonCodes:        []string{"zero_statements"},
		}, nil
	}

	var all statementFacts
	var outputs []OutputFact
	candidates := newEffectCandidateCollector(defaultSchema, sql)
	for _, stmt := range parsed {
		facts := analyzeStatement(stmt, newScopeStack(defaultSchema))
		candidates.collectStatement(stmt)
		all.mergeDependencies(facts)
		for _, output := range facts.outputs {
			out := OutputFact{Name: output.name}
			for _, source := range output.sources {
				key := source.Table + "." + source.Column
				if source.Schema != "" {
					key = source.Schema + "." + key
				}
				out.Sources = append(out.Sources, key)
			}
			outputs = append(outputs, out)
		}
	}
	for i := range candidates.candidates {
		candidates.candidates[i].UnqualifiedRelation = candidates.hasUnqualifiedRelation
	}

	classification := "read_only"
	if slices.Contains(all.reasons, "write_operation") {
		classification = "not_read_only"
	} else if len(all.reasons) > 0 || len(all.unresolved) > 0 {
		classification = "indeterminate"
	}
	return &QueryAccessFacts{
		ReadClassification: classification,
		Relations:          deduplicateRelations(all.relations),
		ColumnReferences:   mergeColumnFacts(all.columns),
		Outputs:            outputs,
		Unresolved:         all.unresolved,
		ReasonCodes:        deduplicateStrings(all.reasons),
		EffectCandidates:   candidates.candidates,
	}, nil
}

func analyzeStatement(stmt ast.StmtNode, scope *scopeStack) statementFacts {
	switch s := stmt.(type) {
	case *ast.SelectStmt:
		if s.LockInfo == nil && s.SelectIntoOpt == nil {
			return analyzeSelect(s, scope)
		}
	case *ast.SetOprStmt:
		return analyzeQueryNode(s, scope)
	case *ast.ExplainStmt:
		if !s.Analyze {
			if s.Stmt == nil {
				return statementFacts{reasons: []string{"unsupported_traversal"}}
			}
			return analyzeStatement(s.Stmt, scope)
		}
	}
	return statementFacts{reasons: []string{"write_operation"}}
}

func (f *statementFacts) collectWith(with *ast.WithClause, scope *scopeStack) {
	if with == nil {
		return
	}
	for _, cte := range with.CTEs {
		if cte == nil || cte.Query == nil {
			continue
		}
		name := cte.Name.L
		scope.addCTE(name)
		f.relations = append(f.relations, RelationFact{Name: name, Kind: "cte"})
		child := analyzeQueryNode(cte.Query, scope.child())
		f.mergeDependencies(child)
		scope.addLineage(name, child.outputs, cte.ColNameList)
	}
}

func analyzeSelect(sel *ast.SelectStmt, scope *scopeStack) statementFacts {
	var f statementFacts
	if sel.LockInfo != nil || sel.SelectIntoOpt != nil {
		f.reasons = append(f.reasons, "write_operation")
	}
	f.collectWith(sel.With, scope)
	if sel.From != nil && sel.From.TableRefs != nil {
		f.collectRange(sel.From.TableRefs, scope)
	}
	if sel.Fields != nil {
		for _, field := range sel.Fields.Fields {
			if field == nil {
				continue
			}
			outputName := field.AsName.L
			if field.WildCard != nil {
				ref := "*"
				if field.WildCard.Table.L != "" {
					ref = field.WildCard.Table.L + ".*"
				}
				f.unresolved = append(f.unresolved, UnresolvedFact{Reference: ref, Reason: "schema_unavailable"})
				f.outputs = append(f.outputs, selectOutput{name: ref})
				continue
			}
			if field.Expr == nil {
				continue
			}
			if outputName == "" {
				if col, ok := field.Expr.(*ast.ColumnNameExpr); ok && col.Name != nil {
					outputName = col.Name.Name.L
				}
			}
			sources := f.collectExpr(field.Expr, "projection", scope)
			f.outputs = append(f.outputs, selectOutput{name: outputName, sources: sources})
		}
	}
	f.collectExpr(sel.Where, "filter", scope)
	if sel.GroupBy != nil {
		f.collectExpr(sel.GroupBy, "grouping", scope)
	}
	if sel.Having != nil {
		f.collectExpr(sel.Having.Expr, "having", scope)
	}
	if sel.OrderBy != nil {
		f.collectExpr(sel.OrderBy, "ordering", scope)
	}
	if sel.Limit != nil {
		f.collectExpr(sel.Limit, "limit", scope)
	}
	for i := range sel.WindowSpecs {
		f.collectExpr(&sel.WindowSpecs[i], "window", scope)
	}
	for _, row := range sel.Lists {
		f.collectExpr(row, "projection", scope)
	}
	return f
}

func analyzeQueryNode(node ast.Node, scope *scopeStack) statementFacts {
	var f statementFacts
	switch q := node.(type) {
	case *ast.SelectStmt:
		return analyzeSelect(q, scope)
	case *ast.SubqueryExpr:
		return analyzeQueryNode(q.Query, scope)
	case *ast.SetOprStmt:
		f.collectWith(q.With, scope)
		if q.SelectList != nil {
			child := analyzeQueryNode(q.SelectList, scope)
			f.mergeDependencies(child)
			f.outputs = child.outputs
		}
		if q.OrderBy != nil {
			f.collectExpr(q.OrderBy, "ordering", scope)
		}
	case *ast.SetOprSelectList:
		f.collectWith(q.With, scope)
		for _, branch := range q.Selects {
			child := analyzeQueryNode(branch, scope.child())
			f.mergeDependencies(child)
			f.outputs = append(f.outputs, child.outputs...)
		}
		if q.OrderBy != nil {
			f.collectExpr(q.OrderBy, "ordering", scope)
		}
	default:
		f.reasons = append(f.reasons, "unsupported_node")
	}
	return f
}

// Return a binding only for a single range. An entire join tree cannot
// identify the owner of a USING key without metadata.
func (f *statementFacts) collectRange(node ast.ResultSetNode, scope *scopeStack) resolvedTable {
	switch n := node.(type) {
	case *ast.Join:
		left := f.collectRange(n.Left, scope)
		if n.Right == nil {
			return left
		}
		right := f.collectRange(n.Right, scope)
		if n.On != nil {
			f.collectExpr(n.On.Expr, "join", scope)
		}
		for _, key := range n.Using {
			if key == nil {
				continue
			}
			for _, side := range []resolvedTable{left, right} {
				sources := scope.sources(side, key.Name.L)
				if len(sources) != 1 {
					f.unresolved = append(f.unresolved, UnresolvedFact{Reference: "join_using", Reason: "ambiguous_reference"})
					continue
				}
				f.addColumn(sources[0], "join")
			}
		}
	case *ast.TableSource:
		alias := n.AsName.L
		switch src := n.Source.(type) {
		case *ast.Join:
			return f.collectRange(src, scope)
		case *ast.TableName:
			schema, name := src.Schema.L, src.Name.L
			if schema != "" || !scope.ctes[name] {
				if schema == "" {
					schema = scope.defaultSchema
				}
				f.relations = append(f.relations, RelationFact{Schema: schema, Name: name, Alias: alias, Kind: "table"})
			}
			if alias != "" {
				scope.addAlias(alias, schema, name)
			}
			scope.addRelation(schema, name)
			return resolvedTable{schema: schema, name: name}
		case *ast.SubqueryExpr, *ast.SelectStmt, *ast.SetOprStmt:
			if alias == "" {
				alias = fmt.Sprintf("subquery_%d", len(scope.relations))
			}
			f.relations = append(f.relations, RelationFact{Name: alias, Kind: "derived"})
			child := analyzeQueryNode(src, scope.child())
			f.mergeDependencies(child)
			scope.addLineage(alias, child.outputs, n.ColumnNames)
			scope.addAlias(alias, "", alias)
			scope.addRelation("", alias)
			return resolvedTable{name: alias}
		}
	}
	return resolvedTable{}
}

func (f *statementFacts) addColumn(ref OperandColumnRef, usage string) {
	f.columns = append(f.columns, ColumnFact{Schema: ref.Schema, Table: ref.Table, Column: ref.Column, Usages: []string{usage}})
}

func (f *statementFacts) collectExpr(expr ast.Node, usage string, scope *scopeStack) []OperandColumnRef {
	if expr == nil {
		return nil
	}
	v := &columnCollectVisitor{facts: f, usage: usage, scope: scope}
	expr.Accept(v)
	return v.sources
}

type columnCollectVisitor struct {
	facts   *statementFacts
	usage   string
	scope   *scopeStack
	sources []OperandColumnRef
}

func (v *columnCollectVisitor) Enter(in ast.Node) (ast.Node, bool) {
	f := v.facts
	switch n := in.(type) {
	case *ast.SubqueryExpr:
		child := analyzeQueryNode(n, v.scope.child())
		f.mergeDependencies(child)
		for _, out := range child.outputs {
			v.sources = append(v.sources, out.sources...)
		}
		return in, true
	case *ast.VariableExpr:
		if n.Value != nil {
			f.reasons = append(f.reasons, "write_operation")
		}
	case *ast.FuncCallExpr, *ast.AggregateFuncExpr:
		f.reasons = append(f.reasons, "function_call")
	case *ast.WindowFuncExpr:
		f.reasons = append(f.reasons, "function_call")
		for _, arg := range n.Args {
			v.sources = append(v.sources, f.collectExpr(arg, v.usage, v.scope)...)
		}
		if n.Spec.PartitionBy != nil {
			v.sources = append(v.sources, f.collectExpr(n.Spec.PartitionBy, "window", v.scope)...)
		}
		if n.Spec.OrderBy != nil {
			v.sources = append(v.sources, f.collectExpr(n.Spec.OrderBy, "ordering", v.scope)...)
		}
		if n.Spec.Frame != nil {
			f.collectExpr(n.Spec.Frame, "window", v.scope)
		}
		return in, true
	case *ast.ColumnNameExpr:
		if n.Name == nil || n.Name.Name.L == "*" {
			return in, false
		}
		sources := v.scope.columnSources(n.Name)
		if sources == nil {
			f.unresolved = append(f.unresolved, UnresolvedFact{Reference: "unqualified_column", Reason: "ambiguous_reference"})
		}
		for _, source := range sources {
			f.addColumn(source, v.usage)
		}
		v.sources = append(v.sources, sources...)
	}
	return in, false
}

func (v *columnCollectVisitor) Leave(in ast.Node) (ast.Node, bool) {
	return in, true
}

func deduplicateRelations(relations []RelationFact) []RelationFact {
	seen := make(map[resolvedTable]bool)
	result := make([]RelationFact, 0, len(relations))
	for _, r := range relations {
		key := resolvedTable{schema: r.Schema, name: r.Name}
		if !seen[key] {
			seen[key] = true
			result = append(result, r)
		}
	}
	return result
}

func mergeColumnFacts(columns []ColumnFact) []ColumnFact {
	type colKey struct{ schema, table, column string }
	merged := make(map[colKey][]string)
	order := make([]colKey, 0)
	for _, c := range columns {
		k := colKey{c.Schema, c.Table, c.Column}
		if _, exists := merged[k]; !exists {
			order = append(order, k)
		}
		merged[k] = append(merged[k], c.Usages...)
	}
	result := make([]ColumnFact, 0, len(order))
	for _, k := range order {
		result = append(result, ColumnFact{
			Schema: k.schema, Table: k.table, Column: k.column,
			Usages: deduplicateStrings(merged[k]),
		})
	}
	return result
}

func deduplicateStrings(items []string) []string {
	seen := make(map[string]bool)
	result := make([]string, 0, len(items))
	for _, s := range items {
		if !seen[s] {
			seen[s] = true
			result = append(result, s)
		}
	}
	return result
}

type lineageEntry map[string][]OperandColumnRef

type scopeStack struct {
	defaultSchema string
	aliases       map[string]resolvedTable
	ctes          map[string]bool
	relations     []resolvedTable
	lineage       map[string]lineageEntry
	parent        *scopeStack
}

type resolvedTable struct {
	schema string
	name   string
}

func newScopeStack(defaultSchema string) *scopeStack {
	return &scopeStack{
		defaultSchema: defaultSchema,
		aliases:       make(map[string]resolvedTable),
		ctes:          make(map[string]bool),
		relations:     make([]resolvedTable, 0),
		lineage:       make(map[string]lineageEntry),
	}
}

func (s *scopeStack) child() *scopeStack {
	child := newScopeStack(s.defaultSchema)
	child.parent = s
	for name := range s.ctes {
		child.ctes[name] = true
		child.lineage[name] = s.lineage[name]
	}
	return child
}

func (s *scopeStack) addAlias(alias, schema, name string) {
	s.aliases[strings.ToLower(alias)] = resolvedTable{schema: schema, name: name}
}

func (s *scopeStack) addCTE(name string) {
	if name != "" {
		s.ctes[strings.ToLower(name)] = true
	}
}

func (s *scopeStack) addRelation(schema, name string) {
	s.relations = append(s.relations, resolvedTable{schema: schema, name: name})
}

func (s *scopeStack) addLineage(name string, outputs []selectOutput, aliases []ast.CIStr) {
	entry := make(lineageEntry)
	for i, out := range outputs {
		key := out.name
		if i < len(aliases) {
			key = aliases[i].L
		}
		if _, duplicate := entry[key]; duplicate {
			entry[key] = nil
		} else {
			// A known constant has an empty source list. Nil means unresolved.
			entry[key] = append([]OperandColumnRef{}, out.sources...)
		}
	}
	s.lineage[name] = entry
}

func (s *scopeStack) sources(table resolvedTable, column string) []OperandColumnRef {
	if table.name == "" {
		return nil
	}
	if table.schema == "" {
		if entry, ok := s.lineage[table.name]; ok {
			return entry[column]
		}
	}
	return []OperandColumnRef{{Schema: table.schema, Table: table.name, Column: column}}
}

func (s *scopeStack) columnSources(name *ast.ColumnName) []OperandColumnRef {
	for scope := s; scope != nil; scope = scope.parent {
		if name.Table.L == "" {
			switch len(scope.relations) {
			case 0:
				continue
			case 1:
				return scope.sources(scope.relations[0], name.Name.L)
			default:
				return nil
			}
		}
		if rel, ok := scope.aliases[name.Table.L]; ok && name.Schema.L == "" {
			return scope.sources(rel, name.Name.L)
		}
		for _, rel := range scope.relations {
			if rel.name == name.Table.L && (name.Schema.L == "" || name.Schema.L == rel.schema) {
				return scope.sources(rel, name.Name.L)
			}
		}
	}
	return nil
}
