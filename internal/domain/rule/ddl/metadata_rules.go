// Package ddl defines Tier-1 DDL rules.
package ddl

import (
	"context"
	"fmt"
	"strings"

	"github.com/Fanduzi/DeltaScope/internal/domain/policy"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

const (
	// gapReasonUnknownTableState marks statements whose target table state the
	// ordered batch view could not establish (no provider snapshot, no
	// reliable in-batch derivation, a withheld member collection, or a
	// contaminated entry). The frozen gap vocabulary has no separate
	// "incomplete structure" reason — unknown member facts report the same
	// unknown-state reason with narrower required_facts.
	gapReasonUnknownTableState = "unknown_table_state"
)

// MySQL/TiDB ordered-state gaps and PostgreSQL target gaps quote different premises.
// Each PostgreSQL rule owns its exact observation contract.
func orderedGapDialect(dialect spec.Dialect) bool {
	return dialect == spec.DialectMySQL || dialect == spec.DialectTiDB
}

type tableExistenceRule struct {
	ruleID       string
	requireExist bool
	level        rule.Level
}

func newTableExistenceRule(ruleID string, requireExist bool, fallbackLevel rule.Level, cfg policy.RulePolicy) (rule.StatementRule, error) {
	return tableExistenceRule{
		ruleID:       ruleID,
		requireExist: requireExist,
		level:        configuredLevel(cfg, fallbackLevel),
	}, nil
}

func (r tableExistenceRule) ID() string { return r.ruleID }

func (r tableExistenceRule) AppliesTo(statement spec.Statement) bool {
	if appliesToCreateTable(statement) {
		return !r.requireExist
	}
	if appliesToAlterTable(statement) {
		return r.requireExist
	}
	return false
}

func (r tableExistenceRule) Evaluate(ctx context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	if r.requireExist && pgSetWithoutOIDs(statement) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		reason, _ := assessPGSetWithoutOIDs(statement)
		if reason == "" {
			return nil, nil
		}
		message := "PostgreSQL SET WITHOUT OIDS requires an existing table"
		if reason == "relation_wrong_kind" {
			message = "PostgreSQL SET WITHOUT OIDS requires a table or foreign table target"
		}
		return []rule.Finding{{Level: r.level, Message: message,
			Metadata: map[string]any{"table": statement.DDL.Table.Name, "schema": statement.DDL.Table.Schema,
				"action": "set_without_oids", "exists": reason != "relation_absent", "reason_code": reason},
		}}, nil
	}
	if r.requireExist && statement.Dialect == spec.DialectPostgreSQL && statement.DDL.PGTableIfExists {
		return nil, ctx.Err()
	}
	snapshot, ok := targetTableSnapshot(statement)
	if !ok || snapshot == nil {
		return nil, nil
	}

	switch {
	case r.requireExist && !snapshot.Exists:
		return []rule.Finding{{
			Level:      r.level,
			Message:    fmt.Sprintf("table %q does not exist in the target schema", statement.DDL.Table.Name),
			Suggestion: "create the table first or run the audit without metadata mode if live schema checks are unavailable",
			Metadata: map[string]any{
				"table":  statement.DDL.Table.Name,
				"exists": false,
			},
		}}, nil
	case !r.requireExist && snapshot.Exists && statement.DDL.Options["if_not_exists"] != "true":
		// CREATE TABLE IF NOT EXISTS arms the conditional form: a
		// proven-present destination is a native no-op, not a violation.
		// The gap on an unvouched destination still fires — the statement
		// could not be decided either way.
		return []rule.Finding{{
			Level:      r.level,
			Message:    fmt.Sprintf("table %q already exists in the target schema", statement.DDL.Table.Name),
			Suggestion: "rename the table, switch to ALTER TABLE, or remove metadata mode if existence checks are not desired",
			Metadata: map[string]any{
				"table":  statement.DDL.Table.Name,
				"exists": true,
			},
		}}, nil
	default:
		return nil, nil
	}
}

// EvidenceGaps reports the table-existence fact this rule needed but could not
// establish. A nil or absent snapshot is definite evidence (the rule either
// fires or stays silent on purpose); only an unknown target state is a gap.
func (r tableExistenceRule) EvidenceGaps(statement spec.Statement) []rule.EvidenceGap {
	if !r.AppliesTo(statement) {
		return nil
	}
	if r.requireExist && pgSetWithoutOIDs(statement) {
		if _, missing := assessPGSetWithoutOIDs(statement); missing != "" {
			return []rule.EvidenceGap{{ReasonCode: "unproven_alter_table_relation", RequiredFacts: []string{missing}}}
		}
		return nil
	}
	if r.requireExist && statement.Dialect == spec.DialectPostgreSQL && statement.DDL.PGTableIfExists {
		if missing := pgGuardedAlterTableMissingFact(statement); missing != "" {
			return []rule.EvidenceGap{{ReasonCode: "unproven_alter_table_relation", RequiredFacts: []string{missing}}}
		}
		return nil
	}
	if !orderedGapDialect(statement.Dialect) {
		return nil
	}
	snapshot, ok := targetTableSnapshot(statement)
	if ok && snapshot != nil {
		return nil
	}
	return []rule.EvidenceGap{{
		ReasonCode:    gapReasonUnknownTableState,
		RequiredFacts: []string{"target_table.existence"},
	}}
}

