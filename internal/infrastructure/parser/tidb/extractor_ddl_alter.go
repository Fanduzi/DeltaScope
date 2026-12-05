package tidbparser

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
	"github.com/pingcap/tidb/pkg/parser/ast"
	"github.com/pingcap/tidb/pkg/parser/format"
)

func extractAlterTable(stmt *ast.AlterTableStmt, rawSQL string) *spec.DDL {
	ddl := &spec.DDL{Operation: spec.DDLOperationAlterTable, Table: &spec.Table{Schema: stmt.Table.Schema.L, Name: stmt.Table.Name.L}, Alter: make([]spec.Alter, 0, len(stmt.Specs))}
	clauses := splitAlterTableClauses(rawSQL)
	for index, s := range stmt.Specs {
		clause := ""
		if len(clauses) == len(stmt.Specs) {
			clause = clauses[index]
		}
		// An unattributed clause must not borrow the whole statement:
		// copying rawSQL would stamp this action with another action's
		// CHECK/CONSTRAINT spelling and enforcement facts. An empty clause
		// keeps the spelling unproven and marks check members unproven
		// instead of reading them as clause-free declarations.
		alts := extractAlterSpecs(s, clause)
		if clause == "" {
			for altIdx := range alts {
				if alts[altIdx].Constraint != nil && alts[altIdx].Constraint.Type == "check" {
					alts[altIdx].Constraint.EnforcedUnproven = true
				}
				for memberIdx := range alts[altIdx].Constraints {
					if alts[altIdx].Constraints[memberIdx].Type == "check" {
						alts[altIdx].Constraints[memberIdx].EnforcedUnproven = true
					}
				}
			}
		}
		ddl.Alter = append(ddl.Alter, alts...)
		if s.Tp == ast.AlterTableRenameTable && s.NewTable != nil {
			// The destination keeps its as-written qualifier: an unqualified
			// RENAME TO target resolves to the current schema downstream, not
			// the altered table's schema.
			ddl.Targets = append(ddl.Targets, spec.Table{Schema: s.NewTable.Schema.L, Name: s.NewTable.Name.L})
		}
		if s.Tp == ast.AlterTableExchangePartition && s.NewTable != nil {
			// The exchanged counterpart is an existing table identity, not a
			// new name — EXCHANGE moves rows between it and the partition, so
			// both sides must be governed and metadata-visible.
			ddl.Targets = append(ddl.Targets, spec.Table{Schema: s.NewTable.Schema.L, Name: s.NewTable.Name.L})
		}
	}
	if len(ddl.Targets) > 0 {
		ddl.Targets = append([]spec.Table{*ddl.Table}, ddl.Targets...)
	}
	return ddl
}

func extractAlterSpecs(specification *ast.AlterTableSpec, clause string) []spec.Alter {
	if specification.Tp == ast.AlterTableAddColumns {
		alters := make([]spec.Alter, 0, len(specification.NewColumns)+len(specification.NewConstraints))
		// A position clause on a parenthesized multi-column list applies to
		// the whole spec, not to one column — no per-column position can be
		// attributed, so the clause is recorded as an unextracted option
		// instead of duplicating it onto every emitted action.
		specLevelPosition := len(specification.NewColumns) > 1 && hasColumnPositionClause(specification)
		for _, column := range specification.NewColumns {
			if column == nil {
				continue
			}
			alter := spec.Alter{Action: alterActionName(specification.Tp), Name: column.Name.Name.L, Column: alterColumnFromColumnDef(column)}
			for _, option := range column.Options {
				if option == nil || option.Tp != ast.ColumnOptionCheck {
					continue
				}
				check := checkConstraintFromColumnOption(option, column.Name.Name.L)
				check.EnforcedExplicit = clauseDeclaresEnforced(clause)
				alter.Constraints = append(alter.Constraints, check)
			}
			if specLevelPosition {
				if len(alters) == 0 {
					alter.UnextractedOptions = append(alter.UnextractedOptions, "column_position")
				}
			} else {
				alter.HasColumnPosition = hasColumnPositionClause(specification)
				alter.Position = extractAlterPosition(specification)
			}
			markAlterExistenceClauses(specification, &alter)
			alters = append(alters, alter)
		}
		// Constraints inside ADD (..., <constraint>) carry the same payload as
		// standalone ADD <constraint> clauses. The AST does not record a
		// CONSTRAINT keyword inside the list, so index kinds take the bare-form
		// action (add_index) and PK/FK/CHECK take add_constraint.
		for _, constraint := range specification.NewConstraints {
			if constraint == nil {
				continue
			}
			// Pass an empty clause: alterActionNameForSpec derives the action
			// from constraint type only. The parent clause text (e.g. a column
			// comment containing "ADD CONSTRAINT") must not leak into a
			// sibling constraint's action name. The parenthesized element
			// text is not split, so an authored ENFORCED clause anywhere in
			// the shared clause marks the check member — sound at clause
			// scope because the whole statement refuses anyway where the
			// fact decides (MySQL <8.0.16).
			added := extractAlterSpec(&ast.AlterTableSpec{Tp: ast.AlterTableAddConstraint, Constraint: constraint}, "")
			if added.Constraint != nil && added.Constraint.Type == "check" {
				added.Constraint.EnforcedExplicit = clauseDeclaresEnforced(clause)
			}
			alters = append(alters, added)
		}
		if len(alters) > 0 {
			return alters
		}
	}
	return []spec.Alter{extractAlterSpec(specification, clause)}
}

