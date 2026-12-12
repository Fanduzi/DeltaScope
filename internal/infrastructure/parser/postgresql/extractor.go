//go:build postgresql

package postgresql

import (
	"strings"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
	pg_query "github.com/pganalyze/pg_query_go/v6"
)

// ExtractedStatement is the adapter-owned parser result used by the application layer.
type ExtractedStatement struct {
	Kind      spec.Kind
	RawSQL    string
	Extractor spec.StatementExtractor
}

type pgExtractor struct {
	kind spec.Kind
	node *pg_query.Node
}

func (e pgExtractor) Extract(dialect spec.Dialect, rawSQL string) (spec.Statement, error) {
	statement := spec.Statement{
		Kind:          e.kind,
		Dialect:       dialect,
		RawSQL:        rawSQL,
		NormalizedSQL: strings.TrimSuffix(strings.TrimSpace(rawSQL), ";"),
	}
	if e.node == nil {
		return unsupportedStatement(statement, featureNameForUnknown(rawSQL), "postgresql statement did not include a parser node"), nil
	}

	var with *pg_query.WithClause
	switch node := e.node.GetNode().(type) {
	case *pg_query.Node_CreateStmt:
		return extractCreateStmt(statement, node.CreateStmt), nil
	case *pg_query.Node_ViewStmt:
		return extractViewStmt(statement, node.ViewStmt), nil
	case *pg_query.Node_AlterTableStmt:
		return extractAlterTableStmt(statement, node.AlterTableStmt), nil
	case *pg_query.Node_AlterTableMoveAllStmt:
		return extractAlterTableMoveAllStmt(statement, node.AlterTableMoveAllStmt), nil
	case *pg_query.Node_AlterObjectDependsStmt:
		if node.AlterObjectDependsStmt.GetObjectType() == pg_query.ObjectType_OBJECT_MATVIEW {
			return extractAlterMaterializedViewExtension(statement, node.AlterObjectDependsStmt), nil
		}
		return unsupportedStatement(statement, featureNameForNode(e.node), "postgresql statement type is not covered by audited semantics"), nil
	case *pg_query.Node_AlterObjectSchemaStmt:
		return extractAlterObjectSchemaStmt(statement, node.AlterObjectSchemaStmt), nil
	case *pg_query.Node_RenameStmt:
		return extractRenameStmt(statement, node.RenameStmt), nil
	case *pg_query.Node_DropStmt:
		return extractDropStmt(statement, node.DropStmt), nil
	case *pg_query.Node_IndexStmt:
		return extractIndexStmt(statement, node.IndexStmt), nil
	case *pg_query.Node_TruncateStmt:
		return extractTruncateStmt(statement, node.TruncateStmt), nil
	case *pg_query.Node_CreateSchemaStmt:
		return extractCreateSchemaStmt(statement, node.CreateSchemaStmt), nil
	case *pg_query.Node_CreateSeqStmt:
		return extractCreateSeqStmt(statement, node.CreateSeqStmt), nil
	case *pg_query.Node_AlterSeqStmt:
		return extractAlterSeqStmt(statement, node.AlterSeqStmt), nil
	case *pg_query.Node_CreateTableAsStmt:
		return extractCreateTableAsStmt(statement, node.CreateTableAsStmt), nil
	case *pg_query.Node_RefreshMatViewStmt:
		return extractRefreshMatViewStmt(statement, node.RefreshMatViewStmt), nil
	case *pg_query.Node_AlterTypeStmt:
		return extractBaseTypeDeclaration(statement, node.AlterTypeStmt.GetTypeName(), node.AlterTypeStmt.GetOptions(), "set_properties"), nil
	case *pg_query.Node_CreateRangeStmt:
		return extractCreateRangeStmt(statement, node.CreateRangeStmt), nil
	case *pg_query.Node_CreateEnumStmt:
		return extractCreateEnumStmt(statement, node.CreateEnumStmt), nil
	case *pg_query.Node_AlterEnumStmt:
		return extractAlterEnumStmt(statement, node.AlterEnumStmt), nil
	case *pg_query.Node_CompositeTypeStmt:
		return extractCompositeTypeStmt(statement, node.CompositeTypeStmt), nil
	case *pg_query.Node_CreateDomainStmt:
		return extractCreateDomainStmt(statement, node.CreateDomainStmt), nil
	case *pg_query.Node_AlterTsconfigurationStmt:
		return extractAlterTextSearchConfiguration(statement, node.AlterTsconfigurationStmt), nil
	case *pg_query.Node_AlterTsdictionaryStmt:
		return extractAlterTextSearchDictionary(statement, node.AlterTsdictionaryStmt), nil
	case *pg_query.Node_AlterCollationStmt:
		names := node.AlterCollationStmt.GetCollname()
		target := &spec.PGColumnCollation{Name: lastStringFromNodes(names)}
		if len(names) == 2 {
			target.Schema = names[0].GetString_().GetSval()
		}
		statement.DDL = &spec.DDL{Operation: spec.DDLOperationAlterCollation, ObjectType: "collation", ObjectName: target.Name,
			PGCollationRefresh: target, Options: map[string]string{"action": "refresh_version"}}
		return statement, nil
	case *pg_query.Node_AlterDomainStmt:
		return extractAlterDomainStmt(statement, node.AlterDomainStmt), nil
	case *pg_query.Node_CreatePlangStmt:
		return extractCreateLanguageStmt(statement, node.CreatePlangStmt), nil
	case *pg_query.Node_CreateExtensionStmt:
		return extractCreateExtensionStmt(statement, node.CreateExtensionStmt), nil
	case *pg_query.Node_AlterExtensionStmt:
		return extractAlterExtensionStmt(statement, node.AlterExtensionStmt), nil
	case *pg_query.Node_AlterExtensionContentsStmt:
		return extractAlterExtensionContentsStmt(statement, node.AlterExtensionContentsStmt), nil
	case *pg_query.Node_GrantStmt:
		return extractGrantStmt(statement, node.GrantStmt), nil
	case *pg_query.Node_GrantRoleStmt:
		return extractGrantRoleStmt(statement, node.GrantRoleStmt), nil
	case *pg_query.Node_AlterDefaultPrivilegesStmt:
		return extractAlterDefaultPrivilegesStmt(statement, node.AlterDefaultPrivilegesStmt), nil
	case *pg_query.Node_CreatePolicyStmt:
		return extractCreatePolicyStmt(statement, node.CreatePolicyStmt), nil
	case *pg_query.Node_AlterPolicyStmt:
		return extractAlterPolicyStmt(statement, node.AlterPolicyStmt), nil
	case *pg_query.Node_CreateTrigStmt:
		return extractCreateTrigStmt(statement, node.CreateTrigStmt), nil
	case *pg_query.Node_CreateFunctionStmt:
		return extractCreateFunctionStmt(statement, node.CreateFunctionStmt), nil
	case *pg_query.Node_CreatePublicationStmt:
		return extractCreatePublicationStmt(statement, node.CreatePublicationStmt), nil
	case *pg_query.Node_AlterPublicationStmt:
		return extractAlterPublicationStmt(statement, node.AlterPublicationStmt), nil
	case *pg_query.Node_CreateSubscriptionStmt:
		return extractCreateSubscriptionStmt(statement, node.CreateSubscriptionStmt), nil
	case *pg_query.Node_AlterSubscriptionStmt:
		return extractAlterSubscriptionStmt(statement, node.AlterSubscriptionStmt), nil
	case *pg_query.Node_DropSubscriptionStmt:
		return extractDropSubscriptionStmt(statement, node.DropSubscriptionStmt), nil
	case *pg_query.Node_CreateForeignTableStmt:
		return extractCreateForeignTableStmt(statement, node.CreateForeignTableStmt), nil
	case *pg_query.Node_CreateForeignServerStmt:
		return extractCreateForeignServerStmt(statement, node.CreateForeignServerStmt), nil
	case *pg_query.Node_AlterForeignServerStmt:
		return extractAlterForeignServerStmt(statement, node.AlterForeignServerStmt), nil
	case *pg_query.Node_CreateUserMappingStmt:
		return extractCreateUserMappingStmt(statement, node.CreateUserMappingStmt), nil
	case *pg_query.Node_AlterUserMappingStmt:
		return extractAlterUserMappingStmt(statement, node.AlterUserMappingStmt), nil
	case *pg_query.Node_DropUserMappingStmt:
		return extractDropUserMappingStmt(statement, node.DropUserMappingStmt), nil
	case *pg_query.Node_CreateFdwStmt:
		return extractCreateFdwStmt(statement, node.CreateFdwStmt), nil
	case *pg_query.Node_AlterFdwStmt:
		return extractAlterFdwStmt(statement, node.AlterFdwStmt), nil
	case *pg_query.Node_CommentStmt:
		return extractCommentStmt(statement, node.CommentStmt), nil
	case *pg_query.Node_SecLabelStmt:
		return extractSecLabelStmt(statement, node.SecLabelStmt), nil
	case *pg_query.Node_CreateEventTrigStmt:
		return extractCreateEventTrigStmt(statement, node.CreateEventTrigStmt), nil
	case *pg_query.Node_AlterEventTrigStmt:
		return extractAlterEventTrigStmt(statement, node.AlterEventTrigStmt), nil
	case *pg_query.Node_RuleStmt:
		return extractRuleStmt(statement, node.RuleStmt), nil
	case *pg_query.Node_DefineStmt:
		return extractDefineStmt(statement, node.DefineStmt), nil
	case *pg_query.Node_CreateConversionStmt:
		return extractCreateConversionStmt(statement, node.CreateConversionStmt), nil
	case *pg_query.Node_AlterOpFamilyStmt:
		return extractAlterOpFamilyStmt(statement, node.AlterOpFamilyStmt), nil
	case *pg_query.Node_CreateOpFamilyStmt:
		return extractCreateOpFamilyStmt(statement, node.CreateOpFamilyStmt), nil
	case *pg_query.Node_CreateOpClassStmt:
		return extractCreateOpClassStmt(statement, node.CreateOpClassStmt), nil
	case *pg_query.Node_CreateTransformStmt:
		return extractCreateTransformStmt(statement, node.CreateTransformStmt), nil
	case *pg_query.Node_CreateAmStmt:
		return extractCreateAmStmt(statement, node.CreateAmStmt), nil
	case *pg_query.Node_CreateStatsStmt:
		return extractCreateStatsStmt(statement, node.CreateStatsStmt), nil
	case *pg_query.Node_AlterStatsStmt:
		return extractAlterStatsStmt(statement, node.AlterStatsStmt), nil
	case *pg_query.Node_AlterOperatorStmt:
		return extractOperatorEstimators(statement, node.AlterOperatorStmt), nil
	case *pg_query.Node_AlterOwnerStmt:
		return extractAlterOwnerStmt(statement, node.AlterOwnerStmt), nil
	case *pg_query.Node_InsertStmt:
		with = node.InsertStmt.GetWithClause()
		statement.DML = extractInsert(node.InsertStmt)
	case *pg_query.Node_UpdateStmt:
		with = node.UpdateStmt.GetWithClause()
		statement.DML = extractUpdate(node.UpdateStmt)
	case *pg_query.Node_DeleteStmt:
		with = node.DeleteStmt.GetWithClause()
		statement.DML = extractDelete(node.DeleteStmt)
	case *pg_query.Node_TransactionStmt:
		return extractTransactionStmt(statement, node.TransactionStmt), nil
	case *pg_query.Node_VariableSetStmt:
		return extractVariableSetStmt(statement, node.VariableSetStmt), nil
	default:
		return unsupportedStatement(statement, featureNameForNode(e.node), "postgresql statement type is not covered by audited semantics"), nil
	}
	if pgHasModifyingCTE(with) {
		return unsupportedStatement(statement, "dml.with_modifying_cte", "postgresql data-modifying CTE is not covered by audited semantics"), nil
	}
	return statement, nil
}

