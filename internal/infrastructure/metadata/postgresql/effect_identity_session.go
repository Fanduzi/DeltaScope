//go:build postgresql

// Package postgresqlmeta provides a session-pinned PostgreSQL handle for effect identity.
package postgresqlmeta

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	appqa "github.com/Fanduzi/DeltaScope/internal/application/queryaccess"
)

var (
	// ErrSessionNotPinned indicates the handle is not a single controlled session.
	ErrSessionNotPinned = errors.New("effect identity requires a session-pinned connection")
	// ErrSessionClosed indicates the pinned session is unavailable.
	ErrSessionClosed = errors.New("effect identity pinned session is closed")
)

// PinnedSession is a single-backend PostgreSQL session for effect-identity lookup.
//
// It intentionally wraps *sql.Conn, not *sql.DB: pool-style multi-connection
// reuse cannot prove search_path / role / database locality for OID facts.
// Callers must not share one PinnedSession across concurrent ResolveEffectIdentities.
// No resolved-identity cache is retained across calls (only the pinned conn).
type PinnedSession struct {
	sqlEffectCatalog
}

// NewPinnedSessionFromConn pins an existing *sql.Conn. conn must be non-nil.
func NewPinnedSessionFromConn(conn *sql.Conn) (*PinnedSession, error) {
	if conn == nil {
		return nil, ErrSessionNotPinned
	}
	return &PinnedSession{sqlEffectCatalog{querier: conn}}, nil
}

// PinSession obtains one connection from db via db.Conn and pins it.
// The returned session owns the conn; Close releases it to the pool.
func PinSession(ctx context.Context, db *sql.DB) (*PinnedSession, error) {
	if db == nil {
		return nil, ErrSessionNotPinned
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: acquire conn", ErrSessionNotPinned)
	}
	return &PinnedSession{sqlEffectCatalog{querier: conn}}, nil
}

// Close releases the pinned connection. Safe to call multiple times.
func (s *PinnedSession) Close() error {
	if s == nil {
		return nil
	}
	conn := s.Conn()
	if conn == nil {
		return nil
	}
	err := conn.Close()
	s.querier = nil
	return err
}

// Conn returns the underlying *sql.Conn for advanced callers. Prefer adapter APIs.
func (s *PinnedSession) Conn() *sql.Conn {
	if s == nil {
		return nil
	}
	conn, _ := s.querier.(*sql.Conn)
	return conn
}

func (s *PinnedSession) requireConn() (*sql.Conn, error) {
	conn := s.Conn()
	if conn == nil {
		return nil, ErrSessionClosed
	}
	return conn, nil
}

// beginRepeatableReadTx starts a REPEATABLE READ READ ONLY transaction
// on the pinned connection. All catalog queries in this transaction see
// the same snapshot, preventing concurrent DDL from causing inconsistency.
func (s *PinnedSession) beginRepeatableReadTx(ctx context.Context) (*sql.Tx, error) {
	conn, err := s.requireConn()
	if err != nil {
		return nil, err
	}
	return conn.BeginTx(ctx, &sql.TxOptions{
		Isolation: sql.LevelRepeatableRead,
		ReadOnly:  true,
	})
}

// CaptureLiveContext reads database OID, role OID, server_version_num, backend
// binding, and expanded ordered search_path namespace OIDs from this session.
// PathEpoch is a stable non-zero constant for a capture pair within one resolve
// (session/db/role/version identity is compared field-wise; search_path is separate).
// Never returns DSN, password, or free-text SQL in the context fields.
func (s *PinnedSession) CaptureLiveContext(ctx context.Context) (appqa.EffectIdentityResolutionContext, error) {
	if s.Conn() == nil {
		return appqa.EffectIdentityResolutionContext{}, ErrSessionClosed
	}
	if err := ctx.Err(); err != nil {
		return appqa.EffectIdentityResolutionContext{}, err
	}
	return s.sqlEffectCatalog.CaptureLiveContext(ctx)
}

// sqlQuerier is implemented by both *sql.Conn and *sql.Tx.
type sqlQuerier interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// sqlEffectCatalog reads effects on a single connection or its transaction.
type sqlEffectCatalog struct {
	querier sqlQuerier
}

