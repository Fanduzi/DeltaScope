//go:build postgresql

// Package postgresqlmeta implements facts-only EffectIdentityResolver against pg_catalog.
package postgresqlmeta

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	appqa "github.com/Fanduzi/DeltaScope/internal/application/queryaccess"
	domain "github.com/Fanduzi/DeltaScope/internal/domain/queryaccess"
)

// effectIdentityCatalog is the session-pinned catalog surface used by the adapter.
// Production uses a pinned connection or its transaction; tests use a fake catalog.
type effectIdentityCatalog interface {
	CaptureLiveContext(ctx context.Context) (appqa.EffectIdentityResolutionContext, error)
	namespaceOIDByName(ctx context.Context, name string) (uint32, error)
	typeOIDByName(ctx context.Context, schema, typname string, path []uint32) (uint32, error)
	lookupOperators(ctx context.Context, nsOID uint32, name string, left, right uint32) ([]operatorRow, error)
	lookupFunctions(ctx context.Context, nsOID uint32, name string, argOIDs []uint32) ([]functionRow, error)
	lookupCountIntegerOneAggregate(ctx context.Context, pgCatalogOID uint32) ([]countAggregateRow, error)
	lookupCasts(ctx context.Context, sourceOID, targetOID uint32) ([]castRow, error)
	columnTypeOID(ctx context.Context, schema, table, column string) (uint32, error)
	resolveColumnTypeOIDBySearchPath(ctx context.Context, table, column string, searchPathOIDs []uint32) (uint32, error)
}

// EffectIdentityAdapter resolves operator/function/cast catalog facts on one
// pinned PostgreSQL session. It does not apply manifest trust or admission.
//
// Contract:
//   - Production constructors accept only *PinnedSession (single *sql.Conn),
//     never a pool-style *sql.DB used directly for multi-connection lookups.
//   - ResolveEffectIdentities: capture live context → lookup → re-capture live →
//     GateIdentityBatchAgainstLiveContext.
//   - No cross-session fact cache.
type EffectIdentityAdapter struct {
	catalog effectIdentityCatalog
}

// NewEffectIdentityAdapter builds a facts-only resolver on a pinned session.
func NewEffectIdentityAdapter(session *PinnedSession) (*EffectIdentityAdapter, error) {
	if session == nil || session.Conn() == nil {
		return nil, ErrSessionNotPinned
	}
	return &EffectIdentityAdapter{catalog: session}, nil
}

// NewEffectIdentityAdapterFromDB is intentionally omitted: callers must PinSession
// (or NewPinnedSessionFromConn) so OID facts stay on one controlled backend.

var _ appqa.EffectIdentityResolver = (*EffectIdentityAdapter)(nil)
var _ appqa.ControlledEffectIdentityResolver = (*EffectIdentityAdapter)(nil)
var _ appqa.AtomicProofResolver = (*EffectIdentityAdapter)(nil)
var _ effectIdentityCatalog = (*PinnedSession)(nil)

// CaptureExecutionBoundContext implements appqa.ControlledEffectIdentityResolver.
// Returns the pinned session's current live resolution context. The application
// uses this to set explicit Resolution on the request, proving session binding.
func (a *EffectIdentityAdapter) CaptureExecutionBoundContext(ctx context.Context) (appqa.EffectIdentityResolutionContext, error) {
	if a == nil || a.catalog == nil {
		return appqa.EffectIdentityResolutionContext{}, ErrSessionNotPinned
	}
	return a.catalog.CaptureLiveContext(ctx)
}

