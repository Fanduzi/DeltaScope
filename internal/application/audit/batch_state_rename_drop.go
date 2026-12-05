package audit

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

// applyRenameTable applies RENAME TABLE's per-pair sequential outcome.
// Every alter payload carries one pair's old/new identities; pairs execute
// in authored order, so a swap (`a→b, b→c`) reads the post-pair state of
// the previous pair — the same sequential binding the engine uses. On
// MySQL the statement reads the persistent catalog only (a temp-only name
// answers 1146); TiDB resolves temp-first and refuses any local-temp
// endpoint with 8200 — a proven refusal that keeps the pair's pre-state.
// Each pair's endpoint table: source proven-present + destination
// proven-absent + movable members migrates; a proven refusal (missing
// source, occupied destination) keeps the pair's exact pre-state; every
// undecidable cell tombstones only that pair's endpoints.
func (s *batchState) applyRenameTable(ctx context.Context, statement spec.Statement) error {
	ddl := statement.DDL
	targets := ddl.TableTargets()
	if !fullyAuditedStatement(s.dialect, statement) || len(ddl.Alter) == 0 || len(targets) != 2*len(ddl.Alter) {
		s.invalidateBound(ctx, statement, targets)
		return nil
	}
	for i := range ddl.Alter {
		alter := ddl.Alter[i]
		source, destination := targets[2*i], targets[2*i+1]
		if alter.Action != "rename_table" ||
			alter.Options["old_table"] != source.Name || alter.Options["old_schema"] != source.Schema ||
			alter.Options["new_table"] != destination.Name || alter.Options["new_schema"] != destination.Schema {
			s.invalidateBound(ctx, statement, targets)
			return nil
		}
	}
	// Multi-pair RENAME TABLE is atomic on both products but adjudicates
	// pairs left-to-right against an evolving working set: each consumed
	// source frees its slot, each produced destination occupies it — the
	// scratch triple (a→tmp, b→a, tmp→b) is the canonical proof. A proven
	// refusal anywhere rolls the whole statement back (probed: a first
	// migrated pair is restored when a later pair fails), and an
	// undecidable cell tombstones every declared endpoint because pairs
	// after it may never have been reached natively.
	type boundPair struct {
		source, destination spec.Table
		srcNS, dstNS        boundNamespace
		srcEntry, dstEntry  *batchTableEntry
		srcKey, dstKey      batchTableKey
	}
	pairs := make([]boundPair, 0, len(ddl.Alter))
	for i := range ddl.Alter {
		source, destination := targets[2*i], targets[2*i+1]
		srcNS, srcEntry, srcKey, err := s.bindRenameEndpoint(ctx, statement, source, true, namespacePersistent)
		if err != nil {
			return fmt.Errorf("load table snapshot for %s: %w", source.Name, err)
		}
		dstNS, dstEntry, dstKey, err := s.bindRenameEndpoint(ctx, statement, destination, false, srcNS)
		if err != nil {
			return fmt.Errorf("load table snapshot for %s: %w", destination.Name, err)
		}
		pairs = append(pairs, boundPair{source: source, destination: destination, srcNS: srcNS, dstNS: dstNS, srcEntry: srcEntry, dstEntry: dstEntry, srcKey: srcKey, dstKey: dstKey})
	}
	// The upstream `!= Disable` cache gate guards RENAME TABLE on every
	// source: a proven non-Disable status refuses the whole statement
	// (the atomic rollback keeps every endpoint), while an unobserved
	// status unvouches only what the withheld transition could have
	// moved — every source name, plus each destination that was not
	// proven live. Upstream checks endpoint identity before the cache
	// gate, so a proven-absent source or a proven-present destination
	// already refuses the statement atomically and no cache premise can
	// move any name (issue #102 R7 review).
	if s.dialect == spec.DialectTiDB {
		provablyRefused := false
		for _, pair := range pairs {
			if (pair.srcEntry != nil && pair.srcEntry.state == tableAbsent) ||
				(pair.dstEntry != nil && pair.dstEntry.state == tablePresent) {
				provablyRefused = true
				break
			}
		}
		if !provablyRefused {
			withheld := false
			for _, pair := range pairs {
				switch s.cacheGuardOutcome(pair.srcEntry) {
				case spec.AutoRandomRefused:
					return nil
				case spec.AutoRandomUndecidable:
					withheld = true
				}
			}
			if withheld {
				for _, pair := range pairs {
					s.invalidateAll([]spec.Table{pair.source})
					if pair.dstEntry == nil || pair.dstEntry.state != tablePresent {
						s.invalidateAll([]spec.Table{pair.destination})
					}
				}
				return nil
			}
		}
	}
	// The shared work-set adjudication answers each endpoint's class at
	// its own pair position — produced and consumed dispositions are
	// last-write-wins, so a name produced then consumed is absent at
	// later pairs and a name consumed then produced is present again.
	classKey := func(key batchTableKey, ns boundNamespace) string {
		return key.schema + "\x00" + key.table + "\x00" + strconv.Itoa(int(ns))
	}
	srcKeys := make([]string, len(pairs))
	dstKeys := make([]string, len(pairs))
	srcBase := make([]spec.RenameEndpointClass, len(pairs))
	dstBase := make([]spec.RenameEndpointClass, len(pairs))
	for i, pair := range pairs {
		srcKeys[i] = classKey(pair.srcKey, pair.srcNS)
		dstKeys[i] = classKey(pair.dstKey, pair.dstNS)
		srcBase[i] = renameEndpointClass(boundEntryState(pair.srcNS, pair.srcEntry))
		dstBase[i] = renameEndpointClass(boundEntryState(pair.dstNS, pair.dstEntry))
	}
	pairVerdicts := spec.RenamePairClasses(srcKeys, dstKeys, srcBase, dstBase)
	fate := renamePairMigrate
	producedShape := make(map[batchTableKey]map[boundNamespace]*spec.TableSnapshot, len(pairs))
	pairShapes := make([]*spec.TableSnapshot, len(pairs))
	for i, verdict := range pairVerdicts {
		if err := ctx.Err(); err != nil {
			return err
		}
		pair := &pairs[i]
		// The first refused or undecidable cell ends adjudication — later
		// pairs may never have been reached natively. The layered checks
		// precede the existence matrix: a self-pair is a proven refusal
		// that keeps, TiDB refuses local-temp endpoints outright (8200),
		// and an ambiguous binding leaves the pair undecidable.
		switch {
		case pair.srcKey == pair.dstKey && pair.srcNS == pair.dstNS:
			fate = renamePairKept
		case s.dialect == spec.DialectTiDB && (pair.srcNS == namespaceTemporary || pair.dstNS == namespaceTemporary):
			fate = renamePairKept
		case pair.srcNS == namespaceAmbiguous || pair.dstNS == namespaceAmbiguous:
			fate = renamePairUnproven
		case verdict.Dst == spec.RenameEndpointPresent:
			fate = renamePairKept
		case verdict.Src == spec.RenameEndpointAbsent:
			fate = renamePairKept
		case verdict.Src != spec.RenameEndpointPresent || verdict.Dst != spec.RenameEndpointAbsent:
			fate = renamePairUnproven
		case !verdict.SrcProduced && (pair.srcEntry == nil || !renameShapeMovable(pair.srcEntry.shape)):
			// The existence cell proved but the member set cannot move —
			// a provable migration never ran, and a guessed shape is
			// worse than none. A produced source inherits movability
			// from its producing pair's already-adjudicated shape.
			fate = renamePairUnproven
		}
		if fate != renamePairMigrate {
			break
		}
		// The produced slot carries the pair's effective source shape —
		// chained moves (a→x, x→b) forward it so b lands a's body. The
		// pair's own shape is captured per-position: a later pair may
		// overwrite the same produced slot (d→b after a→b), and the apply
		// phase must see the shape this pair actually carried.
		var effective *spec.TableSnapshot
		if verdict.SrcProduced {
			effective = producedShape[pair.srcKey][pair.srcNS]
		} else {
			effective = pair.srcEntry.shape
		}
		pairShapes[i] = effective
		if producedShape[pair.dstKey] == nil {
			producedShape[pair.dstKey] = map[boundNamespace]*spec.TableSnapshot{}
		}
		producedShape[pair.dstKey][pair.dstNS] = effective
	}
	if fate == renamePairMigrate {
		for i, pair := range pairs {
			dstMap := s.entries
			if pair.dstNS == namespaceTemporary {
				dstMap = s.tempEntries
			}
			srcShape := pairShapes[i]
			dstMap[pair.dstKey] = &batchTableEntry{
				state:         tablePresent,
				shape:         renamedShape(srcShape, s.effectiveSchema(s.schema, pair.destination), pair.destination.Name),
				displaySchema: s.effectiveSchema(s.schema, pair.destination),
				displayTable:  pair.destination.Name,
			}
			// A proven rename carries the binding with the object — rekey
			// the policy's inbound references in declared pair order,
			// unconditional on later slot reoccupation (T20/#99).
			srcDisplaySchema := s.effectiveSchema(s.schema, pair.source)
			srcName := pair.source.Name
			if pair.srcEntry != nil {
				if pair.srcEntry.displaySchema != "" {
					srcDisplaySchema = pair.srcEntry.displaySchema
				}
				if pair.srcEntry.displayTable != "" {
					srcName = pair.srcEntry.displayTable
				}
			}
			s.placementRekeyTableRef(srcDisplaySchema+"."+srcName, s.effectiveSchema(s.schema, pair.destination)+"."+pair.destination.Name)
		}
		for i := range pairs {
			pair := &pairs[i]
			// The consumed slot stays vacated only when no later pair
			// re-occupies the identity — chained moves must clear a
			// produced-then-consumed slot, while a real rotation keeps
			// the re-occupied landing.
			reoccupied := false
			for j := i + 1; j < len(pairs); j++ {
				if pairs[j].dstKey == pair.srcKey && pairs[j].dstNS == pair.srcNS {
					reoccupied = true
					break
				}
			}
			if reoccupied {
				continue
			}
			srcMap := s.entries
			if pair.srcNS == namespaceTemporary {
				srcMap = s.tempEntries
			}
			srcMap[pair.srcKey] = &batchTableEntry{
				state:         tableAbsent,
				displaySchema: s.effectiveSchema(s.schema, pair.source),
				displayTable:  pair.source.Name,
			}
		}
		endpointKeys := make(map[batchTableKey]struct{}, len(pairs)*2)
		for _, pair := range pairs {
			endpointKeys[pair.srcKey] = struct{}{}
			endpointKeys[pair.dstKey] = struct{}{}
		}
		for _, dependent := range s.referencingEntryKeys(endpointKeys) {
			s.invalidateKey(dependent)
		}
		return nil
	}
	if fate == renamePairUnproven {
		// An atomic statement's undecidable fate belongs to every declared
		// endpoint — pairs after the failing one may never have been
		// reached, and the failing pair may have executed — so every named
		// identity tombstones in both slots, plus their loaded dependents.
		keys := make(map[batchTableKey]struct{}, len(targets))
		for _, target := range targets {
			if strings.TrimSpace(target.Name) != "" {
				keys[s.keyFor(s.schema, target)] = struct{}{}
			}
		}
		for _, dependent := range s.referencingEntryKeys(keys) {
			s.invalidateKey(dependent)
		}
		for key := range keys {
			s.invalidateKey(key)
			s.invalidateTempKey(key)
		}
	}
	return nil
}

