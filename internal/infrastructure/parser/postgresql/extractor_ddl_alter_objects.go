//go:build postgresql

package postgresql

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
	pg_query "github.com/pganalyze/pg_query_go/v6"
)

func extractRenameStmt(statement spec.Statement, stmt *pg_query.RenameStmt) spec.Statement {
	if stmt == nil {
		return unsupportedStatement(statement, "rename", "postgresql rename statement payload is missing")
	}

	switch stmt.GetRenameType() {
	case pg_query.ObjectType_OBJECT_FOREIGN_TABLE:
		statement.DDL = &spec.DDL{Operation: spec.DDLOperationAlterForeignTable, ObjectName: rangeVarName(stmt.GetRelation()), ObjectType: "foreign_table",
			PGForeignTableChange: pgForeignTableChange(stmt.GetRelation(), "rename", stmt.GetNewname(), stmt.GetMissingOk())}
		return statement
	case pg_query.ObjectType_OBJECT_FDW:
		name := objectNameFromObjectWithArgsOrList(stmt.GetObject())
		statement.DDL = &spec.DDL{Operation: spec.DDLOperationAlterForeignDataWrapper, ObjectName: name, ObjectType: "foreign_data_wrapper",
			PGWrapperChange: &spec.PGWrapperChange{Name: name, RenameTo: stmt.GetNewname()}}
		return statement
	case pg_query.ObjectType_OBJECT_SEQUENCE:
		decl := pgSequenceChange(stmt.GetRelation(), nil, stmt.GetMissingOk(), false)
		decl.RenameTo = stmt.GetNewname()
		statement.DDL = &spec.DDL{Operation: spec.DDLOperationAlterSequence, ObjectName: rangeVarName(stmt.GetRelation()), ObjectType: "sequence", PGSequenceChange: decl}
		return statement
	case pg_query.ObjectType_OBJECT_POLICY:
		statement.DDL = &spec.DDL{Operation: spec.DDLOperationAlterPolicy, ObjectType: "policy", ObjectName: stmt.GetSubname(), Table: tableFromRangeVar(stmt.GetRelation()),
			PGPolicyChange: pgPolicyChangeDeclaration(stmt.GetRelation(), stmt.GetSubname(), stmt.GetNewname())}
		return statement
	case pg_query.ObjectType_OBJECT_PUBLICATION:
		name := stringNodeValue(stmt.GetObject())
		statement.DDL = &spec.DDL{
			Operation: spec.DDLOperationAlterPublication, ObjectName: name, ObjectType: "publication",
			Options:             map[string]string{"action": "rename", "new_name": stmt.GetNewname()},
			PGPublicationChange: &spec.PGPublicationChange{Name: name, Action: "rename", RenameTo: stmt.GetNewname()},
		}
		return statement
	case pg_query.ObjectType_OBJECT_SUBSCRIPTION:
		name := stringNodeValue(stmt.GetObject())
		statement.DDL = &spec.DDL{
			Operation: spec.DDLOperationAlterSubscription, ObjectName: name, ObjectType: "subscription",
			Options:              map[string]string{"action": "rename", "new_name": stmt.GetNewname()},
			PGSubscriptionChange: &spec.PGSubscriptionChange{Name: name, Action: "rename", RenameTo: stmt.GetNewname()},
		}
		return statement
	case pg_query.ObjectType_OBJECT_TYPE:
		objectName := ""
		if stmt.GetRelation() != nil {
			objectName = stmt.GetRelation().GetRelname()
		}
		if objectName == "" {
			objectName = renameObjectTypeName(stmt)
		}
		statement.DDL = &spec.DDL{
			PGTypeChange: pgTypeChangeDeclaration(stmt.GetObject().GetList().GetItems(), "rename", stmt.GetNewname()),
			Operation:    spec.DDLOperationAlterType,
			ObjectName:   objectName,
			ObjectType:   "type",
			Options:      map[string]string{"type_kind": "composite", "action": "rename", "new_name": stmt.GetNewname()},
		}
		return statement
	case pg_query.ObjectType_OBJECT_ATTRIBUTE:
		typeName := ""
		if rng := stmt.GetRelation(); rng != nil {
			typeName = rng.GetRelname()
		}
		statement.DDL = &spec.DDL{
			PGComposite: pgCompositeAttributeDeclaration(stmt.GetRelation(), "rename_attribute", stmt.GetSubname(), stmt.GetNewname(), stmt.GetMissingOk()),
			Operation:   spec.DDLOperationAlterType,
			ObjectName:  typeName,
			ObjectType:  "type",
			Options: map[string]string{
				"type_kind": "composite",
				"action":    "rename_attribute",
				"attribute": stmt.GetSubname(),
				"new_name":  stmt.GetNewname(),
			},
		}
		return statement
	case pg_query.ObjectType_OBJECT_DOMAIN:
		objectName := renameObjectDomainName(stmt)
		statement.DDL = &spec.DDL{
			Operation:  spec.DDLOperationAlterDomain,
			ObjectName: objectName,
			ObjectType: "domain",
			Options:    map[string]string{"action": "rename", "new_name": stmt.GetNewname()},
		}
		return statement
	case pg_query.ObjectType_OBJECT_VIEW:
		objectName := ""
		if stmt.GetRelation() != nil {
			objectName = stmt.GetRelation().GetRelname()
		}
		statement.DDL = &spec.DDL{
			Operation:             spec.DDLOperationAlterView,
			ObjectName:            objectName,
			PGViewNamespaceSource: pgViewNamespaceSource(stmt.GetRelation(), stmt.GetMissingOk()),
			ObjectType:            "view",
			Options:               map[string]string{"action": "rename_view", "new_name": stmt.GetNewname()},
		}
		return statement
	case pg_query.ObjectType_OBJECT_SCHEMA:
		objectName := renameObjectSchemaName(stmt)
		statement.DDL = &spec.DDL{
			Operation:  spec.DDLOperationAlterSchema,
			ObjectName: objectName,
			ObjectType: "schema",
			Options:    map[string]string{"action": "rename", "new_name": stmt.GetNewname()},
		}
		return statement
	case pg_query.ObjectType_OBJECT_MATVIEW:
		objectName := ""
		if stmt.GetRelation() != nil {
			objectName = stmt.GetRelation().GetRelname()
		}
		statement.DDL = &spec.DDL{
			Operation:             spec.DDLOperationAlterMaterializedView,
			ObjectName:            objectName,
			PGViewNamespaceSource: pgViewNamespaceSource(stmt.GetRelation(), stmt.GetMissingOk()),
			ObjectType:            "materialized_view",
			Options:               map[string]string{"action": "rename", "new_name": stmt.GetNewname()},
		}
		return statement
	case pg_query.ObjectType_OBJECT_EVENT_TRIGGER:
		return extractRenameEventTrigger(statement, stmt)
	case pg_query.ObjectType_OBJECT_RULE:
		return extractRenameRule(statement, stmt)
	case pg_query.ObjectType_OBJECT_COLLATION:
		target := pgCollationName(stmt.GetObject())
		if target.Name == "" {
			target.Name = renameObjectCollationName(stmt)
		}
		objectName := target.Name
		statement.DDL = &spec.DDL{
			PGCollationChange: &spec.PGCollationChangeTarget{Source: target, Action: "rename", Destination: stmt.GetNewname(), Owner: spec.PGTableOwnerTarget{}},
			Operation:         spec.DDLOperationAlterCollation,
			ObjectName:        objectName,
			ObjectType:        "collation",
			Options:           map[string]string{"action": "rename", "new_name": stmt.GetNewname()},
		}
		return statement
	case pg_query.ObjectType_OBJECT_STATISTIC_EXT:
		objectName := renameObjectCollationName(stmt)
		statement.DDL = &spec.DDL{
			Operation:  spec.DDLOperationAlterStatistics,
			ObjectName: objectName,
			ObjectType: "statistics",
			Options:    map[string]string{"action": "rename", "new_name": stmt.GetNewname()},
		}
		return statement
	case pg_query.ObjectType_OBJECT_AGGREGATE:
		objectName := objectNameFromObjectWithArgsOrList(stmt.GetObject())
		statement.DDL = &spec.DDL{
			Operation:  spec.DDLOperationAlterAggregate,
			ObjectName: objectName,
			ObjectType: "aggregate",
			Options:    map[string]string{"action": "rename", "new_name": stmt.GetNewname()},
		}
		return statement
	case pg_query.ObjectType_OBJECT_CONVERSION:
		objectName := renameObjectCollationName(stmt)
		statement.DDL = &spec.DDL{
			Operation:  spec.DDLOperationAlterConversion,
			ObjectName: objectName,
			ObjectType: "conversion",
			Options:    map[string]string{"action": "rename", "new_name": stmt.GetNewname()},
		}
		return statement
	case pg_query.ObjectType_OBJECT_OPFAMILY:
		objectName, am := opNameAndAccessMethod(stmt.GetObject())
		statement.DDL = &spec.DDL{
			PGOperatorFamilyChange: pgOperatorFamilyChange(stmt.GetObject(), "rename", stmt.GetNewname(), spec.PGTableOwnerTarget{}),
			Operation:              spec.DDLOperationAlterOperatorFamily,
			ObjectName:             objectName,
			ObjectType:             "operator_family",
			Options:                map[string]string{"action": "rename", "new_name": stmt.GetNewname(), "access_method": am},
		}
		return statement
	case pg_query.ObjectType_OBJECT_OPCLASS:
		objectName, am := opNameAndAccessMethod(stmt.GetObject())
		statement.DDL = &spec.DDL{
			Operation:  spec.DDLOperationAlterOperatorClass,
			ObjectName: objectName,
			ObjectType: "operator_class",
			Options:    map[string]string{"action": "rename", "new_name": stmt.GetNewname(), "access_method": am},
		}
		return statement

	case pg_query.ObjectType_OBJECT_TSCONFIGURATION:
		objectName := renameObjectCollationName(stmt)
		statement.DDL = &spec.DDL{
			PGTextSearchChange: pgTextSearchTarget(stmt.GetObject(), "configuration", "rename", stmt.GetNewname(), spec.PGTableOwnerTarget{}),
			Operation:          spec.DDLOperationAlterTextSearchConfiguration,
			ObjectName:         objectName,
			ObjectType:         "text_search_configuration",
			Options:            map[string]string{"action": "rename", "new_name": stmt.GetNewname()},
		}
		return statement
	case pg_query.ObjectType_OBJECT_TSDICTIONARY:
		objectName := renameObjectCollationName(stmt)
		statement.DDL = &spec.DDL{
			PGTextSearchChange: pgTextSearchTarget(stmt.GetObject(), "dictionary", "rename", stmt.GetNewname(), spec.PGTableOwnerTarget{}),
			Operation:          spec.DDLOperationAlterTextSearchDictionary,
			ObjectName:         objectName,
			ObjectType:         "text_search_dictionary",
			Options:            map[string]string{"action": "rename", "new_name": stmt.GetNewname()},
		}
		return statement
	case pg_query.ObjectType_OBJECT_TSPARSER:
		objectName := renameObjectCollationName(stmt)
		statement.DDL = &spec.DDL{
			Operation:  spec.DDLOperationAlterTextSearchParser,
			ObjectName: objectName,
			ObjectType: "text_search_parser",
			Options:    map[string]string{"action": "rename", "new_name": stmt.GetNewname()},
		}
		return statement
	case pg_query.ObjectType_OBJECT_TSTEMPLATE:
		objectName := renameObjectCollationName(stmt)
		statement.DDL = &spec.DDL{
			Operation:  spec.DDLOperationAlterTextSearchTemplate,
			ObjectName: objectName,
			ObjectType: "text_search_template",
			Options:    map[string]string{"action": "rename", "new_name": stmt.GetNewname()},
		}
		return statement
	default:
	}

	if stmt.GetRelation() == nil {
		return unsupportedStatement(statement, "rename", "postgresql rename statement relation target is missing")
	}

	table := tableFromRangeVar(stmt.GetRelation())
	switch stmt.GetRenameType() {
	case pg_query.ObjectType_OBJECT_COLUMN:
		if stmt.GetRelationType() == pg_query.ObjectType_OBJECT_FOREIGN_TABLE {
			decl := pgForeignTableChange(stmt.GetRelation(), "rename_column", stmt.GetNewname(), stmt.GetMissingOk())
			decl.Column = stmt.GetSubname()
			statement.DDL = &spec.DDL{Operation: spec.DDLOperationAlterForeignTable, ObjectName: rangeVarName(stmt.GetRelation()),
				ObjectType: "foreign_table", PGForeignTableChange: decl}
			return statement
		}
		statement.DDL = &spec.DDL{
			Operation:               spec.DDLOperationAlterTable,
			PGTableIfExists:         stmt.GetRelationType() == pg_query.ObjectType_OBJECT_TABLE && stmt.GetMissingOk(),
			PGTableCatalogQualified: stmt.GetRelation().GetCatalogname() != "",
			PGTableOnly:             !stmt.GetRelation().GetInh(),
			Table:                   table,
			Alter: []spec.Alter{{
				Action: "rename_column",
				Name:   stmt.GetSubname(),
				Column: &spec.AlterColumn{
					OldName:    stmt.GetSubname(),
					Definition: &spec.Column{Name: stmt.GetNewname()},
				},
			}},
		}
		return statement
	case pg_query.ObjectType_OBJECT_TABLE:
		statement.DDL = &spec.DDL{
			Operation:               spec.DDLOperationAlterTable,
			PGTableIfExists:         stmt.GetMissingOk(),
			PGTableCatalogQualified: stmt.GetRelation().GetCatalogname() != "",
			Table:                   table,
			Alter:                   []spec.Alter{{Action: "rename_table", Name: table.Name, Options: map[string]string{"new_name": stmt.GetNewname()}}},
		}
		return statement
	case pg_query.ObjectType_OBJECT_INDEX:
		var objectName string
		if table != nil {
			objectName = table.Name
		}
		options := map[string]string{"action": "rename", "new_name": stmt.GetNewname()}
		if table != nil && strings.TrimSpace(table.Schema) != "" {
			options["schema"] = strings.TrimSpace(table.Schema)
		}
		statement.DDL = &spec.DDL{
			Operation:  spec.DDLOperationAlterIndex,
			ObjectName: objectName,
			ObjectType: "index",
			Options:    options,
		}
		if table != nil {
			statement.DDL.PGIndexDestination = &spec.PGIndexDestinationTarget{
				Source: spec.PGDestructiveTableTarget{Table: *table, CatalogQualified: stmt.GetRelation().GetCatalogname() != ""},
				Action: "rename", Destination: stmt.GetNewname(), IfExists: stmt.GetMissingOk(),
			}
		}
		return statement
	default:
		return unsupportedStatement(statement, "rename", "postgresql rename target is not covered by audited semantics")
	}
}

