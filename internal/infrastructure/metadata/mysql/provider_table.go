package mysqlmeta

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
	tidbparser "github.com/Fanduzi/DeltaScope/internal/infrastructure/parser/tidb"
)

// LoadTableSnapshot reads one target table shape from information_schema.
func (p *Provider) LoadTableSnapshot(ctx context.Context, dialect spec.Dialect, schema string, table string) (*spec.TableSnapshot, error) {
	snapshot := &spec.TableSnapshot{
		Schema: schema,
		Exists: false,
	}

	tableRow := p.db.QueryRowContext(ctx, `
		select engine, table_collation, table_comment, auto_increment, row_format, table_rows, table_type
		from information_schema.tables
		where table_schema = ? and table_name = ?
	`, schema, table)

	var engine sql.NullString
	var collation sql.NullString
	var comment sql.NullString
	var autoIncrement sql.NullInt64
	var rowFormat sql.NullString
	var tableRows sql.NullInt64
	var relationType sql.NullString
	if err := tableRow.Scan(&engine, &collation, &comment, &autoIncrement, &rowFormat, &tableRows, &relationType); err != nil {
		if err == sql.ErrNoRows {
			return snapshot, nil
		}
		return nil, fmt.Errorf("query table snapshot: %w", err)
	}

	snapshot.Exists = true
	snapshot.Table = &spec.Table{Name: table, Comment: comment.String}
	switch strings.ToUpper(strings.TrimSpace(relationType.String)) {
	case "BASE TABLE":
		snapshot.RelationKind = "table"
	case "VIEW":
		snapshot.RelationKind = "view"
	}
	snapshot.Options = map[string]string{}
	if engine.Valid {
		snapshot.Options["engine"] = engine.String
	}
	if rowFormat.Valid {
		snapshot.Options["row_format"] = strings.ToUpper(rowFormat.String)
	}
	if autoIncrement.Valid {
		snapshot.Options["auto_increment"] = strconv.FormatInt(autoIncrement.Int64, 10)
	}
	if tableRows.Valid {
		snapshot.Options["table_rows"] = strconv.FormatInt(tableRows.Int64, 10)
	}
	if collation.Valid {
		snapshot.Options["collation"] = collation.String
		snapshot.Options["charset"] = charsetFromCollation(collation.String)
	}

	if err := p.loadColumns(ctx, snapshot); err != nil {
		if snapshot.RelationKind == "view" {
			return nil, safeViewReadError{cause: err}
		}
		return nil, fmt.Errorf("load table %s.%s columns: %w", snapshot.Schema, snapshot.Table.Name, err)
	}
	if snapshot.RelationKind == "view" {
		if err := p.loadView(ctx, snapshot); err != nil {
			return nil, safeViewReadError{cause: err}
		}
		return snapshot, nil
	}
	if err := p.loadIndexes(ctx, snapshot, dialect); err != nil {
		return nil, fmt.Errorf("load table %s.%s indexes: %w", snapshot.Schema, snapshot.Table.Name, err)
	}
	if err := p.loadForeignKeys(ctx, snapshot); err != nil {
		return nil, fmt.Errorf("load table %s.%s foreign keys: %w", snapshot.Schema, snapshot.Table.Name, err)
	}
	if dialect == spec.DialectTiDB {
		if err := p.loadTiDBReferencedBy(ctx, snapshot); err != nil {
			return nil, fmt.Errorf("load table %s.%s inbound foreign keys: %w", snapshot.Schema, snapshot.Table.Name, err)
		}
	}
	if err := p.loadCheckConstraints(ctx, snapshot); err != nil {
		return nil, fmt.Errorf("load table %s.%s check constraints: %w", snapshot.Schema, snapshot.Table.Name, err)
	}
	// Partition facts are loaded on both products — the TiDB GLOBAL index
	// gate and the partition-action applicability checks both consume them.
	if err := p.loadPartitionFacts(ctx, snapshot, dialect); err != nil {
		return nil, fmt.Errorf("load table %s.%s partition state: %w", snapshot.Schema, snapshot.Table.Name, err)
	}
	if dialect == spec.DialectTiDB {
		// PrimaryKeyIsHandle is TiDB-only — skip those probes on MySQL.
		if err := p.resolveTiDBPrimaryName(ctx, snapshot); err != nil {
			return nil, fmt.Errorf("load table %s.%s primary-key identity: %w", snapshot.Schema, snapshot.Table.Name, err)
		}
		if err := p.loadTiDBPrimaryKeyHandle(ctx, snapshot); err != nil {
			return nil, fmt.Errorf("load table %s.%s primary-key handle: %w", snapshot.Schema, snapshot.Table.Name, err)
		}
		if err := p.loadTiDBTTL(ctx, snapshot); err != nil {
			return nil, fmt.Errorf("load table %s.%s ttl: %w", snapshot.Schema, snapshot.Table.Name, err)
		}
		if err := p.loadTiDBPlacement(ctx, snapshot); err != nil {
			return nil, fmt.Errorf("load table %s.%s placement policy: %w", snapshot.Schema, snapshot.Table.Name, err)
		}
		if err := p.loadTiDBShardingInfo(ctx, snapshot); err != nil {
			return nil, fmt.Errorf("load table %s.%s sharding info: %w", snapshot.Schema, snapshot.Table.Name, err)
		}
	}

	return snapshot, nil
}

