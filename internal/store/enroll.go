package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"time"
)

// EnrollToken is a single-use device-enrollment token. Only its HASH is ever
// stored — there is no plaintext field on this struct by construction, so no
// query, log line, or list response can leak the token value (VAL-ENROLL-002).
// A token is minted with a ≤24h expiry, burned (UsedAt set) after one successful
// enroll, or revoked by an admin before use.
type EnrollToken struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	TokenHash string     `json:"token_hash"` // hex sha256; NEVER the plaintext
	ExpiresAt time.Time  `json:"expires_at"`
	CreatedBy string     `json:"created_by,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
	UsedAt    *time.Time `json:"used_at,omitempty"`
	Revoked   bool       `json:"revoked,omitempty"`
	// TeamID scopes a minted token to a team: a device that consumes it lands in
	// that team at enroll (VAL-TEAM-006). Empty ⇒ enroll falls back to the org
	// default team, else honestly unassigned. Additive field; round-trips in the
	// durable snapshot with the rest of the token row (persist.go). Bound by
	// SetEnrollTokenTeam so a token never carries a nonexistent team id.
	TeamID string `json:"team_id,omitempty"`
}

// Used reports whether the token has been burned.
func (t EnrollToken) Used() bool { return t.UsedAt != nil }

// DeviceCert is an issued mTLS client cert recorded by serial. Denylisted marks a
// revoked serial: a denylisted cert cannot self-renew (ADR-S7). The record maps a
// presented renew cert back to its dev_id and is the authoritative revocation set.
type DeviceCert struct {
	Serial     string    `json:"serial"`
	DevID      string    `json:"dev_id"`
	NotAfter   time.Time `json:"not_after"`
	Denylisted bool      `json:"denylisted,omitempty"`
	IssuedAt   time.Time `json:"issued_at"`
}

// NewDevID mints an opaque, server-authoritative device id. It is 128 bits of
// crypto-random entropy — NOT derived from hostname, public key, or any client
// input (RES-15) — so it is unguessable and unlinkable to device attributes.
func NewDevID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "dev-" + hex.EncodeToString(b[:]), nil
}

// ---- Devices ---------------------------------------------------------------

// CreateDev inserts (or overwrites) a device row, defaulting EnrolledAt,
// LastSeen, and Status when unset.
func (m *Memory) CreateDev(ctx context.Context, dev Dev) (Dev, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	if dev.EnrolledAt.IsZero() {
		dev.EnrolledAt = now
	}
	if dev.LastSeen.IsZero() {
		dev.LastSeen = now
	}
	if dev.Status == "" {
		dev.Status = "active"
	}
	m.devs[dev.DevID] = dev
	return dev, nil
}

// TouchDev bumps devID's LastSeen to now — the fleet heartbeat (B6). It is
// called from the agent-plane auth chokepoint on every mTLS device request so
// last_seen reflects real activity rather than freezing at CreateDev. An unknown
// dev is a no-op (nil): an unrecorded id must never fail the request path.
func (m *Memory) TouchDev(ctx context.Context, devID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.devs[devID]
	if !ok {
		return nil
	}
	d.LastSeen = m.now()
	m.devs[devID] = d
	return nil
}

// ---- Enrollment tokens -----------------------------------------------------

// CreateEnrollToken mints a hash-only enrollment token (no plaintext is stored)
// and indexes it by both id and token hash.
func (m *Memory) CreateEnrollToken(ctx context.Context, name, tokenHash string, expiresAt time.Time, createdBy string) (EnrollToken, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	tok := EnrollToken{
		ID:        m.nextID("enrtok"),
		Name:      name,
		TokenHash: tokenHash,
		ExpiresAt: expiresAt,
		CreatedBy: createdBy,
		CreatedAt: m.now(),
	}
	cp := tok
	m.enrollTokens[tok.ID] = &cp
	m.tokenByHash[tokenHash] = tok.ID
	return cp, nil
}

// EnrollTokens lists every enrollment token sorted by id (deterministic order).
func (m *Memory) EnrollTokens(ctx context.Context) ([]EnrollToken, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]EnrollToken, 0, len(m.enrollTokens))
	for _, t := range m.enrollTokens {
		out = append(out, *t)
	}
	sortByID(out, func(t EnrollToken) string { return t.ID })
	return out, nil
}

// RevokeEnrollToken marks the token revoked so it can no longer be consumed.
// ErrNotFound for an unknown id.
func (m *Memory) RevokeEnrollToken(ctx context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.enrollTokens[id]
	if !ok {
		return ErrNotFound
	}
	t.Revoked = true
	return nil
}

// ConsumeEnrollToken burns a token by hash (setting UsedAt) after checking it is
// not revoked, already used, or expired, returning the matching typed error.
func (m *Memory) ConsumeEnrollToken(ctx context.Context, tokenHash string, now time.Time) (EnrollToken, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id, ok := m.tokenByHash[tokenHash]
	if !ok {
		return EnrollToken{}, ErrNotFound
	}
	t := m.enrollTokens[id]
	switch {
	case t.Revoked:
		return EnrollToken{}, ErrTokenRevoked
	case t.Used():
		return EnrollToken{}, ErrTokenUsed
	case now.After(t.ExpiresAt):
		return EnrollToken{}, ErrTokenExpired
	}
	used := now
	t.UsedAt = &used
	return *t, nil
}

// ---- Device certs & denylist -----------------------------------------------

// PutCert records (or overwrites) an issued device cert keyed by serial,
// defaulting IssuedAt when unset.
func (m *Memory) PutCert(ctx context.Context, cert DeviceCert) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if cert.IssuedAt.IsZero() {
		cert.IssuedAt = m.now()
	}
	cp := cert
	m.certs[cert.Serial] = &cp
	return nil
}

// Cert returns the recorded device cert for a serial, or ErrNotFound.
func (m *Memory) Cert(ctx context.Context, serial string) (DeviceCert, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	c, ok := m.certs[serial]
	if !ok {
		return DeviceCert{}, ErrNotFound
	}
	return *c, nil
}

// DenylistCert marks a cert serial revoked so it can no longer self-renew.
// ErrNotFound for an unknown serial.
func (m *Memory) DenylistCert(ctx context.Context, serial string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.certs[serial]
	if !ok {
		return ErrNotFound
	}
	c.Denylisted = true
	return nil
}

// IsCertDenylisted reports whether the cert serial has been denylisted. An
// unknown serial reads false (not an error).
func (m *Memory) IsCertDenylisted(ctx context.Context, serial string) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	c, ok := m.certs[serial]
	if !ok {
		return false, nil
	}
	return c.Denylisted, nil
}

// DevCertSerials returns every recorded cert serial issued to devID (the
// current cert plus any prior renewals), sorted. The offboarding revoke
// denylists them all so no still-valid leaf survives (VAL-FRIEND-015).
func (m *Memory) DevCertSerials(ctx context.Context, devID string) ([]string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := []string{}
	for serial, c := range m.certs {
		if c.DevID == devID {
			out = append(out, serial)
		}
	}
	sortByID(out, func(s string) string { return s })
	return out, nil
}

// SetDevStatus updates a device row's lifecycle status (offboarding marks
// "revoked"). ErrNotFound for an unknown dev.
func (m *Memory) SetDevStatus(ctx context.Context, devID, status string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.devs[devID]
	if !ok {
		return ErrNotFound
	}
	d.Status = status
	m.devs[devID] = d
	return nil
}

// ---- Version floor ---------------------------------------------------------

// DesiredVersion returns the authoritative DesiredState version floor for devID
// (zero when none has been set).
func (m *Memory) DesiredVersion(ctx context.Context, devID string) (uint64, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.desiredVer[devID], nil
}

// SetDesiredVersion sets the authoritative DesiredState version floor for devID.
func (m *Memory) SetDesiredVersion(ctx context.Context, devID string, v uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.desiredVer[devID] = v
	return nil
}

// sortByID is a tiny stable sort helper (insertion sort — listings are small).
func sortByID[T any](s []T, key func(T) string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && key(s[j]) < key(s[j-1]); j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}
