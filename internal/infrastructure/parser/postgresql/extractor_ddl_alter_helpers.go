//go:build postgresql

package postgresql

import (
	"fmt"
	"strings"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
	pg_query "github.com/pganalyze/pg_query_go/v6"
)

func pgViewNamespaceSource(relation *pg_query.RangeVar, guard bool) *spec.PGViewNamespaceSource {
	if relation == nil {
		return nil
	}
	return &spec.PGViewNamespaceSource{Schema: relation.GetSchemaname(), Name: relation.GetRelname(), IfExists: guard,
		CatalogQualified: relation.GetCatalogname() != ""}
}

// pgColumnForeignKey keeps an ADD COLUMN inline reference for prospective
// column-dependency tracking; the column-level contract has no other reader.
func pgColumnForeignKey(column *pg_query.ColumnDef) *spec.PGForeignKeySelection {
	var selection *spec.PGForeignKeySelection
	for _, item := range column.GetConstraints() {
		constraint := item.GetConstraint()
		if constraint == nil || constraint.GetContype() != pg_query.ConstrType_CONSTR_FOREIGN {
			continue
		}
		if selection != nil {
			// An empty reference raises dependency risk for the entire batch.
			return &spec.PGForeignKeySelection{}
		}
		reference := constraint.GetPktable()
		selection = &spec.PGForeignKeySelection{
			Reference:                 spec.Table{Schema: reference.GetSchemaname(), Name: reference.GetRelname()},
			ReferenceCatalogQualified: reference.GetCatalogname() != "",
			Columns:                   []string{column.GetColname()}, ReferencedColumns: stringValuesFromNodes(constraint.GetPkAttrs()),
		}
	}
	return selection
}

// extractAlterTypeCompositeFromAlterTableStmt handles ALTER TYPE ...
// ADD/DROP/ALTER ATTRIBUTE which pg_query maps to AlterTableStmt with
// objtype=OBJECT_TYPE.
func pgCompositeAttributeDeclaration(relation *pg_query.RangeVar, action, name, newName string, ifExists bool) *spec.PGCompositeDeclaration {
	return &spec.PGCompositeDeclaration{
		Target: spec.PGDestructiveTableTarget{Table: spec.Table{Schema: relation.GetSchemaname(), Name: relation.GetRelname()}, CatalogQualified: relation.GetCatalogname() != ""},
		Action: action, Name: name, NewName: newName, IfExists: ifExists,
	}
}

func pgTypeChangeDeclaration(names []*pg_query.Node, action, destination string) *spec.PGTypeChange {
	decl := &spec.PGTypeChange{Action: action, Destination: destination}
	if len(names) == 2 {
		decl.Source.Table = spec.Table{Schema: stringNodeValue(names[0]), Name: stringNodeValue(names[1])}
	}
	return decl
}

func pgRoleSelection(role *pg_query.RoleSpec) spec.PGTableOwnerTarget {
	switch role.GetRoletype() {
	case pg_query.RoleSpecType_ROLESPEC_CSTRING:
		return spec.PGTableOwnerTarget{Kind: "named", Name: role.GetRolename()}
	case pg_query.RoleSpecType_ROLESPEC_CURRENT_USER:
		return spec.PGTableOwnerTarget{Kind: "current_user"}
	case pg_query.RoleSpecType_ROLESPEC_CURRENT_ROLE:
		return spec.PGTableOwnerTarget{Kind: "current_role"}
	case pg_query.RoleSpecType_ROLESPEC_SESSION_USER:
		return spec.PGTableOwnerTarget{Kind: "session_user"}
	case pg_query.RoleSpecType_ROLESPEC_PUBLIC:
		return spec.PGTableOwnerTarget{Kind: "public"}
	default:
		return spec.PGTableOwnerTarget{}
	}
}

// generatedWhenFromDef extracts the generated mode from an AT_SetIdentity
// def payload. PostgreSQL encodes ALWAYS as 97 ('a') and BY DEFAULT as 100 ('d').
func generatedWhenFromDef(defNode *pg_query.Node) string {
	if defNode == nil {
		return ""
	}
	listNode := defNode.GetList()
	if listNode == nil {
		return ""
	}
	for _, item := range listNode.GetItems() {
		defElem := item.GetDefElem()
		if defElem == nil || defElem.GetDefname() != "generated" {
			continue
		}
		arg := defElem.GetArg()
		if arg != nil && arg.GetInteger() != nil {
			return string(rune(arg.GetInteger().GetIval())) //nolint:unconvert // intentional rune→string conversion
		}
	}
	return ""
}

// identityGeneratedWhenFromConstraintDef extracts the generated mode from an
// AT_AddIdentity def payload that wraps a CONSTR_IDENTITY constraint.
func identityGeneratedWhenFromConstraintDef(defNode *pg_query.Node) string {
	if defNode == nil {
		return ""
	}
	constraint := defNode.GetConstraint()
	if constraint == nil || constraint.GetContype() != pg_query.ConstrType_CONSTR_IDENTITY {
		return ""
	}
	switch constraint.GetGeneratedWhen() {
	case "d":
		return "by_default"
	case "a":
		return "always"
	default:
		return ""
	}
}