// renameEndpointClass maps a bound entry's knowledge to the shared
// rename-adjudication class — never-touched and unknown both count as
// unvouched for pair purposes.
func renameEndpointClass(state tableKnowledge) spec.RenameEndpointClass {
	switch state {
	case tablePresent:
		return spec.RenameEndpointPresent
	case tableAbsent:
		return spec.RenameEndpointAbsent
	default:
		return spec.RenameEndpointUnknown
	}
}

// backupSlot records a slot's pre-mutation entry once so an atomic veto
// can restore it exactly — entries are shared pointers, so a slot that
// was never written keeps its original record.
func backupSlot(originals map[batchTableKey]map[boundNamespace]*batchTableEntry, entries, tempEntries map[batchTableKey]*batchTableEntry, key batchTableKey, ns boundNamespace) {
	if originals[key] == nil {
		originals[key] = map[boundNamespace]*batchTableEntry{}
	}
	if _, done := originals[key][ns]; done {
		return
	}
	if ns == namespaceTemporary {
		originals[key][ns] = tempEntries[key]
		return
	}
	originals[key][ns] = entries[key]
}

func renamedShape(source *spec.TableSnapshot, schema, table string) *spec.TableSnapshot {
	if source == nil {
		return nil
	}
	shape := cloneTableSnapshot(source)
	shape.Schema = schema
	shape.Table = &spec.Table{Schema: schema, Name: table}
	return shape
}

