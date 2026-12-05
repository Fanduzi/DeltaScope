package audit

import (
	"fmt"
	"strings"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

// partitionStateAdmissible reports whether a single partition-action
// statement's unmodelled aspects stay inside the bounded set its ordered
// transition adjudicates itself: probed vendor-refusal action aspects
// (which prove refusal outright) and partition-bound aspects (which the
// bound outcome evaluates per member, refusing the whole statement on a
// provable violation and degrading only the partition facts when a
// comparison stays undecidable). Unsupported markers and every other
// aspect keep the statement fail-closed.
func partitionStateAdmissible(dialect spec.Dialect, statement spec.Statement) bool {
	if statement.Unsupported != nil {
		return false
	}
	for _, aspect := range statementCoverageAspects(dialect, statement) {
		if aspect.Reason == spec.UnsupportedVendorBoundaryReason &&
			aspect.Metadata["aspect"] == "action" {
			if _, refused := tidbVendorRefusedAlterActions[fmt.Sprint(aspect.Metadata["action"])]; refused {
				continue
			}
			return false
		}
		if aspect.Metadata["aspect"] == "partition_bound" {
			continue
		}
		return false
	}
	return true
}

// isPartitionAlterAction reports the partition ALTER actions whose ordered
// post-state the batch state models — T13 destructive/data-moving actions
// and the T14 topology/maintenance set.
func isPartitionAlterAction(action string) bool {
	return spec.IsPartitionAlterAction(action)
}

func hasPartitionAlterAction(ddl *spec.DDL) bool {
	for i := range ddl.Alter {
		if isPartitionAlterAction(ddl.Alter[i].Action) {
			return true
		}
	}
	return false
}

// partitionOutcome is the evidence-bounded verdict of a partition action
// sharing a multi-spec ALTER.
type partitionOutcome int

const (
	// partitionOutcomeRefused is a proven refusal — the statement can never
	// execute, so the exact pre-state stands.
	partitionOutcomeRefused partitionOutcome = iota
	// partitionOutcomeCombinable is a proven-executed form — the partition
	// action's modeled post-state applies.
	partitionOutcomeCombinable
	// partitionOutcomeUnproven covers combinations no anchor probed — the
	// bound identities invalidate rather than claiming refusal or success.
	partitionOutcomeUnproven
)

// partitionMixedOutcome classifies a multi-spec ALTER that carries at
// least one partition action against the probed anchor matrix:
//   - more than one partition action, any structural sibling, or any
//     table-option sibling (ENGINE= et al.) → refused (MySQL 1064
//     grammar-level, TiDB 8200/1064 multi-schema — probed p6/p8).
//   - placement-policy siblings and multiple modifiers are unprobed →
//     unproven.
//   - one supported ALGORITHM/LOCK modifier → the probed value+version
//     gate decides refused/combinable/unproven.
//
// The shared grammar never accepts a spec after a partition clause, so
// partition-first mixes cannot reach this point.
func (s *batchState) partitionMixedOutcome(ddl *spec.DDL) partitionOutcome {
	return partitionMixedOutcome(ddl, s.resolvedVersion)
}

func partitionMixedOutcome(ddl *spec.DDL, version *spec.VersionIdentity) partitionOutcome {
	partitionActions := 0
	partitionAction := ""
	modifierCount := 0
	for i := range ddl.Alter {
		action := ddl.Alter[i].Action
		switch {
		case isPartitionAlterAction(action):
			partitionActions++
			partitionAction = action
		case action == "algorithm" || action == "lock":
			modifierCount++
		case action == "table_option":
			// ENGINE= + partition action: refused on every anchor —
			// MySQL 1064 at the grammar layer (partition spec must be
			// the ALTER tail), TiDB 8200 multi-schema. Probed p6/p8.
			return partitionOutcomeRefused
		case action == "placement_policy":
			// Placement bindings are table-option writes no anchor
			// probed against a partition action.
			return partitionOutcomeUnproven
		default:
			return partitionOutcomeRefused
		}
	}
	if partitionActions != 1 {
		return partitionOutcomeRefused
	}
	if modifierCount != 1 {
		return partitionOutcomeUnproven
	}
	for i := range ddl.Alter {
		alter := &ddl.Alter[i]
		if isPartitionAlterAction(alter.Action) {
			continue
		}
		value := ""
		if alter.Options != nil {
			value = alter.Options[alter.Action]
		}
		if outcome := partitionModifierOutcome(alter.Action, value, partitionAction, version); outcome != partitionOutcomeCombinable {
			return outcome
		}
	}
	return partitionOutcomeCombinable
}

// partitionModifierOutcome applies the probed modifier matrix:
//   - LOCK=DEFAULT / ALGORITHM=DEFAULT combine on all anchors.
//   - PARTITION BY and REMOVE PARTITIONING refuse any authored modifier at
//     the grammar layer (1064 on every probed anchor).
//   - ALGORITHM=INPLACE combines with TRUNCATE/EXCHANGE on all anchors,
//     combines with DROP on MySQL >=8 and TiDB, refuses on MySQL 5.x
//     (1846), and stays unproven when no version fact resolved. Other
//     algorithms are unprobed for the T13 actions.
//   - T14 actions: MySQL 5.x refuses non-default modifiers on the probed
//     ops (1846, or 1064 for scheme-changing actions); MySQL >=8 accepts
//     INPLACE+{REORGANIZE/ADD/COALESCE/REBUILD} and LOCK=NONE+ADD and
//     refuses COPY/LOCK=NONE+REORGANIZE; TiDB accepts INPLACE+{ADD,
//     COALESCE} and LOCK=NONE+ADD, while modifiers before REORGANIZE/
//     maintenance actions are grammar-level or vendor refusals. Unprobed
//     cells stay unproven.
func partitionModifierOutcome(action, value, partitionAction string, version *spec.VersionIdentity) partitionOutcome {
	if action != "algorithm" && action != "lock" {
		return partitionOutcomeUnproven
	}
	if value == "default" {
		return partitionOutcomeCombinable
	}
	// Scheme-changing actions refuse any authored modifier at the grammar
	// layer on every anchor (1064 — probed p13 mix-inplace-remove/-pby).
	if partitionAction == "partition" || partitionAction == "remove_partitioning" {
		return partitionOutcomeRefused
	}
	if version == nil {
		return partitionOutcomeUnproven
	}
	switch version.Product {
	case spec.VersionProductTiDB:
		switch partitionAction {
		case "add_partitions", "coalesce_partitions":
			if (action == "algorithm" && value == "inplace") ||
				(action == "lock" && value == "none") {
				return partitionOutcomeCombinable
			}
			return partitionOutcomeUnproven
		case "drop_partition", "truncate_partition", "exchange_partition":
			if action == "algorithm" && value == "inplace" {
				return partitionOutcomeCombinable
			}
			return partitionOutcomeUnproven
		default:
			// REORGANIZE under a modifier is a grammar refusal (1064);
			// the maintenance actions are vendor refusals (8200).
			return partitionOutcomeRefused
		}
	case spec.VersionProductMySQL:
		if version.Major < 8 {
			switch partitionAction {
			case "truncate_partition", "exchange_partition":
				if action == "algorithm" && value == "inplace" {
					return partitionOutcomeCombinable
				}
				return partitionOutcomeUnproven
			case "check_partitions", "optimize_partition", "repair_partition",
				"import_partition_tablespace", "discard_partition_tablespace":
				// Only REORGANIZE/ADD/COALESCE/REBUILD/DROP modifier
				// refusals were probed on 5.x.
				return partitionOutcomeUnproven
			case "drop_partition":
				if action == "lock" {
					// Non-default LOCK values stayed unprobed under T13.
					return partitionOutcomeUnproven
				}
				return partitionOutcomeRefused
			default:
				// REORGANIZE/ADD/COALESCE/REBUILD + non-default modifier
				// refuse with 1846 (probed p13).
				return partitionOutcomeRefused
			}
		}
		// MySQL >= 8 probed matrix.
		switch partitionAction {
		case "add_partitions":
			if (action == "algorithm" && value == "inplace") ||
				(action == "lock" && value == "none") {
				return partitionOutcomeCombinable
			}
			return partitionOutcomeUnproven
		case "reorganize_partition":
			switch {
			case action == "algorithm" && value == "inplace":
				return partitionOutcomeCombinable
			case action == "algorithm" && value == "copy":
				return partitionOutcomeRefused
			case action == "lock" && value == "none":
				return partitionOutcomeRefused
			}
			return partitionOutcomeUnproven
		case "coalesce_partitions", "rebuild_partition":
			if action == "algorithm" && value == "inplace" {
				return partitionOutcomeCombinable
			}
			return partitionOutcomeUnproven
		case "drop_partition", "truncate_partition", "exchange_partition":
			if action == "algorithm" && value == "inplace" {
				return partitionOutcomeCombinable
			}
			return partitionOutcomeUnproven
		default:
			// check/optimize/repair/import/discard under a modifier —
			// unprobed on MySQL >=8.
			return partitionOutcomeUnproven
		}
	}
	return partitionOutcomeUnproven
}

// applyPartitionOperation's dispatch and per-action transitions live in
// partition_transitions.go. The directory contract: proven refusals keep
// the exact pre-state, proven executions publish the modeled member set,
// and unproven outcomes unvouch the affected facts — never a guessed
// member list, never a blanket tombstone.

// partitionDropApplicability resolves DROP PARTITION against the observed
// partition method — the action gate the directory publication consumes.
// Only the range|list families accept DROP PARTITION natively (hash|key
// refuse with 1512 — probed p6; the same vocabulary
// partitionActionApplicableTypes carries on the rule side). An unobserved
// or unmodeled method leaves the outcome undecidable.
func partitionDropApplicability(method *string) partitionOutcome {
	if method == nil {
		return partitionOutcomeUnproven
	}
	switch *method {
	case "range", "range columns", "list", "list columns":
		return partitionOutcomeCombinable
	case "hash", "key", "linear hash", "linear key":
		return partitionOutcomeRefused
	}
	return partitionOutcomeUnproven
}

// dropPartitionMembers computes the post-DROP member set, reporting
// provable=false whenever the statement could not have executed: a named
// member absent from the proven directory (1507) or a drop consuming the
// whole member set (the engine never removes the last partition). The
// comparison is case-insensitive against the observed member names.
func dropPartitionMembers(members []string, alter *spec.Alter) ([]string, bool) {
	dropped := make(map[string]bool, len(alter.Partitions))
	for _, name := range alter.Partitions {
		dropped[strings.ToLower(name)] = true
	}
	present := make(map[string]bool, len(members))
	remaining := make([]string, 0, len(members))
	for _, name := range members {
		if dropped[strings.ToLower(name)] {
			present[strings.ToLower(name)] = true
			continue
		}
		remaining = append(remaining, name)
	}
	for name := range dropped {
		if !present[name] {
			return nil, false
		}
	}
	if len(remaining) == 0 {
		return nil, false
	}
	return remaining, true
}