func pgSetWithoutOIDs(statement spec.Statement) bool {
	return statement.Dialect == spec.DialectPostgreSQL && statement.DDL != nil && len(statement.DDL.Alter) == 1 &&
		statement.DDL.Alter[0].Action == "set_without_oids"
}

func assessPGSetWithoutOIDs(statement spec.Statement) (reason, missing string) {
	if !pgConstraintTargetVersionKnown(statement) {
		return "", "instance.version"
	}
	if statement.DDL.PGTableCatalogQualified {
		return "", "target_table.pg_database"
	}
	if statement.DDL.Table == nil || statement.DDL.Table.Schema == "" {
		return "", "target_table.pg_relation"
	}
	exists, known := pgAlterRelation(statement)
	if !known {
		return "", "target_table.pg_relation"
	}
	if !exists {
		if statement.DDL.PGTableIfExists {
			return "", ""
		}
		return "relation_absent", ""
	}
	switch statement.Metadata.TargetTable.PGRelation.Kind {
	case "r", "p", "f":
		return "", ""
	default:
		return "relation_wrong_kind", ""
	}
}

type alterObjectExistenceRule struct {
	ruleID         string
	actions        []string
	objectLabel    string
	forbidIfExists bool
	selectName     func(spec.Alter) string
	checkExists    func(spec.Statement, *spec.TableSnapshot, string) bool
	level          rule.Level
	// primaryResolves marks the index-label variant whose checkExists
	// resolves a `PRIMARY` target through the primary-key identity facts —
	// that target needs no member name space, so the collection-unknown
	// skip must not suppress it.
	primaryResolves bool
}

func newAlterObjectExistenceRule(ruleID string, actions []string, objectLabel string, forbidIfExists bool, fallbackLevel rule.Level, cfg policy.RulePolicy, selectName func(spec.Alter) string, checkExists func(spec.Statement, *spec.TableSnapshot, string) bool) (alterObjectExistenceRule, error) {
	return alterObjectExistenceRule{
		ruleID:         ruleID,
		actions:        actions,
		objectLabel:    objectLabel,
		forbidIfExists: forbidIfExists,
		selectName:     selectName,
		checkExists:    checkExists,
		level:          configuredLevel(cfg, fallbackLevel),
	}, nil
}

func (r alterObjectExistenceRule) ID() string { return r.ruleID }

func (r alterObjectExistenceRule) AppliesTo(statement spec.Statement) bool {
	if r.ruleID == ruleIDAlterAddIndexExistsForbid {
		if pgNamedAddCheck(statement) && pgConstraintTargetVersionKnown(statement) && spec.PGOrdinaryTableBound(statement) {
			return false // A CHECK uses the table's constraint namespace.
		}
		if index := boundPGConstraintUsingIndex(statement); index != nil && index.Kind == "i" && index.IndexKnown && index.OnTable && statement.DDL.Alter[0].Name == index.Name {
			return false // Attaching under the index's existing name needs no rename.
		}
	}
	if action := r.pgColumnIdentityAction(statement); action != "" {
		return pgColumnIdentityAction(statement, action)
	}
	return len(r.actions) > 0 && len(matchingAlterObjectActions(statement, r.actions...)) > 0
}

func (r alterObjectExistenceRule) pgColumnIdentityAction(statement spec.Statement) string {
	if statement.Dialect == spec.DialectPostgreSQL {
		switch r.ruleID {
		case ruleIDAlterAddColumnExistsForbid:
			return "add_column"
		case ruleIDAlterRenameColumnExistsRequire:
			return "rename_column"
		}
	}
	return ""
}

