package mysqlmeta

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
	tidbparser "github.com/Fanduzi/DeltaScope/internal/infrastructure/parser/tidb"
)

func (p *Provider) loadColumns(ctx context.Context, snapshot *spec.TableSnapshot) error {
	rows, err := p.db.QueryContext(ctx, `
		select column_name, column_type, character_set_name, collation_name, column_comment,
		       column_default, is_nullable, extra, generation_expression
		from information_schema.columns
		where table_schema = ? and table_name = ?
		order by ordinal_position
	`, snapshot.Schema, snapshot.Table.Name)
	if err != nil {
		return fmt.Errorf("query table columns: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var name, columnType, isNullable, extra string
		var charset, collation, comment, defaultValue, generationExpr sql.NullString
		if err := rows.Scan(&name, &columnType, &charset, &collation, &comment, &defaultValue, &isNullable, &extra, &generationExpr); err != nil {
			return fmt.Errorf("scan table column: %w", err)
		}
		typeText, length, unsigned := parseColumnType(columnType)
		extraTokens := catalogExtraTokens(extra)
		column := spec.Column{
			Name:          name,
			Type:          typeText,
			Length:        length,
			Charset:       charset.String,
			Collation:     collation.String,
			Comment:       comment.String,
			Unsigned:      unsigned,
			NotNull:       strings.EqualFold(isNullable, "NO"),
			AutoIncrement: strings.Contains(strings.ToLower(extra), "auto_increment"),
			HasDefault:    defaultValue.Valid,
			DefaultValue:  defaultValue.String,
		}
		// The CURRENT_TIMESTAMP marker is only meaningful on temporal
		// columns: on a VARCHAR row the stored bytes are the string literal
		// 'CURRENT_TIMESTAMP', not the temporal function. The catalog
		// cannot recover which declaration produced them, but the column
		// type is authoritative — a non-temporal base type never stores a
		// temporal function default.
		if defaultValue.Valid && strings.EqualFold(defaultValue.String, "current_timestamp") && temporalDefaultColumnType(typeText) {
			column.DefaultIsCurrentTimestamp = true
		}
		// A non-NULL COLUMN_DEFAULT is always a stored representation, never
		// proof of a SQL NULL default: the text "null" is the string literal
		// 'null', while a real DEFAULT NULL surfaces as a NULL row. A NULL
		// column_default also cannot distinguish an omitted DEFAULT clause
		// from an explicit DEFAULT NULL, so neither sets DefaultIsNull here.
		if strings.Contains(strings.ToLower(extra), "on update current_timestamp") {
			column.OnUpdateCurrentTimestamp = true
		}
		// T07: generation presence comes from the GENERATED EXTRA token or
		// non-empty GENERATION_EXPRESSION text, never from declaration
		// spelling. Storage comes only from unambiguous STORED/VIRTUAL
		// tokens — a missing or contradictory pair stays explicit unknown
		// storage. Absent or unparseable expression text stays an explicit
		// unknown expression fact rather than collapsing into a known-empty
		// one or a fake absent column.
		generationText := ""
		if generationExpr.Valid {
			generationText = strings.TrimSpace(generationExpr.String)
		}
		if extraTokens["generated"] || generationText != "" {
			generated := &spec.GeneratedColumn{Expression: spec.ExpressionFacts{}}
			switch {
			case extraTokens["stored"] && !extraTokens["virtual"]:
				generated.Storage = spec.GeneratedStorageStored
			case extraTokens["virtual"] && !extraTokens["stored"]:
				generated.Storage = spec.GeneratedStorageVirtual
			default:
				generated.Storage = spec.GeneratedStorageUnknown
			}
			if generationText != "" {
				generated.Expression = tidbparser.ParseCatalogExpressionFacts(generationText)
			}
			column.Generated = generated
		}
		// DEFAULT_GENERATED marks an expression default: keep the raw catalog
		// bytes in DefaultValue and carry parsed facts separately. A bare
		// temporal current_timestamp keeps the existing temporal contract
		// (DefaultIsCurrentTimestamp, no DefaultExpression). Undecodable or
		// absent expression text is an explicit unknown fact.
		if extraTokens["default_generated"] && !column.DefaultIsCurrentTimestamp {
			// Catalog-stored expression defaults are always parenthesized —
			// the flag mirrors the authored-syntax fact, not the value.
			column.DefaultParenthesized = true
			if defaultValue.Valid && strings.TrimSpace(defaultValue.String) != "" {
				column.DefaultExpression = ptrExpressionFacts(tidbparser.ParseCatalogExpressionFacts(defaultValue.String))
			} else {
				column.DefaultExpression = &spec.ExpressionFacts{}
			}
		}
		// A stored literal carries its decoded value bytes verbatim on all
		// anchors — no quoting or unescaping applies. The kind comes from
		// the column's own type family, never from guessing at the byte
		// content. The recorded bytes are the literal *identity fact*;
		// whether a pair shares a proven encoding is the comparison's
		// domain check (T08-R2) — scale-normalized catalog text like 1.00
		// is recorded, not normalized to the AST integer's 1.
		if defaultValue.Valid && !column.DefaultIsCurrentTimestamp && column.DefaultExpression == nil {
			column.DefaultLiteral = &spec.LiteralDefaultFacts{
				Kind:  catalogLiteralKind(typeText),
				Value: defaultValue.String,
			}
		}
		// EXTRA is complete for every catalog row: INVISIBLE is the only
		// invisibility marker, so its absence proves effective visibility.
		// VisibilityExplicit stays false — the catalog cannot prove the
		// declaration carried the keyword.
		if extraTokens["invisible"] {
			column.Visibility = spec.ColumnVisibilityInvisible
		} else {
			column.Visibility = spec.ColumnVisibilityVisible
		}
		snapshot.Columns = append(snapshot.Columns, column)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate table columns: %w", err)
	}
	return nil
}

// catalogBaseType reduces a parsed column type to its base keyword:
// faithful forms like decimal(10,2) or enum('a','b') lose their parameter
// span, and attribute text after the base is ignored.
func catalogBaseType(typeText string) string {
	lower := strings.ToLower(strings.TrimSpace(typeText))
	if i := strings.IndexByte(lower, '('); i >= 0 {
		lower = lower[:i]
	}
	if fields := strings.Fields(lower); len(fields) > 0 {
		return fields[0]
	}
	return ""
}

// temporalDefaultColumnType reports the only column base types that can
// carry a CURRENT_TIMESTAMP default under any supported anchor — TIMESTAMP
// and DATETIME. Any other base type storing the bytes CURRENT_TIMESTAMP
// carries the plain string literal.
func temporalDefaultColumnType(typeText string) bool {
	switch catalogBaseType(typeText) {
	case "timestamp", "datetime":
		return true
	default:
		return false
	}
}

// catalogLiteralKind names the comparison domain for a stored literal from
// the column's own type family: numeric bases decode to numeric literals,
// every other family keeps string bytes. It never inspects the byte
// content — the family is the authoritative domain.
func catalogLiteralKind(typeText string) string {
	switch catalogBaseType(typeText) {
	case "tinyint", "smallint", "mediumint", "int", "integer", "bigint",
		"decimal", "numeric", "float", "double", "real", "year":
		return spec.LiteralDefaultNumeric
	default:
		return spec.LiteralDefaultString
	}
}

// catalogExtraTokens splits the EXTRA attribute string into lowercase word
// tokens so compound markers like "VIRTUAL GENERATED" and "DEFAULT_GENERATED"
// are matched exactly, never by substring bleed.
func catalogExtraTokens(extra string) map[string]bool {
	tokens := make(map[string]bool)
	for _, token := range strings.FieldsFunc(strings.ToLower(extra), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_'
	}) {
		tokens[token] = true
	}
	return tokens
}