type safeViewReadError struct{ cause error }

func (safeViewReadError) Error() string   { return "view metadata read failed" }
func (e safeViewReadError) Unwrap() error { return e.cause }

func (p *Provider) loadView(ctx context.Context, snapshot *spec.TableSnapshot) error {
	var definition, security, check, updatable, definer sql.NullString
	rows, err := p.db.QueryContext(ctx, `
		select view_definition, security_type, check_option, is_updatable, definer
		from information_schema.views
		where table_schema = ? and table_name = ?
	`, snapshot.Schema, snapshot.Table.Name)
	if err != nil {
		return err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return err
		}
		snapshot.View = &spec.ViewSnapshot{}
		return nil
	}
	if err := rows.Scan(&definition, &security, &check, &updatable, &definer); err != nil {
		return err
	}
	if rows.Next() {
		return fmt.Errorf("multiple view metadata rows")
	}
	if err := rows.Err(); err != nil {
		return err
	}
	view := &spec.ViewSnapshot{
		Security:    strings.ToLower(strings.TrimSpace(security.String)),
		CheckOption: strings.ToLower(strings.TrimSpace(check.String)),
	}
	if definer.Valid {
		view.DefinerKind = "named"
		view.DefinerPrincipal = definer.String
	}
	if updatable.Valid {
		switch strings.ToUpper(strings.TrimSpace(updatable.String)) {
		case "YES":
			v := true
			view.Updatable = &v
		case "NO":
			v := false
			view.Updatable = &v
		}
	}
	if definition.Valid && strings.TrimSpace(definition.String) != "" {
		parsed, parseErr := tidbparser.ParseViewDefinition(ctx, definition.String)
		if err := ctx.Err(); err != nil {
			return err
		}
		if parseErr != nil {
			view.Definition = &spec.ViewDefinition{SQL: definition.String}
		} else {
			view.Definition = parsed
		}
	}
	snapshot.View = view
	return nil
}