func extractTransactionStmt(statement spec.Statement, stmt *pg_query.TransactionStmt) spec.Statement {
	if stmt == nil {
		return unsupportedStatement(statement, "transaction", "postgresql statement type is not covered by audited semantics")
	}
	switch stmt.GetKind() {
	case pg_query.TransactionStmtKind_TRANS_STMT_BEGIN,
		pg_query.TransactionStmtKind_TRANS_STMT_START,
		pg_query.TransactionStmtKind_TRANS_STMT_COMMIT,
		pg_query.TransactionStmtKind_TRANS_STMT_SAVEPOINT,
		pg_query.TransactionStmtKind_TRANS_STMT_RELEASE:
		statement.PGSessionControl = &spec.PGSessionControl{PreservesProspectiveState: true}
		return statement
	case pg_query.TransactionStmtKind_TRANS_STMT_ROLLBACK,
		pg_query.TransactionStmtKind_TRANS_STMT_ROLLBACK_TO:
		// ROLLBACK / ROLLBACK TO SAVEPOINT can undo prior DDL in the batch, so
		// prospective state must fail closed while keeping the statement exempt.
		statement.PGSessionControl = &spec.PGSessionControl{PreservesProspectiveState: false}
		return statement
	default:
		return unsupportedStatement(statement, "transaction_prepared", "postgresql prepared transaction statement is not covered by audited semantics")
	}
}

