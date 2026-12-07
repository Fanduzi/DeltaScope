//go:build postgresql

package deltascope_test

import (
	"reflect"
	"testing"

	"github.com/Fanduzi/DeltaScope/pkg/deltascope"
)

func TestPublicAuditOfflinePostgreSQL(t *testing.T) {
	t.Parallel()
	result, err := deltascope.Audit(t.Context(), deltascope.Request{
		SQL:     "DELETE FROM app.users WHERE id = $1",
		Dialect: deltascope.DialectPostgreSQL,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Statements) != 1 || result.Statements[0].Impact == nil {
		t.Fatalf("expected one statement with offline impact, got %+v", result.Statements)
	}
	if got := result.Statements[0].Impact.Source; got != deltascope.ImpactSourceShape {
		t.Fatalf("impact source=%s, want shape", got)
	}
}

func TestPublicPlanCallbackReceivesOwnedPartitionPlacements(t *testing.T) {
	t.Parallel()
	placements := map[string]string{"p0": "p_old"}
	provider := &contractMetadataProvider{
		snapshot: &deltascope.TableSnapshot{
			Schema:              "app",
			Table:               &deltascope.Table{Schema: "app", Name: "users"},
			Exists:              true,
			PartitionPlacements: placements,
		},
		inspect: func(statement deltascope.Statement) {
			if statement.Metadata == nil || statement.Metadata.TargetTable == nil {
				t.Fatal("planner did not receive a target snapshot")
			}
			got := statement.Metadata.TargetTable.PartitionPlacements
			if !reflect.DeepEqual(got, map[string]string{"p0": "p_old"}) {
				t.Fatalf("planner placements=%v", got)
			}
			got["p0"] = "p_new"
		},
	}
	if _, err := deltascope.Audit(t.Context(), deltascope.Request{
		SQL:              "DELETE FROM app.users WHERE id = $1",
		Dialect:          deltascope.DialectPostgreSQL,
		Schema:           "app",
		MetadataProvider: provider,
	}); err != nil {
		t.Fatal(err)
	}
	if provider.planCalls != 1 || placements["p0"] != "p_old" {
		t.Fatalf("plan calls=%d, provider placements=%v", provider.planCalls, placements)
	}
}
