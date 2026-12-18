package audit

import (
	"context"
	"fmt"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
	chparser "github.com/Fanduzi/DeltaScope/internal/infrastructure/parser/clickhouse"
)

func parseClickHouse(ctx context.Context, sql string) (ParsedSQL, error) {
	result, err := chparser.New().Parse(ctx, sql)
	if err != nil {
		return ParsedSQL{}, fmt.Errorf("parse sql: %w", err)
	}

	parsed := ParsedSQL{
		Dialect:    spec.DialectClickHouse,
		Statements: make([]ParsedStatement, 0, len(result.Statements)),
		Warnings:   append([]string(nil), result.Warnings...),
	}

	for _, stmt := range result.Statements {
		parsed.Statements = append(parsed.Statements, ParsedStatement{
			Kind:      stmt.Kind,
			RawSQL:    stmt.RawSQL,
			Extractor: stmt.Extractor,
		})
	}

	attachParsedStatementLocations(parsed.Statements, sql)

	return parsed, nil
}
