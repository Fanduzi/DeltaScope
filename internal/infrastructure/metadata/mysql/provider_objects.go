package mysqlmeta

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

// ResolveObject implements the ObjectResolver seam for non-table catalog
// objects. T17 resolves schema identities through
// information_schema.SCHEMATA: existence, default charset/collation, the
// DEFAULT_ENCRYPTION column (MySQL 8.0.16+, capability-probed), and TiDB's
// TIDB_PLACEMENT_POLICY_NAME binding. T21 resolves TiDB sequence identities
// through information_schema.SEQUENCES definition columns. Every other
// object type reports unavailable — the resolver never fabricates coverage
// it does not query.
func (p *Provider) ResolveObject(ctx context.Context, dialect spec.Dialect, request spec.ObjectLookupRequest) (*spec.ObjectSnapshot, error) {
	snapshot := &spec.ObjectSnapshot{
		Schema: request.Schema,
		Type:   request.Type,
		Name:   request.Name,
		Status: spec.MetadataStatusUnavailable,
	}
	if strings.TrimSpace(request.Name) == "" {
		return snapshot, nil
	}
	switch request.Type {
	case "schema":
		return p.loadSchemaObject(ctx, dialect, request.Name, snapshot)
	case "sequence":
		if dialect != spec.DialectTiDB {
			// MySQL has no sequence catalog — never emit a TiDB-only query.
			return snapshot, nil
		}
		return p.loadSequenceObject(ctx, request, snapshot)
	case "resource_group":
		if dialect != spec.DialectTiDB {
			// MySQL's CPU resource-group family is a different surface —
			// never emit the TiDB RU catalog query under another dialect.
			return snapshot, nil
		}
		return p.loadResourceGroupObject(ctx, request, snapshot)
	case "mysql_resource_group":
		if dialect != spec.DialectMySQL {
			// The MySQL CPU catalog shape is its own surface — never emit
			// it under another dialect (T24/#103).
			return snapshot, nil
		}
		return p.loadMySQLResourceGroupObject(ctx, request, snapshot)
	case "mysql_tablespace":
		if dialect != spec.DialectMySQL {
			// The InnoDB tablespace catalog is a MySQL surface — never
			// emit it under another dialect (T25/#104).
			return snapshot, nil
		}
		return p.loadMySQLTablespaceObject(ctx, request, snapshot)
	case "mysql_routine":
		if dialect == spec.DialectMySQL {
			return p.loadMySQLRoutineTarget(ctx, request, snapshot)
		}
		return snapshot, nil
	case "mysql_stored_object":
		if dialect == spec.DialectMySQL {
			return p.loadMySQLStoredObject(ctx, request, snapshot)
		}
		return snapshot, nil
	case "mysql_server":
		if dialect != spec.DialectMySQL {
			// The mysql.servers catalog is a MySQL surface — never emit
			// it under another dialect (T26/#105).
			return snapshot, nil
		}
		return p.loadMySQLServerObject(ctx, request, snapshot)
	case "mysql_spatial_reference_system":
		if dialect != spec.DialectMySQL {
			// The SRS catalog pair is a MySQL surface — never emit it
			// under another dialect (T26/#105).
			return snapshot, nil
		}
		return p.loadMySQLSRSObject(ctx, request, snapshot)
	}
	return snapshot, nil
}

