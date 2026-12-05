package tidbparser

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
	"github.com/pingcap/tidb/pkg/parser/ast"
	"github.com/pingcap/tidb/pkg/parser/format"
	"github.com/pingcap/tidb/pkg/parser/mysql"
	"github.com/pingcap/tidb/pkg/parser/opcode"
	tidbtypes "github.com/pingcap/tidb/pkg/parser/types"
)

func extractCreateTable(stmt *ast.CreateTableStmt, rawSQL string) *spec.DDL {
	ddl := &spec.DDL{
		Operation: spec.DDLOperationCreateTable,
		Table: &spec.Table{
			Schema: stmt.Table.Schema.L,
			Name:   stmt.Table.Name.L,
		},
		Columns:       make([]spec.Column, 0, len(stmt.Cols)),
		Indexes:       make([]spec.Index, 0, len(stmt.Constraints)),
		Constraints:   make([]spec.Constraint, 0),
		Options:       make(map[string]string),
		HasReferTable: stmt.ReferTable != nil,
		HasSelect:     stmt.Select != nil,
		HasPartition:  stmt.Partition != nil,
	}
	if stmt.ReferTable != nil {
		// The LIKE source keeps its as-written qualifier — an unqualified
		// reference resolves under the effective schema (and temp-first
		// binding) downstream.
		ddl.ReferTable = &spec.Table{Schema: stmt.ReferTable.Schema.L, Name: stmt.ReferTable.Name.L}
	}
	if stmt.Select != nil {
		ddl.SelectSources = selectSourceTables(stmt.Select)
	}
	if stmt.Partition != nil {
		ddl.PartitionType = partitionMethodName(stmt.Partition)
		ddl.PartitionNames = partitionMemberNames(stmt.Partition)
		ddl.PartitionDefs = partitionDefsFromAST(stmt.Partition.Definitions)
		ddl.PartitionColumns = partitionColumnNames(stmt.Partition)
		if stmt.Partition.Num > 0 {
			// Keep the raw authored count — the name projection drops
			// counts past the 8192 bound, but the scheme-validity gate
			// still needs the number itself to refuse (1499), not a
			// silently-absent member directory.
			count := stmt.Partition.Num
			ddl.PartitionCount = &count
		}
		if stmt.Partition.Expr != nil {
			facts := expressionFacts(stmt.Partition.Expr)
			ddl.PartitionExpr = &facts
		}
		ddl.Subpartitioned = stmt.Partition.Sub != nil
		for _, def := range stmt.Partition.Definitions {
			if def != nil && len(def.Sub) > 0 {
				ddl.Subpartitioned = true
			}
		}
		if ddl.Subpartitioned {
			// The ignored subaxis conceals the primary member directory —
			// derive it once from an AST copy that clears only Sub (the
			// TiDB-ignored axis) so the bounded normalization can restore
			// primary names without a second parser pass (T20-R4).
			ddl.PartitionPrimaryNames = primaryPartitionMemberNames(stmt.Partition)
		}
	}
	if stmt.IfNotExists {
		ddl.Options["if_not_exists"] = "true"
	}
	switch stmt.TemporaryKeyword {
	case ast.TemporaryLocal:
		ddl.TemporaryScope = spec.TemporaryScopeLocal
	case ast.TemporaryGlobal:
		ddl.TemporaryScope = spec.TemporaryScopeGlobal
		ddl.OnCommitDelete = stmt.OnCommitDelete
	}
	// The AST folds every CHECK declaration's optional [NOT] ENFORCED
	// clause into a bare bool; the element text is the only place the
	// authored clause is still readable. Correlate each comma-split
	// element with the matching Cols/Constraints entry in authored order.
	constraintExplicit, columnExplicit, explicitAttributed := createCheckExplicitFlags(stmt, rawSQL)

	for _, col := range stmt.Cols {
		column := extractColumnForCreate(col)
		ddl.Columns = append(ddl.Columns, column)
		for _, option := range col.Options {
			if option == nil {
				continue
			}
			switch option.Tp {
			case ast.ColumnOptionPrimaryKey:
				pk := &spec.Index{Name: "primary", Kind: spec.IndexKindPrimary, Columns: []string{column.Name}}
				if option.PrimaryKeyTp != ast.PrimaryKeyTypeDefault {
					pk.PrimaryKeyType = strings.ToLower(option.PrimaryKeyTp.String())
				}
				pk.SetKeyParts([]spec.IndexKeyPart{{Ordinal: 1, Kind: spec.IndexKeyPartColumn, Column: column.Name}})
				ddl.PrimaryKey = pk
			case ast.ColumnOptionUniqKey:
				// Model plain column-level UNIQUE as an unnamed unique index on
				// ddl.Indexes (matching table-level UNIQUE (col)). The TiDB-only
				// GLOBAL qualifier stays an unextracted option on the column.
				if option.StrValue != "Global" {
					index := spec.Index{Name: "", Kind: spec.IndexKindUnique, Columns: []string{column.Name}}
					index.SetKeyParts([]spec.IndexKeyPart{{Ordinal: 1, Kind: spec.IndexKeyPartColumn, Column: column.Name}})
					ddl.Indexes = append(ddl.Indexes, index)
				}
			}
		}
	}

	for i, c := range stmt.Constraints {
		switch c.Tp {
		case ast.ConstraintPrimaryKey:
			global, hasPredicate, visibility, primaryKeyType, unmodeled := indexOptionFacts(c.Option)
			pk := &spec.Index{Name: normalizeConstraintName(c), Kind: spec.IndexKindPrimary, Columns: extractIndexColumns(c.Keys), Visibility: visibility, VisibilityExplicit: visibility != "", Global: global, HasPredicate: hasPredicate, PrimaryKeyType: primaryKeyType, UnmodeledOptions: unmodeled}
			pk.SetKeyParts(extractIndexKeyParts(c.Keys))
			ddl.PrimaryKey = pk
		case ast.ConstraintKey, ast.ConstraintIndex, ast.ConstraintUniq, ast.ConstraintUniqKey, ast.ConstraintUniqIndex, ast.ConstraintFulltext:
			global, hasPredicate, visibility, primaryKeyType, unmodeled := indexOptionFacts(c.Option)
			if primaryKeyType != "" {
				// CLUSTERED|NONCLUSTERED is a primary-key-only option; on any
				// other index kind it stays a bounded unmodeled member.
				unmodeled = append(unmodeled, "primary_key_type")
			}
			index := spec.Index{Name: normalizeConstraintName(c), Kind: indexKindForConstraint(c.Tp), Columns: extractIndexColumns(c.Keys), Visibility: visibility, VisibilityExplicit: visibility != "", Global: global, HasPredicate: hasPredicate, UnmodeledOptions: unmodeled}
			index.SetKeyParts(extractIndexKeyParts(c.Keys))
			ddl.Indexes = append(ddl.Indexes, index)
		default:
			member := extractConstraint(c)
			if c.Tp == ast.ConstraintCheck && constraintExplicit[i] {
				member.EnforcedExplicit = true
			}
			ddl.Constraints = append(ddl.Constraints, member)
		}
	}
	// Column-option CHECK(...) declarations land as table-level CHECK
	// members in the catalog — model them as constraint members with the
	// InColumn binding so ordered state and rules see the same object the
	// database stores.
	for colIdx, col := range stmt.Cols {
		if col == nil || col.Name == nil {
			continue
		}
		for _, option := range col.Options {
			if option == nil || option.Tp != ast.ColumnOptionCheck {
				continue
			}
			check := checkConstraintFromColumnOption(option, col.Name.Name.L)
			check.EnforcedExplicit = columnExplicit[colIdx]
			ddl.Constraints = append(ddl.Constraints, check)
		}
	}
	if !explicitAttributed {
		// Element text could not be aligned to the AST members — every
		// declared check keeps its enforcement clause unproven rather than
		// reading false as a proven clause-free declaration.
		for i := range ddl.Constraints {
			if ddl.Constraints[i].Type == "check" {
				ddl.Constraints[i].EnforcedUnproven = true
			}
		}
	}

	normalizeCreatePrimaryKeyNullability(ddl, stmt.Cols)

	extracted, unextracted, ttl := extractTableOptions(stmt.Options, createTableOptionTail(rawSQL))
	for key, value := range extracted {
		ddl.Options[key] = value
		if key == "comment" {
			ddl.Table.Comment = value
		}
		if key == "placement_policy" {
			ddl.PlacementBinding = placementBindingFromValue(value, false)
		}
	}
	ddl.TTL = ttl
	ddl.UnextractedOptions = append(unextracted, partitionOptionNames(stmt.Partition)...)
	if stmt.OnDuplicate != ast.OnDuplicateKeyHandlingError {
		// CREATE TABLE ... IGNORE|REPLACE SELECT carries duplicate-key
		// handling semantics the model does not project.
		ddl.UnextractedOptions = append(ddl.UnextractedOptions, "on_duplicate")
	}
	if len(stmt.SplitIndex) > 0 {
		// SPLIT PRIMARY KEY BETWEEN ... REGIONS is a separate collection beside
		// the option lists; record bounded presence so the clause cannot pass
		// silently. Region bounds and split semantics stay unmodeled.
		ddl.UnextractedOptions = append(ddl.UnextractedOptions, "split_index")
	}

	return ddl
}

