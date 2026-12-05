//go:build postgresql

package postgresql

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
	pg_query "github.com/pganalyze/pg_query_go/v6"
)

func extractAlterTableStmt(statement spec.Statement, stmt *pg_query.AlterTableStmt) spec.Statement {
	if stmt == nil {
		return unsupportedStatement(statement, "alter_table", "postgresql alter table statement payload is missing")
	}
	if stmt.GetObjtype() == pg_query.ObjectType_OBJECT_TYPE {
		return extractAlterTypeCompositeFromAlterTableStmt(statement, stmt)
	}
	if stmt.GetObjtype() == pg_query.ObjectType_OBJECT_INDEX {
		return extractAlterIndexStmt(statement, stmt)
	}
	if stmt.GetObjtype() == pg_query.ObjectType_OBJECT_FOREIGN_TABLE {
		return extractAlterForeignTableStmt(statement, stmt)
	}
	switch stmt.GetObjtype() {
	case pg_query.ObjectType_OBJECT_VIEW:
		return extractAlterViewAction(statement, stmt, spec.DDLOperationAlterView, "view")
	case pg_query.ObjectType_OBJECT_MATVIEW:
		return extractAlterViewAction(statement, stmt, spec.DDLOperationAlterMaterializedView, "materialized_view")
	}
	if stmt.GetObjtype() != pg_query.ObjectType_OBJECT_TYPE_UNDEFINED && stmt.GetObjtype() != pg_query.ObjectType_OBJECT_TABLE {
		return unsupportedStatement(statement, "alter_table", "postgresql alter table object type is unsupported in v1")
	}

	ddl := &spec.DDL{
		Operation:               spec.DDLOperationAlterTable,
		PGTableIfExists:         stmt.GetMissingOk(),
		PGTableCatalogQualified: stmt.GetRelation().GetCatalogname() != "",
		PGTableOnly:             !stmt.GetRelation().GetInh(),
		Table:                   tableFromRangeVar(stmt.GetRelation()),
		Alter:                   make([]spec.Alter, 0, len(stmt.GetCmds())),
	}
	for _, item := range stmt.GetCmds() {
		cmd := item.GetAlterTableCmd()
		if cmd == nil {
			return unsupportedStatement(statement, "alter_table", "postgresql alter table command payload is missing")
		}
		alter, ok, unsupported := alterFromCmd(cmd)
		if unsupported != nil {
			return unsupportedStatementWithDetail(statement, unsupported)
		}
		if !ok {
			return unsupportedStatement(statement, "alter_table", "postgresql alter table command is unsupported in v1")
		}
		ddl.Alter = append(ddl.Alter, alter)
		projectAlterConstraintFK(ddl, alter)
		projectAlterConstraintCheck(ddl, alter)
	}

	statement.DDL = ddl
	return statement
}

func extractAlterTableMoveAllStmt(statement spec.Statement, stmt *pg_query.AlterTableMoveAllStmt) spec.Statement {
	if stmt == nil {
		return unsupportedStatement(statement, "alter_table_move_all", "postgresql alter table move all payload is missing")
	}
	if stmt.GetObjtype() != pg_query.ObjectType_OBJECT_TABLE {
		return unsupportedStatement(statement, "alter_table_move_all", "postgresql alter table move all object type is unsupported in v1")
	}
	source := stmt.GetOrigTablespacename()
	target := stmt.GetNewTablespacename()
	if source == "" || target == "" {
		return unsupportedStatement(statement, "alter_table_move_all", "postgresql alter table move all tablespace names are missing")
	}
	move := &spec.PGBulkTablespaceTarget{Source: source, Destination: target, Nowait: stmt.GetNowait()}
	for _, node := range stmt.GetRoles() {
		role := pgRoleSelection(node.GetRoleSpec())
		if !role.Valid() {
			// Keep the existing normalized action when the role cannot be modeled.
			move = nil
			break
		}
		move.Roles = append(move.Roles, role)
	}
	statement.DDL = &spec.DDL{
		Operation: spec.DDLOperationAlterTable,
		Alter: []spec.Alter{{
			Action:           "move_all_tablespace",
			PGBulkTablespace: move,
			Options: map[string]string{
				"object_type":        "table",
				"source_tablespace":  source,
				"target_tablespace":  target,
				"has_table_identity": "false",
			},
		}},
	}
	return statement
}