func extractVariableSetStmt(statement spec.Statement, stmt *pg_query.VariableSetStmt) spec.Statement {
	if stmt == nil {
		return unsupportedStatement(statement, "set", "postgresql statement type is not covered by audited semantics")
	}
	name := strings.ToLower(strings.TrimSpace(stmt.GetName()))
	switch name {
	case "role":
		return unsupportedStatement(statement, "set_role", "postgresql role change statement is not covered by audited semantics")
	case "session_authorization":
		return unsupportedStatement(statement, "set_session_authorization", "postgresql session authorization statement is not covered by audited semantics")
	case "session_replication_role":
		return unsupportedStatement(statement, "set_session_replication_role", "postgresql replication role change statement is not covered by audited semantics")
	}
	switch stmt.GetKind() {
	case pg_query.VariableSetKind_VAR_RESET_ALL:
		statement.PGSessionControl = &spec.PGSessionControl{
			PreservesProspectiveState: false,
			ContaminatesSearchPath:    true,
		}
		return statement
	case pg_query.VariableSetKind_VAR_SET_VALUE,
		pg_query.VariableSetKind_VAR_SET_DEFAULT,
		pg_query.VariableSetKind_VAR_SET_CURRENT,
		pg_query.VariableSetKind_VAR_SET_MULTI,
		pg_query.VariableSetKind_VAR_RESET:
		if name == "search_path" {
			statement.PGSessionControl = &spec.PGSessionControl{
				PreservesProspectiveState: false,
				ContaminatesSearchPath:    true,
			}
			return statement
		}
		statement.PGSessionControl = &spec.PGSessionControl{PreservesProspectiveState: true}
		return statement
	default:
		return unsupportedStatement(statement, "set", "postgresql statement type is not covered by audited semantics")
	}
}