// loadPartitionFacts records the observed partition catalog: whether the
// table is partitioned, the PARTITION_METHOD normalized lowercase
// (`range`, `hash`, `linear key`, `range columns`, ...), and the member
// names in ordinal order. A query the catalog cannot answer keeps every
// fact unknown (nil) — a bounded gap, not a guessed "not partitioned".
// A partitioned table's catalog answer always carries a method, so a
// nil PartitionType under partitioned=true is itself an unobserved fact.
func (p *Provider) loadPartitionFacts(ctx context.Context, snapshot *spec.TableSnapshot, dialect spec.Dialect) error {
	// TIDB_PLACEMENT_POLICY_NAME is TiDB-only: the capability probe keeps
	// loading honest — member bindings stay unvouched where the column
	// cannot answer rather than a failed query or a guessed set (T20/#99).
	placementSelect := ""
	if dialect == spec.DialectTiDB {
		hasPlacement, err := p.informationSchemaHasColumn(ctx, "PARTITIONS", "TIDB_PLACEMENT_POLICY_NAME")
		if err != nil {
			return fmt.Errorf("probe partitions placement column: %w", err)
		}
		if hasPlacement {
			placementSelect = ", tidb_placement_policy_name"
		}
	}
	rows, err := p.db.QueryContext(ctx, `
		select partition_method, partition_name, subpartition_name, partition_description`+placementSelect+`
		from information_schema.partitions
		where table_schema = ? and table_name = ?
			and partition_name is not null
		order by partition_ordinal_position
	`, snapshot.Schema, snapshot.Table.Name)
	if err != nil {
		if err == sql.ErrNoRows {
			// An unanswerable catalog probe keeps every partition fact
			// unknown — a bounded gap, never a guessed "not partitioned".
			return nil
		}
		return fmt.Errorf("query partitions: %w", err)
	}
	defer rows.Close()

	names := make([]string, 0)
	descriptions := make([]string, 0)
	seen := make(map[string]bool)
	var method string
	subpartitioned := false
	placements := map[string]string{}
	for rows.Next() {
		var rawMethod, name, subName, description, placement sql.NullString
		dest := []any{&rawMethod, &name, &subName, &description}
		if placementSelect != "" {
			dest = append(dest, &placement)
		}
		if err := rows.Scan(dest...); err != nil {
			return fmt.Errorf("scan partition for table %s.%s: %w", snapshot.Schema, snapshot.Table.Name, err)
		}
		if placementSelect != "" && name.Valid && !subName.Valid &&
			placement.Valid && strings.TrimSpace(placement.String) != "" {
			// Top-level member rows carry the member's own binding; a
			// subpartition row's parent is not its binding identity.
			placements[strings.ToLower(name.String)] = strings.ToLower(strings.TrimSpace(placement.String))
		}
		if method == "" && rawMethod.Valid {
			method = strings.ToLower(rawMethod.String)
		}
		if subName.Valid {
			// Leaf members live in SUBPARTITION_NAME — the top-level
			// projection is not the member space, so the directory is
			// incomplete: MySQL exchanges a leaf name natively.
			subpartitioned = true
		}
		if name.Valid && !seen[name.String] {
			seen[name.String] = true
			names = append(names, name.String)
			// PARTITION_DESCRIPTION is NULL on HASH/KEY members and on
			// unanswerable cells; the recorded text keeps alignment with
			// the name list ("" marks the member whose bound text the
			// catalog never stored).
			text := ""
			if description.Valid {
				text = description.String
			}
			descriptions = append(descriptions, text)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate partitions for table %s.%s: %w", snapshot.Schema, snapshot.Table.Name, err)
	}

	partitioned := len(names) > 0
	snapshot.Partitioned = &partitioned
	snapshot.Subpartitioned = subpartitioned
	if partitioned {
		if method != "" {
			snapshot.PartitionType = &method
		}
		if !subpartitioned {
			snapshot.PartitionNames = names
			snapshot.PartitionDescriptions = descriptions
			snapshot.PartitionDefs = spec.CatalogPartitionDefs(names, descriptions, method)
		}
		// A subpartitioned catalog is an incomplete projection: the
		// member directory stays unobserved (nil) so no rule can claim
		// a name was proven absent.
	} else {
		// No partition rows is an observed-empty member set on a
		// known-plain table — never confused with an unobserved set.
		snapshot.PartitionNames = []string{}
	}
	if placementSelect != "" && !subpartitioned {
		// The member binding directory was read: bound members carry their
		// policy name, every other member is proven unbound. An unreadable
		// column never reaches here, so nil stays the unvouched answer
		// (T20/#99).
		snapshot.PartitionPlacements = placements
	}
	return nil
}

// resolveTiDBPrimaryName binds the PK identity to an index-object fold
// under the table's proven constraint presence
// (information_schema.table_constraints — a `PRIMARY KEY` row proves the
// constraint exists; verified on the TiDB v8.5.0 anchor that tidb_pk_type
// cannot answer this — it reports NONCLUSTERED both for PK-less tables and
// for real nonclustered primaries). Presence and attribution are judged
// separately: a proven constraint with zero `primary`-fold rows means the
// PK object was renamed (RENAME INDEX `PRIMARY` TO pk2 is legal on v8.5.0
// and moves the object's stored catalog name while the constraint stays
// PRIMARY), never that no PK exists — the constraint row and the name
// space answer different questions.
//
// Attribution resolves by unique-fold candidacy — a PK object always
// emits a NON_UNIQUE=0 STATISTICS fold (handle tables synthesize one),
// while ordinary members may be unique too, so every unique fold is a
// candidate:
//   - zero candidates means the constraint declares members the index
//     catalog does not carry — presence stays vouched, nothing is
//     attributable;
//   - exactly one candidate can only be the PK object — promote it;
//   - several candidates consult TIDB_INDEXES clustered first: only the
//     PK object's row can read YES, so exactly one clustered candidate
//     identifies it, and more than one contradicts the catalog's own
//     rule — withhold;
//   - with no clustered candidate, the constraint's ordered member
//     sequence (key_column_usage.ordinal_position) separates the object:
//     exactly one ordered match promotes — never the first read in
//     STATISTICS order, and never a same-set-different-order member;
//   - anything else withholds: the constraint still proves presence (a
//     name-unknown placeholder), the surviving candidates demote to kind
//     unknown so unique-overlap consumers never read a maybe-PK fold as
//     an ordinary UNIQUE member, and the handle/clustered answers stay
//     unproven unless every candidate already proved NONCLUSTERED.
//
// A proven-absent constraint (count 0) keeps every fold a secondary; a
// failed constraint or disambiguation probe is a provider failure and
// propagates — issue #79 requires actual query/connection errors to stay
// errors rather than degrade into withheld facts.
func (p *Provider) resolveTiDBPrimaryName(ctx context.Context, snapshot *spec.TableSnapshot) error {
	uniquePositions := make([]int, 0, 2)
	for i := range snapshot.Indexes {
		if snapshot.Indexes[i].Kind == spec.IndexKindUnique {
			uniquePositions = append(uniquePositions, i)
		}
	}
	var pkCount int
	err := p.db.QueryRowContext(ctx, `
		select count(*)
		from information_schema.table_constraints
		where table_schema = ? and table_name = ? and constraint_type = 'PRIMARY KEY'
	`, snapshot.Schema, snapshot.Table.Name).Scan(&pkCount)
	if err != nil {
		// count(*) can never be empty — a failed read is a provider
		// failure (issue #79: actual failures stay errors), not an
		// answerable absence. Context cancellation propagates the same.
		return fmt.Errorf("query table_constraints: %w", err)
	}
	if pkCount == 0 {
		// Proven PK-less: every fold is a secondary — members, not the
		// constraint object.
		return nil
	}
	if pkCount > 1 {
		// A constraint count beyond one is a catalog inconsistency the
		// binding cannot resolve — withhold all three primary facts and
		// demote every maybe-PK fold: no candidate may stay a proven
		// UNIQUE member while the constraint truth itself is unproven.
		for _, pos := range uniquePositions {
			snapshot.Indexes[pos].Kind = spec.IndexKindUnknown
		}
		snapshot.PrimaryKeyUnknown = true
		snapshot.PrimaryKeyHandleUnknown = true
		snapshot.PrimaryKeyClusteredUnknown = true
		return nil
	}
	// pkCount == 1 — the constraint proves presence; attribute the object.
	// Every unique fold is a candidate: a PK object always emits a
	// NON_UNIQUE=0 fold, a secondary may be unique too, and a member may
	// even own `primary` uniquely (a unique member `primary` beside a
	// renamed pk2 object is legal — the name alone cannot pick).
	switch len(uniquePositions) {
	case 0:
		// A proven PK with no NON_UNIQUE=0 fold is a catalog
		// inconsistency — presence stays vouched but nothing can be
		// attributed, and the stored shape answers nothing.
		p.withholdTiDBPrimaryAttribution(snapshot, nil, false)
		return nil
	case 1:
		// Exactly one unique fold can only be the PK object — the
		// constraint requires a unique fold and none other exists.
		p.promoteTiDBPrimary(snapshot, uniquePositions[0])
		return nil
	}
	// Multiple unique candidates — the clustered fact first: only the PK
	// object's TIDB_INDEXES row can read YES.
	clustered, err := p.loadTiDBClusteredRows(ctx, snapshot)
	if err != nil {
		return fmt.Errorf("query tidb_indexes clustered: %w", err)
	}
	clusteredCount := 0
	clusteredPos := -1
	coverageComplete := true
	for _, pos := range uniquePositions {
		switch clustered[strings.ToLower(snapshot.Indexes[pos].Name)] {
		case tidbClusteredYes:
			clusteredCount++
			clusteredPos = pos
		case tidbClusteredNo:
		default:
			// A missing row or an unrecognized value is unproven
			// coverage — never a proven NO.
			coverageComplete = false
		}
	}
	if clusteredCount == 1 {
		p.promoteTiDBPrimary(snapshot, clusteredPos)
		snapshot.PrimaryKeyClustered = true
		return nil
	}
	if clusteredCount > 1 {
		// Two clustered candidates contradicts the catalog's own rule —
		// withhold the object identity.
		p.withholdTiDBPrimaryAttribution(snapshot, uniquePositions, false)
		return nil
	}
	// No clustered candidate — the PK object is nonclustered only while
	// every candidate's row is a recognized NO; an unproven row keeps the
	// storage facts unknown instead of publishing NONCLUSTERED. The
	// constraint's declared ordered member sequence still separates the
	// object from unique members carrying the same column set.
	pkColumns, err := p.loadTiDBPrimaryKeyColumns(ctx, snapshot)
	if err != nil {
		return fmt.Errorf("query key_column_usage primary: %w", err)
	}
	matched := -1
	matches := 0
	for _, pos := range uniquePositions {
		if columnsSequenceEqualFold(snapshot.Indexes[pos].Columns, pkColumns) {
			matched = pos
			matches++
		}
	}
	if len(pkColumns) > 0 && matches == 1 {
		p.promoteTiDBPrimary(snapshot, matched)
		return nil
	}
	p.withholdTiDBPrimaryAttribution(snapshot, uniquePositions, coverageComplete)
	return nil
}

// columnsSequenceEqualFold compares two column-name lists as ordered
// sequences — the KCU ordinal_position list against a candidate fold's
// seq_in_index order. A UNIQUE (b,a) member is never the PRIMARY KEY
// (a,b) object: the same column set in a different order is a different
// index.
func columnsSequenceEqualFold(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !strings.EqualFold(a[i], b[i]) {
			return false
		}
	}
	return true
}