func extractAlterViewAction(statement spec.Statement, stmt *pg_query.AlterTableStmt, operation spec.DDLOperation, kind string) spec.Statement {
	commands := stmt.GetCmds()
	table := tableFromRangeVar(stmt.GetRelation())
	if table == nil || len(commands) != 1 {
		return unsupportedStatement(statement, "alter_table", "postgresql alter table object type is unsupported in v1")
	}
	cmd := commands[0].GetAlterTableCmd()
	ddl := &spec.DDL{Operation: operation, ObjectType: kind, ObjectName: table.Name, Table: table,
		PGTableIfExists: stmt.GetMissingOk(), PGTableCatalogQualified: stmt.GetRelation().GetCatalogname() != ""}
	switch cmd.GetSubtype() {
	case pg_query.AlterTableType_AT_ChangeOwner:
		owner := pgRoleSelection(cmd.GetNewowner())
		if !owner.Valid() {
			return unsupportedStatement(statement, "alter_table", "postgresql view owner is unsupported in v1")
		}
		ddl.Alter = []spec.Alter{{Action: "change_owner", PGTableOwner: owner}}
	case pg_query.AlterTableType_AT_SetRelOptions, pg_query.AlterTableType_AT_ResetRelOptions:
		if len(cmd.GetDef().GetList().GetItems()) == 0 {
			return unsupportedStatement(statement, "alter_table", "postgresql alter table object type is unsupported in v1")
		}
		reset := cmd.GetSubtype() == pg_query.AlterTableType_AT_ResetRelOptions
		ddl.Alter = []spec.Alter{{Action: "set_options"}}
		if reset {
			ddl.Alter[0].Action = "reset_options"
		}
		items := cmd.GetDef().GetList().GetItems()
		if operation == spec.DDLOperationAlterMaterializedView {
			ddl.Alter[0].PGTableReloptions = pgTableReloptions(items, reset, true)
		} else {
			ddl.PGViewOptions = pgViewOptions(items)
		}
	case pg_query.AlterTableType_AT_ColumnDefault:
		if operation != spec.DDLOperationAlterView || cmd.GetName() == "" {
			return unsupportedStatement(statement, "alter_table", "postgresql alter table object type is unsupported in v1")
		}
		alter, _, _ := alterFromCmd(cmd)
		ddl.Alter = []spec.Alter{alter}
	default:
		return unsupportedStatement(statement, "alter_table", "postgresql alter table object type is unsupported in v1")
	}
	statement.DDL = ddl
	return statement
}

