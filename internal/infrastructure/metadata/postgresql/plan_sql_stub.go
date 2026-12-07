//go:build !postgresql

package postgresqlmeta

func isPlainMutationExplain(string) bool { return false }
