package clickhousemeta

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

// LoadTableSnapshot reads live table, column, and active-part metadata from ClickHouse system.* tables.
func (p *Provider) LoadTableSnapshot(ctx context.Context, _ spec.Dialect, schema string, table string) (*spec.TableSnapshot, error) {
	db := strings.TrimSpace(schema)
	if db == "" {
		db = "default"
	}

	var (
		engine       string
		engineFull   string
		sortingKey   string
		primaryKey   string
		partitionKey string
		comment      string
		totalRows    sql.NullInt64
		totalBytes   sql.NullInt64
	)

	err := p.db.QueryRowContext(ctx, `
		SELECT engine, engine_full, sorting_key, primary_key, partition_key, comment, total_rows, total_bytes
		FROM system.tables
		WHERE database = ? AND name = ?
		LIMIT 1
	`, db, table).Scan(
		&engine,
		&engineFull,
		&sortingKey,
		&primaryKey,
		&partitionKey,
		&comment,
		&totalRows,
		&totalBytes,
	)
	if errors.Is(err, sql.ErrNoRows) {
		var caseMatches []string
		matchRows, matchErr := p.db.QueryContext(ctx, `
			SELECT name
			FROM system.tables
			WHERE database = ? AND lower(name) = lower(?)
			ORDER BY name
		`, db, table)
		if matchErr == nil {
			for matchRows.Next() {
				var matched string
				if scanErr := matchRows.Scan(&matched); scanErr == nil && matched != "" && matched != table {
					caseMatches = append(caseMatches, matched)
				}
			}
			_ = matchRows.Close()
		}
		var chSnap *spec.ClickHouseTableSnapshot
		if len(caseMatches) > 0 {
			chSnap = &spec.ClickHouseTableSnapshot{
				CaseMismatchTables: caseMatches,
			}
		}
		return &spec.TableSnapshot{
			Schema: db,
			Exists: false,
			Table: &spec.Table{
				Schema: db,
				Name:   table,
			},
			ClickHouse: chSnap,
		}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("query clickhouse table metadata for %s.%s: %w", db, table, err)
	}

	chSnap := &spec.ClickHouseTableSnapshot{
		Engine:          engine,
		EngineFull:      engineFull,
		SortingKey:      sortingKey,
		PrimaryKey:      primaryKey,
		PartitionKey:    partitionKey,
		TotalRowsKnown:  totalRows.Valid,
		TotalBytesKnown: totalBytes.Valid,
	}
	if totalRows.Valid {
		chSnap.TotalRows = totalRows.Int64
	}
	if totalBytes.Valid {
		chSnap.TotalBytes = totalBytes.Int64
	}

	// Read exact case-sensitive columns from system.columns.
	colRows, err := p.db.QueryContext(ctx, `
		SELECT name, type, default_kind, default_expression, comment, compression_codec
		FROM system.columns
		WHERE database = ? AND table = ?
		ORDER BY position
	`, db, table)
	if err != nil {
		return nil, fmt.Errorf("query clickhouse columns for %s.%s: %w", db, table, err)
	}
	defer colRows.Close()

	specCols := make([]spec.Column, 0)
	chCols := make(map[string]spec.ClickHouseColumn)
	for colRows.Next() {
		var (
			name        string
			colType     string
			defaultKind string
			defaultExpr string
			colComment  string
			codecExpr   string
		)
		if scanErr := colRows.Scan(&name, &colType, &defaultKind, &defaultExpr, &colComment, &codecExpr); scanErr != nil {
			return nil, fmt.Errorf("scan clickhouse column for %s.%s: %w", db, table, scanErr)
		}
		isNullable := strings.HasPrefix(colType, "Nullable(") || strings.Contains(colType, "LowCardinality(Nullable(")
		chCol := spec.ClickHouseColumn{
			Name:             name,
			RawType:          colType,
			IsNullable:       isNullable,
			IsLowCardinality: strings.HasPrefix(colType, "LowCardinality("),
			HasCodec:         strings.TrimSpace(codecExpr) != "",
			CodecExpr:        codecExpr,
			HasDefault:       strings.TrimSpace(defaultKind) != "",
			DefaultKind:      defaultKind,
			Comment:          colComment,
		}
		chCols[name] = chCol
		specCols = append(specCols, spec.Column{
			Name:       name,
			Type:       colType,
			Comment:    colComment,
			NotNull:    !isNullable,
			HasDefault: chCol.HasDefault,
		})
	}
	if iterErr := colRows.Err(); iterErr != nil {
		return nil, fmt.Errorf("iterate clickhouse columns for %s.%s: %w", db, table, iterErr)
	}
	chSnap.ColumnsKnown = true
	chSnap.Columns = chCols

	// Read active part count from system.parts (read-only aggregate).
	var activeParts int64
	if partErr := p.db.QueryRowContext(ctx, `
		SELECT count()
		FROM system.parts
		WHERE database = ? AND table = ? AND active = 1
	`, db, table).Scan(&activeParts); partErr == nil {
		chSnap.ActivePartsKnown = true
		chSnap.ActiveParts = int(activeParts)
	}

	options := map[string]string{
		"engine": engine,
	}
	if totalRows.Valid {
		options["table_rows"] = strconv.FormatInt(totalRows.Int64, 10)
	}

	return &spec.TableSnapshot{
		Schema: db,
		Exists: true,
		Table: &spec.Table{
			Schema:  db,
			Name:    table,
			Comment: comment,
		},
		RelationKind: engine,
		Columns:      specCols,
		Options:      options,
		ClickHouse:   chSnap,
	}, nil
}