func alterFromCmd(cmd *pg_query.AlterTableCmd) (spec.Alter, bool, *spec.UnsupportedDetail) {
	switch cmd.GetSubtype() {
	case pg_query.AlterTableType_AT_AddColumn:
		column := cmd.GetDef().GetColumnDef()
		if column == nil {
			return spec.Alter{}, false, &spec.UnsupportedDetail{Feature: "alter_table", Reason: "postgresql add column payload is missing"}
		}
		if unsupported := hasUnsupportedColumnConstraint(column); unsupported != nil {
			return spec.Alter{}, false, unsupported
		}
		return spec.Alter{
			Action:                 "add_column",
			Name:                   column.GetColname(),
			Column:                 &spec.AlterColumn{Definition: columnPtr(columnFromDef(column))},
			PGAddColumnIfNotExists: cmd.GetMissingOk(),
			PGForeignKey:           pgColumnForeignKey(column),
		}, true, nil
	case pg_query.AlterTableType_AT_DropColumn:
		return spec.Alter{Action: "drop_column", Name: cmd.GetName(), Column: &spec.AlterColumn{OldName: cmd.GetName()}, Options: map[string]string{
			"if_exists": strconv.FormatBool(cmd.GetMissingOk()),
			"cascade":   strconv.FormatBool(cmd.GetBehavior() == pg_query.DropBehavior_DROP_CASCADE),
		}}, true, nil
	case pg_query.AlterTableType_AT_DropExpression:
		return spec.Alter{Action: "drop_expression", Name: cmd.GetName(), Column: &spec.AlterColumn{OldName: cmd.GetName()}, PGColumnTransition: pgColumnTransitionFromCmd(cmd)}, true, nil
	case pg_query.AlterTableType_AT_SetExpression:
		columnName := cmd.GetName()
		if columnName == "" {
			return spec.Alter{}, false, &spec.UnsupportedDetail{Feature: "setexpression", Reason: "postgresql alter table set expression column name is missing"}
		}
		return spec.Alter{
			Action: "set_expression",
			Name:   columnName,
			Column: &spec.AlterColumn{OldName: columnName},
			Options: map[string]string{
				"column":         columnName,
				"has_expression": "true",
			},
		}, true, nil
	case pg_query.AlterTableType_AT_SetIdentity:
		generatedWhen := generatedWhenFromDef(cmd.GetDef())
		return spec.Alter{
			Action:             "set_generated",
			Name:               cmd.GetName(),
			Column:             &spec.AlterColumn{OldName: cmd.GetName()},
			PGColumnTransition: pgColumnTransitionFromCmd(cmd),
			Options: map[string]string{
				"generated_when": generatedWhen,
			},
		}, true, nil
	case pg_query.AlterTableType_AT_DropIdentity:
		return spec.Alter{Action: "drop_identity", Name: cmd.GetName(), Column: &spec.AlterColumn{OldName: cmd.GetName()}, PGColumnTransition: pgColumnTransitionFromCmd(cmd)}, true, nil
	case pg_query.AlterTableType_AT_AddIdentity:
		columnName := cmd.GetName()
		if columnName == "" {
			return spec.Alter{}, false, &spec.UnsupportedDetail{Feature: "addidentity", Reason: "postgresql alter table add identity column name is missing"}
		}
		options := map[string]string{
			"column":   columnName,
			"identity": "true",
		}
		if generatedWhen := identityGeneratedWhenFromConstraintDef(cmd.GetDef()); generatedWhen != "" {
			options["generated_when"] = generatedWhen
		}
		return spec.Alter{
			Action:             "add_identity",
			Name:               columnName,
			Column:             &spec.AlterColumn{OldName: columnName},
			Options:            options,
			PGColumnTransition: pgColumnTransitionFromCmd(cmd),
		}, true, nil
	case pg_query.AlterTableType_AT_AddConstraint:
		constraint := cmd.GetDef().GetConstraint()
		if constraint == nil {
			return spec.Alter{}, false, &spec.UnsupportedDetail{Feature: "alter_table", Reason: "postgresql add constraint payload is missing"}
		}
		if constraint.GetContype() == pg_query.ConstrType_CONSTR_EXCLUSION {
			constraintName := constraint.GetConname()
			if constraintName == "" {
				return spec.Alter{}, false, &spec.UnsupportedDetail{Feature: "add_constraint", Reason: "postgresql exclusion constraint name is missing"}
			}
			options := map[string]string{
				"constraint":      constraintName,
				"constraint_type": "exclusion",
			}
			if accessMethod := constraint.GetAccessMethod(); accessMethod != "" {
				options["access_method"] = accessMethod
			}
			return spec.Alter{Action: "add_exclusion_constraint", Name: constraintName, Options: options}, true, nil
		}
		constraintType, ok := supportedConstraintType(constraint.GetContype())
		if !ok {
			return spec.Alter{}, false, &spec.UnsupportedDetail{Feature: "add_constraint", Reason: "postgresql constraint type is not covered by audited semantics"}
		}
		options := map[string]string{
			"constraint_type": constraintType,
			"not_valid":       strconv.FormatBool(constraint.GetSkipValidation()),
		}
		var keyColumns, includeColumns []string
		if constraintType == "primary_key" || constraintType == "unique" {
			options["using_index"] = strconv.FormatBool(constraint.GetIndexname() != "")
			keyColumns = pgExactConstraintColumns(constraint.GetKeys())
			includeColumns = pgExactConstraintColumns(constraint.GetIncluding())
		}
		var foreignKey *spec.PGForeignKeySelection
		if constraint.GetContype() == pg_query.ConstrType_CONSTR_FOREIGN {
			reference := constraint.GetPktable()
			columns := stringValuesFromNodes(constraint.GetFkAttrs())
			referencedColumns := stringValuesFromNodes(constraint.GetPkAttrs())
			if table := tableFromRangeVar(reference); table != nil {
				foreignKey = &spec.PGForeignKeySelection{Reference: *table, ReferenceCatalogQualified: reference.GetCatalogname() != "", Columns: columns, ReferencedColumns: referencedColumns, DeleteSetColumns: stringValuesFromNodes(constraint.GetFkDelSetCols())}
			}
			if len(columns) > 0 {
				options["columns"] = strings.Join(columns, ",")
			}
			if refTable := rangeVarName(constraint.GetPktable()); refTable != "" {
				options["referenced_table"] = refTable
			}
			if len(referencedColumns) > 0 {
				options["referenced_columns"] = strings.Join(referencedColumns, ",")
			}
			if refSchema := rangeVarSchema(constraint.GetPktable()); refSchema != "" {
				options["referenced_schema"] = refSchema
			}
		} else if constraint.GetContype() == pg_query.ConstrType_CONSTR_CHECK {
			if cols := columnRefsFromExpr(constraint.GetRawExpr()); len(cols) > 0 {
				options["columns"] = strings.Join(cols, ",")
			}
		} else if cols := stringValuesFromNodes(constraint.GetKeys()); len(cols) > 0 {
			options["columns"] = strings.Join(cols, ",")
		}
		alter := spec.Alter{Action: "add_constraint", Name: constraint.GetConname(), Options: options, PGUsingIndexName: constraint.GetIndexname(), PGForeignKey: foreignKey,
			PGKeyColumns: keyColumns, PGIncludeColumns: includeColumns}
		if constraint.GetContype() == pg_query.ConstrType_CONSTR_CHECK {
			expr := constraint.GetRawExpr()
			alter.PGCheckHasSubquery = pgExpressionHasReference(expr, false)
			alter.PGCheckLiteral = pgCheckLiteral(expr)
			alter.PGCheckTrue = expr.GetAConst().GetBoolval().GetBoolval()
			alter.PGCheckNoInherit = constraint.GetIsNoInherit()
			fields := expr.GetNullTest().GetArg().GetColumnRef().GetFields()
			if len(fields) >= 1 && len(fields) <= 4 {
				wholeRow := len(fields) > 1 && fields[len(fields)-1].GetAStar() != nil
				names := stringValuesFromNodes(fields)
				if wholeRow && len(names) == len(fields)-1 || !wholeRow && len(names) == len(fields) {
					alter.PGCheckNullTest = names
					alter.PGCheckNullTestWholeRow = wholeRow
				}
			}
		}
		return alter, true, nil
	case pg_query.AlterTableType_AT_DropConstraint:
		return spec.Alter{Action: "drop_constraint", Name: cmd.GetName(), Options: map[string]string{
			"if_exists": strconv.FormatBool(cmd.GetMissingOk()),
			"cascade":   strconv.FormatBool(cmd.GetBehavior() == pg_query.DropBehavior_DROP_CASCADE),
		}}, true, nil
	case pg_query.AlterTableType_AT_ValidateConstraint:
		return spec.Alter{Action: "validate_constraint", Name: cmd.GetName()}, true, nil
	case pg_query.AlterTableType_AT_AlterColumnType:
		column := cmd.GetDef().GetColumnDef()
		if column == nil || column.GetTypeName() == nil {
			return spec.Alter{}, false, &spec.UnsupportedDetail{Feature: "alter_column_type", Reason: "postgresql alter column type payload is missing"}
		}
		alter := spec.Alter{Action: "set_data_type", Name: cmd.GetName(), Column: &spec.AlterColumn{OldName: cmd.GetName(), Definition: &spec.Column{Name: cmd.GetName(), Type: typeNameString(column.GetTypeName())}}}
		target := column.GetTypeName()
		alter.PGColumnTypeModifiers = pgColumnTypeModifiers(target.GetTypmods())
		if names := target.GetNames(); len(names) == 2 && !target.GetPctType() {
			alter.PGColumnType = spec.PGColumnTypeTarget{Schema: stringNodeValue(names[0]), Name: stringNodeValue(names[1]), Array: len(target.GetArrayBounds()) > 0}
		}
		if clause := column.GetCollClause(); clause != nil {
			alter.PGColumnCollation = &spec.PGColumnCollation{}
			if names := clause.GetCollname(); len(names) == 2 {
				alter.PGColumnCollation.Schema = stringNodeValue(names[0])
				alter.PGColumnCollation.Name = stringNodeValue(names[1])
			}
		}
		if column.GetRawDefault() != nil {
			alter.Options = map[string]string{"has_using": "true"}
		}
		return alter, true, nil
	case pg_query.AlterTableType_AT_ColumnDefault:
		action := "set_default"
		if cmd.GetDef() == nil {
			action = "drop_default"
		}
		return spec.Alter{Action: action, Name: cmd.GetName(), Column: &spec.AlterColumn{OldName: cmd.GetName(), Change: &spec.AlterColumnChange{TouchesDefault: true}}, PGColumnTransition: pgColumnTransitionFromCmd(cmd)}, true, nil
	case pg_query.AlterTableType_AT_SetNotNull:
		return spec.Alter{Action: "set_not_null", Name: cmd.GetName(), Column: &spec.AlterColumn{OldName: cmd.GetName(), Definition: &spec.Column{Name: cmd.GetName(), NotNull: true}, Change: &spec.AlterColumnChange{TouchesNullability: true}}, PGColumnTransition: pgColumnTransitionFromCmd(cmd)}, true, nil
	case pg_query.AlterTableType_AT_DropNotNull:
		return spec.Alter{Action: "drop_not_null", Name: cmd.GetName(), Column: &spec.AlterColumn{OldName: cmd.GetName(), Definition: &spec.Column{Name: cmd.GetName(), NotNull: false}, Change: &spec.AlterColumnChange{TouchesNullability: true}}, PGColumnTransition: pgColumnTransitionFromCmd(cmd)}, true, nil
	case pg_query.AlterTableType_AT_ChangeOwner:
		target := pgRoleSelection(cmd.GetNewowner())
		if !target.Valid() {
			return spec.Alter{}, false, &spec.UnsupportedDetail{Feature: "changeowner", Reason: "postgresql alter table owner role is missing"}
		}
		return spec.Alter{Action: "change_owner", PGTableOwner: target}, true, nil
	case pg_query.AlterTableType_AT_EnableTrig:
		name := cmd.GetName()
		if name != "" {
			return spec.Alter{Action: "enable_trigger", Name: name, Options: map[string]string{"trigger": name}}, true, nil
		}
		return spec.Alter{Action: "enable_trigger", Options: map[string]string{"trigger_scope": "user"}}, true, nil
	case pg_query.AlterTableType_AT_EnableTrigAll:
		return spec.Alter{Action: "enable_trigger", Options: map[string]string{"trigger_scope": "all"}}, true, nil
	case pg_query.AlterTableType_AT_EnableTrigUser:
		return spec.Alter{Action: "enable_trigger", Options: map[string]string{"trigger_scope": "user"}}, true, nil
	case pg_query.AlterTableType_AT_DisableTrig:
		name := cmd.GetName()
		if name != "" {
			return spec.Alter{Action: "disable_trigger", Name: name, Options: map[string]string{"trigger": name}}, true, nil
		}
		return spec.Alter{Action: "disable_trigger", Options: map[string]string{"trigger_scope": "user"}}, true, nil
	case pg_query.AlterTableType_AT_DisableTrigAll:
		return spec.Alter{Action: "disable_trigger", Options: map[string]string{"trigger_scope": "all"}}, true, nil
	case pg_query.AlterTableType_AT_DisableTrigUser:
		return spec.Alter{Action: "disable_trigger", Options: map[string]string{"trigger_scope": "user"}}, true, nil
	case pg_query.AlterTableType_AT_EnableReplicaTrig:
		name := cmd.GetName()
		return spec.Alter{Action: "enable_replica_trigger", Name: name, Options: map[string]string{"trigger": name, "trigger_mode": "replica"}}, true, nil
	case pg_query.AlterTableType_AT_EnableAlwaysTrig:
		name := cmd.GetName()
		return spec.Alter{Action: "enable_always_trigger", Name: name, Options: map[string]string{"trigger": name, "trigger_mode": "always"}}, true, nil
	case pg_query.AlterTableType_AT_EnableRule:
		name := cmd.GetName()
		return spec.Alter{Action: "enable_rule", Name: name, Options: map[string]string{"rule": name}}, true, nil
	case pg_query.AlterTableType_AT_DisableRule:
		name := cmd.GetName()
		return spec.Alter{Action: "disable_rule", Name: name, Options: map[string]string{"rule": name}}, true, nil
	case pg_query.AlterTableType_AT_EnableReplicaRule:
		name := cmd.GetName()
		return spec.Alter{Action: "enable_replica_rule", Name: name, Options: map[string]string{"rule": name, "rule_mode": "replica"}}, true, nil
	case pg_query.AlterTableType_AT_EnableAlwaysRule:
		name := cmd.GetName()
		return spec.Alter{Action: "enable_always_rule", Name: name, Options: map[string]string{"rule": name, "rule_mode": "always"}}, true, nil
	case pg_query.AlterTableType_AT_ReplicaIdentity:
		identity, indexName := replicaIdentityFromDef(cmd.GetDef())
		if identity == "" {
			return spec.Alter{}, false, &spec.UnsupportedDetail{Feature: "replicaidentity", Reason: "postgresql alter table replica identity payload is missing"}
		}
		options := map[string]string{"identity": identity}
		if indexName != "" {
			options["index"] = indexName
		}
		return spec.Alter{Action: "replica_identity", Name: indexName, Options: options}, true, nil
	case pg_query.AlterTableType_AT_AttachPartition:
		partName := ""
		hasBounds := false
		var partTarget *spec.PGDestructiveTableTarget
		if def := cmd.GetDef(); def != nil {
			if pc := def.GetPartitionCmd(); pc != nil {
				if rv := pc.GetName(); rv != nil {
					partName = rv.GetRelname()
					if table := tableFromRangeVar(rv); table != nil {
						partTarget = &spec.PGDestructiveTableTarget{
							Table:            *table,
							CatalogQualified: rv.GetCatalogname() != "",
						}
					}
				}
				hasBounds = pc.GetBound() != nil
			}
		}
		if partName == "" {
			return spec.Alter{}, false, &spec.UnsupportedDetail{Feature: "attachpartition", Reason: "postgresql alter table attach partition name is missing"}
		}
		return spec.Alter{
			Action:            "attach_partition",
			Name:              partName,
			PGPartitionTarget: partTarget,
			Options:           map[string]string{"partition": partName, "has_bounds": strconv.FormatBool(hasBounds)},
		}, true, nil
	case pg_query.AlterTableType_AT_DetachPartition:
		partName := ""
		var partTarget *spec.PGDestructiveTableTarget
		if def := cmd.GetDef(); def != nil {
			if pc := def.GetPartitionCmd(); pc != nil {
				if rv := pc.GetName(); rv != nil {
					partName = rv.GetRelname()
					if table := tableFromRangeVar(rv); table != nil {
						partTarget = &spec.PGDestructiveTableTarget{
							Table:            *table,
							CatalogQualified: rv.GetCatalogname() != "",
						}
					}
				}
			}
		}
		if partName == "" {
			return spec.Alter{}, false, &spec.UnsupportedDetail{Feature: "detachpartition", Reason: "postgresql alter table detach partition name is missing"}
		}
		return spec.Alter{
			Action:            "detach_partition",
			Name:              partName,
			PGPartitionTarget: partTarget,
			Options:           map[string]string{"partition": partName},
		}, true, nil
	case pg_query.AlterTableType_AT_SetLogged:
		return spec.Alter{Action: "set_logged", Options: map[string]string{"logged": "true"}}, true, nil
	case pg_query.AlterTableType_AT_SetUnLogged:
		return spec.Alter{Action: "set_unlogged", Options: map[string]string{"logged": "false"}}, true, nil
	case pg_query.AlterTableType_AT_SetTableSpace:
		tablespace := cmd.GetName()
		return spec.Alter{Action: "set_tablespace", Options: map[string]string{"tablespace": tablespace}}, true, nil
	case pg_query.AlterTableType_AT_SetAccessMethod:
		method := cmd.GetName()
		options := map[string]string{}
		if method == "" {
			options["access_method"] = "default"
			options["is_default"] = "true"
		} else {
			options["access_method"] = method
			options["is_default"] = "false"
		}
		return spec.Alter{Action: "set_access_method", Options: options}, true, nil
	case pg_query.AlterTableType_AT_EnableRowSecurity:
		return spec.Alter{Action: "enable_rls"}, true, nil
	case pg_query.AlterTableType_AT_DisableRowSecurity:
		return spec.Alter{Action: "disable_rls"}, true, nil
	case pg_query.AlterTableType_AT_ForceRowSecurity:
		return spec.Alter{Action: "force_rls"}, true, nil
	case pg_query.AlterTableType_AT_NoForceRowSecurity:
		return spec.Alter{Action: "no_force_rls"}, true, nil
	case pg_query.AlterTableType_AT_SetRelOptions, pg_query.AlterTableType_AT_ResetRelOptions:
		items := cmd.GetDef().GetList().GetItems()
		reset := cmd.GetSubtype() == pg_query.AlterTableType_AT_ResetRelOptions
		action, countKey := "set_reloptions", "option_count"
		if reset {
			action, countKey = "reset_reloptions", "reset_count"
		}
		return spec.Alter{Action: action, Options: map[string]string{countKey: strconv.Itoa(len(items)), "has_reloptions": "true"},
			PGTableReloptions: pgTableReloptions(items, reset, false)}, true, nil
	case pg_query.AlterTableType_AT_SetStatistics:
		kind := "default"
		if cmd.GetDef() != nil {
			kind = "value"
		}
		return spec.Alter{
			Action:         "set_statistics",
			Name:           cmd.GetName(),
			PGColumnTuning: pgColumnTuningFromCmd(cmd),
			Options: map[string]string{
				"column":                 cmd.GetName(),
				"statistics_target_kind": kind,
				"has_statistics_target":  "true",
			},
		}, true, nil
	case pg_query.AlterTableType_AT_SetOptions:
		count := 0
		if defNode := cmd.GetDef(); defNode != nil {
			if list := defNode.GetList(); list != nil {
				count = len(list.GetItems())
			}
		}
		return spec.Alter{
			Action:         "set_column_options",
			Name:           cmd.GetName(),
			PGColumnTuning: pgColumnTuningFromCmd(cmd),
			Options: map[string]string{
				"column":             cmd.GetName(),
				"option_count":       strconv.Itoa(count),
				"has_column_options": "true",
			},
		}, true, nil
	case pg_query.AlterTableType_AT_ResetOptions:
		count := 0
		if defNode := cmd.GetDef(); defNode != nil {
			if list := defNode.GetList(); list != nil {
				count = len(list.GetItems())
			}
		}
		return spec.Alter{
			Action:         "reset_column_options",
			Name:           cmd.GetName(),
			PGColumnTuning: pgColumnTuningFromCmd(cmd),
			Options: map[string]string{
				"column":             cmd.GetName(),
				"reset_count":        strconv.Itoa(count),
				"has_column_options": "true",
			},
		}, true, nil
	case pg_query.AlterTableType_AT_SetStorage:
		storageKind := ""
		if defNode := cmd.GetDef(); defNode != nil {
			if s := defNode.GetString_(); s != nil {
				storageKind = s.GetSval()
			}
		}
		return spec.Alter{
			Action: "set_storage",
			Name:   cmd.GetName(),
			Options: map[string]string{
				"column":              cmd.GetName(),
				"storage_kind":        storageKind,
				"has_storage_setting": "true",
			},
		}, true, nil
	case pg_query.AlterTableType_AT_SetCompression:
		var method *string
		if value := cmd.GetDef().GetString_(); value != nil {
			name := value.GetSval()
			method = &name
		}
		return spec.Alter{
			Action:              "set_compression",
			Name:                cmd.GetName(),
			PGCompressionMethod: method,
			Options: map[string]string{
				"column":          cmd.GetName(),
				"has_compression": "true",
			},
		}, true, nil
	case pg_query.AlterTableType_AT_ClusterOn:
		indexName := cmd.GetName()
		return spec.Alter{
			Action: "cluster_on",
			Name:   indexName,
			Options: map[string]string{
				"index":             indexName,
				"has_cluster_index": "true",
			},
		}, true, nil
	case pg_query.AlterTableType_AT_DropCluster:
		return spec.Alter{
			Action: "set_without_cluster",
			Options: map[string]string{
				"has_cluster_index": "false",
			},
		}, true, nil
	case pg_query.AlterTableType_AT_DetachPartitionFinalize:
		partName := ""
		if def := cmd.GetDef(); def != nil {
			if pc := def.GetPartitionCmd(); pc != nil {
				if rv := pc.GetName(); rv != nil {
					partName = rv.GetRelname()
				}
			}
		}
		return spec.Alter{
			Action: "detach_partition_finalize",
			Name:   partName,
			Options: map[string]string{
				"partition": partName,
				"finalize":  "true",
			},
		}, true, nil
	case pg_query.AlterTableType_AT_AddInherit:
		parentTable := ""
		if def := cmd.GetDef(); def != nil {
			if rv := def.GetRangeVar(); rv != nil {
				parentTable = rv.GetRelname()
			}
		}
		if parentTable == "" {
			return spec.Alter{}, false, &spec.UnsupportedDetail{Feature: "addinherit", Reason: "postgresql alter table add inherit parent table is missing"}
		}
		return spec.Alter{
			Action: "add_inherit",
			Name:   parentTable,
			Options: map[string]string{
				"parent_table": parentTable,
				"relationship": "inheritance",
			},
		}, true, nil
	case pg_query.AlterTableType_AT_DropInherit:
		parentTable := ""
		if def := cmd.GetDef(); def != nil {
			if rv := def.GetRangeVar(); rv != nil {
				parentTable = rv.GetRelname()
			}
		}
		if parentTable == "" {
			return spec.Alter{}, false, &spec.UnsupportedDetail{Feature: "dropinherit", Reason: "postgresql alter table drop inherit parent table is missing"}
		}
		return spec.Alter{
			Action: "drop_inherit",
			Name:   parentTable,
			Options: map[string]string{
				"parent_table": parentTable,
				"relationship": "inheritance",
			},
		}, true, nil
	case pg_query.AlterTableType_AT_AddOf:
		typeName := ""
		if def := cmd.GetDef(); def != nil {
			if tn := def.GetTypeName(); tn != nil {
				typeName = typeNameString(tn)
			}
		}
		if typeName == "" {
			return spec.Alter{}, false, &spec.UnsupportedDetail{Feature: "addof", Reason: "postgresql alter table add of type name is missing"}
		}
		return spec.Alter{
			Action: "add_of_type",
			Name:   typeName,
			Options: map[string]string{
				"type":         typeName,
				"relationship": "typed_table",
			},
		}, true, nil
	case pg_query.AlterTableType_AT_DropOf:
		return spec.Alter{
			Action: "drop_of_type",
			Options: map[string]string{
				"relationship": "typed_table",
			},
		}, true, nil
	case pg_query.AlterTableType_AT_AlterConstraint:
		constraint := cmd.GetDef().GetConstraint()
		if constraint == nil {
			return spec.Alter{}, false, &spec.UnsupportedDetail{Feature: "alterconstraint", Reason: "postgresql alter constraint payload is missing"}
		}
		if constraint.GetContype() != pg_query.ConstrType_CONSTR_FOREIGN {
			return spec.Alter{}, false, &spec.UnsupportedDetail{Feature: "alterconstraint", Reason: "postgresql alter constraint type is not foreign_key"}
		}
		action := "alter_constraint_deferrable"
		if constraint.GetInitdeferred() {
			action = "alter_constraint_initially_deferred"
		}
		return spec.Alter{
			Action: action,
			Name:   constraint.GetConname(),
			Options: map[string]string{
				"constraint_type":    "foreign_key",
				"deferrable":         strconv.FormatBool(constraint.GetDeferrable()),
				"initially_deferred": strconv.FormatBool(constraint.GetInitdeferred()),
			},
		}, true, nil
	case pg_query.AlterTableType_AT_DropOids:
		return spec.Alter{Action: "set_without_oids"}, true, nil
	default:
		return spec.Alter{}, false, &spec.UnsupportedDetail{Feature: alterSubtypeFeature(cmd.GetSubtype()), Reason: "postgresql alter table command is not in the approved v1 whitelist"}
	}
}

