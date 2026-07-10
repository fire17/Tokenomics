package server

import (
	"tokenomics/internal/store"
)

// The AdminStore — admin identity rows, the append-only audit log, and the
// single-use break-glass credential — LIVES in internal/store with the rest of
// the control-plane persistence (SEAM-STORE, VAL-SEAM-STORE-001; revamp-A1
// verdict B fixed the mislayering). This file is the compatibility relay: the
// server plane keeps its established names (server.Admin, server.AdminStore,
// server.NewFileAdminStore, …) as pure aliases so auth/handler/test code and the
// tokenomicsd wiring are unchanged, while the storage concern — including the
// durable SQLite backend (store.NewSQLAdminStore) — has a single home.

// Admin is an authenticated org principal's persisted identity row. See
// store.Admin for the field semantics (least-privilege default, ADR-S15).
type Admin = store.Admin

// AuditRecord is a first-class, append-only audit row (VAL-RBAC-001). See
// store.AuditRecord.
type AuditRecord = store.AuditRecord

// AdminStore persists org principals, the audit log, and break-glass. See
// store.AdminStore for the full method contracts.
type AdminStore = store.AdminStore

// Sentinels relayed from internal/store so errors.Is works across both names.
var (
	// ErrBootstrapClosed — the first-owner window is single-shot (VAL-RBAC-007).
	ErrBootstrapClosed = store.ErrBootstrapClosed
	// ErrBreakGlassSpent — break-glass is single-use (VAL-RBAC-006).
	ErrBreakGlassSpent = store.ErrBreakGlassSpent
	// ErrNotFound is the keyed-miss sentinel server handlers branch on. It is now
	// the SAME sentinel as store.ErrNotFound (the admin store returns the store
	// package's error since the relocation).
	ErrNotFound = store.ErrNotFound
)

// NewMemAdminStore returns an empty in-memory AdminStore (tests, single-run
// servers).
func NewMemAdminStore() AdminStore { return store.NewMemAdminStore() }

// NewFileAdminStore opens (or lazily creates) the JSON-file-backed AdminStore
// (CLI bootstrap two-invocation persistence, VAL-RBAC-007).
func NewFileAdminStore(path string) (AdminStore, error) { return store.NewFileAdminStore(path) }

// HashBreakGlass returns a PHC-style argon2id encoding of cred (VAL-RBAC-006).
func HashBreakGlass(cred string) (string, error) { return store.HashBreakGlass(cred) }

// newAuditID relays the audit-id generator for server-plane id minting (rollout
// ids reuse its entropy).
func newAuditID() string { return store.NewAuditID() }