func (r alterObjectExistenceRule) Evaluate(ctx context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if statement.Dialect == spec.DialectPostgreSQL && r.ruleID == ruleIDAlterDropColumnExistsRequire {
		return r.evaluatePGDropColumn(ctx, statement)
	}
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	if action := r.pgColumnIdentityAction(statement); action != "" {
		return evaluatePGColumnIdentity(ctx, statement, action, r.ruleID, r.level)
	}
	snapshot, ok := targetTableSnapshot(statement)
	if name := r.repeatedAddColumn(statement); name != "" {
		return []rule.Finding{{
			Level: r.level, Message: fmt.Sprintf("column %q is declared more than once in ALTER TABLE", name),
			Suggestion: "keep a single ADD declaration for the column",
			Metadata:   map[string]any{"table": metadataTargetTableName(statement, snapshot), "action": "add_columns", "name": name, "reason_code": "repeated_add_column"},
		}}, nil
	}
	// A present table with nil Columns means the column shape was not
	// provided — column-member existence checks must skip rather than
	// fabricate absent members. Index members are not gated on Columns: a
	// loaded-but-empty Indexes set is authoritative for the provider — but a
	// projection that cannot vouch for indexes (IndexesUnknown) must skip
	// the same way — including a vouched member set whose stored names are
	// unproven (IndexNamesUnknown), where an unmatched name must never
	// read as confirmed absence. The skip is per-target: a `PRIMARY`
	// target on the resolving variant answers from the primary-key
	// identity facts and needs no member name space.
	if !ok || snapshot == nil || !snapshot.Exists ||
		(r.objectLabel == "column" && snapshot.Columns == nil) {
		return nil, nil
	}

	findings := make([]rule.Finding, 0)
	tableName := metadataTargetTableName(statement, snapshot)
	for _, alter := range matchingAlterObjectActions(statement, r.actions...) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := r.selectName(alter)
		if name == "" {
			continue
		}
		if r.objectLabel == "index" && (!r.primaryResolves || !strings.EqualFold(name, "primary")) {
			// Name-keyed existence is per-target: an unvouched name space
			// answers nothing for an unmatched name, while a provable
			// binding — a member name or the PK object's actual stored
			// name — answers even when a sibling's name is unproven.
			if !snapshotHasIndex(statement, snapshot, name) &&
				(snapshot.IndexesUnknown || snapshot.HasUnprovenIndexName()) {
				continue
			}
		}
		if r.objectLabel == "foreign_key" {
			// Same per-target premise on the constraint collection: an
			// unprovided, unvouched, or member-name-unproven constraint
			// space withholds every name-keyed absence answer.
			if !snapshotHasForeignKeyConstraint(statement, snapshot, name) &&
				snapshot.ForeignKeyNameSpaceUnvouched() {
				continue
			}
		}
		exists := r.checkExists(statement, snapshot, name)
		if r.forbidIfExists && exists {
			findings = append(findings, rule.Finding{
				Level:      r.level,
				Message:    fmt.Sprintf("%s %q already exists on table %q", r.objectLabel, name, tableName),
				Suggestion: fmt.Sprintf("pick a different %s name or remove the duplicate add operation", r.objectLabel),
				Metadata: map[string]any{
					"table":  tableName,
					"action": alter.Action,
					"name":   name,
					"exists": true,
				},
			})
			continue
		}
		if !r.forbidIfExists && !exists {
			findings = append(findings, rule.Finding{
				Level:      r.level,
				Message:    fmt.Sprintf("%s %q does not exist on table %q", r.objectLabel, name, tableName),
				Suggestion: fmt.Sprintf("fix the %s name or refresh metadata before auditing this change", r.objectLabel),
				Metadata: map[string]any{
					"table":  tableName,
					"action": alter.Action,
					"name":   name,
					"exists": false,
				},
			})
		}
	}
	return findings, nil
}

func (r alterObjectExistenceRule) repeatedAddColumn(statement spec.Statement) string {
	if r.ruleID != ruleIDAlterAddColumnExistsForbid || !orderedGapDialect(statement.Dialect) || statement.Unsupported != nil {
		return ""
	}
	return spec.RepeatedAlterAddColumn(statement.DDL)
}

// EvidenceGaps reports missing member-existence evidence for every rule in
// this shared class on the ordered-state path. The knowledge premise mirrors
// Evaluate exactly: a rule that skips because its member collection is
// unknown must also report the gap, so "not checked" can never read as
// "checked". A confirmed-absent table is a settled parent failure and adds
// no member gap.
func (r alterObjectExistenceRule) EvidenceGaps(statement spec.Statement) []rule.EvidenceGap {
	if statement.Dialect == spec.DialectPostgreSQL && r.ruleID == ruleIDAlterDropColumnExistsRequire {
		return pgDropColumnEvidenceGaps(statement)
	}
	if action := r.pgColumnIdentityAction(statement); action != "" {
		if pgColumnIdentityAction(statement, action) {
			return pgColumnIdentityGaps(statement, action, r.ruleID)
		}
		return nil
	}
	if !orderedGapDialect(statement.Dialect) || !r.AppliesTo(statement) || r.repeatedAddColumn(statement) != "" {
		return nil
	}
	snapshot, ok := targetTableSnapshot(statement)
	if ok && snapshot != nil && snapshot.Exists {
		switch r.objectLabel {
		case "index":
			return r.indexMemberExistenceGaps(statement, snapshot)
		case "foreign_key":
			return r.fkMemberExistenceGaps(statement, snapshot)
		}
	}
	return memberExistenceGaps(snapshot, ok, r.objectLabel)
}

// indexMemberExistenceGaps mirrors the per-target skip premise in Evaluate:
// an unvouched member set withholds every name, but a provable target name
// answers even while a sibling member's stored name stays unproven — the
// collection gap is owed only for a target whose name has no proven match.
func (r alterObjectExistenceRule) indexMemberExistenceGaps(
	statement spec.Statement, snapshot *spec.TableSnapshot) []rule.EvidenceGap {
	if !snapshot.IndexesUnknown {
		answerable := true
		for _, alter := range matchingAlterObjectActions(statement, r.actions...) {
			name := r.selectName(alter)
			if name == "" {
				continue
			}
			// A `primary` target on the resolving variant answers from the
			// primary-key identity facts — but it still owes the member
			// collection while a member may literally own the name, which
			// is exactly the ambiguous-binding case.
			if r.primaryResolves && strings.EqualFold(name, "primary") {
				if indexPrimaryMemberMayOwnName(statement, snapshot) {
					answerable = false
					break
				}
				continue
			}
			// Mirrors the per-target skip in Evaluate: a target with no
			// proven binding owes the member facts only while some member
			// name is unvouched — including the PK object's actual stored
			// name, which a renamed pk2 answers through.
			if !snapshotHasIndex(statement, snapshot, name) && snapshot.HasUnprovenIndexName() {
				answerable = false
				break
			}
		}
		if answerable {
			return nil
		}
	}
	return []rule.EvidenceGap{{
		ReasonCode:    gapReasonUnknownTableState,
		RequiredFacts: []string{"target_table.indexes"},
	}}
}

