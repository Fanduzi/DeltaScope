//go:build postgresql

package deltascope

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	appqa "github.com/Fanduzi/DeltaScope/internal/application/queryaccess"
	pgmeta "github.com/Fanduzi/DeltaScope/internal/infrastructure/metadata/postgresql"
)

// analyzePostgreSQLOnline is the private execution core for trusted
// PostgreSQL 17 proof invoked by AnalyzeOnlineQueryAccessWithSession. It binds
// the same-connection pinned session, effect identity adapter, and schema
// resolver, runs the exact PG17 manifest and trust policy, and never executes
// user SQL. The connection remains caller-owned: it is never closed, pooled, or
// retried here.
func analyzePostgreSQLOnline(
	ctx context.Context,
	conn *sql.Conn,
	req QueryAccessRequest,
) (*QueryAccessResult, error) {
	svc, err := newTrustedServiceFromConn(conn)
	if err != nil {
		return nil, err
	}

	mode, err := toDomainQAMode(req.Mode)
	if err != nil {
		return nil, err
	}

	appResult, err := svc.Analyze(ctx, appqa.QueryAccessRequest{
		SQL:           req.SQL,
		Dialect:       "postgresql",
		Mode:          string(mode),
		DefaultSchema: req.DefaultSchema,
	})
	if err != nil {
		if errors.Is(err, appqa.ErrExtractionFailed) {
			return nil, err
		}
		return nil, fmt.Errorf("query access analysis: %w", err)
	}

	result := fromDomainQAResult(appResult.DomainResult)
	return &result, nil
}

// newTrustedServiceFromConn creates a trusted application Service from a
// caller-owned *sql.Conn. All resolvers use the same connection, ensuring
// same-backend catalog access for identity, relation, column, and function
// proof.
func newTrustedServiceFromConn(conn *sql.Conn) (*appqa.Service, error) {
	if conn == nil {
		return nil, ErrOnlineQueryAccessSessionUnavailable
	}

	pinned, err := pgmeta.NewPinnedSessionFromConn(conn)
	if err != nil {
		return nil, fmt.Errorf("pin session: %w", err)
	}

	adapter, err := pgmeta.NewEffectIdentityAdapter(pinned)
	if err != nil {
		return nil, fmt.Errorf("identity adapter: %w", err)
	}

	connResolver, err := pgmeta.NewQueryAccessConnResolver(conn)
	if err != nil {
		return nil, fmt.Errorf("conn resolver: %w", err)
	}

	manifest := appqa.NewPG17Manifest()
	policy, err := appqa.NewTrustPolicy(manifest)
	if err != nil {
		return nil, fmt.Errorf("trust policy: %w", err)
	}

	svc, err := appqa.NewTrustedService(adapter, policy, connResolver)
	if err != nil {
		return nil, fmt.Errorf("trusted service: %w", err)
	}

	return svc, nil
}