// bindRenameEndpoint resolves one endpoint of a rename pair. The source
// endpoint binds by form: ALTER TABLE ... RENAME reads temp-first on both
// products (MySQL migrates the session object, TiDB then refuses 8200);
// standalone RENAME TABLE reads the persistent catalog only on MySQL (a
// temp-only name answers 1146) while TiDB resolves temp-first to refuse.
// The destination always binds the namespace the source resolved into —
// a temp object renames inside the session namespace, and a catalog
// rename writes the catalog without consulting a same-named temp shadow
// (probed: RENAME x TO temp-name lands under the shadow on both
// products).
func (s *batchState) bindRenameEndpoint(ctx context.Context, statement spec.Statement, table spec.Table, source bool, sourceNS boundNamespace) (boundNamespace, *batchTableEntry, batchTableKey, error) {
	key := s.keyFor(s.schema, table)
	if !source {
		if sourceNS == namespaceTemporary {
			return namespaceTemporary, s.tempEntry(key), key, nil
		}
		entry, err := s.resolve(ctx, key, s.effectiveSchema(s.schema, table), table.Name)
		return namespacePersistent, entry, key, err
	}
	if statement.DDL != nil && statement.DDL.Operation == spec.DDLOperationRenameTable && s.dialect == spec.DialectMySQL {
		entry, err := s.resolve(ctx, key, s.effectiveSchema(s.schema, table), table.Name)
		return namespacePersistent, entry, key, err
	}
	if temp := s.tempEntry(key); temp != nil {
		switch temp.state {
		case tablePresent:
			return namespaceTemporary, temp, key, nil
		case tableUnknown:
			return namespaceAmbiguous, nil, key, nil
		}
	}
	entry, err := s.resolve(ctx, key, s.effectiveSchema(s.schema, table), table.Name)
	return namespacePersistent, entry, key, err
}