func ptrExpressionFacts(facts spec.ExpressionFacts) *spec.ExpressionFacts {
	return &facts
}

func (p *Provider) loadIndexes(ctx context.Context, snapshot *spec.TableSnapshot, dialect spec.Dialect) error {
	// sub_part/collation are the bounded plain-key knownness facts: a prefix
	// length, a descending part, or a NULL column_name (expression key part)
	// means the index must not enter ordinary-key comparisons. Both columns
	// exist on every supported anchor; a server without them fails the query
	// and surfaces a load error rather than a guessed shape.
	//
	// IS_VISIBLE is version-gated: MySQL 5.7 has no such column (index
	// visibility landed in 8.0) while 8.0/8.4 and TiDB expose it. The
	// capability probe keeps 5.7 loading honestly — members there carry an
	// unknown Visibility instead of a guessed "visible" or a failed query.
	hasVisible, err := p.statisticsHasIsVisible(ctx)
	if err != nil {
		return err
	}
	visibleSelect := ""
	if hasVisible {
		visibleSelect = ", is_visible"
	}
	// EXPRESSION carries the catalog-stored functional key-part text (MySQL
	// 8.0.13+ and TiDB); MySQL 5.7 has no such column and functional parts
	// cannot exist there, so the probe keeps the row shape honest per
	// anchor instead of selecting a column that may not exist.
	hasExpression, err := p.statisticsHasExpression(ctx)
	if err != nil {
		return err
	}
	expressionSelect := ""
	if hasExpression {
		expressionSelect = ", expression"
	}
	rows, err := p.db.QueryContext(ctx, `
		select index_name, non_unique, index_type, column_name, cardinality,
			sub_part, collation`+visibleSelect+expressionSelect+`
		from information_schema.statistics
		where table_schema = ? and table_name = ?
		order by index_name, seq_in_index
	`, snapshot.Schema, snapshot.Table.Name)
	if err != nil {
		return fmt.Errorf("query table indexes: %w", err)
	}
	defer rows.Close()

	indexes := make(map[string]*spec.Index)
	order := make([]string, 0)

	for rows.Next() {
		var name, indexType string
		var columnName, collation, visible, expression sql.NullString
		var nonUnique int
		var cardinality, subPart sql.NullInt64
		dest := []any{&name, &nonUnique, &indexType, &columnName, &cardinality, &subPart, &collation}
		if hasVisible {
			dest = append(dest, &visible)
		}
		if hasExpression {
			dest = append(dest, &expression)
		}
		if err := rows.Scan(dest...); err != nil {
			return fmt.Errorf("scan table index: %w", err)
		}

		var cardinalityValue *int64
		if cardinality.Valid {
			cardinalityValue = ptrInt64(cardinality.Int64)
		}
		accumulateIndexRow(indexes, &order, dialect, name, nonUnique, indexType,
			indexMemberRow{columnName: columnName, collation: collation, subPart: subPart, visible: visible, expression: expression},
			cardinalityValue, snapshot.Columns)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate table indexes: %w", err)
	}

	for _, name := range order {
		index := indexes[name]
		index.SetKeyParts(index.KeyParts)
		if index.Kind == spec.IndexKindPrimary {
			snapshot.PrimaryKey = index
			continue
		}
		snapshot.Indexes = append(snapshot.Indexes, *index)
	}
	return nil
}