func extractAlterObjectSchemaStmt(statement spec.Statement, stmt *pg_query.AlterObjectSchemaStmt) spec.Statement {
	if stmt == nil {
		return unsupportedStatement(statement, "alter_table", "postgresql alter object schema statement payload is missing")
	}
	if stmt.GetObjectType() == pg_query.ObjectType_OBJECT_FOREIGN_TABLE {
		statement.DDL = &spec.DDL{Operation: spec.DDLOperationAlterForeignTable, ObjectName: rangeVarName(stmt.GetRelation()), ObjectType: "foreign_table",
			PGForeignTableChange: pgForeignTableChange(stmt.GetRelation(), "set_schema", stmt.GetNewschema(), stmt.GetMissingOk())}
		return statement
	}
	if stmt.GetObjectType() == pg_query.ObjectType_OBJECT_SEQUENCE {
		decl := pgSequenceChange(stmt.GetRelation(), nil, stmt.GetMissingOk(), false)
		decl.MoveTo = stmt.GetNewschema()
		statement.DDL = &spec.DDL{Operation: spec.DDLOperationAlterSequence, ObjectName: rangeVarName(stmt.GetRelation()), ObjectType: "sequence", PGSequenceChange: decl}
		return statement
	}
	if stmt.GetObjectType() == pg_query.ObjectType_OBJECT_TYPE {
		return extractAlterTypeSetSchema(statement, stmt)
	}
	if stmt.GetObjectType() == pg_query.ObjectType_OBJECT_EXTENSION {
		objectName := ""
		if obj := stmt.GetObject(); obj != nil {
			if list := obj.GetList(); list != nil {
				objectName = firstStringFromNodes(list.GetItems())
			} else if s := obj.GetString_(); s != nil {
				objectName = s.GetSval()
			}
		}
		statement.DDL = &spec.DDL{
			Operation:  spec.DDLOperationAlterExtension,
			ObjectName: objectName,
			ObjectType: "extension",
			Options: map[string]string{
				"action":     "set_schema",
				"new_schema": stmt.GetNewschema(),
			},
		}
		return statement
	}
	if stmt.GetObjectType() == pg_query.ObjectType_OBJECT_VIEW {
		objectName := ""
		if stmt.GetRelation() != nil {
			objectName = stmt.GetRelation().GetRelname()
		}
		statement.DDL = &spec.DDL{
			Operation:             spec.DDLOperationAlterView,
			ObjectName:            objectName,
			PGViewNamespaceSource: pgViewNamespaceSource(stmt.GetRelation(), stmt.GetMissingOk()),
			ObjectType:            "view",
			Options: map[string]string{
				"action":     "set_schema",
				"new_schema": stmt.GetNewschema(),
			},
		}
		return statement
	}
	if stmt.GetObjectType() == pg_query.ObjectType_OBJECT_MATVIEW {
		objectName := ""
		if stmt.GetRelation() != nil {
			objectName = stmt.GetRelation().GetRelname()
		}
		statement.DDL = &spec.DDL{
			Operation:             spec.DDLOperationAlterMaterializedView,
			ObjectName:            objectName,
			PGViewNamespaceSource: pgViewNamespaceSource(stmt.GetRelation(), stmt.GetMissingOk()),
			ObjectType:            "materialized_view",
			Options: map[string]string{
				"action":     "set_schema",
				"new_schema": stmt.GetNewschema(),
			},
		}
		return statement
	}
	if stmt.GetObjectType() == pg_query.ObjectType_OBJECT_COLLATION {
		target := pgCollationName(stmt.GetObject())
		if target.Name == "" {
			target.Name = alterObjectSchemaObjectName(stmt)
		}
		objectName := target.Name
		statement.DDL = &spec.DDL{
			PGCollationChange: &spec.PGCollationChangeTarget{Source: target, Action: "set_schema", Destination: stmt.GetNewschema(), Owner: spec.PGTableOwnerTarget{}},
			Operation:         spec.DDLOperationAlterCollation,
			ObjectName:        objectName,
			ObjectType:        "collation",
			Options: map[string]string{
				"action":     "set_schema",
				"new_schema": stmt.GetNewschema(),
			},
		}
		return statement
	}
	if stmt.GetObjectType() == pg_query.ObjectType_OBJECT_STATISTIC_EXT {
		objectName := alterObjectSchemaObjectName(stmt)
		statement.DDL = &spec.DDL{
			Operation:  spec.DDLOperationAlterStatistics,
			ObjectName: objectName,
			ObjectType: "statistics",
			Options: map[string]string{
				"action":     "set_schema",
				"new_schema": stmt.GetNewschema(),
			},
		}
		return statement
	}
	if stmt.GetObjectType() == pg_query.ObjectType_OBJECT_AGGREGATE {
		objectName := objectNameFromObjectWithArgsOrList(stmt.GetObject())
		statement.DDL = &spec.DDL{
			Operation:  spec.DDLOperationAlterAggregate,
			ObjectName: objectName,
			ObjectType: "aggregate",
			Options: map[string]string{
				"action":     "set_schema",
				"new_schema": stmt.GetNewschema(),
			},
		}
		return statement
	}
	if stmt.GetObjectType() == pg_query.ObjectType_OBJECT_OPERATOR {
		objectName := objectNameFromObjectWithArgsOrList(stmt.GetObject())
		statement.DDL = &spec.DDL{
			PGOperatorChange: pgOperatorChangeDeclaration(stmt.GetObject().GetObjectWithArgs(), "set_schema", stmt.GetNewschema(), spec.PGTableOwnerTarget{}),
			Operation:        spec.DDLOperationAlterOperator,
			ObjectName:       objectName,
			ObjectType:       "operator",
			Options: map[string]string{
				"action":     "set_schema",
				"new_schema": stmt.GetNewschema(),
			},
		}
		return statement
	}
	if stmt.GetObjectType() == pg_query.ObjectType_OBJECT_CONVERSION {
		objectName := alterObjectSchemaObjectName(stmt)
		statement.DDL = &spec.DDL{
			Operation:  spec.DDLOperationAlterConversion,
			ObjectName: objectName,
			ObjectType: "conversion",
			Options: map[string]string{
				"action":     "set_schema",
				"new_schema": stmt.GetNewschema(),
			},
		}
		return statement
	}
	if stmt.GetObjectType() == pg_query.ObjectType_OBJECT_OPFAMILY {
		objectName, am := opNameAndAccessMethod(stmt.GetObject())
		statement.DDL = &spec.DDL{
			PGOperatorFamilyChange: pgOperatorFamilyChange(stmt.GetObject(), "set_schema", stmt.GetNewschema(), spec.PGTableOwnerTarget{}),
			Operation:              spec.DDLOperationAlterOperatorFamily,
			ObjectName:             objectName,
			ObjectType:             "operator_family",
			Options: map[string]string{
				"action":        "set_schema",
				"new_schema":    stmt.GetNewschema(),
				"access_method": am,
			},
		}
		return statement
	}
	if stmt.GetObjectType() == pg_query.ObjectType_OBJECT_OPCLASS {
		objectName, am := opNameAndAccessMethod(stmt.GetObject())
		statement.DDL = &spec.DDL{
			Operation:  spec.DDLOperationAlterOperatorClass,
			ObjectName: objectName,
			ObjectType: "operator_class",
			Options: map[string]string{
				"action":        "set_schema",
				"new_schema":    stmt.GetNewschema(),
				"access_method": am,
			},
		}
		return statement
	}
	if stmt.GetObjectType() == pg_query.ObjectType_OBJECT_TSCONFIGURATION {
		objectName := alterObjectSchemaObjectName(stmt)
		statement.DDL = &spec.DDL{
			PGTextSearchChange: pgTextSearchTarget(stmt.GetObject(), "configuration", "set_schema", stmt.GetNewschema(), spec.PGTableOwnerTarget{}),
			Operation:          spec.DDLOperationAlterTextSearchConfiguration,
			ObjectName:         objectName,
			ObjectType:         "text_search_configuration",
			Options: map[string]string{
				"action":     "set_schema",
				"new_schema": stmt.GetNewschema(),
			},
		}
		return statement
	}
	if stmt.GetObjectType() == pg_query.ObjectType_OBJECT_TSDICTIONARY {
		objectName := alterObjectSchemaObjectName(stmt)
		statement.DDL = &spec.DDL{
			PGTextSearchChange: pgTextSearchTarget(stmt.GetObject(), "dictionary", "set_schema", stmt.GetNewschema(), spec.PGTableOwnerTarget{}),
			Operation:          spec.DDLOperationAlterTextSearchDictionary,
			ObjectName:         objectName,
			ObjectType:         "text_search_dictionary",
			Options: map[string]string{
				"action":     "set_schema",
				"new_schema": stmt.GetNewschema(),
			},
		}
		return statement
	}
	if stmt.GetObjectType() == pg_query.ObjectType_OBJECT_TSPARSER {
		objectName := alterObjectSchemaObjectName(stmt)
		statement.DDL = &spec.DDL{
			Operation:  spec.DDLOperationAlterTextSearchParser,
			ObjectName: objectName,
			ObjectType: "text_search_parser",
			Options: map[string]string{
				"action":     "set_schema",
				"new_schema": stmt.GetNewschema(),
			},
		}
		return statement
	}
	if stmt.GetObjectType() == pg_query.ObjectType_OBJECT_TSTEMPLATE {
		objectName := alterObjectSchemaObjectName(stmt)
		statement.DDL = &spec.DDL{
			Operation:  spec.DDLOperationAlterTextSearchTemplate,
			ObjectName: objectName,
			ObjectType: "text_search_template",
			Options: map[string]string{
				"action":     "set_schema",
				"new_schema": stmt.GetNewschema(),
			},
		}
		return statement
	}
	statement.DDL = &spec.DDL{
		Operation:               spec.DDLOperationAlterTable,
		PGTableIfExists:         stmt.GetObjectType() == pg_query.ObjectType_OBJECT_TABLE && stmt.GetMissingOk(),
		PGTableCatalogQualified: stmt.GetRelation().GetCatalogname() != "",
		Table:                   tableFromRangeVar(stmt.GetRelation()),
		Alter: []spec.Alter{{
			Action:  "set_schema",
			Options: map[string]string{"new_schema": stmt.GetNewschema()},
		}},
	}
	return statement
}