func (c sqlEffectCatalog) CaptureLiveContext(ctx context.Context) (appqa.EffectIdentityResolutionContext, error) {
	var (
		databaseOID      uint32
		roleOID          uint32
		serverVersionNum int
		backendPID       int64
	)

	// Single round-trip for scalar session identity facts.
	err := c.querier.QueryRowContext(ctx, `
		select
			(select d.oid from pg_catalog.pg_database d where d.datname = current_database()),
			(select r.oid from pg_catalog.pg_roles r where r.rolname = current_user),
			current_setting('server_version_num')::int,
			pg_catalog.pg_backend_pid()
	`).Scan(&databaseOID, &roleOID, &serverVersionNum, &backendPID)
	if err != nil {
		// Scrub: do not wrap driver text into public surfaces; callers map to lookup_failed.
		return appqa.EffectIdentityResolutionContext{}, errSessionCapture
	}
	if databaseOID == 0 || roleOID == 0 || serverVersionNum == 0 || backendPID == 0 {
		return appqa.EffectIdentityResolutionContext{}, errSessionCapture
	}

	pathOIDs, err := c.captureSearchPathOIDs(ctx)
	if err != nil {
		return appqa.EffectIdentityResolutionContext{}, errSessionCapture
	}

	// Opaque binding: backend + database (never host/user/password).
	binding := "b" + strconv.FormatInt(backendPID, 10) + "-d" + strconv.FormatUint(uint64(databaseOID), 10)

	return appqa.EffectIdentityResolutionContext{
		Bound:               true,
		SessionBinding:      binding,
		PathEpoch:           1, // field-wise session compare; path compared separately
		NamespaceSearchOIDs: pathOIDs,
		DatabaseOID:         databaseOID,
		RoleOID:             roleOID,
		ServerVersionNum:    serverVersionNum,
	}, nil
}

var errSessionCapture = errors.New("session context capture failed")

