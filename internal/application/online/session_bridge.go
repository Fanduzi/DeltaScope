package online

import (
	"database/sql"
	"errors"
	"sync"
)

// IdentifiedQueryAccessSessionConstructor builds a unified online query access
// session from a caller-owned *sql.Conn whose Observed Server Identity is
// already known. Registered at init time by pkg/deltascope so internal
// transports reuse Observed Server Identity without exposing *online.ServerIdentity
// in the public SDK API.
type IdentifiedQueryAccessSessionConstructor func(conn *sql.Conn, identity *ServerIdentity) (any, error)

var (
	identifiedSessionMu          sync.RWMutex
	identifiedSessionConstructor IdentifiedQueryAccessSessionConstructor
	errIdentifiedSessionUnbound  = errors.New("online query access session bridge is not registered")
)

// RegisterIdentifiedQueryAccessSessionConstructor wires the pkg/deltascope
// identified-connection constructor for internal transports.
func RegisterIdentifiedQueryAccessSessionConstructor(fn IdentifiedQueryAccessSessionConstructor) {
	identifiedSessionMu.Lock()
	identifiedSessionConstructor = fn
	identifiedSessionMu.Unlock()
}

// NewIdentifiedQueryAccessSession constructs a unified online query access
// session from an already-identified connection without re-probing VERSION.
func NewIdentifiedQueryAccessSession(conn *sql.Conn, identity *ServerIdentity) (any, error) {
	identifiedSessionMu.RLock()
	fn := identifiedSessionConstructor
	identifiedSessionMu.RUnlock()
	if fn == nil {
		return nil, errIdentifiedSessionUnbound
	}
	return fn(conn, identity)
}
