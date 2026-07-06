// Package identity is the wiring-layer Identity provider (RES-15): it presents the
// enrolled, server-authoritative dev_id as the single identity the messaging (T4)
// and social (T5) layers consume, so their union interface —
// DevID()/SelfID()/Resolve()/OrgAdminThread()/Presence() — is backed by one source
// of truth: the devs table plus the live presence signal.
//
// It reads a small DevReader (the store's Dev lookup) and an optional Live probe
// (the SSE hub's per-dev liveness). It never imports a presentation package and
// never re-derives identity from client input — the dev_id is whatever enroll
// minted (internal/ca + internal/server).
package identity
