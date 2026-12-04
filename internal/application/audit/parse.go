// Package audit orchestrates audit use cases at the application layer.
package audit

import (
	"context"
	"errors"
	"fmt"

	application "github.com/Fanduzi/DeltaScope/internal/application"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
	tidbparser "github.com/Fanduzi/DeltaScope/internal/infrastructure/parser/tidb"
)

// ParsedStatement keeps application-facing statement metadata while hiding parser nodes.
type ParsedStatement struct {
	Kind               spec.Kind               `json:"kind"`
	RawSQL             string                  `json:"raw_sql"`
	Line               int                     `json:"line,omitempty"`
	Column             int                     `json:"col,omitempty"`
	Extractor          spec.StatementExtractor `json:"-"`
	inlineSuppressions *chunkInlineSuppressions
}

// ParsedSQL is the application-owned parsing result used by later extraction steps.
type ParsedSQL struct {
	Dialect        spec.Dialect      `json:"dialect"`
	Statements     []ParsedStatement `json:"statements"`
	Warnings       []string          `json:"warnings,omitempty"`
	failures       []parseFailure
	orphanedChunks []*chunkInlineSuppressions
}

type parseFailure struct {
	RawSQL string
	Line   int
	Column int
	Err    error
}

// PostgreSQLCapabilityBoundaryError reports that PostgreSQL parsing needs a PostgreSQL-capable build.
type PostgreSQLCapabilityBoundaryError struct {
	Message string
}

func (e *PostgreSQLCapabilityBoundaryError) Error() string {
	return e.Message
}

// Parse delegates SQL parsing to the dialect-specific parser adapter.
func Parse(ctx context.Context, sql string, dialect spec.Dialect) (ParsedSQL, error) {
	return parseSQL(ctx, application.NormalizeSQLInput(sql), dialect)
}

func parseSQL(ctx context.Context, sql string, dialect spec.Dialect) (ParsedSQL, error) {
	if dialect != spec.DialectMySQL && dialect != spec.DialectTiDB && dialect != spec.DialectPostgreSQL {
		return ParsedSQL{}, fmt.Errorf("unsupported dialect: %s", dialect)
	}

	parsed := ParsedSQL{Dialect: dialect}
	for _, chunk := range splitSQLStatements(sql, dialect) {
		chunkSuppressions := parseLeadingInlineSuppressions(chunk, dialect)
		statement, err := parseStatement(ctx, chunk.SQL, dialect)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ParsedSQL{}, ctxErr
			}
			var pgCap *PostgreSQLCapabilityBoundaryError
			if errors.As(err, &pgCap) {
				return ParsedSQL{}, err
			}
			parsed.failures = append(parsed.failures, parseFailure{
				RawSQL: chunk.SQL,
				Line:   chunk.Line,
				Column: chunk.Column,
				Err:    err,
			})
			continue
		}
		if len(statement.Statements) == 0 {
			if chunkSuppressions != nil {
				parsed.orphanedChunks = append(parsed.orphanedChunks, chunkSuppressions)
			}
			continue
		}
		if chunkSuppressions != nil {
			statement.Statements[0].inlineSuppressions = chunkSuppressions
		}
		attachParsedStatementLocations(statement.Statements, chunk.SQL)
		translateParsedStatementLocations(statement.Statements, chunk)
		parsed.Statements = append(parsed.Statements, statement.Statements...)
		parsed.Warnings = append(parsed.Warnings, statement.Warnings...)
	}
	if len(parsed.failures) > 0 {
		return parsed, fmt.Errorf("parse sql: %d statement(s) could not be parsed: %w", len(parsed.failures), parsed.failures[0].Err)
	}
	return parsed, nil
}

func translateParsedStatementLocations(statements []ParsedStatement, chunk statementChunk) {
	for i := range statements {
		if statements[i].Line <= 0 {
			continue
		}
		if statements[i].Line == 1 {
			statements[i].Column = chunk.Column
		}
		statements[i].Line += chunk.Line - 1
	}
}

func parseStatement(ctx context.Context, sql string, dialect spec.Dialect) (ParsedSQL, error) {
	switch dialect {
	case spec.DialectMySQL, spec.DialectTiDB:
		return parseTiDB(ctx, sql, dialect)
	case spec.DialectPostgreSQL:
		return parsePostgreSQL(ctx, sql)
	default:
		return ParsedSQL{}, fmt.Errorf("unsupported dialect: %s", dialect)
	}
}

func parseTiDB(ctx context.Context, sql string, dialect spec.Dialect) (ParsedSQL, error) {
	// MySQL ignores /*T! ... */ feature comments entirely; the shared TiDB
	// parser resolves them into AST nodes. Blank them same-width under the
	// MySQL dialect so the parser sees exactly what MySQL executes, while
	// RawSQL and positions keep the original text.
	parseInput := sql
	if dialect == spec.DialectMySQL {
		parseInput = blankTiDBFeatureComments(sql)
	}
	result, err := tidbparser.New().Parse(ctx, parseInput)
	if err != nil {
		return ParsedSQL{}, fmt.Errorf("parse sql: %w", err)
	}

	parsed := ParsedSQL{
		Dialect:    dialect,
		Statements: make([]ParsedStatement, 0, len(result.Statements)),
		Warnings:   append([]string(nil), result.Warnings...),
	}

	for _, stmt := range tidbparser.WrapStatements(result.Statements, result.Warnings) {
		rawSQL := stmt.RawSQL
		if parseInput != sql && len(result.Statements) == 1 {
			// The blanked input would hide the original comment text; the
			// chunk is exactly one statement, so its original text is the
			// authoritative RawSQL.
			rawSQL = sql
		}
		parsed.Statements = append(parsed.Statements, ParsedStatement{
			Kind:      stmt.Kind,
			RawSQL:    rawSQL,
			Extractor: stmt.Extractor,
		})
	}

	return parsed, nil
}
