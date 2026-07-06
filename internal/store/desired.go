package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"tokenomics/internal/wire"
)

// desiredEntry is one dev's cached SIGNED DesiredState plus its content ETag. The
// store is a dumb holder: the unit is signed by the online sub-key seam
// (internal/sign) at deploy time and handed here already-signed. Serving it is
// the 304/ETag fast path an agent's idle sync rides (VAL-DESIRED-001).
type desiredEntry struct {
	state wire.DesiredState
	etag  string
}

// trustEntry is the current root-signed TrustBundle plus its content ETag — the
// offline-rotation fallback served at GET /v1/trust (VAL-DESIRED-008).
type trustEntry struct {
	bundle wire.TrustBundle
	etag   string
}

// SetDesired caches devID's SIGNED DesiredState and (re)computes its ETag. The
// caller MUST have signed d already; the store never signs (signing is the online
// sub-key seam). A change to any field — including Sig — yields a new ETag.
func (m *Memory) SetDesired(devID string, d wire.DesiredState) error {
	etag, err := contentETag(d)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.desired[devID] = desiredEntry{state: d, etag: etag}
	return nil
}

// Desired returns devID's signed DesiredState and its ETag, or ErrNotFound when
// no unit has been deployed to that device.
func (m *Memory) Desired(ctx context.Context, devID string) (wire.DesiredState, string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	e, ok := m.desired[devID]
	if !ok {
		return wire.DesiredState{}, "", ErrNotFound
	}
	return e.state, e.etag, nil
}

// SetTrust caches the current root-signed TrustBundle and (re)computes its ETag.
func (m *Memory) SetTrust(tb wire.TrustBundle) error {
	etag, err := contentETag(tb)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.trust = &trustEntry{bundle: tb, etag: etag}
	return nil
}

// Trust returns the current root-signed TrustBundle and its ETag, or ErrNotFound
// when none is configured.
func (m *Memory) Trust(ctx context.Context) (wire.TrustBundle, string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.trust == nil {
		return wire.TrustBundle{}, "", ErrNotFound
	}
	return m.trust.bundle, m.trust.etag, nil
}

// contentETag is a stable, weak-less ETag over the JSON encoding of v: the first
// 16 hex chars of its sha256, quoted. It matches the VersionHistogram ETag
// convention so all conditional-GET surfaces read alike. DesiredState/TrustBundle
// carry no map fields, so encoding/json is byte-stable for a given value.
func contentETag(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return `"` + hex.EncodeToString(sum[:])[:16] + `"`, nil
}