// applyRenamePair adjudicates one bound rename pair (the ALTER TABLE ...
// RENAME form, which is a single atomic pair) through the shared
// transition. A kept fate leaves every slot untouched; an unproven fate
// tombstones the bound endpoints plus dependents; a migrate fate moves
// the deep-copied shape under the destination identity.
func (s *batchState) applyRenamePair(ctx context.Context, statement spec.Statement, source, destination spec.Table) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	srcNS, srcEntry, srcKey, err := s.bindRenameEndpoint(ctx, statement, source, true, namespacePersistent)
	if err != nil {
		return fmt.Errorf("load table snapshot for %s: %w", source.Name, err)
	}
	dstNS, dstEntry, dstKey, err := s.bindRenameEndpoint(ctx, statement, destination, false, srcNS)
	if err != nil {
		return fmt.Errorf("load table snapshot for %s: %w", destination.Name, err)
	}
	// The upstream `!= Disable` cache gate guards ALTER RENAME on the
	// source table: a proven non-Disable status refuses the pair (the
	// exact pre-state stands) and an unobserved status unvouches only
	// what the withheld transition could have moved — the source name
	// always, and a destination that was not proven live. Upstream
	// checks endpoint identity before the cache gate, so a
	// proven-present destination already refuses the statement
	// atomically and no cache premise can move either name (issue #102
	// R7 review).
	if s.dialect == spec.DialectTiDB {
		switch s.cacheGuardOutcome(srcEntry) {
		case spec.AutoRandomRefused:
			return nil
		case spec.AutoRandomUndecidable:
			if dstEntry != nil && dstEntry.state == tablePresent {
				return nil
			}
			s.invalidateAll([]spec.Table{source})
			s.invalidateAll([]spec.Table{destination})
			return nil
		}
	}
	originals := make(map[batchTableKey]map[boundNamespace]*batchTableEntry)
	fate, err := s.renamePairTransition(ctx, srcNS, srcEntry, srcKey, dstNS, dstEntry, dstKey, source, destination, originals)
	if err != nil {
		return err
	}
	switch fate {
	case renamePairMigrate:
		if err := ctx.Err(); err != nil {
			return err
		}
		dstMap := s.entries
		if dstNS == namespaceTemporary {
			dstMap = s.tempEntries
		}
		dstMap[dstKey] = &batchTableEntry{
			state:         tablePresent,
			shape:         renamedShape(srcEntry.shape, s.effectiveSchema(s.schema, destination), destination.Name),
			displaySchema: s.effectiveSchema(s.schema, destination),
			displayTable:  destination.Name,
		}
		srcMap := s.entries
		if srcNS == namespaceTemporary {
			srcMap = s.tempEntries
		}
		srcMap[srcKey] = &batchTableEntry{
			state:         tableAbsent,
			displaySchema: s.effectiveSchema(s.schema, source),
			displayTable:  source.Name,
		}
		// A proven rename carries the binding with the object — rekey the
		// policy's inbound references to the destination identity (T20/#99).
		srcDisplaySchema := s.effectiveSchema(s.schema, source)
		srcName := source.Name
		// A migrate fate proves srcEntry — the transition refuses it
		// whenever the member set cannot move.
		if srcEntry.displaySchema != "" {
			srcDisplaySchema = srcEntry.displaySchema
		}
		if srcEntry.displayTable != "" {
			srcName = srcEntry.displayTable
		}
		s.placementRekeyTableRef(srcDisplaySchema+"."+srcName, s.effectiveSchema(s.schema, destination)+"."+destination.Name)
	case renamePairUnproven:
		// The undecidable pair tombstones its bound endpoints and every
		// loaded dependent of those identities — an endpoint whose state
		// cannot be vouched cannot keep a foreign-key premise alive.
		for _, dependent := range s.referencingEntryKeys(map[batchTableKey]struct{}{srcKey: {}, dstKey: {}}) {
			s.invalidateKey(dependent)
		}
		s.invalidateBoundKey(srcKey, srcNS)
		s.invalidateBoundKey(dstKey, dstNS)
	}
	return nil
}

// renamePairTransition adjudicates the endpoint-existence cell of one
// bound pair — the single seam both the ALTER single-pair path and the
// atomic multi-pair simulation consume. Proven refusals (self-pair,
// TiDB's 8200 local-temp refusal, absent source 1146, occupied
// destination 1050) answer renamePairKept; a provable cell with movable
// members answers renamePairMigrate and invalidates dependent entries
// (backing them up when originals is non-nil); every undecidable cell —
// ambiguous binding, unvouched endpoint, or immovable members — answers
// renamePairUnproven and leaves endpoint tombstoning to the caller.
func (s *batchState) renamePairTransition(ctx context.Context, srcNS boundNamespace, srcEntry *batchTableEntry, srcKey batchTableKey, dstNS boundNamespace, dstEntry *batchTableEntry, dstKey batchTableKey, _, _ spec.Table, originals map[batchTableKey]map[boundNamespace]*batchTableEntry) (renamePairOutcome, error) {
	if srcKey == dstKey && srcNS == dstNS {
		// RENAME t TO t is a proven no-op natively — the identity and
		// shape stand exactly as bound.
		return renamePairKept, nil
	}
	// TiDB refuses a rename touching a local-temporary endpoint (8200) —
	// a proven refusal, so both endpoints keep their pre-state.
	if s.dialect == spec.DialectTiDB && (srcNS == namespaceTemporary || dstNS == namespaceTemporary) {
		return renamePairKept, nil
	}
	if srcNS == namespaceAmbiguous || dstNS == namespaceAmbiguous {
		return renamePairUnproven, nil
	}
	fate := renamePairFate(boundEntryState(srcNS, srcEntry), boundEntryState(dstNS, dstEntry))
	if fate == renamePairMigrate && (srcEntry == nil || !renameShapeMovable(srcEntry.shape)) {
		// The existence cell proved but the member set cannot move — a
		// provable migration never ran, and a guessed shape is worse than
		// none.
		return renamePairUnproven, nil
	}
	if fate != renamePairMigrate {
		return fate, nil
	}
	dependentKeys := s.renameDependentKeys(srcKey, dstKey)
	if err := ctx.Err(); err != nil {
		return renamePairUnproven, err
	}
	for _, key := range dependentKeys {
		if originals != nil {
			backupSlot(originals, s.entries, s.tempEntries, key, namespacePersistent)
		}
		s.invalidateKey(key)
	}
	return renamePairMigrate, nil
}

