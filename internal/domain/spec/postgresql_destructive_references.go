package spec

// PGDestructiveReferences binds a RESTRICT dependency observation to the exact target list.
// BlockedPosition is one-based. Zero means the observed set has no outside reference.
type PGDestructiveReferences struct {
	Targets                []PGDestructiveTableTarget
	BlockedPosition        int
	IneligibleOnlyPosition int // One-based position of the first partitioned ONLY target outside the earlier selection.
}

// PGTruncateReferenceTargets returns qualified relations for TRUNCATE observations.
// CASCADE only needs a read when an earlier member could already cover a partitioned ONLY target.
func PGTruncateReferenceTargets(s Statement) []PGDestructiveTableTarget {
	if s.Dialect != DialectPostgreSQL || s.Kind != KindDDL || s.Unsupported != nil || s.DDL == nil ||
		s.DDL.Operation != DDLOperationTruncateTable || s.DDL.PGDestructiveTable == nil ||
		s.Metadata == nil || !PG17Observed(s.Metadata.Instance) {
		return nil
	}
	targets := s.DDL.PGDestructiveTable.Targets
	if len(targets) != len(s.Metadata.PGDestructiveTableRelations) {
		return nil
	}
	var priorRecursive, conditionalOnly bool
	for i, target := range targets {
		observed := s.Metadata.PGDestructiveTableRelations[i]
		kind := observed.Relation.Kind
		if !target.Qualified() || target.Table.Name != observed.Relation.Name || target.Table.Schema != observed.Schema || (kind != "r" && kind != "p") {
			return nil
		}
		if kind == "p" && target.Only {
			if !priorRecursive {
				return nil
			}
			conditionalOnly = true
		}
		priorRecursive = priorRecursive || !target.Only
	}
	if s.DDL.PGDestructiveTable.Cascade && !conditionalOnly {
		return nil
	}
	return targets
}

// Matches compares only the exact identities relevant to the catalog observation.
func (f PGDestructiveReferences) Matches(targets []PGDestructiveTableTarget) bool {
	return f.BlockedPosition >= 0 && f.BlockedPosition <= len(targets) &&
		f.IneligibleOnlyPosition >= 0 && f.IneligibleOnlyPosition <= len(targets) && samePGDestructiveTargets(f.Targets, targets)
}

// PGDropReferenceTargets returns a fully bound, qualified DROP RESTRICT list.
// The provider verifies table shape, persistence and external references.
func PGDropReferenceTargets(s Statement) []PGDestructiveTableTarget {
	if s.Dialect != DialectPostgreSQL || s.Kind != KindDDL || s.Unsupported != nil || s.DDL == nil ||
		s.DDL.Operation != DDLOperationDropTable || s.DDL.PGDestructiveTable == nil || s.DDL.PGDestructiveTable.Cascade ||
		s.Metadata == nil || !PG17Observed(s.Metadata.Instance) {
		return nil
	}
	declared := s.DDL.PGDestructiveTable
	if len(declared.Targets) != len(s.Metadata.PGDestructiveTableRelations) {
		return nil
	}
	for i, target := range declared.Targets {
		observed := s.Metadata.PGDestructiveTableRelations[i]
		if !target.Qualified() || target.Table.Name != observed.Relation.Name || target.Table.Schema != observed.Schema {
			return nil
		}
		if observed.Relation.Kind != "r" && (observed.Relation.Kind != "" || !declared.IfExists) {
			return nil
		}
	}
	return declared.Targets
}

// PGTruncateCascadeDependents binds the proven CASCADE closure size to the
// exact target list (F10). Dependents counts the persistent relations beyond
// the authored/expanded targets that TRUNCATE ... CASCADE will also empty;
// identities stay private.
type PGTruncateCascadeDependents struct {
	Targets    []PGDestructiveTableTarget
	Dependents int
}

// Matches compares the same identities the observation was issued for.
func (f PGTruncateCascadeDependents) Matches(targets []PGDestructiveTableTarget) bool {
	return f.Dependents >= 0 && samePGDestructiveTargets(f.Targets, targets)
}

func samePGDestructiveTargets(observed, targets []PGDestructiveTableTarget) bool {
	if len(targets) == 0 || len(observed) != len(targets) {
		return false
	}
	for i, target := range targets {
		got := observed[i]
		if got.Table.Schema != target.Table.Schema || got.Table.Name != target.Table.Name ||
			got.Only != target.Only || got.CatalogQualified != target.CatalogQualified {
			return false
		}
	}
	return true
}

// PGDestructiveTableTargetResult returns the proven refusal or the catalog fact needed for a target.
func PGDestructiveTableTargetResult(s Statement, i int) (reason, fact string) {
	if s.Metadata == nil || !PG17Observed(s.Metadata.Instance) {
		return "", "instance.version"
	}
	if s.DDL == nil || s.DDL.PGDestructiveTable == nil {
		return "", "target_table.pg_identity"
	}
	declaration := s.DDL.PGDestructiveTable
	if i < 0 || i >= len(declaration.Targets) {
		return "", "target_table.pg_identity"
	}
	target := declaration.Targets[i]
	if !target.Qualified() {
		return "", "target_table.pg_identity"
	}
	if i >= len(s.Metadata.PGDestructiveTableRelations) || s.Metadata.PGDestructiveTableRelations[i].Schema != target.Table.Schema || s.Metadata.PGDestructiveTableRelations[i].Relation.Name != target.Table.Name {
		return "", "target_table.pg_relation"
	}
	kind := s.Metadata.PGDestructiveTableRelations[i].Relation.Kind
	if kind == "" {
		if s.DDL.Operation == DDLOperationDropTable && declaration.IfExists {
			return "", ""
		}
		return "relation_absent", ""
	}
	if s.DDL.Operation == DDLOperationTruncateTable {
		if kind == "p" && target.Only {
			for _, prior := range declaration.Targets[:i] {
				if prior.Only {
					continue
				}
				facts := s.Metadata.PGDestructiveReferences
				if facts == nil || !facts.Matches(declaration.Targets) {
					return "", "target_table.pg_truncate_membership"
				}
				if facts.IneligibleOnlyPosition != i+1 {
					return "", ""
				}
				break
			}
			return "partition_root_only_inapplicable", ""
		}
		if kind == "f" {
			return "", "target_table.pg_fdw_truncate"
		}
	}
	if kind != "r" && kind != "p" {
		return "relation_wrong_kind", ""
	}
	return "", ""
}

// PGTruncateCascadeTargets returns targets only after all members and ONLY prerequisites are proven.
func PGTruncateCascadeTargets(s Statement) []PGDestructiveTableTarget {
	if s.Dialect != DialectPostgreSQL || s.Kind != KindDDL || s.Unsupported != nil || s.DDL == nil ||
		s.DDL.Operation != DDLOperationTruncateTable || s.DDL.PGDestructiveTable == nil ||
		!s.DDL.PGDestructiveTable.Cascade || s.Metadata == nil || !PG17Observed(s.Metadata.Instance) {
		return nil
	}
	targets := s.DDL.PGDestructiveTable.Targets
	if len(targets) != len(s.Metadata.PGDestructiveTableRelations) {
		return nil
	}
	for i := range targets {
		if refusal, missing := PGDestructiveTableTargetResult(s, i); refusal != "" || missing != "" {
			return nil
		}
	}
	return targets
}