// loadTiDBPrimaryKeyColumns returns the PRIMARY KEY constraint's declared
// column names — the fact that separates the PK object fold from ordinary
// UNIQUE members when every candidate proves nonclustered.
func (p *Provider) loadTiDBPrimaryKeyColumns(ctx context.Context, snapshot *spec.TableSnapshot) ([]string, error) {
	rows, err := p.db.QueryContext(ctx, `
		select column_name
		from information_schema.key_column_usage
		where table_schema = ? and table_name = ? and constraint_name = 'PRIMARY'
		order by ordinal_position
	`, snapshot.Schema, snapshot.Table.Name)
	if err != nil {
		if err == sql.ErrNoRows {
			// ErrNoRows from Query is the row-absent answer — no declared
			// member list — not a provider failure.
			return nil, nil
		}
		return nil, err
	}
	defer rows.Close()
	var columns []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		columns = append(columns, name)
	}
	return columns, rows.Err()
}

// promoteTiDBPrimary moves the candidate fold to snapshot.PrimaryKey —
// the constraint object's real index-member identity. The remaining folds
// keep their member slots.
func (p *Provider) promoteTiDBPrimary(snapshot *spec.TableSnapshot, pos int) {
	index := snapshot.Indexes[pos]
	index.Kind = spec.IndexKindPrimary
	snapshot.PrimaryKey = &index
	snapshot.Indexes = append(snapshot.Indexes[:pos], snapshot.Indexes[pos+1:]...)
}