func extractAlterSeqStmt(statement spec.Statement, stmt *pg_query.AlterSeqStmt) spec.Statement {
	if stmt == nil {
		return unsupportedStatement(statement, "alter_sequence", "postgresql alter sequence statement payload is missing")
	}
	options := map[string]string{}
	for _, opt := range stmt.GetOptions() {
		elem := opt.GetDefElem()
		if elem == nil {
			continue
		}
		switch elem.GetDefname() {
		case "restart":
			options["restart"] = "true"
		case "cycle":
			if arg := elem.GetArg(); arg != nil {
				if b := arg.GetBoolean(); b != nil && b.GetBoolval() {
					options["cycle"] = "true"
				}
			}
		}
	}
	statement.DDL = &spec.DDL{
		PGSequenceChange: pgSequenceChange(stmt.GetSequence(), stmt.GetOptions(), stmt.GetMissingOk(), false),
		Operation:        spec.DDLOperationAlterSequence,
		ObjectName:       rangeVarName(stmt.GetSequence()),
		ObjectType:       "sequence",
		Options:          options,
	}
	return statement
}

func extractAlterEnumStmt(statement spec.Statement, stmt *pg_query.AlterEnumStmt) spec.Statement {
	if stmt == nil {
		return unsupportedStatement(statement, "alter_type", "postgresql alter enum type statement payload is missing")
	}
	objectName := firstStringFromTypeNameNodes(stmt.GetTypeName())
	if objectName == "" {
		return unsupportedStatement(statement, "alter_type", "postgresql alter enum type name is missing")
	}
	decl := pgAlterEnumDeclaration(stmt, statement.RawSQL)
	options := map[string]string{
		"type_kind": "enum", "action": "add_value", "value": decl.Value,
		"if_not_exists": strconv.FormatBool(decl.IfNotExists),
	}
	if decl.Old != nil {
		options["action"] = "rename_value"
	} else if decl.Neighbor != nil {
		options["placement"] = "before"
		if stmt.GetNewValIsAfter() {
			options["placement"] = "after"
		}
		options["neighbor"] = *decl.Neighbor
	}
	statement.DDL = &spec.DDL{
		PGAlterEnum: decl,
		Operation:   spec.DDLOperationAlterType,
		ObjectName:  objectName,
		ObjectType:  "type",
		Options:     options,
	}
	return statement
}