// normalizeCreatePrimaryKeyNullability writes the database-implied NOT NULL
// fact onto primary-key members that bind to a declared column. MySQL and
// TiDB mark primary-key members NOT NULL regardless of the written
// nullability clause, so table-level members get the same fact the inline
// PRIMARY KEY option already records in extractColumn — single or composite,
// with key order independent of column order. An explicit NULL declaration
// keeps the conflict visible: the member stays NotNull=false so the existing
// primary-key-not-null rule can report the declaration conflict instead of
// the model silently pretending a legal table. Members that do not bind to a
// declared column (expression parts, unknown names) are left untouched.
func normalizeCreatePrimaryKeyNullability(ddl *spec.DDL, cols []*ast.ColumnDef) {
	if ddl.PrimaryKey == nil {
		return
	}
	members := make(map[string]struct{}, len(ddl.PrimaryKey.Columns))
	for _, name := range ddl.PrimaryKey.Columns {
		members[name] = struct{}{}
	}
	explicitNull := make(map[string]struct{}, len(cols))
	for _, col := range cols {
		if col == nil || col.Name == nil {
			continue
		}
		for _, option := range col.Options {
			if option != nil && option.Tp == ast.ColumnOptionNull {
				explicitNull[col.Name.Name.L] = struct{}{}
				break
			}
		}
	}
	for i := range ddl.Columns {
		column := &ddl.Columns[i]
		if _, ok := members[column.Name]; !ok {
			continue
		}
		if _, conflict := explicitNull[column.Name]; conflict {
			column.NotNull = false
			continue
		}
		column.NotNull = true
	}
}

// selectSourceTables collects the base-table identities a CTAS select
// reads through the shared query-access analyzer — joins, subqueries and
// set operands flattened in discovery order, CTE/derived entries
// excluded, duplicates removed. Schema qualifiers stay as written; the
// effective-schema and temp-first binding happen downstream. The select
// is never executed and its result shape is never inferred.
func selectSourceTables(node ast.ResultSetNode) []spec.Table {
	if node == nil {
		return nil
	}
	facts := analyzeQueryNode(node, newScopeStack(""))
	seen := make(map[spec.Table]struct{}, len(facts.relations))
	sources := make([]spec.Table, 0, len(facts.relations))
	for _, rel := range facts.relations {
		if rel.Kind != "table" {
			continue
		}
		table := spec.Table{Schema: rel.Schema, Name: rel.Name}
		if _, dup := seen[table]; dup {
			continue
		}
		seen[table] = struct{}{}
		sources = append(sources, table)
	}
	return sources
}

func extractDropTable(stmt *ast.DropTableStmt) *spec.DDL {
	operation := spec.DDLOperationDropTable
	if stmt.IsView {
		operation = spec.DDLOperationDropView
	}
	ddl := &spec.DDL{Operation: operation, Options: map[string]string{}}
	if stmt.IfExists {
		ddl.Options["if_exists"] = "true"
	}
	switch stmt.TemporaryKeyword {
	case ast.TemporaryLocal:
		ddl.TemporaryScope = spec.TemporaryScopeLocal
	case ast.TemporaryGlobal:
		ddl.TemporaryScope = spec.TemporaryScopeGlobal
	}
	for _, tableName := range stmt.Tables {
		if tableName == nil {
			continue
		}
		ddl.Targets = append(ddl.Targets, spec.Table{Schema: tableName.Schema.L, Name: tableName.Name.L})
	}
	if len(ddl.Targets) > 0 {
		table := ddl.Targets[0]
		ddl.Table = &table
	}
	if len(stmt.Tables) > 1 {
		ddl.Options["multiple_targets"] = strconv.Itoa(len(stmt.Tables))
	}
	return ddl
}