// fkMemberExistenceGaps mirrors the per-target skip premise in Evaluate:
// a proven member name answers under an otherwise unvouched constraint
// space — an unmodeled CHECK sibling marks the collection unknown without
// hiding the proven binding — so the collection gap is owed only for a
// target whose name has no proven match while the space may hide it.
func (r alterObjectExistenceRule) fkMemberExistenceGaps(
	statement spec.Statement, snapshot *spec.TableSnapshot) []rule.EvidenceGap {
	if !snapshot.ForeignKeyNameSpaceUnvouched() {
		return nil
	}
	for _, alter := range matchingAlterObjectActions(statement, r.actions...) {
		name := r.selectName(alter)
		if name == "" {
			continue
		}
		if !snapshotHasForeignKeyConstraint(statement, snapshot, name) {
			return []rule.EvidenceGap{{
				ReasonCode:    gapReasonUnknownTableState,
				RequiredFacts: []string{"target_table.constraints"},
			}}
		}
	}
	return nil
}

type alterPrimaryKeyExistenceRule struct {
	ruleID string
	level  rule.Level
}

func newAlterPrimaryKeyExistenceRule(ruleID string, fallbackLevel rule.Level, cfg policy.RulePolicy) (rule.StatementRule, error) {
	return alterPrimaryKeyExistenceRule{
		ruleID: ruleID,
		level:  configuredLevel(cfg, fallbackLevel),
	}, nil
}

func (r alterPrimaryKeyExistenceRule) ID() string { return r.ruleID }

func (r alterPrimaryKeyExistenceRule) AppliesTo(statement spec.Statement) bool {
	return len(matchingDropPrimaryKeyActions(statement)) > 0
}

func (r alterPrimaryKeyExistenceRule) Evaluate(ctx context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	snapshot, ok := targetTableSnapshot(statement)
	// Missing or confirmed-absent table facts stay silent instead of
	// fabricating a missing-key finding.
	if !ok || snapshot == nil || !snapshot.Exists {
		return nil, nil
	}
	// TiDB routes DROP PRIMARY KEY through dropIndex(…, "PRIMARY")
	// member-first — a proven member literally named `primary` owns the
	// target and drops without the PK, and an unvouched member space
	// leaves the binding ambiguous. Neither is a proven PK-absent
	// premise, so neither fires the blocker. The PK side answers
	// existence only while it actually binds `primary` — a renamed object
	// (pk2) frees the name, and the freed name is a proven-missing
	// target exactly like a proven-absent PK (1091 verified on v8.5.0).
	// The name-keyed premise is the shared binding itself — a decided
	// binding answers the target's existence outright regardless of
	// unproven PK-side flags (a freed `primary` is still 1091 while the
	// constraint set stays unvouched, since the object's stored name
	// carries its own proof). The routing applies only to a genuine
	// name-keyed DROP PRIMARY KEY action — a drop_constraint-derived
	// match routes by constraint identity, so its premise stays plain
	// PK existence and unvouched PK/constraint facts still gate it.
	if len(matchingAlterActions(statement, "drop_primary_key")) > 0 {
		switch spec.ResolvePrimaryNameBinding(statement.Dialect, snapshot) {
		case spec.PrimaryNameBindsMember, spec.PrimaryNameBindsAmbiguous:
			return nil, nil
		case spec.PrimaryNameBindsPK:
			if snapshot.HasPrimaryKey() {
				return nil, nil
			}
		}
	} else if snapshot.PrimaryKeyUnknown || snapshot.HasPrimaryKey() {
		return nil, nil
	}
	return []rule.Finding{{
		Level:      r.level,
		Message:    fmt.Sprintf("primary key does not exist on table %q", statement.DDL.Table.Name),
		Suggestion: "remove the drop primary key action or refresh metadata before auditing this change",
		Metadata: map[string]any{
			"table":  statement.DDL.Table.Name,
			"action": "drop_primary_key",
			"exists": false,
		},
	}}, nil
}

