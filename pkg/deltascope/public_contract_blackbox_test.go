package deltascope_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/Fanduzi/DeltaScope/pkg/deltascope"
)

type contractMetadataProvider struct {
	snapshot   *deltascope.TableSnapshot
	plan       *deltascope.ImpactEstimate
	inspect    func(deltascope.Statement)
	planCalls  int
	tableCalls int
}

func (p *contractMetadataProvider) LoadInstanceFacts(_ context.Context, dialect deltascope.Dialect, _ string) (*deltascope.InstanceFacts, error) {
	switch dialect {
	case deltascope.DialectTiDB:
		return &deltascope.InstanceFacts{Version: "8.0.11-TiDB-v8.5.0"}, nil
	case deltascope.DialectPostgreSQL:
		return &deltascope.InstanceFacts{Version: "PostgreSQL 17.5"}, nil
	default:
		return &deltascope.InstanceFacts{Version: "8.0.36"}, nil
	}
}

func (p *contractMetadataProvider) LoadTableSnapshot(context.Context, deltascope.Dialect, string, string) (*deltascope.TableSnapshot, error) {
	p.tableCalls++
	return p.snapshot, nil
}

func (p *contractMetadataProvider) LoadPlanEstimate(_ context.Context, statement deltascope.Statement) (*deltascope.ImpactEstimate, error) {
	p.planCalls++
	if p.inspect != nil {
		p.inspect(statement)
	}
	return p.plan, nil
}

var (
	_ deltascope.MetadataProvider     = (*contractMetadataProvider)(nil)
	_ deltascope.PlanEstimateProvider = (*contractMetadataProvider)(nil)
)

func TestPublicAuditOfflineMySQLAndDialectSurface(t *testing.T) {
	t.Parallel()
	result, err := deltascope.Audit(context.Background(), deltascope.Request{
		SQL:     "DELETE FROM users WHERE id = 1;",
		Dialect: deltascope.DialectMySQL,
	})
	if err != nil {
		t.Fatalf("Audit: %v", err)
	}
	if len(result.Statements) != 1 {
		t.Fatalf("statements=%d want 1", len(result.Statements))
	}
	if result.Statements[0].Impact == nil {
		t.Fatal("offline DML impact estimate is missing")
	}
	if deltascope.DialectPostgreSQL != "postgresql" || deltascope.DialectTiDB != "tidb" {
		t.Fatal("public dialect vocabulary drifted")
	}
}

func TestPublicPlanEstimateConstantsAssignToImpactEstimate(t *testing.T) {
	t.Parallel()
	rows := int64(25)
	provider := &contractMetadataProvider{
		plan: &deltascope.ImpactEstimate{
			EstimatedRows: &rows,
			RiskLevel:     deltascope.ImpactRiskHigh,
			Confidence:    deltascope.ImpactConfidenceHigh,
			Source:        deltascope.ImpactSourcePlan,
		},
	}
	result, err := deltascope.Audit(context.Background(), deltascope.Request{
		SQL:              "UPDATE users SET status = 'disabled' WHERE id = 1;",
		Dialect:          deltascope.DialectMySQL,
		Schema:           "app",
		MetadataProvider: provider,
	})
	if err != nil {
		t.Fatalf("Audit: %v", err)
	}
	if provider.planCalls != 1 {
		t.Fatalf("plan calls=%d want 1", provider.planCalls)
	}
	impact := result.Statements[0].Impact
	if impact == nil {
		t.Fatal("planned impact estimate is missing")
	}
	if impact.RiskLevel != deltascope.ImpactRiskHigh ||
		impact.Confidence != deltascope.ImpactConfidenceHigh ||
		impact.Source != deltascope.ImpactSourcePlan {
		t.Fatalf("impact=%+v want high/high/plan", impact)
	}
	if impact.EstimatedRows == nil || *impact.EstimatedRows != rows {
		t.Fatalf("estimated rows=%v want %d", impact.EstimatedRows, rows)
	}
}

func TestPublicAuditDoesNotAliasProviderPartitionPlacements(t *testing.T) {
	t.Parallel()
	partitioned, partitionType := true, "range"
	placements := map[string]string{"p0": "p_old", "p_keep": "p_old"}
	provider := &contractMetadataProvider{snapshot: &deltascope.TableSnapshot{
		Schema:              "app",
		Exists:              true,
		Table:               &deltascope.Table{Schema: "app", Name: "t"},
		Partitioned:         &partitioned,
		PartitionType:       &partitionType,
		PartitionNames:      []string{"p0", "p_keep"},
		PartitionPlacements: placements,
		Options:             map[string]string{},
	}}
	if _, err := deltascope.Audit(context.Background(), deltascope.Request{
		SQL:              "ALTER TABLE t DROP PARTITION p0;",
		Dialect:          deltascope.DialectTiDB,
		Schema:           "app",
		MetadataProvider: provider,
	}); err != nil {
		t.Fatalf("Audit: %v", err)
	}
	if provider.tableCalls != 1 {
		t.Fatalf("table reads=%d want 1", provider.tableCalls)
	}
	if !reflect.DeepEqual(placements, map[string]string{"p0": "p_old", "p_keep": "p_old"}) {
		t.Fatalf("provider-owned placements were mutated: %v", placements)
	}
}

func TestPublicAnalyzeQueryAccessOffline(t *testing.T) {
	t.Parallel()
	result, err := deltascope.AnalyzeQueryAccess(context.Background(), deltascope.QueryAccessRequest{
		SQL:           "SELECT id FROM users WHERE id = 1",
		Dialect:       deltascope.DialectMySQL,
		Mode:          deltascope.QueryAccessModeStrict,
		DefaultSchema: "app",
	})
	if err != nil {
		t.Fatalf("AnalyzeQueryAccess: %v", err)
	}
	if result.ReadClassification != deltascope.QueryAccessReadOnly || result.Admission != deltascope.QueryAccessAdmissible {
		t.Fatalf("classification/admission=%s/%s want read_only/admissible", result.ReadClassification, result.Admission)
	}
	if len(result.Relations) != 1 || result.Relations[0].Name != "users" {
		t.Fatalf("relations=%+v want users", result.Relations)
	}
}

func TestPublicOnlineSessionSentinelsBehaveCleanly(t *testing.T) {
	t.Parallel()
	session, err := deltascope.NewOnlineQueryAccessSessionFromConn(context.Background(), nil)
	if session != nil || !errors.Is(err, deltascope.ErrOnlineQueryAccessSessionUnavailable) {
		t.Fatalf("session=%v err=%v want nil/ErrOnlineQueryAccessSessionUnavailable", session, err)
	}
	result, err := deltascope.AnalyzeOnlineQueryAccessWithSession(t.Context(), session, deltascope.QueryAccessRequest{})
	if result != nil || !errors.Is(err, deltascope.ErrOnlineQueryAccessSessionUnavailable) {
		t.Fatalf("result=%v err=%v want nil result and session unavailable", result, err)
	}
	if !errors.Is(deltascope.ErrOnlineQueryAccessPostgreSQLVersionUnsupported, deltascope.ErrOnlineQueryAccessCapabilityUnsupported) {
		t.Fatal("PostgreSQL version failures must match the capability sentinel")
	}
	var _ error = deltascope.ErrOnlineQueryAccessDialectMismatch
}