func extractTruncateTable(stmt *ast.TruncateTableStmt) *spec.DDL {
	ddl := &spec.DDL{Operation: spec.DDLOperationTruncateTable}
	if stmt.Table != nil {
		ddl.Table = &spec.Table{Schema: stmt.Table.Schema.L, Name: stmt.Table.Name.L}
	}
	return ddl
}

// extractSplitRegion normalizes the standalone TiDB SPLIT statement into
// the authored declaration — object, index member, clause variant,
// partition names, and positional value classes. Literal payloads stay
// classified only (issue #102 T23-R8).
func extractSplitRegion(stmt *ast.SplitRegionStmt) *spec.DDL {
	ddl := &spec.DDL{Operation: spec.DDLOperationSplitRegion}
	if stmt.Table != nil {
		ddl.Table = &spec.Table{Schema: stmt.Table.Schema.L, Name: stmt.Table.Name.L}
	}
	decl := &spec.SplitRegionDecl{IndexName: stmt.IndexName.L}
	if stmt.SplitSyntaxOpt != nil {
		decl.HasPartitionClause = stmt.SplitSyntaxOpt.HasPartition
	}
	for _, name := range stmt.PartitionNames {
		decl.PartitionNames = append(decl.PartitionNames, name.L)
	}
	if stmt.SplitOpt != nil {
		if len(stmt.SplitOpt.ValueLists) > 0 {
			decl.Bound.Arities = make([]int, 0, len(stmt.SplitOpt.ValueLists))
			decl.Bound.Values = make([][]spec.SplitBoundValue, 0, len(stmt.SplitOpt.ValueLists))
			for _, values := range stmt.SplitOpt.ValueLists {
				decl.Bound.Arities = append(decl.Bound.Arities, len(values))
				decl.Bound.Values = append(decl.Bound.Values, splitBoundValues(values))
			}
		} else {
			decl.Bound.LowerArity = len(stmt.SplitOpt.Lower)
			decl.Bound.UpperArity = len(stmt.SplitOpt.Upper)
			decl.Bound.Lower = splitBoundValues(stmt.SplitOpt.Lower)
			decl.Bound.Upper = splitBoundValues(stmt.SplitOpt.Upper)
			num := stmt.SplitOpt.Num
			decl.Num = &num
		}
	}
	ddl.SplitRegion = decl
	return ddl
}

// extractCompactTable normalizes `ALTER TABLE ... COMPACT` — replica
// kind plus the authored member names (issue #102 T23-R8).
func extractCompactTable(stmt *ast.CompactTableStmt) *spec.DDL {
	ddl := &spec.DDL{Operation: spec.DDLOperationCompactTable}
	if stmt.Table != nil {
		ddl.Table = &spec.Table{Schema: stmt.Table.Schema.L, Name: stmt.Table.Name.L}
	}
	decl := &spec.CompactTableDecl{ReplicaKind: strings.ToLower(string(stmt.ReplicaKind))}
	if decl.ReplicaKind == "" {
		// The parser leaves ReplicaKind empty on the bare form; upstream
		// treats it as ALL (executor builder requires TIFLASH|ALL).
		decl.ReplicaKind = "all"
	}
	if stmt.PartitionNames != nil {
		decl.PartitionNames = make([]string, 0, len(stmt.PartitionNames))
		for _, name := range stmt.PartitionNames {
			decl.PartitionNames = append(decl.PartitionNames, name.L)
		}
	}
	ddl.CompactTable = decl
	return ddl
}

// splitBoundValues classifies one authored value tuple and keeps the
// foldable 64-bit integer payload the int-handle BETWEEN arm needs
// (issue #102 T23-R9). NULL literal, provably non-numeric string
// literal, plain literal, or a non-literal expression whose foldability
// stays unproven. Parenthesized operands unwrap; a unary ± folds its
// sign into the typed payload. Raw literal text is never retained —
// only the typed domain value.
func splitBoundValues(values []ast.ExprNode) []spec.SplitBoundValue {
	out := make([]spec.SplitBoundValue, 0, len(values))
	for _, expr := range values {
		out = append(out, splitBoundValue(expr))
	}
	return out
}

func splitBoundValue(expr ast.ExprNode) spec.SplitBoundValue {
	if exprIsNullLiteral(expr) {
		return spec.SplitBoundValue{Class: spec.SplitValueNull}
	}
	node := unwrapParenthesesExpr(expr)
	if valueExpr, ok := node.(ast.ValueExpr); ok {
		return splitLiteralBoundValue(valueExpr.GetValue(), false)
	}
	if unary, ok := node.(*ast.UnaryOperationExpr); ok {
		if unary.Op != opcode.Minus && unary.Op != opcode.Plus {
			return spec.SplitBoundValue{Class: spec.SplitValueExpr}
		}
		if inner, ok := unwrapParenthesesExpr(unary.V).(ast.ValueExpr); ok {
			value := inner.GetValue()
			// A unary sign folds only onto a numeric operand — -'abc'
			// upstream evaluates to a number through the expression
			// evaluator, a foldability this model does not simulate.
			if s, isString := value.(string); isString && !splitNumericString(s) {
				return spec.SplitBoundValue{Class: spec.SplitValueExpr}
			}
			return splitLiteralBoundValue(value, unary.Op == opcode.Minus)
		}
	}
	return spec.SplitBoundValue{Class: spec.SplitValueExpr}
}