// EvidenceGaps reports the primary-key fact this rule needed but could not
// establish. Only the require-presence variant opts in; the forbid variant
// bans the action outright and needs no member facts. A confirmed-absent
// table is a settled parent failure — no member gap is emitted.
func (r alterPrimaryKeyExistenceRule) EvidenceGaps(statement spec.Statement) []rule.EvidenceGap {
	if r.ruleID != ruleIDAlterDropPrimaryKeyExistsRequire ||
		!orderedGapDialect(statement.Dialect) || !r.AppliesTo(statement) {
		return nil
	}
	snapshot, ok := targetTableSnapshot(statement)
	if !ok || snapshot == nil {
		return []rule.EvidenceGap{{
			ReasonCode:    gapReasonUnknownTableState,
			RequiredFacts: []string{"target_table.primary_key", "target_table.existence"},
		}}
	}
	if !snapshot.Exists {
		return nil
	}
	// Member-first routing leaves the binding ambiguous while either side
	// is unproven — an unvouched member space may hide a `primary` member
	// (member collection fact — TiDB only, since MySQL reserves the name
	// outright), and a withheld PK object name, handle/clustered answer,
	// or unvouched PK/constraint truth may hide the PK side (primary-key
	// identity fact). The suppressed finding owes exactly the facts it
	// could not prove — no unrelated gap. A drop_constraint-derived match
	// routes by constraint identity, so only the PK fact gates it.
	pkSideUnproven := snapshot.PrimaryKeyUnknown ||
		snapshot.PrimaryKeyHandleUnknown ||
		(snapshot.PrimaryKey != nil && snapshot.PrimaryKey.NameUnknown)
	if len(matchingAlterActions(statement, "drop_primary_key")) > 0 {
		if spec.ResolvePrimaryNameBinding(statement.Dialect, snapshot) == spec.PrimaryNameBindsAmbiguous {
			var facts []string
			if statement.Dialect == spec.DialectTiDB && snapshot.IndexNameSpaceUnvouched() {
				facts = append(facts, "target_table.indexes")
			}
			if pkSideUnproven {
				facts = append(facts, "target_table.primary_key")
			}
			if len(facts) > 0 {
				return []rule.EvidenceGap{{
					ReasonCode:    gapReasonUnknownTableState,
					RequiredFacts: facts,
				}}
			}
		}
		// A decided binding — member-owned, PK-bound, or a freed name —
		// resolves the name-keyed target without consulting the unproven
		// PK-side facts, so it owes no primary_key gap.
		return nil
	}
	if pkSideUnproven {
		return []rule.EvidenceGap{{
			ReasonCode:    gapReasonUnknownTableState,
			RequiredFacts: []string{"target_table.primary_key"},
		}}
	}
	return nil
}

func matchingAlterObjectActions(statement spec.Statement, actions ...string) []spec.Alter {
	matched := matchingAlterActions(statement, actions...)
	if len(matched) > 0 {
		return matched
	}
	return matchingStandaloneDDLActions(statement, actions...)
}

func metadataTargetTableName(statement spec.Statement, snapshot *spec.TableSnapshot) string {
	if statement.DDL != nil && statement.DDL.Table != nil && statement.DDL.Table.Name != "" {
		return statement.DDL.Table.Name
	}
	if snapshot != nil && snapshot.Table != nil && snapshot.Table.Name != "" {
		return snapshot.Table.Name
	}
	return ""
}

func matchingDropPrimaryKeyActions(statement spec.Statement) []spec.Alter {
	matches := matchingAlterActions(statement, "drop_primary_key")
	if len(matches) > 0 {
		return matches
	}
	snapshot, ok := targetTableSnapshot(statement)
	if !ok || snapshot == nil {
		return nil
	}
	constraintName := primaryKeyConstraintName(snapshot)
	if constraintName == "" {
		return nil
	}
	for _, alter := range matchingAlterActions(statement, "drop_constraint") {
		sameName := alter.Name == constraintName
		if statement.Dialect != spec.DialectPostgreSQL {
			sameName = strings.EqualFold(alter.Name, constraintName)
		}
		if alter.Name != "" && sameName {
			matches = append(matches, spec.Alter{Action: "drop_primary_key", Name: alter.Name})
		}
	}
	return matches
}

func primaryKeyConstraintName(snapshot *spec.TableSnapshot) string {
	for _, constraint := range snapshot.Constraints {
		if constraint.Type == "primary_key" && constraint.Name != "" {
			return constraint.Name
		}
	}
	if snapshot.PrimaryKey != nil && !snapshot.PrimaryKeyUnknown {
		// The constraint identity stays PRIMARY across index renames —
		// verified constraint_named_PRIMARY=1 after RENAME INDEX `PRIMARY`
		// TO pk2 on TiDB v8.5.0 — so it is never the object's stored name.
		return "PRIMARY"
	}
	return ""
}

// alterColumnPositionExistsRule requires the AFTER relative column of a
// positioned add_columns/modify_column/change_column action to exist on the
// target table. FIRST carries no relative-column premise, so the rule only
// applies when at least one action declares an AFTER reference.
type alterColumnPositionExistsRule struct {
	inner alterObjectExistenceRule
}

func newAlterColumnPositionExistsRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	inner, err := newAlterObjectExistenceRule(
		ruleIDAlterColumnPositionExistsRequire,
		[]string{"add_columns", "modify_column", "change_column"},
		"column", false, rule.LevelBlocker, cfg, alterPositionAfterName, snapshotHasColumn)
	if err != nil {
		return nil, err
	}
	return alterColumnPositionExistsRule{inner: inner}, nil
}

func (r alterColumnPositionExistsRule) ID() string { return r.inner.ruleID }

func (r alterColumnPositionExistsRule) AppliesTo(statement spec.Statement) bool {
	for _, alter := range matchingAlterObjectActions(statement, r.inner.actions...) {
		if alter.Position != nil && alter.Position.Kind == "after" {
			return true
		}
	}
	return false
}

func (r alterColumnPositionExistsRule) Evaluate(ctx context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	if statement.Dialect != spec.DialectMySQL {
		// TiDB (and any other ordered-state dialect) validates AFTER
		// references against the pre-state only.
		return r.inner.Evaluate(ctx, statement)
	}
	return r.evaluateAccumulated(ctx, statement)
}

