// Package clickhouseparser parses ClickHouse SQL into parser-neutral domain specifications.
package clickhouseparser

import (
	"context"
	"fmt"
	"strings"

	chparser "github.com/AfterShip/clickhouse-sql-parser/parser"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

// ExtractedStatement is one adapter-owned parsed ClickHouse statement.
type ExtractedStatement struct {
	Kind      spec.Kind
	RawSQL    string
	Extractor spec.StatementExtractor
}

// ParseResult holds parsed ClickHouse statements before domain extraction.
type ParseResult struct {
	Statements []ExtractedStatement
	Warnings   []string
}

// Parser adapts github.com/AfterShip/clickhouse-sql-parser to DeltaScope's audit pipeline.
type Parser struct{}

// New creates a ClickHouse SQL parser adapter.
func New() Parser {
	return Parser{}
}

// Parse parses ClickHouse SQL text into statement extractors while preserving raw slices.
func (Parser) Parse(ctx context.Context, sql string) (ParseResult, error) {
	if err := ctx.Err(); err != nil {
		return ParseResult{}, fmt.Errorf("parse clickhouse sql cancelled: %w", err)
	}
	if strings.TrimSpace(sql) == "" {
		return ParseResult{}, nil
	}

	p := chparser.NewParser(sql)
	stmts, err := p.ParseStmts()
	if err != nil {
		return ParseResult{}, fmt.Errorf("parse clickhouse sql: %w", err)
	}

	result := ParseResult{
		Statements: make([]ExtractedStatement, 0, len(stmts)),
	}
	for i, stmt := range stmts {
		if err := ctx.Err(); err != nil {
			return ParseResult{}, fmt.Errorf("parse clickhouse sql cancelled: %w", err)
		}
		// End() can omit FINAL or a closing parenthesis. The next start bounds the full statement.
		raw := strings.TrimSpace(sql)
		if len(stmts) > 1 {
			end := len(sql)
			if i+1 < len(stmts) {
				end = int(stmts[i+1].Pos())
			}
			raw = strings.TrimRight(sql[stmt.Pos():end], "; \t\r\n")
		}
		kind := classifyStatementKind(stmt)
		result.Statements = append(result.Statements, ExtractedStatement{
			Kind:   kind,
			RawSQL: raw,
			Extractor: clickhouseExtractor{
				kind: kind,
				node: stmt,
			},
		})
	}
	return result, nil
}

func classifyStatementKind(stmt chparser.Expr) spec.Kind {
	switch stmt.(type) {
	case *chparser.CreateTable,
		*chparser.AlterTable,
		*chparser.DropStmt,
		*chparser.TruncateTable,
		*chparser.RenameStmt,
		*chparser.OptimizeStmt,
		*chparser.CreateDatabase,
		*chparser.DropDatabase,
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
		*chparser.GrantPrivilegeStmt:
		return spec.KindDDL
	case *chparser.DeleteClause,
		*chparser.InsertStmt,
		*chparser.SelectQuery:
		return spec.KindDML
	default:
		return spec.KindUnknown
	}
}

func normalizeSQL(raw string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
}