// splitLiteralBoundValue maps one literal payload to its typed bound
// value. Integer-family payloads carry the 64-bit domain value; numeric
// but non-integer payloads (floats, decimals, numeric non-integer
// strings) stay payload-free — their upstream member-type conversion is
// not modeled.
func splitLiteralBoundValue(value any, negate bool) spec.SplitBoundValue {
	switch v := value.(type) {
	case int64:
		if negate {
			if v == math.MinInt64 {
				// -(MinInt64) is +2^63 — an unsigned payload.
				return spec.SplitBoundValue{Class: spec.SplitValueLiteral, Int: spec.SplitIntUnsigned, Uint64: 1 << 63}
			}
			v = -v
		}
		return spec.SplitBoundValue{Class: spec.SplitValueLiteral, Int: spec.SplitIntSigned, Int64: v}
	case uint64:
		if negate {
			if v > uint64(math.MaxInt64)+1 {
				return spec.SplitBoundValue{Class: spec.SplitValueLiteral}
			}
			return spec.SplitBoundValue{Class: spec.SplitValueLiteral, Int: spec.SplitIntSigned, Int64: -int64(v)}
		}
		return spec.SplitBoundValue{Class: spec.SplitValueLiteral, Int: spec.SplitIntUnsigned, Uint64: v}
	case string:
		if !splitNumericString(v) {
			return spec.SplitBoundValue{Class: spec.SplitValueNonNumeric}
		}
		return splitNumericStringBoundValue(v, negate)
	}
	return spec.SplitBoundValue{Class: spec.SplitValueLiteral}
}

// splitNumericStringBoundValue folds an integer-parseable string
// literal into the typed payload; a numeric but non-integer string
// keeps the literal class without a payload.
func splitNumericStringBoundValue(value string, negate bool) spec.SplitBoundValue {
	if i, err := strconv.ParseInt(value, 10, 64); err == nil {
		return splitLiteralBoundValue(i, negate)
	}
	if u, err := strconv.ParseUint(value, 10, 64); err == nil {
		return splitLiteralBoundValue(u, negate)
	}
	return spec.SplitBoundValue{Class: spec.SplitValueLiteral}
}

// splitNumericString reports whether a string literal converts cleanly
// to a number — the boundary between a literal the member-type arm can
// still accept and one upstream refuses on an integer member.
func splitNumericString(value string) bool {
	if value == "" {
		return false
	}
	if _, err := strconv.ParseInt(value, 10, 64); err == nil {
		return true
	}
	if _, err := strconv.ParseUint(value, 10, 64); err == nil {
		return true
	}
	if _, err := strconv.ParseFloat(value, 64); err == nil {
		return true
	}
	return false
}

// declaredTypeRestoreFlags renders the five declared-parameter types with a
// lowercase keyword, single-quoted re-escaped members, and sentinel-faithful
// precision/scale — never the formatted layer's substituted defaults.
const declaredTypeRestoreFlags = format.RestoreStringSingleQuotes |
	format.RestoreStringEscapeBackslash |
	format.RestoreKeyWordLowercase |
	format.RestoreNameBackQuotes

// declaredColumnType renders column types for spec.Column.Type. DECIMAL,
// FLOAT, DOUBLE, ENUM, and SET go through FieldType.Restore: it writes the
// declared (flen[,decimal]) span from the sentinels — preserving DECIMAL(12)
// vs DECIMAL(12,0) vs bare DECIMAL and the explicit (M,0) scale String()
// elides — and writes ENUM/SET members byte-exact so keyword normalization
// can never fold member case or content. Every other type keeps the existing
// lowercase String() text (int(11), bigint(20) unsigned, charset facts).
func declaredColumnType(tp *tidbtypes.FieldType) string {
	switch tp.GetType() {
	case mysql.TypeNewDecimal, mysql.TypeFloat, mysql.TypeDouble,
		mysql.TypeEnum, mysql.TypeSet:
		var text strings.Builder
		if err := tp.Restore(format.NewRestoreCtx(declaredTypeRestoreFlags, &text)); err == nil {
			return text.String()
		}
	}
	return strings.ToLower(tp.String())
}

func extractColumn(col *ast.ColumnDef) spec.Column {
	return extractColumnWithInlineUnique(col, false)
}

func extractColumnForCreate(col *ast.ColumnDef) spec.Column {
	return extractColumnWithInlineUnique(col, true)
}

func extractColumnWithInlineUnique(col *ast.ColumnDef, modelInlineUnique bool) spec.Column {
	column := spec.Column{Name: col.Name.Name.L, Type: declaredColumnType(col.Tp), Length: col.Tp.GetFlen(), Unsigned: mysql.HasUnsignedFlag(col.Tp.GetFlag())}
	// A complete column declaration that omits VISIBLE/INVISIBLE is
	// effective-visible; an explicit attribute only arrives through the
	// supplement, which also sets VisibilityExplicit.
	column.Visibility = spec.ColumnVisibilityVisible
	if tidbtypes.HasCharset(col.Tp) {
		column.Charset = strings.ToLower(col.Tp.GetCharset())
		column.Collation = strings.ToLower(col.Tp.GetCollate())
	}
	for _, option := range col.Options {
		if option == nil {
			continue
		}
		switch option.Tp {
		case ast.ColumnOptionCollate:
			column.Collation = strings.ToLower(option.StrValue)
		case ast.ColumnOptionComment:
			column.Comment = decodedStringValue(option.Expr)
		case ast.ColumnOptionNotNull:
			column.NotNull = true
		case ast.ColumnOptionPrimaryKey:
			column.NotNull = true
			if option.StrValue == "Global" {
				column.UnextractedOptions = append(column.UnextractedOptions, "primary_key_global")
			}
			// Inline PRIMARY KEY CLUSTERED|NONCLUSTERED is modeled on the
			// primary-key index's PrimaryKeyType member, not a column gap.
		case ast.ColumnOptionAutoIncrement:
			column.AutoIncrement = true
		case ast.ColumnOptionDefaultValue:
			applyDefaultOptionFacts(&column, option.Expr)
		case ast.ColumnOptionGenerated:
			// The generated attribute is a modeled T07 fact, not an
			// unextracted option. Omitted storage means effective VIRTUAL —
			// the AST never proves the VIRTUAL keyword was written.
			storage := spec.GeneratedStorageVirtual
			if option.Stored {
				storage = spec.GeneratedStorageStored
			}
			column.Generated = &spec.GeneratedColumn{Storage: storage}
			if option.Expr != nil {
				column.Generated.Expression = expressionFacts(option.Expr)
			}
		case ast.ColumnOptionOnUpdate:
			column.OnUpdateCurrentTimestamp = exprIsCurrentTimestamp(option.Expr)
		case ast.ColumnOptionAutoRandom:
			column.AutoRandom = true
			// Authored bit arguments are modeled facts; the parser's
			// UnspecifiedLength sentinel marks an unwritten argument whose
			// value upstream normalizes to its default, so nil stays the
			// honest "not authored" answer (owner T23).
			if shard := int64(option.AutoRandOpt.ShardBits); shard != tidbtypes.UnspecifiedLength {
				column.AutoRandomShardBits = &shard
			}
			if rangeBits := int64(option.AutoRandOpt.RangeBits); rangeBits != tidbtypes.UnspecifiedLength {
				column.AutoRandomRangeBits = &rangeBits
			}
		case ast.ColumnOptionUniqKey:
			// In CREATE TABLE (modelInlineUnique=true), plain column-level
			// UNIQUE is promoted to an unnamed unique index on ddl.Indexes.
			// In ALTER TABLE column paths (modelInlineUnique=false), keep it as
			// an unextracted option so coverage remains fail-closed until
			// modeled there too. TiDB UNIQUE GLOBAL always stays unextracted.
			if option.StrValue == "Global" {
				column.UnextractedOptions = append(column.UnextractedOptions, "unique_global")
			} else if !modelInlineUnique {
				column.UnextractedOptions = append(column.UnextractedOptions, "unique")
			}
		case ast.ColumnOptionNull:
			// NULL is the default nullability — a no-op marker, not a gap.
		case ast.ColumnOptionCheck:
			// Modeled as an InColumn CHECK member on the constraint
			// collection — no longer an unextracted option.
		default:
			column.UnextractedOptions = append(column.UnextractedOptions, columnOptionName(option.Tp))
		}
	}
	return column
}