// evaluateAccumulated mirrors alterObjectExistenceRule.Evaluate but resolves
// each AFTER reference against the state MySQL validates: the pre-state plus
// column names materialized by earlier actions in the same statement minus
// names those actions destroyed (left-to-right clause semantics). Actions
// outside the position-capable set — DROP, RENAME — still update the
// accumulated name set so sibling premises match the server's working state.
func (r alterColumnPositionExistsRule) evaluateAccumulated(ctx context.Context, statement spec.Statement) ([]rule.Finding, error) {
	snapshot, ok := targetTableSnapshot(statement)
	if !ok || snapshot == nil || !snapshot.Exists || snapshot.Columns == nil {
		return nil, nil
	}

	if statement.DDL == nil {
		return nil, nil
	}
	actions := statement.DDL.Alter
	findings := make([]rule.Finding, 0)
	tableName := metadataTargetTableName(statement, snapshot)
	produced := make(map[string]struct{})
	removed := make(map[string]struct{})
	positioned := map[string]bool{}
	for _, action := range r.inner.actions {
		positioned[action] = true
	}
	for _, alter := range actions {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if name := alterPositionAfterName(alter); positioned[alter.Action] && name != "" &&
			!producedName(produced, name) && (!snapshotHasColumn(statement, snapshot, name) || removedName(removed, name)) {
			findings = append(findings, rule.Finding{
				Level:      r.inner.level,
				Message:    fmt.Sprintf("column %q does not exist on table %q", name, tableName),
				Suggestion: "fix the column name or refresh metadata before auditing this change",
				Metadata: map[string]any{
					"table":  tableName,
					"action": alter.Action,
					"name":   name,
					"exists": false,
				},
			})
		}
		for _, name := range alterRemovedColumnNames(alter) {
			lower := strings.ToLower(name)
			removed[lower] = struct{}{}
			delete(produced, lower)
		}
		for _, name := range alterProducedColumnNames(alter) {
			lower := strings.ToLower(name)
			produced[lower] = struct{}{}
			delete(removed, lower)
		}
	}
	return findings, nil
}

func producedName(produced map[string]struct{}, name string) bool {
	_, hit := produced[strings.ToLower(name)]
	return hit
}

func removedName(removed map[string]struct{}, name string) bool {
	_, hit := removed[strings.ToLower(name)]
	return hit
}

// alterRemovedColumnNames returns the column identities an alter action
// destroys within the same statement — a dropped column, or the source name
// a rename/change migrates away from. A same-name change removes nothing.
func alterRemovedColumnNames(alter spec.Alter) []string {
	switch alter.Action {
	case "drop_column":
		if strings.TrimSpace(alter.Name) != "" {
			return []string{alter.Name}
		}
	case "change_column", "rename_column":
		oldName := strings.TrimSpace(alter.Name)
		column, ok := alterColumnDefinition(alter)
		if !ok {
			return nil
		}
		if oldName != "" && !strings.EqualFold(oldName, strings.TrimSpace(column.Name)) {
			return []string{oldName}
		}
	}
	return nil
}

// alterProducedColumnNames returns the column names an alter action
// materializes within the same statement — only additions and the
// destination names of change/rename create a name. A setter, visibility,
// or modify target definition names an existing column; counting it as
// produced would launder a missing sibling reference.
func alterProducedColumnNames(alter spec.Alter) []string {
	switch alter.Action {
	case "add_columns":
		if column, ok := alterColumnDefinition(alter); ok && strings.TrimSpace(column.Name) != "" {
			return []string{column.Name}
		}
		if strings.TrimSpace(alter.Name) != "" {
			return []string{alter.Name}
		}
	case "change_column", "rename_column":
		if column, ok := alterColumnDefinition(alter); ok && strings.TrimSpace(column.Name) != "" {
			return []string{column.Name}
		}
	}
	return nil
}

// EvidenceGaps mirrors the inner member-existence projection but stays
// gated on an actual AFTER premise — a positioned-FIRST or unpositioned
// alter never reports a position-existence gap.
func (r alterColumnPositionExistsRule) EvidenceGaps(statement spec.Statement) []rule.EvidenceGap {
	if !r.AppliesTo(statement) {
		return nil
	}
	return r.inner.EvidenceGaps(statement)
}

// alterPositionAfterName selects the relative column an AFTER clause
// references; FIRST and unpositioned actions carry no existence premise.
func alterPositionAfterName(alter spec.Alter) string {
	if alter.Position == nil || alter.Position.Kind != "after" {
		return ""
	}
	return alter.Position.After
}

func alterObjectName(alter spec.Alter) string {
	return alter.Name
}

func snapshotHasColumn(_ spec.Statement, snapshot *spec.TableSnapshot, name string) bool {
	return snapshot.HasColumn(name)
}

// snapshotHasForeignKeyConstraint binds a name-keyed foreign-key lookup to a
// proven member of the loaded constraint set.
func snapshotHasForeignKeyConstraint(_ spec.Statement, snapshot *spec.TableSnapshot, name string) bool {
	return snapshot.FindForeignKeyConstraint(name) != nil
}

