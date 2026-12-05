// Package tidbparser extracts parser-neutral statements from TiDB AST nodes.
package tidbparser

import (
	"fmt"
	"strings"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
	"github.com/pingcap/tidb/pkg/parser/ast"
)

type StatementNode = ast.StmtNode

type (
	CreateTableStatement   = *ast.CreateTableStmt
	CreateViewStatement    = *ast.CreateViewStmt
	CreateIndexStatement   = *ast.CreateIndexStmt
	AlterTableStatement    = *ast.AlterTableStmt
	DropTableStatement     = *ast.DropTableStmt
	DropIndexStatement     = *ast.DropIndexStmt
	RenameTableStatement   = *ast.RenameTableStmt
	TruncateTableStatement = *ast.TruncateTableStmt
	InsertStatement        = *ast.InsertStmt
	UpdateStatement        = *ast.UpdateStmt
	DeleteStatement        = *ast.DeleteStmt

	AlterDatabaseStatement         = *ast.AlterDatabaseStmt
	ProcedureInfoStatement         = *ast.ProcedureInfo
	DropProcedureStatement         = *ast.DropProcedureStmt
	CreateUserStatement            = *ast.CreateUserStmt
	AlterUserStatement             = *ast.AlterUserStmt
	DropUserStatement              = *ast.DropUserStmt
	GrantStatement                 = *ast.GrantStmt
	RevokeStatement                = *ast.RevokeStmt
	DropResourceGroupStatement     = *ast.DropResourceGroupStmt
	CreatePlacementPolicyStatement = *ast.CreatePlacementPolicyStmt
	AlterPlacementPolicyStatement  = *ast.AlterPlacementPolicyStmt
	DropPlacementPolicyStatement   = *ast.DropPlacementPolicyStmt
	CreateSequenceStatement        = *ast.CreateSequenceStmt
	AlterSequenceStatement         = *ast.AlterSequenceStmt
	DropSequenceStatement          = *ast.DropSequenceStmt
)

// ExtractedStatement is the adapter-owned parser result used by the application layer.
type ExtractedStatement struct {
	Kind      spec.Kind
	RawSQL    string
	Extractor spec.StatementExtractor
}

type tidbExtractor struct {
	kind     spec.Kind
	warnings []string
	node     ast.StmtNode
	// supplements carries adapter-owned typed facts the locked grammar
	// cannot represent (column visibility attributes, the visibility
	// setter). nil for un-supplemented statements.
	supplements *statementSupplements
}