func hasColumnPositionClause(specification *ast.AlterTableSpec) bool {
	return specification.Position != nil && specification.Position.Tp != ast.ColumnPositionNone
}

func extractAlterPosition(specification *ast.AlterTableSpec) *spec.AlterPosition {
	if !hasColumnPositionClause(specification) {
		return nil
	}
	position := &spec.AlterPosition{Kind: "first"}
	if specification.Position.Tp == ast.ColumnPositionAfter {
		position.Kind = "after"
		if specification.Position.RelativeColumn != nil {
			position.After = specification.Position.RelativeColumn.Name.L
		}
	}
	return position
}

func extractAlterSpec(specification *ast.AlterTableSpec, clause string) spec.Alter {
	alter := spec.Alter{Action: alterActionNameForSpec(specification, clause), Name: extractAlterName(specification), HasColumnPosition: hasColumnPositionClause(specification), Position: extractAlterPosition(specification)}
	if column := extractAlterColumn(specification); column != nil {
		alter.Column = column
	}
	if index := extractAlterIndex(specification); index != nil {
		alter.Index = index
	}
	if len(specification.PartitionNames) > 0 {
		partitions := make([]string, 0, len(specification.PartitionNames))
		for _, name := range specification.PartitionNames {
			partitions = append(partitions, name.L)
		}
		alter.Partitions = partitions
	}
	if len(specification.PartDefinitions) > 0 {
		alter.PartitionDefs = partitionDefsFromAST(specification.PartDefinitions)
	}
	// COALESCE keeps its authored zero — the grammar requires n, and
	// `COALESCE PARTITION 0` is a probed native refusal (1515) that must
	// reach the rules, not fold into "no count observed". Every other
	// action keeps nil for Num==0: `ADD PARTITION PARTITIONS 0` folds into
	// the bare form (probed 1514/no-op-equivalent), and `PARTITIONS 0` on
	// PARTITION BY is a parser refusal (1504) that never reaches here.
	if specification.Num > 0 || specification.Tp == ast.AlterTableCoalescePartitions {
		count := specification.Num
		alter.PartitionCount = &count
	}
	if specification.Tp == ast.AlterTablePartition && specification.Partition != nil {
		alter.PartitionScheme = partitionSchemeFromAST(specification.Partition)
	}
	if specification.OnAllPartitions {
		alter.AllPartitions = true
	}
	if specification.Tp == ast.AlterTableExchangePartition {
		if specification.NewTable != nil {
			alter.ExchangeTable = &spec.Table{Schema: specification.NewTable.Schema.L, Name: specification.NewTable.Name.L}
		}
		// The AST collapses authored WITH VALIDATION and the absent clause
		// into WithValidation=true, so "with" is the effective clause, not
		// proof the keyword was written.
		if specification.WithValidation {
			alter.ExchangeValidation = "with"
		} else {
			alter.ExchangeValidation = "without"
		}
	}
	options, unextracted, ttl := extractTableOptions(specification.Options, clause)
	if len(options) > 0 {
		alter.Options = options
		if policy, ok := options["placement_policy"]; ok &&
			(alter.Action == "table_option" || alter.Action == "partition_options") {
			alter.Action = "placement_policy"
			// The `= DEFAULT` unbind is normalized by extractTableOptions to
			// the "default" marker value (issue #99 T20).
			alter.Placement = placementBindingFromValue(policy, false)
		}
	}
	alter.TTL = ttl
	if alter.Action == "remove_ttl" {
		alter.TTL = []spec.TTLDeclaration{{Member: "remove_ttl", Source: ttlClauseSource(clause, "remove_ttl")}}
	}
	// ALGORITHM/LOCK specs carry the authored keyword as a bounded option —
	// the refusal classifier reads the value by name (the AST collapses the
	// absent keyword and ALGORITHM=DEFAULT into one enum, but a spec only
	// exists when the clause was authored).
	switch specification.Tp {
	case ast.AlterTableAlgorithm:
		if alter.Options == nil {
			alter.Options = map[string]string{}
		}
		alter.Options["algorithm"] = strings.ToLower(specification.Algorithm.String())
	case ast.AlterTableLock:
		if alter.Options == nil {
			alter.Options = map[string]string{}
		}
		alter.Options["lock"] = strings.ToLower(specification.LockType.String())
	}
	if specification.Tp == ast.AlterTableOrderByColumns && len(specification.OrderByList) > 0 {
		// The authored ORDER BY member list is kept verbatim — the server
		// never validates the names (probed: ORDER BY <missing> executes),
		// so the fact is a declaration, not a member binding.
		for _, item := range specification.OrderByList {
			if item == nil || item.Column == nil {
				continue
			}
			alter.OrderBy = append(alter.OrderBy, spec.OrderByItem{
				Column: strings.ToLower(item.Column.Name.String()),
				Desc:   item.Desc,
			})
		}
	}
	if specification.AttributesSpec != nil {
		alter.Attributes = &spec.AlterAttributesDecl{
			Value:   specification.AttributesSpec.Attributes,
			Default: specification.AttributesSpec.Default,
		}
	}
	if specification.TiFlashReplica != nil {
		replica := &spec.TiFlashReplicaDecl{
			Count: specification.TiFlashReplica.Count,
			Hypo:  specification.TiFlashReplica.Hypo,
		}
		if len(specification.TiFlashReplica.Labels) > 0 {
			replica.Labels = append([]string(nil), specification.TiFlashReplica.Labels...)
		}
		alter.TiFlashReplica = replica
	}
	if len(unextracted) > 0 {
		alter.UnextractedOptions = unextracted
	}
	if specification.Constraint != nil {
		constraint := extractConstraint(specification.Constraint)
		if constraintProducesIndex(specification.Constraint.Tp) {
			// Index-producing constraints carry their key-part facts on
			// alter.Index.Definition; keeping them here too would emit the
			// same aspect twice under constraint and index feature names.
			constraint.UnmodeledParts = 0
			constraint.UnmodeledReferencedParts = 0
			constraint.UnmodeledReferActions = 0
		}
		alter.Constraint = &constraint
		if constraint.Type == "check" {
			alter.Constraint.EnforcedExplicit = clauseDeclaresEnforced(clause)
		}
	}
	if specification.Tp == ast.AlterTableAlterCheck || specification.Tp == ast.AlterTableDropCheck {
		// The PingCAP AST collapses both authored keywords into one node;
		// the clause text of this spec is the only place the spelling is
		// still readable, and an unreadable clause stays unproven.
		if alter.Options == nil {
			alter.Options = map[string]string{}
		}
		if spelling := checkSpellingForClause(clause); spelling != "" {
			alter.Options["check_spelling"] = spelling
		}
	}
	if specification.Tp == ast.AlterTableAlterCheck && specification.Constraint != nil {
		// ALTER CHECK|CONSTRAINT x [NOT] ENFORCED carries the enforcement
		// direction on the constraint payload — the only place the
		// normalized model can read it, since both directions share the
		// same action name.
		if specification.Constraint.Enforced {
			alter.Options["check_enforced"] = "true"
		} else {
			alter.Options["check_enforced"] = "false"
		}
	}
	for _, column := range specification.NewColumns {
		if column == nil {
			continue
		}
		for _, option := range column.Options {
			if option == nil || option.Tp != ast.ColumnOptionCheck {
				continue
			}
			check := checkConstraintFromColumnOption(option, column.Name.Name.L)
			check.EnforcedExplicit = clauseDeclaresEnforced(clause)
			alter.Constraints = append(alter.Constraints, check)
		}
	}
	markAlterExistenceClauses(specification, &alter)
	return alter
}

