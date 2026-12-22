// Package auditmeta prepares metadata-aware audit requests for multiple adapters.
package auditmeta

import (
	"context"
	"errors"
	"strings"

	appaudit "github.com/Fanduzi/DeltaScope/internal/application/audit"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

type schemaTarget struct {
	Schema           string
	Name             string
	RequiresExisting bool
}

func collectTargetTables(ctx context.Context, sqlText string, dialect spec.Dialect, files ...appaudit.SourceFile) ([]schemaTarget, error) {
	return collectTargetTablesWithFormat(ctx, sqlText, dialect, appaudit.MigrationFormatAuto, files...)
}

func collectTargetTablesWithFormat(ctx context.Context, sqlText string, dialect spec.Dialect, migrationFormat appaudit.MigrationFormat, files ...appaudit.SourceFile) ([]schemaTarget, error) {
	var (
		parsed appaudit.ParsedSQL
		err    error
	)
	if len(files) > 0 {
		// Parse each file with its own framing so unclosed comments, quotes, or
		// DELIMITER changes cannot leak across file boundaries during schema inference.
		parsed, err = appaudit.ParseFilesWithMigrationFormat(ctx, files, dialect, migrationFormat)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		var capabilityErr *appaudit.PostgreSQLCapabilityBoundaryError
		if errors.As(err, &capabilityErr) {
			return nil, err
		}
		if errors.Is(err, appaudit.ErrMalformedMigrationDirective) || errors.Is(err, appaudit.ErrInvalidMigrationFormat) {
			return nil, err
		}
	} else {
		parsed, err = appaudit.ParseWithMigrationFormat(ctx, sqlText, dialect, migrationFormat)
		if err != nil && len(parsed.Statements) == 0 {
			return nil, err
		}
	}
	statements, err := appaudit.Extract(ctx, parsed)
	if err != nil {
		return nil, err
	}

	type targetKey struct {
		schema string
		name   string
	}
	targetsByName := make(map[targetKey]schemaTarget)
	order := make([]targetKey, 0)
	for _, statement := range statements {
		for _, target := range statementTargets(statement) {
			if target.Name == "" {
				continue
			}
			key := targetKey{schema: target.Schema, name: target.Name}
			if dialect != spec.DialectPostgreSQL && dialect != spec.DialectClickHouse {
				key.schema, key.name = strings.ToLower(key.schema), strings.ToLower(key.name)
			}
			existing, ok := targetsByName[key]
			if ok {
				existing.RequiresExisting = existing.RequiresExisting || target.RequiresExisting
				targetsByName[key] = existing
				continue
			}
			targetsByName[key] = target
			order = append(order, key)
		}
	}

	targets := make([]schemaTarget, 0, len(order))
	for _, key := range order {
		targets = append(targets, targetsByName[key])
	}
	return targets, nil
}

func statementTargets(statement spec.Statement) []schemaTarget {
	if statement.DDL != nil {
		tables := statement.DDL.TableTargets()
		switch statement.DDL.Operation {
		case spec.DDLOperationCreateTable, spec.DDLOperationAlterTable, spec.DDLOperationDropTable, spec.DDLOperationTruncateTable, spec.DDLOperationOptimizeTable:
			// approved table-backed metadata targets
		case spec.DDLOperationRenameTable:
			if statement.Dialect != spec.DialectClickHouse {
				return nil
			}
			tables = statement.DDL.RenameSourceTables()
		default:
			return nil
		}
		requiresExisting := statement.DDL.Operation != spec.DDLOperationCreateTable
		if statement.Dialect == spec.DialectPostgreSQL && statement.DDL.PGTableIfExists {
			requiresExisting = false
		}
		if statement.Dialect == spec.DialectClickHouse && statement.DDL.ClickHouse != nil && statement.DDL.ClickHouse.IfExists {
			requiresExisting = false
		}
		if statement.DDL.Operation == spec.DDLOperationAlterTable && len(tables) > 1 &&
			!ddlContainsExchangePartition(statement.DDL) {
			// ALTER targets after the first are rename destinations. They are
			// new names, not existing objects: an unqualified destination
			// resolves to the session schema being inferred (no independent
			// signal) and a qualified one points at the future location, so
			// only the altered table participates in session-schema inference.
			// An EXCHANGE PARTITION counterpart is the exception — it names
			// an existing table whose rows move, so it must stay resolved.
			tables = tables[:1]
		}
		targets := make([]schemaTarget, 0, len(tables))
		for _, table := range tables {
			name, schema := table.Name, table.Schema
			if statement.Dialect != spec.DialectPostgreSQL {
				name, schema = strings.TrimSpace(name), strings.TrimSpace(schema)
			}
			if name == "" {
				continue
			}
			targets = append(targets, schemaTarget{
				Schema:           schema,
				Name:             name,
				RequiresExisting: requiresExisting,
			})
		}
		return targets
	}
	if statement.DML != nil {
		targets := statement.DML.MutationTargetTables()
		if len(targets) == 0 {
			return nil
		}
		name := strings.TrimSpace(targets[0].Name)
		if name == "" {
			return nil
		}
		return []schemaTarget{{
			Schema:           strings.TrimSpace(targets[0].Schema),
			Name:             name,
			RequiresExisting: true,
		}}
	}
	return nil
}

// ddlContainsExchangePartition reports whether an ALTER's extra targets
// include an EXCHANGE PARTITION counterpart — an existing table, unlike a
// RENAME destination.
func ddlContainsExchangePartition(ddl *spec.DDL) bool {
	for i := range ddl.Alter {
		if ddl.Alter[i].Action == "exchange_partition" {
			return true
		}
	}
	return false
}