// loadSequenceObject resolves one TiDB sequence identity through
// information_schema.SEQUENCES — definition parameters only (T21-R1 B3).
// Runtime issuance is never queried: no NEXTVAL/SETVAL, no current/next
// position, no cache consumption. A zero-row answer stays unknown rather
// than fabricating absence — the catalog filters by privilege, so an
// invisible sequence is not a proven-missing one. NULL members map to
// unproven fields (nil), never to guessed defaults. Query, scan, and
// driver errors propagate wrapped with identity context and are never
// cached as absence.
func (p *Provider) loadSequenceObject(ctx context.Context, request spec.ObjectLookupRequest, snapshot *spec.ObjectSnapshot) (*spec.ObjectSnapshot, error) {
	row := p.db.QueryRowContext(ctx, `
		select sequence_schema, sequence_name, `+"`increment`"+`, `+"`start`"+`,
			min_value, max_value, `+"`cache`"+`, cache_value, `+"`cycle`"+`
		from information_schema.sequences
		where sequence_schema = ? and sequence_name = ?
	`, request.Schema, request.Name)
	var seqSchema, seqName, cache, cycle sql.NullString
	var increment, start, minValue, maxValue, cacheValue sql.NullInt64
	if err := row.Scan(&seqSchema, &seqName, &increment, &start, &minValue, &maxValue, &cache, &cacheValue, &cycle); err != nil {
		if err == sql.ErrNoRows {
			return snapshot, nil
		}
		return nil, fmt.Errorf("query sequence snapshot %s.%s: %w", request.Schema, request.Name, err)
	}
	snapshot.Status = spec.MetadataStatusConfirmed
	snapshot.Exists = true
	snapshot.Schema = seqSchema.String
	snapshot.Name = seqName.String
	snapshot.Sequence = &spec.SequenceDefinition{
		Increment:  nullInt64Ptr(increment),
		Start:      nullInt64Ptr(start),
		MinValue:   nullInt64Ptr(minValue),
		MaxValue:   nullInt64Ptr(maxValue),
		CacheValue: nullInt64Ptr(cacheValue),
		Cache:      catalogYesNo(cache),
		Cycle:      catalogYesNo(cycle),
	}
	// The bounded SEQUENCES read carries no inbound-reference set — the
	// edge list stays unvouched (never a proven-empty claim).
	snapshot.SequenceReferencesUnknown = true
	return snapshot, nil
}

// loadResourceGroupObject resolves one TiDB resource-group identity
// through information_schema.RESOURCE_GROUPS — the bounded
// name/RU_PER_SEC/PRIORITY/BURSTABLE/QUERY_LIMIT read shape (T22/#101).
// Fixed TiDB v8.5.0 emits every group via infosync.ListResourceGroups
// with no row-level privilege filtering (setDataFromResourceGroups), so
// a complete successful read that returns zero rows proves the named
// group absent — scoped to this object/version, never a generic
// ErrNoRows→absent rule for other catalogs. A row proves existence;
// NULL members map to unproven fields (nil), never to guessed defaults;
// RU_PER_SEC keeps the varchar 'UNLIMITED' token distinct from a
// numeric rate. BACKGROUND is outside the T22 surface and is never
// queried. Query, scan, and driver errors propagate wrapped with
// identity context — an access denial or transport failure is an error,
// never absence — and failures are never cached as absence.
func (p *Provider) loadResourceGroupObject(ctx context.Context, request spec.ObjectLookupRequest, snapshot *spec.ObjectSnapshot) (*spec.ObjectSnapshot, error) {
	row := p.db.QueryRowContext(ctx, `
		select name, ru_per_sec, priority, burstable, query_limit
		from information_schema.resource_groups
		where name = ?
	`, request.Name)
	var name, ruPerSec, priority, burstable, queryLimit sql.NullString
	if err := row.Scan(&name, &ruPerSec, &priority, &burstable, &queryLimit); err != nil {
		if err == sql.ErrNoRows {
			snapshot.Status = spec.MetadataStatusNotFound
			return snapshot, nil
		}
		return nil, fmt.Errorf("query resource group snapshot %s: %w", request.Name, err)
	}
	snapshot.Status = spec.MetadataStatusConfirmed
	snapshot.Exists = true
	snapshot.Name = name.String
	definition := &spec.ResourceGroupDefinition{}
	// TiDB 8.5 emits a complete RU-mode row with non-NULL ru_per_sec /
	// priority / burstable; a non-RU-mode row form carries all-NULL
	// members. Only the complete shape lets a NULL query_limit mean
	// "confirmed unset" — anything else is merely unobserved.
	rowComplete := ruPerSec.Valid && priority.Valid && burstable.Valid
	if priority.Valid {
		definition.Priority = strings.ToUpper(strings.TrimSpace(priority.String))
	}
	if burstable.Valid {
		// The catalog stores the burst flag as YES/NO only (BurstLimit<0
		// → YES). Any other token — including the later-version MODERATED
		// /UNLIMITED vocabulary that never appears on 8.5 — stays
		// unproven, never a silently mapped truth.
		switch strings.ToUpper(strings.TrimSpace(burstable.String)) {
		case "YES":
			enabled := true
			definition.Burstable = &enabled
		case "NO":
			disabled := false
			definition.Burstable = &disabled
		}
	}
	if ruPerSec.Valid {
		switch value := strings.TrimSpace(ruPerSec.String); {
		case strings.EqualFold(value, "unlimited"):
			definition.RUUnlimited = true
		default:
			if parsed, parseErr := strconv.ParseUint(value, 10, 64); parseErr == nil {
				definition.RUPerSec = &parsed
			}
			// An unrecognized token leaves both members nil — unproven,
			// never a conflated zero.
		}
	}
	switch {
	case queryLimit.Valid:
		// Configured runaway rule — the member detail is unmodeled; the
		// bounded raw text stays evidence.
		definition.QueryLimitState = spec.ResourceGroupQueryLimitConfigured
		definition.QueryLimit = nullStringPtr(queryLimit)
	case rowComplete:
		// A complete RU-mode row with SQL NULL proves no runaway rule —
		// setDataFromResourceGroups emits NULL only for the unset form.
		definition.QueryLimitState = spec.ResourceGroupQueryLimitConfirmedAbsent
	default:
		// Incomplete or non-RU-mode row — nothing about the column was
		// proven.
		definition.QueryLimitState = spec.ResourceGroupQueryLimitUnread
	}
	snapshot.ResourceGroup = definition
	return snapshot, nil
}