// checkEnforcedName normalizes the AST enforcement bool to the shared
// tri-state vocabulary; the grammar cannot distinguish an undeclared
// keyword from ENFORCED (both set true) — a distinction with no native
// difference.
func checkEnforcedName(enforced bool) string {
	if enforced {
		return "enforced"
	}
	return "not_enforced"
}

// checkConstraintFromColumnOption models a column-option CHECK(...) as the
// constraint member the catalog creates: Type=check, InColumn bound to the
// owning column, expression facts and declared enforcement carried; the
// authored CONSTRAINT symbol names it when present. Raw expression text is
// never retained.
func checkConstraintFromColumnOption(option *ast.ColumnOption, columnName string) spec.Constraint {
	check := spec.Constraint{
		Type:     "check",
		Name:     strings.TrimSpace(option.ConstraintName),
		Columns:  []string{columnName},
		InColumn: true,
		Enforced: checkEnforcedName(option.Enforced),
	}
	if option.Expr != nil {
		facts := expressionFacts(option.Expr)
		check.Expression = &facts
		seen := map[string]bool{strings.ToLower(columnName): true}
		for _, ref := range facts.LocalReferences() {
			if seen[strings.ToLower(ref.Name)] {
				continue
			}
			seen[strings.ToLower(ref.Name)] = true
			check.Columns = append(check.Columns, ref.Name)
		}
	}
	return check
}

// markAlterExistenceClauses records parsed IF EXISTS / IF NOT EXISTS clauses
// on an alter spec. They are extracted facts the ordered state pass may
// consume; they are not unmodeled options and never produce aspect gaps.
func markAlterExistenceClauses(specification *ast.AlterTableSpec, alter *spec.Alter) {
	if specification.IfNotExists {
		if alter.Options == nil {
			alter.Options = map[string]string{}
		}
		alter.Options["if_not_exists"] = "true"
	}
	if specification.IfExists {
		if alter.Options == nil {
			alter.Options = map[string]string{}
		}
		alter.Options["if_exists"] = "true"
	}
}

func alterActionNameForSpec(specification *ast.AlterTableSpec, clause string) string {
	if specification.Tp == ast.AlterTableAlterColumn {
		// ALTER [COLUMN] name SET|DROP DEFAULT is the MySQL/TiDB
		// set_column_default/drop_column_default action space — deliberately
		// not the PostgreSQL set_default/drop_default names, whose forbid
		// rules must stay inert here.
		if len(specification.NewColumns) > 0 && specification.NewColumns[0] != nil {
			for _, option := range specification.NewColumns[0].Options {
				if option != nil && option.Expr != nil {
					return "set_column_default"
				}
			}
		}
		return "drop_column_default"
	}
	action := alterActionName(specification.Tp)
	if action != "add_constraint" || specification.Constraint == nil || !constraintIsIndexAddition(specification.Constraint.Tp) {
		return action
	}

	normalizedClause := strings.Join(strings.Fields(strings.ToUpper(clause)), " ")
	if strings.Contains(normalizedClause, "ADD CONSTRAINT") {
		return action
	}
	return "add_index"
}

