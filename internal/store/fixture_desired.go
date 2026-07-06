package store

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"time"

	"tokenomics/internal/wire"
)

// Deterministic seed constants for the desired-state fixture. Keeping them fixed
// makes the signed units, ETags, and transcripts stable across runs.
const (
	seedRootKeyID      = "root-1"
	seedSubKeyID       = "subkey-2026-07"
	seedVersionFloor   = 7  // the anti-replay floor enroll/renew hands agents (§10)
	seedDesiredVersion = 42 // Version stamped into every seeded per-dev unit (≥ floor)
	seedSchemaVersion  = "ds1"
)

// seedDesired provisions the desired-state distribution for the fixture: it mints
// the online sub-key, publishes a root-signed TrustBundle certifying it, marks
// (configID,rev) the fleet org default, and signs + deploys a per-dev
// DesiredState (built from the org-default policy, carrying the signed
// SensitivityPolicy) to every seeded device. It also records each device's
// authoritative Version (the enroll/renew anti-replay floor).
func (f *Fixture) seedDesired(base time.Time, configID, rev string, policyJSON []byte) error {
	m := f.Store

	// ---- Online sub-key (root certifies it via the TrustBundle) ------------
	f.subKeyPriv = ed25519.NewKeyFromSeed(subKeySeed())
	f.SubKeyPub = f.subKeyPriv.Public().(ed25519.PublicKey)

	// ---- Root-signed TrustBundle (ADR-S24/S29): root anchor + the sub-key ---
	tb := wire.TrustBundle{
		RootKeyID: f.RootKeyID,
		Keys: []wire.KeyRef{
			{ID: f.RootKeyID, Pub: f.RootPub, NotAfter: base.AddDate(10, 0, 0), Role: "root"},
			{ID: f.SubKeyID, Pub: f.SubKeyPub, NotAfter: base.AddDate(0, 0, 30), Role: "subkey"},
		},
	}
	if err := tb.Sign(f.rootPriv); err != nil {
		return fmt.Errorf("store: sign trust bundle: %w", err)
	}
	f.Trust = tb
	if err := m.SetTrust(tb); err != nil {
		return err
	}

	// NOTE: we deliberately do NOT mark a store org default here — the four-eyes
	// SRV-008 flow asserts no org default is pre-set. The per-dev DesiredState is
	// deployed from cfg-baseline's rev directly (the deploy pipeline, not the
	// singleton default flag). Record the anti-replay floor for every device.
	m.versionFloorSeed(seedVersionFloor)

	// ---- Build the canonical DesiredState template (RES-7) -----------------
	tmpl, err := buildDesiredTemplate(configID, rev, policyJSON, seedSensitivity(), f.DesiredVersion, base)
	if err != nil {
		return err
	}

	// ---- Sign + deploy one unit per device (a per-dev online op) -----------
	for devID := range m.devs {
		if err := f.deployDesired(devID, tmpl); err != nil {
			return err
		}
	}
	return nil
}

// deployDesired signs a copy of tmpl with the fixture's online sub-key and caches
// it as devID's DesiredState, recording the device's authoritative Version. This
// is the per-dev online sign the deploy path performs (VAL-DESIRED-006).
func (f *Fixture) deployDesired(devID string, tmpl wire.DesiredState) error {
	d := tmpl
	d.SignedBy = f.SubKeyID
	if err := d.Sign(f.subKeyPriv); err != nil {
		return fmt.Errorf("store: sign desired for %s: %w", devID, err)
	}
	if err := f.Store.SetDesired(devID, d); err != nil {
		return err
	}
	return f.Store.SetDesiredVersion(context.Background(), devID, d.Version)
}

// SubKeySigner returns the fixture's online sub-key material so the deploy
// benchmark and rotation tests can drive the real signing path (VAL-DESIRED-006).
func (f *Fixture) SubKeySigner() (keyID string, priv ed25519.PrivateKey) {
	return f.SubKeyID, f.subKeyPriv
}

// DesiredTemplate returns the unsigned canonical DesiredState the fixture deploys
// (the seeded unit with SignedBy/Sig stripped). Tests use it to re-sign with a
// rotated key or a tampered field.
func (f *Fixture) DesiredTemplate() (wire.DesiredState, error) {
	d, _, err := f.Store.Desired(context.Background(), "dev-alice")
	if err != nil {
		return wire.DesiredState{}, err
	}
	d.SignedBy = ""
	d.Sig = nil
	return d, nil
}

// buildDesiredTemplate assembles the unsigned canonical DesiredState (RES-7) from
// an org-default config rev's policy JSON plus the signed SensitivityPolicy and a
// deploy Version. The policy JSON is the wire.Policy mirror shape (same json tags
// the headless policy carries), so it decodes directly.
func buildDesiredTemplate(configID, rev string, policyJSON []byte, sens wire.SensitivityPolicy, version uint64, base time.Time) (wire.DesiredState, error) {
	var pol wire.Policy
	if len(policyJSON) > 0 {
		if err := json.Unmarshal(policyJSON, &pol); err != nil {
			return wire.DesiredState{}, fmt.Errorf("store: decode policy json: %w", err)
		}
	}
	return wire.DesiredState{
		SchemaVersion: seedSchemaVersion,
		ConfigID:      configID,
		Rev:           rev,
		Version:       version,
		Policy:        pol,
		Sensitivity:   sens,
		Window: wire.DeployWindow{
			Days:  []int{1, 2, 3, 4, 5},
			Start: "22:00",
			End:   "06:00",
			TZ:    "device-local",
		},
		// Trust is nil on the routine path — sub-key rotation rides the embedded
		// Trust field or the GET /v1/trust fallback, not every unit.
	}, nil
}

// seedSensitivity is the RES-4 SensitivityPolicy carried INSIDE the signed
// DesiredState (VAL-DESIRED-005). Its field names match policy.SensitivityPolicy.
func seedSensitivity() wire.SensitivityPolicy {
	return wire.SensitivityPolicy{
		DefaultSensitive:         true,
		NonSensitiveRepos:        []string{"github.com/acme/*", "github.com/acme-labs/*"},
		RequiredAuthForSensitive: []string{"api", "enterprise"},
	}
}

// versionFloorSeed records the anti-replay floor for every seeded device so the
// enroll/renew handout and the served units agree. It is a fixture convenience,
// not part of the Store interface.
func (m *Memory) versionFloorSeed(floor uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for devID := range m.devs {
		if m.desiredVer[devID] < floor {
			m.desiredVer[devID] = floor
		}
	}
}

func subKeySeed() []byte {
	s := make([]byte, ed25519.SeedSize)
	for i := range s {
		s[i] = byte(0x3c ^ (i * 7))
	}
	return s
}