func extractAlterDomainStmt(statement spec.Statement, stmt *pg_query.AlterDomainStmt) spec.Statement {
	if stmt == nil {
		return unsupportedStatement(statement, "alter_domain", "postgresql alter domain statement payload is missing")
	}
	objectName := firstStringFromNodes(stmt.GetTypeName())
	if objectName == "" {
		return unsupportedStatement(statement, "alter_domain", "postgresql alter domain name is missing")
	}
	options := map[string]string{}
	switch stmt.GetSubtype() {
	case "T":
		if stmt.GetDef() != nil {
			options["action"] = "set_default"
			options["has_default"] = "true"
		} else {
			options["action"] = "drop_default"
		}
	case "O":
		options["action"] = "set_not_null"
		options["not_null"] = "true"
	case "N":
		options["action"] = "drop_not_null"
	case "C":
		options["action"] = "add_constraint"
		if stmt.GetName() != "" {
			options["constraint"] = stmt.GetName()
		}
		options["has_check"] = "true"
	case "X":
		options["action"] = "drop_constraint"
		if stmt.GetName() != "" {
			options["constraint"] = stmt.GetName()
		}
	case "V":
		options["action"] = "validate_constraint"
		if stmt.GetName() != "" {
			options["constraint"] = stmt.GetName()
		}
	default:
		return unsupportedStatement(statement, "alter_domain", fmt.Sprintf("postgresql alter domain subtype %q is not supported", stmt.GetSubtype()))
	}
	statement.DDL = &spec.DDL{
		Operation:  spec.DDLOperationAlterDomain,
		ObjectName: objectName,
		ObjectType: "domain",
		Options:    options,
	}
	return statement
}