func constraintIsIndexAddition(tp ast.ConstraintType) bool {
	switch tp {
	case ast.ConstraintKey, ast.ConstraintIndex, ast.ConstraintUniq, ast.ConstraintUniqKey, ast.ConstraintUniqIndex, ast.ConstraintFulltext:
		return true
	default:
		return false
	}
}

func splitAlterTableClauses(sql string) []string {
	clauses := make([]string, 0, 1)
	start := 0
	depth := 0
	var quote byte

	for i := 0; i < len(sql); i++ {
		char := sql[i]
		if quote != 0 {
			if char == '\\' && quote != '`' {
				i++
				continue
			}
			if char == quote {
				if quote != '`' && i+1 < len(sql) && sql[i+1] == quote {
					i++
					continue
				}
				quote = 0
			}
			continue
		}

		switch char {
		case '\'', '"', '`':
			quote = char
		case '-':
			if dashDashOpensComment(sql, i) {
				for i < len(sql) && sql[i] != '\n' {
					i++
				}
			}
		case '#':
			for i < len(sql) && sql[i] != '\n' {
				i++
			}
		case '/':
			if i+1 < len(sql) && sql[i+1] == '*' {
				i += 2
				for i+1 < len(sql) && (sql[i] != '*' || sql[i+1] != '/') {
					i++
				}
				if i+1 < len(sql) {
					i++
				}
			}
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				if clause := strings.TrimSpace(sql[start:i]); clause != "" {
					clauses = append(clauses, clause)
				}
				start = i + 1
			}
		}
	}

	if clause := strings.TrimSpace(sql[start:]); clause != "" {
		clauses = append(clauses, clause)
	}
	return clauses
}

func extractAlterColumn(specification *ast.AlterTableSpec) *spec.AlterColumn {
	switch specification.Tp {
	case ast.AlterTableAddColumns, ast.AlterTableModifyColumn, ast.AlterTableChangeColumn:
		if len(specification.NewColumns) == 0 || specification.NewColumns[0] == nil {
			return nil
		}
		column := alterColumnFromColumnDef(specification.NewColumns[0])
		if specification.Tp == ast.AlterTableModifyColumn || specification.Tp == ast.AlterTableChangeColumn {
			column.Change = alterColumnChangeFacts(specification.NewColumns[0])
		}
		if specification.Tp == ast.AlterTableChangeColumn && specification.OldColumnName != nil {
			column.OldName = specification.OldColumnName.Name.L
		}
		return column
	case ast.AlterTableAlterColumn:
		// ALTER [COLUMN] c SET|DROP DEFAULT — the parser produces a name-only
		// ColumnDef (Tp is nil, so the full extractColumn path does not apply)
		// whose single expression option carries the new default. The T07
		// contract shape is OldName + a default-only Definition.
		if len(specification.NewColumns) == 0 || specification.NewColumns[0] == nil {
			return nil
		}
		col := specification.NewColumns[0]
		alter := &spec.AlterColumn{
			OldName:    col.Name.Name.L,
			Change:     &spec.AlterColumnChange{TouchesDefault: true},
			Definition: &spec.Column{Name: col.Name.Name.L},
		}
		for _, option := range col.Options {
			if option != nil && option.Expr != nil {
				applyDefaultOptionFacts(alter.Definition, option.Expr)
			}
		}
		return alter
	case ast.AlterTableDropColumn:
		if specification.OldColumnName == nil {
			return nil
		}
		return &spec.AlterColumn{OldName: specification.OldColumnName.Name.L}
	case ast.AlterTableRenameColumn:
		if specification.OldColumnName == nil || specification.NewColumnName == nil {
			return nil
		}
		return &spec.AlterColumn{OldName: specification.OldColumnName.Name.L, Definition: &spec.Column{Name: specification.NewColumnName.Name.L}}
	default:
		return nil
	}
}

func alterColumnFromColumnDef(col *ast.ColumnDef) *spec.AlterColumn {
	extracted := extractColumn(col)
	return &spec.AlterColumn{Definition: &extracted}
}

func alterColumnChangeFacts(col *ast.ColumnDef) *spec.AlterColumnChange {
	if col == nil {
		return nil
	}
	change := &spec.AlterColumnChange{}
	for _, option := range col.Options {
		if option == nil {
			continue
		}
		switch option.Tp {
		case ast.ColumnOptionNull, ast.ColumnOptionNotNull:
			change.TouchesNullability = true
		case ast.ColumnOptionDefaultValue:
			change.TouchesDefault = true
		case ast.ColumnOptionAutoIncrement:
			change.TouchesAutoIncrement = true
		case ast.ColumnOptionPrimaryKey:
			change.DeclaresPrimaryKey = true
		}
	}
	if !change.TouchesNullability && !change.TouchesDefault && !change.TouchesAutoIncrement && !change.DeclaresPrimaryKey {
		return nil
	}
	return change
}