// loadMySQLResourceGroupObject resolves one MySQL resource-group
// identity through information_schema.RESOURCE_GROUPS — the bounded
// RESOURCE_GROUP_NAME/TYPE/ENABLED/VCPU_IDS/THREAD_PRIORITY read shape
// (T24/#103). A row proves existence; NULL members map to unproven
// fields (nil), never to guessed defaults; unrecognized TYPE tokens
// stay unproven rather than silently mapping. A zero-row answer stays
// unknown rather than fabricating absence — no documented guarantee
// that the catalog emits every group unfiltered for MySQL, unlike the
// scoped TiDB fact the T22 contract owns. Query, scan, and driver
// errors propagate wrapped with identity context — never absence — and
// failures are never cached as absence.
func (p *Provider) loadMySQLResourceGroupObject(ctx context.Context, request spec.ObjectLookupRequest, snapshot *spec.ObjectSnapshot) (*spec.ObjectSnapshot, error) {
	// The same 8.0.3-introduction version gate binds as the fact-bundle
	// channels: a proven pre-8.0.3 server makes the catalog inapplicable
	// so the dedicated query is never issued; on a proven 8.0.3+ server
	// the table must exist and every error propagates — only an
	// unproven version keeps the narrow missing-object degrade.
	rgSupported, rgProven, err := mysqlResourceGroupVersionSupport(ctx, p.db)
	if err != nil {
		return nil, err
	}
	if rgProven && !rgSupported {
		return snapshot, nil
	}
	row := p.db.QueryRowContext(ctx, `
		select resource_group_name, resource_group_type,
			resource_group_enabled, vcpu_ids, thread_priority
		from information_schema.resource_groups
		where resource_group_name = ?
	`, request.Name)
	var name, groupType, enabled, vcpuIDs, threadPriority sql.NullString
	if err := row.Scan(&name, &groupType, &enabled, &vcpuIDs, &threadPriority); err != nil {
		if err == sql.ErrNoRows || (isMySQLMissingObjectError(err) && !rgProven) {
			return snapshot, nil
		}
		return nil, fmt.Errorf("query mysql resource group snapshot %s: %w", request.Name, err)
	}
	snapshot.Status = spec.MetadataStatusConfirmed
	snapshot.Exists = true
	snapshot.Name = name.String
	definition := &spec.MySQLResourceGroupDefinition{}
	if groupType.Valid {
		switch strings.ToLower(strings.TrimSpace(groupType.String)) {
		case "system":
			definition.GroupType = spec.MySQLResourceGroupTypeSystem
		case "user":
			definition.GroupType = spec.MySQLResourceGroupTypeUser
		}
	}
	if enabled.Valid {
		switch strings.ToUpper(strings.TrimSpace(enabled.String)) {
		case "1", "YES", "TRUE":
			v := true
			definition.Enabled = &v
		case "0", "NO", "FALSE":
			v := false
			definition.Enabled = &v
		}
	}
	if vcpuIDs.Valid {
		definition.VCPUIDs = nullStringPtr(vcpuIDs)
	}
	if threadPriority.Valid {
		if parsed, parseErr := strconv.ParseInt(strings.TrimSpace(threadPriority.String), 10, 64); parseErr == nil {
			definition.ThreadPriority = &parsed
		}
	}
	snapshot.MySQLResourceGroup = definition
	return snapshot, nil
}