// columnOptionName maps a parsed ColumnOption type to a stable bounded feature
// name used in unextracted column-option evidence; unmapped future types
// synthesize a fail-closed name like tableOptionName.
func columnOptionName(tp ast.ColumnOptionType) string {
	switch tp {
	case ast.ColumnOptionFulltext:
		return "fulltext"
	case ast.ColumnOptionGenerated:
		return "generated"
	case ast.ColumnOptionReference:
		return "reference"
	case ast.ColumnOptionCheck:
		return "check"
	case ast.ColumnOptionColumnFormat:
		return "column_format"
	case ast.ColumnOptionStorage:
		return "storage"
	case ast.ColumnOptionAutoRandom:
		return "auto_random"
	case ast.ColumnOptionSecondaryEngineAttribute:
		return "secondary_engine_attribute"
	default:
		return fmt.Sprintf("column_option_%d", int(tp))
	}
}

// applyDefaultOptionFacts records one default option on the column: the
// literal/NULL/temporal fields keep their existing contract, while a
// non-literal default becomes the structural expression-default fact. The
// authored paren wrapper is preserved separately: TiDB's create-side parens
// grammar accepts only a bare call, and both products require parens for
// non-literal ALTER SET DEFAULT — presence is syntax, not value evidence.
func applyDefaultOptionFacts(column *spec.Column, expr ast.ExprNode) {
	column.HasDefault = true
	if _, ok := expr.(*ast.ParenthesesExpr); ok {
		column.DefaultParenthesized = true
	}
	column.DefaultIsNull = exprIsNullLiteral(expr)
	if column.DefaultIsNull {
		column.DefaultValue = "NULL"
	} else {
		column.DefaultValue = normalizedExprText(expr)
	}
	column.DefaultIsCurrentTimestamp = exprIsCurrentTimestamp(expr)
	column.DefaultLiteral = defaultLiteralFacts(expr)
	if !exprIsLiteralValue(expr) && !column.DefaultIsCurrentTimestamp {
		// A non-literal default is an expression default; the fact is
		// structural (never evaluated) and keeps the literal/default
		// distinction in HasDefault/DefaultValue untouched.
		facts := expressionFacts(expr)
		column.DefaultExpression = &facts
	}
}

func extractCreateIndex(stmt *ast.CreateIndexStmt) *spec.DDL {
	kind := spec.IndexKindSecondary
	switch stmt.KeyType {
	case ast.IndexKeyTypeUnique:
		kind = spec.IndexKindUnique
	case ast.IndexKeyTypeFulltext:
		kind = spec.IndexKindFulltext
	case ast.IndexKeyTypeSpatial:
		kind = spec.IndexKindSpatial
	case ast.IndexKeyTypeVector:
		kind = spec.IndexKindVector
	case ast.IndexKeyTypeColumnar:
		kind = spec.IndexKindColumnar
	}
	indexName := stmt.IndexName
	columns := extractIndexColumns(stmt.IndexPartSpecifications)
	indexGlobal, hasPredicate, visibility, primaryKeyType, unmodeled := indexOptionFacts(stmt.IndexOption)
	if primaryKeyType != "" {
		unmodeled = append(unmodeled, "primary_key_type")
	}
	var unextracted []string
	if stmt.LockAlg != nil {
		// CREATE INDEX ... ALGORITHM=/LOCK= is real MySQL syntax the model does
		// not carry; record bounded presence rather than the clause values.
		unextracted = append(unextracted, "lock_algorithm")
	}
	definition := &spec.Index{Name: indexName, Kind: kind, Columns: columns, Visibility: visibility, VisibilityExplicit: visibility != "", Global: indexGlobal, HasPredicate: hasPredicate, UnmodeledOptions: unmodeled}
	definition.SetKeyParts(extractIndexKeyParts(stmt.IndexPartSpecifications))
	alter := spec.Alter{
		Action: "create_index",
		Index:  &spec.AlterIndex{Definition: definition},
	}
	if stmt.IfNotExists {
		// Parsed conditional marker — the audit model records the flag and
		// gates conditional post-state on it regardless of server support.
		alter.Options = map[string]string{"if_not_exists": "true"}
	}
	return &spec.DDL{
		Operation:          spec.DDLOperationCreateIndex,
		Table:              &spec.Table{Name: stmt.Table.Name.L, Schema: stmt.Table.Schema.L},
		UnextractedOptions: unextracted,
		Alter:              []spec.Alter{alter},
	}
}

func extractDropIndex(stmt *ast.DropIndexStmt) *spec.DDL {
	var unextracted []string
	if stmt.LockAlg != nil {
		unextracted = append(unextracted, "lock_algorithm")
	}
	if stmt.IsHypo {
		// DROP HYPO INDEX removes a TiDB hypothetical index — distinct from
		// ordinary DROP INDEX.
		unextracted = append(unextracted, "hypo_index")
	}
	alter := spec.Alter{
		Action: "drop_index",
		Index:  &spec.AlterIndex{OldName: stmt.IndexName},
	}
	if stmt.IfExists {
		alter.Options = map[string]string{"if_exists": "true"}
	}
	return &spec.DDL{
		Operation:          spec.DDLOperationDropIndex,
		Table:              &spec.Table{Name: stmt.Table.Name.L, Schema: stmt.Table.Schema.L},
		UnextractedOptions: unextracted,
		Alter:              []spec.Alter{alter},
	}
}