func (e tidbExtractor) Extract(dialect spec.Dialect, rawSQL string) (spec.Statement, error) {
	statement := spec.Statement{
		Kind:          e.kind,
		Dialect:       dialect,
		RawSQL:        rawSQL,
		NormalizedSQL: normalizeSQL(rawSQL),
	}
	if e.kind == spec.KindUnknown {
		statement.Warnings = append([]string(nil), e.warnings...)
	}
	if node, ok := e.node.(*mysqlResourceGroupStatement); ok {
		// The MySQL CPU resource-group family: the typed declaration binds
		// as its own object family — never the TiDB RU declaration. The
		// bounded SET ... FOR form carries no DDL and falls to the
		// unhandled-statement boundary below (T24/#103).
		if node.setFor {
			applyCoverageBoundary(dialect, &statement, e.node)
			return statement, nil
		}
		statement.DDL = &spec.DDL{
			Operation:          node.operation,
			ObjectType:         "resource_group",
			ObjectName:         node.declaration.Name,
			MySQLResourceGroup: node.declaration,
		}
		applyCoverageBoundary(dialect, &statement, e.node)
		return statement, nil
	}
	if node, ok := e.node.(*mysqlTablespaceStatement); ok {
		// The MySQL tablespace family: the typed declaration binds as its
		// own object family — file payloads stay opaque counts (T25/#104).
		statement.DDL = &spec.DDL{
			Operation:  node.operation,
			ObjectType: "tablespace",
			ObjectName: node.declaration.Name,
			Tablespace: node.declaration,
		}
		applyCoverageBoundary(dialect, &statement, e.node)
		return statement, nil
	}
	if node, ok := e.node.(*mysqlServerStatement); ok {
		// The MySQL SERVER family: the typed declaration binds as its own
		// object family — option payloads stay opaque keys/kinds/counts,
		// and the serialized SQL fields render the declaration's
		// fixed-shape redacted form (T26/#105).
		statement.DDL = &spec.DDL{
			Operation:  node.operation,
			ObjectType: "server",
			ObjectName: node.declaration.Name,
			Server:     node.declaration,
		}
		applyCoverageBoundary(dialect, &statement, e.node)
		return statement, nil
	}
	if node, ok := e.node.(*mysqlSRSStatement); ok {
		// The MySQL spatial reference system family: the typed
		// declaration binds as its own object family — DEFINITION
		// payloads stay opaque presence/length facts (T26/#105).
		statement.DDL = &spec.DDL{
			Operation:        node.operation,
			ObjectType:       "spatial_reference_system",
			ObjectName:       node.declaration.SRIDName(),
			SpatialReference: node.declaration,
		}
		applyCoverageBoundary(dialect, &statement, e.node)
		return statement, nil
	}
	if node, ok := e.node.(*routineStatement); ok {
		// The MySQL stored-routine family: the typed declaration binds as
		// its own object family, and every statically bounded body member
		// is extracted through the same statement machinery — parsed
		// members become full spec.Statement values, unmodeled members
		// keep their boundary reason (T27/#106).
		decl := node.declaration
		statement.DDL = &spec.DDL{
			Operation:  node.operation,
			ObjectType: string(decl.Kind),
			ObjectName: decl.Name.Name,
			Routine:    decl,
		}
		if decl.Body != nil {
			decl.Body.Statements = convertRoutineMembers(dialect, rawSQL, node.inner)
		}
		applyCoverageBoundary(dialect, &statement, e.node)
		if dialect == spec.DialectTiDB {
			statement.Unsupported = &spec.UnsupportedDetail{
				Feature: string(node.operation), Reason: spec.UnsupportedVendorBoundaryReason,
				Metadata: map[string]any{"boundary": "vendor"},
			}
		}
		return statement, nil
	}
	if node, ok := e.node.(*triggerStatement); ok {
		// The MySQL trigger family (T29/#108): the typed declaration
		// binds with its bound target and event, and the FOR EACH ROW
		// body members extract through the shared routine member
		// machinery — bounded members keep trigger.body.* features.
		decl := node.declaration
		statement.DDL = &spec.DDL{
			Operation:  node.operation,
			ObjectType: "trigger",
			ObjectName: decl.Name.Name,
			Trigger:    decl,
		}
		if decl.Body != nil {
			decl.Body.Statements = convertRoutineMembers(dialect, rawSQL, node.inner)
			retagTriggerMemberFeatures(decl.Body)
		}
		applyCoverageBoundary(dialect, &statement, e.node)
		if dialect == spec.DialectMySQL {
			// OLD/NEW legality is a static event fact — an INSERT body
			// may never read OLD and a DELETE body never reads NEW.
			// Marking lands on the violating member so sibling member
			// findings and the lifecycle notice still surface (T29).
			applyTriggerOldNewBounds(decl)
		}
		if dialect == spec.DialectTiDB {
			statement.Unsupported = &spec.UnsupportedDetail{
				Feature: string(node.operation), Reason: spec.UnsupportedVendorBoundaryReason,
				Metadata: map[string]any{"boundary": "vendor", "object": "trigger"},
			}
		}
		return statement, nil
	}
	if node, ok := e.node.(*eventStatement); ok {
		// The MySQL event family (T30/#109): the typed declaration
		// carries schedule/completion/enablement facts, and the DO
		// body members extract through the shared routine member
		// machinery — bounded members keep event.body.* features.
		decl := node.declaration
		statement.DDL = &spec.DDL{
			Operation:  node.operation,
			ObjectType: "event",
			ObjectName: decl.Name.Name,
			Event:      decl,
		}
		if decl.Body != nil {
			decl.Body.Statements = convertRoutineMembers(dialect, rawSQL, node.inner)
			retagEventMemberFeatures(decl.Body)
		}
		applyCoverageBoundary(dialect, &statement, e.node)
		if dialect == spec.DialectTiDB {
			statement.Unsupported = &spec.UnsupportedDetail{
				Feature: string(node.operation), Reason: spec.UnsupportedVendorBoundaryReason,
				Metadata: map[string]any{"boundary": "vendor", "object": "event"},
			}
		}
		return statement, nil
	}
	if _, ok := e.node.(*mysqlAlterInstanceStatement); ok {
		// The MySQL-only ALTER INSTANCE ROTATE INNODB MASTER KEY
		// subaction binds its typed declaration — the audit slice owns
		// the statement now (T26-ALTER-INSTANCE-PUBLICATION-01).
		statement.DDL = &spec.DDL{
			Operation:  spec.DDLOperationAlterInstance,
			ObjectType: "instance",
			AlterInstance: &spec.AlterInstanceDeclaration{
				Form: spec.AlterInstanceFormRotateInnodbMasterKey,
			},
		}
		applyCoverageBoundary(dialect, &statement, e.node)
		return statement, nil
	}
	if node, ok := e.node.(*viewStatement); ok {
		if node.declaration.Definition != nil {
			node.declaration.Definition = spec.SelectViewDefinition(node.declaration.Definition, dialect)
		}
		target := node.target
		statement.DDL = &spec.DDL{
			Operation: node.operation, Table: &target, HasSelect: true, View: node.declaration,
			UnextractedOptions: unmodeledViewOptions(node.declaration),
		}
		if node.declaration.Definition != nil {
			statement.DDL.SelectSources = append([]spec.Table(nil), node.declaration.Definition.Sources...)
		}
		applyCoverageBoundary(dialect, &statement, e.node)
		if dialect == spec.DialectTiDB && (node.operation == spec.DDLOperationAlterView || node.declaration.CheckBare) {
			statement.Unsupported = &spec.UnsupportedDetail{
				Feature: "view.syntax", Reason: spec.UnsupportedVendorBoundaryReason,
			}
		}
		return statement, nil
	}

	switch node := e.node.(type) {
	case *ast.CreateTableStmt:
		statement.DDL = extractCreateTable(node, rawSQL)
	case *ast.CreateViewStmt:
		statement.DDL = extractCreateView(node)
		if header, ok := parseViewHeader(rawSQL); ok && header.operation == spec.DDLOperationCreateView {
			header.declaration.Definition = spec.SelectViewDefinition(viewDefinition(node.Select, rawSQL, header.selectStart, 0, true), dialect)
			statement.DDL.View = header.declaration
			statement.DDL.UnextractedOptions = unmodeledViewOptions(header.declaration)
			if header.declaration.Definition != nil {
				statement.DDL.SelectSources = append([]spec.Table(nil), header.declaration.Definition.Sources...)
			}
		}
	case *ast.AlterTableStmt:
		statement.DDL = extractAlterTable(node, rawSQL)
	case *ast.DropTableStmt:
		statement.DDL = extractDropTable(node)
		if node.IsView {
			statement.DDL.View = &spec.ViewDeclaration{TargetOffsets: viewDropTargetOffsets(rawSQL)}
		}
	case *ast.TruncateTableStmt:
		statement.DDL = extractTruncateTable(node)
	case *ast.SplitRegionStmt:
		statement.DDL = extractSplitRegion(node)
	case *ast.CompactTableStmt:
		statement.DDL = extractCompactTable(node)
	case *ast.CreateDatabaseStmt:
		statement.DDL = extractCreateDatabase(node)
	case *ast.DropDatabaseStmt:
		statement.DDL = extractDropDatabase(node)
	case *ast.InsertStmt:
		statement.DML = extractInsert(node)
	case *ast.UpdateStmt:
		statement.DML = extractUpdate(node)
	case *ast.DeleteStmt:
		statement.DML = extractDelete(node)
	case *ast.CreateIndexStmt:
		statement.DDL = extractCreateIndex(node)
	case *ast.DropIndexStmt:
		statement.DDL = extractDropIndex(node)
	case *ast.RenameTableStmt:
		statement.DDL = extractRenameTable(node)
	case *ast.AlterDatabaseStmt:
		statement.DDL = extractAlterDatabase(node)
	case *ast.ProcedureInfo:
		statement.DDL = extractCreateProcedure(node)
	case *ast.DropProcedureStmt:
		statement.DDL = extractDropProcedure(node)
	case *ast.CreateUserStmt:
		statement.DDL = extractCreateUser(node)
	case *ast.AlterUserStmt:
		statement.DDL = extractAlterUser(node)
	case *ast.DropUserStmt:
		statement.DDL = extractDropUser(node)
	case *ast.GrantStmt:
		statement.DDL = extractGrant(node)
	case *ast.RevokeStmt:
		statement.DDL = extractRevoke(node)
	case *ast.CreateResourceGroupStmt:
		statement.DDL = extractCreateResourceGroup(node)
	case *ast.AlterResourceGroupStmt:
		statement.DDL = extractAlterResourceGroup(node)
	case *ast.DropResourceGroupStmt:
		if dialect == spec.DialectMySQL && !node.IfExists {
			// A bare DROP RESOURCE GROUP <name> is the shared form both
			// grammars accept — under MySQL it is the CPU family's drop,
			// so it binds the MySQL registry, never the TiDB RU
			// declaration. IF EXISTS is TiDB-only and keeps the vendor
			// boundary (T24/#103).
			statement.DDL = &spec.DDL{
				Operation:  spec.DDLOperationDropResourceGroup,
				ObjectName: node.ResourceGroupName.L,
				ObjectType: "resource_group",
				MySQLResourceGroup: &spec.MySQLResourceGroupDeclaration{
					Name: node.ResourceGroupName.L,
				},
			}
		} else {
			statement.DDL = extractDropResourceGroup(node)
		}
	case *ast.CreatePlacementPolicyStmt:
		statement.DDL = extractCreatePlacementPolicy(node)
	case *ast.AlterPlacementPolicyStmt:
		statement.DDL = extractAlterPlacementPolicy(node)
	case *ast.DropPlacementPolicyStmt:
		statement.DDL = extractDropPlacementPolicy(node)
	case *ast.AlterInstanceStmt:
		if node.ReloadTLS {
			// `ALTER INSTANCE RELOAD TLS` binds its typed declaration;
			// the NO ROLLBACK ON ERROR member stays variant metadata
			// on the same feature — never a separate feature id
			// (T26-ALTER-INSTANCE-PUBLICATION-01 D1/D7). Other
			// subactions keep the generic alter_instance boundary.
			statement.DDL = &spec.DDL{
				Operation:  spec.DDLOperationAlterInstance,
				ObjectType: "instance",
				AlterInstance: &spec.AlterInstanceDeclaration{
					Form:              spec.AlterInstanceFormReloadTLS,
					NoRollbackOnError: node.NoRollbackOnError,
				},
			}
		}
	case *ast.AlterRangeStmt:
		statement.DDL = extractAlterRangePlacement(node)
	case *ast.CreateSequenceStmt:
		statement.DDL = extractCreateSequence(node)
	case *ast.AlterSequenceStmt:
		statement.DDL = extractAlterSequence(node)
	case *ast.DropSequenceStmt:
		statement.DDL = extractDropSequence(node)
	default:
		statement.Warnings = append(statement.Warnings, fmt.Sprintf("unsupported parsed statement kind %q", e.kind))
	}
	e.applySupplements(&statement)
	applyCoverageBoundary(dialect, &statement, e.node)
	return statement, nil
}