func snapshotHasIndex(_ spec.Statement, snapshot *spec.TableSnapshot, name string) bool {
	// Only a member whose stored name is provable may bind a name-keyed
	// lookup — under an unvouched name space a retained member's projected
	// name can equal-fold the target without being its real stored name.
	if snapshot.FindProvenIndex(name) != nil {
		return true
	}
	// The PK object answers under its actual stored catalog name — a
	// renamed TiDB PK keeps its index-row existence under e.g. pk2. The
	// `primary` name itself is excluded: each operation resolves it
	// through the primary branch (member-first, object-vs-identity),
	// which a synthesized handle row must not shortcut.
	if pkName, proven := spec.PrimaryKeyObjectName(snapshot); proven &&
		!strings.EqualFold(pkName, "primary") && strings.EqualFold(pkName, name) {
		return true
	}
	return false
}

// memberCollectionFact returns the required_facts name of the collection a
// member rule consults.
func memberCollectionFact(objectLabel string) string {
	switch objectLabel {
	case "index":
		return "target_table.indexes"
	case "foreign_key":
		return "target_table.constraints"
	default:
		return "target_table.columns"
	}
}

// memberCollectionUnknown mirrors the Evaluate skip premise for each
// collection: a withheld column set is a nil Columns slice, while an index
// member whose stored name is unproven leaves a name-keyed absence
// unanswerable (HasUnprovenIndexName) and an unvouched member set
// (IndexesUnknown) withholds every answer — the bare IndexNamesUnknown
// flag alone does not suppress proven per-member bindings (a loaded empty
// Indexes list stays an authoritative answer).
func memberCollectionUnknown(snapshot *spec.TableSnapshot, objectLabel string) bool {
	switch objectLabel {
	case "index":
		return snapshot.IndexesUnknown || snapshot.HasUnprovenIndexName()
	case "foreign_key":
		return snapshot.ForeignKeyNameSpaceUnvouched()
	default:
		return snapshot.Columns == nil
	}
}

// memberExistenceGaps is the shared evidence-gap projection for rules that
// check table-member existence: an unknown target state needs both facts,
// a confirmed-present table whose relevant collection is unknown needs only
// that collection, and a confirmed-absent table is a settled parent failure
// that adds no member gap. The frozen fact ordering pins the member fact
// first for columns and existence first for indexes. Index targets refine
// the confirmed-present branch per target through indexMemberExistenceGaps.
func memberExistenceGaps(snapshot *spec.TableSnapshot, ok bool, objectLabel string) []rule.EvidenceGap {
	collectionFact := memberCollectionFact(objectLabel)
	if !ok || snapshot == nil {
		if objectLabel == "index" {
			return []rule.EvidenceGap{{
				ReasonCode:    gapReasonUnknownTableState,
				RequiredFacts: []string{"target_table.existence", collectionFact},
			}}
		}
		return []rule.EvidenceGap{{
			ReasonCode:    gapReasonUnknownTableState,
			RequiredFacts: []string{collectionFact, "target_table.existence"},
		}}
	}
	if snapshot.Exists && memberCollectionUnknown(snapshot, objectLabel) {
		return []rule.EvidenceGap{{
			ReasonCode:    gapReasonUnknownTableState,
			RequiredFacts: []string{collectionFact},
		}}
	}
	return nil
}

// createIndexColumnsExistRule checks that every plain column part referenced
// by a standalone CREATE INDEX exists on the ordered-state view of the target
// table. Expression/prefix/descending parts stay out of Columns and are
// covered by the statement's own coverage/unsupported path, not by this rule.
type createIndexColumnsExistRule struct {
	ruleID   string
	required bool
	level    rule.Level
}

func newCreateIndexColumnsExistRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	required, err := boolParam(ruleIDCreateIndexColumnsExistRequire, cfg, "required", true)
	if err != nil {
		return nil, err
	}
	return createIndexColumnsExistRule{
		ruleID:   ruleIDCreateIndexColumnsExistRequire,
		required: required,
		level:    configuredLevel(cfg, rule.LevelBlocker),
	}, nil
}

func (r createIndexColumnsExistRule) ID() string { return r.ruleID }

func (r createIndexColumnsExistRule) AppliesTo(statement spec.Statement) bool {
	if !r.required {
		return false
	}
	if statement.Dialect == spec.DialectPostgreSQL {
		return statement.Kind == spec.KindDDL && statement.DDL != nil &&
			statement.DDL.Operation == spec.DDLOperationCreateIndex && statement.DDL.Table != nil &&
			!statement.DDL.PGTableCatalogQualified && !statement.DDL.PGTableTemporary && len(statement.DDL.Indexes) > 0 &&
			createIndexProspectiveColumnsBound(statement)
	}
	if statement.Dialect != spec.DialectMySQL && statement.Dialect != spec.DialectTiDB {
		return false
	}
	if statement.Kind != spec.KindDDL || statement.DDL == nil ||
		statement.DDL.Operation != spec.DDLOperationCreateIndex || statement.DDL.Table == nil {
		return false
	}
	return len(standaloneCreateIndexActions(statement)) > 0
}

// createIndexProspectiveColumnsBound admits only a batch-derived PostgreSQL
// target: present with proven exact names, or proven absent (table_not_found).
func createIndexProspectiveColumnsBound(statement spec.Statement) bool {
	snapshot, ok := targetTableSnapshot(statement)
	return ok && snapshot != nil && snapshot.Prospective &&
		(!snapshot.Exists || snapshot.PGProspectiveColumnsKnown)
}

