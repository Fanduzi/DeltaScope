package audit

import (
	"context"
	"fmt"
	"strings"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

// applyCreateTable publishes the namespace-aware create outcome. The
// destination binds by scope: LOCAL TEMPORARY lands in the session
// namespace (where a same-named catalog object is left untouched), plain
// and GLOBAL TEMPORARY creates land in the persistent catalog (a temp
// shadow does not occupy the catalog name — the persistent create
// succeeds under it, probed on all four anchors). The outcome matrix:
//
//   - vendor refusal — GLOBAL TEMPORARY on MySQL, ON COMMIT PRESERVE ROWS
//     on TiDB: the statement never executes, pre-state stands.
//   - proven refusal — bound destination proven-present without
//     IF NOT EXISTS (1050): pre-state stands, never an invalidate.
//   - conditional no-op — bound destination proven-present under
//     IF NOT EXISTS: the fact stands exactly as bound.
//   - proven/conditional create — absent or unvouched destination: LIKE
//     copies the source's member shape (a proven-absent source refuses
//     the whole statement, 1146, and the destination stands; an
//     unvouched source keeps the destination conditional-incomplete);
//     CTAS publishes the declared column prefix plus ColumnsTailUnknown
//     (select-derived members are never inferred); a plain/conditional
//     create derives the declared shape — IF NOT EXISTS on an unvouched
//     destination can only prove existence, so it lands
//     present-incomplete.
//
// LIKE/CTAS source bindings are temp-first: a TiDB local-temp LIKE
// source is a proven 8006 refusal that keeps the destination's
// pre-state.
func (s *batchState) applyCreateTable(ctx context.Context, statement spec.Statement) error {
	ddl := statement.DDL
	targets := ddl.TableTargets()
	if len(targets) == 0 || ddl.Table == nil {
		return nil
	}
	if temporaryClauseVendorRefused(s.dialect, ddl) {
		setPlacementMutationOutcome(statement, spec.PlacementRefused)
		return nil
	}
	dest := targets[0]
	key := s.keyFor(s.schema, dest)
	displaySchema, displayTable := s.effectiveSchema(s.schema, dest), dest.Name
	ifNotExists := ddl.Options["if_not_exists"] == "true"
	tempDest := ddl.TemporaryScope == spec.TemporaryScopeLocal
	dstMap := s.entries
	if tempDest {
		dstMap = s.tempEntries
	}
	// Placement bindings share the create's atomic fate (probed 8239):
	// a proven refusal anywhere — including a later member def — refuses
	// before any unproven invalidation gate can erase the precise
	// pre-state, and a provably-invalid declared scheme is the same
	// recognized refusal (T20-R4).
	facts := s.placementFacts(statement)
	bindingOutcome := spec.PlacementApplied
	if facts != nil {
		bindingOutcome = facts.Outcome
	}
	// An unproven mutation may still have bound named policies — mark
	// every candidate's reference set non-exhaustive so a later DROP
	// cannot read a stale proven-empty arm (T20-R4).
	finish := func(outcome spec.PlacementOutcome, needed ...string) {
		setPlacementMutationOutcome(statement, outcome, needed...)
		if outcome == spec.PlacementUnproven {
			s.placementMayAddBindingRefs(facts)
		}
	}
	if bindingOutcome == spec.PlacementRefused {
		setPlacementMutationOutcome(statement, spec.PlacementRefused)
		return nil
	}
	if ddl.HasPartition &&
		partitionSchemeOutcome(ddl.PartitionType, ddl.PartitionDefs, ddl.PartitionCount) == partitionOutcomeRefused {
		setPlacementMutationOutcome(statement, spec.PlacementRefused)
		return nil
	}
	if !createAspectAdmissible(s.dialect, statement) {
		s.invalidateBoundKey(key, destNamespace(tempDest))
		finish(spec.PlacementUnproven)
		return nil
	}
	switch createTTLStatementOutcome(s.dialect, ddl) {
	case ttlCreateRefused:
		finish(spec.PlacementRefused)
		return nil
	case ttlCreateUnproven:
		s.invalidateBoundKey(key, destNamespace(tempDest))
		finish(spec.PlacementUnproven)
		return nil
	}
	// A provably-absent schema refuses every create under it (1049): the
	// destination keeps its proven pre-state instead of publishing a shape
	// the engine never built.
	if s.schemaStateForTarget(key.schema) == schemaAbsent {
		finish(spec.PlacementRefused)
		return nil
	}
	var entry *batchTableEntry
	if tempDest {
		// The temp slot is session-local: never-touched is provably empty.
		entry = s.tempEntries[key]
	} else {
		var err error
		entry, err = s.resolve(ctx, key, displaySchema, displayTable)
		if err != nil {
			return err
		}
	}
	entryState := boundEntryState(destNamespace(tempDest), entry)
	// A proven-present destination settles the statement before any
	// premise engages: IF NOT EXISTS no-ops, a bare create refuses 1050 —
	// either way the bound fact stands. An unvouched temp slot stays
	// tombstoned (the session slot cannot be recovered conservatively).
	if entryState == tablePresent {
		finish(spec.PlacementRefused)
		return nil
	}
	// TiDB AUTO_RANDOM declarations share the statement's atomic fate:
	// a statically-proven invalid clause refuses before the create lands
	// (upstream setTableAutoRandomBits precedes the DDL job), so the
	// destination keeps its pre-state; an undecidable clustered premise
	// means the statement may never have landed — the bound fact
	// invalidates rather than publishing a shape.
	if s.dialect == spec.DialectTiDB {
		undecidableCreate := func() {
			if tempDest {
				s.invalidateTempKey(key)
			} else {
				s.invalidateKey(key)
			}
			finish(spec.PlacementUnproven)
		}
		switch autoRandomCreateOutcome(ddl, s.tidbClusteredMode(), s.tidbAlterPrimaryKey()) {
		case autoRandomCreateRefused:
			finish(spec.PlacementRefused)
			return nil
		case autoRandomCreateUndecidable:
			undecidableCreate()
			return nil
		}
		// Create-time table options share the same atomic fate — the
		// declared option verdicts (handleTableOptions) run before the
		// create lands, so a proven refusal keeps the pre-state and an
		// unprovable clustered premise invalidates rather than guessing.
		switch verdict, _ := spec.CreateTableOptionOutcome(s.dialect, ddl, s.tidbClusteredMode(), s.tidbAlterPrimaryKey()); verdict {
		case spec.AutoRandomRefused:
			finish(spec.PlacementRefused)
			return nil
		case spec.AutoRandomUndecidable:
			undecidableCreate()
			return nil
		}
	}
	if s.schemaStateForTarget(key.schema) == schemaUnknown {
		s.invalidateBoundKey(key, destNamespace(tempDest))
		finish(spec.PlacementUnproven, "schema.existence")
		return nil
	}
	if tempDest {
		if entryState == tableUnknown {
			finish(spec.PlacementUnproven)
			return nil
		}
		// Temp destinations cannot carry foreign keys or partitions
		// natively — declaring either makes the create's landing
		// undecidable, so the slot stays unvouched rather than publishing
		// a shape the engine may have refused.
		if hasDeclaredForeignKey(ddl) || ddl.HasPartition {
			s.invalidateTempKey(key)
			finish(spec.PlacementUnproven)
			return nil
		}
		shape, outcome, err := s.createDestShape(ctx, statement, displaySchema, displayTable)
		if err != nil {
			return err
		}
		switch outcome {
		case createShapeRefused:
			finish(spec.PlacementRefused)
			return nil
		case createShapeUnproven:
			s.invalidateTempKey(key)
			finish(spec.PlacementUnproven)
			return nil
		}
		finish(spec.PlacementApplied)
		dstMap[key] = &batchTableEntry{state: tablePresent, shape: shape, displaySchema: displaySchema, displayTable: displayTable}
		return nil
	}
	// Persistent destination: an unvouched pre-state stays conditional —
	// the outcome matrix below decides per source premise, mirroring the
	// plain-create doctrine (unknown + plain create derives the shape;
	// unknown + IF NOT EXISTS proves existence only).
	// Declared foreign keys carry the same landing premise an ALTER-side
	// add does, decided against the pre-state. A proven refusal fails the
	// statement before the table lands (the entry is provably unchanged);
	// an unprovable premise cannot publish the declared shape because the
	// statement may never have landed.
	if entryState == tableAbsent || entryState == tableUnknown {
		refused, decided, err := s.createTableForeignKeyPremise(ctx, key, displaySchema, displayTable, ddl)
		if err != nil {
			return err
		}
		if !decided {
			s.invalidateKey(key)
			finish(spec.PlacementUnproven)
			return nil
		}
		if refused {
			finish(spec.PlacementRefused)
			return nil
		}
	}
	// A declared CHECK carrying an authored enforcement clause is a proven
	// syntax refusal on MySQL's parse-and-ignore arm (5.7 answers 1064, not
	// silent drop) — the statement fails atomically and the entry keeps its
	// pre-state.
	arm := s.checkArmFor()
	for _, member := range ddl.Constraints {
		if spec.CheckExplicitClauseRefused(s.dialect, arm, member) {
			finish(spec.PlacementRefused)
			return nil
		}
		if member.Type == "check" && member.EnforcedUnproven &&
			s.dialect == spec.DialectMySQL && arm == spec.CheckArmIgnored {
			// The authored clause could not be attributed: the statement may
			// have refused 1064 or landed the table — existence is
			// undecidable, so the entry is unvouched rather than published.
			s.invalidateKey(key)
			finish(spec.PlacementUnproven)
			return nil
		}
	}
	// A provably-invalid declared partition scheme refuses the whole
	// statement natively — the same judgment ALTER PARTITION BY consumes
	// gates the publish here; an unproven scheme unvouches the target.
	if entryState == tableAbsent || entryState == tableUnknown {
		if ddl.HasPartition {
			switch partitionSchemeOutcome(ddl.PartitionType, ddl.PartitionDefs, ddl.PartitionCount) {
			case partitionOutcomeRefused:
				finish(spec.PlacementRefused)
				return nil
			case partitionOutcomeUnproven:
				s.invalidateKey(key)
				finish(spec.PlacementUnproven, "statement.partition_defs")
				return nil
			}
		}
	}
	// A declared placement binding shares the create's atomic fate (probed
	// v8.5.0: a missing policy refuses the whole CREATE, 8239). Refusals
	// already returned above; only the unproven premise reaches this
	// deferred gate, leaving the destination unvouched rather than
	// guessing either arm (T20/#99, T20-R4).
	if s.dialect != spec.DialectTiDB {
		// MySQL's shared parser accepts the clause but the engine refuses
		// it (1064 vendor boundary) — the create never executes.
		if ddl.PlacementBinding != nil {
			finish(spec.PlacementRefused)
			return nil
		}
	} else if bindingOutcome == spec.PlacementUnproven {
		s.invalidateBoundKey(key, destNamespace(tempDest))
		finish(spec.PlacementUnproven, "placement_policy.catalog")
		return nil
	}
	shape, outcome, err := s.createDestShape(ctx, statement, displaySchema, displayTable)
	if err != nil {
		return err
	}
	switch outcome {
	case createShapeRefused:
		finish(spec.PlacementRefused)
		return nil
	case createShapeUnproven:
		// A withheld member set can still carry conditional existence:
		// IF NOT EXISTS on an unvouched destination proves presence only;
		// a LIKE/CTAS whose source premise stayed unproven leaves the
		// destination tombstoned — the create may never have run.
		finish(spec.PlacementUnproven)
		if ifNotExists && !ddl.HasReferTable && !ddl.HasSelect {
			s.entries[key] = presentIncompleteEntry(displaySchema, displayTable)
			return nil
		}
		s.invalidateKey(key)
		return nil
	}
	if ifNotExists && entryState == tableUnknown {
		// IF NOT EXISTS on an unvouched destination can only prove
		// existence — either the pre-existing table stood or the create
		// landed; the member set differs between those outcomes.
		finish(spec.PlacementUnproven)
		s.entries[key] = presentIncompleteEntry(displaySchema, displayTable)
		return nil
	}
	if s.dialect == spec.DialectTiDB {
		if ddl.PlacementBinding != nil {
			binding := *ddl.PlacementBinding
			ref := placementTableRef(displaySchema, displayTable)
			if !binding.Default && shape != nil {
				shape.PlacementPolicy = binding.Policy
				shape.PlacementPolicyKnown = true
				s.placementAddRef(binding.Policy, ref)
			}
		} else if shape != nil {
			// A proven schema binding stamps its policy onto the new
			// table's catalog row (probed v8.5.0); the stamp is a real
			// bound reference — it survives a later schema =DEFAULT and
			// still refuses the policy drop (8241) (T20-R1/#99).
			if policy, ok := s.schemaBoundPlacementPolicy(displaySchema); ok {
				shape.PlacementPolicy = policy
				shape.PlacementPolicyKnown = true
				s.placementAddRef(policy, placementTableRef(displaySchema, displayTable))
			}
		}
	}
	// Member-level placement declarations publish with the same create —
	// proven binds land, refused premises already refused the statement.
	// Omitted and DEFAULT members carry a known-empty explicit override;
	// they inherit the table binding effectively without a fabricated
	// reference (T20-R4).
	if shape != nil {
		if len(ddl.PartitionDefs) > 0 && shape.PartitionPlacements == nil {
			shape.PartitionPlacements = map[string]string{}
		}
		for _, def := range ddl.PartitionDefs {
			shape.PartitionPlacements[strings.ToLower(def.Name)] = ""
		}
		if facts != nil {
			for _, item := range facts.Bindings {
				target := item.Target
				if target.ActionIndex != -1 || target.Source != "member_definition" ||
					target.TargetKind != "partition" || item.Outcome != spec.PlacementApplied {
					continue
				}
				name := strings.ToLower(target.Partition)
				if !target.Binding.Default {
					shape.PartitionPlacements[name] = target.Binding.Policy
					s.placementAddRef(target.Binding.Policy, placementPartitionRef(displaySchema, displayTable, name))
				}
			}
		}
	}
	finish(spec.PlacementApplied)
	s.entries[key] = &batchTableEntry{
		state:         tablePresent,
		shape:         shape,
		displaySchema: displaySchema,
		displayTable:  displayTable,
	}
	for i := range ddl.Constraints {
		member := &ddl.Constraints[i]
		if member.Type != "foreign_key" {
			continue
		}
		if err := s.recordInboundEdge(ctx, key, dest, *member); err != nil {
			return err
		}
	}
	return nil
}

// firstRenameTableAlter returns the ALTER-side rename_table action when
// the statement carries one, or nil.
func firstRenameTableAlter(ddl *spec.DDL) *spec.Alter {
	for i := range ddl.Alter {
		if ddl.Alter[i].Action == "rename_table" {
			return &ddl.Alter[i]
		}
	}
	return nil
}

// hasDeclaredForeignKeyAction reports whether any ALTER action declares a
// foreign-key constraint (add_constraint carrying a foreign_key member or
// the add_foreign_key action form).
func hasDeclaredForeignKeyAction(ddl *spec.DDL) bool {
	for i := range ddl.Alter {
		alter := &ddl.Alter[i]
		if alter.Action == "add_foreign_key" {
			return true
		}
		if alter.Action == "add_constraint" && alter.Constraint != nil && alter.Constraint.Type == "foreign_key" {
			return true
		}
	}
	return false
}

func destNamespace(tempDest bool) boundNamespace {
	if tempDest {
		return namespaceTemporary
	}
	return namespacePersistent
}

type createShapeOutcome int

const (
	createShapeDerived  createShapeOutcome = iota // publish the returned shape
	createShapeRefused                            // proven refusal — keep pre-state
	createShapeUnproven                           // undecidable — caller decides
)

// temporaryClauseVendorRefused reports the temporary-clause forms the
// target product provably refuses: GLOBAL TEMPORARY syntax on MySQL and
// ON COMMIT PRESERVE ROWS on TiDB (8200). The statement never executes —
// callers keep every pre-state. ON COMMIT is a create-time clause, so the
// TiDB preserve check only fires for CREATE — a DROP GLOBAL TEMPORARY
// has no attribute to refuse and is modeled.
func temporaryClauseVendorRefused(dialect spec.Dialect, ddl *spec.DDL) bool {
	if ddl.TemporaryScope != spec.TemporaryScopeGlobal {
		return false
	}
	if dialect == spec.DialectMySQL {
		return true
	}
	return dialect == spec.DialectTiDB && ddl.Operation == spec.DDLOperationCreateTable && !ddl.OnCommitDelete
}

// createAspectAdmissible reports whether every coverage aspect on the
// statement is either modeled or a proven vendor refusal this flow
// adjudicates itself (temporary-clause refusals keep pre-state; partition
// bound aspects are judged inside; the CTAS duplicate-key clause is a
// data-only modifier with no member-shape effect). Everything else is
// fail-closed.
func createAspectAdmissible(dialect spec.Dialect, statement spec.Statement) bool {
	ddl := statement.DDL
	if statement.Unsupported != nil || ddl.OmittedTargets != 0 {
		return false
	}
	for _, aspect := range statementCoverageAspects(dialect, statement) {
		if aspect.Reason == spec.UnsupportedVendorBoundaryReason && aspect.Metadata["aspect"] == "temporary" {
			continue
		}
		if aspect.Metadata["aspect"] == "partition_bound" {
			continue
		}
		if aspect.Metadata["aspect"] == "option" && strings.HasSuffix(aspect.Feature, ".on_duplicate") {
			continue
		}
		if aspect.Reason == spec.UnsupportedVendorBoundaryReason && aspect.Metadata["aspect"] == "ttl" {
			continue
		}
		return false
	}
	return true
}

// createDestShape derives the destination's post-shape. LIKE clones the
// bound source's member set; CTAS publishes the declared column prefix
// with ColumnsTailUnknown; a plain create derives the declared shape; a
// global temporary lands the same shape plus the GlobalTemporary marker.
// A proven-absent or refused source is createShapeRefused (keep
// pre-state); an unvouched source is createShapeUnproven.
func (s *batchState) createDestShape(ctx context.Context, statement spec.Statement, displaySchema, displayTable string) (*spec.TableSnapshot, createShapeOutcome, error) {
	ddl := statement.DDL
	if ddl.HasReferTable && ddl.ReferTable != nil {
		ns, entry, _, err := s.bindSource(ctx, *ddl.ReferTable)
		if err != nil {
			return nil, createShapeRefused, fmt.Errorf("load table snapshot for %s: %w", ddl.ReferTable.Name, err)
		}
		if ns == namespaceTemporary && s.dialect == spec.DialectTiDB {
			// TiDB refuses LIKE on a local-temporary source (8006) —
			// proven refusal, destination keeps pre-state.
			return nil, createShapeRefused, nil
		}
		if ns == namespaceAmbiguous {
			return nil, createShapeUnproven, nil
		}
		state := boundEntryState(ns, entry)
		switch state {
		case tableAbsent:
			// Missing LIKE source refuses the statement (1146).
			return nil, createShapeRefused, nil
		case tablePresent:
			shape := likeCopiedShape(entry.shape, displaySchema, displayTable)
			outcome := s.createTTLShapeOutcome(ddl, displaySchema, entry.shape)
			if outcome != createShapeDerived {
				return nil, outcome, nil
			}
			if len(ddl.TTL) > 0 {
				shape.TTLKnown = true
				shape.TTL = authoredTTLConfig(ddl)
			}
			return shape, createShapeDerived, nil
		default:
			return nil, createShapeUnproven, nil
		}
	}
	if ddl.HasSelect {
		for _, source := range ddl.SelectSources {
			ns, entry, _, err := s.bindSource(ctx, source)
			if err != nil {
				return nil, createShapeRefused, fmt.Errorf("load table snapshot for %s: %w", source.Name, err)
			}
			switch boundEntryState(ns, entry) {
			case tableAbsent:
				// A proven-missing select source refuses the statement
				// (1146) — the destination's pre-state stands.
				return nil, createShapeRefused, nil
			case tablePresent:
			default:
				return nil, createShapeUnproven, nil
			}
		}
		shape := ctasDeclaredShape(s.dialect, displaySchema, displayTable, ddl)
		if outcome := s.createTTLShapeOutcome(ddl, displaySchema, nil); outcome != createShapeDerived {
			return nil, outcome, nil
		}
		return shape, createShapeDerived, nil
	}
	shape := s.derivedCreateShape(displaySchema, displayTable, ddl)
	if ddl.TemporaryScope == spec.TemporaryScopeGlobal {
		shape.GlobalTemporary = true
		if shape.Options == nil {
			shape.Options = map[string]string{}
		}
		shape.Options["on_commit"] = "delete"
	}
	if outcome := s.createTTLShapeOutcome(ddl, displaySchema, nil); outcome != createShapeDerived {
		return nil, outcome, nil
	}
	return shape, createShapeDerived, nil
}

// createTTLShapeOutcome runs TiDB's post-TableInfo TTL gate only after the
// clause-shape check has admitted a modeled TTL member set. LIKE sources carry
// their own column/PK facts; CTAS and plain creates use the declared shape.
func (s *batchState) createTTLShapeOutcome(ddl *spec.DDL, effectiveSchema string, likeSource *spec.TableSnapshot) createShapeOutcome {
	if createTTLStatementOutcome(s.dialect, ddl) != ttlCreateApplied {
		return createShapeDerived
	}
	switch spec.TTLCreateOutcome(s.dialect, ddl, effectiveSchema, s.instanceFacts, likeSource) {
	case spec.TTLDefinitionApplied:
		return createShapeDerived
	case spec.TTLDefinitionRefused:
		return createShapeRefused
	default:
		return createShapeUnproven
	}
}

// likeCopiedShape projects the member set CREATE TABLE ... LIKE provably
// copies, per the mysql80 probe: columns (with generated definitions),
// indexes, primary key, check constraints (server-renamed → NameUnknown),
// partitioning and options — minus the auto_increment counter and any
// foreign_key constraint (an FK's implicit supporting index lands as a
// plain index; the constraint object does not copy). A nil source shape
// (present-incomplete) yields a present-incomplete destination.
func likeCopiedShape(source *spec.TableSnapshot, displaySchema, displayTable string) *spec.TableSnapshot {
	if source == nil {
		return nil
	}
	shape := cloneTableSnapshot(source)
	shape.Schema = displaySchema
	shape.Table = &spec.Table{Schema: displaySchema, Name: displayTable}
	kept := shape.Constraints[:0]
	for _, member := range shape.Constraints {
		switch member.Type {
		case "foreign_key":
			// Foreign keys do not copy; their implicit supporting index
			// members land as plain indexes in the clone's Indexes.
			continue
		case "check":
			// The engine renames CHECK objects to <dest>_chk_N — the
			// member lands but its stored name is unproven.
			member.NameUnknown = true
		}
		kept = append(kept, member)
	}
	shape.Constraints = kept
	if shape.Options != nil {
		delete(shape.Options, "auto_increment")
	}
	shape.ReferencedBy = []spec.Table{}
	shape.ReferencedByUnknown = false
	// LIKE does not prove that a TTL binding crosses to the destination —
	// leave the fact unobserved rather than resurrecting the source's config.
	shape.TTL = nil
	shape.TTLKnown = false
	return shape
}

// ctasDeclaredShape publishes the only provable member facts of a CTAS
// destination: the authored column definitions land as the column prefix
// and every select-appended member stays unproven — the select is never
// executed or result-inferred.
func ctasDeclaredShape(dialect spec.Dialect, displaySchema, displayTable string, ddl *spec.DDL) *spec.TableSnapshot {
	shape := &spec.TableSnapshot{
		Schema:             displaySchema,
		Table:              &spec.Table{Schema: displaySchema, Name: displayTable, Comment: ddl.Table.Comment},
		Exists:             true,
		RelationKind:       "table",
		Columns:            make([]spec.Column, 0, len(ddl.Columns)),
		ColumnsTailUnknown: true,
		Indexes:            []spec.Index{},
		Constraints:        []spec.Constraint{},
		ReferencedBy:       []spec.Table{},
		TTLKnown:           true,
	}
	for _, column := range ddl.Columns {
		shape.Columns = append(shape.Columns, cloneColumn(column))
	}
	if dialect == spec.DialectTiDB && createTTLStatementOutcome(dialect, ddl) == ttlCreateApplied {
		shape.TTL = authoredTTLConfig(ddl)
	}
	// Declared PK/index members on a CTAS are column-level attributes the
	// engine honors or ignores per the select's landing; the member truth
	// beyond the declared column prefix is unproven.
	shape.PrimaryKeyUnknown = len(ddl.Columns) > 0
	return shape
}

func hasDeclaredForeignKey(ddl *spec.DDL) bool {
	for _, member := range ddl.Constraints {
		if member.Type == "foreign_key" {
			return true
		}
	}
	return false
}

// derivedCreateShape derives the declared post-state and folds in each
// foreign key's implicit supporting index — CREATE and ALTER share the
// native derivation rule through publishForeignKeySupportingIndex, so a
// create-derived member leaves the same index facts an add would.
func (s *batchState) derivedCreateShape(displaySchema, displayTable string, ddl *spec.DDL) *spec.TableSnapshot {
	shape := derivedCreateShape(s.dialect, displaySchema, displayTable, ddl, s.tidbClusteredMode(), s.tidbAlterPrimaryKey())
	// CHECK members land only on enforcing arms: parse+ignore arms (MySQL
	// <8.0.16, TiDB flag OFF) store nothing, and an unobserved arm cannot
	// prove either direction — the declared members leave the collection
	// unvouched rather than fabricating presence or absence.
	switch s.checkArmFor() {
	case spec.CheckArmIgnored:
		kept := shape.Constraints[:0]
		for _, member := range shape.Constraints {
			if member.Type != "check" {
				kept = append(kept, member)
			}
		}
		shape.Constraints = kept
	case spec.CheckArmUnknown:
		hadCheck := false
		kept := shape.Constraints[:0]
		for _, member := range shape.Constraints {
			if member.Type == "check" {
				hadCheck = true
				continue
			}
			kept = append(kept, member)
		}
		shape.Constraints = kept
		if hadCheck {
			shape.ConstraintsUnknown = true
		}
	}
	for i := range shape.Constraints {
		member := &shape.Constraints[i]
		if member.Type != "foreign_key" {
			continue
		}
		authored := ""
		if !member.NameUnknown {
			authored = member.Name
		}
		s.publishForeignKeySupportingIndex(shape, *member, authored)
	}
	return shape
}

// autoRandomCreateOutcome is the statement-level aggregation of the
// shared AUTO_RANDOM verdict: any refused column refuses the whole
// CREATE (upstream validates before the job), any undecidable premise
// leaves the landing unproven, and only a fully applicable declaration
// keeps the normal publish path.
type autoRandomCreateOutcomeT int

const (
	autoRandomCreateOK autoRandomCreateOutcomeT = iota
	autoRandomCreateRefused
	autoRandomCreateUndecidable
)

func autoRandomCreateOutcome(ddl *spec.DDL, tidbClusteredMode *string, tidbAlterPK *bool) autoRandomCreateOutcomeT {
	outcome := autoRandomCreateOK
	for _, column := range ddl.Columns {
		if !column.AutoRandom {
			continue
		}
		verdict, _ := spec.AutoRandomColumnVerdict(column, ddl.PrimaryKey, ddl.Columns, tidbClusteredMode, tidbAlterPK)
		switch verdict {
		case spec.AutoRandomRefused:
			return autoRandomCreateRefused
		case spec.AutoRandomUndecidable:
			outcome = autoRandomCreateUndecidable
		}
	}
	return outcome
}

func derivedCreateShape(dialect spec.Dialect, schema, table string, ddl *spec.DDL, tidbClusteredDefault *string, tidbAlterPK *bool) *spec.TableSnapshot {
	snapshot := &spec.TableSnapshot{
		Schema:       schema,
		Table:        &spec.Table{Schema: schema, Name: table, Comment: ddl.Table.Comment},
		Exists:       true,
		RelationKind: "table",
		Columns:      make([]spec.Column, 0, len(ddl.Columns)),
		Indexes:      make([]spec.Index, 0, len(ddl.Indexes)),
		Constraints:  make([]spec.Constraint, 0, len(ddl.Constraints)),
	}
	for _, column := range ddl.Columns {
		snapshot.Columns = append(snapshot.Columns, cloneColumn(column))
	}
	for _, index := range ddl.Indexes {
		snapshot.Indexes = append(snapshot.Indexes, cloneIndex(index))
	}
	// Stored names follow the product's auto-naming rule, not the authored
	// declaration — dialect-bound inside StoredIndexNames (MySQL claims
	// first-column names with reserved-`primary` suffixing; TiDB
	// pre-occupies authored names and derives expression_index). When any
	// name cannot be proven the members stay known but the name space is
	// unvouched, so name-based successors report a gap instead of reading
	// an unmatched name as confirmed absence.
	if resolved, provable := spec.StoredIndexNames(dialect, snapshot.Indexes); provable {
		snapshot.Indexes = resolved
	} else {
		snapshot.IndexNamesUnknown = true
		// Cross-member suffix effects make per-member name honesty
		// all-or-nothing here: every member's stored name is unproven,
		// while members merged later by an authored ADD/CREATE carry a
		// provable name.
		for i := range snapshot.Indexes {
			snapshot.Indexes[i].NameUnknown = true
		}
	}
	// A batch-derived index list is the declaration order — the same order
	// the product selects the implicit primary role in.
	snapshot.IndexOrderCatalog = true
	partitioned := ddl.HasPartition
	snapshot.Partitioned = &partitioned
	if partitioned {
		if ddl.PartitionType != "" {
			partitionType := ddl.PartitionType
			snapshot.PartitionType = &partitionType
		}
		// A nil declared list is an unobserved member space (subpartitioned
		// or interval-shaped) — never collapse it into a known-empty set.
		if ddl.PartitionNames != nil {
			snapshot.PartitionNames = append([]string{}, ddl.PartitionNames...)
		}
		snapshot.PartitionDefs = spec.ClonePartitionDefs(ddl.PartitionDefs)
		snapshot.Subpartitioned = ddl.Subpartitioned
	} else {
		// A declared-plain CREATE observes an empty member set, never an
		// unobserved one.
		snapshot.PartitionNames = []string{}
	}
	if ddl.PrimaryKey != nil {
		pk := cloneIndex(*ddl.PrimaryKey)
		// The stored PK index object is always named PRIMARY on both
		// anchors — an authored CONSTRAINT symbol names the constraint
		// declaration (linted by the naming rules), never the object
		// (verified constraint_named_PRIMARY=1 under an explicit symbol).
		pk.Name = "primary"
		snapshot.PrimaryKey = &pk
		if handle := spec.PrimaryKeyHandle(dialect, &pk, snapshot.Columns, tidbClusteredDefault, tidbAlterPK); handle != nil {
			snapshot.PrimaryKeyIsHandle = *handle
		} else {
			// The declared PK cannot prove handle vs real object (unwritten
			// CLUSTERED|NONCLUSTERED with no observed session mode) — the
			// snapshot must not answer either way.
			snapshot.PrimaryKeyHandleUnknown = true
		}
		if clustered := spec.PrimaryKeyClustered(dialect, &pk, snapshot.Columns, tidbClusteredDefault, tidbAlterPK); clustered != nil {
			snapshot.PrimaryKeyClustered = *clustered
		} else {
			// Clustered storage is a separate question from handle identity:
			// a common-handle PK is clustered yet addressable. When the
			// answer is unprovable the snapshot withholds it rather than
			// guessing a droppable drop target.
			snapshot.PrimaryKeyClusteredUnknown = true
		}
	}
	for _, constraint := range ddl.Constraints {
		member := cloneConstraint(constraint)
		if member.Type == "foreign_key" && member.Name == "" {
			// A bare declared foreign key gets a server-derived catalog
			// name (ibfk_N / fk_N) that is never authored — the stored
			// name stays unproven exactly like a bare ALTER-side add.
			member.NameUnknown = true
		}
		snapshot.Constraints = append(snapshot.Constraints, member)
	}
	if len(ddl.Options) > 0 {
		snapshot.Options = make(map[string]string, len(ddl.Options))
		for name, value := range ddl.Options {
			snapshot.Options[name] = value
		}
		// The shape projects what the catalog stores, not the authored
		// text: TiDB clamps shard_row_id_bits to MaxShardRowIDBits and
		// pre_split_regions to the effective sharding bits before they
		// land in TableInfo. Authored declarations stay in ddl.Options.
		for name, value := range spec.CreateTableEffectiveOptions(dialect, ddl) {
			snapshot.Options[name] = value
		}
	}
	snapshot.TTLKnown = true
	if dialect == spec.DialectTiDB {
		// A batch-created table starts at the upstream
		// TableCacheStatusDisable default — the post-state proves it
		// until a CACHE action says otherwise (issue #102 R7).
		if snapshot.Options == nil {
			snapshot.Options = map[string]string{}
		}
		snapshot.Options["cache_status"] = "disable"
		if createTTLStatementOutcome(dialect, ddl) == ttlCreateApplied {
			snapshot.TTL = authoredTTLConfig(ddl)
		}
	}
	return snapshot
}

// tidbClusteredMode returns the request-observed
// tidb_enable_clustered_index mode — nil when unobserved, in which case a
// batch-derived PK with an unwritten type stays unknown rather than
// inheriting the product's ON default as a guess.
func (s *batchState) tidbClusteredMode() *string {
	if s.instanceFacts == nil || s.instanceFacts.TiDBEnableClusteredIndex == "" {
		return nil
	}
	mode := s.instanceFacts.TiDBEnableClusteredIndex
	return &mode
}

// tidbAlterPrimaryKey returns the request-observed alter-primary-key
// configuration fact the int_only clustered mode defers to — nil when
// unobserved, in which case an int_only single-int PK's handle answer stays
// unknown rather than collapsing to either shape.
func (s *batchState) tidbAlterPrimaryKey() *bool {
	if s.instanceFacts == nil || !s.instanceFacts.TiDBAlterPrimaryKeyKnown {
		return nil
	}
	alterPK := s.instanceFacts.TiDBAlterPrimaryKey
	return &alterPK
}