func extractAlterIndex(specification *ast.AlterTableSpec) *spec.AlterIndex {
	switch specification.Tp {
	case ast.AlterTableAddConstraint:
		if specification.Constraint == nil || !constraintProducesIndex(specification.Constraint.Tp) {
			return nil
		}
		global, hasPredicate, visibility, primaryKeyType, unmodeled := indexOptionFacts(specification.Constraint.Option)
		definition := &spec.Index{Kind: indexKindForConstraint(specification.Constraint.Tp), Name: normalizeConstraintName(specification.Constraint), Columns: extractIndexColumns(specification.Constraint.Keys), Visibility: visibility, VisibilityExplicit: visibility != "", Global: global, HasPredicate: hasPredicate, UnmodeledOptions: unmodeled}
		definition.SetKeyParts(extractIndexKeyParts(specification.Constraint.Keys))
		if specification.Constraint.Tp == ast.ConstraintPrimaryKey {
			definition.PrimaryKeyType = primaryKeyType
		} else if primaryKeyType != "" {
			definition.UnmodeledOptions = append(definition.UnmodeledOptions, "primary_key_type")
		}
		return &spec.AlterIndex{Definition: definition}
	case ast.AlterTableIndexInvisible:
		// ALTER INDEX name VISIBLE|INVISIBLE — the target rides OldName and
		// the requested visibility becomes a declared member fact.
		name := extractAlterName(specification)
		var target string
		switch specification.Visibility {
		case ast.IndexVisibilityVisible:
			target = spec.ColumnVisibilityVisible
		case ast.IndexVisibilityInvisible:
			target = spec.ColumnVisibilityInvisible
		}
		if name == "" || target == "" {
			return nil
		}
		return &spec.AlterIndex{OldName: name, Definition: &spec.Index{Visibility: target, VisibilityExplicit: true}}
	case ast.AlterTableDropIndex:
		name := extractAlterName(specification)
		if name == "" {
			return nil
		}
		return &spec.AlterIndex{OldName: name}
	case ast.AlterTableRenameIndex:
		if specification.FromKey.L == "" && specification.ToKey.L == "" {
			return nil
		}
		return &spec.AlterIndex{OldName: specification.FromKey.L, Definition: &spec.Index{Name: specification.ToKey.L}}
	case ast.AlterTableDropPrimaryKey:
		return &spec.AlterIndex{OldName: "primary"}
	default:
		return nil
	}
}