func (r createIndexColumnsExistRule) Evaluate(ctx context.Context, statement spec.Statement) ([]rule.Finding, error) {
	if !r.AppliesTo(statement) {
		return nil, nil
	}
	if statement.Dialect == spec.DialectPostgreSQL {
		return r.evaluateProspectivePostgreSQL(ctx, statement)
	}
	snapshot, ok := targetTableSnapshot(statement)
	if !ok || snapshot == nil {
		return nil, nil
	}

	tableName := metadataTargetTableName(statement, snapshot)
	// The snapshot's schema is the effective target identity — an explicit
	// qualifier beats the request schema recorded on statement metadata.
	schema := strings.TrimSpace(snapshot.Schema)
	if schema == "" {
		schema = strings.TrimSpace(statement.Metadata.Schema)
	}

	// A confirmed-absent table is a settled parent failure: report the
	// missing target once instead of inventing a missing list per column.
	if !snapshot.Exists {
		indexName := ""
		for _, alter := range standaloneCreateIndexActions(statement) {
			if definition, hasDefinition := alterIndexDefinition(alter); hasDefinition {
				indexName = definition.Name
				break
			}
		}
		return []rule.Finding{{
			Level:      r.level,
			Message:    fmt.Sprintf("table %q does not exist in the target schema", tableName),
			Suggestion: "create the table before creating indexes on it, or audit without metadata mode",
			Metadata: map[string]any{
				"schema": schema,
				"table":  tableName,
				"index":  indexName,
				"reason": "table_not_found",
			},
		}}, nil
	}
	if snapshot.Columns == nil {
		return nil, nil
	}

	findings := make([]rule.Finding, 0)
	reported := make(map[string]struct{})
	for _, alter := range standaloneCreateIndexActions(statement) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		definition, hasDefinition := alterIndexDefinition(alter)
		if !hasDefinition {
			continue
		}
		for _, column := range definition.Columns {
			key := strings.ToLower(column)
			if _, seen := reported[key]; seen || snapshot.HasColumn(column) {
				continue
			}
			reported[key] = struct{}{}
			findings = append(findings, rule.Finding{
				Level:      r.level,
				Message:    fmt.Sprintf("column %q referenced by index %q does not exist on table %q", column, definition.Name, tableName),
				Suggestion: "fix the index column list or create the missing column before adding the index",
				Metadata: map[string]any{
					"schema": schema,
					"table":  tableName,
					"index":  definition.Name,
					"column": column,
					"exists": false,
				},
			})
		}
	}
	return findings, nil
}

// EvidenceGaps reports the target-table facts this rule could not establish.
// A definite absent table is a settled answer (the parent-level finding above
// fires), so only unknown state and incomplete structure are gaps. PostgreSQL
// prospective CREATE INDEX emits its own target evidence and never the
// MySQL/TiDB unknown_table_state gap.
func (r createIndexColumnsExistRule) EvidenceGaps(statement spec.Statement) []rule.EvidenceGap {
	if !orderedGapDialect(statement.Dialect) || !r.AppliesTo(statement) {
		return nil
	}
	snapshot, ok := targetTableSnapshot(statement)
	return memberExistenceGaps(snapshot, ok, "column")
}

// evaluateProspectivePostgreSQL checks every plain key and INCLUDE column
// against the batch's exact case-sensitive names, never an equal-fold match.
func (r createIndexColumnsExistRule) evaluateProspectivePostgreSQL(ctx context.Context, statement spec.Statement) ([]rule.Finding, error) {
	snapshot, ok := targetTableSnapshot(statement)
	if !ok || snapshot == nil || len(statement.DDL.Indexes) == 0 {
		return nil, nil
	}
	tableName := metadataTargetTableName(statement, snapshot)
	schema := strings.TrimSpace(snapshot.Schema)
	if schema == "" {
		schema = strings.TrimSpace(statement.Metadata.Schema)
	}
	definition := statement.DDL.Indexes[0]
	if !snapshot.Exists {
		return []rule.Finding{{
			Level:      r.level,
			Message:    fmt.Sprintf("table %q does not exist in the target schema", tableName),
			Suggestion: "create the table before creating indexes on it, or audit without metadata mode",
			Metadata: map[string]any{
				"schema": schema,
				"table":  tableName,
				"index":  definition.Name,
				"reason": "table_not_found",
			},
		}}, nil
	}
	reported := make(map[string]struct{})
	var findings []rule.Finding
	for _, column := range append(append([]string{}, definition.Columns...), definition.IncludedColumns...) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if _, seen := reported[column]; seen || pgProspectiveHasColumn(snapshot, column) {
			continue
		}
		reported[column] = struct{}{}
		findings = append(findings, rule.Finding{
			Level:      r.level,
			Message:    fmt.Sprintf("column %q referenced by index %q does not exist on table %q", column, definition.Name, tableName),
			Suggestion: "fix the index column list or create the missing column before adding the index",
			Metadata: map[string]any{
				"schema": schema,
				"table":  tableName,
				"index":  definition.Name,
				"column": column,
				"exists": false,
			},
		})
	}
	return findings, nil
}

func standaloneCreateIndexActions(statement spec.Statement) []spec.Alter {
	if statement.DDL == nil {
		return nil
	}
	matched := make([]spec.Alter, 0, len(statement.DDL.Alter))
	for _, alter := range statement.DDL.Alter {
		if strings.EqualFold(alter.Action, "create_index") {
			matched = append(matched, alter)
		}
	}
	return matched
}