// ResolveColumnTypeOIDs resolves type OIDs for operand columns on the pinned session.
// Returns a map from candidate ordinal to type OID slice.
// Resolves binary operators and functions whose operands are all direct columns
// from base tables.
// Returns empty map if any column cannot be resolved (fail-closed).
func (a *EffectIdentityAdapter) ResolveColumnTypeOIDs(ctx context.Context, candidates []appqa.EffectCandidate) (map[int][]uint32, error) {
	if a == nil || a.catalog == nil {
		return nil, ErrSessionNotPinned
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	live, err := a.catalog.CaptureLiveContext(ctx)
	if err != nil {
		return nil, err
	}

	result := make(map[int][]uint32)
	for _, cand := range candidates {
		typeOIDs, resolved := resolveDirectColumnOperandTypeOIDs(ctx, a.catalog, cand, live.NamespaceSearchOIDs)
		if !resolved {
			continue
		}
		result[cand.Ordinal] = typeOIDs
	}
	return result, nil
}

// ResolveEffectIdentities implements appqa.EffectIdentityResolver.
func (a *EffectIdentityAdapter) ResolveEffectIdentities(ctx context.Context, req appqa.EffectIdentityRequest) (appqa.EffectIdentityBatch, error) {
	if a == nil || a.catalog == nil {
		return appqa.EffectIdentityBatch{}, ErrSessionNotPinned
	}
	if err := ctx.Err(); err != nil {
		return appqa.EffectIdentityBatch{}, err
	}
	if err := appqa.ValidateEffectIdentityRequest(req); err != nil {
		return appqa.EffectIdentityBatch{}, err
	}

	// 1) Live context before lookup.
	live1, err := a.catalog.CaptureLiveContext(ctx)
	if err != nil {
		return unavailableAll(req), nil
	}
	if !appqa.ResolutionContextSessionComplete(live1) {
		return unavailableAll(req), nil
	}

	// If caller supplied a session-complete resolution, it must match live session
	// identity (binding/db/role/version/epoch). Search path may differ only if
	// every candidate is explicit-schema; still require session compatibility.
	//
	// Unbound requests (no Resolution) are rejected: the application layer must
	// capture execution-bound context explicitly via CaptureExecutionBoundContext
	// before calling the adapter. This prevents direct callers from bypassing
	// the context-binding path.
	workReq := req
	if appqa.ResolutionContextSessionComplete(req.Resolution) {
		if !appqa.ResolutionContextSessionCompatible(req.Resolution, live1) {
			return unavailableAll(req), nil
		}
		// Prefer live path OIDs (authoritative for this session).
		workReq.Resolution = live1
	} else {
		// Incomplete or unbound Resolution: reject all candidates.
		return unavailableAll(req), nil
	}

	// 2) Catalog lookups under the pinned session.
	batch := resolveIdentityBatch(ctx, a.catalog, workReq, workReq.Candidates, false)

	// 3) Live context after lookup + gate (TOCTOU).
	live2, liveErr := a.catalog.CaptureLiveContext(ctx)
	return appqa.GateIdentityBatchAgainstLiveContext(workReq, batch, func() (appqa.EffectIdentityResolutionContext, error) {
		return live2, liveErr
	}), nil
}

func unavailableAll(req appqa.EffectIdentityRequest) appqa.EffectIdentityBatch {
	return appqa.BuildUnavailableBatch(req.Candidates)
}

func resolveIdentityBatch(ctx context.Context, catalog effectIdentityCatalog, req appqa.EffectIdentityRequest, candidates []appqa.EffectCandidate, atomic bool) appqa.EffectIdentityBatch {
	items := make([]appqa.EffectIdentityItem, 0, len(candidates))
	for _, cand := range candidates {
		items = append(items, resolveOne(ctx, catalog, req, cand, atomic))
	}
	return appqa.NormalizeEffectIdentityBatch(items)
}

func resolveOne(ctx context.Context, catalog effectIdentityCatalog, req appqa.EffectIdentityRequest, cand appqa.EffectCandidate, atomic bool) appqa.EffectIdentityItem {
	item := appqa.EffectIdentityItem{Ordinal: cand.Ordinal}

	// Operand kinds that require type inference beyond exact OID pins.
	if hasUnresolvedTypeKind(cand) {
		item.Status = domain.IdentityStatusCoercionGap
		return item
	}

	switch cand.Kind {
	case appqa.EffectCandidateOperator:
		return resolveOperator(ctx, catalog, req, cand)
	case appqa.EffectCandidateFunction:
		// The dedicated COUNT(1) lookup requires the atomic proof snapshot.
		if atomic && appqa.IsExactCountIntegerOneCandidate(cand) {
			return resolveCountIntegerOne(ctx, catalog, req, cand)
		}
		return resolveFunction(ctx, catalog, req, cand)
	case appqa.EffectCandidateCast:
		return resolveCast(ctx, catalog, req, cand)
	default:
		item.Status = domain.IdentityStatusUnknown
		return item
	}
}

func hasUnresolvedTypeKind(cand appqa.EffectCandidate) bool {
	// Arity-0 functions (e.g. count(*)) need no type resolution regardless
	// of OperandKinds (star is a structural hint, not a type-bearing operand).
	if cand.Kind == appqa.EffectCandidateFunction && cand.Arity == 0 {
		return false
	}
	// Integer_one operands (e.g. COUNT(1)) are resolved via catalog fallback,
	// not column type inference. They do not require exact type OIDs.
	if appqa.IsExactCountIntegerOneCandidate(cand) {
		return false
	}
	for _, k := range cand.OperandKinds {
		switch k {
		case "param", "star", "subquery", "expr", "unknown":
			// Without exact type OIDs these are not exact-match resolvable.
			return true
		}
	}
	return false
}

func resolveOperator(ctx context.Context, catalog effectIdentityCatalog, req appqa.EffectIdentityRequest, cand appqa.EffectCandidate) appqa.EffectIdentityItem {
	item := appqa.EffectIdentityItem{Ordinal: cand.Ordinal}
	name, schema, ok := candidateName(cand)
	if !ok || name == "" {
		item.Status = domain.IdentityStatusUnknown
		return item
	}
	typeOIDs := req.OperandTypeOIDs[cand.Ordinal]
	if len(typeOIDs) != cand.Arity || cand.Arity == 0 {
		// Exact operand OIDs required; missing ⇒ coercion_gap (not name guess).
		item.Status = domain.IdentityStatusCoercionGap
		return item
	}
	var left, right uint32
	switch cand.Arity {
	case 1:
		// Unary: PostgreSQL uses 0 on the unused side; we require one type OID.
		left, right = 0, typeOIDs[0]
	case 2:
		left, right = typeOIDs[0], typeOIDs[1]
	default:
		item.Status = domain.IdentityStatusUnknown
		return item
	}

	nsList, status := namespacesForCandidate(ctx, catalog, req, schema, cand)
	if status != "" {
		item.Status = status
		return item
	}

	var matches []operatorRow
	for _, ns := range nsList {
		rows, err := catalog.lookupOperators(ctx, ns, name, left, right)
		if err != nil {
			item.Status = appqa.MapCatalogErrorToStatus(err)
			return item
		}
		matches = append(matches, rows...)
	}
	switch len(matches) {
	case 0:
		item.Status = domain.IdentityStatusUnknown
		return item
	case 1:
		r := matches[0]
		facts := &appqa.EffectIdentityFacts{
			Kind:               appqa.EffectCandidateOperator,
			ObjectOID:          r.OID,
			NamespaceOID:       r.NamespaceOID,
			OperandTypeOIDs:    append([]uint32(nil), typeOIDs...),
			ResultTypeOID:      r.ResultTypeOID,
			ImplementationOID:  r.ImplementationOID,
			Volatility:         appqa.EffectVolatility(r.Volatility),
			CanonicalSignature: fmt.Sprintf("%s.%s(%s)", r.SchemaName, r.OperatorName, joinOIDs(typeOIDs)),
			ResolvedSchemaName: r.SchemaName,
			ResolvedObjectName: r.OperatorName,
		}
		appqa.StampFactsFromResolution(facts, req.Resolution)
		item.Status = domain.IdentityStatusResolved
		item.Facts = facts
		return item
	default:
		item.Status = domain.IdentityStatusAmbiguous
		return item
	}
}

func resolveFunction(ctx context.Context, catalog effectIdentityCatalog, req appqa.EffectIdentityRequest, cand appqa.EffectCandidate) appqa.EffectIdentityItem {
	item := appqa.EffectIdentityItem{Ordinal: cand.Ordinal}
	name, schema, ok := candidateName(cand)
	if !ok || name == "" {
		item.Status = domain.IdentityStatusUnknown
		return item
	}
	argOIDs := req.OperandTypeOIDs[cand.Ordinal]
	// Arity 0 (e.g. count(*)) allows empty arg list; otherwise require exact length.
	if cand.Arity > 0 && len(argOIDs) != cand.Arity {
		item.Status = domain.IdentityStatusCoercionGap
		return item
	}
	if cand.Arity == 0 {
		argOIDs = nil
	}

	nsList, status := namespacesForCandidate(ctx, catalog, req, schema, cand)
	if status != "" {
		item.Status = status
		return item
	}

	var matches []functionRow
	for _, ns := range nsList {
		rows, err := catalog.lookupFunctions(ctx, ns, name, argOIDs)
		if err != nil {
			item.Status = appqa.MapCatalogErrorToStatus(err)
			return item
		}
		matches = append(matches, rows...)
	}
	switch len(matches) {
	case 0:
		item.Status = domain.IdentityStatusUnknown
		return item
	case 1:
		r := matches[0]
		facts := &appqa.EffectIdentityFacts{
			Kind:               appqa.EffectCandidateFunction,
			ObjectOID:          r.OID,
			NamespaceOID:       r.NamespaceOID,
			OperandTypeOIDs:    append([]uint32(nil), r.ArgTypeOIDs...),
			ResultTypeOID:      r.ResultType,
			Volatility:         appqa.EffectVolatility(r.Volatility),
			CanonicalSignature: fmt.Sprintf("%s.%s(%s)", r.SchemaName, r.FuncName, joinOIDs(r.ArgTypeOIDs)),
			ResolvedSchemaName: r.SchemaName,
			ResolvedObjectName: r.FuncName,
		}
		appqa.StampFactsFromResolution(facts, req.Resolution)
		item.Status = domain.IdentityStatusResolved
		item.Facts = facts
		return item
	default:
		item.Status = domain.IdentityStatusAmbiguous
		return item
	}
}

func resolveCountIntegerOne(ctx context.Context, cat effectIdentityCatalog, req appqa.EffectIdentityRequest, cand appqa.EffectCandidate) appqa.EffectIdentityItem {
	item := appqa.EffectIdentityItem{Ordinal: cand.Ordinal}

	pgCatalogOID, err := cat.namespaceOIDByName(ctx, appqa.PgCatalogNamespaceName)
	if err != nil || pgCatalogOID == 0 {
		if err != nil {
			item.Status = appqa.MapCatalogErrorToStatus(err)
		} else {
			item.Status = domain.IdentityStatusUnknown
		}
		return item
	}
	rows, err := cat.lookupCountIntegerOneAggregate(ctx, pgCatalogOID)
	if err != nil {
		item.Status = appqa.MapCatalogErrorToStatus(err)
		return item
	}
	switch len(rows) {
	case 0:
		item.Status = domain.IdentityStatusUnknown
		return item
	case 1:
		row := rows[0]
		if row.OID == 0 || row.NamespaceOID != pgCatalogOID || row.SchemaName != appqa.PgCatalogNamespaceName ||
			row.FuncName != "count" || row.AggregateClass != "a" || row.PronArgs != 1 ||
			len(row.ArgTypeOIDs) != 1 || row.ArgTypeOIDs[0] == 0 || row.PolymorphicTypeOID == 0 ||
			row.ArgTypeOIDs[0] != row.PolymorphicTypeOID || row.PolymorphicTypeName != "any" ||
			row.PolymorphicSchemaName != appqa.PgCatalogNamespaceName {
			item.Status = domain.IdentityStatusLookupFailed
			return item
		}
		facts := &appqa.EffectIdentityFacts{
			Kind:               appqa.EffectCandidateFunction,
			AggregateClass:     row.AggregateClass,
			ObjectOID:          row.OID,
			NamespaceOID:       row.NamespaceOID,
			OperandTypeOIDs:    append([]uint32(nil), row.ArgTypeOIDs...),
			ResultTypeOID:      row.ResultType,
			Volatility:         appqa.EffectVolatility(row.Volatility),
			CanonicalSignature: fmt.Sprintf("%s.%s(%s)", row.SchemaName, row.FuncName, joinOIDs(row.ArgTypeOIDs)),
			ResolvedSchemaName: row.SchemaName,
			ResolvedObjectName: row.FuncName,
		}
		appqa.StampFactsFromResolution(facts, req.Resolution)
		item.Status = domain.IdentityStatusResolved
		item.Facts = facts
		return item
	default:
		item.Status = domain.IdentityStatusAmbiguous
		return item
	}
}

func resolveCast(ctx context.Context, catalog effectIdentityCatalog, req appqa.EffectIdentityRequest, cand appqa.EffectCandidate) appqa.EffectIdentityItem {
	item := appqa.EffectIdentityItem{Ordinal: cand.Ordinal}
	// Source type from OperandTypeOIDs[0]; target from TargetTypePath.
	srcOIDs := req.OperandTypeOIDs[cand.Ordinal]
	if len(srcOIDs) != 1 || srcOIDs[0] == 0 {
		item.Status = domain.IdentityStatusCoercionGap
		return item
	}
	targetOID, err := resolveTargetTypeOID(ctx, catalog, req, cand)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			item.Status = domain.IdentityStatusUnknown
			return item
		}
		item.Status = appqa.MapCatalogErrorToStatus(err)
		return item
	}
	if targetOID == 0 {
		item.Status = domain.IdentityStatusUnknown
		return item
	}

	rows, err := catalog.lookupCasts(ctx, srcOIDs[0], targetOID)
	if err != nil {
		item.Status = appqa.MapCatalogErrorToStatus(err)
		return item
	}
	switch len(rows) {
	case 0:
		// No exact cast row — not a coercion search.
		item.Status = domain.IdentityStatusUnknown
		return item
	case 1:
		r := rows[0]
		method := appqa.EffectCastMethod(r.CastMethod)
		facts := &appqa.EffectIdentityFacts{
			Kind:               appqa.EffectCandidateCast,
			ObjectOID:          r.OID,
			OperandTypeOIDs:    []uint32{r.SourceOID},
			ResultTypeOID:      r.TargetOID,
			CastMethod:         method,
			CastFunctionOID:    r.CastFuncOID,
			CanonicalSignature: fmt.Sprintf("cast(%s.%s->%s.%s)", r.SourceSchema, r.SourceName, r.TargetSchema, r.TargetName),
		}
		// Cast rows are not namespaced like operators; leave NamespaceOID 0 or set target ns.
		appqa.StampFactsFromResolution(facts, req.Resolution)
		item.Status = domain.IdentityStatusResolved
		item.Facts = facts
		return item
	default:
		item.Status = domain.IdentityStatusAmbiguous
		return item
	}
}