// extractTableOptions splits parsed table options into modeled key/value facts
// and bounded names of recognized-but-unmodeled options. Unextracted names let
// the coverage layer mark the statement incomplete instead of silently passing.
func extractTableOptions(options []*ast.TableOption, clause string) (map[string]string, []string, []spec.TTLDeclaration) {
	if len(options) == 0 {
		return nil, nil, nil
	}
	// A CONVERT TO CHARACTER SET option rebinds the sibling COLLATE to the
	// conversion target — the AST marks the charset option, and only the
	// flag separates `DEFAULT CHARACTER SET` from `CONVERT TO`.
	convertTo := false
	for _, option := range options {
		if option != nil && option.Tp == ast.TableOptionCharset &&
			option.UintValue == ast.TableOptionCharsetWithConvertTo {
			convertTo = true
			break
		}
	}
	extracted := make(map[string]string)
	var unextracted []string
	var ttl []spec.TTLDeclaration
	for _, option := range options {
		if option == nil {
			continue
		}
		switch option.Tp {
		case ast.TableOptionComment:
			extracted["comment"] = option.StrValue
		case ast.TableOptionEngine:
			extracted["engine"] = option.StrValue
		case ast.TableOptionCharset:
			key := "charset"
			if convertTo {
				key = "convert_to_charset"
			}
			if option.Default {
				extracted[key] = "default"
			} else {
				extracted[key] = option.StrValue
			}
		case ast.TableOptionCollate:
			if convertTo {
				extracted["convert_to_collate"] = option.StrValue
			} else {
				extracted["collate"] = option.StrValue
			}
		case ast.TableOptionRowFormat:
			if value := rowFormatName(option.UintValue); value != "" {
				extracted["row_format"] = value
			} else {
				unextracted = append(unextracted, tableOptionName(option.Tp))
			}
		case ast.TableOptionAutoIncrement:
			extracted["auto_increment"] = strconv.FormatUint(option.UintValue, 10)
		case ast.TableOptionPlacementPolicy:
			if option.Default {
				extracted["placement_policy"] = "default"
			} else if option.StrValue != "" {
				extracted["placement_policy"] = option.StrValue
			} else {
				unextracted = append(unextracted, tableOptionName(option.Tp))
			}
		case ast.TableOptionKeyBlockSize:
			extracted["key_block_size"] = tableOptionUintText(option)
		case ast.TableOptionCompression:
			extracted["compression"] = option.StrValue
		case ast.TableOptionEncryption:
			extracted["encryption"] = tableOptionStringOrDefault(option)
		case ast.TableOptionTablespace:
			extracted["tablespace"] = option.StrValue
		case ast.TableOptionInsertMethod:
			extracted["insert_method"] = strings.ToLower(option.StrValue)
		case ast.TableOptionStatsPersistent:
			// The grammar discards the authored 0/1/DEFAULT value — record
			// presence only, never a fabricated number.
			extracted["stats_persistent"] = "declared"
		case ast.TableOptionStatsAutoRecalc:
			extracted["stats_auto_recalc"] = tableOptionUintText(option)
		case ast.TableOptionStatsSamplePages:
			extracted["stats_sample_pages"] = tableOptionUintText(option)
		case ast.TableOptionPackKeys:
			extracted["pack_keys"] = "declared"
		case ast.TableOptionDelayKeyWrite:
			extracted["delay_key_write"] = tableOptionUintText(option)
		case ast.TableOptionAvgRowLength:
			extracted["avg_row_length"] = tableOptionUintText(option)
		case ast.TableOptionCheckSum:
			extracted["checksum"] = tableOptionUintText(option)
		case ast.TableOptionTableCheckSum:
			extracted["table_checksum"] = tableOptionUintText(option)
		case ast.TableOptionMaxRows:
			extracted["max_rows"] = tableOptionUintText(option)
		case ast.TableOptionMinRows:
			extracted["min_rows"] = tableOptionUintText(option)
		case ast.TableOptionDataDirectory:
			extracted["data_directory"] = option.StrValue
		case ast.TableOptionIndexDirectory:
			extracted["index_directory"] = option.StrValue
		case ast.TableOptionConnection:
			extracted["connection"] = option.StrValue
		case ast.TableOptionPassword:
			extracted["password"] = tableOptionStringOrDefault(option)
		case ast.TableOptionStorageMedia:
			extracted["storage_media"] = strings.ToLower(option.StrValue)
		case ast.TableOptionSecondaryEngine:
			extracted["secondary_engine"] = option.StrValue
		case ast.TableOptionSecondaryEngineNull:
			extracted["secondary_engine"] = "null"
		case ast.TableOptionUnion:
			extracted["union"] = unionTableNames(option)
		case ast.TableOptionAutoIdCache:
			extracted["auto_id_cache"] = tableOptionUintText(option)
		case ast.TableOptionAutoRandomBase:
			extracted["auto_random_base"] = tableOptionUintText(option)
			if option.BoolValue {
				// ALTER ... AUTO_RANDOM_BASE = n FORCE skips the
				// next-global-ID floor — the declared value is the
				// applied base, not a request.
				extracted["auto_random_base_force"] = "true"
			}
		case ast.TableOptionShardRowID:
			extracted["shard_row_id_bits"] = tableOptionUintText(option)
		case ast.TableOptionPreSplitRegion:
			extracted["pre_split_regions"] = tableOptionUintText(option)
		case ast.TableOptionTTL:
			member := "ttl"
			declaration := spec.TTLDeclaration{Member: member, Source: ttlClauseSource(clause, member)}
			if option.ColumnName != nil {
				declaration.TimeColumn = option.ColumnName.Name.L
			} else {
				declaration.Unmodeled = append(declaration.Unmodeled, "time_column")
			}
			if option.Value != nil {
				if value, ok := option.Value.GetValue().(string); ok {
					declaration.IntervalValue = value
				} else {
					declaration.IntervalValue = fmt.Sprint(option.Value.GetValue())
				}
				var interval strings.Builder
				restore := format.NewRestoreCtx(format.RestoreStringSingleQuotes|format.RestoreNameBackQuotes, &interval)
				if err := option.Value.Restore(restore); err == nil {
					declaration.IntervalExpr = interval.String()
				} else {
					declaration.Unmodeled = append(declaration.Unmodeled, "interval_expr")
				}
			} else {
				declaration.Unmodeled = append(declaration.Unmodeled, "interval_value")
			}
			if option.TimeUnitValue != nil {
				declaration.IntervalUnit = strings.ToLower(option.TimeUnitValue.Unit.String())
			} else {
				declaration.Unmodeled = append(declaration.Unmodeled, "interval_unit")
			}
			ttl = append(ttl, declaration)
		case ast.TableOptionTTLEnable:
			member := "ttl_enable"
			enabled := option.BoolValue
			ttl = append(ttl, spec.TTLDeclaration{Member: member, Source: ttlClauseSource(clause, member), Enabled: &enabled})
		case ast.TableOptionTTLJobInterval:
			member := "ttl_job_interval"
			declaration := spec.TTLDeclaration{Member: member, Source: ttlClauseSource(clause, member)}
			if option.StrValue != "" {
				declaration.JobInterval = option.StrValue
			} else {
				declaration.Unmodeled = append(declaration.Unmodeled, "job_interval")
			}
			ttl = append(ttl, declaration)
		default:
			unextracted = append(unextracted, tableOptionName(option.Tp))
		}
	}
	if len(extracted) == 0 {
		extracted = nil
	}
	return extracted, unextracted, ttl
}

// tableOptionUintText records a numeric option's authored value — an
// authored =DEFAULT collapses to the marker word instead of a fabricated
// zero, matching the declaration-faithful contract.
func tableOptionUintText(option *ast.TableOption) string {
	if option.Default {
		return "default"
	}
	return strconv.FormatUint(option.UintValue, 10)
}

// tableOptionStringOrDefault records a string option whose authored form
// may be the bare =DEFAULT marker.
func tableOptionStringOrDefault(option *ast.TableOption) string {
	if option.Default {
		return "default"
	}
	return option.StrValue
}

// unionTableNames records the UNION=(t,...) member list as a
// comma-joined declaration fact.
func unionTableNames(option *ast.TableOption) string {
	names := make([]string, 0, len(option.TableNames))
	for _, name := range option.TableNames {
		if name == nil {
			continue
		}
		names = append(names, name.Name.String())
	}
	return strings.Join(names, ",")
}

