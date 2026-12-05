package audit

import (
	"context"
	"strconv"
	"strings"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

// applyAlterTable models the frozen transitions a fully audited ALTER can
// carry: a bounded multi-action successor (dialect-parametrized — MySQL
// accumulated working state vs TiDB pre-statement premises), exactly one
// plain or positioned ADD COLUMN, exactly one ordinary single-column
// MODIFY or CHANGE/RENAME COLUMN (each optionally positioned), or exactly
// one RENAME TO handled by the shared rename pair migration. Anything
// else — unprovable actions, scalar-conditioned adds, or unaudited
// shapes — has no modeled post-state, so its bound targets invalidate
// rather than fabricating a success shape (a duplicate add inside a
// multi-action ALTER must never produce a definite column set).
// Premise-broken adds — a duplicate column without IF NOT EXISTS, or any
// add on a confirmed-absent table — invalidate instead of fabricating a
// success structure. MODIFY never restores an unknown table.
func (s *batchState) applyAlterTable(ctx context.Context, statement spec.Statement) error {
	ddl := statement.DDL
	targets := ddl.TableTargets()
	// TiDB refuses every ALTER TABLE form on a local temporary table
	// (8200) — a proven refusal that keeps the session object's exact
	// pre-state. The check binds the primary target temp-first, matching
	// the reference semantics; a tombstoned temp slot is ambiguous and
	// falls through to the ordinary gates.
	if s.dialect == spec.DialectTiDB && len(targets) > 0 {
		if temp := s.tempEntry(s.keyFor(s.schema, targets[0])); temp != nil && temp.state == tablePresent {
			return nil
		}
	}
	// MySQL supports ALTER TABLE on a local temporary table — the actions
	// bind the session object (probed: ALTER tp ADD COLUMN works on 5.7/
	// 8.0/8.4). The transition helpers all operate on the bound slot map,
	// so a temp-bound primary target swaps the maps for the duration of
	// the dispatch and every helper keeps its shared semantics verbatim.
	// A tombstoned temp slot makes the read ambiguous — tombstone both
	// slots rather than pick an object.
	if len(targets) > 0 {
		primaryKey := s.keyFor(s.schema, targets[0])
		temp := s.tempEntry(primaryKey)
		if temp != nil && temp.state == tableUnknown {
			s.invalidateTempKey(primaryKey)
			s.invalidateKey(primaryKey)
			return nil
		}
		if temp != nil && temp.state == tablePresent {
			if alter := firstRenameTableAlter(ddl); alter != nil {
				// ALTER TABLE temp RENAME TO ... migrates inside the
				// session namespace — applyRenamePair binds endpoints
				// itself and must see the real maps.
				if len(ddl.Alter) != 1 || len(targets) != 2 || !fullyAuditedStatement(s.dialect, statement) {
					s.invalidateTempKey(primaryKey)
					return nil
				}
				return s.applyRenamePair(ctx, statement, targets[0], targets[1])
			}
			// A local temp object cannot carry foreign keys or a
			// partition scheme — declaring either leaves the outcome
			// undecidable rather than publishing into a slot the engine
			// refused or silently rewrote.
			if hasDeclaredForeignKeyAction(ddl) || hasPartitionAlterAction(ddl) {
				s.invalidateTempKey(primaryKey)
				return nil
			}
			s.entries, s.tempEntries = s.tempEntries, s.entries
			defer func() { s.entries, s.tempEntries = s.tempEntries, s.entries }()
		}
	}
	// The TiDB cached-table guard refuses every ALTER spec on a proven
	// cache-enabled table except a single CACHE/NOCACHE — upstream checks
	// before any spec executes, so the gate precedes every shortcut
	// below; the refusal preserves the exact pre-state, never a
	// tombstone (issue #102 R6). An unobserved status on a premise the
	// gate needs unvouches the shape to present-incomplete rather than
	// presuming the gate passed (issue #102 R7).
	if s.dialect == spec.DialectTiDB && s.cachedTableGuardBlocks(ddl.Alter, targets) {
		return nil
	}
	if s.dialect == spec.DialectTiDB && s.cachedTableGuardWithholds(ddl.Alter, targets) {
		return nil
	}
	// Any TTL clause sharing a multi-spec ALTER is an atomic TiDB refusal
	// (8200, probed): the statement executes nothing, so every bound fact —
	// including the unknown pre-state — stays exactly as it was.
	if s.dialect == spec.DialectTiDB && len(ddl.Alter) > 1 && alterStatementHasTTL(ddl) {
		return nil
	}
	if s.dialect == spec.DialectMySQL && alterStatementHasTTL(ddl) {
		switch mysqlTTLAlterOutcome(ddl) {
		case mysqlTTLAlterRefused:
			return nil
		case mysqlTTLAlterUnproven:
			s.invalidateAll(targets)
			return nil
		}
	}
	// A placement spec may only be the sole schema-changing action of a
	// multi-spec ALTER — probed 8200 on v8.5.0 ("Unsupported multi schema
	// change for alter table placement") when a structural/option sibling
	// or a second placement spec shares the statement; ALGORITHM/LOCK
	// modifiers remain combinable (probed rc=0). The refusal keeps the
	// exact pre-state on every bound fact (T20-R1/#99).
	if s.dialect == spec.DialectTiDB && len(ddl.Alter) > 1 &&
		alterStatementHasPlacement(ddl) && alterPlacementMultiChange(ddl) {
		setPlacementMutationOutcome(statement, spec.PlacementRefused)
		return nil
	}
	// In the remaining combinable form (placement + modifiers only), the
	// policy premise settles the statement atomically (probed v8.5.0: a
	// missing policy refuses the whole statement, 8239 — no sibling
	// publishes). A proven bind falls through to the multi-action model;
	// an unproven premise withholds the whole successor (T20/#99).
	if len(ddl.Alter) > 1 && alterStatementHasPlacement(ddl) {
		switch s.placementPremiseOutcome(ddl) {
		case spec.PlacementRefused:
			setPlacementMutationOutcome(statement, spec.PlacementRefused)
			return nil
		case spec.PlacementUnproven:
			s.invalidateAll(targets)
			setPlacementMutationOutcome(statement, spec.PlacementUnproven, "placement_policy.catalog")
			return nil
		}
	}
	// A partition action sharing a multi-spec ALTER is settled by the
	// probed combination matrix, not by a blanket refusal: structural
	// siblings, table-option siblings, and multiple partition actions are
	// proven refusals (MySQL 1064, TiDB 8200), a single supported
	// ALGORITHM/LOCK modifier is gated by the probed value+version matrix
	// (ALGORITHM=INPLACE+DROP refuses on MySQL 5.x, executes on 8+/TiDB),
	// and every unprobed combination invalidates rather than claiming
	// either outcome.
	if len(ddl.Alter) > 1 && hasPartitionAlterAction(ddl) {
		switch s.partitionMixedOutcome(ddl) {
		case partitionOutcomeRefused:
			setPlacementMutationOutcome(statement, spec.PlacementRefused)
			return nil
		case partitionOutcomeCombinable:
			var partitionAlter *spec.Alter
			for i := range ddl.Alter {
				if isPartitionAlterAction(ddl.Alter[i].Action) {
					partitionAlter = &ddl.Alter[i]
					break
				}
			}
			s.applyPartitionOperation(targets, partitionAlter, statement)
			return nil
		default:
			s.invalidateAll(targets)
			setPlacementMutationOutcome(statement, spec.PlacementUnproven)
			return nil
		}
	}
	// A multi-action ALTER is one statement: its net successor is the bounded
	// dialect-parametrized model, or one tombstone — never a prefix of
	// applied actions and never an action-by-action dispatch.
	if len(ddl.Alter) > 1 && orderedStateDialect(s.dialect) {
		return s.applyMultiActionAlter(ctx, statement, targets)
	}
	// A non-template MODIFY is not a success shape. Route it through the shared
	// publication so every named table identity, including a RENAME destination
	// that was never loaded, and every already-loaded dependent of those
	// identities, is tombstoned together.
	if modify := firstModifyAlter(ddl); modify != nil && len(targets) > 0 &&
		(!fullyAuditedStatement(s.dialect, statement) || len(ddl.Alter) != 1) {
		return s.applyModifyColumn(ctx, statement, modify, targets)
	}
	// A non-template CHANGE or RENAME COLUMN is not a success shape. Route it
	// through the shared publication so every named table identity and every
	// already-loaded identity dependent is tombstoned together.
	if ident := firstColumnIdentityAlter(ddl); ident != nil && len(targets) > 0 &&
		(!fullyAuditedStatement(s.dialect, statement) || len(ddl.Alter) != 1) {
		return s.applyColumnIdentity(ctx, statement, ident, targets)
	}
	// DROP COLUMN, including a precise single-column removal and a refused
	// multi-action form, publishes through one affected set. The generic
	// invalidate-all branch does not see loaded dependents.
	if drop := firstDropColumnAlter(ddl); drop != nil {
		return s.applyDropColumn(ctx, statement, drop, targets)
	}
	// DROP CHECK|CONSTRAINT carries no rule consumer, so the coverage aspect
	// still reports it — but its post-state is decidable from the proven
	// target type and must not tombstone facts it provably kept.
	if dropCheck := firstDropCheckAlter(ddl); dropCheck != nil && len(targets) > 0 {
		s.applyDropCheck(statement, dropCheck, targets)
		return nil
	}
	// ALTER CHECK|CONSTRAINT [NOT] ENFORCED flips a proven check member's
	// enforcement state — NOT ENFORCED deterministically, ENFORCED only as
	// far as the data-conditional refusal allows — never a tombstone.
	if alterCheck := firstAlterCheckAlter(ddl); alterCheck != nil && len(targets) > 0 {
		s.applyAlterCheck(statement, alterCheck, targets)
		return nil
	}
	// A single partition action runs its own bounded transition before the
	// blanket audit gate: vendor-refusal aspects prove refusal and
	// partition-bound aspects are adjudicated member-by-member inside the
	// transition itself, so neither may tombstone facts the outcome keeps.
	// Every other aspect keeps the statement fail-closed.
	if len(ddl.Alter) == 1 && len(targets) > 0 && isPartitionAlterAction(ddl.Alter[0].Action) &&
		partitionStateAdmissible(s.dialect, statement) {
		s.applyPartitionOperation(targets, &ddl.Alter[0], statement)
		return nil
	}
	if !fullyAuditedStatement(s.dialect, statement) || len(ddl.Alter) != 1 || len(targets) == 0 {
		s.invalidateAll(targets)
		return nil
	}
	alter := &ddl.Alter[0]
	if alter.Action == "rename_table" {
		// ALTER TABLE x RENAME TO y carries the pair positionally: the
		// altered subject is Targets[0], the destination Targets[1].
		if len(targets) != 2 {
			s.invalidateAll(targets)
			return nil
		}
		return s.applyRenamePair(ctx, statement, targets[0], targets[1])
	}
	if alter.Action == "modify_column" {
		return s.applyModifyColumn(ctx, statement, alter, targets)
	}
	if alter.Action == "change_column" || alter.Action == "rename_column" {
		return s.applyColumnIdentity(ctx, statement, alter, targets)
	}
	if alter.Action == "set_column_default" || alter.Action == "drop_column_default" {
		return s.applyColumnDefault(ctx, statement, alter, targets)
	}
	if alter.Action == "set_column_visibility" {
		return s.applyColumnVisibility(ctx, statement, alter, targets)
	}
	if (alter.Action == "add_index" || alter.Action == "add_constraint") && alter.Index != nil && alter.Index.Definition != nil {
		s.applyAddIndex(statement, alter, targets)
		return nil
	}
	if alter.Action == "add_constraint" && alter.Constraint != nil {
		if alter.Constraint.Type == "foreign_key" {
			return s.applyAddForeignKey(ctx, statement, alter, targets)
		}
		if alter.Constraint.Type == "check" {
			s.applyAddCheck(statement, alter, targets)
			return nil
		}
		// Other non-foreign-key constraint adds are unmodeled
		// post-state transitions — tombstone rather than guess the member.
		s.invalidateAll(targets)
		return nil
	}
	if alter.Action == "drop_foreign_key" {
		s.applyDropForeignKey(statement, alter, targets)
		return nil
	}
	if alter.Action == "drop_index" {
		s.applyDropIndex(statement, alter, targets)
		return nil
	}
	if alter.Action == "rename_index" {
		s.applyRenameIndex(statement, alter, targets)
		return nil
	}
	if alter.Action == "alter_index" {
		s.applyAlterIndexVisibility(statement, alter, targets)
		return nil
	}
	if alter.Action == "drop_primary_key" {
		s.applyDropPrimaryKey(statement, targets)
		return nil
	}
	if alter.Action == "algorithm" || alter.Action == "lock" {
		s.applyModifierOnlyAlter(statement, targets)
		return nil
	}
	if alter.Action == "placement_policy" {
		for _, target := range targets {
			s.applyPlacementBind(alter, s.schema, target)
		}
		return nil
	}
	if alter.Action == "remove_ttl" || len(alter.TTL) > 0 {
		s.applyTTLAlter(alter, targets)
		return nil
	}
	if alter.Action == "table_option" {
		s.applyTableOptionAlter(alter, targets)
		return nil
	}
	if alterLayoutR6Action(alter.Action) {
		s.applyLayoutR6Alter(alter, targets)
		return nil
	}
	switch alter.Action {
	case "order_by_columns", "force", "enable_keys", "disable_keys":
		s.applyMaintenanceAlter(alter, targets)
		return nil
	case "discard_tablespace", "import_tablespace":
		s.applyTablespaceAlter(alter, targets)
		return nil
	}
	if isPartitionAlterAction(alter.Action) {
		s.applyPartitionOperation(targets, alter, statement)
		return nil
	}
	if alter.Action != "add_columns" || alter.Column == nil || alter.Column.Definition == nil {
		s.invalidateAll(targets)
		return nil
	}
	// TiDB refuses AUTO_RANDOM on ADD COLUMN outright
	// (AutoRandomAlterAddColumn) — a proven refusal keeps the exact
	// pre-state and never fabricates the added member.
	if s.dialect == spec.DialectTiDB {
		if verdict, _ := spec.AlterAutoRandomAddColumnVerdict(alter.Column.Definition); verdict == spec.AutoRandomRefused {
			return nil
		}
	}
	key := s.keyFor(s.schema, targets[0])
	entry := s.entries[key]
	switch {
	case entry == nil || entry.state == tableUnknown:
		if s.schemaStateForTarget(key.schema) == schemaUnknown {
			s.invalidateKey(key)
			return nil
		}
		// A successful ADD COLUMN proves the table exists; the pre-existing
		// shape is unknown, so only existence is definite afterwards.
		s.entries[key] = presentIncompleteEntry(s.effectiveSchema(s.schema, targets[0]), targets[0].Name)
	case entry.state == tableAbsent:
		// The premise (table exists) is already known-broken.
		s.invalidateKey(key)
	case entry.state == tablePresent && entry.shape != nil && entry.shape.Columns != nil:
		def := alter.Column.Definition
		if entry.shape.FindColumn(def.Name) != nil {
			if alter.Options["if_not_exists"] == "true" {
				// IF NOT EXISTS on an existing column is a no-op.
				return nil
			}
			// Duplicate plain ADD can never succeed — do not fabricate the
			// added column, invalidate the table instead.
			s.invalidateKey(key)
			return nil
		}
		// The column and its inline CHECK members are ONE statement
		// result: a proven name collision or missing referenced column
		// refuses everything (3822/1054) — nothing lands; an undecidable
		// arm or name space leaves the column's own fate unprovable.
		switch s.inColumnChecksOutcome(entry.shape, def.Name, alter.Constraints) {
		case inColumnCheckRefused:
			return nil
		case inColumnCheckUndecidable:
			s.invalidateKey(key)
			return nil
		}
		shape := cloneTableSnapshot(entry.shape)
		next := cloneColumn(*def)
		switch {
		case alter.Position == nil:
			shape.Columns = append(shape.Columns, next)
		case alter.Position.Kind == "first":
			shape.Columns = insertColumnAt(shape.Columns, next, 0)
		case alter.Position.Kind == "after":
			idx, ok := positionResolveIndex(shape.Columns, alter.Position, def.Name)
			if !ok || idx < 0 {
				// AFTER a missing column is a failed premise — never publish
				// a guessed position.
				s.invalidateKey(key)
				return nil
			}
			shape.Columns = insertColumnAt(shape.Columns, next, idx+1)
		default:
			s.invalidateKey(key)
			return nil
		}
		s.entries[key] = &batchTableEntry{state: tablePresent, shape: shape, displaySchema: entry.displaySchema, displayTable: entry.displayTable}
		// CHECK members declared inside the added column's definition land
		// with it — or unvouch the collection when the arm cannot decide.
		s.applyInColumnChecks(key, alter.Constraints)
	}
	// present-incomplete stays incomplete: the conditional add proves the
	// column exists, but the shape model cannot express a partial column set.
	return nil
}

// statementVersion returns the ordered state's already-resolved version
// fact — the same identity rules read through statement.Metadata.
func (s *batchState) statementVersion() *spec.VersionIdentity {
	return s.resolvedVersion
}

// applyModifierOnlyAlter publishes the successor of a single
// ALGORITHM=/LOCK= spec: the modifier owns no state transition. A proven
// refusal keeps the exact pre-state; a combinable declaration only proves
// the table exists; an unproven cell (fact-missing or unprobed) carries
// the bounded tombstone.
func (s *batchState) applyModifierOnlyAlter(statement spec.Statement, targets []spec.Table) {
	key := s.keyFor(s.schema, targets[0])
	entry := s.entries[key]
	var table *spec.TableSnapshot
	if entry != nil && entry.state == tablePresent && entry.shape != nil {
		table = entry.shape
	} else if statement.Metadata != nil {
		table = statement.Metadata.TargetTable
	}
	outcome := spec.OnlineDDLOutcomeFor(s.dialect, s.statementVersion(), table, statement.DDL.Alter)
	switch outcome.Verdict {
	case spec.OnlineDDLRefused:
		return
	case spec.OnlineDDLUnproven:
		s.invalidateAll(targets)
		return
	}
	s.publishExecutedAlter(key, entry, targets)
}

// applyMaintenanceAlter publishes the successor of ORDER BY, FORCE, or
// ENABLE/DISABLE KEYS — accepted forms keep the modeled table shape; the
// TiDB FORCE refusal keeps the exact pre-state.
func (s *batchState) applyMaintenanceAlter(alter *spec.Alter, targets []spec.Table) {
	if s.dialect == spec.DialectTiDB && alter.Action == "force" {
		// Probed 8200 — the statement refuses atomically.
		return
	}
	key := s.keyFor(s.schema, targets[0])
	// T15-R2 AC4: ORDER BY/FORCE rebuild the table wholesale; a MyISAM
	// keys toggle rebuilds its indexes — dependent statistics fall.
	if s.dialect == spec.DialectMySQL {
		entry := s.entries[key]
		if entry != nil && entry.state == tablePresent && entry.shape != nil {
			shape := cloneTableSnapshot(entry.shape)
			switch alter.Action {
			case "order_by_columns", "force":
				clearMutationStats(shape)
				clearModifyAffectedStats(shape)
			case "enable_keys", "disable_keys":
				// MyISAM key maintenance rebuilds indexes only — row
				// counts still stand, index cardinality does not. A
				// proven non-MyISAM engine ignores the toggle (server
				// warning), an unproven engine cannot vouch it stayed.
				if engine := shape.Options["engine"]; engine == "" || strings.EqualFold(engine, "myisam") {
					if shape.PrimaryKey != nil {
						shape.PrimaryKey.Cardinality = nil
					}
					for i := range shape.Indexes {
						shape.Indexes[i].Cardinality = nil
					}
				}
			}
			s.entries[key] = &batchTableEntry{state: tablePresent, shape: shape, displaySchema: entry.displaySchema, displayTable: entry.displayTable}
			return
		}
	}
	s.publishExecutedAlter(key, s.entries[key], targets)
}

// applyTablespaceAlter models the whole-table InnoDB tablespace moves
// (T25): a proven native refusal — a partitioned target or a non-InnoDB
// engine — keeps the exact pre-state, and every other premise detaches or
// attaches the data file, so the row-bearing statistics the move touches
// can no longer vouch while the structural shape stays. TiDB refuses the
// actions at the vendor boundary, so nothing transitions there.
func (s *batchState) applyTablespaceAlter(_ *spec.Alter, targets []spec.Table) {
	if s.dialect == spec.DialectTiDB || len(targets) == 0 {
		return
	}
	key := s.keyFor(s.schema, targets[0])
	entry := s.entries[key]
	if entry == nil || entry.state != tablePresent || entry.shape == nil {
		return
	}
	shape := entry.shape
	if shape.Partitioned != nil && *shape.Partitioned {
		// The whole-table form refuses on a partitioned target — the
		// members keep their exact pre-state.
		return
	}
	if shape.Options != nil {
		if engine, ok := shape.Options["engine"]; ok && engine != "" && !strings.EqualFold(engine, "innodb") {
			return
		}
	}
	next := cloneTableSnapshot(shape)
	clearMutationStats(next)
	clearModifyAffectedStats(next)
	s.entries[key] = &batchTableEntry{state: tablePresent, shape: next, displaySchema: entry.displaySchema, displayTable: entry.displayTable}
}

// publishExecutedAlter publishes the existence-only successor every
// accepted no-op-on-model action shares: a proven-present table keeps its
// shape, an unknown table becomes present-incomplete, and a known-absent
// table tombstones — its premise is already broken.
func (s *batchState) publishExecutedAlter(key batchTableKey, entry *batchTableEntry, targets []spec.Table) {
	switch {
	case entry == nil || entry.state == tableUnknown:
		s.entries[key] = presentIncompleteEntry(s.effectiveSchema(s.schema, targets[0]), targets[0].Name)
	case entry.state == tableAbsent:
		s.invalidateKey(key)
	}
	// tablePresent keeps the shape untouched — the action changed nothing
	// the model tracks.
}

// applyTableOptionAlter publishes the successor of a table-option spec:
// proven vendor refusals keep the exact pre-state, catalog-mapped options
// publish their declared effect, and runtime-dependent options leave the
// modeled facts unchanged (they never touch what the model vouches).
func (s *batchState) applyTableOptionAlter(alter *spec.Alter, targets []spec.Table) {
	key := s.keyFor(s.schema, targets[0])
	entry := s.entries[key]
	for name := range alter.Options {
		if spec.AlterTableOptionOutcome(s.dialect, name) == spec.TableOptionVendorRefused {
			return
		}
	}
	// TiDB layout options share one verdict across rule and state: a
	// proven refusal keeps the exact pre-state, an unproven premise
	// unvouches only the option's catalog value (the table stays), and
	// an applied option projects its catalog-effective value.
	unvouched := map[string]bool{}
	if s.dialect == spec.DialectTiDB && t23AlterHasLayoutOption(alter) {
		if entry == nil || entry.state != tablePresent || entry.shape == nil {
			// The target's existence or shape is unproven — an option
			// whose outcome needs old facts can neither prove refusal nor
			// claim the statement landed. Target-independent refusals
			// (pre_split, int64 overflow) still hold though.
			for _, name := range t23AlterLayoutOptionKeys {
				if _, ok := alter.Options[name]; !ok {
					continue
				}
				verdict, _ := spec.AlterLayoutOptionOutcome(name, alter.Options[name], spec.AlterLayoutFacts{})
				if verdict == spec.AutoRandomRefused {
					return
				}
			}
			return
		}
		facts := s.alterLayoutFacts(entry.shape)
		for _, name := range t23AlterLayoutOptionKeys {
			value, ok := alter.Options[name]
			if !ok {
				continue
			}
			verdict, _ := spec.AlterLayoutOptionOutcome(name, value, facts)
			switch verdict {
			case spec.AutoRandomRefused:
				return
			case spec.AutoRandomUndecidable:
				unvouched[name] = true
			case spec.AutoRandomOK:
				// A non-FORCE rebase stores max(declared, nextGlobalID)
				// — the applied base is a runtime value, not the
				// authored request.
				if name == "auto_random_base" && alter.Options["auto_random_base_force"] != "true" {
					unvouched[name] = true
				}
			}
		}
	}
	if s.dialect == spec.DialectTiDB {
		if charset := alter.Options["convert_to_charset"]; charset != "" {
			// TiDB's own conversion arm: a refused target keeps the exact
			// pre-state (8200); an unprobed target tombstones — the option
			// name is consumed but this target pair is not.
			switch spec.TiDBCharsetConversionOutcome(charset) {
			case spec.OnlineDDLRefused:
				return
			case spec.OnlineDDLUnproven:
				s.invalidateAll(targets)
				return
			}
		}
	}
	switch {
	case entry == nil || entry.state == tableUnknown:
		s.entries[key] = presentIncompleteEntry(s.effectiveSchema(s.schema, targets[0]), targets[0].Name)
	case entry.state == tableAbsent:
		s.invalidateKey(key)
	case entry.state == tablePresent && entry.shape != nil:
		shape := cloneTableSnapshot(entry.shape)
		applyTableOptionEffects(s.dialect, alter, shape)
		// T15-R2 AC4: a physically rebuilding option recomputes the
		// server statistics — the cached values can no longer vouch.
		if alterOptionRebuilds(alter) {
			clearMutationStats(shape)
			clearModifyAffectedStats(shape)
		}
		// An undecidable layout option may have applied or been refused —
		// the table stays but its catalog value is unvouched, so the
		// projected key is dropped rather than guessed either way.
		for name := range unvouched {
			delete(shape.Options, name)
		}
		s.entries[key] = &batchTableEntry{state: tablePresent, shape: shape, displaySchema: entry.displaySchema, displayTable: entry.displayTable}
	}
}

// applyTableOptionEffects applies the catalog-mapped option effects of a
// table-option spec onto a working shape — the same function the
// multi-action successor calls after structural actions. Only options
// with a probed catalog effect write; the rest are declared-but-inert.
func applyTableOptionEffects(dialect spec.Dialect, alter *spec.Alter, shape *spec.TableSnapshot) {
	if shape.Options == nil {
		shape.Options = map[string]string{}
	}
	if dialect == spec.DialectMySQL {
		if value, ok := alter.Options["engine"]; ok && value != "" {
			shape.Options["engine"] = value
		}
		if value, ok := alter.Options["row_format"]; ok && value != "" {
			shape.Options["row_format"] = value
		}
		if value, ok := alter.Options["charset"]; ok && value != "" {
			// A bare DEFAULT CHARACTER SET re-derives the collation from
			// the version-dependent charset default — the catalog value is
			// never the declared text, so the collation fact is unvouched.
			shape.Options["charset"] = value
			delete(shape.Options, "collation")
		}
		if value, ok := alter.Options["collate"]; ok && value != "" {
			shape.Options["collation"] = value
			if charset := charsetOfCollation(value); charset != "" {
				shape.Options["charset"] = charset
			}
		}
		if value, ok := alter.Options["auto_increment"]; ok && value != "" {
			applyAutoIncrementSeed(shape, value)
		}
	}
	if dialect == spec.DialectTiDB {
		// AUTO_ID_CACHE stores the declared value verbatim
		// (AlterTableAutoIDCache) — reachable only after the shared
		// verdict proved the XOR-1 boundary does not refuse.
		if value, ok := alter.Options["auto_id_cache"]; ok && value != "" {
			shape.Options["auto_id_cache"] = value
		}
		// SHARD_ROW_ID_BITS stores the clamped effective value — the
		// dispatch clamps >15 before ShardRowID records it.
		if value, ok := alter.Options["shard_row_id_bits"]; ok && value != "" {
			if n, err := strconv.ParseUint(strings.TrimSpace(value), 10, 64); err == nil && n > 15 {
				shape.Options["shard_row_id_bits"] = "15"
			} else {
				shape.Options["shard_row_id_bits"] = value
			}
		}
		// AUTO_RANDOM_BASE lands only with FORCE — otherwise the applied
		// base is max(declared, nextGlobalID), a runtime value the model
		// cannot vouch for; the shared verdict unvouches it instead.
		if value, ok := alter.Options["auto_random_base"]; ok && value != "" &&
			alter.Options["auto_random_base_force"] == "true" {
			shape.Options["auto_random_base"] = value
		}
	}
	// CONVERT TO lands on both dialects: MySQL rewrites every string
	// column; TiDB accepts only the utf8mb4 family, which is the same
	// publication (refused targets never reach here — the vendor-refusal
	// gate keeps the pre-state).
	if charset, ok := alter.Options["convert_to_charset"]; ok && charset != "" {
		collate := alter.Options["convert_to_collate"]
		shape.Options["charset"] = charset
		if collate != "" {
			shape.Options["collation"] = collate
		} else {
			delete(shape.Options, "collation")
		}
		for i := range shape.Columns {
			if columnTypeFamilyLocal(shape.Columns[i]) != "string" {
				continue
			}
			shape.Columns[i].Charset = charset
			shape.Columns[i].Collation = collate
		}
	}
	// COMMENT lands on both dialects (probed TiDB accepts and applies).
	if value, ok := alter.Options["comment"]; ok {
		if shape.Table == nil {
			shape.Table = &spec.Table{}
		}
		shape.Table.Comment = value
	}
}

// alterOptionRebuilds reports whether any declared option forces a
// physical table rebuild on MySQL — engine/row-format/layout compression,
// encryption, key block size, tablespace, and CONVERT rewrites. Instant
// declarations (default charset/collation, auto_increment, comment,
// stats directives, insert_method) do not rebuild.
func alterOptionRebuilds(alter *spec.Alter) bool {
	for _, name := range []string{
		"engine", "row_format", "key_block_size", "compression",
		"encryption", "tablespace", "convert_to_charset", "convert_to_collate",
	} {
		if _, ok := alter.Options[name]; ok {
			return true
		}
	}
	return false
}

// charsetOfCollation derives the charset a collation name binds — the
// catalog naming convention is <charset>_<rest>, deterministic by
// construction.
func charsetOfCollation(collation string) string {
	idx := strings.IndexByte(collation, '_')
	if idx <= 0 {
		return ""
	}
	return collation[:idx]
}

// applyAutoIncrementSeed publishes a declared AUTO_INCREMENT only when it
// raises the observed seed — the server clamps a lower declaration to the
// current seed, never decreasing it. A missing seed fact publishes the
// declared value only when the table actually carries an auto-increment
// column; otherwise the declaration is a no-op.
func applyAutoIncrementSeed(shape *spec.TableSnapshot, declared string) {
	hasAutoColumn := false
	for _, column := range shape.Columns {
		if column.AutoIncrement {
			hasAutoColumn = true
			break
		}
	}
	if !hasAutoColumn {
		return
	}
	declaredValue, err := strconv.ParseInt(strings.TrimSpace(declared), 10, 64)
	if err != nil {
		return
	}
	current, err := strconv.ParseInt(strings.TrimSpace(shape.Options["auto_increment"]), 10, 64)
	if err == nil && declaredValue <= current {
		return
	}
	shape.Options["auto_increment"] = strconv.FormatInt(declaredValue, 10)
}

// columnTypeFamilyLocal maps a column's declared type onto the charset-
// carrying family CONVERT TO rewrites.
func columnTypeFamilyLocal(column spec.Column) string {
	t := strings.ToLower(strings.TrimSpace(column.Type))
	switch {
	case strings.HasPrefix(t, "char"), strings.HasPrefix(t, "varchar"),
		strings.HasPrefix(t, "text"), strings.HasPrefix(t, "tinytext"),
		strings.HasPrefix(t, "mediumtext"), strings.HasPrefix(t, "longtext"),
		strings.HasPrefix(t, "enum"), strings.HasPrefix(t, "set"):
		return "string"
	default:
		return t
	}
}

// applyCreateIndex appends a fully audited standalone CREATE INDEX to a
// known-complete shape. Conditional success on an unknown target proves the
// table exists (present-incomplete); on a confirmed-absent target or with a
// premise already broken (duplicate index name, missing referenced column)
// the entry invalidates instead of fabricating an index.
func (s *batchState) applyCreateIndex(statement spec.Statement) {
	ddl := statement.DDL
	targets := ddl.TableTargets()
	if len(targets) == 0 || ddl.Table == nil {
		return
	}
	for _, alter := range ddl.Alter {
		// An authored `primary` member name is natively refused (1280)
		// before the table is touched — the entry keeps whatever state
		// it held rather than publishing present-incomplete over a
		// statement that provably did nothing.
		if alter.Action == "create_index" && alter.Index != nil &&
			alter.Index.Definition != nil && authoredPrimaryMemberName(alter.Index.Definition) {
			return
		}
	}
	key := s.keyFor(s.schema, targets[0])
	entry := s.entries[key]
	if !fullyAuditedStatement(s.dialect, statement) || (entry != nil && entry.state == tableAbsent) {
		s.invalidateKey(key)
		return
	}
	if entry == nil || entry.state == tableUnknown {
		s.entries[key] = presentIncompleteEntry(s.effectiveSchema(s.schema, targets[0]), targets[0].Name)
		return
	}
	if entry.shape == nil || entry.shape.Columns == nil {
		return
	}
	// The upstream `!= Disable` cache gate guards CREATE INDEX too: a
	// proven non-Disable status refuses (pre-state stands), an
	// unobserved status unvouches the shape rather than presuming the
	// gate passed (issue #102 R7).
	switch s.cacheGuardOutcome(entry) {
	case spec.AutoRandomRefused:
		return
	case spec.AutoRandomUndecidable:
		s.entries[key] = presentIncompleteEntry(s.effectiveSchema(s.schema, targets[0]), targets[0].Name)
		return
	}
	// An unvouched member set can never vouch for the merged collection —
	// keep the entry rather than merge into a shape that cannot be read.
	// An unproven name space is different: the CREATE INDEX member itself
	// is authored, so it merges and preserves member truth; the surviving
	// IndexNamesUnknown flag keeps name-keyed readers honest, while the
	// collision check below still refuses a provable duplicate name.
	if entry.shape.IndexesUnknown {
		return
	}
	for _, alter := range ddl.Alter {
		if alter.Action != "create_index" || alter.Index == nil || alter.Index.Definition == nil {
			continue
		}
		def := alter.Index.Definition
		if entry.shape.FindProvenIndex(def.Name) != nil {
			// A member provably holds the authored name — the create
			// refuses 1061 outright (or IF NOT EXISTS no-ops); either
			// way the table is provably unchanged, so the entry keeps
			// its facts.
			return
		}
		if pkName, proven := spec.PrimaryKeyObjectName(entry.shape); proven &&
			strings.EqualFold(pkName, def.Name) {
			// The authored name collides with the PK object's actual
			// stored name — the create refuses 1061, provably unchanged.
			return
		}
		if _, nameProven := spec.PrimaryKeyObjectName(entry.shape); !nameProven &&
			(entry.shape.HasPrimaryKey() || entry.shape.PrimaryKeyUnknown) {
			// PK presence or its stored name is unproven — a hidden 1061
			// against a maybe-present PK object cannot be ruled out, so
			// membership stays unvouched.
			s.markIndexesUnknown(key)
			return
		}
		if entry.shape.HasUnprovenIndexName() {
			// A member whose real stored name is unproven may already
			// hold the authored name — the create either landed or
			// refused on the hidden 1061, so membership is unprovable;
			// unvouch the member set rather than append a member the
			// statement may never have created.
			s.markIndexesUnknown(key)
			return
		}
		for _, column := range def.Columns {
			if entry.shape.FindColumn(column) == nil {
				s.invalidateKey(key)
				return
			}
		}
	}
	shape := cloneTableSnapshot(entry.shape)
	for _, alter := range ddl.Alter {
		if alter.Action != "create_index" || alter.Index == nil || alter.Index.Definition == nil {
			continue
		}
		index := cloneIndex(*alter.Index.Definition)
		shape.Indexes = append(shape.Indexes, index)
	}
	s.entries[key] = &batchTableEntry{state: tablePresent, shape: shape, displaySchema: entry.displaySchema, displayTable: entry.displayTable}
}