// mysqlTablespaceCatalogSupport observes the server version once and
// adjudicates the InnoDB tablespace catalog read against it — the
// information_schema.INNODB_TABLESPACES / INNODB_TABLES pair is an 8.0
// surface (5.7 carried differently-named INNODB_SYS_* catalogs):
//
//   - proven && !supported: the 8.0 catalog cannot exist on this
//     server — the dedicated query is never issued and the fact stays
//     unproven.
//   - proven && supported: the catalog objects must exist — every
//     query, scan, permission, driver, and cancellation error
//     propagates (missing-object codes included).
//   - !proven: the catalog may not exist — the narrow missing-object
//     degrade stays, never publishing absent facts.
func mysqlTablespaceCatalogSupport(ctx context.Context, querier mysqlVersionQuerier) (supported bool, proven bool, err error) {
	var banner string
	if err := querier.QueryRowContext(ctx, `select version()`).Scan(&banner); err != nil {
		if err == sql.ErrNoRows {
			return false, false, nil
		}
		return false, false, fmt.Errorf("query server version for tablespace channels: %w", err)
	}
	version := spec.ParseObservedVersion(banner)
	if version == nil || !version.ValidatedRange || version.Product != spec.VersionProductMySQL {
		return false, false, nil
	}
	return version.Major >= 8, true, nil
}

// loadMySQLTablespaceObject resolves one MySQL tablespace identity
// through information_schema.INNODB_TABLESPACES plus the bounded
// bound-table count through INNODB_TABLES (T25/#104). A row proves
// existence; the SPACE_TYPE member maps the proven kind (general/undo —
// an authored name never collides with a file-per-table `db/table`
// identity); the bound-table count proves occupancy in both directions
// — the InnoDB table catalog gates on the PROCESS privilege at query
// level rather than row filtering, so a clean read is the complete
// bound set and a failed read propagates rather than degrading into an
// unoccupied claim. A zero-row answer on the identity row stays unknown
// rather than fabricating absence. Query, scan, and driver errors
// propagate wrapped with identity context and are never cached.
func (p *Provider) loadMySQLTablespaceObject(ctx context.Context, request spec.ObjectLookupRequest, snapshot *spec.ObjectSnapshot) (*spec.ObjectSnapshot, error) {
	supported, proven, err := mysqlTablespaceCatalogSupport(ctx, p.db)
	if err != nil {
		return nil, err
	}
	if proven && !supported {
		return snapshot, nil
	}
	// Tablespace names are case-sensitive identifiers — the catalog's
	// case-insensitive collation would otherwise fold distinct objects
	// (`ts1` matching `TS1`), so the lookup forces a binary comparison.
	row := p.db.QueryRowContext(ctx, `
		select space, space_type
		from information_schema.innodb_tablespaces
		where binary name = ?
	`, request.Name)
	var spaceID sql.NullInt64
	var spaceType sql.NullString
	if err := row.Scan(&spaceID, &spaceType); err != nil {
		if err == sql.ErrNoRows || (isMySQLMissingObjectError(err) && !proven) {
			return snapshot, nil
		}
		return nil, fmt.Errorf("query mysql tablespace snapshot %s: %w", request.Name, err)
	}
	snapshot.Status = spec.MetadataStatusConfirmed
	snapshot.Exists = true
	state := &spec.TablespaceState{}
	if spaceType.Valid {
		switch strings.ToLower(strings.TrimSpace(spaceType.String)) {
		case "general":
			state.Kind = spec.TablespaceKindGeneral
		case "undo":
			state.Kind = spec.TablespaceKindUndo
		}
	}
	if spaceID.Valid {
		var bound int64
		if err := p.db.QueryRowContext(ctx, `
			select count(*)
			from information_schema.innodb_tables
			where space = ?
		`, spaceID.Int64).Scan(&bound); err != nil {
			return nil, fmt.Errorf("query bound tables for tablespace %s: %w", request.Name, err)
		}
		occupied := bound > 0
		state.Occupied = &occupied
	}
	snapshot.Tablespace = state
	return snapshot, nil
}

