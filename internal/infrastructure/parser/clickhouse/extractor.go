package clickhouseparser

import (
	"strings"

	chparser "github.com/AfterShip/clickhouse-sql-parser/parser"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

type clickhouseExtractor struct {
	kind spec.Kind
	node chparser.Expr
}

func (e clickhouseExtractor) Extract(dialect spec.Dialect, rawSQL string) (spec.Statement, error) {
	stmt := spec.Statement{
		Kind:          e.kind,
		Dialect:       dialect,
		RawSQL:        rawSQL,
		NormalizedSQL: normalizeSQL(rawSQL),
	}

	switch n := e.node.(type) {
	case *chparser.CreateTable:
		extractCreateTable(&stmt, n)
	case *chparser.AlterTable:
		extractAlterTable(&stmt, n)
	case *chparser.CreateMaterializedView:
		extractCreateMaterializedView(&stmt, n)
	case *chparser.CreateView:
		extractCreateView(&stmt, n)
	case *chparser.CreateDatabase:
		extractCreateDatabase(&stmt, n)
	case *chparser.DropDatabase:
		extractDropDatabase(&stmt, n)
	case *chparser.DropStmt:
		extractDropStmt(&stmt, n)
	case *chparser.TruncateTable:
		extractTruncateTable(&stmt, n)
	case *chparser.RenameStmt:
		extractRenameStmt(&stmt, n)
	case *chparser.OptimizeStmt:
		extractOptimizeStmt(&stmt, n)
	case *chparser.DeleteClause:
		extractDelete(&stmt, n)
	case *chparser.InsertStmt:
		extractInsert(&stmt, n)
	case *chparser.SelectQuery:
		extractSelect(&stmt, n)
	case *chparser.ShowStmt,
		*chparser.DescribeStmt,
		*chparser.ExplainStmt,
		*chparser.UseStmt,
		*chparser.SetStmt,
		*chparser.CheckStmt:
		// Recognized read-only or session-utility statements: complete with no findings.
	case *chparser.CreateDictionary:
		stmt.DDL = &spec.DDL{
			Operation: spec.DDLOperationCreateDictionary,
			ClickHouse: &spec.ClickHouseDDL{
				OnCluster:      extractClusterName(n.OnCluster),
				Sensitive:      true,
				RedactedAction: "CREATE DICTIONARY <redacted>",
			},
		}
		stmt.Unsupported = &spec.UnsupportedDetail{
			Feature: string(spec.DDLOperationCreateDictionary),
			Reason:  "clickhouse CREATE DICTIONARY is recognized but not yet audited",
			SQL:     stmt.PublicSQL(),
		}
	case *chparser.CreateUser:
		stmt.DDL = &spec.DDL{
			Operation: spec.DDLOperationCreateUser,
			ClickHouse: &spec.ClickHouseDDL{
				Sensitive:      true,
				RedactedAction: "CREATE USER <redacted>",
			},
		}
		stmt.Unsupported = &spec.UnsupportedDetail{
			Feature: string(spec.DDLOperationCreateUser),
			Reason:  "clickhouse CREATE USER is recognized but not yet audited",
			SQL:     stmt.PublicSQL(),
		}
	case *chparser.CreateNamedCollection:
		stmt.DDL = &spec.DDL{
			Operation: spec.DDLOperationCreateNamedCollection,
			ClickHouse: &spec.ClickHouseDDL{
				OnCluster:      extractClusterName(n.OnCluster),
				Sensitive:      true,
				RedactedAction: "CREATE NAMED COLLECTION <redacted>",
			},
		}
		stmt.Unsupported = &spec.UnsupportedDetail{
			Feature: string(spec.DDLOperationCreateNamedCollection),
			Reason:  "clickhouse CREATE NAMED COLLECTION is recognized but not yet audited",
			SQL:     stmt.PublicSQL(),
		}
	case *chparser.CreateRole:
		stmt.DDL = &spec.DDL{Operation: spec.DDLOperationCreateRole}
		stmt.Unsupported = &spec.UnsupportedDetail{
			Feature: string(spec.DDLOperationCreateRole),
			Reason:  "clickhouse CREATE ROLE is recognized but not yet audited",
			SQL:     rawSQL,
		}
	case *chparser.AlterRole:
		stmt.Unsupported = &spec.UnsupportedDetail{
			Feature: "alter_role",
			Reason:  "clickhouse ALTER ROLE is recognized but not yet audited",
			SQL:     rawSQL,
		}
	case *chparser.DropUserOrRole:
		stmt.Unsupported = &spec.UnsupportedDetail{
			Feature: "drop_user_or_role",
			Reason:  "clickhouse DROP USER/ROLE is recognized but not yet audited",
			SQL:     rawSQL,
		}
	case *chparser.GrantPrivilegeStmt:
		stmt.DDL = &spec.DDL{Operation: spec.DDLOperationGrant}
		stmt.Unsupported = &spec.UnsupportedDetail{
			Feature: string(spec.DDLOperationGrant),
			Reason:  "clickhouse GRANT is recognized but not yet audited",
			SQL:     rawSQL,
		}
	case *chparser.CreateFunction:
		stmt.DDL = &spec.DDL{Operation: spec.DDLOperationCreateFunction}
		stmt.Unsupported = &spec.UnsupportedDetail{
			Feature: string(spec.DDLOperationCreateFunction),
			Reason:  "clickhouse CREATE FUNCTION is recognized but not yet audited",
			SQL:     rawSQL,
		}
	case *chparser.CreateLiveView:
		stmt.Unsupported = &spec.UnsupportedDetail{
			Feature: "create_live_view",
			Reason:  "clickhouse CREATE LIVE VIEW is recognized but not yet audited",
			SQL:     rawSQL,
		}
	case *chparser.SystemStmt:
		stmt.Unsupported = &spec.UnsupportedDetail{
			Feature: "system_stmt",
			Reason:  "clickhouse SYSTEM administrative command is recognized but not yet audited",
			SQL:     rawSQL,
		}
	default:
		stmt.Unsupported = &spec.UnsupportedDetail{
			Feature: "clickhouse_unmodeled_statement",
			Reason:  "clickhouse statement is recognized by parser but not modeled for audit",
			SQL:     rawSQL,
		}
	}

	return stmt, nil
}

func extractTableIdentifier(id *chparser.TableIdentifier) *spec.Table {
	if id == nil || id.Table == nil {
		return nil
	}
	tbl := &spec.Table{
		Name: unquoteIdent(id.Table.Name),
	}
	if id.Database != nil {
		tbl.Schema = unquoteIdent(id.Database.Name)
	}
	return tbl
}

func extractClusterName(c *chparser.ClusterClause) string {
	if c == nil || c.Expr == nil {
		return ""
	}
	switch v := c.Expr.(type) {
	case *chparser.Ident:
		return unquoteIdent(v.Name)
	case *chparser.StringLiteral:
		return v.Literal
	default:
		return strings.Trim(strings.TrimSpace(chparser.Format(v)), "'\"`")
	}
}

func unquoteIdent(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 {
		if (s[0] == '`' && s[len(s)-1] == '`') || (s[0] == '"' && s[len(s)-1] == '"') {
			return s[1 : len(s)-1]
		}
	}
	return s
}

func nestedIdentName(n *chparser.NestedIdentifier) string {
	if n == nil || n.Ident == nil {
		return ""
	}
	if n.DotIdent != nil {
		return unquoteIdent(n.Ident.Name) + "." + unquoteIdent(n.DotIdent.Name)
	}
	return unquoteIdent(n.Ident.Name)
}