type renamePairOutcome int

const (
	renamePairKept     renamePairOutcome = iota // proven refusal → pre-state stands
	renamePairMigrate                           // proven cell → move the shape
	renamePairUnproven                          // undecidable → tombstone endpoints
)

// boundEntryState resolves an entry's knowledge for fate adjudication. A
// nil entry in the session namespace is a proven-empty temp slot — the
// batch is the session — so it answers absent, never unknown.
func boundEntryState(ns boundNamespace, entry *batchTableEntry) tableKnowledge {
	if entry == nil {
		if ns == namespaceTemporary {
			return tableAbsent
		}
		return tableUnknown
	}
	return entry.state
}

// renamePairFate adjudicates the endpoint-existence cell of one pair.
// Source proven-absent or destination proven-present is a proven refusal.
// Source present + destination absent is the single migratable cell —
// the caller still gates migration on a movable member set. Every other
// cell is undecidable.
func renamePairFate(srcState, dstState tableKnowledge) renamePairOutcome {
	if srcState == tableAbsent || dstState == tablePresent {
		return renamePairKept
	}
	if srcState == tablePresent && dstState == tableAbsent {
		return renamePairMigrate
	}
	return renamePairUnproven
}

func (s *batchState) invalidateBoundKey(key batchTableKey, ns boundNamespace) {
	switch ns {
	case namespaceTemporary:
		s.invalidateTempKey(key)
	default:
		s.invalidateKey(key)
	}
}

func (s *batchState) renameDependentKeys(sourceKey, destinationKey batchTableKey) []batchTableKey {
	return s.referencingEntryKeys(map[batchTableKey]struct{}{sourceKey: {}, destinationKey: {}})
}

func (s *batchState) referencingEntryKeys(targets map[batchTableKey]struct{}) []batchTableKey {
	var dependents []batchTableKey
	for key, entry := range s.entries {
		if _, isTarget := targets[key]; isTarget {
			continue
		}
		if entry == nil || entry.state != tablePresent || entry.shape == nil {
			continue
		}
		for _, constraint := range entry.shape.Constraints {
			if strings.TrimSpace(constraint.ReferencedTable) == "" {
				continue
			}
			referenced := spec.Table{Schema: constraint.ReferencedSchema, Name: constraint.ReferencedTable}
			referenceKey := s.keyFor(key.schema, referenced)
			if _, hit := targets[referenceKey]; hit {
				dependents = append(dependents, key)
				break
			}
		}
	}
	return dependents
}

// applyDropTable publishes the namespace-aware multi-target drop outcome.
// Binding decides which slot each name hits — explicit TEMPORARY reads the
// session namespace only, explicit GLOBAL and every other statement read
// temp-first so a shadowing temp object is the bound target. The outcome
// matrix is probed per anchor:
//
//   - MySQL 8.0/8.4 veto on missing names: any bound-absent target aborts
//     the whole statement (1051) before anything drops — every slot keeps
//     its exact pre-state. With all targets resolved, persistent names
//     drop while a temp-bound name inside a multi-target list fails 1146
//     mid-execution and survives; a single temp target drops cleanly.
//   - MySQL 5.7 executes left to right: every bound-present target drops
//     — temp-bound included — and missing names error without veto.
//   - TiDB drops every resolvable persistent target (missing names error
//     without veto); a temp-bound name inside a multi-target list
//     survives, while a single temp target drops.
//   - An undecidable MySQL version cannot choose between vetoed and
//     sequential outcomes — divergent cells tombstone instead of picking.
//
// IF EXISTS turns proven-absent names into no-ops; duplicate names in one
// list are a proven 1066 refusal that keeps every pre-state. Ambiguous
// bindings and unknown entries tombstone their slots — never a guessed
// absence, never a fabricated survival.
// invalidateDropIdentities tombstones every identity a drop statement names
// — the positional targets, the primary table, and every loaded dependent —
// across both namespaces, without resolving anything. It is the guard path
// for statements whose target set is malformed, unaudited, or partially
// extracted: the effect is unbounded, so no fact may survive it.
func (s *batchState) invalidateDropIdentities(ddl *spec.DDL) {
	keys := make(map[batchTableKey]struct{})
	for _, target := range ddl.TableTargets() {
		if strings.TrimSpace(target.Name) != "" {
			keys[s.keyFor(s.schema, target)] = struct{}{}
		}
	}
	if ddl.Table != nil && strings.TrimSpace(ddl.Table.Name) != "" {
		keys[s.keyFor(s.schema, *ddl.Table)] = struct{}{}
	}
	for _, dependent := range s.referencingEntryKeys(keys) {
		s.invalidateKey(dependent)
	}
	for key := range keys {
		s.invalidateKey(key)
		s.invalidateTempKey(key)
	}
}

