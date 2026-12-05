package deltascope

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	online "github.com/Fanduzi/DeltaScope/internal/application/online"
	appqa "github.com/Fanduzi/DeltaScope/internal/application/queryaccess"
	mysqlmeta "github.com/Fanduzi/DeltaScope/internal/infrastructure/metadata/mysql"
)

// analyzeMySQLTiDBOnline is the private execution core for MySQL/TiDB online
// query access proof invoked by AnalyzeOnlineQueryAccessWithSession. It derives
// the analysis profile from the identity-derived capability target, binds the
// same-connection resolver, and runs the private builtin semantic service.
func analyzeMySQLTiDBOnline(
	ctx context.Context,
	conn *sql.Conn,
	target online.CapabilityTarget,
	dialect string,
	req QueryAccessRequest,
) (*QueryAccessResult, error) {
	profile := capabilityTargetToAnalysisProfile(target)

	resolver, err := mysqlmeta.NewQueryAccessConnResolver(conn)
	if err != nil {
		return nil, ErrOnlineQueryAccessSessionUnavailable
	}
	mode, err := toDomainQAMode(req.Mode)
	if err != nil {
		return nil, err
	}

	service, err := appqa.NewMySQLTiDBSemanticService(resolver)
	if err != nil {
		return nil, ErrOnlineQueryAccessSessionUnavailable
	}
	appResult, err := service.Analyze(ctx, appqa.QueryAccessRequest{
		SQL:             req.SQL,
		Dialect:         dialect,
		Mode:            string(mode),
		DefaultSchema:   req.DefaultSchema,
		AnalysisProfile: profile,
		SchemaResolver:  resolver,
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

// capabilityTargetToAnalysisProfile maps an identity-derived capability target
// to the application-layer analysis profile.
func capabilityTargetToAnalysisProfile(target online.CapabilityTarget) appqa.AnalysisProfile {
	switch target {
	case online.TargetMySQL57:
		return appqa.AnalysisProfileMySQL57
	case online.TargetMySQL80:
		return appqa.AnalysisProfileMySQL80
	case online.TargetMySQL84:
		return appqa.AnalysisProfileMySQL84
	case online.TargetTiDB85:
		return appqa.AnalysisProfileTiDB85
	default:
		return appqa.AnalysisProfileEmpty
	}
}
