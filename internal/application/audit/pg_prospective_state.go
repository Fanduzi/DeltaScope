package audit

import (
	"strings"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

type pgTableKey struct {
	schema string
	table  string
}

type pgProspectiveStatus uint8

const (
	pgProspectiveUntracked pgProspectiveStatus = iota
	pgProspectivePresent
	pgProspectiveAbsent
	pgProspectiveUnknown
)

func isPGTempSchema(schema string) bool {
	return schema == "pg_temp" ||
		schema == "pg_toast_temp" ||
		strings.HasPrefix(schema, "pg_temp_") ||
		strings.HasPrefix(schema, "pg_toast_temp_")
}

// pgProspectiveState maintains minimal, case-sensitive, fail-closed PostgreSQL
// table-existence state across statements in one audit batch. It never models
// index/constraint shapes or fabricates live PG17 catalog proof; only exact
// user column names of ordinary batch-created tables are tracked.
type pgProspectiveState struct {
	requestSchema          string
	rawRequestSchema       string
	snapshots              map[[2]string]*spec.TableSnapshot
	entries                map[pgTableKey]pgProspectiveStatus
	prospectiveColumns     map[pgTableKey][]string
	columnDepRisk          map[pgTableKey]bool
	allColumnDepRisk       bool
	unknownSchemas         map[string]bool
	unknownNames           map[string]bool
	tempShadowed           map[string]bool
	allUnknown             bool
	searchPathUncertain    bool
	partitionedRoots       map[pgTableKey]bool
	batchCreatedRoots      map[pgTableKey]bool
	partitionsOf           map[pgTableKey]map[pgTableKey]bool // Each child value records known leaf status.
	rootHasUnknownChildren map[pgTableKey]bool
	ordinaryTables         map[pgTableKey]bool
	truncatedTables        map[pgTableKey]bool
	allTruncated           bool
}

func newPGProspectiveState(requestSchema string, snapshots map[[2]string]*spec.TableSnapshot) *pgProspectiveState {
	return &pgProspectiveState{
		requestSchema:          strings.TrimSpace(requestSchema),
		rawRequestSchema:       requestSchema,
		snapshots:              snapshots,
		entries:                make(map[pgTableKey]pgProspectiveStatus),
		prospectiveColumns:     make(map[pgTableKey][]string),
		columnDepRisk:          make(map[pgTableKey]bool),
		unknownSchemas:         make(map[string]bool),
		unknownNames:           make(map[string]bool),
		tempShadowed:           make(map[string]bool),
		partitionedRoots:       make(map[pgTableKey]bool),
		batchCreatedRoots:      make(map[pgTableKey]bool),
		partitionsOf:           make(map[pgTableKey]map[pgTableKey]bool),
		rootHasUnknownChildren: make(map[pgTableKey]bool),
		ordinaryTables:         make(map[pgTableKey]bool),
		truncatedTables:        make(map[pgTableKey]bool),
	}
}

func (s *pgProspectiveState) effectiveSchema(explicit string) string {
	if explicit != "" {
		return explicit
	}
	return s.requestSchema
}

func (s *pgProspectiveState) isUnqualifiedAmbiguous(rawSchema, tableName string) bool {
	return rawSchema == "" && (s.searchPathUncertain || s.tempShadowed[tableName])
}

func (s *pgProspectiveState) contaminateAll() {
	s.allUnknown = true
	s.allTruncated = false
	s.allColumnDepRisk = true
	clear(s.entries)
	clear(s.prospectiveColumns)
	clear(s.columnDepRisk)
	clear(s.partitionedRoots)
	clear(s.batchCreatedRoots)
	clear(s.partitionsOf)
	clear(s.rootHasUnknownChildren)
	clear(s.ordinaryTables)
	clear(s.truncatedTables)
}

func (s *pgProspectiveState) contaminateSearchPath() {
	s.contaminateAll()
	s.searchPathUncertain = true
}

func (s *pgProspectiveState) clearTableMeta(key pgTableKey) {
	s.invalidateColumnProof(key)
	delete(s.partitionedRoots, key)
	delete(s.batchCreatedRoots, key)
	delete(s.partitionsOf, key)
	delete(s.rootHasUnknownChildren, key)
	delete(s.ordinaryTables, key)
	delete(s.truncatedTables, key)
	for parent, children := range s.partitionsOf {
		delete(children, key)
		if len(children) == 0 {
			delete(s.partitionsOf, parent)
		}
	}
}

func (s *pgProspectiveState) markRelationUnknown(key pgTableKey) {
	s.clearTableMeta(key)
	s.entries[key] = pgProspectiveUnknown
}

func (s *pgProspectiveState) addPartitionChild(parent, child pgTableKey) {
	children := s.partitionsOf[parent]
	if children == nil {
		children = make(map[pgTableKey]bool)
		s.partitionsOf[parent] = children
	}
	children[child] = children[child] || s.ordinaryTables[child]
}

func (s *pgProspectiveState) removePartitionChild(parent, child pgTableKey) {
	children := s.partitionsOf[parent]
	if children == nil {
		return
	}
	if children[child] {
		s.ordinaryTables[child] = true
	}
	delete(children, child)
	if len(children) == 0 {
		delete(s.partitionsOf, parent)
	}
}

func (s *pgProspectiveState) invalidateSchema(schema string) {
	if schema == "" {
		s.contaminateAll()
		return
	}
	s.unknownSchemas[schema] = true
	for key := range s.entries {
		if key.schema == schema {
			delete(s.entries, key)
		}
	}
	for key := range s.prospectiveColumns {
		if key.schema == schema {
			delete(s.prospectiveColumns, key)
		}
	}
	for key := range s.columnDepRisk {
		if key.schema == schema {
			delete(s.columnDepRisk, key)
		}
	}
	for key := range s.partitionedRoots {
		if key.schema == schema {
			delete(s.partitionedRoots, key)
		}
	}
	for key := range s.batchCreatedRoots {
		if key.schema == schema {
			delete(s.batchCreatedRoots, key)
		}
	}
	for key := range s.rootHasUnknownChildren {
		if key.schema == schema {
			delete(s.rootHasUnknownChildren, key)
		}
	}
	for key := range s.ordinaryTables {
		if key.schema == schema {
			delete(s.ordinaryTables, key)
		}
	}
	for key := range s.truncatedTables {
		if key.schema == schema {
			delete(s.truncatedTables, key)
		}
	}
	for parent, children := range s.partitionsOf {
		if parent.schema == schema {
			delete(s.partitionsOf, parent)
			continue
		}
		removed := false
		for child := range children {
			if child.schema == schema {
				delete(children, child)
				removed = true
			}
		}
		if removed {
			s.rootHasUnknownChildren[parent] = true
		}
		if len(children) == 0 {
			delete(s.partitionsOf, parent)
		}
	}
}

func (s *pgProspectiveState) invalidateName(name string) {
	if name == "" {
		s.contaminateAll()
		return
	}
	s.unknownNames[name] = true
	for key := range s.entries {
		if key.table == name {
			delete(s.entries, key)
		}
	}
	s.invalidateColumnProofByName(name)
	for key := range s.partitionedRoots {
		if key.table == name {
			delete(s.partitionedRoots, key)
		}
	}
	for key := range s.batchCreatedRoots {
		if key.table == name {
			delete(s.batchCreatedRoots, key)
		}
	}
	for key := range s.rootHasUnknownChildren {
		if key.table == name {
			delete(s.rootHasUnknownChildren, key)
		}
	}
	for key := range s.ordinaryTables {
		if key.table == name {
			delete(s.ordinaryTables, key)
		}
	}
	for key := range s.truncatedTables {
		if key.table == name {
			delete(s.truncatedTables, key)
		}
	}
	for parent, children := range s.partitionsOf {
		if parent.table == name {
			delete(s.partitionsOf, parent)
			continue
		}
		removed := false
		for child := range children {
			if child.table == name {
				delete(children, child)
				removed = true
			}
		}
		if removed {
			s.rootHasUnknownChildren[parent] = true
		}
		if len(children) == 0 {
			delete(s.partitionsOf, parent)
		}
	}
}

func (s *pgProspectiveState) lookup(key pgTableKey) pgProspectiveStatus {
	if status, ok := s.entries[key]; ok {
		return status
	}
	if s.allUnknown || s.unknownSchemas[key.schema] || s.unknownNames[key.table] {
		return pgProspectiveUnknown
	}
	return pgProspectiveUntracked
}

func (s *pgProspectiveState) snapshotFor(key pgTableKey) *spec.TableSnapshot {
	if key.schema == "" || s.snapshots == nil {
		return nil
	}
	if snap, ok := s.snapshots[[2]string{key.schema, key.table}]; ok {
		return snap
	}
	if key.schema == s.requestSchema && s.rawRequestSchema != s.requestSchema {
		return s.snapshots[[2]string{s.rawRequestSchema, key.table}]
	}
	return nil
}

func isNonTableSnapshotOccupant(snap *spec.TableSnapshot) bool {
	if snap == nil {
		return false
	}
	if !snap.Exists && snap.PGRelation.Kind != "" {
		return true
	}
	return snap.PGRelation.Kind != "" && snap.PGRelation.Kind != "r" && snap.PGRelation.Kind != "p"
}

func (s *pgProspectiveState) effectivePreState(key pgTableKey) pgProspectiveStatus {
	if status := s.lookup(key); status != pgProspectiveUntracked {
		return status
	}
	if snap := s.snapshotFor(key); snap != nil {
		if isNonTableSnapshotOccupant(snap) {
			return pgProspectiveUnknown
		}
		if snap.Exists {
			return pgProspectivePresent
		}
		return pgProspectiveAbsent
	}
	return pgProspectiveUntracked
}

// applyPGProspectiveState overlays conditional table-existence projections onto
// session.statements in batch order without mutating provider snapshots or
// earlier statement metadata.
func applyPGProspectiveState(session *pgEnrichmentSession, failures []parseFailure) {
	if session == nil || len(session.statements) == 0 {
		return
	}
	state := session.prospective
	if state == nil {
		requestSchema := ""
		if session.request != nil {
			requestSchema = session.request.Schema
		}
		state = newPGProspectiveState(requestSchema, session.snapshots)
		session.prospective = state
	}
	failureCutoff := firstPGParseFailureCutoff(session.statements, failures)
	for i := range session.statements {
		if i >= failureCutoff {
			state.contaminateSearchPath()
		}
		state.overlayStatement(&session.statements[i], session.request)
		state.advance(session.statements[i])
	}
}

func (s *pgProspectiveState) overlayTarget(statement spec.Statement) (pgTableKey, string, bool) {
	if statement.Unsupported != nil || statement.ResourceLimit != nil {
		return pgTableKey{}, "", false
	}
	if statement.Kind == spec.KindDDL && statement.DDL != nil {
		ddl := statement.DDL
		if ddl.PGTableTemporary || ddl.PGTableCatalogQualified {
			return pgTableKey{}, "", false
		}
		switch ddl.Operation {
		case spec.DDLOperationCreateTable,
			spec.DDLOperationCreatePartitionedTable,
			spec.DDLOperationCreateDefaultPartition,
			spec.DDLOperationAlterTable,
			spec.DDLOperationCreateIndex:
			if ddl.Table == nil || ddl.Table.Name == "" {
				return pgTableKey{}, "", false
			}
			schema := s.effectiveSchema(ddl.Table.Schema)
			if isPGTempSchema(schema) {
				return pgTableKey{}, "", false
			}
			return pgTableKey{schema: schema, table: ddl.Table.Name}, ddl.Table.Schema, true
		case spec.DDLOperationDropTable:
			targets := ddl.TableTargets()
			if len(targets) != 1 || targets[0].Name == "" {
				return pgTableKey{}, "", false
			}
			if ddl.PGDestructiveTable != nil && (len(ddl.PGDestructiveTable.Targets) != 1 || ddl.PGDestructiveTable.Targets[0].CatalogQualified) {
				return pgTableKey{}, "", false
			}
			schema := s.effectiveSchema(targets[0].Schema)
			if isPGTempSchema(schema) {
				return pgTableKey{}, "", false
			}
			return pgTableKey{schema: schema, table: targets[0].Name}, targets[0].Schema, true
		case spec.DDLOperationTruncateTable:
			if ddl.Table == nil || ddl.Table.Name == "" {
				return pgTableKey{}, "", false
			}
			if ddl.PGDestructiveTable != nil && len(ddl.PGDestructiveTable.Targets) > 0 && ddl.PGDestructiveTable.Targets[0].CatalogQualified {
				return pgTableKey{}, "", false
			}
			schema := s.effectiveSchema(ddl.Table.Schema)
			if isPGTempSchema(schema) {
				return pgTableKey{}, "", false
			}
			return pgTableKey{schema: schema, table: ddl.Table.Name}, ddl.Table.Schema, true
		default:
			return pgTableKey{}, "", false
		}
	}
	if statement.Kind == spec.KindDML && statement.DML != nil {
		if statement.DML.PGTargetCatalogQualified {
			return pgTableKey{}, "", false
		}
		switch statement.DML.Operation {
		case spec.DMLOperationInsert, spec.DMLOperationUpdate, spec.DMLOperationDelete:
			targets := statement.DML.MutationTargetTables()
			if len(targets) != 1 || targets[0].Name == "" {
				return pgTableKey{}, "", false
			}
			schema := s.effectiveSchema(targets[0].Schema)
			if isPGTempSchema(schema) {
				return pgTableKey{}, "", false
			}
			return pgTableKey{schema: schema, table: targets[0].Name}, targets[0].Schema, true
		}
	}
	return pgTableKey{}, "", false
}

func (s *pgProspectiveState) isPGTempOverlayTarget(statement spec.Statement) bool {
	if statement.Unsupported != nil || statement.ResourceLimit != nil {
		return false
	}
	if statement.Kind == spec.KindDDL && statement.DDL != nil {
		ddl := statement.DDL
		if ddl.PGTableCatalogQualified {
			return false
		}
		if ddl.PGTableTemporary {
			return true
		}
		switch ddl.Operation {
		case spec.DDLOperationCreateTable,
			spec.DDLOperationCreatePartitionedTable,
			spec.DDLOperationCreateDefaultPartition,
			spec.DDLOperationAlterTable,
			spec.DDLOperationCreateIndex,
			spec.DDLOperationTruncateTable:
			return ddl.Table != nil && ddl.Table.Name != "" && isPGTempSchema(s.effectiveSchema(ddl.Table.Schema))
		case spec.DDLOperationDropTable:
			targets := ddl.TableTargets()
			return len(targets) == 1 && targets[0].Name != "" && isPGTempSchema(s.effectiveSchema(targets[0].Schema))
		}
		return false
	}
	if statement.Kind == spec.KindDML && statement.DML != nil && !statement.DML.PGTargetCatalogQualified {
		switch statement.DML.Operation {
		case spec.DMLOperationInsert, spec.DMLOperationUpdate, spec.DMLOperationDelete:
			targets := statement.DML.MutationTargetTables()
			return len(targets) == 1 && targets[0].Name != "" && isPGTempSchema(s.effectiveSchema(targets[0].Schema))
		}
	}
	return false
}

func (s *pgProspectiveState) overlayStatement(statement *spec.Statement, request *MetadataRequest) {
	key, rawSchema, ok := s.overlayTarget(*statement)
	if !ok {
		if s.isPGTempOverlayTarget(*statement) && statement.Metadata != nil {
			metadata := *statement.Metadata
			metadata.TargetTable = nil
			metadata.PGTargetStale = true
			statement.Metadata = &metadata
		}
		return
	}
	status := s.lookup(key)
	if s.isUnqualifiedAmbiguous(rawSchema, key.table) {
		status = pgProspectiveUnknown
	}
	switch status {
	case pgProspectiveUntracked:
		if (s.allTruncated || s.truncatedTables[key]) && statement.Metadata != nil {
			metadata := *statement.Metadata
			metadata.PGTargetStale = true
			if metadata.TargetTable != nil && metadata.TargetTable.Options != nil {
				cloned := cloneTableSnapshot(metadata.TargetTable)
				delete(cloned.Options, "table_rows")
				metadata.TargetTable = cloned
			}
			statement.Metadata = &metadata
		}
		return
	case pgProspectivePresent:
		metadata := cloneOrNewPGMetadata(statement, request, key.schema)
		metadata.PGTargetStale = false
		target := &spec.TableSnapshot{
			Schema:             key.schema,
			Exists:             true,
			Table:              &spec.Table{Schema: key.schema, Name: key.table},
			Prospective:        true,
			PrimaryKeyUnknown:  true,
			IndexesUnknown:     true,
			ConstraintsUnknown: true,
		}
		if columns, ok := s.prospectiveColumns[key]; ok {
			target.Columns = make([]spec.Column, len(columns))
			for i, name := range columns {
				target.Columns[i] = spec.Column{Name: name}
			}
			target.PGProspectiveColumnsKnown = true
			target.PGProspectiveDropDepRisk = s.allColumnDepRisk || s.columnDepRisk[key]
		}
		metadata.TargetTable = target
		statement.Metadata = metadata
	case pgProspectiveAbsent:
		metadata := cloneOrNewPGMetadata(statement, request, key.schema)
		metadata.PGTargetStale = false
		metadata.TargetTable = &spec.TableSnapshot{
			Schema:      key.schema,
			Exists:      false,
			Table:       &spec.Table{Schema: key.schema, Name: key.table},
			Prospective: true,
		}
		statement.Metadata = metadata
	case pgProspectiveUnknown:
		if statement.Metadata != nil {
			metadata := *statement.Metadata
			metadata.TargetTable = nil
			metadata.PGTargetStale = true
			statement.Metadata = &metadata
		} else if request != nil && request.Provider != nil {
			metadata := cloneOrNewPGMetadata(statement, request, key.schema)
			metadata.TargetTable = nil
			metadata.PGTargetStale = true
			statement.Metadata = metadata
		}
	}
}

func cloneOrNewPGMetadata(statement *spec.Statement, request *MetadataRequest, effectiveSchema string) *spec.Metadata {
	if statement.Metadata != nil {
		metadata := *statement.Metadata
		return &metadata
	}
	schema := effectiveSchema
	var version *spec.VersionIdentity
	if request != nil {
		if targetSchema := metadataTargetSchema(request, *statement); targetSchema != "" {
			schema = targetSchema
		}
		version = request.TargetVersion
	}
	return &spec.Metadata{
		Schema:  schema,
		Version: version,
	}
}

func (s *pgProspectiveState) advance(statement spec.Statement) {
	if statement.Unsupported != nil || statement.ResourceLimit != nil {
		s.contaminateSearchPath()
		return
	}
	if statement.PGSessionControl != nil {
		if statement.PGSessionControl.ContaminatesSearchPath {
			s.contaminateSearchPath()
		} else if !statement.PGSessionControl.PreservesProspectiveState {
			s.contaminateAll()
		}
		return
	}
	if statement.Kind == spec.KindUnknown {
		s.contaminateSearchPath()
		return
	}
	if statement.Kind != spec.KindDDL || statement.DDL == nil {
		return
	}
	ddl := statement.DDL
	if ddl.OmittedTargets > 0 {
		s.contaminateAll()
		return
	}

	switch ddl.Operation {
	case spec.DDLOperationCreateView, spec.DDLOperationCreateMaterializedView,
		spec.DDLOperationCreateRule, spec.DDLOperationCreateTrigger, spec.DDLOperationCreatePolicy,
		spec.DDLOperationCreateStatistics, spec.DDLOperationCreatePublication,
		spec.DDLOperationAlterPublication, spec.DDLOperationCreateFunction,
		spec.DDLOperationCreateProcedure, spec.DDLOperationAlterPolicy:
		// A new dependent object may block later DROP COLUMN RESTRICT.
		s.allColumnDepRisk = true
	}

	switch ddl.Operation {
	case spec.DDLOperationCreateTable,
		spec.DDLOperationCreatePartitionedTable,
		spec.DDLOperationCreateDefaultPartition:
		s.advanceCreateTable(statement, ddl)

	case spec.DDLOperationDropTable:
		s.advanceDropTable(statement, ddl)

	case spec.DDLOperationTruncateTable:
		s.advanceTruncateTable(statement, ddl)

	case spec.DDLOperationAlterTable:
		s.advanceAlterTable(statement, ddl)

	case spec.DDLOperationDropSchema:
		s.advanceDropSchema(ddl)

	case spec.DDLOperationAlterSchema:
		s.advanceAlterSchema(ddl)

	case spec.DDLOperationCreateView,
		spec.DDLOperationDropView,
		spec.DDLOperationAlterView,
		spec.DDLOperationCreateMaterializedView,
		spec.DDLOperationDropMaterializedView,
		spec.DDLOperationAlterMaterializedView,
		spec.DDLOperationCreateForeignTable,
		spec.DDLOperationDropForeignTable,
		spec.DDLOperationAlterForeignTable,
		spec.DDLOperationCreateSequence,
		spec.DDLOperationDropSequence,
		spec.DDLOperationAlterSequence,
		spec.DDLOperationCreateIndex,
		spec.DDLOperationDropIndex,
		spec.DDLOperationAlterIndex:
		s.advanceRelationDDL(ddl)
	}
}

func (s *pgProspectiveState) advanceCreateTable(statement spec.Statement, ddl *spec.DDL) {
	if ddl.PGCreateInheritance != nil {
		s.invalidateInheritanceParents(ddl.PGCreateInheritance.Parents)
	}
	if ddl.Table == nil || ddl.Table.Name == "" {
		s.contaminateAll()
		return
	}
	if ddl.PGTableCatalogQualified {
		s.recordCreateForeignKeyDepRisk(ddl)
		return
	}
	if ddl.PGTableTemporary {
		if ddl.Table.Schema == "" || isPGTempSchema(ddl.Table.Schema) {
			s.tempShadowed[ddl.Table.Name] = true
		}
		s.recordCreateForeignKeyDepRisk(ddl)
		return
	}
	schema := s.effectiveSchema(ddl.Table.Schema)
	if isPGTempSchema(schema) {
		s.tempShadowed[ddl.Table.Name] = true
	}
	if isPGTempSchema(schema) || s.isUnqualifiedAmbiguous(ddl.Table.Schema, ddl.Table.Name) {
		s.recordCreateForeignKeyDepRisk(ddl)
		return
	}

	key := pgTableKey{schema: schema, table: ddl.Table.Name}
	ifNotExists := ddl.Options["if_not_exists"] == "true"

	if ddl.Operation == spec.DDLOperationCreateDefaultPartition {
		if decl := ddl.PGCreateDefaultPartition; decl != nil {
			if decl.IfNotExists {
				ifNotExists = true
			}
			if statement.Metadata != nil {
				if state := statement.Metadata.PGCreateDefaultPartition; state != nil &&
					state.Target == decl.Target && state.Parent == decl.Parent {
					if !state.SchemaExists {
						return
					}
					if state.TargetExists {
						if !ifNotExists {
							return
						}
					} else if state.ParentKind != "p" || state.ParentPersistence != "p" || state.Strategy == "h" || state.DefaultSlot == "occupied" {
						return
					}
				}
			}
			if !decl.Parent.CatalogQualified {
				parentSchema := s.effectiveSchema(decl.Parent.Table.Schema)
				if !isPGTempSchema(parentSchema) && !s.isUnqualifiedAmbiguous(decl.Parent.Table.Schema, decl.Parent.Table.Name) {
					parentKey := pgTableKey{schema: parentSchema, table: decl.Parent.Table.Name}
					if s.effectivePreState(parentKey) == pgProspectiveAbsent ||
						s.isKnownOrdinaryTable(statement, -1, parentKey) ||
						(s.lookup(parentKey) == pgProspectiveUntracked && isNonTableSnapshotOccupant(s.snapshotFor(parentKey))) {
						return
					}
				}
			}
		}
	}

	if statement.Metadata != nil && statement.Metadata.PGCreateDestination != nil {
		dest := statement.Metadata.PGCreateDestination
		if !dest.Target.CatalogQualified && dest.Target.Table.Schema == key.schema && dest.Target.Table.Name == key.table {
			if !dest.SchemaExists || (dest.RelationExists && !ifNotExists) {
				return
			}
			if dest.RelationExists && ifNotExists && s.lookup(key) == pgProspectiveUntracked {
				if snap := s.snapshotFor(key); snap == nil || isNonTableSnapshotOccupant(snap) || !snap.Exists {
					s.markRelationUnknown(key)
					return
				}
			}
		}
	}

	if key.schema != "" && s.lookup(key) == pgProspectiveUntracked {
		if isNonTableSnapshotOccupant(s.snapshotFor(key)) {
			s.markRelationUnknown(key)
			return
		}
	}

	preState := s.effectivePreState(key)
	if preState == pgProspectivePresent {
		return
	}

	s.clearTableMeta(key)
	s.entries[key] = pgProspectivePresent
	s.recordCreateForeignKeyDepRisk(ddl)
	switch ddl.Operation {
	case spec.DDLOperationCreateTable:
		if !ifNotExists || preState == pgProspectiveAbsent {
			s.ordinaryTables[key] = true
		}
		s.admitProspectiveColumns(ddl, key, preState)
	case spec.DDLOperationCreatePartitionedTable:
		s.partitionedRoots[key] = true
		s.batchCreatedRoots[key] = true
	case spec.DDLOperationCreateDefaultPartition:
		s.ordinaryTables[key] = true
		if decl := ddl.PGCreateDefaultPartition; decl != nil && !decl.Parent.CatalogQualified {
			parentSchema := s.effectiveSchema(decl.Parent.Table.Schema)
			if !isPGTempSchema(parentSchema) && !s.isUnqualifiedAmbiguous(decl.Parent.Table.Schema, decl.Parent.Table.Name) {
				parentKey := pgTableKey{schema: parentSchema, table: decl.Parent.Table.Name}
				s.partitionedRoots[parentKey] = true
				delete(s.ordinaryTables, parentKey)
				s.addPartitionChild(parentKey, key)
			}
		}
	}
}

func pgProspectiveGeneratedColumn(column *spec.Column) bool {
	return column != nil && ((column.GeneratedWhen != "" && !column.IsIdentity) || (column.PGGeneration != nil && column.PGGeneration.StoredCount > 0))
}

// admitProspectiveColumns records exact user column names only when the CREATE
// TABLE provably builds a fresh ordinary table. Anything else keeps the names
// unknown so member rules owe evidence instead of inventing a shape.
func (s *pgProspectiveState) admitProspectiveColumns(ddl *spec.DDL, key pgTableKey, preState pgProspectiveStatus) {
	if ddl.Operation != spec.DDLOperationCreateTable || ddl.PGCreateInheritance != nil ||
		len(ddl.PGCreateLike) != 0 || ddl.PGCreateTyped != nil || ddl.PGCreateExpression != nil {
		return
	}
	if ddl.Options["if_not_exists"] == "true" && preState != pgProspectiveAbsent {
		return
	}
	columns := make([]string, 0, len(ddl.Columns))
	seen := make(map[string]bool, len(ddl.Columns))
	for _, column := range ddl.Columns {
		if column.Name == "" || spec.PGSystemColumnName(column.Name) || seen[column.Name] {
			return
		}
		seen[column.Name] = true
		columns = append(columns, column.Name)
	}
	s.prospectiveColumns[key] = columns
	for i := range ddl.Columns {
		if pgProspectiveGeneratedColumn(&ddl.Columns[i]) {
			s.columnDepRisk[key] = true
		}
	}
}

// Foreign keys can affect other tables even when CREATE leaves its own columns unknown.
func (s *pgProspectiveState) recordCreateForeignKeyDepRisk(ddl *spec.DDL) {
	if ddl.PGCreateExpression != nil {
		return
	}
	for _, constraint := range ddl.Constraints {
		if constraint.Type == "foreign_key" {
			s.markReferencedColumnDepRisk(constraint.ReferencedSchema, constraint.ReferencedTable, false)
		}
	}
	if ddl.PGCreateForeignKeys != nil {
		for _, declaration := range ddl.PGCreateForeignKeys.Declarations {
			s.markReferencedColumnDepRisk(declaration.Reference.Schema, declaration.Reference.Name, declaration.ReferenceCatalogQualified)
		}
	}
}

// Inherited table shapes can affect later DDL on the parent.
func (s *pgProspectiveState) invalidateInheritanceParents(parents []spec.PGDestructiveTableTarget) {
	for _, parent := range parents {
		schema, name := parent.Table.Schema, parent.Table.Name
		if name == "" || parent.CatalogQualified || (schema == "" && s.requestSchema == "") || s.isUnqualifiedAmbiguous(schema, name) {
			s.invalidateColumnProofByName(name)
			continue
		}
		s.invalidateColumnProof(pgTableKey{schema: s.effectiveSchema(schema), table: name})
	}
}

func (s *pgProspectiveState) invalidateColumnProof(key pgTableKey) {
	delete(s.prospectiveColumns, key)
	delete(s.columnDepRisk, key)
}

func (s *pgProspectiveState) invalidateColumnProofByName(name string) {
	if name == "" {
		clear(s.prospectiveColumns)
		clear(s.columnDepRisk)
		return
	}
	for key := range s.prospectiveColumns {
		if key.table == name {
			delete(s.prospectiveColumns, key)
		}
	}
	for key := range s.columnDepRisk {
		if key.table == name {
			delete(s.columnDepRisk, key)
		}
	}
}

// markReferencedColumnDepRisk records that a foreign key may occupy columns on
// the referenced table. An unqualified or catalog-qualified reference cannot be
// bound to one tracked key, so every later DROP COLUMN fails closed.
func (s *pgProspectiveState) markReferencedColumnDepRisk(schema, table string, catalogQualified bool) {
	if catalogQualified || table == "" || schema == "" || isPGTempSchema(schema) {
		s.allColumnDepRisk = true
		return
	}
	s.columnDepRisk[pgTableKey{schema: schema, table: table}] = true
}

// pgColumnSetPreservingActions are single ALTER TABLE actions that never add,
// remove or rename a column; the tracked name set survives them.
var pgColumnSetPreservingActions = map[string]bool{
	"set_not_null": true, "drop_not_null": true,
	"set_default": true, "drop_default": true,
	"set_data_type": true, "alter_column_type": true,
	"set_statistics": true, "alter_column_statistics": true,
	"set_column_options": true, "reset_column_options": true,
	"alter_column_options": true,
	"set_storage":          true, "set_compression": true,
	"alter_column_storage": true, "alter_column_compression": true,
	"add_constraint": true, "drop_constraint": true, "validate_constraint": true,
	"rename_constraint": true,
	"set_reloptions":    true, "reset_reloptions": true,
	"set_logged": true, "set_unlogged": true,
	"set_tablespace": true, "set_access_method": true,
	"owner": true, "change_owner": true, "replica_identity": true,
	"enable_rls": true, "disable_rls": true, "force_rls": true, "no_force_rls": true,
	"set_without_oids": true,
}

// advanceAlterColumns reports whether a single ADD COLUMN is a proven no-op or refusal.
func (s *pgProspectiveState) advanceAlterColumns(ddl *spec.DDL) bool {
	if ddl.Table == nil || ddl.Table.Name == "" || ddl.PGTableCatalogQualified || ddl.PGTableTemporary {
		return false
	}
	schema := s.effectiveSchema(ddl.Table.Schema)
	if isPGTempSchema(schema) || s.isUnqualifiedAmbiguous(ddl.Table.Schema, ddl.Table.Name) {
		return false
	}
	key := pgTableKey{schema: schema, table: ddl.Table.Name}
	columns, tracked := s.prospectiveColumns[key]
	if !tracked {
		return false
	}
	if len(ddl.Alter) != 1 {
		s.invalidateColumnProof(key)
		return false
	}
	alter := ddl.Alter[0]
	columnName := func() string {
		if alter.Name != "" {
			return alter.Name
		}
		if alter.Column != nil && alter.Column.Definition != nil {
			return alter.Column.Definition.Name
		}
		return ""
	}
	switch alter.Action {
	case "add_column":
		name := columnName()
		if name == "" {
			s.invalidateColumnProof(key)
			return false
		}
		if spec.PGSystemColumnName(name) {
			return true
		}
		for _, existing := range columns {
			if existing == name {
				return true
			}
		}
		s.prospectiveColumns[key] = append(columns, name)
		if alter.Column != nil && pgProspectiveGeneratedColumn(alter.Column.Definition) {
			s.columnDepRisk[key] = true
		}
	case "drop_column":
		name := columnName()
		if name == "" {
			s.invalidateColumnProof(key)
			return false
		}
		if spec.PGSystemColumnName(name) {
			return false
		}
		found := -1
		for i, existing := range columns {
			if existing == name {
				found = i
				break
			}
		}
		if found < 0 {
			return false
		}
		if s.allColumnDepRisk || s.columnDepRisk[key] {
			s.invalidateColumnProof(key)
			return false
		}
		s.prospectiveColumns[key] = append(append([]string{}, columns[:found]...), columns[found+1:]...)
	case "rename_column":
		oldName, newName := alter.Name, spec.PGColumnRenameDestination(alter)
		if oldName == "" || newName == "" {
			s.invalidateColumnProof(key)
			return false
		}
		if spec.PGSystemColumnName(oldName) || spec.PGSystemColumnName(newName) {
			return false
		}
		found := -1
		for i, existing := range columns {
			if existing == oldName {
				found = i
				break
			}
		}
		if found < 0 || oldName == newName {
			return false
		}
		for _, existing := range columns {
			if existing == newName {
				return false
			}
		}
		renamed := append([]string{}, columns...)
		renamed[found] = newName
		s.prospectiveColumns[key] = renamed
	case "rename_table", "set_schema":
		// applyTableMove transfers or clears the tracked names.
	default:
		if !pgColumnSetPreservingActions[alter.Action] {
			s.invalidateColumnProof(key)
		}
	}
	return false
}

type pgDropTargetPlan struct {
	index       int
	key         pgTableKey
	resolvable  bool
	catalog     bool
	temp        bool
	unqualAmbig bool
	preState    pgProspectiveStatus
}

func (s *pgProspectiveState) advanceDropTable(statement spec.Statement, ddl *spec.DDL) {
	targets := ddl.TableTargets()
	if len(targets) == 0 {
		s.contaminateAll()
		return
	}
	for _, target := range targets {
		if target.Name == "" {
			s.contaminateAll()
			return
		}
	}
	if ddl.PGTableTemporary {
		return
	}

	ifExists := (ddl.PGDestructiveTable != nil && ddl.PGDestructiveTable.IfExists) || ddl.Options["if_exists"] == "true"
	cascade := (ddl.PGDestructiveTable != nil && ddl.PGDestructiveTable.Cascade) || ddl.Options["cascade"] == "true"

	if ddl.PGDestructiveTable != nil && statement.Metadata != nil {
		if len(statement.Metadata.PGDestructiveTableRelations) > 0 {
			for i := range ddl.PGDestructiveTable.Targets {
				if reason, _ := spec.PGDestructiveTableTargetResult(statement, i); reason != "" {
					return
				}
			}
		}
		if !cascade && statement.Metadata.PGDestructiveReferences != nil &&
			statement.Metadata.PGDestructiveReferences.BlockedPosition > 0 &&
			statement.Metadata.PGDestructiveReferences.Matches(ddl.PGDestructiveTable.Targets) {
			return
		}
	}

	var destructiveTargets []spec.PGDestructiveTableTarget
	if ddl.PGDestructiveTable != nil && len(ddl.PGDestructiveTable.Targets) == len(targets) {
		destructiveTargets = ddl.PGDestructiveTable.Targets
	}

	plans := make([]pgDropTargetPlan, len(targets))
	resolvableCount := 0
	for i, target := range targets {
		isCatalog := ddl.PGTableCatalogQualified || (i < len(destructiveTargets) && destructiveTargets[i].CatalogQualified)
		schema := s.effectiveSchema(target.Schema)
		isTemp := !isCatalog && isPGTempSchema(schema)
		isUnqualAmbig := !isCatalog && !isTemp && s.isUnqualifiedAmbiguous(target.Schema, target.Name)
		resolvable := !isCatalog && !isTemp && !isUnqualAmbig
		plan := pgDropTargetPlan{
			index:       i,
			key:         pgTableKey{schema: schema, table: target.Name},
			resolvable:  resolvable,
			catalog:     isCatalog,
			temp:        isTemp,
			unqualAmbig: isUnqualAmbig,
		}
		if resolvable {
			plan.preState = s.effectivePreState(plan.key)
			resolvableCount++
		}
		plans[i] = plan
	}

	// Non-table occupants refuse DROP TABLE even under IF EXISTS.
	for _, plan := range plans {
		if !plan.resolvable || s.lookup(plan.key) != pgProspectiveUntracked {
			continue
		}
		if isNonTableSnapshotOccupant(s.snapshotFor(plan.key)) {
			return
		}
	}

	if !ifExists {
		for _, plan := range plans {
			if plan.resolvable && plan.preState == pgProspectiveAbsent {
				return
			}
		}
	}
	ambiguous := false
	for _, plan := range plans {
		if (plan.resolvable && plan.preState == pgProspectiveUnknown) ||
			plan.catalog || plan.unqualAmbig || (plan.temp && resolvableCount > 0) {
			ambiguous = true
			break
		}
	}
	if ambiguous {
		if cascade {
			s.contaminateAll()
			return
		}
		for _, plan := range plans {
			if !plan.resolvable {
				continue
			}
			if ifExists && plan.preState == pgProspectiveAbsent {
				continue
			}
			for _, child := range s.collectTrackedPartitions(plan.key) {
				s.markRelationUnknown(child)
			}
			s.markRelationUnknown(plan.key)
		}
		return
	}

	needsContaminateAll := cascade
	var absentChildren []pgTableKey
	var unknownChildren []pgTableKey
	hasUnknownKindDrop := false

	for _, plan := range plans {
		if !plan.resolvable {
			continue
		}
		if ifExists && plan.preState == pgProspectiveAbsent {
			continue
		}
		if s.isKnownPartitionedRoot(statement, plan.index, plan.key) {
			children, complete := s.collectCompleteBatchPartitions(plan.key)
			if complete {
				absentChildren = append(absentChildren, children...)
			} else {
				needsContaminateAll = true
			}
		} else if !s.isKnownOrdinaryTable(statement, plan.index, plan.key) {
			hasUnknownKindDrop = true
			unknownChildren = append(unknownChildren, s.collectTrackedPartitions(plan.key)...)
		}
	}

	if needsContaminateAll {
		s.contaminateAll()
	} else {
		for _, child := range absentChildren {
			s.clearTableMeta(child)
			s.entries[child] = pgProspectiveAbsent
		}
		for _, child := range unknownChildren {
			s.markRelationUnknown(child)
		}
		if hasUnknownKindDrop && s.snapshots != nil {
			for snapKey, snap := range s.snapshots {
				if snap == nil || !snap.PGRelation.AttachedPartition || snapKey[0] == "" {
					continue
				}
				schema := snapKey[0]
				if schema == s.rawRequestSchema && s.rawRequestSchema != s.requestSchema {
					schema = s.requestSchema
				}
				s.markRelationUnknown(pgTableKey{schema: schema, table: snapKey[1]})
			}
		}
	}

	for _, plan := range plans {
		if !plan.resolvable {
			continue
		}
		s.clearTableMeta(plan.key)
		s.entries[plan.key] = pgProspectiveAbsent
	}
}

func (s *pgProspectiveState) advanceTruncateTable(statement spec.Statement, ddl *spec.DDL) {
	targets := ddl.TableTargets()
	if len(targets) == 0 {
		return
	}
	cascade := (ddl.PGDestructiveTable != nil && ddl.PGDestructiveTable.Cascade) || ddl.Options["cascade"] == "true"
	if ddl.PGDestructiveTable != nil && statement.Metadata != nil {
		if len(statement.Metadata.PGDestructiveTableRelations) > 0 {
			for i := range ddl.PGDestructiveTable.Targets {
				if reason, _ := spec.PGDestructiveTableTargetResult(statement, i); reason != "" {
					return
				}
			}
		}
		if !cascade && statement.Metadata.PGDestructiveReferences != nil &&
			statement.Metadata.PGDestructiveReferences.BlockedPosition > 0 &&
			statement.Metadata.PGDestructiveReferences.Matches(ddl.PGDestructiveTable.Targets) {
			return
		}
	}
	var destructiveTargets []spec.PGDestructiveTableTarget
	if ddl.PGDestructiveTable != nil && len(ddl.PGDestructiveTable.Targets) == len(targets) {
		destructiveTargets = ddl.PGDestructiveTable.Targets
	}
	keys := make([]pgTableKey, 0, len(targets))
	onlyFlags := make([]bool, 0, len(targets))
	indices := make([]int, 0, len(targets))
	hasAmbiguousTarget := false
	for i, target := range targets {
		if target.Name == "" {
			hasAmbiguousTarget = true
			continue
		}
		if ddl.PGTableCatalogQualified || (i < len(destructiveTargets) && destructiveTargets[i].CatalogQualified) {
			continue
		}
		schema := s.effectiveSchema(target.Schema)
		if isPGTempSchema(schema) {
			continue
		}
		if s.isUnqualifiedAmbiguous(target.Schema, target.Name) {
			if s.searchPathUncertain {
				hasAmbiguousTarget = true
			}
			continue
		}
		key := pgTableKey{schema: schema, table: target.Name}
		if s.effectivePreState(key) == pgProspectiveAbsent {
			return
		}
		if s.lookup(key) == pgProspectiveUntracked {
			if snap := s.snapshotFor(key); isNonTableSnapshotOccupant(snap) && snap.PGRelation.Kind != "f" {
				return
			}
		}
		keys = append(keys, key)
		indices = append(indices, i)
		only := i < len(destructiveTargets) && destructiveTargets[i].Only
		onlyFlags = append(onlyFlags, only)
	}
	if cascade || hasAmbiguousTarget {
		s.allTruncated = true
	}
	for pos, key := range keys {
		s.truncatedTables[key] = true
		if onlyFlags[pos] {
			continue
		}
		if s.isKnownPartitionedRoot(statement, indices[pos], key) {
			if children, complete := s.collectCompleteBatchPartitions(key); complete {
				for _, child := range children {
					s.truncatedTables[child] = true
				}
				continue
			}
		}
		// Non-ONLY TRUNCATE can also empty INHERITS children or pre-existing partitions.
		s.allTruncated = true
	}
}

func (s *pgProspectiveState) isKnownOrdinaryTable(statement spec.Statement, targetIdx int, key pgTableKey) bool {
	if s.ordinaryTables[key] {
		return true
	}
	if s.partitionedRoots[key] {
		return false
	}
	if statement.Metadata != nil && targetIdx >= 0 && targetIdx < len(statement.Metadata.PGDestructiveTableRelations) {
		rel := statement.Metadata.PGDestructiveTableRelations[targetIdx]
		if rel.Schema == key.schema && rel.Relation.Name == key.table && rel.Relation.Kind == "r" {
			return true
		}
	}
	if snap := s.snapshotFor(key); snap != nil && snap.Exists {
		if snap.PGRelation.Kind == "r" {
			return true
		}
		if snap.Partitioned != nil && !*snap.Partitioned && snap.PGRelation.Kind == "" {
			return true
		}
	}
	return false
}

func (s *pgProspectiveState) isKnownPartitionedRoot(statement spec.Statement, targetIdx int, key pgTableKey) bool {
	if s.partitionedRoots[key] {
		return true
	}
	if s.ordinaryTables[key] {
		return false
	}
	if statement.Metadata != nil && targetIdx >= 0 && targetIdx < len(statement.Metadata.PGDestructiveTableRelations) {
		rel := statement.Metadata.PGDestructiveTableRelations[targetIdx]
		if rel.Schema == key.schema && rel.Relation.Name == key.table && (rel.Relation.Kind == "p" || rel.Relation.PersistentPartitionRoot) {
			return true
		}
	}
	if snap := s.snapshotFor(key); snap != nil && snap.Exists {
		if snap.PGRelation.Kind == "p" || snap.PGRelation.PersistentPartitionRoot || (snap.Partitioned != nil && *snap.Partitioned) {
			return true
		}
	}
	return false
}

func (s *pgProspectiveState) collectTrackedPartitions(root pgTableKey) []pgTableKey {
	var out []pgTableKey
	visited := map[pgTableKey]bool{root: true}
	var walk func(pgTableKey)
	walk = func(parent pgTableKey) {
		for child := range s.partitionsOf[parent] {
			if visited[child] {
				continue
			}
			visited[child] = true
			out = append(out, child)
			walk(child)
		}
	}
	walk(root)
	return out
}

func (s *pgProspectiveState) collectCompleteBatchPartitions(root pgTableKey) ([]pgTableKey, bool) {
	if !s.batchCreatedRoots[root] || s.rootHasUnknownChildren[root] {
		return nil, false
	}
	var out []pgTableKey
	visited := map[pgTableKey]bool{root: true}
	complete := true
	var walk func(pgTableKey)
	walk = func(parent pgTableKey) {
		for child, knownLeaf := range s.partitionsOf[parent] {
			if visited[child] {
				continue
			}
			visited[child] = true
			out = append(out, child)
			if !knownLeaf && !s.isKnownOrdinaryTable(spec.Statement{}, -1, child) &&
				(!s.batchCreatedRoots[child] || s.rootHasUnknownChildren[child]) {
				complete = false
				return
			}
			walk(child)
			if !complete {
				return
			}
		}
	}
	walk(root)
	if !complete {
		return nil, false
	}
	return out, true
}

func (s *pgProspectiveState) resolvePartitionChild(target *spec.PGDestructiveTableTarget) (pgTableKey, bool) {
	if target == nil || target.CatalogQualified || target.Table.Name == "" {
		return pgTableKey{}, false
	}
	schema := s.effectiveSchema(target.Table.Schema)
	if isPGTempSchema(schema) || s.isUnqualifiedAmbiguous(target.Table.Schema, target.Table.Name) {
		return pgTableKey{}, false
	}
	return pgTableKey{schema: schema, table: target.Table.Name}, true
}

func (s *pgProspectiveState) advanceAlterTable(statement spec.Statement, ddl *spec.DDL) {
	if len(ddl.Alter) == 0 {
		return
	}
	addColumnSkipped := s.advanceAlterColumns(ddl)
	hasRenameOrSetSchema := false
	hasPartitionChange := false
	for _, alter := range ddl.Alter {
		switch alter.Action {
		case "add_column", "add_constraint":
			if addColumnSkipped {
				continue
			}
			if fk := alter.PGForeignKey; fk != nil {
				s.markReferencedColumnDepRisk(fk.Reference.Schema, fk.Reference.Name, fk.ReferenceCatalogQualified)
			} else if alter.Action == "add_constraint" && alter.Options["constraint_type"] == "foreign_key" {
				s.allColumnDepRisk = true
			}
		case "rename_table", "set_schema":
			hasRenameOrSetSchema = true
		case "attach_partition", "detach_partition":
			hasPartitionChange = true
		case "add_inherit":
			s.invalidateColumnProofByName(alter.Name)
		}
	}
	if !hasRenameOrSetSchema && !hasPartitionChange {
		return
	}
	if ddl.PGTableCatalogQualified || ddl.PGTableTemporary {
		return
	}
	if ddl.Table == nil || ddl.Table.Name == "" {
		s.contaminateAll()
		return
	}
	rawSchema := ddl.Table.Schema
	effectiveSchema := s.effectiveSchema(rawSchema)
	if isPGTempSchema(effectiveSchema) {
		for _, alter := range ddl.Alter {
			if alter.Action == "rename_table" {
				if newName := alter.Options["new_name"]; newName != "" {
					s.tempShadowed[newName] = true
				}
			}
		}
		return
	}
	if s.isUnqualifiedAmbiguous(rawSchema, ddl.Table.Name) {
		if hasRenameOrSetSchema {
			for _, alter := range ddl.Alter {
				switch alter.Action {
				case "rename_table":
					if newName := alter.Options["new_name"]; newName != "" && s.tempShadowed[ddl.Table.Name] {
						s.tempShadowed[newName] = true
					}
				case "set_schema":
					if newSchema := alter.Options["new_schema"]; newSchema != "" {
						if isPGTempSchema(newSchema) {
							s.tempShadowed[ddl.Table.Name] = true
						} else if s.searchPathUncertain {
							s.markRelationUnknown(pgTableKey{schema: newSchema, table: ddl.Table.Name})
						}
					}
				}
			}
		}
		return
	}

	source := pgTableKey{schema: effectiveSchema, table: ddl.Table.Name}
	if hasPartitionChange && !hasRenameOrSetSchema {
		if s.effectivePreState(source) == pgProspectiveAbsent {
			return
		}
		for _, alter := range ddl.Alter {
			switch alter.Action {
			case "attach_partition":
				s.partitionedRoots[source] = true
				delete(s.ordinaryTables, source)
				if childKey, ok := s.resolvePartitionChild(alter.PGPartitionTarget); ok {
					s.addPartitionChild(source, childKey)
					s.invalidateColumnProof(childKey)
					delete(s.ordinaryTables, childKey)
				} else {
					s.rootHasUnknownChildren[source] = true
					s.invalidateColumnProofByName(alter.Name)
				}
			case "detach_partition":
				if childKey, ok := s.resolvePartitionChild(alter.PGPartitionTarget); ok {
					s.removePartitionChild(source, childKey)
				}
			}
		}
		return
	}

	if len(ddl.Alter) > 1 {
		s.markRelationUnknown(source)
		for _, alter := range ddl.Alter {
			switch alter.Action {
			case "rename_table":
				if newName := alter.Options["new_name"]; newName != "" {
					s.markRelationUnknown(pgTableKey{schema: effectiveSchema, table: newName})
				}
			case "set_schema":
				if newSchema := alter.Options["new_schema"]; newSchema != "" {
					if isPGTempSchema(newSchema) {
						s.tempShadowed[ddl.Table.Name] = true
					} else {
						s.markRelationUnknown(pgTableKey{schema: newSchema, table: ddl.Table.Name})
					}
				}
			}
		}
		return
	}

	alter := ddl.Alter[0]
	switch alter.Action {
	case "rename_table":
		newName := alter.Options["new_name"]
		if newName == "" {
			s.contaminateAll()
			return
		}
		if ddl.Table.Name == newName {
			return
		}
		if pgTableNamespaceRefused(statement, source, "rename_table", newName) {
			return
		}
		s.applyTableMove(source, pgTableKey{schema: effectiveSchema, table: newName}, ddl.PGTableIfExists)

	case "set_schema":
		newSchema := alter.Options["new_schema"]
		if newSchema == "" {
			s.contaminateAll()
			return
		}
		if pgTableNamespaceRefused(statement, source, "set_schema", newSchema) {
			return
		}
		if isPGTempSchema(newSchema) {
			s.tempShadowed[ddl.Table.Name] = true
			s.markRelationUnknown(source)
			return
		}
		if effectiveSchema == newSchema {
			return
		}
		s.applyTableMove(source, pgTableKey{schema: newSchema, table: ddl.Table.Name}, ddl.PGTableIfExists)
	}
}

func pgTableNamespaceRefused(statement spec.Statement, source pgTableKey, action, destination string) bool {
	if statement.Metadata == nil || statement.Metadata.PGTableNamespace == nil {
		return false
	}
	ns := statement.Metadata.PGTableNamespace
	if ns.Schema != source.schema || ns.Table != source.table || ns.Action != action || ns.Destination != destination {
		return false
	}
	if !ns.SchemaExists || ns.RelationConflict || ns.RowTypeConflict || ns.ArrayTypeConflict || ns.IndexConflict || ns.OwnedSequenceConflict {
		return true
	}
	return ns.SourceKindKnown && ns.SourceKind != "r" && ns.SourceKind != "p"
}

func (s *pgProspectiveState) applyTableMove(source, dest pgTableKey, ifExists bool) {
	preSource := s.effectivePreState(source)
	preDest := s.effectivePreState(dest)
	if ifExists {
		switch {
		case preSource == pgProspectiveAbsent:
			return
		case preSource == pgProspectivePresent && (preDest == pgProspectiveAbsent || preDest == pgProspectiveUntracked):
			s.entries[source] = pgProspectiveAbsent
			s.entries[dest] = pgProspectivePresent
			s.moveTableMeta(source, dest)
		default:
			s.markRelationUnknown(source)
			s.markRelationUnknown(dest)
		}
		return
	}
	if preSource == pgProspectiveAbsent || preSource == pgProspectiveUnknown ||
		preDest == pgProspectivePresent || preDest == pgProspectiveUnknown {
		s.markRelationUnknown(source)
		s.markRelationUnknown(dest)
		return
	}
	s.entries[source] = pgProspectiveAbsent
	s.entries[dest] = pgProspectivePresent
	s.moveTableMeta(source, dest)
}

func (s *pgProspectiveState) moveTableMeta(source, dest pgTableKey) {
	// Capture pre-batch relation kind before mutating source metadata.
	preBatchRoot := false
	preBatchOrdinary := false
	if !s.ordinaryTables[source] && !s.partitionedRoots[source] {
		if snap := s.snapshotFor(source); snap != nil && snap.Exists {
			if snap.PGRelation.Kind == "p" || snap.PGRelation.PersistentPartitionRoot || (snap.Partitioned != nil && *snap.Partitioned) {
				preBatchRoot = true
			} else if snap.PGRelation.Kind == "r" {
				preBatchOrdinary = true
			}
		}
	}

	s.clearTableMeta(dest)
	if columns, ok := s.prospectiveColumns[source]; ok {
		s.prospectiveColumns[dest] = columns
		delete(s.prospectiveColumns, source)
	}
	if s.columnDepRisk[source] {
		s.columnDepRisk[dest] = true
		delete(s.columnDepRisk, source)
	}
	if s.partitionedRoots[source] || preBatchRoot {
		s.partitionedRoots[dest] = true
		delete(s.partitionedRoots, source)
	}
	if s.batchCreatedRoots[source] {
		s.batchCreatedRoots[dest] = true
		delete(s.batchCreatedRoots, source)
	}
	if children, ok := s.partitionsOf[source]; ok {
		s.partitionsOf[dest] = children
		delete(s.partitionsOf, source)
	}
	if s.rootHasUnknownChildren[source] {
		s.rootHasUnknownChildren[dest] = true
		delete(s.rootHasUnknownChildren, source)
	}
	if s.ordinaryTables[source] || preBatchOrdinary {
		s.ordinaryTables[dest] = true
		delete(s.ordinaryTables, source)
	}
	if s.truncatedTables[source] {
		s.truncatedTables[dest] = true
		delete(s.truncatedTables, source)
	}
	for _, children := range s.partitionsOf {
		if knownLeaf, ok := children[source]; ok {
			delete(children, source)
			children[dest] = knownLeaf
		}
	}
}

func (s *pgProspectiveState) advanceDropSchema(ddl *spec.DDL) {
	if ddl.Options["cascade"] == "true" {
		s.contaminateAll()
		return
	}
	if len(ddl.PGDropSchemas) > 0 {
		for _, schema := range ddl.PGDropSchemas {
			if schema == "" {
				s.contaminateAll()
				return
			}
			s.invalidateSchema(schema)
		}
		return
	}
	if ddl.ObjectName == "" {
		s.contaminateAll()
		return
	}
	s.invalidateSchema(ddl.ObjectName)
}

func (s *pgProspectiveState) advanceAlterSchema(ddl *spec.DDL) {
	switch ddl.Options["action"] {
	case "set_owner":
		return
	case "rename":
		oldSchema := ddl.ObjectName
		newSchema := ddl.Options["new_name"]
		if oldSchema == "" || newSchema == "" {
			s.contaminateAll()
			return
		}
		s.invalidateSchema(oldSchema)
		s.invalidateSchema(newSchema)
	default:
		s.contaminateAll()
	}
}

func (s *pgProspectiveState) advanceRelationDDL(ddl *spec.DDL) {
	switch ddl.Operation {
	case spec.DDLOperationCreateView:
		if ddl.PGTableCatalogQualified {
			return
		}
		name := ddl.ObjectName
		rawSchema := ""
		if ddl.Table != nil {
			if name == "" {
				name = ddl.Table.Name
			}
			rawSchema = ddl.Table.Schema
		}
		if name == "" {
			s.contaminateAll()
			return
		}
		if ddl.Options["temporary"] == "true" {
			if rawSchema == "" || isPGTempSchema(rawSchema) {
				s.tempShadowed[name] = true
			}
			return
		}
		if ddl.Table == nil {
			s.invalidateName(name)
			return
		}
		schema := s.effectiveSchema(rawSchema)
		if isPGTempSchema(schema) {
			s.tempShadowed[name] = true
			return
		}
		if s.isUnqualifiedAmbiguous(rawSchema, name) {
			return
		}
		s.markRelationUnknown(pgTableKey{schema: schema, table: name})

	case spec.DDLOperationDropView:
		if ddl.Options["cascade"] == "true" {
			s.contaminateAll()
			return
		}
		var targets []spec.PGDestructiveTableTarget
		switch {
		case len(ddl.PGDropViewTargets) > 0:
			targets = ddl.PGDropViewTargets
		case ddl.PGDropViewTarget != nil:
			targets = []spec.PGDestructiveTableTarget{*ddl.PGDropViewTarget}
		default:
			for _, tbl := range ddl.TableTargets() {
				targets = append(targets, spec.PGDestructiveTableTarget{Table: tbl, CatalogQualified: ddl.PGTableCatalogQualified})
			}
		}
		if len(targets) == 0 {
			s.invalidateName(ddl.ObjectName)
			return
		}
		for _, target := range targets {
			if target.Table.Name == "" {
				s.contaminateAll()
				return
			}
			if target.CatalogQualified {
				continue
			}
			schema := s.effectiveSchema(target.Table.Schema)
			if isPGTempSchema(schema) || s.isUnqualifiedAmbiguous(target.Table.Schema, target.Table.Name) {
				continue
			}
			s.markRelationUnknown(pgTableKey{schema: schema, table: target.Table.Name})
		}

	case spec.DDLOperationAlterView, spec.DDLOperationAlterMaterializedView:
		var rawSchema, name string
		var catQual, hasSchema bool
		switch {
		case ddl.PGViewNamespaceSource != nil:
			rawSchema = ddl.PGViewNamespaceSource.Schema
			name = ddl.PGViewNamespaceSource.Name
			catQual = ddl.PGViewNamespaceSource.CatalogQualified
			hasSchema = true
		case ddl.Table != nil:
			rawSchema = ddl.Table.Schema
			name = ddl.Table.Name
			catQual = ddl.PGTableCatalogQualified
			hasSchema = true
		default:
			name = ddl.ObjectName
			catQual = ddl.PGTableCatalogQualified
		}
		if catQual {
			return
		}
		if name == "" {
			s.contaminateAll()
			return
		}
		switch ddl.Options["action"] {
		case "rename_view", "rename":
			newName := ddl.Options["new_name"]
			if newName == "" {
				s.contaminateAll()
				return
			}
			s.invalidateRenamedRelation(rawSchema, name, newName, hasSchema)
		case "set_schema":
			newSchema := ddl.Options["new_schema"]
			if newSchema == "" {
				s.contaminateAll()
				return
			}
			s.invalidateMovedRelation(rawSchema, name, newSchema, hasSchema)
		}

	case spec.DDLOperationCreateMaterializedView:
		s.invalidateName(ddl.ObjectName)

	case spec.DDLOperationCreateForeignTable:
		s.invalidateName(ddl.ObjectName)
		if ddl.PGCreateInheritance != nil {
			s.invalidateInheritanceParents(ddl.PGCreateInheritance.Parents)
		}

	case spec.DDLOperationDropMaterializedView, spec.DDLOperationDropForeignTable, spec.DDLOperationDropSequence:
		if ddl.Options["cascade"] == "true" {
			s.contaminateAll()
			return
		}
		if len(ddl.PGDropRelations) > 0 {
			s.invalidateDropRelationTargets(ddl.PGDropRelations)
			return
		}
		s.invalidateName(ddl.ObjectName)

	case spec.DDLOperationAlterForeignTable:
		if fc := ddl.PGForeignTableChange; fc != nil {
			if fc.Target.CatalogQualified {
				return
			}
			if fc.Target.Table.Name == "" {
				s.contaminateAll()
				return
			}
			switch fc.Action {
			case "rename":
				if fc.Destination == "" {
					s.contaminateAll()
					return
				}
				s.invalidateRenamedRelation(fc.Target.Table.Schema, fc.Target.Table.Name, fc.Destination, true)
			case "set_schema":
				if fc.Destination == "" {
					s.contaminateAll()
					return
				}
				s.invalidateMovedRelation(fc.Target.Table.Schema, fc.Target.Table.Name, fc.Destination, true)
			}
			return
		}
		switch ddl.Options["action"] {
		case "rename":
			newName := ddl.Options["new_name"]
			if ddl.ObjectName == "" || newName == "" {
				s.contaminateAll()
				return
			}
			s.invalidateRenamedRelation("", ddl.ObjectName, newName, false)
		case "set_schema":
			newSchema := ddl.Options["new_schema"]
			if ddl.ObjectName == "" || newSchema == "" {
				s.contaminateAll()
				return
			}
			s.invalidateMovedRelation("", ddl.ObjectName, newSchema, false)
		}

	case spec.DDLOperationCreateSequence:
		if sc := ddl.PGSequenceChange; sc != nil {
			if sc.Target.CatalogQualified {
				return
			}
			if sc.Target.Table.Name == "" {
				s.contaminateAll()
				return
			}
			if sc.Persistence == "t" {
				if sc.Target.Table.Schema == "" || isPGTempSchema(sc.Target.Table.Schema) {
					s.tempShadowed[sc.Target.Table.Name] = true
				}
				return
			}
			schema := s.effectiveSchema(sc.Target.Table.Schema)
			if isPGTempSchema(schema) {
				s.tempShadowed[sc.Target.Table.Name] = true
				return
			}
			if s.isUnqualifiedAmbiguous(sc.Target.Table.Schema, sc.Target.Table.Name) {
				return
			}
			s.markRelationUnknown(pgTableKey{schema: schema, table: sc.Target.Table.Name})
			return
		}
		s.invalidateName(ddl.ObjectName)

	case spec.DDLOperationAlterSequence:
		if sc := ddl.PGSequenceChange; sc != nil {
			if sc.Target.CatalogQualified {
				return
			}
			if sc.Target.Table.Name == "" {
				s.contaminateAll()
				return
			}
			if sc.RenameTo != "" {
				s.invalidateRenamedRelation(sc.Target.Table.Schema, sc.Target.Table.Name, sc.RenameTo, true)
			} else if sc.MoveTo != "" {
				s.invalidateMovedRelation(sc.Target.Table.Schema, sc.Target.Table.Name, sc.MoveTo, true)
			}
			return
		}
		switch ddl.Options["action"] {
		case "rename":
			newName := ddl.Options["new_name"]
			if ddl.ObjectName == "" || newName == "" {
				s.contaminateAll()
				return
			}
			s.invalidateRenamedRelation("", ddl.ObjectName, newName, false)
		case "set_schema":
			newSchema := ddl.Options["new_schema"]
			if ddl.ObjectName == "" || newSchema == "" {
				s.contaminateAll()
				return
			}
			s.invalidateMovedRelation("", ddl.ObjectName, newSchema, false)
		}

	case spec.DDLOperationCreateIndex:
		if ddl.PGTableCatalogQualified || len(ddl.Indexes) == 0 || ddl.Indexes[0].Name == "" {
			return
		}
		idxName := ddl.Indexes[0].Name
		if ddl.Table != nil {
			if ddl.Table.Name == idxName {
				return
			}
			schema := s.effectiveSchema(ddl.Table.Schema)
			if isPGTempSchema(schema) || s.isUnqualifiedAmbiguous(ddl.Table.Schema, ddl.Table.Name) {
				return
			}
			s.markRelationUnknown(pgTableKey{schema: schema, table: idxName})
			return
		}
		s.invalidateName(idxName)

	case spec.DDLOperationDropIndex:
		if ddl.PGDropCascade || ddl.Options["cascade"] == "true" {
			s.contaminateAll()
			return
		}
		for _, alter := range ddl.Alter {
			if alter.Options["cascade"] == "true" {
				s.contaminateAll()
				return
			}
		}
		if len(ddl.PGDropRelations) > 0 {
			s.invalidateDropRelationTargets(ddl.PGDropRelations)
			return
		}
		if ddl.PGTableCatalogQualified {
			return
		}
		var idxName, rawSchema string
		hasSchema := false
		if len(ddl.Alter) > 0 {
			idxName = ddl.Alter[0].Name
			rawSchema = ddl.Alter[0].Options["schema"]
			hasSchema = true
		} else {
			idxName = ddl.ObjectName
			if ddl.Table != nil {
				rawSchema = ddl.Table.Schema
				hasSchema = true
			}
		}
		if idxName == "" {
			s.contaminateAll()
			return
		}
		if !hasSchema {
			s.invalidateName(idxName)
			return
		}
		schema := s.effectiveSchema(rawSchema)
		if isPGTempSchema(schema) || s.isUnqualifiedAmbiguous(rawSchema, idxName) {
			return
		}
		s.markRelationUnknown(pgTableKey{schema: schema, table: idxName})

	case spec.DDLOperationAlterIndex:
		if dst := ddl.PGIndexDestination; dst != nil && dst.Action == "rename" {
			if dst.Source.CatalogQualified {
				return
			}
			if dst.Source.Table.Name == "" || dst.Destination == "" {
				s.contaminateAll()
				return
			}
			s.invalidateRenamedRelation(dst.Source.Table.Schema, dst.Source.Table.Name, dst.Destination, true)
		}
	}
}

func (s *pgProspectiveState) invalidateRenamedRelation(rawSchema, oldName, newName string, hasSchema bool) {
	if !hasSchema {
		s.invalidateName(oldName)
		s.invalidateName(newName)
		return
	}
	schema := s.effectiveSchema(rawSchema)
	if isPGTempSchema(schema) {
		s.tempShadowed[newName] = true
		return
	}
	if s.isUnqualifiedAmbiguous(rawSchema, oldName) {
		if s.tempShadowed[oldName] {
			s.tempShadowed[newName] = true
		}
		return
	}
	s.markRelationUnknown(pgTableKey{schema: schema, table: oldName})
	s.markRelationUnknown(pgTableKey{schema: schema, table: newName})
}

func (s *pgProspectiveState) invalidateMovedRelation(rawSchema, name, newSchema string, hasSchema bool) {
	if isPGTempSchema(newSchema) {
		s.tempShadowed[name] = true
		if !hasSchema {
			s.invalidateName(name)
			return
		}
		schema := s.effectiveSchema(rawSchema)
		if !isPGTempSchema(schema) && !s.isUnqualifiedAmbiguous(rawSchema, name) {
			s.markRelationUnknown(pgTableKey{schema: schema, table: name})
		}
		return
	}
	if !hasSchema {
		s.invalidateName(name)
		s.markRelationUnknown(pgTableKey{schema: newSchema, table: name})
		return
	}
	schema := s.effectiveSchema(rawSchema)
	if isPGTempSchema(schema) {
		return
	}
	if s.isUnqualifiedAmbiguous(rawSchema, name) {
		if s.searchPathUncertain {
			s.markRelationUnknown(pgTableKey{schema: newSchema, table: name})
		}
		return
	}
	s.markRelationUnknown(pgTableKey{schema: schema, table: name})
	s.markRelationUnknown(pgTableKey{schema: newSchema, table: name})
}

func (s *pgProspectiveState) invalidateDropRelationTargets(targets []spec.PGDestructiveTableTarget) {
	for _, target := range targets {
		if target.Table.Name == "" {
			s.contaminateAll()
			return
		}
		if target.CatalogQualified {
			continue
		}
		schema := s.effectiveSchema(target.Table.Schema)
		if isPGTempSchema(schema) || s.isUnqualifiedAmbiguous(target.Table.Schema, target.Table.Name) {
			continue
		}
		s.markRelationUnknown(pgTableKey{schema: schema, table: target.Table.Name})
	}
}