func extractRenameTable(stmt *ast.RenameTableStmt) *spec.DDL {
	if len(stmt.TableToTables) == 0 {
		return &spec.DDL{Operation: spec.DDLOperationRenameTable}
	}
	first := stmt.TableToTables[0]
	alters := make([]spec.Alter, 0, len(stmt.TableToTables))
	targets := make([]spec.Table, 0, len(stmt.TableToTables)*2)
	for _, tt := range stmt.TableToTables {
		a := spec.Alter{Action: "rename_table", Options: map[string]string{}}
		if tt.OldTable != nil {
			a.Options["old_table"] = tt.OldTable.Name.L
			if tt.OldTable.Schema.L != "" {
				a.Options["old_schema"] = tt.OldTable.Schema.L
			}
			targets = append(targets, spec.Table{Schema: tt.OldTable.Schema.L, Name: tt.OldTable.Name.L})
		}
		if tt.NewTable != nil {
			a.Options["new_table"] = tt.NewTable.Name.L
			if tt.NewTable.Schema.L != "" {
				a.Options["new_schema"] = tt.NewTable.Schema.L
			}
			// The destination keeps its as-written qualifier: an unqualified
			// destination resolves to the current schema downstream, not the
			// source table's schema.
			targets = append(targets, spec.Table{Schema: tt.NewTable.Schema.L, Name: tt.NewTable.Name.L})
		}
		alters = append(alters, a)
	}
	table := &spec.Table{}
	if first.OldTable != nil {
		table = &spec.Table{Name: first.OldTable.Name.L, Schema: first.OldTable.Schema.L}
	}
	return &spec.DDL{
		Operation: spec.DDLOperationRenameTable,
		Table:     table,
		Targets:   targets,
		Alter:     alters,
	}
}

func constraintProducesIndex(tp ast.ConstraintType) bool {
	switch tp {
	case ast.ConstraintPrimaryKey, ast.ConstraintKey, ast.ConstraintIndex, ast.ConstraintUniq, ast.ConstraintUniqKey, ast.ConstraintUniqIndex, ast.ConstraintFulltext:
		return true
	default:
		return false
	}
}

// exprIsNullLiteral reports whether expr is the SQL NULL literal, recognized
// from the typed datum, never from rendered text. A param marker embeds a
// ValueExpr whose datum also reports a nil value, so markers are excluded
// first; absent nodes and non-literal expressions (functions, variables,
// parameters, arithmetic) are never NULL literals. The pinned parser driver's
// NULL datum returns nil from GetValue, which is the typed fact this check
// relies on.
func exprIsNullLiteral(expr ast.ExprNode) bool {
	if expr == nil {
		return false
	}
	if _, marker := expr.(ast.ParamMarkerExpr); marker {
		return false
	}
	valueExpr, ok := expr.(ast.ValueExpr)
	if !ok {
		return false
	}
	return valueExpr.GetValue() == nil
}

// decodedStringValue returns the parser-decoded string content of a literal
// expression — no SQL quoting, no re-escaping, no trimming. Non-string or
// non-literal expressions (including nil) yield ""; they never become
// comment content through fmt.Sprint.
func decodedStringValue(expr ast.ExprNode) string {
	if valueExpr, ok := expr.(ast.ValueExpr); ok {
		if value, ok := valueExpr.GetValue().(string); ok {
			return value
		}
	}
	return ""
}

func normalizedExprText(expr ast.ExprNode) string {
	if expr == nil {
		return ""
	}
	if valueExpr, ok := expr.(ast.ValueExpr); ok {
		switch value := valueExpr.GetValue().(type) {
		case string:
			return fmt.Sprintf("'%s'", value)
		default:
			return fmt.Sprint(value)
		}
	}
	return strings.TrimSpace(expr.Text())
}

// defaultLiteralFacts decodes the comparable literal identity from the
// typed AST, the same node exprIsLiteralValue classifies: parens unwrap,
// and a unary ± integer keeps its sign as provable digits. String values
// are decoded bytes (never the re-quoted display text), integers decode to
// canonical digits. Every other shape — floats, decimals, bit/hex/byte
// literals, NULLs, and non-literal expressions — returns nil: an unproven
// identity, not a fabricated value or a coercion guess.
func defaultLiteralFacts(expr ast.ExprNode) *spec.LiteralDefaultFacts {
	switch node := unwrapParenthesesExpr(expr).(type) {
	case ast.ValueExpr:
		switch value := node.GetValue().(type) {
		case string:
			return &spec.LiteralDefaultFacts{Kind: spec.LiteralDefaultString, Value: value}
		case int64:
			return &spec.LiteralDefaultFacts{Kind: spec.LiteralDefaultNumeric, Value: strconv.FormatInt(value, 10)}
		case uint64:
			return &spec.LiteralDefaultFacts{Kind: spec.LiteralDefaultNumeric, Value: strconv.FormatUint(value, 10)}
		}
	case *ast.UnaryOperationExpr:
		if inner, ok := unwrapParenthesesExpr(node.V).(ast.ValueExpr); ok {
			switch value := inner.GetValue().(type) {
			case int64:
				if node.Op == opcode.Minus {
					return &spec.LiteralDefaultFacts{Kind: spec.LiteralDefaultNumeric, Value: strconv.FormatInt(-value, 10)}
				}
				if node.Op == opcode.Plus {
					return &spec.LiteralDefaultFacts{Kind: spec.LiteralDefaultNumeric, Value: strconv.FormatInt(value, 10)}
				}
			case uint64:
				if node.Op == opcode.Plus {
					return &spec.LiteralDefaultFacts{Kind: spec.LiteralDefaultNumeric, Value: strconv.FormatUint(value, 10)}
				}
			}
		}
	}
	return nil
}

func exprIsCurrentTimestamp(expr ast.ExprNode) bool {
	if expr == nil {
		return false
	}
	if funcCall, ok := expr.(*ast.FuncCallExpr); ok {
		return funcCall.FnName.L == ast.CurrentTimestamp
	}
	return strings.EqualFold(normalizedExprText(expr), "current_timestamp")
}