func resolveTargetTypeOID(ctx context.Context, catalog effectIdentityCatalog, req appqa.EffectIdentityRequest, cand appqa.EffectCandidate) (uint32, error) {
	path := cand.TargetTypePath
	if len(path) == 0 {
		return 0, sql.ErrNoRows
	}
	var schema, typ string
	if len(path) == 1 {
		typ = path[0]
	} else {
		schema = path[0]
		typ = path[len(path)-1]
	}
	return catalog.typeOIDByName(ctx, schema, typ, req.Resolution.NamespaceSearchOIDs)
}

// namespacesForCandidate returns namespace OIDs to search.
// Explicit schema → single namespace OID (or unknown).
// Unqualified → full search path; empty path → unavailable.
func namespacesForCandidate(ctx context.Context, catalog effectIdentityCatalog, req appqa.EffectIdentityRequest, schema string, cand appqa.EffectCandidate) ([]uint32, domain.IdentityStatus) {
	if appqa.CandidateExplicitlyQualified(cand) || schema != "" {
		if schema == "" {
			return nil, domain.IdentityStatusUnknown
		}
		oid, err := catalog.namespaceOIDByName(ctx, schema)
		if err == sql.ErrNoRows {
			return nil, domain.IdentityStatusUnknown
		}
		if err != nil {
			return nil, appqa.MapCatalogErrorToStatus(err)
		}
		return []uint32{oid}, ""
	}
	// Unqualified: require usable path; never invent pg_catalog.
	if !appqa.ResolutionContextUsableForUnqualified(req.Resolution) {
		return nil, domain.IdentityStatusUnavailable
	}
	return append([]uint32(nil), req.Resolution.NamespaceSearchOIDs...), ""
}

