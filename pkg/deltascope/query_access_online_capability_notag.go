//go:build !postgresql

package deltascope

// queryAccessPostgreSQLCapabilityLinked reports that PostgreSQL 17 proof is
// not linked in this source build, so the unified online entry fails closed
// for an observed PostgreSQL target.
func queryAccessPostgreSQLCapabilityLinked() bool { return false }