func (s *batchState) applyDropTable(ctx context.Context, statement spec.Statement) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	ddl := statement.DDL
	targets := ddl.TableTargets()
	if len(targets) == 0 {
		s.contaminated = true
		return nil
	}
	if !fullyAuditedStatement(s.dialect, statement) || ddl.OmittedTargets != 0 ||
		ddl.Table == nil || s.keyFor(s.schema, targets[0]) != s.keyFor(s.schema, *ddl.Table) {
		s.invalidateDropIdentities(ddl)
		return nil
	}
	// Bind every target first — an ambiguous or undecidable binding never
	// publishes a partial fate.
	type boundDrop struct {
		target spec.Table
		ns     boundNamespace
		entry  *batchTableEntry
		key    batchTableKey
	}
	bound := make([]boundDrop, 0, len(targets))
	seen := make(map[batchTableKey]boundNamespace, len(targets))
	duplicate := false
	for _, target := range targets {
		if strings.TrimSpace(target.Name) == "" {
			s.contaminated = true
			return nil
		}
		ns, entry, key, err := s.bindTarget(ctx, statement, target)
		if err != nil {
			return fmt.Errorf("load table snapshot for %s: %w", target.Name, err)
		}
		if prior, ok := seen[key]; ok && prior == ns && s.dialect == spec.DialectMySQL {
			// DROP TABLE t, t is a proven parse-time refusal (1066) on
			// MySQL — the statement executes nothing and every pre-state
			// stands. TiDB instead executes sequentially: the first
			// occurrence drops and the second errors 1051 after it is
			// already gone, so it falls through to the per-target fates.
			duplicate = true
		}
		seen[key] = ns
		bound = append(bound, boundDrop{target: target, ns: ns, entry: entry, key: key})
	}
	if duplicate {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	ifExists := ddl.Options["if_exists"] == "true"
	multi := len(targets) > 1
	anyMissing := false
	anyUnvouched := false
	for _, ref := range bound {
		switch ref.ns {
		case namespacePersistent:
			switch {
			case ref.entry != nil && ref.entry.state == tableAbsent:
				anyMissing = true
			case ref.entry != nil && ref.entry.state == tablePresent && ref.entry.shape != nil &&
				ref.entry.shape.RelationKind == "view":
				anyMissing = true
			case ref.entry == nil || ref.entry.state == tableUnknown:
				// A member whose existence is unvouched could be the
				// missing name an 8.x veto keys on — its presence makes
				// every sibling's fate undecidable under the veto arm.
				anyUnvouched = true
			}
		case namespaceTemporary:
			if ref.entry == nil || ref.entry.state == tableAbsent || ref.entry.state == tableNeverTouched {
				// An explicit TEMPORARY drop binds the session slot; an
				// empty slot is a missing name for existence purposes.
				anyMissing = true
			} else if ref.entry.state == tableUnknown {
				anyUnvouched = true
			}
		}
	}
	multiDropAtomic := s.multiDropVetoes()
	dropped := make(map[batchTableKey]struct{})
	unproven := make(map[batchTableKey]struct{})
	for _, ref := range bound {
		if ref.ns == namespacePersistent && ref.entry != nil && ref.entry.state == tablePresent &&
			ref.entry.shape != nil && ref.entry.shape.RelationKind == "view" {
			continue
		}
		fate := dropTargetFate(multiDropAtomic, multi, ifExists, anyMissing, anyUnvouched, ref.ns, ref.entry, s.dialect, s.resolvedVersion)
		// The upstream `!= Disable` cache gate guards DROP TABLE per
		// target: a proven non-Disable status refuses that target (its
		// exact pre-state stands), an unobserved status demotes a proven
		// drop to unproven rather than presuming the gate passed — while
		// an independently refused fate already stands on its own
		// premise (issue #102 R7).
		switch s.cacheGuardOutcome(ref.entry) {
		case spec.AutoRandomRefused:
			continue
		case spec.AutoRandomUndecidable:
			if fate == dropFateDropped {
				fate = dropFateUnproven
			}
		}
		switch fate {
		case dropFateDropped:
			switch ref.ns {
			case namespaceTemporary:
				s.tempEntries[ref.key] = &batchTableEntry{state: tableAbsent, displaySchema: s.effectiveSchema(s.schema, ref.target), displayTable: ref.target.Name}
			default:
				dropped[ref.key] = struct{}{}
				if ref.entry != nil && ref.entry.shape != nil {
					// The child's own outbound edges die with it — remove
					// the inbound facts its parents recorded.
					if err := s.dropInboundEdges(ctx, ref.key, ref.target, ref.entry.shape); err != nil {
						return err
					}
				}
				s.entries[ref.key] = &batchTableEntry{state: tableAbsent, displaySchema: s.effectiveSchema(s.schema, ref.target), displayTable: ref.target.Name}
				// A proven drop dissolves the proven inbound placement
				// references the object carried (T20/#99).
				s.placementTableDropRefs(s.effectiveSchema(s.schema, ref.target), ref.target.Name)
			}
		case dropFateUnproven:
			unproven[ref.key] = struct{}{}
			switch ref.ns {
			case namespaceAmbiguous:
				s.invalidateKey(ref.key)
				s.invalidateTempKey(ref.key)
				s.placementTableMayDropRefs(s.effectiveSchema(s.schema, ref.target), ref.target.Name)
			case namespaceTemporary:
				s.invalidateTempKey(ref.key)
			default:
				s.invalidateKey(ref.key)
				s.placementTableMayDropRefs(s.effectiveSchema(s.schema, ref.target), ref.target.Name)
			}
		}
	}
	// A parent drop is not probed for the 3730 refusal class — the
	// statement may have executed, so children whose declared FK premise
	// named a dropped or undecidable table cannot be trusted and tombstone
	// with it. A child that was itself a drop target keeps its own fate.
	for _, dependents := range []map[batchTableKey]struct{}{dropped, unproven} {
		for _, dependent := range s.referencingEntryKeys(dependents) {
			if _, isTarget := dropped[dependent]; isTarget {
				continue
			}
			s.invalidateKey(dependent)
		}
	}
	return nil
}

