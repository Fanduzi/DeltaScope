package audit

import "github.com/Fanduzi/DeltaScope/internal/domain/spec"

// firstPGParseFailureCutoff returns the earliest statement index preceded by any
// parse failure, or len(statements) when no failure precedes any statement.
// Both invalidateStalePGTargetCatalogs and applyPGProspectiveState consume this
// shared cutoff so live-catalog freshness and prospective contamination agree.
func firstPGParseFailureCutoff(statements []spec.Statement, failures []parseFailure) int {
	cutoff := len(statements)
	if len(failures) == 0 || cutoff == 0 {
		return cutoff
	}
	var earliestPos *parseFailure
	for i := range failures {
		f := &failures[i]
		if f.NextStatement > 0 {
			if idx := f.NextStatement - 1; idx < cutoff {
				cutoff = idx
			}
			continue
		}
		if f.Line <= 0 {
			return 0
		}
		if earliestPos == nil || failureBefore(f.Line, f.Column, earliestPos.Line, earliestPos.Column) {
			earliestPos = f
		}
	}
	if cutoff < 0 {
		cutoff = 0
	}
	if earliestPos != nil {
		for i := 0; i < cutoff; i++ {
			if earliestPos.precedes(statements[i], i, true) {
				return i
			}
		}
	}
	return cutoff
}

// invalidateStalePGTargetCatalogs withholds catalog proof after unapplied DDL.
// It returns the prefix whose cluster-wide identities can still use live facts.
// It never predicts a post-state or mutates the provider's cached snapshot.
func invalidateStalePGTargetCatalogs(statements []spec.Statement, failures []parseFailure) int {
	freshPrefix := len(statements)
	stale := make(map[[2]string]bool)
	allStale, earlierDDL := false, false
	failureCutoff := firstPGParseFailureCutoff(statements, failures)
	for i, statement := range statements {
		if i >= failureCutoff {
			allStale = true
		}
		if (allStale || earlierDDL) && freshPrefix == len(statements) {
			freshPrefix = i
		}
		if m := statement.Metadata; m != nil && m.TargetTable != nil {
			name := m.TargetTable.PGRelation.Name
			if m.TargetTable.Table != nil {
				name = m.TargetTable.Table.Name
			}
			if statement.DDL != nil && statement.DDL.Table != nil {
				name = statement.DDL.Table.Name
			}
			staleMembers := allStale || stale[[2]string{m.Schema, name}]
			// Earlier DDL can create implicit relations under other names.
			staleRelation := earlierDDL && m.TargetTable.PGRelation.Name != ""
			if staleMembers || staleRelation {
				metadata := *m
				snapshot := *m.TargetTable
				if staleMembers {
					snapshot.PGConstraints = nil
					snapshot.PGColumns = nil
				}
				snapshot.PGRelation = spec.PGRelationState{}
				metadata.TargetTable = &snapshot
				statements[i].Metadata = &metadata
			}
		}

		if statement.Unsupported != nil || statement.ResourceLimit != nil {
			allStale = true
			continue
		}
		if statement.PGSessionControl != nil {
			if statement.PGSessionControl.ContaminatesSearchPath || !statement.PGSessionControl.PreservesProspectiveState {
				allStale = true
			}
			continue
		}
		if statement.Kind == spec.KindUnknown {
			allStale = true
			continue
		}
		if statement.Kind != spec.KindDDL {
			continue
		}
		earlierDDL = true
		ddl := statement.DDL
		if ddl == nil || len(ddl.TableTargets()) == 0 || ddl.OmittedTargets > 0 || ddl.Operation == spec.DDLOperationDropTable || ddl.Operation == spec.DDLOperationRenameTable {
			allStale = true
			continue
		}
		for _, target := range ddl.TableTargets() {
			if target.Name == "" {
				allStale = true
			}
			schema := target.Schema
			if schema == "" && statement.Metadata != nil {
				schema = statement.Metadata.Schema
			}
			stale[[2]string{schema, target.Name}] = true
		}
		for _, alter := range ddl.Alter {
			// These effects can reach another identity or a dependent table.
			if alter.Action == "rename_table" || alter.Action == "set_schema" || alter.Action == "drop_column" || alter.Options["cascade"] == "true" {
				allStale = true
			}
			if alter.Action == "attach_partition" || alter.Action == "detach_partition" {
				child := alter.PGPartitionTarget
				if child == nil || child.CatalogQualified || child.Table.Name == "" {
					allStale = true
					continue
				}
				childSchema := child.Table.Schema
				if childSchema == "" {
					if ddl.Table != nil && ddl.Table.Schema != "" {
						// Parent was explicitly schema-qualified, so statement.Metadata.Schema
						// carries the parent's schema rather than the session schema for child.
						allStale = true
						continue
					}
					if statement.Metadata == nil {
						allStale = true
						continue
					}
					childSchema = statement.Metadata.Schema
				}
				stale[[2]string{childSchema, child.Table.Name}] = true
			}
		}
	}
	return freshPrefix
}
