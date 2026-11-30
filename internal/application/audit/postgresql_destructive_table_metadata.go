package audit

import (
	"context"
	"slices"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func enrichPGDestructiveTableRelations(ctx context.Context, request *MetadataRequest, statements []spec.Statement, snapshots map[[2]string]*spec.TableSnapshot) error {
	// A prior statement that changed a foreign-key edge or a table identity
	// makes the catalog closure a pre-batch answer: the count stays
	// unprovable rather than reporting a stale number (F10).
	stale := false
	for _, s := range statements {
		if s.Unsupported != nil || s.DDL == nil || s.DDL.PGDestructiveTable == nil || s.Metadata == nil || !spec.PG17Observed(s.Metadata.Instance) {
			continue
		}
		targets := s.DDL.PGDestructiveTable.Targets
		relations := make([]spec.PGDestructiveTableRelation, len(targets))
		for i, target := range targets {
			if !target.Qualified() {
				continue
			}
			schema, name := target.Table.Schema, target.Table.Name
			key := [2]string{schema, name}
			snapshot, cached := snapshots[key]
			if !cached {
				var err error
				snapshot, err = request.Provider.LoadTableSnapshot(ctx, spec.DialectPostgreSQL, schema, name)
				if err != nil {
					return metadataObjectReadError{cause: err}
				}
				snapshots[key] = snapshot
			}
			if snapshot == nil || snapshot.Schema != schema || snapshot.PGRelation.Name != name ||
				(snapshot.Table != nil && snapshot.Table.Name != name) || (snapshot.Exists && snapshot.PGRelation.Kind == "") {
				continue
			}
			relations[i] = spec.PGDestructiveTableRelation{Schema: schema, Relation: snapshot.PGRelation}
			if s.DDL.Operation == spec.DDLOperationTruncateTable && len(targets) > 1 && snapshot.Exists && snapshot.PGRelation.Kind == "r" {
				relations[i].TableRows = snapshot.Options["table_rows"]
			}
		}
		s.Metadata.PGDestructiveTableRelations = relations
		if cascadeTargets := spec.PGTruncateCascadeTargets(s); len(cascadeTargets) > 0 && !stale {
			cascadeLookup := spec.ObjectLookupRequest{Type: "truncate_cascade_dependents", PGDestructiveTargets: slices.Clone(cascadeTargets)}
			cascadeObject, err := resolveObjectSnapshot(ctx, request, spec.DialectPostgreSQL, &cascadeLookup)
			if err != nil {
				return err
			}
			if cascadeObject != nil && cascadeObject.PGTruncateCascadeDependents != nil &&
				cascadeObject.PGTruncateCascadeDependents.Matches(cascadeTargets) {
				facts := *cascadeObject.PGTruncateCascadeDependents
				facts.Targets = slices.Clone(facts.Targets)
				s.Metadata.PGTruncateCascadeDependents = &facts
			}
		}
		if pgStatementChangesClosure(s) {
			stale = true
		}
		lookupType := "truncate_references"
		targets = spec.PGTruncateReferenceTargets(s)
		if s.DDL.Operation == spec.DDLOperationDropTable {
			lookupType = "drop_references"
			targets = spec.PGDropReferenceTargets(s)
		}
		if len(targets) == 0 {
			continue
		}
		lookup := spec.ObjectLookupRequest{Type: lookupType, PGDestructiveTargets: slices.Clone(targets), PGDropIfExists: s.DDL.PGDestructiveTable.IfExists}
		if s.DDL.PGDestructiveTable.Cascade {
			lookup.Qualifiers = map[string]string{"cascade": "true"}
		}
		object, err := resolveObjectSnapshot(ctx, request, spec.DialectPostgreSQL, &lookup)
		if err != nil {
			return err
		}
		if object != nil && object.PGDestructiveReferences != nil && object.PGDestructiveReferences.Matches(targets) {
			facts := *object.PGDestructiveReferences
			facts.Targets = slices.Clone(facts.Targets)
			s.Metadata.PGDestructiveReferences = &facts
		}
	}
	return nil
}

// pgStatementChangesClosure reports whether a statement may change the
// foreign-key closure a later TRUNCATE ... CASCADE would read: table
// creation, removal or rename, and constraint actions. A recognized-but-
// unsupported statement stays conservative.
func pgStatementChangesClosure(s spec.Statement) bool {
	if s.DDL == nil || s.Unsupported != nil {
		return true
	}
	switch s.DDL.Operation {
	case spec.DDLOperationCreateTable, spec.DDLOperationDropTable, spec.DDLOperationRenameTable:
		return true
	}
	for _, alter := range s.DDL.Alter {
		switch alter.Action {
		case "add_constraint", "drop_constraint", "drop_foreign_key", "drop_check", "add_exclusion_constraint":
			return true
		}
	}
	return false
}