func extractIndexColumns(parts []*ast.IndexPartSpecification) []string {
	columns := make([]string, 0, len(parts))
	for _, part := range parts {
		if part == nil || part.Column == nil {
			continue
		}
		columns = append(columns, part.Column.Name.L)
	}
	return columns
}

// extractIndexKeyParts builds the member-level key-part list: each parsed
// part keeps its ordinal position, its column or expression identity, the
// explicitly written prefix length (including zero), the declared sort
// direction, and the multi-valued CAST(… AS … ARRAY) mark. Expression
// parts carry the shared structured facts so governance can tell
// (a+b) from (a*b) and read column dependencies without re-parsing.
func extractIndexKeyParts(parts []*ast.IndexPartSpecification) []spec.IndexKeyPart {
	keyParts := make([]spec.IndexKeyPart, 0, len(parts))
	for i, part := range parts {
		if part == nil {
			keyParts = append(keyParts, spec.IndexKeyPart{Ordinal: i + 1, Kind: spec.IndexKeyPartUnmodeled})
			continue
		}
		keyPart := spec.IndexKeyPart{Ordinal: i + 1, Descending: part.Desc}
		switch {
		case part.Expr != nil || part.Column == nil:
			keyPart.Kind = spec.IndexKeyPartExpression
			if part.Expr != nil {
				facts := expressionFacts(part.Expr)
				keyPart.Expression = &facts
				if cast, ok := part.Expr.(*ast.FuncCastExpr); ok && cast.Tp != nil && cast.Tp.IsArray() {
					keyPart.MultiValued = true
					keyPart.MultiValuedCastType, keyPart.MultiValuedCastLengthSet = MultiValuedCastFacts(cast)
				}
			}
		default:
			keyPart.Kind = spec.IndexKeyPartColumn
			keyPart.Column = part.Column.Name.L
			// OptFieldLen stores UnspecifiedLength (-1) when no prefix is
			// given; any other value is an explicitly written length,
			// including zero.
			if part.Length != tidbtypes.UnspecifiedLength {
				length := part.Length
				keyPart.PrefixLength = &length
			}
		}
		keyParts = append(keyParts, keyPart)
	}
	return keyParts
}

