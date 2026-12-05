//go:build postgresql

package deltascope

// queryAccessPostgreSQLCapabilityLinked reports that PostgreSQL 17 proof is
// linked and routable in this build. Official DeltaScope binaries are built
// with the postgresql tag and remain PostgreSQL-capable.
func queryAccessPostgreSQLCapabilityLinked() bool { return true }