// withholdTiDBPrimaryAttribution keeps the proven PK presence (a
// name-unknown placeholder) while unvouching the object identity: each
// surviving candidate demotes to kind unknown so member-comparison rules
// never consume a maybe-PK fold as a proven UNIQUE, and the
// handle/clustered answers stay unknown unless every candidate already
// proved nonclustered storage.
func (p *Provider) withholdTiDBPrimaryAttribution(snapshot *spec.TableSnapshot, candidates []int, provenNonClustered bool) {
	snapshot.PrimaryKey = &spec.Index{Kind: spec.IndexKindPrimary, NameUnknown: true}
	for _, pos := range candidates {
		snapshot.Indexes[pos].Kind = spec.IndexKindUnknown
	}
	if !provenNonClustered {
		snapshot.PrimaryKeyHandleUnknown = true
		snapshot.PrimaryKeyClusteredUnknown = true
	}
}

// tidbClusteredValue is the tri-state answer one TIDB_INDEXES.CLUSTERED
// row can give — a clean read that is missing the row or carries a
// NULL/unrecognized value is unproven coverage, never a proven NO.
type tidbClusteredValue int

const (
	tidbClusteredUnproven tidbClusteredValue = iota
	tidbClusteredNo
	tidbClusteredYes
)

// loadTiDBClusteredRows reads every index row's clustered flag from
// information_schema.TIDB_INDEXES — the catalog's own clustered-storage
// fact, keyed by stored index name (lowercased). Only the PK object's row
// can read YES, which is exactly what separates a common-handle object
// from ordinary UNIQUE members. Candidates absent from the map (or
// carrying a NULL/unrecognized value) answer unproven, not NO.
func (p *Provider) loadTiDBClusteredRows(ctx context.Context, snapshot *spec.TableSnapshot) (map[string]tidbClusteredValue, error) {
	rows, err := p.db.QueryContext(ctx, `
		select key_name, clustered
		from information_schema.tidb_indexes
		where table_schema = ? and table_name = ?
	`, snapshot.Schema, snapshot.Table.Name)
	if err != nil {
		if err == sql.ErrNoRows {
			// A driver reporting ErrNoRows from Query means an empty
			// result — the row-absent answer, not a failure.
			return map[string]tidbClusteredValue{}, nil
		}
		return nil, err
	}
	defer rows.Close()
	clustered := make(map[string]tidbClusteredValue)
	for rows.Next() {
		var name string
		var value sql.NullString
		if err := rows.Scan(&name, &value); err != nil {
			return nil, err
		}
		// Keys fold to lowercase for the case-insensitive name match —
		// identifier folds compare EqualFold everywhere else. Two
		// case-variant rows (a member `primary` beside a synthesized
		// `PRIMARY`) collapse to one key, so the fold merges YES over
		// unproven over NO, independent of read order: a YES overwrite can
		// only push attribution toward the clustered candidate or the
		// withhold arm, and an unproven row may never be covered by a
		// same-key NO — the fold's answer stays unproven until every row
		// under the key is a recognized NO.
		key := strings.ToLower(name)
		state := tidbClusteredUnproven
		if value.Valid {
			switch {
			case strings.EqualFold(value.String, "yes"):
				state = tidbClusteredYes
			case strings.EqualFold(value.String, "no"):
				state = tidbClusteredNo
			}
		}
		if prev, seen := clustered[key]; !seen || state == tidbClusteredYes ||
			(prev == tidbClusteredNo && state == tidbClusteredUnproven) {
			clustered[key] = state
		}
	}
	return clustered, rows.Err()
}

