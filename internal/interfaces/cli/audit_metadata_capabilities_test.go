package cli

import (
	"context"
	"testing"

	appaudit "github.com/Fanduzi/DeltaScope/internal/application/audit"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

var (
	_ appaudit.MetadataProvider               = cliMetadataProvider{}
	_ appaudit.MySQLServerDropPrivilegeLoader = cliMetadataProvider{}
)

type cliCapabilityClient struct {
	*fakeMetadataClient
	privilegeCalls int
	depsCalls      int
}

func (c *cliCapabilityClient) LoadMySQLServerDropPrivilege(context.Context, spec.Dialect) (*spec.MySQLServerDropPrivilegeObservation, error) {
	c.privilegeCalls++
	return &spec.MySQLServerDropPrivilegeObservation{}, nil
}

func (c *cliCapabilityClient) ResolveMySQLSRSDependencies(context.Context, uint32, *spec.VersionIdentity) (*spec.SRSDependencyFact, error) {
	c.depsCalls++
	return &spec.SRSDependencyFact{}, nil
}

func TestCLIMetadataProviderForwardsOptionalCapabilities(t *testing.T) {
	t.Parallel()
	client := &cliCapabilityClient{fakeMetadataClient: &fakeMetadataClient{}}

	loader := cliMetadataProvider{client: client}
	if _, err := loader.LoadMySQLServerDropPrivilege(context.Background(), spec.DialectMySQL); err != nil {
		t.Fatal(err)
	}
	if client.privilegeCalls != 1 {
		t.Fatalf("privilege calls=%d want 1", client.privilegeCalls)
	}

	reader, ok := newCLIMetadataProvider(client).(appaudit.MySQLSRSDependencyReader)
	if !ok {
		t.Fatal("newCLIMetadataProvider dropped the SRS dependency reader")
	}
	if _, err := reader.ResolveMySQLSRSDependencies(context.Background(), 4326, nil); err != nil {
		t.Fatal(err)
	}
	if client.depsCalls != 1 {
		t.Fatalf("deps calls=%d want 1", client.depsCalls)
	}
}