// tableOptionName maps a parsed TableOption type to a stable bounded feature
// name used in unextracted-option evidence.
func tableOptionName(tp ast.TableOptionType) string {
	switch tp {
	case ast.TableOptionEngine:
		return "engine"
	case ast.TableOptionCharset:
		return "charset"
	case ast.TableOptionCollate:
		return "collate"
	case ast.TableOptionAutoIdCache:
		return "auto_id_cache"
	case ast.TableOptionAutoIncrement:
		return "auto_increment"
	case ast.TableOptionAutoRandomBase:
		return "auto_random_base"
	case ast.TableOptionComment:
		return "comment"
	case ast.TableOptionAvgRowLength:
		return "avg_row_length"
	case ast.TableOptionCheckSum:
		return "checksum"
	case ast.TableOptionCompression:
		return "compression"
	case ast.TableOptionConnection:
		return "connection"
	case ast.TableOptionPassword:
		return "password"
	case ast.TableOptionKeyBlockSize:
		return "key_block_size"
	case ast.TableOptionMaxRows:
		return "max_rows"
	case ast.TableOptionMinRows:
		return "min_rows"
	case ast.TableOptionDelayKeyWrite:
		return "delay_key_write"
	case ast.TableOptionRowFormat:
		return "row_format"
	case ast.TableOptionStatsPersistent:
		return "stats_persistent"
	case ast.TableOptionStatsAutoRecalc:
		return "stats_auto_recalc"
	case ast.TableOptionShardRowID:
		return "shard_row_id_bits"
	case ast.TableOptionPreSplitRegion:
		return "pre_split_regions"
	case ast.TableOptionPackKeys:
		return "pack_keys"
	case ast.TableOptionTablespace:
		return "tablespace"
	case ast.TableOptionNodegroup:
		return "nodegroup"
	case ast.TableOptionDataDirectory:
		return "data_directory"
	case ast.TableOptionIndexDirectory:
		return "index_directory"
	case ast.TableOptionStorageMedia:
		return "storage_media"
	case ast.TableOptionStatsSamplePages:
		return "stats_sample_pages"
	case ast.TableOptionSecondaryEngine:
		return "secondary_engine"
	case ast.TableOptionSecondaryEngineNull:
		return "secondary_engine_null"
	case ast.TableOptionInsertMethod:
		return "insert_method"
	case ast.TableOptionTableCheckSum:
		return "table_checksum"
	case ast.TableOptionUnion:
		return "union"
	case ast.TableOptionEncryption:
		return "encryption"
	case ast.TableOptionTTL:
		return "ttl"
	case ast.TableOptionTTLEnable:
		return "ttl_enable"
	case ast.TableOptionTTLJobInterval:
		return "ttl_job_interval"
	case ast.TableOptionEngineAttribute:
		return "engine_attribute"
	case ast.TableOptionSecondaryEngineAttribute:
		return "secondary_engine_attribute"
	case ast.TableOptionAutoextendSize:
		return "autoextend_size"
	case ast.TableOptionPageChecksum:
		return "page_checksum"
	case ast.TableOptionPageCompressed:
		return "page_compressed"
	case ast.TableOptionPageCompressionLevel:
		return "page_compression_level"
	case ast.TableOptionTransactional:
		return "transactional"
	case ast.TableOptionIetfQuotes:
		return "ietf_quotes"
	case ast.TableOptionSequence:
		return "sequence"
	case ast.TableOptionAffinity:
		return "affinity"
	case ast.TableOptionPlacementPolicy:
		return "placement_policy"
	case ast.TableOptionStatsBuckets:
		return "stats_buckets"
	case ast.TableOptionStatsTopN:
		return "stats_top_n"
	case ast.TableOptionStatsColsChoice:
		return "stats_cols_choice"
	case ast.TableOptionStatsColList:
		return "stats_col_list"
	case ast.TableOptionStatsSampleRate:
		return "stats_sample_rate"
	default:
		return fmt.Sprintf("table_option_%d", int(tp))
	}
}

func rowFormatName(value uint64) string {
	switch value {
	case ast.RowFormatDefault:
		return "DEFAULT"
	case ast.RowFormatDynamic:
		return "DYNAMIC"
	case ast.RowFormatFixed:
		return "FIXED"
	case ast.RowFormatCompressed:
		return "COMPRESSED"
	case ast.RowFormatRedundant:
		return "REDUNDANT"
	case ast.RowFormatCompact:
		return "COMPACT"
	case ast.TokuDBRowFormatDefault:
		return "TOKUDB_DEFAULT"
	case ast.TokuDBRowFormatFast:
		return "TOKUDB_FAST"
	case ast.TokuDBRowFormatSmall:
		return "TOKUDB_SMALL"
	case ast.TokuDBRowFormatZlib:
		return "TOKUDB_ZLIB"
	case ast.TokuDBRowFormatQuickLZ:
		return "TOKUDB_QUICKLZ"
	case ast.TokuDBRowFormatLzma:
		return "TOKUDB_LZMA"
	case ast.TokuDBRowFormatSnappy:
		return "TOKUDB_SNAPPY"
	case ast.TokuDBRowFormatUncompressed:
		return "TOKUDB_UNCOMPRESSED"
	case ast.TokuDBRowFormatZstd:
		return "TOKUDB_ZSTD"
	default:
		return ""
	}
}