// loadForeignKeys loads the table's foreign-key members into
// snapshot.Constraints — the only constraint type the collection vouches
// for on the provider path (primary-key identity lives on PrimaryKey and
// unique keys on index members; statement-derived shapes may append
// primary_key members the parser itself proved). KEY_COLUMN_USAGE rows
// with a non-NULL referenced table are exactly the FK column pairs, in
// ORDINAL_POSITION order, so local and referenced columns fold into
// aligned ordered lists. REFERENTIAL_CONSTRAINTS supplies delete/update
// rules; a MATCH option other than NONE counts as an unmodeled refer
// action rather than silently dropping. A clean empty result is a proven
// empty set — never a withheld one — while query/scan failures propagate
// because a failed catalog read is not an answerable absence.
func (p *Provider) loadForeignKeys(ctx context.Context, snapshot *spec.TableSnapshot) error {
	rows, err := p.db.QueryContext(ctx, `
		select k.constraint_name, k.column_name,
			k.referenced_table_schema, k.referenced_table_name, k.referenced_column_name,
			r.delete_rule, r.update_rule, r.match_option
		from information_schema.key_column_usage k
		left join information_schema.referential_constraints r
			on r.constraint_schema = k.constraint_schema
			and r.table_name = k.table_name
			and r.constraint_name = k.constraint_name
		where k.table_schema = ? and k.table_name = ?
			and k.referenced_table_name is not null
		order by k.constraint_name, k.ordinal_position
	`, snapshot.Schema, snapshot.Table.Name)
	if err != nil {
		return fmt.Errorf("query table foreign keys: %w", err)
	}
	defer rows.Close()

	constraints := make([]spec.Constraint, 0)
	byName := make(map[string]int)
	for rows.Next() {
		var name, column, refSchema, refTable, refColumn string
		var deleteRule, updateRule, matchOption sql.NullString
		if err := rows.Scan(&name, &column, &refSchema, &refTable, &refColumn,
			&deleteRule, &updateRule, &matchOption); err != nil {
			return fmt.Errorf("scan table foreign key: %w", err)
		}
		pos, seen := byName[name]
		if !seen {
			constraints = append(constraints, spec.Constraint{Type: "foreign_key", Name: name})
			pos = len(constraints) - 1
			byName[name] = pos
		}
		member := &constraints[pos]
		member.Columns = append(member.Columns, column)
		member.ReferencedSchema = refSchema
		member.ReferencedTable = refTable
		member.ReferencedColumns = append(member.ReferencedColumns, refColumn)
		if deleteRule.Valid {
			member.OnDelete = referActionName(deleteRule.String)
		}
		if updateRule.Valid {
			member.OnUpdate = referActionName(updateRule.String)
		}
		if matchOption.Valid && !strings.EqualFold(matchOption.String, "NONE") {
			member.UnmodeledReferActions++
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate table foreign keys: %w", err)
	}
	snapshot.Constraints = constraints
	return nil
}

// loadTiDBReferencedBy loads every catalog-proven inbound foreign-key edge:
// the distinct child table identities whose KEY_COLUMN_USAGE rows name this
// table as their referenced table. A clean empty result publishes a proven
// empty set; a query or row failure propagates because a failed catalog read
// is not an answerable absence. The read is TiDB-scoped — it exists for the
// TTL prerequisite check and leaves MySQL's unvouched inbound-edge contract
// unchanged.
func (p *Provider) loadTiDBReferencedBy(ctx context.Context, snapshot *spec.TableSnapshot) error {
	rows, err := p.db.QueryContext(ctx, `
		select distinct table_schema, table_name
		from information_schema.key_column_usage
		where referenced_table_schema = ? and referenced_table_name = ?
		order by table_schema, table_name
	`, snapshot.Schema, snapshot.Table.Name)
	if err != nil {
		return fmt.Errorf("query inbound foreign keys: %w", err)
	}
	defer rows.Close()

	snapshot.ReferencedBy = []spec.Table{}
	for rows.Next() {
		var schema, table string
		if err := rows.Scan(&schema, &table); err != nil {
			return fmt.Errorf("scan inbound foreign key: %w", err)
		}
		snapshot.ReferencedBy = append(snapshot.ReferencedBy, spec.Table{Schema: schema, Name: table})
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate inbound foreign keys: %w", err)
	}
	return nil
}

// LoadInboundForeignKeys reads the catalog-visible foreign keys other
// tables declare on this table for the standalone DROP INDEX binding: one
// row per constraint member, folded into the child identity plus that
// constraint's ordered referenced columns. The snapshot loader stays
// child-side, so this is the only read that can vouch a parent's inbound
// dependency (issue #88 F04). A row is visible only when the catalog
// exposes it; query and scan failures propagate — a failed read is never an
// answerable absence.
func (p *Provider) LoadInboundForeignKeys(ctx context.Context, _ spec.Dialect, schema, table string) ([]spec.InboundForeignKey, error) {
	rows, err := p.db.QueryContext(ctx, `
		select k.table_schema, k.table_name, k.constraint_name, k.referenced_column_name
		from information_schema.key_column_usage k
		where k.referenced_table_schema = ? and k.referenced_table_name = ?
			and k.referenced_column_name is not null
		order by k.table_schema, k.table_name, k.constraint_name, k.ordinal_position
	`, schema, table)
	if err != nil {
		return nil, fmt.Errorf("query inbound foreign key directory: %w", err)
	}
	defer rows.Close()

	edges := make([]spec.InboundForeignKey, 0)
	byConstraint := make(map[string]int)
	for rows.Next() {
		var childSchema, childTable, constraint, column string
		if err := rows.Scan(&childSchema, &childTable, &constraint, &column); err != nil {
			return nil, fmt.Errorf("scan inbound foreign key directory: %w", err)
		}
		key := childSchema + "\x00" + childTable + "\x00" + constraint
		pos, seen := byConstraint[key]
		if !seen {
			edges = append(edges, spec.InboundForeignKey{Schema: childSchema, Table: childTable})
			pos = len(edges) - 1
			byConstraint[key] = pos
		}
		edges[pos].ReferencedColumns = append(edges[pos].ReferencedColumns, column)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate inbound foreign key directory: %w", err)
	}
	return edges, nil
}

// loadCheckConstraints loads the table's CHECK members into
// snapshot.Constraints after the foreign keys — name, enforcement state,
// and the parsed clause's structural facts (never the raw expression
// text). Two live catalog shapes exist, probed on the anchors:
//   - MySQL 8.0.16+: members sit in TABLE_CONSTRAINTS with ENFORCED; the
//     clause joins from CHECK_CONSTRAINTS on catalog+schema+name (that
//     table has no TABLE_NAME column on MySQL).
//   - TiDB v8.5.0: members sit only in TIDB_CHECK_CONSTRAINTS (which does
//     carry TABLE_NAME); TABLE_CONSTRAINTS stores no CHECK rows and no
//     catalog column exposes the enforcement bit — SHOW CREATE's
//     /*!80016 NOT ENFORCED */ marker is the only surface, so provider
//     members stay enforcement-unvouched on TiDB.
//
// MySQL 5.7 stores no CHECK members at all. A catalog without the
// relevant capability leaves member facts unproven rather than guessed.
// Query failures propagate — a failed catalog read is not an answerable
// absence.
func (p *Provider) loadCheckConstraints(ctx context.Context, snapshot *spec.TableSnapshot) error {
	hasTidb, err := p.tidbCheckConstraintsTableExists(ctx)
	if err != nil {
		return fmt.Errorf("probe tidb_check_constraints table: %w", err)
	}
	if hasTidb {
		return p.loadTiDBCheckConstraints(ctx, snapshot)
	}
	hasEnforced, err := p.tableConstraintsHasEnforced(ctx)
	if err != nil {
		return fmt.Errorf("probe table_constraints.enforced: %w", err)
	}
	hasClauses, err := p.checkConstraintsTableExists(ctx)
	if err != nil {
		return fmt.Errorf("probe check_constraints table: %w", err)
	}

	enforcedSel, clauseSel, join := "null", "null", ""
	if hasEnforced {
		enforcedSel = "tc.enforced"
	}
	if hasClauses {
		clauseSel = "cc.check_clause"
		join = `
		left join information_schema.check_constraints cc
			on cc.constraint_catalog = tc.constraint_catalog
			and cc.constraint_schema = tc.constraint_schema
			and cc.constraint_name = tc.constraint_name`
	}
	rows, err := p.db.QueryContext(ctx, `
		select tc.constraint_name, `+enforcedSel+`, `+clauseSel+`
		from information_schema.table_constraints tc`+join+`
		where tc.table_schema = ? and tc.table_name = ?
			and tc.constraint_type = 'CHECK'
		order by tc.constraint_name
	`, snapshot.Schema, snapshot.Table.Name)
	if err != nil {
		return fmt.Errorf("query table check constraints: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var name string
		var enforced, clause sql.NullString
		if err := rows.Scan(&name, &enforced, &clause); err != nil {
			return fmt.Errorf("scan table check constraint: %w", err)
		}
		member := spec.Constraint{Type: "check", Name: name}
		if enforced.Valid {
			member.Enforced = checkEnforcementName(enforced.String)
		}
		if clause.Valid {
			facts := tidbparser.ParseCatalogExpressionFacts(clause.String)
			member.Expression = &facts
			for _, ref := range facts.References {
				if !ref.Qualified() {
					member.Columns = append(member.Columns, ref.Name)
				}
			}
		}
		snapshot.Constraints = append(snapshot.Constraints, member)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate table check constraints: %w", err)
	}

	return p.finishCheckConstraintLoad(ctx, snapshot)
}

// loadTiDBCheckConstraints loads CHECK members on the TiDB catalog shape:
// TIDB_CHECK_CONSTRAINTS carries TABLE_NAME and CHECK_CLAUSE but no
// enforcement column (verified on the v8.5.0 anchor — enforcement is only
// rendered inside SHOW CREATE output). Members therefore arrive with
// Enforced unvouched; ordered state transitions carry the flip knowledge.
func (p *Provider) loadTiDBCheckConstraints(ctx context.Context, snapshot *spec.TableSnapshot) error {
	rows, err := p.db.QueryContext(ctx, `
		select constraint_name, check_clause
		from information_schema.tidb_check_constraints
		where constraint_schema = ? and table_name = ?
		order by constraint_name
	`, snapshot.Schema, snapshot.Table.Name)
	if err != nil {
		return fmt.Errorf("query tidb check constraints: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var name, clause string
		if err := rows.Scan(&name, &clause); err != nil {
			return fmt.Errorf("scan tidb check constraint: %w", err)
		}
		member := spec.Constraint{Type: "check", Name: name}
		facts := tidbparser.ParseCatalogExpressionFacts(clause)
		member.Expression = &facts
		for _, ref := range facts.References {
			if !ref.Qualified() {
				member.Columns = append(member.Columns, ref.Name)
			}
		}
		snapshot.Constraints = append(snapshot.Constraints, member)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate tidb check constraints: %w", err)
	}
	return p.finishCheckConstraintLoad(ctx, snapshot)
}

// finishCheckConstraintLoad applies the shared tail of
// loadCheckConstraints: the collection vouches for foreign keys, checks,
// and statement-proven primary_key members — primary keys live on
// PrimaryKey and unique keys on index members. Any other
// TABLE_CONSTRAINTS type is a member this projection cannot represent, so
// its presence unvouches the collection rather than letting a partial
// answer pose as complete.
func (p *Provider) finishCheckConstraintLoad(ctx context.Context, snapshot *spec.TableSnapshot) error {
	var unmodeled int
	err := p.db.QueryRowContext(ctx, `
		select count(*)
		from information_schema.table_constraints
		where table_schema = ? and table_name = ?
			and constraint_type not in ('PRIMARY KEY', 'UNIQUE', 'FOREIGN KEY', 'CHECK')
	`, snapshot.Schema, snapshot.Table.Name).Scan(&unmodeled)
	if err != nil {
		return fmt.Errorf("query table unmodeled constraint types: %w", err)
	}
	if unmodeled > 0 {
		snapshot.ConstraintsUnknown = true
	}
	return nil
}

// tidbCheckConstraintsTableExists reports whether this server's
// information_schema exposes the TiDB-specific TIDB_CHECK_CONSTRAINTS
// member table (the only catalog with TABLE_NAME attribution for checks
// on TiDB; absent on MySQL).
func (p *Provider) tidbCheckConstraintsTableExists(ctx context.Context) (bool, error) {
	var n int
	err := p.db.QueryRowContext(ctx, `
		select count(*) from information_schema.`+"`tables`"+`
		where table_schema = 'information_schema'
			and table_name = 'TIDB_CHECK_CONSTRAINTS'
	`).Scan(&n)
	if err != nil {
		if err == sql.ErrNoRows {
			return false, nil
		}
		return false, err
	}
	return n > 0, nil
}

// checkEnforcementName normalizes the catalog ENFORCED token into the
// constraint vocabulary — an unrecognized value stays empty rather than a
// guessed fact.
func checkEnforcementName(token string) string {
	switch strings.ToUpper(strings.TrimSpace(token)) {
	case "YES":
		return "enforced"
	case "NO":
		return "not_enforced"
	default:
		return ""
	}
}

// tableConstraintsHasEnforced reports whether this server's
// information_schema.TABLE_CONSTRAINTS exposes the ENFORCED column
// (MySQL 8.0.16+, TiDB; absent on MySQL 5.7). The probe queries the
// catalog itself so the answer reflects the connected server, not a
// version guess.
func (p *Provider) tableConstraintsHasEnforced(ctx context.Context) (bool, error) {
	var n int
	err := p.db.QueryRowContext(ctx, `
		select count(*) from information_schema.`+"`columns`"+`
		where table_schema = 'information_schema'
			and table_name = 'TABLE_CONSTRAINTS'
			and column_name = 'ENFORCED'
	`).Scan(&n)
	if err != nil {
		if err == sql.ErrNoRows {
			return false, nil
		}
		return false, err
	}
	return n > 0, nil
}

// checkConstraintsTableExists reports whether this server's
// information_schema exposes the CHECK_CONSTRAINTS clause table (MySQL
// 8.0.16+, TiDB; absent on MySQL 5.7 where CHECK syntax parses but is
// ignored).
func (p *Provider) checkConstraintsTableExists(ctx context.Context) (bool, error) {
	var n int
	err := p.db.QueryRowContext(ctx, `
		select count(*) from information_schema.`+"`tables`"+`
		where table_schema = 'information_schema'
			and table_name = 'CHECK_CONSTRAINTS'
	`).Scan(&n)
	if err != nil {
		if err == sql.ErrNoRows {
			return false, nil
		}
		return false, err
	}
	return n > 0, nil
}

// referActionName normalizes a catalog DELETE_RULE/UPDATE_RULE token into
// the same lowercase vocabulary parser-extracted referential actions use.
// An unrecognized token stays an empty string rather than a guessed fact.
func referActionName(rule string) string {
	switch strings.ToUpper(strings.TrimSpace(rule)) {
	case "RESTRICT":
		return "restrict"
	case "CASCADE":
		return "cascade"
	case "SET NULL":
		return "set_null"
	case "NO ACTION":
		return "no_action"
	case "SET DEFAULT":
		return "set_default"
	default:
		return ""
	}
}

// statisticsHasIsVisible reports whether this server's
// information_schema.STATISTICS exposes the IS_VISIBLE column (MySQL 8.0+,
// TiDB; absent on MySQL 5.7). The probe queries the catalog itself so the
// answer reflects the connected server, not a version guess.
func (p *Provider) statisticsHasIsVisible(ctx context.Context) (bool, error) {
	var n int
	// The backtick-quoted catalog table keeps this probe distinct from the
	// member-row SELECT against the same schema.
	err := p.db.QueryRowContext(ctx, `
		select count(*) from information_schema.`+"`columns`"+`
		where table_schema = 'information_schema'
			and table_name = 'STATISTICS'
			and column_name = 'IS_VISIBLE'
	`).Scan(&n)
	if err != nil {
		if err == sql.ErrNoRows {
			return false, nil
		}
		return false, fmt.Errorf("probe statistics is_visible: %w", err)
	}
	return n > 0, nil
}

// statisticsHasExpression reports whether this server's
// information_schema.STATISTICS exposes the EXPRESSION column (MySQL
// 8.0.13+, TiDB; absent on 5.7). Like the IS_VISIBLE probe, the answer
// comes from the catalog itself.
func (p *Provider) statisticsHasExpression(ctx context.Context) (bool, error) {
	var n int
	err := p.db.QueryRowContext(ctx, `
		select count(*) from information_schema.`+"`columns`"+`
		where table_schema = 'information_schema'
			and table_name = 'STATISTICS'
			and column_name = 'EXPRESSION'
	`).Scan(&n)
	if err != nil {
		if err == sql.ErrNoRows {
			return false, nil
		}
		return false, fmt.Errorf("probe statistics expression: %w", err)
	}
	return n > 0, nil
}

// indexMemberRow carries one STATISTICS member row's plain-key knownness
// facts: which column it names, its sort direction, and its prefix length.
// A NULL column_name marks an expression key part; a NULL collation on a
// named member means the row is not classifiable as a plain ascending part.
// visible carries the index-level IS_VISIBLE fact (constant across the
// index's rows); a NULL/unsupported value leaves Visibility unknown.
// expression carries the catalog-stored functional key-part text when the
// server exposes it.
type indexMemberRow struct {
	columnName sql.NullString
	collation  sql.NullString
	subPart    sql.NullInt64
	visible    sql.NullString
	expression sql.NullString
}

func accumulateIndexRow(indexes map[string]*spec.Index, order *[]string, dialect spec.Dialect, name string, nonUnique int, indexType string, member indexMemberRow, cardinality *int64, columns []spec.Column) {
	index, ok := indexes[name]
	if !ok {
		index = &spec.Index{
			Name: name,
			Kind: classifyIndex(dialect, name, nonUnique, indexType),
		}
		indexes[name] = index
		*order = append(*order, name)
	}
	if index.Visibility == "" {
		switch {
		case strings.EqualFold(member.visible.String, "yes"):
			index.Visibility = spec.ColumnVisibilityVisible
		case member.visible.Valid && strings.EqualFold(member.visible.String, "no"):
			index.Visibility = spec.ColumnVisibilityInvisible
		}
	}

	// STATISTICS emits rows in seq_in_index order inside each index group,
	// so the accumulated slice position is the member ordinal.
	keyPart := spec.IndexKeyPart{Ordinal: len(index.KeyParts) + 1}
	switch {
	case !member.columnName.Valid:
		// A SQL NULL column_name is an expression key part — the catalog
		// stores no column name for it. The catalog EXPRESSION text
		// supplies the member identity and column dependencies when the
		// server exposes it.
		classifyExpressionMember(&keyPart, member)
	case strings.EqualFold(member.columnName.String, "NULL"):
		// TiDB emits the literal text 'NULL' for an expression member
		// while MySQL emits a SQL NULL — but a real column can carry the
		// backtick-quoted reserved name too (`` `NULL` INT ``), so the
		// literal alone cannot classify the row. Decide on verifiable
		// catalog facts: expression text present → expression member;
		// the loaded column set vouches the named column → plain column;
		// neither provable → unmodeled rather than a guessed either-way.
		switch {
		case member.expression.Valid && strings.TrimSpace(member.expression.String) != "":
			classifyExpressionMember(&keyPart, member)
		case catalogColumnExists(columns, member.columnName.String):
			classifyColumnMember(&keyPart, index, member)
		default:
			keyPart.Kind = spec.IndexKeyPartUnmodeled
		}
	default:
		classifyColumnMember(&keyPart, index, member)
	}
	index.KeyParts = append(index.KeyParts, keyPart)
	if cardinality == nil {
		return
	}
	if index.Cardinality == nil || *cardinality > *index.Cardinality {
		index.Cardinality = ptrInt64(*cardinality)
	}
}

// classifyExpressionMember marks the member an expression key part and
// attaches the catalog-stored functional text when the server exposes it —
// the EXPRESSION column is authoritative for identity and dependencies.
// The catalog records sort direction on functional key parts too (MySQL
// 8.0.46 functional_index.result L186-193 proves descending functional
// indexes are real objects), so the member reads the same collation fact
// the column branch does: 'D' keeps descending, 'A' stays ascending, and
// an unproven or unrecognized direction keeps the expression identity but
// marks DirectionUnknown — never demoted to unmodeled, which would lose
// the member's identity and dependency facts.
func classifyExpressionMember(keyPart *spec.IndexKeyPart, member indexMemberRow) {
	switch {
	case strings.EqualFold(member.collation.String, "D"):
		keyPart.Kind = spec.IndexKeyPartExpression
		keyPart.Descending = true
	case member.collation.Valid && strings.EqualFold(member.collation.String, "A"):
		keyPart.Kind = spec.IndexKeyPartExpression
	default:
		// A NULL or unrecognized COLLATION withholds only the direction
		// answer — the member is still provably an expression part.
		keyPart.Kind = spec.IndexKeyPartExpression
		keyPart.DirectionUnknown = true
	}
	if member.expression.Valid && strings.TrimSpace(member.expression.String) != "" {
		keyPart.Expression = ptrExpressionFacts(tidbparser.ParseCatalogExpressionFacts(member.expression.String))
		keyPart.MultiValued = tidbparser.CatalogExpressionIsMultiValued(member.expression.String)
		if keyPart.MultiValued {
			keyPart.MultiValuedCastType, keyPart.MultiValuedCastLengthSet = tidbparser.CatalogMultiValuedCastFacts(member.expression.String)
		}
	}
}

// classifyColumnMember marks the member a plain column key part, carrying
// its authored prefix length and catalog sort direction. A named member
// whose collation the row cannot prove stays unmodeled.
func classifyColumnMember(keyPart *spec.IndexKeyPart, index *spec.Index, member indexMemberRow) {
	keyPart.Kind = spec.IndexKeyPartColumn
	keyPart.Column = member.columnName.String
	index.Columns = append(index.Columns, member.columnName.String)
	if member.subPart.Valid {
		length := int(member.subPart.Int64)
		keyPart.PrefixLength = &length
	}
	if !member.collation.Valid {
		// A named member with no collation (e.g. spatial rows) cannot
		// be classified as a plain ascending part.
		keyPart.Kind = spec.IndexKeyPartUnmodeled
	} else if strings.EqualFold(member.collation.String, "D") {
		keyPart.Descending = true
	} else if !strings.EqualFold(member.collation.String, "A") {
		keyPart.Kind = spec.IndexKeyPartUnmodeled
	}
}

// catalogColumnExists reports whether the loaded column set vouches for a
// member's column name — the fact a literal-'NULL' member row needs to
// stay a plain column instead of being read as an expression marker.
func catalogColumnExists(columns []spec.Column, name string) bool {
	for i := range columns {
		if strings.EqualFold(columns[i].Name, name) {
			return true
		}
	}
	return false
}

// faithfulCatalogTypes are the T06-A17 target bases whose COLUMN_TYPE
// parameter text — DECIMAL/FLOAT/DOUBLE second parameters and ENUM/SET member
// literals — is preserved verbatim. Every other type keeps the established
// base-keyword contract.
var faithfulCatalogTypes = map[string]bool{
	"decimal": true, "float": true, "double": true, "enum": true, "set": true,
}

// typeParameterSpan locates the parenthesized parameter list of a catalog
// COLUMN_TYPE, honoring single-quoted members with ” escapes: a comma or
// right paren inside a member never ends the span. Returns (-1, -1) without a
// parameter list; the end index is exclusive so columnType[start:end] is the
// whole "(...)" segment.
func typeParameterSpan(columnType string) (start, end int) {
	start = strings.IndexByte(columnType, '(')
	if start < 0 {
		return -1, -1
	}
	inString := false
	for i := start + 1; i < len(columnType); i++ {
		switch {
		case inString:
			if columnType[i] == '\'' {
				if i+1 < len(columnType) && columnType[i+1] == '\'' {
					i++
					continue
				}
				inString = false
			}
		case columnType[i] == '\'':
			inString = true
		case columnType[i] == ')':
			return start, i + 1
		}
	}
	return start, len(columnType)
}

// stripQuotedLiterals removes '...' member literals (including ” escapes) so
// attribute detection never reads inside member text: 'x unsigned' inside an
// ENUM member is a value, never the UNSIGNED attribute.
func stripQuotedLiterals(s string) string {
	var b strings.Builder
	inString := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inString {
			if c == '\'' {
				if i+1 < len(s) && s[i+1] == '\'' {
					i++
					continue
				}
				inString = false
			}
			continue
		}
		if c == '\'' {
			inString = true
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

// parseColumnType normalizes a catalog COLUMN_TYPE. Length keeps its
// established first-integer meaning; unsigned is read only outside quoted
// member literals; typeText preserves the verbatim parameter span for the
// five faithfulCatalogTypes bases and stays the bare base keyword otherwise.
func parseColumnType(columnType string) (typeText string, length int, unsigned bool) {
	trimmed := strings.TrimSpace(columnType)
	lower := strings.ToLower(trimmed)
	unsigned = strings.Contains(strings.ToLower(stripQuotedLiterals(trimmed)), " unsigned")
	start, end := typeParameterSpan(trimmed)
	var baseType string
	if start >= 0 {
		baseType = strings.TrimSpace(lower[:start])
		part := trimmed[start+1 : end-1]
		if comma := strings.Index(part, ","); comma >= 0 {
			part = part[:comma]
		}
		if parsed, err := strconv.Atoi(strings.TrimSpace(part)); err == nil {
			length = parsed
		}
	} else if fields := strings.Fields(lower); len(fields) > 0 {
		baseType = fields[0]
	}
	if !faithfulCatalogTypes[baseType] {
		return baseType, length, unsigned
	}
	var text strings.Builder
	text.WriteString(baseType)
	if start >= 0 {
		text.WriteString(trimmed[start:end])             // verbatim parameters, member case intact
		text.WriteString(strings.ToLower(trimmed[end:])) // attribute keywords after the span
	} else if rest := trimmed[len(baseType):]; rest != "" {
		// No parameter span (e.g. bare "float unsigned"): keep the declared
		// attribute text, keyword-normalized.
		text.WriteString(strings.ToLower(rest))
	}
	return text.String(), length, unsigned
}

func classifyIndex(dialect spec.Dialect, name string, nonUnique int, indexType string) spec.IndexKind {
	// MySQL reserves `primary` for the PK index object outright — a member
	// can never own the name (1280), so the catalog name promotes safely.
	// TiDB lets a secondary literally own `primary` (RENAME … TO `primary`
	// is legal on PK-less and PKIsHandle tables), so the name alone cannot
	// promote — resolveTiDBPrimaryName binds the PK identity under the
	// table's proven pk-presence fact instead.
	if dialect == spec.DialectMySQL && strings.EqualFold(name, "primary") {
		return spec.IndexKindPrimary
	}
	if strings.EqualFold(indexType, "fulltext") {
		return spec.IndexKindFulltext
	}
	if strings.EqualFold(indexType, "spatial") {
		return spec.IndexKindSpatial
	}
	if nonUnique == 0 {
		return spec.IndexKindUnique
	}
	return spec.IndexKindSecondary
}
