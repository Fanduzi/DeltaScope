package httpapi

import (
	"context"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
	"github.com/Fanduzi/DeltaScope/pkg/deltascope"
)

type spyPlacementAndRGClient struct {
	placementCalled bool
	rgCalled        bool
	privilegeCalled bool
	depsCalled      bool
	seenDialect     spec.Dialect
}

func (s *spyPlacementAndRGClient) LoadInstanceFacts(context.Context, spec.Dialect, string) (*spec.InstanceFacts, error) {
	return nil, nil
}

func (s *spyPlacementAndRGClient) LoadTableSnapshot(context.Context, spec.Dialect, string, string) (*spec.TableSnapshot, error) {
	return nil, nil
}

func (s *spyPlacementAndRGClient) DetectDialect(context.Context) (spec.Dialect, error) {
	return spec.DialectTiDB, nil
}

func (s *spyPlacementAndRGClient) FindSchemasForTable(context.Context, string) ([]string, error) {
	return nil, nil
}

func (s *spyPlacementAndRGClient) Close() error { return nil }

func (s *spyPlacementAndRGClient) LoadPlacementPolicies(_ context.Context, dialect spec.Dialect) (map[string]*spec.PlacementPolicyFact, error) {
	s.placementCalled = true
	s.seenDialect = dialect
	return map[string]*spec.PlacementPolicyFact{
		"p1": {},
	}, nil
}

func (s *spyPlacementAndRGClient) LoadMySQLResourceGroupFacts(_ context.Context, dialect spec.Dialect) (*spec.InstanceFacts, error) {
	s.rgCalled = true
	s.seenDialect = dialect
	return &spec.InstanceFacts{Version: "8.0.46"}, nil
}

func (s *spyPlacementAndRGClient) LoadMySQLServerDropPrivilege(_ context.Context, dialect spec.Dialect) (*spec.MySQLServerDropPrivilegeObservation, error) {
	s.privilegeCalled = true
	s.seenDialect = dialect
	return &spec.MySQLServerDropPrivilegeObservation{}, nil
}

func (s *spyPlacementAndRGClient) ResolveMySQLSRSDependencies(context.Context, uint32, *spec.VersionIdentity) (*spec.SRSDependencyFact, error) {
	s.depsCalled = true
	return &spec.SRSDependencyFact{}, nil
}

func TestHTTPPublicMetadataProviderForwardsOptionalCapabilities(t *testing.T) {
	t.Parallel()

	client := &spyPlacementAndRGClient{}
	provider := publicMetadataProvider{client: client}
	if _, err := provider.LoadMySQLServerDropPrivilege(context.Background(), deltascope.DialectMySQL); err != nil {
		t.Fatalf("LoadMySQLServerDropPrivilege: %v", err)
	}
	if !client.privilegeCalled || client.seenDialect != spec.DialectMySQL {
		t.Fatalf("privilege forwarding missing, called=%v dialect=%q", client.privilegeCalled, client.seenDialect)
	}
	reader, ok := newPublicMetadataProvider(client).(interface {
		ResolveMySQLSRSDependencies(context.Context, uint32, *spec.VersionIdentity) (*spec.SRSDependencyFact, error)
	})
	if !ok {
		t.Fatal("newPublicMetadataProvider dropped the SRS dependency reader")
	}
	if _, err := reader.ResolveMySQLSRSDependencies(context.Background(), 4326, nil); err != nil {
		t.Fatal(err)
	}
	if !client.depsCalled {
		t.Fatal("SRS dependency reader was not forwarded")
	}
}

func TestHTTPPublicMetadataProviderForwardsPlacementAndResourceGroupFacts(t *testing.T) {
	t.Parallel()

	client := &spyPlacementAndRGClient{}
	provider := publicMetadataProvider{client: client}

	var placement deltascope.PlacementPolicyProvider = provider
	policies, err := placement.LoadPlacementPolicies(context.Background(), deltascope.DialectTiDB)
	if err != nil {
		t.Fatalf("LoadPlacementPolicies: %v", err)
	}
	if !client.placementCalled || client.seenDialect != spec.DialectTiDB || policies["p1"] == nil {
		t.Fatalf("expected placement policy forwarding for tidb, called=%v dialect=%q policies=%+v", client.placementCalled, client.seenDialect, policies)
	}

	var rg deltascope.MySQLResourceGroupFactsProvider = provider
	facts, err := rg.LoadMySQLResourceGroupFacts(context.Background(), deltascope.DialectMySQL)
	if err != nil {
		t.Fatalf("LoadMySQLResourceGroupFacts: %v", err)
	}
	if !client.rgCalled || client.seenDialect != spec.DialectMySQL || facts == nil || facts.Version != "8.0.46" {
		t.Fatalf("expected resource group forwarding for mysql, called=%v dialect=%q facts=%+v", client.rgCalled, client.seenDialect, facts)
	}
}