type dropFate int

const (
	dropFateKept     dropFate = iota // provably unchanged
	dropFateDropped                  // provably dropped → settle absent
	dropFateUnproven                 // divergent or unvouched → tombstone
)

// multiDropVetoes reports whether the target product vetoes a multi-target
// DROP on any missing name before execution — the atomic arm observed on
// MySQL 8.0.46 and 8.4.10 (and TiDB's persistent targets are NOT vetoed:
// TiDB drops resolvable members and reports missing ones, per probe).
// Unknown version answers undecidable: the 5.7 sequential arm and the 8.x
// veto arm diverge, so callers treat it as unproven rather than guessing.
func (s *batchState) multiDropVetoes() *bool {
	if s.dialect == spec.DialectTiDB {
		veto := false
		return &veto
	}
	if s.dialect != spec.DialectMySQL {
		return nil
	}
	if s.resolvedVersion == nil || s.resolvedVersion.Major == 0 {
		return nil
	}
	veto := s.resolvedVersion.Major >= 8
	return &veto
}

// dropTargetFate adjudicates one bound target through the probed outcome
// matrix. missing names under IF EXISTS are proven no-ops; under the atomic
// veto the whole statement refuses; under sequential execution present
// targets drop and missing ones keep their (absent) pre-state. Temp-bound
// names in a multi-target list drop on 5.7, survive on 8.x/TiDB — divergent
// under an unknown version.
func dropTargetFate(atomic *bool, multi, ifExists, anyMissing, anyUnvouched bool, ns boundNamespace, entry *batchTableEntry, dialect spec.Dialect, _ *spec.VersionIdentity) dropFate {
	state := tableNeverTouched
	if entry != nil {
		state = entry.state
	}
	// IF EXISTS turns missing names into proven no-ops on every anchor —
	// the veto and sequential arms below only engage for a bare DROP.
	vetoPossible := !ifExists && (anyMissing || anyUnvouched)
	switch ns {
	case namespaceAmbiguous:
		return dropFateUnproven
	case namespaceTemporary:
		switch state {
		case tableUnknown:
			return dropFateUnproven
		case tableAbsent, tableNeverTouched:
			// Missing temp name: no-op under IF EXISTS, refused otherwise —
			// either way the slot is provably unchanged.
			return dropFateKept
		}
		// Present temp object: explicit TEMPORARY drops it outright, a
		// single plain DROP drops it, and a multi-target list's fate is
		// version-bound.
		if !multi {
			return dropFateDropped
		}
		// No name in the list can trigger a veto — every resolvable member
		// drops on every anchor (probed: 8.x `DROP tp16,p16_a` removes both,
		// 5.7 drops unconditionally, TiDB's resolvable list drops the temp).
		if !vetoPossible {
			return dropFateDropped
		}
		if dialect == spec.DialectTiDB {
			// TiDB's temp slot is veto-shaped, not sequential: a proven-
			// missing sibling keeps it (probe: tp16x survives
			// p16_a+missing), while an unvouched sibling leaves the
			// veto undecidable — the name may have existed.
			if anyMissing {
				return dropFateKept
			}
			return dropFateUnproven
		}
		// MySQL: the 8.x veto arm survives a proven-missing sibling, may
		// or may not have fired against an unvouched one, and never fires
		// on 5.7's sequential arm; an unvouched version splits both arms.
		switch {
		case atomic == nil:
			return dropFateUnproven
		case *atomic && anyMissing:
			return dropFateKept
		case *atomic:
			return dropFateUnproven
		default:
			// 5.7 sequential — temp names drop in a multi list too.
			return dropFateDropped
		}
	default:
		switch state {
		case tableUnknown:
			return dropFateUnproven
		case tableAbsent:
			return dropFateKept
		}
		if !vetoPossible {
			return dropFateDropped
		}
		switch {
		case atomic == nil:
			// Version unvouched: the 5.7 sequential arm drops resolvable
			// members while the 8.x veto keeps everything — divergent.
			return dropFateUnproven
		case *atomic && anyMissing:
			// A proven-missing sibling vetoes the whole statement on 8.x.
			return dropFateKept
		case *atomic:
			// The veto keys on a missing name this batch cannot vouch for.
			return dropFateUnproven
		default:
			// Sequential execution (5.7, TiDB): resolvable members drop.
			return dropFateDropped
		}
	}
}

