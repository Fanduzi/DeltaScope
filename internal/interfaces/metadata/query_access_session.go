// Package metadata exposes shared helpers for metadata-aware and offline interface adapters.
package metadata

import (
	"context"
	"database/sql"

	"github.com/Fanduzi/DeltaScope/internal/application/online"
	"github.com/Fanduzi/DeltaScope/pkg/deltascope"
)

// OnlineSessionFromConn constructs a unified session from a caller-owned connection.
type OnlineSessionFromConn func(context.Context, *sql.Conn) (*deltascope.OnlineQueryAccessSession, error)

// AttachOnlineQueryAccessSession wraps an opened online session for unified Query Access.
// A nil session or a session without identity uses fromConn. A session that already
// observed server identity uses the internal online.NewIdentifiedQueryAccessSession
// bridge so transports do not probe VERSION again.
func AttachOnlineQueryAccessSession(ctx context.Context, session *online.Session, fromConn OnlineSessionFromConn) (*deltascope.OnlineQueryAccessSession, error) {
	if session == nil {
		return fromConn(ctx, nil)
	}
	if session.Identity != nil {
		raw, err := online.NewIdentifiedQueryAccessSession(session.Conn, session.Identity)
		if err != nil {
			return nil, err
		}
		attached, ok := raw.(*deltascope.OnlineQueryAccessSession)
		if !ok || attached == nil {
			return nil, deltascope.ErrOnlineQueryAccessSessionUnavailable
		}
		return attached, nil
	}
	return fromConn(ctx, session.Conn)
}