func candidateName(cand appqa.EffectCandidate) (name, schema string, ok bool) {
	path := cand.NamePath
	if len(path) == 0 {
		return "", "", false
	}
	if len(path) == 1 {
		return path[0], "", true
	}
	return path[len(path)-1], path[0], true
}

// ResolveColumnTypesAndEffectIdentities performs column type OID resolution
// and effect identity resolution in a single atomic REPEATABLE READ transaction.
// This ensures both type facts and identity facts come from the same catalog
// snapshot, preventing TOCTOU issues with concurrent DDL.
//
// Returns the final execution-bound context captured INSIDE the atomic
// transaction for TOCTOU validation by the application.
func (a *EffectIdentityAdapter) ResolveColumnTypesAndEffectIdentities(
	ctx context.Context,
	candidates []appqa.EffectCandidate,
	req appqa.EffectIdentityRequest,
) (map[int][]uint32, appqa.EffectIdentityBatch, appqa.EffectIdentityResolutionContext, error) {
	if a == nil || a.catalog == nil {
		return nil, appqa.EffectIdentityBatch{}, appqa.EffectIdentityResolutionContext{}, ErrSessionNotPinned
	}
	if err := ctx.Err(); err != nil {
		return nil, appqa.EffectIdentityBatch{}, appqa.EffectIdentityResolutionContext{}, err
	}

	// Access the pinned session to start a REPEATABLE READ transaction.
	pinned, ok := a.catalog.(*PinnedSession)
	if !ok {
		return nil, appqa.EffectIdentityBatch{}, appqa.EffectIdentityResolutionContext{}, errors.New("atomic proof requires PinnedSession")
	}

	tx, err := pinned.beginRepeatableReadTx(ctx)
	if err != nil {
		return nil, appqa.EffectIdentityBatch{}, appqa.EffectIdentityResolutionContext{}, err
	}
	defer tx.Rollback() //nolint:errcheck // rollback is best-effort

	txCat := sqlEffectCatalog{querier: tx}

	// 1) Live context before lookup (under tx snapshot).
	live1, err := txCat.CaptureLiveContext(ctx)
	if err != nil {
		return nil, appqa.BuildUnavailableBatch(candidates), appqa.EffectIdentityResolutionContext{}, nil
	}
	if !appqa.ResolutionContextSessionComplete(live1) {
		return nil, appqa.BuildUnavailableBatch(candidates), appqa.EffectIdentityResolutionContext{}, nil
	}

	// Validate caller-supplied resolution matches live session.
	workReq := req
	if appqa.ResolutionContextSessionComplete(req.Resolution) {
		if !appqa.ResolutionContextSessionCompatible(req.Resolution, live1) {
			return nil, appqa.BuildUnavailableBatch(candidates), appqa.EffectIdentityResolutionContext{}, nil
		}
		workReq.Resolution = live1
	} else {
		return nil, appqa.BuildUnavailableBatch(candidates), appqa.EffectIdentityResolutionContext{}, nil
	}

	// 2) Resolve direct-column operand type OIDs under the same tx.
	typeOIDs := make(map[int][]uint32)
	for _, cand := range candidates {
		resolvedOIDs, resolved := resolveDirectColumnOperandTypeOIDs(ctx, txCat, cand, live1.NamespaceSearchOIDs)
		if !resolved {
			continue
		}
		typeOIDs[cand.Ordinal] = resolvedOIDs
	}

	// Merge caller-provided OperandTypeOIDs with resolved column type OIDs.
	// Resolved OIDs take precedence for candidates that have column refs.
	mergedTypeOIDs := make(map[int][]uint32, len(req.OperandTypeOIDs)+len(typeOIDs))
	for k, v := range req.OperandTypeOIDs {
		mergedTypeOIDs[k] = v
	}
	for k, v := range typeOIDs {
		mergedTypeOIDs[k] = v
	}
	workReq.OperandTypeOIDs = mergedTypeOIDs

	// 3) Resolve effect identities under the same tx.
	batch := resolveIdentityBatch(ctx, txCat, workReq, candidates, true)

	// 4) Live context after lookup + gate (TOCTOU) under same tx.
	// This is the final context captured INSIDE the atomic operation.
	live2, liveErr := txCat.CaptureLiveContext(ctx)
	batch = appqa.GateIdentityBatchAgainstLiveContext(workReq, batch, func() (appqa.EffectIdentityResolutionContext, error) {
		return live2, liveErr
	})

	// 5) Commit the REPEATABLE READ transaction.
	if err := tx.Commit(); err != nil {
		return nil, appqa.BuildUnavailableBatch(candidates), appqa.EffectIdentityResolutionContext{}, nil
	}

	// Return live2 as the final execution-bound context for TOCTOU validation.
	// If live2 capture failed, return empty context (will fail validation).
	finalCtx := live2
	if liveErr != nil {
		finalCtx = appqa.EffectIdentityResolutionContext{}
	}

	return typeOIDs, batch, finalCtx, nil
}

func joinOIDs(oids []uint32) string {
	if len(oids) == 0 {
		return ""
	}
	parts := make([]string, len(oids))
	for i, o := range oids {
		parts[i] = strconv.FormatUint(uint64(o), 10)
	}
	return strings.Join(parts, ",")
}
