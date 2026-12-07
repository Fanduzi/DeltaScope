package auditmeta

import (
	"testing"

	appaudit "github.com/Fanduzi/DeltaScope/internal/application/audit"
)

func TestClientPreservesOptionalMetadataCapabilities(t *testing.T) {
	t.Parallel()
	var client Client = NewMySQLClient(nil)
	if _, ok := client.(appaudit.MySQLServerDropPrivilegeLoader); !ok {
		t.Fatal("mysqlClient must expose LoadMySQLServerDropPrivilege")
	}
	if _, ok := client.(appaudit.MySQLSRSDependencyReader); !ok {
		t.Fatal("mysqlClient must expose ResolveMySQLSRSDependencies")
	}
}
