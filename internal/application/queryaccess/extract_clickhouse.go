// Package queryaccess provides ClickHouse offline query access extraction bridging infrastructure facts to domain types.
package queryaccess

import (
	"context"
	"fmt"

	domain "github.com/Fanduzi/DeltaScope/internal/domain/queryaccess"
	chparser "github.com/Fanduzi/DeltaScope/internal/infrastructure/parser/clickhouse"
)

// ExtractClickHouseQueryAccess extracts offline query access facts from ClickHouse SQL
// and converts them into domain types.
func ExtractClickHouseQueryAccess(ctx context.Context, req QueryAccessRequest) (QueryAccessResult, error) {
	if err := ctx.Err(); err != nil {
		return QueryAccessResult{}, fmt.Errorf("extract cancelled: %w", err)
	}

	extractor := &chparser.QueryAccessExtractor{}
	facts, err := extractor.ExtractQueryAccess(ctx, req.SQL, req.Dialect, req.DefaultSchema)
	if err != nil {
		return QueryAccessResult{}, fmt.Errorf("extract clickhouse query access: %w", err)
	}

	mode := domain.NormalizeMode(domain.Mode(req.Mode))

	relations := make([]domain.RelationReference, 0, len(facts.Relations))
	for _, f := range facts.Relations {
		relations = append(relations, domain.RelationReference{
			Schema:             f.Schema,
			Name:               f.Name,
			Alias:              f.Alias,
			Kind:               domain.RelationKind(f.Kind),
			PermissionRequired: f.Kind == "table" || f.Kind == "view",
		})
	}

	columns := make([]domain.ColumnReference, 0, len(facts.ColumnReferences))
	for _, f := range facts.ColumnReferences {
		usages := make([]domain.UsageContext, 0, len(f.Usages))
		for _, u := range f.Usages {
			usages = append(usages, domain.UsageContext(u))
		}
		columns = append(columns, domain.ColumnReference{
			Schema: f.Schema,
			Table:  f.Table,
			Column: f.Column,
			Usages: domain.DeduplicateUsages(usages),
		})
	}

	outputs := make([]domain.OutputColumn, 0, len(facts.Outputs))
	for _, f := range facts.Outputs {
		outputs = append(outputs, domain.OutputColumn{
			Name:    f.Name,
			Sources: append([]string(nil), f.Sources...),
		})
	}

	unresolved := make([]domain.Unresolved, 0, len(facts.Unresolved))
	for _, f := range facts.Unresolved {
		unresolved = append(unresolved, domain.Unresolved{
			Reference: f.Reference,
			Reason:    domain.ReasonCode(f.Reason),
		})
	}

	result := domain.Result{
		Dialect:            req.Dialect,
		Mode:               mode,
		ReadClassification: domain.ReadClassification(facts.ReadClassification),
		Relations:          relations,
		ReferencedColumns:  columns,
		Outputs:            outputs,
		Unresolved:         unresolved,
		ReasonCodes:        convertReasonCodes(facts.ReasonCodes),
	}
	result.Admission = computeAdmission(result.ReadClassification)

	return QueryAccessResult{
		DomainResult: result,
	}, nil
}
