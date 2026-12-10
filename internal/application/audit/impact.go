// Package audit orchestrates audit use cases at the application layer.
package audit

import (
	"context"
	"strconv"
	"strings"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func attachImpactEstimates(ctx context.Context, statements []spec.Statement) []spec.Statement {
	return attachImpactEstimatesWithPlanner(ctx, nil, statements)
}

func attachImpactEstimatesWithPlanner(ctx context.Context, planner PlanEstimator, statements []spec.Statement) []spec.Statement {
	if len(statements) == 0 {
		return statements
	}

	attached := make([]spec.Statement, len(statements))
	for i, statement := range statements {
		if ctx.Err() != nil {
			return statements
		}
		attached[i] = statement
		if statement.ResourceLimit != nil || statement.DML == nil {
			continue
		}

		dml := *statement.DML
		impact := estimateStatementImpact(statement)
		if planner != nil && supportsPlannerImpact(statement) {
			if planned, err := planner.LoadPlanEstimate(ctx, statement); err == nil && planned != nil {
				impact = refineImpactEstimateWithMetadata(statement, cloneImpactEstimate(planned))
			}
		}
		dml.Impact = impact
		attached[i].DML = &dml
	}

	if ctx.Err() != nil {
		return statements
	}
	return attached
}

func estimateStatementImpact(statement spec.Statement) *spec.ImpactEstimate {
	estimate := estimateShapeOnlyImpact(statement)
	return refineImpactEstimateWithMetadata(statement, estimate)
}

func estimateShapeOnlyImpact(statement spec.Statement) *spec.ImpactEstimate {
	if statement.DML == nil {
		return nil
	}

	switch statement.DML.Operation {
	case spec.DMLOperationUpdate, spec.DMLOperationDelete:
	default:
		return nil
	}

	shape := statement.DML.PredicateShape
	if shape == "" {
		shape = fallbackPredicateShape(statement.DML)
	}

	estimate := &spec.ImpactEstimate{
		Source: spec.ImpactSourceShape,
	}

	switch shape {
	case spec.PredicateShapeMissingWhere:
		estimate.EstimatedRatio = ptrFloat64(1.0)
		estimate.RiskLevel = spec.ImpactRiskHigh
		estimate.Confidence = spec.ImpactConfidenceHigh
		estimate.ReasonCodes = []string{"missing_where"}
		estimate.Notes = []string{"statement can affect the full target set without a WHERE predicate"}
	case spec.PredicateShapeUniqueEquality:
		estimate.EstimatedRows = ptrInt64(1)
		estimate.RiskLevel = spec.ImpactRiskLow
		estimate.Confidence = spec.ImpactConfidenceHigh
		estimate.ReasonCodes = []string{"pk_equality"}
		estimate.Notes = []string{"single-table id equality is treated as a primary-key lookup"}
	case spec.PredicateShapeJoin, spec.PredicateShapeSubquery, spec.PredicateShapeNonSargable:
		estimate.RiskLevel = spec.ImpactRiskHigh
		estimate.Confidence = spec.ImpactConfidenceLow
		estimate.ReasonCodes = []string{string(shape)}
		estimate.Notes = []string{"shape suggests broad or hard-to-bound impact without metadata refinement"}
	default:
		estimate.RiskLevel = spec.ImpactRiskUnknown
		estimate.Confidence = spec.ImpactConfidenceLow
		estimate.ReasonCodes = []string{"shape_unknown"}
	}

	return estimate
}

func refineImpactEstimateWithMetadata(statement spec.Statement, estimate *spec.ImpactEstimate) *spec.ImpactEstimate {
	if estimate == nil {
		return estimate
	}
	if statement.Metadata == nil || statement.Metadata.PGTargetStale ||
		statement.Metadata.TargetTable == nil || !statement.Metadata.TargetTable.Exists ||
		statement.Metadata.TargetTable.Prospective {
		return estimate
	}

	refined := cloneImpactEstimate(estimate)
	if refined.Source != spec.ImpactSourcePlan {
		refined.Source = spec.ImpactSourceMetadata
		if statement.DML != nil && statement.DML.PredicateShape == spec.PredicateShapeUniqueEquality && metadataConfirmsPrimaryKeyID(statement) {
			refined.EstimatedRows = ptrInt64(1)
			refined.RiskLevel = spec.ImpactRiskLow
			refined.Confidence = spec.ImpactConfidenceHigh
			refined.ReasonCodes = []string{"pk_equality"}
			refined.Notes = []string{"metadata confirmed PRIMARY(id) for the target table"}
		}
	}
	if ratio, ok := estimateRatioFromTableRows(refined.EstimatedRows, statement.Metadata.TargetTable); ok {
		refined.EstimatedRatio = ptrFloat64(ratio)
		refined.Notes = append(refined.Notes, "table_rows metadata refined the affected-row ratio")
	}
	return refined
}

func metadataConfirmsPrimaryKeyID(statement spec.Statement) bool {
	if statement.DML == nil || statement.Metadata == nil || statement.Metadata.TargetTable == nil || !statement.Metadata.TargetTable.Exists {
		return false
	}
	if len(statement.DML.LookupColumns) != 1 || !strings.EqualFold(statement.DML.LookupColumns[0], "id") {
		return false
	}

	primaryKey := statement.Metadata.TargetTable.PrimaryKey
	if primaryKey == nil || primaryKey.Kind != spec.IndexKindPrimary {
		return false
	}
	return len(primaryKey.Columns) == 1 && strings.EqualFold(primaryKey.Columns[0], "id")
}

func estimateRatioFromTableRows(estimatedRows *int64, snapshot *spec.TableSnapshot) (float64, bool) {
	if estimatedRows == nil || snapshot == nil || snapshot.Options == nil {
		return 0, false
	}

	raw := strings.TrimSpace(snapshot.Options["table_rows"])
	if raw == "" {
		return 0, false
	}

	rows, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || rows <= 0 {
		return 0, false
	}

	return min(1, float64(max(0, *estimatedRows))/float64(rows)), true
}

func supportsPlannerImpact(statement spec.Statement) bool {
	if statement.DML == nil {
		return false
	}
	if md := statement.Metadata; md != nil {
		if md.PGTargetStale || (md.TargetTable != nil && md.TargetTable.Prospective) {
			return false
		}
		for _, binding := range md.TargetTables {
			if binding.Ambiguous || (binding.Snapshot != nil && binding.Snapshot.Temporary) {
				return false // A live planner cannot see the batch's temporary namespace.
			}
		}
	}
	switch statement.DML.Operation {
	case spec.DMLOperationUpdate, spec.DMLOperationDelete:
		return true
	default:
		return false
	}
}

func cloneImpactEstimate(estimate *spec.ImpactEstimate) *spec.ImpactEstimate {
	if estimate == nil {
		return nil
	}

	cloned := *estimate
	if estimate.ReasonCodes != nil {
		cloned.ReasonCodes = append([]string(nil), estimate.ReasonCodes...)
	}
	if estimate.Notes != nil {
		cloned.Notes = append([]string(nil), estimate.Notes...)
	}
	return &cloned
}

func fallbackPredicateShape(dml *spec.DML) spec.PredicateShape {
	switch {
	case dml == nil:
		return spec.PredicateShapeUnknown
	case dml.HasJoin:
		return spec.PredicateShapeJoin
	case !dml.HasWhere:
		return spec.PredicateShapeMissingWhere
	default:
		return spec.PredicateShapeUnknown
	}
}

func ptrInt64(value int64) *int64 {
	return &value
}

func ptrFloat64(value float64) *float64 {
	return &value
}
