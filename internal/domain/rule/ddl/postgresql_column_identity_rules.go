package ddl

import (
	"context"
	"fmt"

	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func pgColumnIdentityAction(s spec.Statement, action string) bool {
	return s.Unsupported == nil && s.DDL != nil && s.DDL.Operation == spec.DDLOperationAlterTable && appliesToAlterActions(s, action)
}

// pgProspectiveColumnsBound is the exact prospective column-name premise. The
// table guard, catalog qualification and temporary scope must all be absent;
// the snapshot carries only the batch's own ordinary CREATE TABLE names.
func pgProspectiveColumnsBound(s spec.Statement) (*spec.TableSnapshot, bool) {
	snapshot, ok := targetTableSnapshot(s)
	return snapshot, ok && snapshot != nil && snapshot.Exists && snapshot.Prospective &&
		snapshot.PGProspectiveColumnsKnown && s.DDL != nil && len(s.DDL.Alter) == 1 &&
		!s.DDL.PGTableCatalogQualified && !s.DDL.PGTableTemporary && !s.DDL.PGTableIfExists
}

// pgProspectiveHasColumn is exact and case-sensitive: PostgreSQL stores quoted
// identifiers verbatim, so an equal-fold match would fabricate a different name.
func pgProspectiveHasColumn(snapshot *spec.TableSnapshot, name string) bool {
	if snapshot == nil || name == "" {
		return false
	}
	for _, column := range snapshot.Columns {
		if column.Name == name {
			return true
		}
	}
	return false
}

func pgAlterColumnName(a spec.Alter) string {
	if a.Name != "" {
		return a.Name
	}
	if a.Column != nil && a.Column.Definition != nil {
		return a.Column.Definition.Name
	}
	return ""
}

// pgProspectiveColumnIdentityTarget answers ADD/RENAME against the batch's own
// exact column names without consulting or fabricating any live PG17 catalog.
func pgProspectiveColumnIdentityTarget(snapshot *spec.TableSnapshot, a spec.Alter, ruleID string) (string, string) {
	switch a.Action {
	case "add_column":
		name := pgAlterColumnName(a)
		if name == "" {
			return "", "target_table.pg_columns"
		}
		if spec.PGSystemColumnName(name) {
			return "system_column_name_conflict", ""
		}
		if pgProspectiveHasColumn(snapshot, name) {
			if a.PGAddColumnIfNotExists {
				return "", ""
			}
			return "column_already_exists", ""
		}
		return "", ""
	case "rename_column":
		oldName := a.Name
		if ruleID == ruleIDAlterRenameColumnExistsRequire {
			if oldName == "" {
				return "", "target_table.pg_columns"
			}
			switch {
			case spec.PGSystemColumnName(oldName):
				return "system_column_inapplicable", ""
			case !pgProspectiveHasColumn(snapshot, oldName):
				return "column_absent", ""
			default:
				return "", ""
			}
		}
		if oldName == "" || spec.PGSystemColumnName(oldName) || !pgProspectiveHasColumn(snapshot, oldName) {
			return "", "" // The source rule owns the refusal.
		}
		destination := spec.PGColumnRenameDestination(a)
		switch {
		case destination == "":
			return "", "column.rename_destination"
		case spec.PGSystemColumnName(destination):
			return "system_column_name_conflict", ""
		case pgProspectiveHasColumn(snapshot, destination):
			return "column_already_exists", ""
		default:
			return "", ""
		}
	}
	return "", ""
}

// pgAlterRelation answers only existence in the bound namespace. A schema hint
// cannot turn an unqualified name's local miss into search-path-wide absence.
func pgAlterRelation(s spec.Statement) (exists, known bool) {
	snapshot, ok := targetTableSnapshot(s)
	if !ok || s.DDL == nil || s.DDL.Table == nil || s.DDL.PGTableCatalogQualified {
		return false, false
	}
	table := s.DDL.Table
	schema := s.Metadata.Schema
	if schema == "" || schema == "pg_temp" || snapshot.Schema != schema ||
		(table.Schema != "" && table.Schema != schema) ||
		table.Name == "" || snapshot.PGRelation.Name != table.Name ||
		(snapshot.Table != nil && snapshot.Table.Name != table.Name) {
		return false, false
	}
	if snapshot.PGRelation.Kind != "" {
		return true, true
	}
	return false, table.Schema != "" && !snapshot.Exists
}

func pgGuardedAlterTableMissingFact(s spec.Statement) string {
	if !pgConstraintTargetVersionKnown(s) {
		return "instance.version"
	}
	if s.DDL.PGTableCatalogQualified {
		return "target_table.pg_database"
	}
	if _, known := pgAlterRelation(s); !known {
		return "target_table.pg_relation"
	}
	return ""
}

func pgColumnIdentityTarget(s spec.Statement, index int, ruleID string) (reason, missing string) {
	if snapshot, ok := pgProspectiveColumnsBound(s); ok {
		return pgProspectiveColumnIdentityTarget(snapshot, s.DDL.Alter[index], ruleID)
	}
	if !pgConstraintTargetVersionKnown(s) {
		return "", "instance.version"
	}
	if s.DDL.PGTableCatalogQualified {
		return "", "target_table.pg_database"
	}
	if exists, known := pgAlterRelation(s); known && !exists {
		return "", "" // The parent existence check owns the outcome.
	}
	if len(s.DDL.Alter) != 1 {
		return "", "target_table.pg_columns" // PostgreSQL can reorder subcommands by execution phase.
	}
	a := s.DDL.Alter[index]
	if a.Action == "add_column" {
		if f := boundPGAddColumnTraversal(s); f != nil {
			switch {
			case f.Partition:
				return "add_column_partition_inapplicable", ""
			case f.System:
				return "system_column_name_conflict", ""
			case f.ColumnExists && a.PGAddColumnIfNotExists:
				return "", ""
			case f.ColumnExists:
				return "column_already_exists", ""
			case s.DDL.PGTableOnly && f.AttachedChildren:
				return "add_column_requires_child_traversal", ""
			case !s.DDL.PGTableOnly && f.AttachedChildren && s.Metadata.TargetTable.PGRelation.Kind == "r":
				if col, ok := alterColumnDefinition(a); ok && col.PGGeneration != nil && col.PGGeneration.IdentityCount == 1 && !col.PGGeneration.Unmodeled {
					return "add_identity_column_inheritance_inapplicable", ""
				}
			}
			return "", "target_table.pg_columns"
		}
	}
	if a.Action == "rename_column" {
		if facts := spec.BoundPGColumnTraversal(s); facts != nil {
			sourceRule := ruleID == ruleIDAlterRenameColumnExistsRequire
			if s.DDL.PGTableOnly && facts.AttachedChildren {
				if sourceRule {
					return "column_rename_requires_child_traversal", ""
				}
				return "", ""
			}
			destination := spec.PGColumnRenameDestination(a)
			descendantsKnown := destination != "" && facts.RenameDestination == destination && facts.RenameDescendantsKnown
			switch {
			case descendantsKnown && facts.RenameDescendantConflict:
				if sourceRule {
					return "column_rename_descendant_conflict", ""
				}
				return "", ""
			case facts.Inherited:
				if sourceRule {
					return "column_rename_inherited", ""
				}
				return "", ""
			case descendantsKnown && facts.ColumnExists && !facts.System:
				if sourceRule {
					return "", ""
				}
				switch facts.RenameDestinationKind {
				case -1:
					return "system_column_name_conflict", ""
				case 0:
					return "", ""
				case 1:
					return "column_already_exists", ""
				}
			}
		}
	}
	catalog := pgColumnTargetCatalog(s, index)
	if catalog != nil && catalog.Typed {
		return "", "target_table.pg_columns"
	}
	member, known := catalog.FindColumn(a.Name)
	if !known {
		return "", "target_table.pg_columns"
	}
	if a.Action == "add_column" {
		switch {
		case member == nil:
			return "", ""
		case member.System:
			return "system_column_name_conflict", ""
		case a.PGAddColumnIfNotExists:
			return "", ""
		default:
			return "column_already_exists", ""
		}
	}
	if ruleID == ruleIDAlterRenameColumnExistsRequire {
		switch {
		case member == nil:
			return "column_absent", ""
		case member.System:
			return "system_column_inapplicable", ""
		default:
			return "", ""
		}
	}
	if member == nil || member.System {
		return "", "" // The source rule owns the refusal.
	}
	column, ok := alterColumnDefinition(a)
	if !ok || column.Name == "" {
		return "", "column.rename_destination"
	}
	destination, known := catalog.FindColumn(column.Name)
	switch {
	case !known:
		return "", "target_table.pg_columns"
	case destination == nil:
		return "", ""
	case destination.System:
		return "system_column_name_conflict", ""
	default:
		return "column_already_exists", ""
	}
}

func boundPGAddColumnTraversal(s spec.Statement) *spec.PGColumnTraversal {
	name := spec.PGColumnTraversalTarget(s)
	if name == "" || s.DDL.Alter[0].Action != "add_column" {
		return nil
	}
	f, table := s.Metadata.PGColumnTraversal, s.DDL.Table
	if f == nil || f.Schema != table.Schema || f.Table != table.Name || f.Column != name {
		return nil
	}
	return f
}

func pgAddColumnNoop(s spec.Statement, index int) bool {
	if snapshot, ok := pgProspectiveColumnsBound(s); ok {
		a := s.DDL.Alter[index]
		name := pgAlterColumnName(a)
		return a.PGAddColumnIfNotExists && name != "" && !spec.PGSystemColumnName(name) && pgProspectiveHasColumn(snapshot, name)
	}
	if s.DDL.PGTableCatalogQualified || !pgConstraintTargetVersionKnown(s) {
		return false
	}
	if exists, known := pgAlterRelation(s); s.DDL.PGTableIfExists && known && !exists {
		return true
	}
	if len(s.DDL.Alter) != 1 || !s.DDL.Alter[index].PGAddColumnIfNotExists {
		return false
	}
	if f := boundPGAddColumnTraversal(s); f != nil {
		return !f.Partition && f.ColumnExists && !f.System
	}
	catalog := pgColumnTargetCatalog(s, index)
	if catalog != nil && catalog.Typed {
		return false
	}
	member, known := catalog.FindColumn(s.DDL.Alter[index].Name)
	return known && member != nil && !member.System
}

func evaluatePGColumnIdentity(ctx context.Context, s spec.Statement, action, ruleID string, level rule.Level) ([]rule.Finding, error) {
	var findings []rule.Finding
	for i, a := range s.DDL.Alter {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if a.Action != action {
			continue
		}
		reason, _ := pgColumnIdentityTarget(s, i, ruleID)
		if reason == "" {
			continue
		}
		name := a.Name
		metadata := map[string]any{"table": s.DDL.Table.Name, "action": a.Action, "exists": reason != "column_absent", "reason_code": reason}
		if facts := boundPGAddColumnTraversal(s); facts != nil {
			metadata["exists"] = facts.ColumnExists
		}
		if reason == "column_rename_requires_child_traversal" {
			if facts := spec.BoundPGColumnTraversal(s); facts != nil && facts.RenameDestination != "" {
				metadata["exists"] = facts.ColumnExists
			}
		}
		if ruleID == ruleIDAlterRenameColumnTargetExistsForbid {
			name = a.Name
			if a.Column != nil && a.Column.Definition != nil {
				name = a.Column.Definition.Name
			}
			metadata["source_column"], metadata["target_column"] = a.Name, name
		} else {
			metadata["name"] = name
		}
		message := fmt.Sprintf("column %q already exists on table %q", name, s.DDL.Table.Name)
		switch reason {
		case "column_absent":
			message = fmt.Sprintf("column %q does not exist on table %q", name, s.DDL.Table.Name)
		case "system_column_inapplicable":
			message = fmt.Sprintf("PostgreSQL does not allow renaming system column %q", name)
		case "system_column_name_conflict":
			message = fmt.Sprintf("column name %q conflicts with a PostgreSQL system column", name)
		case "add_column_partition_inapplicable":
			message = "PostgreSQL requires adding the column through the partitioned parent"
		case "add_column_requires_child_traversal":
			message = "PostgreSQL requires adding the column to the child tables"
		case "add_identity_column_inheritance_inapplicable":
			message = "PostgreSQL cannot recursively add an identity column to this inheritance parent"
		case "column_rename_inherited":
			message = "PostgreSQL cannot rename an inherited column directly"
		case "column_rename_requires_child_traversal":
			message = "PostgreSQL requires the column rename to include the child tables"
		case "column_rename_descendant_conflict":
			message = "A PostgreSQL descendant blocks the recursive column rename"
		}
		findings = append(findings, rule.Finding{
			Level: level, Message: message,
			Suggestion: "verify the exact source and destination names against the current PostgreSQL column catalog",
			Metadata:   metadata,
		})
	}
	return findings, nil
}

func pgColumnIdentityGaps(s spec.Statement, action, ruleID string) []rule.EvidenceGap {
	var gaps []rule.EvidenceGap
	seen := map[string]bool{}
	for i, a := range s.DDL.Alter {
		if a.Action != action {
			continue
		}
		_, missing := pgColumnIdentityTarget(s, i, ruleID)
		if missing != "" && !seen[missing] {
			gaps = append(gaps, rule.EvidenceGap{ReasonCode: "unproven_column_identity", RequiredFacts: []string{missing}})
			seen[missing] = true
		}
	}
	return gaps
}
