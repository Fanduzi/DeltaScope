//go:build !postgresql

// Package postgresql provides the PostgreSQL query access stub when built without the postgresql tag.
package postgresql

import (
	"context"
	"errors"
)

// ErrPostgreSQLNotAvailable indicates PostgreSQL support was not compiled in.
var ErrPostgreSQLNotAvailable = errors.New("postgresql support requires build tag: go build -tags postgresql")

// QueryAccessExtractor extracts query access facts from PostgreSQL AST.
type QueryAccessExtractor struct{}

// ExtractQueryAccess returns ErrPostgreSQLNotAvailable when built without the postgresql tag.
func (e *QueryAccessExtractor) ExtractQueryAccess(_ context.Context, _ string, _ string, _ string) (*QueryAccessFacts, error) {
	return nil, ErrPostgreSQLNotAvailable
}