// loadTiDBPrimaryKeyHandle resolves the two independent TiDB primary facts
// from information_schema.TIDB_INDEXES.CLUSTERED: clustered storage (the
// DROP PRIMARY KEY 8200 refusal class — PKIsHandle and common-handle member
// shapes alike) and whether the PK is stored as PKIsHandle — the row-id
// promotion for a single-integer clustered PK that leaves no operable
// PRIMARY index object. STATISTICS synthesizes a PRIMARY member row even
// for handle tables, so neither fact can be told by index presence alone.
// A missing catalog row keeps both unknown — MySQL and PK-less TiDB tables
// never reach this probe.
func (p *Provider) loadTiDBPrimaryKeyHandle(ctx context.Context, snapshot *spec.TableSnapshot) error {
	if snapshot.PrimaryKey == nil || snapshot.PrimaryKeyUnknown {
		// No PK or an unresolved PK identity — the `primary` catalog rows
		// may not be the constraint object's, so neither fact can be
		// answered from them.
		return nil
	}
	if snapshot.PrimaryKey.NameUnknown || strings.TrimSpace(snapshot.PrimaryKey.Name) == "" {
		// A present-but-unattributed PK (the constraint proved presence
		// while no fold could be picked) has no proven stored name to
		// probe — the attribution pass already set the handle/clustered
		// answers it could prove, so nothing more can settle here.
		return nil
	}
	// Probe by the PK object's actual stored name — a renamed object no
	// longer answers `primary`, and a case-insensitive match may return a
	// member `primary` row alongside the synthesized PRIMARY row, so the
	// clustered fact takes the YES row whenever one exists (only the PK
	// object's row can be clustered).
	rows, err := p.db.QueryContext(ctx, `
		select clustered
		from information_schema.tidb_indexes
		where table_schema = ? and table_name = ? and key_name = ?
	`, snapshot.Schema, snapshot.Table.Name, snapshot.PrimaryKey.Name)
	if err != nil {
		if err != sql.ErrNoRows {
			// A failed catalog read is a provider failure (issue #79) —
			// propagate rather than fabricating a withheld answer.
			// Context cancellation propagates identically.
			return fmt.Errorf("query tidb_indexes clustered: %w", err)
		}
		// ErrNoRows from Query is the row-absent answer — the stored
		// shape stays unproven both ways.
		snapshot.PrimaryKeyHandleUnknown = true
		snapshot.PrimaryKeyClusteredUnknown = true
		return nil
	}
	defer rows.Close()
	rowCount := 0
	clusteredYes := false
	unrecognized := false
	for rows.Next() {
		var value sql.NullString
		if err := rows.Scan(&value); err != nil {
			return fmt.Errorf("scan tidb_indexes clustered: %w", err)
		}
		rowCount++
		if !value.Valid {
			unrecognized = true
			continue
		}
		switch {
		case strings.EqualFold(value.String, "yes"):
			clusteredYes = true
		case strings.EqualFold(value.String, "no"):
		default:
			unrecognized = true
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate tidb_indexes clustered: %w", err)
	}
	if rowCount == 0 {
		// STATISTICS vouched the object but TIDB_INDEXES lacks the row —
		// the stored shape is unproven either way, so the handle and
		// clustered answers both stay unknown instead of defaulting to a
		// real object.
		snapshot.PrimaryKeyHandleUnknown = true
		snapshot.PrimaryKeyClusteredUnknown = true
		return nil
	}
	if unrecognized && !clusteredYes {
		// A NULL or unrecognized CLUSTERED value is equally unproven.
		snapshot.PrimaryKeyHandleUnknown = true
		snapshot.PrimaryKeyClusteredUnknown = true
		return nil
	}
	if !clusteredYes {
		// CLUSTERED=no is a real nonclustered PRIMARY index object — a
		// determined answer on both facts.
		return nil
	}
	// CLUSTERED=yes is the catalog's own clustered-storage fact — it covers
	// PKIsHandle and common-handle shapes alike, which is exactly the class
	// DROP PRIMARY KEY refuses natively (8200).
	snapshot.PrimaryKeyClustered = true
	if len(snapshot.PrimaryKey.Columns) != 1 {
		// A clustered non-single-int PK is a common-handle real object.
		return nil
	}
	if snapshot.PrimaryKey.Columns[0] == "" {
		// The member list cannot prove the PK column — the handle answer
		// stays unknown (an expression/unmodeled PK member is already
		// excluded by the single-column guard above only when a name is
		// provable).
		snapshot.PrimaryKeyHandleUnknown = true
		return nil
	}
	if snapshot.Columns == nil {
		// A withheld column set cannot prove the member is integer.
		snapshot.PrimaryKeyHandleUnknown = true
		return nil
	}
	if integer := tidbHandleColumnInteger(snapshot, snapshot.PrimaryKey.Columns[0]); integer != nil {
		snapshot.PrimaryKeyIsHandle = *integer
	} else {
		// The PK member is not provable in the vouched column set — the
		// handle answer stays unknown.
		snapshot.PrimaryKeyHandleUnknown = true
	}
	return nil
}

// tidbHandleColumnInteger reports whether the PK column is an integer kind —
// the shape TiDB promotes to PKIsHandle under clustered storage. nil when
// the column is not provable in the loaded set.
func tidbHandleColumnInteger(snapshot *spec.TableSnapshot, column string) *bool {
	for i := range snapshot.Columns {
		if strings.EqualFold(snapshot.Columns[i].Name, column) {
			integer := false
			switch catalogBaseType(snapshot.Columns[i].Type) {
			case "tinyint", "smallint", "mediumint", "int", "integer", "bigint":
				integer = true
			}
			return &integer
		}
	}
	return nil
}