func (c sqlEffectCatalog) captureSearchPathOIDs(ctx context.Context) ([]uint32, error) {
	rows, err := c.querier.QueryContext(ctx, `
		select n.oid
		from unnest(pg_catalog.current_schemas(true)) with ordinality as s(nspname, ord)
		join pg_catalog.pg_namespace n on n.nspname = s.nspname
		order by s.ord
	`)
	if err != nil {
		return nil, errSessionCapture
	}
	defer rows.Close()

	var out []uint32
	for rows.Next() {
		var oid uint32
		if err := rows.Scan(&oid); err != nil {
			return nil, errSessionCapture
		}
		if oid != 0 {
			out = append(out, oid)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, errSessionCapture
	}
	return out, nil
}

// namespaceOIDByName resolves a schema name to OID (exact nspname match).
func (c sqlEffectCatalog) namespaceOIDByName(ctx context.Context, name string) (uint32, error) {
	if c.querier == nil {
		return 0, ErrSessionClosed
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return 0, sql.ErrNoRows
	}
	var oid uint32
	err := c.querier.QueryRowContext(ctx, `
		select n.oid from pg_catalog.pg_namespace n where n.nspname = $1
	`, name).Scan(&oid)
	return oid, err
}

// typeOIDByName resolves schema-qualified or path-relative type names.
// When schema is empty, walks namespaceSearchOIDs in order (exact typname match).
func (c sqlEffectCatalog) typeOIDByName(ctx context.Context, schema, typname string, path []uint32) (uint32, error) {
	if c.querier == nil {
		return 0, ErrSessionClosed
	}
	typname = strings.TrimSpace(typname)
	if typname == "" {
		return 0, sql.ErrNoRows
	}
	if schema != "" {
		var oid uint32
		err := c.querier.QueryRowContext(ctx, `
			select t.oid
			from pg_catalog.pg_type t
			join pg_catalog.pg_namespace n on n.oid = t.typnamespace
			where n.nspname = $1 and t.typname = $2
		`, schema, typname).Scan(&oid)
		return oid, err
	}
	// Unqualified type: first exact match along path.
	var found []uint32
	for _, ns := range path {
		var oid uint32
		err := c.querier.QueryRowContext(ctx, `
			select t.oid from pg_catalog.pg_type t
			where t.typnamespace = $1 and t.typname = $2
		`, ns, typname).Scan(&oid)
		if err == sql.ErrNoRows {
			continue
		}
		if err != nil {
			return 0, err
		}
		found = append(found, oid)
		break // first path hit only for type name
	}
	if len(found) == 0 {
		return 0, sql.ErrNoRows
	}
	return found[0], nil
}

type operatorRow struct {
	OID               uint32
	NamespaceOID      uint32
	ImplementationOID uint32
	ResultTypeOID     uint32
	Volatility        string
	SchemaName        string
	OperatorName      string
}

func (c sqlEffectCatalog) lookupOperators(ctx context.Context, nsOID uint32, name string, left, right uint32) ([]operatorRow, error) {
	if c.querier == nil {
		return nil, ErrSessionClosed
	}
	rows, err := c.querier.QueryContext(ctx, `
		select o.oid, o.oprnamespace, o.oprcode::pg_catalog.oid, o.oprresult, coalesce(p.provolatile, ''),
		       n.nspname, o.oprname
		from pg_catalog.pg_operator o
		join pg_catalog.pg_namespace n on n.oid = o.oprnamespace
		left join pg_catalog.pg_proc p on p.oid = o.oprcode
		where o.oprnamespace = $1
		  and o.oprname = $2
		  and o.oprleft = $3
		  and o.oprright = $4
	`, nsOID, name, left, right)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []operatorRow
	for rows.Next() {
		var r operatorRow
		if err := rows.Scan(&r.OID, &r.NamespaceOID, &r.ImplementationOID, &r.ResultTypeOID, &r.Volatility, &r.SchemaName, &r.OperatorName); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

type functionRow struct {
	OID          uint32
	NamespaceOID uint32
	ResultType   uint32
	Volatility   string
	SchemaName   string
	FuncName     string
	ArgTypeOIDs  []uint32
}

type countAggregateRow struct {
	OID                   uint32
	NamespaceOID          uint32
	ResultType            uint32
	Volatility            string
	SchemaName            string
	FuncName              string
	ArgTypeOIDs           []uint32
	AggregateClass        string
	PronArgs              int
	PolymorphicTypeOID    uint32
	PolymorphicTypeName   string
	PolymorphicSchemaName string
}

func (c sqlEffectCatalog) lookupFunctions(ctx context.Context, nsOID uint32, name string, argOIDs []uint32) ([]functionRow, error) {
	if c.querier == nil {
		return nil, ErrSessionClosed
	}
	// Exact proargtypes match via oidvector text form ("23 23" or "").
	argVec := oidVectorLiteral(argOIDs)
	rows, err := c.querier.QueryContext(ctx, `
		select p.oid, p.pronamespace, p.prorettype, p.provolatile, n.nspname, p.proname, p.proargtypes::text
		from pg_catalog.pg_proc p
		join pg_catalog.pg_namespace n on n.oid = p.pronamespace
		where p.pronamespace = $1
		  and p.proname = $2
		  and p.proargtypes = $3::pg_catalog.oidvector
	`, nsOID, name, argVec)
	if err != nil {
		return nil, err
	}
	out, err := scanFunctionRows(rows)
	if err != nil {
		return nil, err
	}
	if len(out) > 0 {
		return out, nil
	}
	// Fallback 1: single-arg anyelement (OID 2276) overload.
	if len(argOIDs) == 1 {
		rows, err = c.querier.QueryContext(ctx, `
			select p.oid, p.pronamespace, p.prorettype, p.provolatile, n.nspname, p.proname, p.proargtypes::text
			from pg_catalog.pg_proc p
			join pg_catalog.pg_namespace n on n.oid = p.pronamespace
			where p.pronamespace = $1
			  and p.proname = $2
			  and p.proargtypes = '2276'::pg_catalog.oidvector
		`, nsOID, name)
		if err != nil {
			return nil, err
		}
		out, err = scanFunctionRows(rows)
		if err != nil {
			return nil, err
		}
		if len(out) > 0 {
			return out, nil
		}
	}
	// Fallback 2: purely variadic functions (e.g. COALESCE).
	// Match functions where proargtypes is empty and provariadic > 0.
	// Return the variadic element type OID as the argtypes so the resolved
	// facts carry the polymorphic type, matching the manifest entry.
	if len(argOIDs) > 0 {
		rows, err = c.querier.QueryContext(ctx, `
			select p.oid, p.pronamespace, p.prorettype, p.provolatile, n.nspname, p.proname, p.provariadic::text
			from pg_catalog.pg_proc p
			join pg_catalog.pg_namespace n on n.oid = p.pronamespace
			where p.pronamespace = $1
			  and p.proname = $2
			  and p.proargtypes = ''::pg_catalog.oidvector
			  and p.provariadic > 0
			  and p.pronargs = 0
		`, nsOID, name)
		if err != nil {
			return nil, err
		}
		out, err = scanFunctionRows(rows)
		if err != nil {
			return nil, err
		}
		if len(out) > 0 {
			return out, nil
		}
	}
	// Fallback 3: polymorphic-arg functions (e.g. NULLIF(any, any)).
	// Match functions whose proargtypes contain only polymorphic type OIDs
	// (any=2276, anyelement=2283, anycompatible=5077, etc.) and arity matches.
	if len(argOIDs) > 0 {
		rows, err = c.querier.QueryContext(ctx, `
			select p.oid, p.pronamespace, p.prorettype, p.provolatile, n.nspname, p.proname, p.proargtypes::text
			from pg_catalog.pg_proc p
			join pg_catalog.pg_namespace n on n.oid = p.pronamespace
			where p.pronamespace = $1
			  and p.proname = $2
			  and p.pronargs = $3
			  and p.proargtypes::text ~ '^(2276|2283|2776|3500|3831|5077|5078|5079|5080)( (2276|2283|2776|3500|3831|5077|5078|5079|5080))*$'
		`, nsOID, name, len(argOIDs))
		if err != nil {
			return nil, err
		}
		return scanFunctionRows(rows)
	}
	return out, nil
}

func (c sqlEffectCatalog) lookupCountIntegerOneAggregate(ctx context.Context, pgCatalogOID uint32) ([]countAggregateRow, error) {
	if c.querier == nil {
		return nil, ErrSessionClosed
	}
	rows, err := c.querier.QueryContext(ctx, `
		with any_type as (
			select t.oid, t.typname, n.nspname
			from pg_catalog.pg_type t
			join pg_catalog.pg_namespace n on n.oid = t.typnamespace
			where n.nspname = 'pg_catalog' and t.typname = 'any'
		), search_path as (
			select n.oid, s.ord
			from unnest(pg_catalog.current_schemas(true)) with ordinality as s(nspname, ord)
			join pg_catalog.pg_namespace n on n.nspname = s.nspname
		)
		select p.oid, p.pronamespace, p.prorettype, p.provolatile,
		       n.nspname, p.proname, p.proargtypes::text, p.prokind, p.pronargs,
		       any_type.oid, any_type.typname, any_type.nspname
		from pg_catalog.pg_proc p
		join pg_catalog.pg_namespace n on n.oid = p.pronamespace
		join any_type on p.proargtypes = format('%s', any_type.oid)::pg_catalog.oidvector
		join search_path on search_path.oid = p.pronamespace
		where p.pronamespace = $1
		  and p.proname = 'count'
		  and p.prokind = 'a'
		  and p.pronargs = 1
		  and not exists (
			select 1
			from pg_catalog.pg_proc shadow
			join search_path shadow_path on shadow_path.oid = shadow.pronamespace
			where shadow_path.ord < search_path.ord
			  and shadow.proname = 'count'
			  and shadow.pronargs = 1
			  and shadow.prokind in ('f', 'a', 'p', 'w')
		  )
	`, pgCatalogOID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []countAggregateRow
	for rows.Next() {
		var row countAggregateRow
		var argText string
		if err := rows.Scan(&row.OID, &row.NamespaceOID, &row.ResultType, &row.Volatility, &row.SchemaName,
			&row.FuncName, &argText, &row.AggregateClass, &row.PronArgs, &row.PolymorphicTypeOID,
			&row.PolymorphicTypeName, &row.PolymorphicSchemaName); err != nil {
			return nil, err
		}
		row.ArgTypeOIDs = parseOIDVectorText(argText)
		out = append(out, row)
	}
	return out, rows.Err()
}

func scanFunctionRows(rows *sql.Rows) ([]functionRow, error) {
	defer rows.Close()
	var out []functionRow
	for rows.Next() {
		var r functionRow
		var argText string
		if err := rows.Scan(&r.OID, &r.NamespaceOID, &r.ResultType, &r.Volatility, &r.SchemaName, &r.FuncName, &argText); err != nil {
			return nil, err
		}
		r.ArgTypeOIDs = parseOIDVectorText(argText)
		out = append(out, r)
	}
	return out, rows.Err()
}

type castRow struct {
	OID          uint32
	SourceOID    uint32
	TargetOID    uint32
	CastFuncOID  uint32
	CastMethod   string
	SourceSchema string
	SourceName   string
	TargetSchema string
	TargetName   string
}

func (c sqlEffectCatalog) lookupCasts(ctx context.Context, sourceOID, targetOID uint32) ([]castRow, error) {
	if c.querier == nil {
		return nil, ErrSessionClosed
	}
	rows, err := c.querier.QueryContext(ctx, `
		select c.oid, c.castsource, c.casttarget, coalesce(c.castfunc, 0), c.castmethod::text,
		       ns.nspname, ts.typname, nt.nspname, tt.typname
		from pg_catalog.pg_cast c
		join pg_catalog.pg_type ts on ts.oid = c.castsource
		join pg_catalog.pg_namespace ns on ns.oid = ts.typnamespace
		join pg_catalog.pg_type tt on tt.oid = c.casttarget
		join pg_catalog.pg_namespace nt on nt.oid = tt.typnamespace
		where c.castsource = $1 and c.casttarget = $2
	`, sourceOID, targetOID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []castRow
	for rows.Next() {
		var r castRow
		if err := rows.Scan(&r.OID, &r.SourceOID, &r.TargetOID, &r.CastFuncOID, &r.CastMethod,
			&r.SourceSchema, &r.SourceName, &r.TargetSchema, &r.TargetName); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (c sqlEffectCatalog) columnTypeOID(ctx context.Context, schema, table, column string) (uint32, error) {
	if c.querier == nil {
		return 0, ErrSessionClosed
	}
	var oid uint32
	err := c.querier.QueryRowContext(ctx, `
		SELECT a.atttypid
		FROM pg_catalog.pg_attribute a
		JOIN pg_catalog.pg_class c ON c.oid = a.attrelid
		JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = $1 AND c.relname = $2 AND a.attname = $3
		  AND a.attnum > 0 AND NOT a.attisdropped
	`, schema, table, column).Scan(&oid)
	if err != nil {
		return 0, err
	}
	return oid, nil
}

func (c sqlEffectCatalog) resolveColumnTypeOIDBySearchPath(ctx context.Context, table, column string, searchPathOIDs []uint32) (uint32, error) {
	if c.querier == nil {
		return 0, ErrSessionClosed
	}
	for _, nsOID := range searchPathOIDs {
		var oid uint32
		err := c.querier.QueryRowContext(ctx, `
			SELECT a.atttypid
			FROM pg_catalog.pg_attribute a
			JOIN pg_catalog.pg_class c ON c.oid = a.attrelid
			WHERE c.relnamespace = $1 AND c.relname = $2 AND a.attname = $3
			  AND a.attnum > 0 AND NOT a.attisdropped
		`, nsOID, table, column).Scan(&oid)
		if err == sql.ErrNoRows {
			continue
		}
		if err != nil {
			return 0, err
		}
		if oid != 0 {
			return oid, nil
		}
	}
	return 0, sql.ErrNoRows
}

func oidVectorLiteral(oids []uint32) string {
	if len(oids) == 0 {
		return ""
	}
	parts := make([]string, len(oids))
	for i, o := range oids {
		parts[i] = strconv.FormatUint(uint64(o), 10)
	}
	return strings.Join(parts, " ")
}

func parseOIDVectorText(s string) []uint32 {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	fields := strings.Fields(s)
	out := make([]uint32, 0, len(fields))
	for _, f := range fields {
		v, err := strconv.ParseUint(f, 10, 32)
		if err != nil {
			continue
		}
		out = append(out, uint32(v))
	}
	return out
}