func WrapStatements(stmts []ast.StmtNode, warnings []string) []ExtractedStatement {
	wrapped := make([]ExtractedStatement, 0, len(stmts))
	for _, stmt := range stmts {
		node := stmt
		var supplements *statementSupplements
		if carried, ok := stmt.(*supplementedStatement); ok {
			// Classification and extraction always see the real underlying
			// node; the typed supplements ride beside it.
			node = carried.StmtNode
			supplements = carried.supp
		}
		kind := classify(node)
		wrapped = append(wrapped, ExtractedStatement{
			Kind:      kind,
			RawSQL:    node.Text(),
			Extractor: tidbExtractor{kind: kind, warnings: warnings, node: node, supplements: supplements},
		})
	}
	return wrapped
}

// applySupplements binds adapter-owned typed facts onto the domain statement:
// declared column visibility attributes and the narrow visibility setter's
// action. Facts were verified against the parsed node at bind time, so each
// named column is guaranteed present.
func (e tidbExtractor) applySupplements(statement *spec.Statement) {
	supp := e.supplements
	if supp == nil || statement.DDL == nil {
		return
	}
	ddl := statement.DDL
	switch ddl.Operation {
	case spec.DDLOperationCreateTable:
		for i := range ddl.Columns {
			if visibility, ok := supp.visibility[ddl.Columns[i].Name]; ok {
				ddl.Columns[i].Visibility = visibility
				ddl.Columns[i].VisibilityExplicit = true
			}
			if supp.defaultParens[ddl.Columns[i].Name] {
				ddl.Columns[i].DefaultParenthesized = true
			}
		}
	case spec.DDLOperationAlterTable:
		for i := range ddl.Alter {
			alter := &ddl.Alter[i]
			if supp.setterVisibility != "" && alter.Column != nil {
				// The setter's underlying node is the real AlterColumn
				// identity; swap the default-placeholder action for the
				// typed visibility fact without inventing option facts.
				alter.Action = "set_column_visibility"
				alter.Column.Change = nil
				alter.Column.Definition.Visibility = supp.setterVisibility
				alter.Column.Definition.VisibilityExplicit = true
				continue
			}
			if alter.Column == nil || alter.Column.Definition == nil {
				continue
			}
			if supp.defaultParens[alter.Column.Definition.Name] {
				alter.Column.Definition.DefaultParenthesized = true
			}
			switch alter.Action {
			case "add_columns", "modify_column", "change_column":
				if visibility, ok := supp.visibility[alter.Column.Definition.Name]; ok {
					alter.Column.Definition.Visibility = visibility
					alter.Column.Definition.VisibilityExplicit = true
				}
			}
		}
	case spec.DDLOperationCreateResourceGroup, spec.DDLOperationAlterResourceGroup:
		if supp.burstable == nil || ddl.ResourceGroup == nil {
			return
		}
		for i := range ddl.ResourceGroup.Options {
			if ddl.ResourceGroup.Options[i].Kind != spec.ResourceGroupOptionBurstable {
				continue
			}
			if *supp.burstable {
				ddl.ResourceGroup.Options[i].Burstable = spec.ResourceGroupBurstableEnabled
			} else {
				ddl.ResourceGroup.Options[i].Burstable = spec.ResourceGroupBurstableDisabled
			}
		}
	}
}