// renameShapeMovable reports whether a known-present shape carries only
// members this slice transports verbatim. A nil shape (present-incomplete)
// moves as-is; a supplied primary_key constraint repeats the PrimaryKey fact
// and also moves, while any other recorded constraint does not — MySQL can
// rebind generated FK/CHECK identities during RENAME, so invalidation wins.
// Unknown member flags are not constraints and always migrate.
func renameShapeMovable(shape *spec.TableSnapshot) bool {
	if shape == nil {
		return true
	}
	for _, constraint := range shape.Constraints {
		if constraint.Type != "primary_key" {
			return false
		}
	}
	return true
}

// applyTruncateTable keeps a present table's structure but clears row and
// index statistics — TRUNCATE empties the table, so provider-reported
// table_rows and cardinality must not carry into the post-state. The bound
// namespace is temp-first (a shadowing temp object truncates natively on
// both dialects). A proven-absent target is a proven refusal (1146-class):
// the pre-state stands rather than fabricating existence or downgrading to
// unknown. An unvouched or ambiguous binding tombstones — never a guessed
// success.
func (s *batchState) applyTruncateTable(ctx context.Context, statement spec.Statement) error {
	ddl := statement.DDL
	targets := ddl.TableTargets()
	if !fullyAuditedStatement(s.dialect, statement) || len(targets) == 0 {
		s.invalidateBound(ctx, statement, targets)
		return nil
	}
	ns, entry, key, err := s.bindTarget(ctx, statement, targets[0])
	if err != nil {
		return fmt.Errorf("load table snapshot for %s: %w", targets[0].Name, err)
	}
	switch ns {
	case namespaceAmbiguous:
		s.invalidateKey(key)
		s.invalidateTempKey(key)
		return nil
	case namespaceTemporary:
		if entry == nil || entry.state != tablePresent {
			// Missing/unknown temp slot: proven refusal keeps the empty
			// fact; unknown stays unvouched.
			if entry != nil && entry.state == tableUnknown {
				s.invalidateTempKey(key)
			}
			return nil
		}
		if entry.shape == nil {
			return nil
		}
		shape := cloneTableSnapshot(entry.shape)
		clearMutationStats(shape)
		s.tempEntries[key] = &batchTableEntry{state: tablePresent, shape: shape, displaySchema: entry.displaySchema, displayTable: entry.displayTable}
		return nil
	default:
		if entry == nil || entry.state == tableUnknown {
			s.invalidateKey(key)
			return nil
		}
		if entry.state != tablePresent {
			// Proven refusal — the absent fact is the statement's answer.
			return nil
		}
		if entry.shape == nil {
			return nil
		}
		// The upstream `!= Disable` cache gate guards TRUNCATE — a proven
		// non-Disable status refuses and an unobserved one unvouches the
		// shape rather than presuming the gate passed (issue #102 R7).
		switch s.cacheGuardOutcome(entry) {
		case spec.AutoRandomRefused:
			return nil
		case spec.AutoRandomUndecidable:
			s.entries[key] = presentIncompleteEntry(s.effectiveSchema(s.schema, targets[0]), targets[0].Name)
			return nil
		}
		// A proven inbound foreign-key edge refuses TRUNCATE natively
		// (1701): the child's existence is the edge's own proof, so the
		// parent keeps its exact pre-state. An unvouched edge remainder
		// cannot refuse — it only gates what the inbound_fk rule claims.
		if len(entry.shape.ReferencedBy) > 0 {
			return nil
		}
		shape := cloneTableSnapshot(entry.shape)
		clearMutationStats(shape)
		s.entries[key] = &batchTableEntry{state: tablePresent, shape: shape, displaySchema: entry.displaySchema, displayTable: entry.displayTable}
		return nil
	}
}