func extractAlterExtensionStmt(statement spec.Statement, stmt *pg_query.AlterExtensionStmt) spec.Statement {
	if stmt == nil {
		return unsupportedStatement(statement, "alter_extension", "postgresql alter extension statement payload is missing")
	}
	options := map[string]string{"action": "update"}
	for _, optNode := range stmt.GetOptions() {
		defElem := optNode.GetDefElem()
		if defElem == nil {
			continue
		}
		if defElem.GetDefname() == "new_version" {
			if arg := defElem.GetArg(); arg != nil {
				if s := arg.GetString_(); s != nil {
					options["version"] = s.GetSval()
				}
			}
		}
	}
	statement.DDL = &spec.DDL{
		Operation:  spec.DDLOperationAlterExtension,
		ObjectName: stmt.GetExtname(),
		ObjectType: "extension",
		Options:    options,
	}
	return statement
}

func extractAlterExtensionContentsStmt(statement spec.Statement, stmt *pg_query.AlterExtensionContentsStmt) spec.Statement {
	if stmt == nil {
		return unsupportedStatement(statement, "alter_extension", "postgresql alter extension contents statement payload is missing")
	}

	var action string
	switch stmt.GetAction() {
	case 1:
		action = "add_member"
	case -1:
		action = "drop_member"
	default:
		return unsupportedStatement(statement, "alter_extension", fmt.Sprintf("postgresql alter extension contents action %d is deferred", stmt.GetAction()))
	}

	memberType := strings.ToLower(strings.TrimPrefix(stmt.GetObjtype().String(), "OBJECT_"))
	memberName := ""
	if obj := stmt.GetObject(); obj != nil {
		if list := obj.GetList(); list != nil {
			memberName = firstStringFromNodes(list.GetItems())
		} else {
			memberName = firstStringFromNodes([]*pg_query.Node{obj})
		}
	}

	options := map[string]string{
		"action":      action,
		"member_type": memberType,
	}
	if memberName != "" {
		options["member"] = memberName
	}

	statement.DDL = &spec.DDL{
		Operation:  spec.DDLOperationAlterExtension,
		ObjectName: stmt.GetExtname(),
		ObjectType: "extension",
		Options:    options,
	}
	return statement
}

func extractAlterTypeCompositeFromAlterTableStmt(statement spec.Statement, stmt *pg_query.AlterTableStmt) spec.Statement {
	if len(stmt.GetCmds()) == 0 {
		return unsupportedStatement(statement, "alter_type", "postgresql alter type composite statement has no commands")
	}
	cmd := stmt.GetCmds()[0].GetAlterTableCmd()
	if cmd == nil {
		return unsupportedStatement(statement, "alter_type", "postgresql alter type composite command payload is missing")
	}

	objectName := ""
	if rng := stmt.GetRelation(); rng != nil {
		objectName = rng.GetRelname()
	}

	var action, name string
	switch cmd.GetSubtype() {
	case pg_query.AlterTableType_AT_AddColumn:
		action, name = "add_attribute", cmd.GetDef().GetColumnDef().GetColname()
	case pg_query.AlterTableType_AT_DropColumn:
		action, name = "drop_attribute", cmd.GetName()
	case pg_query.AlterTableType_AT_AlterColumnType:
		action, name = "alter_attribute_type", cmd.GetName()
	}
	if len(stmt.GetCmds()) != 1 {
		action = ""
	}
	decl := pgCompositeAttributeDeclaration(stmt.GetRelation(), action, name, "", cmd.GetMissingOk())

	switch cmd.GetSubtype() {
	case pg_query.AlterTableType_AT_AddColumn:
		attribute := ""
		attributeType := ""
		if def := cmd.GetDef(); def != nil {
			if cd := def.GetColumnDef(); cd != nil {
				attribute = cd.GetColname()
				if tn := cd.GetTypeName(); tn != nil {
					attributeType = typeNameString(tn)
				}
			}
		}
		options := map[string]string{
			"type_kind": "composite",
			"action":    "add_attribute",
			"attribute": attribute,
		}
		if attributeType != "" {
			options["attribute_type"] = attributeType
		}
		statement.DDL = &spec.DDL{
			PGComposite: decl,
			Operation:   spec.DDLOperationAlterType,
			ObjectName:  objectName,
			ObjectType:  "type",
			Options:     options,
		}
		return statement
	case pg_query.AlterTableType_AT_DropColumn:
		statement.DDL = &spec.DDL{
			PGComposite: decl,
			Operation:   spec.DDLOperationAlterType,
			ObjectName:  objectName,
			ObjectType:  "type",
			Options: map[string]string{
				"type_kind": "composite",
				"action":    "drop_attribute",
				"attribute": cmd.GetName(),
			},
		}
		return statement
	case pg_query.AlterTableType_AT_AlterColumnType:
		attribute := cmd.GetName()
		attributeType := ""
		if def := cmd.GetDef(); def != nil {
			if cd := def.GetColumnDef(); cd != nil {
				if tn := cd.GetTypeName(); tn != nil {
					attributeType = typeNameString(tn)
				}
			} else if tn := def.GetTypeName(); tn != nil {
				attributeType = typeNameString(tn)
			}
		}
		options := map[string]string{
			"type_kind": "composite",
			"action":    "alter_attribute_type",
			"attribute": attribute,
		}
		if attributeType != "" {
			options["attribute_type"] = attributeType
		}
		statement.DDL = &spec.DDL{
			PGComposite: decl,
			Operation:   spec.DDLOperationAlterType,
			ObjectName:  objectName,
			ObjectType:  "type",
			Options:     options,
		}
		return statement
	default:
		return unsupportedStatement(statement, "alter_type", fmt.Sprintf("postgresql alter type composite action %s is deferred", cmd.GetSubtype()))
	}
}

