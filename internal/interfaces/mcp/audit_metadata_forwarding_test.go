package mcpapi

import (
	"context"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
	publicapi "github.com/Fanduzi/DeltaScope/pkg/deltascope"
)

type spyMCPPlacementAndRGClient struct {
	placementCalled bool
	rgCalled        bool
	seenDialect     spec.Dialect
}

func (s *spyMCPPlacementAndRGClient) LoadInstanceFacts(context.Context, spec.Dialect, string) (*spec.InstanceFacts, error) {
	return nil, nil
}

func (s *spyMCPPlacementAndRGClient) LoadTableSnapshot(context.Context, spec.Dialect, string, string) (*spec.TableSnapshot, error) {
	return nil, nil
}

func (s *spyMCPPlacementAndRGClient) DetectDialect(context.Context) (spec.Dialect, error) {
	return spec.DialectTiDB, nil
}

func (s *spyMCPPlacementAndRGClient) FindSchemasForTable(context.Context, string) ([]string, error) {
	return nil, nil
}

func (s *spyMCPPlacementAndRGClient) Close() error { return nil }

func (s *spyMCPPlacementAndRGClient) LoadPlacementPolicies(_ context.Context, dialect spec.Dialect) (map[string]*spec.PlacementPolicyFact, error) {
	s.placementCalled = true
	s.seenDialect = dialect
	return map[string]*spec.PlacementPolicyFact{
		"p1": {},
	}, nil
}

func (s *spyMCPPlacementAndRGClient) LoadMySQLResourceGroupFacts(_ context.Context, dialect spec.Dialect) (*spec.InstanceFacts, error) {
	s.rgCalled = true
	s.seenDialect = dialect
	return &spec.InstanceFacts{Version: "8.0.46"}, nil
}

func TestMCPPublicMetadataProviderForwardsPlacementAndResourceGroupFacts(t *testing.T) {
	t.Parallel()

	client := &spyMCPPlacementAndRGClient{}
	provider := publicMetadataProvider{client: client}

	var placement publicapi.PlacementPolicyProvider = provider
	policies, err := placement.LoadPlacementPolicies(context.Background(), publicapi.DialectTiDB)
	if err != nil {
		t.Fatalf("LoadPlacementPolicies: %v", err)
	}
	if !client.placementCalled || client.seenDialect != spec.DialectTiDB || policies["p1"] == nil {
		t.Fatalf("expected placement policy forwarding for tidb, called=%v dialect=%q policies=%+v", client.placementCalled, client.seenDialect, policies)
	}

	var rg publicapi.MySQLResourceGroupFactsProvider = provider
	facts, err := rg.LoadMySQLResourceGroupFacts(context.Background(), publicapi.DialectMySQL)
	if err != nil {
		t.Fatalf("LoadMySQLResourceGroupFacts: %v", err)
	}
	if !client.rgCalled || client.seenDialect != spec.DialectMySQL || facts == nil || facts.Version != "8.0.46" {
		t.Fatalf("expected resource group forwarding for mysql, called=%v dialect=%q facts=%+v", client.rgCalled, client.seenDialect, facts)
	}
}