// partitionOptionNames returns bounded option names found on CREATE TABLE
// partition and sub-partition definitions. Those nested lists are separate
// from the top-level table options the normalized model already tracks, so a
// nested PLACEMENT POLICY or ENGINE binding would otherwise vanish entirely.
// Names are deduplicated: the gap is per option family, not per occurrence.
func partitionOptionNames(partition *ast.PartitionOptions) []string {
	if partition == nil {
		return nil
	}
	seen := make(map[string]bool)
	names := make([]string, 0)
	appendOption := func(option *ast.TableOption) {
		if option == nil {
			return
		}
		name := tableOptionName(option.Tp)
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	for _, definition := range partition.Definitions {
		if definition == nil {
			continue
		}
		for _, option := range definition.Options {
			appendOption(option)
		}
		for _, sub := range definition.Sub {
			if sub == nil {
				continue
			}
			for _, option := range sub.Options {
				appendOption(option)
			}
		}
	}
	if len(partition.UpdateIndexes) > 0 && !seen["partition_update_indexes"] {
		names = append(names, "partition_update_indexes")
	}
	return names
}

// partitionMethodName normalizes the declared partition method to the
// bounded type vocabulary the partition applicability rules consume:
// `range`, `list`, `hash`, `key`, `linear hash`, `linear key`,
// `range columns`, `list columns` (the columns form is expressed by
// ColumnNames on the RANGE/LIST types; LINEAR applies to HASH/KEY).
// The classification lives in partitionMethodKind so subpartition method
// nodes share it.
func partitionMethodName(partition *ast.PartitionOptions) string {
	return partitionMethodKind(&partition.PartitionMethod)
}

// maxPartitionMembers is the native member bound (MySQL refuses more than
// 8192 partitions including subpartitions with error 1499 — probed on
// 8.0.46). Implicit `PARTITIONS n` expansion never enumerates past it: an
// over-bound declaration produces no member proof at all rather than an
// uncontrolled allocation or a truncated list.
const maxPartitionMembers = 8192

// primaryPartitionMemberNames derives the primary member names a
// concealed subpartitioning axis withheld — an AST copy with every Sub
// axis cleared feeds the shared name projection, so interval/count
// refusal logic stays identical. Only called when a subaxis marker is
// present (T20-R4).
func primaryPartitionMemberNames(partition *ast.PartitionOptions) []string {
	if partition == nil {
		return nil
	}
	primary := *partition
	primary.Sub = nil
	primary.Definitions = make([]*ast.PartitionDefinition, len(partition.Definitions))
	for i, def := range partition.Definitions {
		if def == nil {
			continue
		}
		copied := *def
		copied.Sub = nil
		primary.Definitions[i] = &copied
	}
	return partitionMemberNames(&primary)
}

// partitionMemberNames returns the declared partition member names in
// declaration order, or nil when the declaration cannot project a complete
// member set: a subpartitioned table's top-level list is not the member
// space (leaf names live in the subpartition catalog), a RANGE INTERVAL
// declaration materializes generated names the model never evaluates, and
// a PARTITIONS n above the native bound refuses enumeration. nil means
// "unobserved" — never a complete-empty claim. `PARTITIONS n` without
// definitions assigns implicit names p0..p(n-1) on both products — the
// published set names them rather than staying silent.
func partitionMemberNames(partition *ast.PartitionOptions) []string {
	if partition.Sub != nil {
		return nil
	}
	if partition.Interval != nil {
		return nil
	}
	if len(partition.Definitions) > 0 {
		for _, definition := range partition.Definitions {
			if definition != nil && len(definition.Sub) > 0 {
				return nil
			}
		}
		names := make([]string, 0, len(partition.Definitions))
		for _, definition := range partition.Definitions {
			if definition == nil {
				continue
			}
			names = append(names, definition.Name.L)
		}
		return names
	}
	if partition.Num == 0 || partition.Num > maxPartitionMembers {
		return nil
	}
	names := make([]string, 0, int(partition.Num))
	for i := uint64(0); i < partition.Num; i++ {
		names = append(names, fmt.Sprintf("p%d", i))
	}
	return names
}

// extractConstraint normalizes a non-index table constraint, preserving the
// reference target of foreign keys and counting any parsed key-part or
// reference-option facts the normalized model cannot keep.
func extractConstraint(c *ast.Constraint) spec.Constraint {
	constraint := spec.Constraint{
		Type:           constraintTypeName(c.Tp),
		Name:           normalizeConstraintName(c),
		Columns:        extractIndexColumns(c.Keys),
		UnmodeledParts: countUnmodeledIndexParts(c.Keys),
	}
	if c.Tp == ast.ConstraintCheck {
		// The AST stores the declared enforcement direction on
		// Constraint.Enforced; the grammar defaults it true when the
		// keywords are absent, so the AST cannot distinguish "ENFORCED"
		// from undeclared — both produce the same native state anyway.
		constraint.Enforced = checkEnforcedName(c.Enforced)
		if c.Expr != nil {
			facts := expressionFacts(c.Expr)
			constraint.Expression = &facts
			for _, ref := range facts.LocalReferences() {
				constraint.Columns = append(constraint.Columns, ref.Name)
			}
		}
		constraint.InColumn = c.InColumn
	}
	if c.Refer != nil {
		constraint.ReferencedSchema = c.Refer.Table.Schema.L
		constraint.ReferencedTable = c.Refer.Table.Name.L
		constraint.ReferencedColumns = extractIndexColumns(c.Refer.IndexPartSpecifications)
		constraint.UnmodeledReferencedParts = countUnmodeledIndexParts(c.Refer.IndexPartSpecifications)
		if c.Refer.OnDelete != nil && c.Refer.OnDelete.ReferOpt != ast.ReferOptionNoOption {
			constraint.OnDelete = referOptionName(c.Refer.OnDelete.ReferOpt)
		}
		if c.Refer.OnUpdate != nil && c.Refer.OnUpdate.ReferOpt != ast.ReferOptionNoOption {
			constraint.OnUpdate = referOptionName(c.Refer.OnUpdate.ReferOpt)
		}
		if c.Refer.Match != ast.MatchNone {
			constraint.UnmodeledReferActions++
		}
	}
	return constraint
}

// referOptionName normalizes a parsed referential action to the shared
// lowercase vocabulary; unrecognized options withhold as empty.
func referOptionName(opt ast.ReferOptionType) string {
	switch opt {
	case ast.ReferOptionRestrict:
		return "restrict"
	case ast.ReferOptionCascade:
		return "cascade"
	case ast.ReferOptionSetNull:
		return "set_null"
	case ast.ReferOptionNoAction:
		return "no_action"
	case ast.ReferOptionSetDefault:
		return "set_default"
	default:
		return ""
	}
}

// countUnmodeledIndexParts counts key parts that carry any fact beyond a plain
// column reference. It is used for constraint key lists — foreign-key local and
// referenced parts — where the normalized model keeps only column names.
func countUnmodeledIndexParts(parts []*ast.IndexPartSpecification) int {
	count := 0
	for _, part := range parts {
		if part == nil {
			continue
		}
		if part.Expr != nil || part.Column == nil || (part.Column != nil && part.Length != tidbtypes.UnspecifiedLength) || part.Desc {
			count++
		}
	}
	return count
}

// indexOptionFacts splits a parsed IndexOption into the members the normalized
// model keeps (GLOBAL, partial-index WHERE predicate, the VISIBLE|INVISIBLE
// attribute) and bounded names for the members it does not. Only names
// travel downstream — option values, comments, and predicate expressions
// stay out of the audit model.
func indexOptionFacts(option *ast.IndexOption) (global, hasPredicate bool, visibility, primaryKeyType string, unmodeled []string) {
	if option == nil {
		return false, false, "", "", nil
	}
	global = option.Global
	hasPredicate = option.Condition != nil
	if option.Comment != "" {
		unmodeled = append(unmodeled, "comment")
	}
	if option.KeyBlockSize != 0 {
		unmodeled = append(unmodeled, "key_block_size")
	}
	if option.Tp != ast.IndexTypeInvalid {
		unmodeled = append(unmodeled, "index_type")
	}
	if option.ParserName.L != "" {
		unmodeled = append(unmodeled, "with_parser")
	}
	switch option.Visibility {
	case ast.IndexVisibilityVisible:
		visibility = spec.ColumnVisibilityVisible
	case ast.IndexVisibilityInvisible:
		visibility = spec.ColumnVisibilityInvisible
	}
	if option.PrimaryKeyTp != ast.PrimaryKeyTypeDefault {
		primaryKeyType = strings.ToLower(option.PrimaryKeyTp.String())
	}
	if option.SplitOpt != nil {
		unmodeled = append(unmodeled, "split_opt")
	}
	if option.SecondaryEngineAttr != "" {
		unmodeled = append(unmodeled, "secondary_engine_attr")
	}
	if option.AddColumnarReplicaOnDemand != 0 {
		unmodeled = append(unmodeled, "columnar_replica")
	}
	return global, hasPredicate, visibility, primaryKeyType, unmodeled
}

func indexKindForConstraint(tp ast.ConstraintType) spec.IndexKind {
	switch tp {
	case ast.ConstraintPrimaryKey:
		return spec.IndexKindPrimary
	case ast.ConstraintUniq, ast.ConstraintUniqKey, ast.ConstraintUniqIndex:
		return spec.IndexKindUnique
	case ast.ConstraintFulltext:
		return spec.IndexKindFulltext
	case ast.ConstraintKey, ast.ConstraintIndex:
		return spec.IndexKindSecondary
	default:
		return spec.IndexKindUnknown
	}
}

func normalizeConstraintName(c *ast.Constraint) string {
	if c.Name != "" {
		return strings.ToLower(c.Name)
	}
	if c.Tp == ast.ConstraintPrimaryKey {
		return "primary"
	}
	return ""
}

func constraintTypeName(tp ast.ConstraintType) string {
	switch tp {
	case ast.ConstraintPrimaryKey:
		return "primary"
	case ast.ConstraintKey:
		return "key"
	case ast.ConstraintIndex:
		return "index"
	case ast.ConstraintUniq, ast.ConstraintUniqKey, ast.ConstraintUniqIndex:
		return "unique"
	case ast.ConstraintForeignKey:
		return "foreign_key"
	case ast.ConstraintCheck:
		return "check"
	case ast.ConstraintVector:
		return "vector"
	case ast.ConstraintColumnar:
		return "columnar"
	default:
		return fmt.Sprintf("constraint_%d", tp)
	}
}