func extractAlterIndexStmt(statement spec.Statement, stmt *pg_query.AlterTableStmt) spec.Statement {
	if len(stmt.GetCmds()) == 1 && stmt.GetCmds()[0].GetAlterTableCmd().GetSubtype() == pg_query.AlterTableType_AT_AttachPartition {
		parent := stmt.GetRelation()
		child := stmt.GetCmds()[0].GetAlterTableCmd().GetDef().GetPartitionCmd().GetName()
		p, c := tableFromRangeVar(parent), tableFromRangeVar(child)
		if p == nil || c == nil {
			return unsupportedStatement(statement, "alter_index", "postgresql index attachment target is missing")
		}
		statement.DDL = &spec.DDL{Operation: spec.DDLOperationAlterIndex, ObjectType: "index", ObjectName: p.Name,
			Alter: []spec.Alter{{Action: "attach_partition"}}, PGIndexAttachment: &spec.PGIndexAttachment{
				Parent: spec.PGDestructiveTableTarget{Table: *p, CatalogQualified: parent.GetCatalogname() != ""},
				Child:  spec.PGDestructiveTableTarget{Table: *c, CatalogQualified: child.GetCatalogname() != ""},
			}}
		return statement
	}
	if len(stmt.GetCmds()) == 0 {
		return unsupportedStatement(statement, "alter_index", "postgresql alter index statement has no commands")
	}
	table := tableFromRangeVar(stmt.GetRelation())
	objectName := ""
	if table != nil {
		objectName = table.Name
	}
	for _, item := range stmt.GetCmds() {
		cmd := item.GetAlterTableCmd()
		if cmd == nil {
			continue
		}
		switch cmd.GetSubtype() {
		case pg_query.AlterTableType_AT_SetTableSpace:
			tablespace := cmd.GetName()
			statement.DDL = &spec.DDL{
				Operation:  spec.DDLOperationAlterIndex,
				ObjectName: objectName,
				ObjectType: "index",
				Options:    map[string]string{"action": "set_tablespace", "tablespace": tablespace},
			}
			if table != nil && len(stmt.GetCmds()) == 1 {
				statement.DDL.PGIndexDestination = &spec.PGIndexDestinationTarget{
					Source: spec.PGDestructiveTableTarget{Table: *table, CatalogQualified: stmt.GetRelation().GetCatalogname() != ""},
					Action: "set_tablespace", Destination: tablespace, IfExists: stmt.GetMissingOk(),
				}
			}
			return statement
		case pg_query.AlterTableType_AT_SetRelOptions, pg_query.AlterTableType_AT_ResetRelOptions:
			items := cmd.GetDef().GetList().GetItems()
			if table == nil || len(stmt.GetCmds()) != 1 || len(items) == 0 {
				return unsupportedStatement(statement, "alter_index", "postgresql index storage option target or action is unmodeled")
			}
			reset := cmd.GetSubtype() == pg_query.AlterTableType_AT_ResetRelOptions
			alter := spec.Alter{Action: "set_options", PGTableReloptions: pgTableReloptions(items, reset, false)}
			if reset {
				alter.Action = "reset_options"
			} else {
				for i, item := range items {
					option := &alter.PGTableReloptions[i]
					if option.Namespace == "" && option.Name == "deduplicate_items" {
						option.Value = pgBooleanReloptionValue(item.GetDefElem().GetArg())
					}
				}
			}
			statement.DDL = &spec.DDL{Operation: spec.DDLOperationAlterIndex, ObjectType: "index", ObjectName: objectName,
				Table: table, PGTableIfExists: stmt.GetMissingOk(), PGTableCatalogQualified: stmt.GetRelation().GetCatalogname() != "",
				Alter: []spec.Alter{alter}}
			return statement
		default:
			return unsupportedStatement(statement, "alter_index", fmt.Sprintf("postgresql alter index command %s is deferred", cmd.GetSubtype()))
		}
	}
	return unsupportedStatement(statement, "alter_index", "postgresql alter index statement has no supported commands")
}