func replicaIdentityFromDef(defNode *pg_query.Node) (identity string, indexName string) {
	if defNode == nil {
		return "", ""
	}
	riNode, ok := defNode.GetNode().(*pg_query.Node_ReplicaIdentityStmt)
	if !ok || riNode.ReplicaIdentityStmt == nil {
		return "", ""
	}
	ri := riNode.ReplicaIdentityStmt
	switch ri.GetIdentityType() {
	case "d":
		return "default", ""
	case "f":
		return "full", ""
	case "n":
		return "nothing", ""
	case "i":
		return "using_index", ri.GetName()
	default:
		return "", ""
	}
}

func supportedConstraintType(kind pg_query.ConstrType) (string, bool) {
	switch kind {
	case pg_query.ConstrType_CONSTR_PRIMARY:
		return "primary_key", true
	case pg_query.ConstrType_CONSTR_UNIQUE:
		return "unique", true
	case pg_query.ConstrType_CONSTR_FOREIGN:
		return "foreign_key", true
	case pg_query.ConstrType_CONSTR_CHECK:
		return "check", true
	default:
		return "", false
	}
}

func projectAlterConstraintFK(ddl *spec.DDL, alter spec.Alter) {
	if alter.Action != "add_constraint" || alter.Options["constraint_type"] != "foreign_key" {
		return
	}
	cols := splitCSV(alter.Options["columns"])
	if len(cols) == 0 {
		return
	}
	ddl.Constraints = append(ddl.Constraints, spec.Constraint{
		Type:              "foreign_key",
		Name:              alter.Name,
		Columns:           cols,
		ReferencedSchema:  alter.Options["referenced_schema"],
		ReferencedTable:   alter.Options["referenced_table"],
		ReferencedColumns: splitCSV(alter.Options["referenced_columns"]),
	})
}

func projectAlterConstraintCheck(ddl *spec.DDL, alter spec.Alter) {
	if alter.Action != "add_constraint" || alter.Options["constraint_type"] != "check" {
		return
	}
	ddl.Constraints = append(ddl.Constraints, spec.Constraint{
		Type:    "check",
		Name:    alter.Name,
		Columns: splitCSV(alter.Options["columns"]),
	})
}

func alterSubtypeFeature(subtype pg_query.AlterTableType) string {
	name := strings.TrimPrefix(subtype.String(), "AT_")
	if name == "" || name == "ALTER_TABLE_TYPE_UNDEFINED" {
		return "alter_table"
	}
	return strings.ToLower(name)
}

// renameObjectTypeName extracts the type name from a RenameStmt targeting
// OBJECT_TYPE. The type name is stored in the Object field as a List of
// String nodes.
func renameObjectTypeName(stmt *pg_query.RenameStmt) string {
	obj := stmt.GetObject()
	if obj == nil {
		return ""
	}
	if list := obj.GetList(); list != nil {
		return firstStringFromNodes(list.GetItems())
	}
	return firstStringFromNodes([]*pg_query.Node{obj})
}

// renameObjectDomainName extracts the domain name from a RenameStmt targeting
// OBJECT_DOMAIN. The domain name is stored in the Object field as a List of
// String nodes, not in the Relation field.
func renameObjectDomainName(stmt *pg_query.RenameStmt) string {
	obj := stmt.GetObject()
	if obj == nil {
		return ""
	}
	if list := obj.GetList(); list != nil {
		return firstStringFromNodes(list.GetItems())
	}
	return firstStringFromNodes([]*pg_query.Node{obj})
}

// firstStringFromNodes returns the first String node value from a flat node list.
func firstStringFromNodes(nodes []*pg_query.Node) string {
	for _, n := range nodes {
		if s := n.GetString_(); s != nil && s.GetSval() != "" {
			return s.GetSval()
		}
	}
	return ""
}

func lastStringFromNodes(nodes []*pg_query.Node) string {
	for i := len(nodes) - 1; i >= 0; i-- {
		if s := nodes[i].GetString_(); s != nil && s.GetSval() != "" {
			return s.GetSval()
		}
	}
	return ""
}

// renameObjectSchemaName extracts the schema name from a RenameStmt targeting
// OBJECT_SCHEMA. The schema name is stored in the Subname field.
func renameObjectSchemaName(stmt *pg_query.RenameStmt) string {
	if s := stmt.GetSubname(); s != "" {
		return s
	}
	if stmt.GetRelation() != nil {
		return stmt.GetRelation().GetRelname()
	}
	obj := stmt.GetObject()
	if obj == nil {
		return ""
	}
	if list := obj.GetList(); list != nil {
		return firstStringFromNodes(list.GetItems())
	}
	return firstStringFromNodes([]*pg_query.Node{obj})
}