// extractAlterTypeSetSchema normalizes ALTER TYPE ... SET SCHEMA into
// spec.DDL with operation alter_type and action=set_schema.
func extractAlterTypeSetSchema(statement spec.Statement, stmt *pg_query.AlterObjectSchemaStmt) spec.Statement {
	objectName := ""
	if obj := stmt.GetObject(); obj != nil {
		if list := obj.GetList(); list != nil {
			objectName = firstStringFromNodes(list.GetItems())
		}
	}
	statement.DDL = &spec.DDL{
		PGTypeChange: pgTypeChangeDeclaration(stmt.GetObject().GetList().GetItems(), "set_schema", stmt.GetNewschema()),
		Operation:    spec.DDLOperationAlterType,
		ObjectName:   objectName,
		ObjectType:   "type",
		Options: map[string]string{
			"type_kind":  "composite",
			"action":     "set_schema",
			"new_schema": stmt.GetNewschema(),
		},
	}
	return statement
}

func extractAlterDefaultPrivilegesStmt(statement spec.Statement, stmt *pg_query.AlterDefaultPrivilegesStmt) spec.Statement {
	return unsupportedStatement(statement, "alter_default_privileges", "postgresql alter default privileges is deferred")
}

func extractGrantStmt(statement spec.Statement, stmt *pg_query.GrantStmt) spec.Statement {
	if stmt == nil {
		return unsupportedStatement(statement, "grant_table", "postgresql grant statement payload is missing")
	}

	kind := map[pg_query.ObjectType]string{
		pg_query.ObjectType_OBJECT_TABLE: "table", pg_query.ObjectType_OBJECT_SEQUENCE: "sequence",
		pg_query.ObjectType_OBJECT_SCHEMA: "schema", pg_query.ObjectType_OBJECT_DATABASE: "database",
		pg_query.ObjectType_OBJECT_TABLESPACE: "tablespace",
	}[stmt.GetObjtype()]
	if kind == "" || (stmt.GetTargtype() != pg_query.GrantTargetType_ACL_TARGET_OBJECT && stmt.GetTargtype() != pg_query.GrantTargetType_ACL_TARGET_ALL_IN_SCHEMA) {
		return unsupportedStatement(statement, "grant_table", fmt.Sprintf("postgresql grant object type %s is deferred", stmt.GetObjtype()))
	}
	if kind != "table" || stmt.GetTargtype() == pg_query.GrantTargetType_ACL_TARGET_ALL_IN_SCHEMA {
		return extractPGGrantObject(statement, stmt, kind)
	}

	// Extract table name from first RangeVar object.
	tableName, schemaName := grantObjectName(stmt.GetObjects())
	if tableName == "" {
		return unsupportedStatement(statement, "grant_table", "postgresql grant table target name is missing")
	}

	options := map[string]string{}
	// Privileges: empty list means ALL PRIVILEGES; otherwise CSV of named privileges.
	privNames := grantPrivilegeNames(stmt.GetPrivileges())
	if len(privNames) == 0 {
		options["all_privileges"] = "true"
	} else {
		options["privileges"] = strings.Join(privNames, ",")
	}
	// Grantees: CSV of role names.
	granteeNames := grantGranteeNames(stmt.GetGrantees())
	if len(granteeNames) > 0 {
		options["grantees"] = strings.Join(granteeNames, ",")
	}
	if schemaName != "" {
		options["schema"] = schemaName
	}
	if stmt.GetGrantOption() {
		options["grant_option"] = "true"
	}
	if !stmt.GetIsGrant() && stmt.GetBehavior() == pg_query.DropBehavior_DROP_CASCADE {
		options["cascade"] = "true"
	}

	operation := spec.DDLOperationGrantTable
	if !stmt.GetIsGrant() {
		operation = spec.DDLOperationRevokeTable
	}

	statement.DDL = &spec.DDL{
		PGGrant:    pgGrantDeclaration(stmt, kind),
		Operation:  operation,
		ObjectName: tableName,
		ObjectType: "table",
		Options:    options,
	}
	return statement
}

func extractGrantRoleStmt(statement spec.Statement, stmt *pg_query.GrantRoleStmt) spec.Statement {
	return unsupportedStatement(statement, "grant_role", "postgresql role membership grant/revoke is deferred")
}