func classify(stmt ast.StmtNode) spec.Kind {
	switch node := stmt.(type) {
	case *ast.CreateTableStmt,
		*ast.CreateViewStmt,
		*viewStatement,
		*routineStatement,
		*triggerStatement,
		*eventStatement,
		*ast.CreateIndexStmt,
		*ast.AlterTableStmt,
		*ast.DropTableStmt,
		*ast.DropIndexStmt,
		*ast.RenameTableStmt,
		*ast.TruncateTableStmt,
		*ast.CreateDatabaseStmt,
		*ast.DropDatabaseStmt,
		*ast.AlterDatabaseStmt,
		*ast.ProcedureInfo,
		*ast.DropProcedureStmt,
		*ast.CreateUserStmt,
		*ast.AlterUserStmt,
		*ast.DropUserStmt,
		*ast.GrantStmt,
		*ast.RevokeStmt,
		*ast.CreateResourceGroupStmt,
		*ast.AlterResourceGroupStmt,
		*ast.DropResourceGroupStmt,
		*ast.CreatePlacementPolicyStmt,
		*ast.AlterPlacementPolicyStmt,
		*ast.DropPlacementPolicyStmt,
		*ast.AlterRangeStmt,
		*ast.SplitRegionStmt,
		*ast.CompactTableStmt,
		*ast.CreateSequenceStmt,
		*ast.AlterSequenceStmt,
		*ast.DropSequenceStmt:
		return spec.KindDDL
	case *mysqlResourceGroupStatement:
		if node.setFor {
			return spec.KindUnknown
		}
		return spec.KindDDL
	case *mysqlTablespaceStatement:
		return spec.KindDDL
	case *mysqlServerStatement, *mysqlSRSStatement:
		return spec.KindDDL
	case *mysqlAlterInstanceStatement, *ast.AlterInstanceStmt:
		// Recognized ALTER INSTANCE subactions carry a typed
		// declaration and take the audited-DDL path; dialect and
		// version gates decide their boundary downstream
		// (T26-ALTER-INSTANCE-PUBLICATION-01).
		return spec.KindDDL
	case *ast.InsertStmt,
		*ast.UpdateStmt,
		*ast.DeleteStmt:
		return spec.KindDML
	default:
		return spec.KindUnknown
	}
}

func normalizeSQL(sql string) string {
	return strings.TrimSuffix(strings.TrimSpace(sql), ";")
}