// nullStringPtr projects a nullable catalog string; NULL stays unproven.
func nullStringPtr(v sql.NullString) *string {
	if !v.Valid {
		return nil
	}
	value := v.String
	return &value
}

// nullInt64Ptr projects a nullable catalog number into the definition's
// unproven-aware pointer shape.
func nullInt64Ptr(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	value := v.Int64
	return &value
}

// catalogYesNo maps the catalog's YES/NO flag vocabulary; NULL or any
// unrecognized token stays unproven (nil) rather than a guessed default.
func catalogYesNo(v sql.NullString) *bool {
	if !v.Valid {
		return nil
	}
	var value bool
	switch strings.ToUpper(strings.TrimSpace(v.String)) {
	case "YES":
		value = true
	case "NO":
		value = false
	default:
		return nil
	}
	return &value
}

func (p *Provider) loadSchemaObject(ctx context.Context, dialect spec.Dialect, name string, snapshot *spec.ObjectSnapshot) (*spec.ObjectSnapshot, error) {
	row := p.db.QueryRowContext(ctx, `
		select schema_name, default_character_set_name, default_collation_name
		from information_schema.schemata
		where schema_name = ?
	`, name)
	var schemaName, charset, collation sql.NullString
	if err := row.Scan(&schemaName, &charset, &collation); err != nil {
		if err == sql.ErrNoRows {
			snapshot.Status = spec.MetadataStatusNotFound
			return snapshot, nil
		}
		return nil, fmt.Errorf("query schema snapshot %s: %w", name, err)
	}
	snapshot.Status = spec.MetadataStatusConfirmed
	snapshot.Exists = true
	snapshot.Schema = schemaName.String
	snapshot.Attributes = map[string]string{}
	if charset.Valid && charset.String != "" {
		snapshot.Attributes["charset"] = charset.String
	}
	if collation.Valid && collation.String != "" {
		snapshot.Attributes["collation"] = collation.String
	}
	if has, err := p.schemataHasColumn(ctx, "DEFAULT_ENCRYPTION"); err != nil {
		return nil, err
	} else if has {
		var encryption sql.NullString
		err = p.db.QueryRowContext(ctx, `
			select default_encryption
			from information_schema.schemata
			where schema_name = ?
		`, name).Scan(&encryption)
		if err != nil {
			return nil, fmt.Errorf("query schema encryption %s: %w", name, err)
		}
		if encryption.Valid && encryption.String != "" {
			snapshot.Attributes["encryption"] = strings.ToLower(encryption.String)
		}
	}
	if dialect == spec.DialectTiDB {
		if has, err := p.schemataHasColumn(ctx, "TIDB_PLACEMENT_POLICY_NAME"); err != nil {
			return nil, err
		} else if has {
			var policy sql.NullString
			err = p.db.QueryRowContext(ctx, `
				select tidb_placement_policy_name
				from information_schema.schemata
				where schema_name = ?
			`, name).Scan(&policy)
			if err != nil {
				return nil, fmt.Errorf("query schema placement policy %s: %w", name, err)
			}
			if policy.Valid && policy.String != "" {
				snapshot.Attributes["placement_policy"] = policy.String
			}
		}
	}
	return snapshot, nil
}

// schemataHasColumn reports whether this server's information_schema.SCHEMATA
// exposes the named column (DEFAULT_ENCRYPTION on MySQL 8.0.16+,
// TIDB_PLACEMENT_POLICY_NAME on TiDB; neither on MySQL 5.7). The answer comes
// from the catalog itself, not a version guess.
func (p *Provider) schemataHasColumn(ctx context.Context, column string) (bool, error) {
	var n int
	err := p.db.QueryRowContext(ctx, `
		select count(*) from information_schema.`+"`columns`"+`
		where table_schema = 'information_schema'
			and table_name = 'SCHEMATA'
			and column_name = ?
	`, column).Scan(&n)
	if err != nil {
		if err == sql.ErrNoRows {
			return false, nil
		}
		return false, fmt.Errorf("probe schemata column %s: %w", column, err)
	}
	return n > 0, nil
}