func extractAlterName(specification *ast.AlterTableSpec) string {
	switch {
	case specification.OldColumnName != nil:
		return specification.OldColumnName.Name.L
	case specification.NewColumnName != nil:
		return specification.NewColumnName.Name.L
	case len(specification.NewColumns) > 0 && specification.NewColumns[0] != nil:
		return specification.NewColumns[0].Name.Name.L
	case specification.Constraint != nil:
		return normalizeConstraintName(specification.Constraint)
	case specification.Tp == ast.AlterTableDropPrimaryKey:
		return "primary"
	case specification.FromKey.L != "":
		return specification.FromKey.L
	case specification.ToKey.L != "":
		return specification.ToKey.L
	case specification.IndexName.L != "":
		return specification.IndexName.L
	case len(specification.PartitionNames) > 0:
		return specification.PartitionNames[0].L
	case specification.Name != "":
		return strings.ToLower(specification.Name)
	default:
		return ""
	}
}

func alterActionName(tp ast.AlterTableType) string {
	switch tp {
	case ast.AlterTableOption:
		return "table_option"
	case ast.AlterTableAddColumns:
		return "add_columns"
	case ast.AlterTableAddConstraint:
		return "add_constraint"
	case ast.AlterTableDropColumn:
		return "drop_column"
	case ast.AlterTableDropPrimaryKey:
		return "drop_primary_key"
	case ast.AlterTableDropIndex:
		return "drop_index"
	case ast.AlterTableDropForeignKey:
		return "drop_foreign_key"
	case ast.AlterTableModifyColumn:
		return "modify_column"
	case ast.AlterTableChangeColumn:
		return "change_column"
	case ast.AlterTableRenameColumn:
		return "rename_column"
	case ast.AlterTableRenameTable:
		return "rename_table"
	case ast.AlterTableAlterColumn:
		return "alter_column"
	case ast.AlterTableLock:
		return "lock"
	case ast.AlterTableWriteable:
		return "writeable"
	case ast.AlterTableAlgorithm:
		return "algorithm"
	case ast.AlterTableRenameIndex:
		return "rename_index"
	case ast.AlterTableForce:
		return "force"
	case ast.AlterTableAddPartitions:
		return "add_partitions"
	case ast.AlterTablePartitionAttributes:
		return "partition_attributes"
	case ast.AlterTablePartitionOptions:
		return "partition_options"
	case ast.AlterTableCoalescePartitions:
		return "coalesce_partitions"
	case ast.AlterTableDropPartition:
		return "drop_partition"
	case ast.AlterTableTruncatePartition:
		return "truncate_partition"
	case ast.AlterTablePartition:
		return "partition"
	case ast.AlterTableEnableKeys:
		return "enable_keys"
	case ast.AlterTableDisableKeys:
		return "disable_keys"
	case ast.AlterTableRemovePartitioning:
		return "remove_partitioning"
	case ast.AlterTableWithValidation:
		return "with_validation"
	case ast.AlterTableWithoutValidation:
		return "without_validation"
	case ast.AlterTableSecondaryLoad:
		return "secondary_load"
	case ast.AlterTableSecondaryUnload:
		return "secondary_unload"
	case ast.AlterTableRebuildPartition:
		return "rebuild_partition"
	case ast.AlterTableReorganizePartition:
		return "reorganize_partition"
	case ast.AlterTableCheckPartitions:
		return "check_partitions"
	case ast.AlterTableExchangePartition:
		return "exchange_partition"
	case ast.AlterTableOptimizePartition:
		return "optimize_partition"
	case ast.AlterTableRepairPartition:
		return "repair_partition"
	case ast.AlterTableImportPartitionTablespace:
		return "import_partition_tablespace"
	case ast.AlterTableDiscardPartitionTablespace:
		return "discard_partition_tablespace"
	case ast.AlterTableAlterCheck:
		return "alter_check"
	case ast.AlterTableDropCheck:
		return "drop_check"
	case ast.AlterTableImportTablespace:
		return "import_tablespace"
	case ast.AlterTableDiscardTablespace:
		return "discard_tablespace"
	case ast.AlterTableIndexInvisible:
		return "alter_index"
	case ast.AlterTableOrderByColumns:
		return "order_by_columns"
	case ast.AlterTableSetTiFlashReplica:
		return "set_tiflash_replica"
	case ast.AlterTableAddStatistics:
		return "add_statistics"
	case ast.AlterTableDropStatistics:
		return "drop_statistics"
	case ast.AlterTableAttributes:
		return "attributes"
	case ast.AlterTableCache:
		return "cache"
	case ast.AlterTableNoCache:
		return "nocache"
	case ast.AlterTableStatsOptions:
		return "stats_options"
	case ast.AlterTableDropFirstPartition:
		return "drop_first_partition"
	case ast.AlterTableAddLastPartition:
		return "add_last_partition"
	case ast.AlterTableReorganizeLastPartition:
		return "reorganize_last_partition"
	case ast.AlterTableReorganizeFirstPartition:
		return "reorganize_first_partition"
	case ast.AlterTableRemoveTTL:
		return "remove_ttl"
	case ast.AlterTableSplitIndex:
		return "split_index"
	case ast.AlterTableAddMaskingPolicy:
		return "add_masking_policy"
	case ast.AlterTableEnableMaskingPolicy:
		return "enable_masking_policy"
	case ast.AlterTableDisableMaskingPolicy:
		return "disable_masking_policy"
	case ast.AlterTableDropMaskingPolicy:
		return "drop_masking_policy"
	case ast.AlterTableModifyMaskingPolicyExpression:
		return "modify_masking_policy_expression"
	case ast.AlterTableModifyMaskingPolicyRestrictOn:
		return "modify_masking_policy_restrict_on"
	default:
		return fmt.Sprintf("alter_%d", tp)
	}
}