func extractAlterOwnerStmt(statement spec.Statement, stmt *pg_query.AlterOwnerStmt) spec.Statement {
	if stmt == nil {
		return unsupportedStatement(statement, "alter_owner", "postgresql alter owner statement payload is missing")
	}

	owner := ""
	if no := stmt.GetNewowner(); no != nil {
		owner = no.GetRolename()
	}

	switch stmt.GetObjectType() {
	case pg_query.ObjectType_OBJECT_FDW:
		name := alterOwnerObjectName(stmt)
		statement.DDL = &spec.DDL{Operation: spec.DDLOperationAlterForeignDataWrapper, ObjectName: name, ObjectType: "foreign_data_wrapper",
			PGWrapperChange: &spec.PGWrapperChange{Name: name, Owner: pgRoleSelection(stmt.GetNewowner())}}
		return statement
	case pg_query.ObjectType_OBJECT_TYPE:
		names := stmt.GetObject().GetList().GetItems()
		target := pgTypeChangeDeclaration(names, "set_owner", "")
		target.Owner = pgRoleSelection(stmt.GetNewowner())
		statement.DDL = &spec.DDL{
			Operation: spec.DDLOperationAlterType, ObjectName: lastStringFromNodes(names), ObjectType: "type",
			Options: map[string]string{"action": "set_owner", "owner": owner}, PGTypeChange: target,
		}
		return statement
	case pg_query.ObjectType_OBJECT_PUBLICATION:
		name := stringNodeValue(stmt.GetObject())
		statement.DDL = &spec.DDL{
			Operation: spec.DDLOperationAlterPublication, ObjectName: name, ObjectType: "publication",
			Options:             map[string]string{"action": "set_owner", "owner": owner},
			PGPublicationChange: &spec.PGPublicationChange{Name: name, Action: "set_owner", Owner: pgRoleSelection(stmt.GetNewowner())},
		}
		return statement
	case pg_query.ObjectType_OBJECT_SUBSCRIPTION:
		name := stringNodeValue(stmt.GetObject())
		statement.DDL = &spec.DDL{
			Operation: spec.DDLOperationAlterSubscription, ObjectName: name, ObjectType: "subscription",
			Options:              map[string]string{"action": "set_owner", "owner": owner},
			PGSubscriptionChange: &spec.PGSubscriptionChange{Name: name, Action: "set_owner", Owner: pgRoleSelection(stmt.GetNewowner())},
		}
		return statement
	case pg_query.ObjectType_OBJECT_SCHEMA:
		objectName := alterOwnerObjectName(stmt)
		statement.DDL = &spec.DDL{
			Operation:  spec.DDLOperationAlterSchema,
			ObjectName: objectName,
			ObjectType: "schema",
			Options:    map[string]string{"action": "set_owner", "owner": owner},
		}
		return statement
	case pg_query.ObjectType_OBJECT_COLLATION:
		target := pgCollationName(stmt.GetObject())
		if target.Name == "" {
			target.Name = alterOwnerObjectName(stmt)
		}
		objectName := target.Name
		statement.DDL = &spec.DDL{
			PGCollationChange: &spec.PGCollationChangeTarget{Source: target, Action: "set_owner", Destination: "", Owner: pgRoleSelection(stmt.GetNewowner())},
			Operation:         spec.DDLOperationAlterCollation,
			ObjectName:        objectName,
			ObjectType:        "collation",
			Options:           map[string]string{"action": "set_owner", "owner": owner},
		}
		return statement
	case pg_query.ObjectType_OBJECT_STATISTIC_EXT:
		objectName := alterOwnerObjectName(stmt)
		statement.DDL = &spec.DDL{
			Operation:  spec.DDLOperationAlterStatistics,
			ObjectName: objectName,
			ObjectType: "statistics",
			Options:    map[string]string{"action": "set_owner", "owner": owner},
		}
		return statement
	case pg_query.ObjectType_OBJECT_AGGREGATE:
		objectName := objectNameFromObjectWithArgsOrList(stmt.GetObject())
		statement.DDL = &spec.DDL{
			Operation:  spec.DDLOperationAlterAggregate,
			ObjectName: objectName,
			ObjectType: "aggregate",
			Options:    map[string]string{"action": "set_owner", "owner": owner},
		}
		return statement
	case pg_query.ObjectType_OBJECT_OPERATOR:
		objectName := objectNameFromObjectWithArgsOrList(stmt.GetObject())
		statement.DDL = &spec.DDL{
			PGOperatorChange: pgOperatorChangeDeclaration(stmt.GetObject().GetObjectWithArgs(), "set_owner", "", pgRoleSelection(stmt.GetNewowner())),
			Operation:        spec.DDLOperationAlterOperator,
			ObjectName:       objectName,
			ObjectType:       "operator",
			Options:          map[string]string{"action": "set_owner", "owner": owner},
		}
		return statement
	case pg_query.ObjectType_OBJECT_CONVERSION:
		objectName := alterOwnerObjectName(stmt)
		statement.DDL = &spec.DDL{
			Operation:  spec.DDLOperationAlterConversion,
			ObjectName: objectName,
			ObjectType: "conversion",
			Options:    map[string]string{"action": "set_owner", "owner": owner},
		}
		return statement
	case pg_query.ObjectType_OBJECT_OPFAMILY:
		objectName, am := opNameAndAccessMethod(stmt.GetObject())
		statement.DDL = &spec.DDL{
			PGOperatorFamilyChange: pgOperatorFamilyChange(stmt.GetObject(), "set_owner", "", pgRoleSelection(stmt.GetNewowner())),
			Operation:              spec.DDLOperationAlterOperatorFamily,
			ObjectName:             objectName,
			ObjectType:             "operator_family",
			Options:                map[string]string{"action": "set_owner", "owner": owner, "access_method": am},
		}
		return statement
	case pg_query.ObjectType_OBJECT_OPCLASS:
		objectName, am := opNameAndAccessMethod(stmt.GetObject())
		statement.DDL = &spec.DDL{
			Operation:  spec.DDLOperationAlterOperatorClass,
			ObjectName: objectName,
			ObjectType: "operator_class",
			Options:    map[string]string{"action": "set_owner", "owner": owner, "access_method": am},
		}
		return statement

	case pg_query.ObjectType_OBJECT_TSCONFIGURATION:
		objectName := alterOwnerObjectName(stmt)
		statement.DDL = &spec.DDL{
			PGTextSearchChange: pgTextSearchTarget(stmt.GetObject(), "configuration", "set_owner", "", pgRoleSelection(stmt.GetNewowner())),
			Operation:          spec.DDLOperationAlterTextSearchConfiguration,
			ObjectName:         objectName,
			ObjectType:         "text_search_configuration",
			Options:            map[string]string{"action": "set_owner", "owner": owner},
		}
		return statement
	case pg_query.ObjectType_OBJECT_TSDICTIONARY:
		objectName := alterOwnerObjectName(stmt)
		statement.DDL = &spec.DDL{
			PGTextSearchChange: pgTextSearchTarget(stmt.GetObject(), "dictionary", "set_owner", "", pgRoleSelection(stmt.GetNewowner())),
			Operation:          spec.DDLOperationAlterTextSearchDictionary,
			ObjectName:         objectName,
			ObjectType:         "text_search_dictionary",
			Options:            map[string]string{"action": "set_owner", "owner": owner},
		}
		return statement
	case pg_query.ObjectType_OBJECT_LARGEOBJECT:
		oid := alterOwnerLargeObjectOID(stmt)
		statement.DDL = &spec.DDL{
			Operation:  spec.DDLOperationAlterLargeObject,
			ObjectName: oid,
			ObjectType: "large_object",
			Options:    map[string]string{"action": "set_owner", "owner": owner},
		}
		return statement
	default:
		return unsupportedStatement(statement, "alter_owner", fmt.Sprintf("postgresql alter owner for %s is deferred", stmt.GetObjectType()))
	}
}