// alterOwnerObjectName extracts the object name from an AlterOwnerStmt.
func alterOwnerObjectName(stmt *pg_query.AlterOwnerStmt) string {
	if obj := stmt.GetObject(); obj != nil {
		if list := obj.GetList(); list != nil {
			return firstStringFromNodes(list.GetItems())
		}
		return firstStringFromNodes([]*pg_query.Node{obj})
	}
	if rv := stmt.GetRelation(); rv != nil {
		return rv.GetRelname()
	}
	return ""
}

func alterOwnerLargeObjectOID(stmt *pg_query.AlterOwnerStmt) string {
	if obj := stmt.GetObject(); obj != nil {
		if iv := obj.GetInteger(); iv != nil {
			return fmt.Sprintf("%d", iv.GetIval())
		}
	}
	return ""
}

// grantObjectName extracts table name and optional schema from GrantStmt.Objects.
func grantObjectName(objects []*pg_query.Node) (name string, schema string) {
	for _, obj := range objects {
		if rv := obj.GetRangeVar(); rv != nil {
			return rv.GetRelname(), rv.GetSchemaname()
		}
	}
	return "", ""
}

// grantPrivilegeNames extracts named privileges from AccessPriv nodes.
// Returns empty slice when ALL PRIVILEGES is implied (no AccessPriv nodes or
// AccessPriv with empty priv_name).
func grantPrivilegeNames(privileges []*pg_query.Node) []string {
	var names []string
	for _, n := range privileges {
		ap := n.GetAccessPriv()
		if ap == nil {
			continue
		}
		pn := ap.GetPrivName()
		if pn != "" {
			names = append(names, strings.ToLower(pn))
		}
	}
	return names
}

// grantGranteeNames extracts role names from RoleSpec nodes.
func grantGranteeNames(grantees []*pg_query.Node) []string {
	var names []string
	for _, n := range grantees {
		if rs := n.GetRoleSpec(); rs != nil {
			names = append(names, rs.GetRolename())
		}
	}
	return names
}

func pgCollationName(node *pg_query.Node) spec.PGColumnCollation {
	parts := node.GetList().GetItems()
	out := spec.PGColumnCollation{Name: lastStringFromNodes(parts)}
	if len(parts) == 2 {
		out.Schema = parts[0].GetString_().GetSval()
	}
	return out
}

func renameObjectCollationName(stmt *pg_query.RenameStmt) string {
	obj := stmt.GetObject()
	if obj == nil {
		return ""
	}
	if list := obj.GetList(); list != nil {
		return lastStringFromNodes(list.GetItems())
	}
	return firstStringFromNodes([]*pg_query.Node{obj})
}

func alterObjectSchemaObjectName(stmt *pg_query.AlterObjectSchemaStmt) string {
	if obj := stmt.GetObject(); obj != nil {
		if list := obj.GetList(); list != nil {
			return lastStringFromNodes(list.GetItems())
		}
		return firstStringFromNodes([]*pg_query.Node{obj})
	}
	if stmt.GetRelation() != nil {
		return stmt.GetRelation().GetRelname()
	}
	return ""
}

// objectNameFromObjectWithArgsOrList extracts the object name from a Node that
// may contain ObjectWithArgs (name with signature, e.g. aggregates/operators)
// or a simple List (e.g. conversions).
func objectNameFromObjectWithArgsOrList(node *pg_query.Node) string {
	if node == nil {
		return ""
	}
	if owa := node.GetObjectWithArgs(); owa != nil {
		return firstStringFromNodes(owa.GetObjname())
	}
	if list := node.GetList(); list != nil {
		return lastStringFromNodes(list.GetItems())
	}
	return firstStringFromNodes([]*pg_query.Node{node})
}

// opNameAndAccessMethod extracts object name and access method from an object list
// where items are [access_method, object_name] (used by operator family/class).
func pgOperatorFamilyChange(object *pg_query.Node, action, destination string, owner spec.PGTableOwnerTarget) *spec.PGOperatorFamilyChange {
	parts := object.GetList().GetItems()
	name, method := opNameAndAccessMethod(object)
	source := spec.PGOperatorFamilyTarget{Name: name, Method: method}
	if len(parts) == 3 {
		source.Schema = parts[1].GetString_().GetSval()
	}
	return &spec.PGOperatorFamilyChange{Source: source, Action: action, Destination: destination, Owner: owner}
}

func opNameAndAccessMethod(node *pg_query.Node) (string, string) {
	if node == nil {
		return "", ""
	}
	list := node.GetList()
	if list == nil {
		return firstStringFromNodes([]*pg_query.Node{node}), ""
	}
	items := list.GetItems()
	name := lastStringFromNodes(items)
	am := ""
	if len(items) > 0 {
		am = firstStringFromNodes([]*pg_query.Node{items[0]})
	}
	return name, am
}