func extractDefineStmt(statement spec.Statement, stmt *pg_query.DefineStmt) spec.Statement {
	if stmt == nil {
		return unsupportedStatement(statement, "unknown", "postgresql define statement payload is missing")
	}
	switch stmt.GetKind() {
	case pg_query.ObjectType_OBJECT_TYPE:
		action := "create_base"
		if len(stmt.GetDefinition()) == 0 {
			action = "create_shell"
		}
		return extractBaseTypeDeclaration(statement, stmt.GetDefnames(), stmt.GetDefinition(), action)
	case pg_query.ObjectType_OBJECT_COLLATION:
		objectName := lastStringFromNodes(stmt.GetDefnames())
		statement.DDL = &spec.DDL{
			Operation:  spec.DDLOperationCreateCollation,
			ObjectName: objectName,
			ObjectType: "collation",
		}
		return statement
	case pg_query.ObjectType_OBJECT_AGGREGATE:
		objectName := lastStringFromNodes(stmt.GetDefnames())
		statement.DDL = &spec.DDL{
			Operation:  spec.DDLOperationCreateAggregate,
			ObjectName: objectName,
			ObjectType: "aggregate",
		}
		return statement
	case pg_query.ObjectType_OBJECT_OPERATOR:
		objectName := lastStringFromNodes(stmt.GetDefnames())
		statement.DDL = &spec.DDL{
			Operation:  spec.DDLOperationCreateOperator,
			ObjectName: objectName,
			ObjectType: "operator",
		}
		return statement
	case pg_query.ObjectType_OBJECT_TSCONFIGURATION:
		objectName := lastStringFromNodes(stmt.GetDefnames())
		statement.DDL = &spec.DDL{
			Operation:  spec.DDLOperationCreateTextSearchConfiguration,
			ObjectName: objectName,
			ObjectType: "text_search_configuration",
		}
		return statement
	case pg_query.ObjectType_OBJECT_TSDICTIONARY:
		objectName := lastStringFromNodes(stmt.GetDefnames())
		statement.DDL = &spec.DDL{
			Operation:  spec.DDLOperationCreateTextSearchDictionary,
			ObjectName: objectName,
			ObjectType: "text_search_dictionary",
		}
		return statement
	case pg_query.ObjectType_OBJECT_TSPARSER:
		objectName := lastStringFromNodes(stmt.GetDefnames())
		statement.DDL = &spec.DDL{
			Operation:  spec.DDLOperationCreateTextSearchParser,
			ObjectName: objectName,
			ObjectType: "text_search_parser",
		}
		return statement
	case pg_query.ObjectType_OBJECT_TSTEMPLATE:
		objectName := lastStringFromNodes(stmt.GetDefnames())
		statement.DDL = &spec.DDL{
			Operation:  spec.DDLOperationCreateTextSearchTemplate,
			ObjectName: objectName,
			ObjectType: "text_search_template",
		}
		return statement
	default:
		return unsupportedStatement(statement, "unknown", fmt.Sprintf("postgresql define statement for %s is deferred", stmt.GetKind()))
	}
}

func extractCreateStatsStmt(statement spec.Statement, stmt *pg_query.CreateStatsStmt) spec.Statement {
	if stmt == nil {
		return unsupportedStatement(statement, "create_statistics", "postgresql create statistics statement payload is missing")
	}
	objectName := lastStringFromNodes(stmt.GetDefnames())
	options := map[string]string{}
	for _, rel := range stmt.GetRelations() {
		if rv := rel.GetRangeVar(); rv != nil {
			options["target_table"] = rv.GetRelname()
			break
		}
	}
	statement.DDL = &spec.DDL{
		Operation:  spec.DDLOperationCreateStatistics,
		ObjectName: objectName,
		ObjectType: "statistics",
		Options:    options,
	}
	return statement
}

func extractAlterStatsStmt(statement spec.Statement, stmt *pg_query.AlterStatsStmt) spec.Statement {
	if stmt == nil {
		return unsupportedStatement(statement, "alter_statistics", "postgresql alter statistics statement payload is missing")
	}
	objectName := lastStringFromNodes(stmt.GetDefnames())
	statement.DDL = &spec.DDL{
		Operation:  spec.DDLOperationAlterStatistics,
		ObjectName: objectName,
		ObjectType: "statistics",
		Options:    map[string]string{"action": "set_statistics_target"},
	}
	return statement
}

func extractCreateConversionStmt(statement spec.Statement, stmt *pg_query.CreateConversionStmt) spec.Statement {
	if stmt == nil {
		return unsupportedStatement(statement, "create_conversion", "postgresql create conversion statement payload is missing")
	}
	objectName := lastStringFromNodes(stmt.GetConversionName())
	statement.DDL = &spec.DDL{
		Operation:  spec.DDLOperationCreateConversion,
		ObjectName: objectName,
		ObjectType: "conversion",
	}
	return statement
}

func extractCreateOpFamilyStmt(statement spec.Statement, stmt *pg_query.CreateOpFamilyStmt) spec.Statement {
	if stmt == nil {
		return unsupportedStatement(statement, "create_operator_family", "postgresql create operator family statement payload is missing")
	}
	parts := stmt.GetOpfamilyname()
	objectName := lastStringFromNodes(parts)
	target := &spec.PGOperatorFamilyTarget{Name: objectName, Method: stmt.GetAmname()}
	if len(parts) == 2 {
		target.Schema = parts[0].GetString_().GetSval()
	}
	statement.DDL = &spec.DDL{
		PGOperatorFamily: target,
		Operation:        spec.DDLOperationCreateOperatorFamily,
		ObjectName:       objectName,
		ObjectType:       "operator_family",
		Options:          map[string]string{"access_method": stmt.GetAmname()},
	}
	return statement
}

func extractCreateOpClassStmt(statement spec.Statement, stmt *pg_query.CreateOpClassStmt) spec.Statement {
	if stmt == nil {
		return unsupportedStatement(statement, "create_operator_class", "postgresql create operator class statement payload is missing")
	}
	objectName := lastStringFromNodes(stmt.GetOpclassname())
	options := map[string]string{"access_method": stmt.GetAmname()}
	if stmt.GetIsDefault() {
		options["is_default"] = "true"
	}
	statement.DDL = &spec.DDL{
		Operation:  spec.DDLOperationCreateOperatorClass,
		ObjectName: objectName,
		ObjectType: "operator_class",
		Options:    options,
	}
	return statement
}

func extractCreateTransformStmt(statement spec.Statement, stmt *pg_query.CreateTransformStmt) spec.Statement {
	if stmt == nil {
		return unsupportedStatement(statement, "create_transform", "postgresql create transform statement payload is missing")
	}
	var typeNameStr string
	if stmt.GetTypeName() != nil {
		names := stmt.GetTypeName().GetNames()
		for _, n := range names {
			if s := n.GetString_(); s != nil && s.GetSval() != "" {
				typeNameStr = s.GetSval()
			}
		}
	}
	lang := stmt.GetLang()
	if typeNameStr == "" || lang == "" {
		return unsupportedStatement(statement, "create_transform", "postgresql create transform identity fields are empty")
	}
	objectName := typeNameStr + "@" + lang
	options := map[string]string{}
	if stmt.GetReplace() {
		options["replace"] = "true"
	}
	statement.DDL = &spec.DDL{
		Operation:  spec.DDLOperationCreateTransform,
		ObjectName: objectName,
		ObjectType: "transform",
		Options:    options,
	}
	return statement
}

func extractCreateAmStmt(statement spec.Statement, stmt *pg_query.CreateAmStmt) spec.Statement {
	if stmt == nil {
		return unsupportedStatement(statement, "create_access_method", "postgresql create access method statement payload is missing")
	}
	amName := stmt.GetAmname()
	if amName == "" {
		return unsupportedStatement(statement, "create_access_method", "postgresql create access method name is empty")
	}
	statement.DDL = &spec.DDL{
		Operation:  spec.DDLOperationCreateAccessMethod,
		ObjectName: amName,
		ObjectType: "access_method",
	}
	return statement
}
