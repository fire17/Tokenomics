package wire

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"time"
)

// ErrUnsigned is returned when Verify is called on a unit whose Sig is empty.
var ErrUnsigned = errors.New("wire: unit is unsigned")

// ErrBadSignature is returned when a signature does not verify against the given
// public key.
var ErrBadSignature = errors.New("wire: signature verification failed")

// DesiredState is the full canonical signed shape an agent acts on (RES-7). It is
// the ONLY thing an agent applies, and it is verified BEFORE cache: the agent
// processes any embedded root-signed Trust first, then verifies the sub-key
// signature chain and that Version ≥ the anti-replay floor.
//
// This is the SUPERSET; headless's read-subset sketch
// {SchemaVersion,ConfigID,Rev,Version,Policy,SignedBy,Sig} is a view over it —
// the absent Sensitivity/Waves/etc. are not a shape difference (RES-7).
//
// Policy and Sensitivity are wire-local MIRRORS of policy.Policy /
// policy.SensitivityPolicy (VAL-WIRE-001: wire imports neither policy nor msg).
// Sig is ed25519 over the canonical JSON of every field except Sig (RES-7).
type DesiredState struct {
	SchemaVersion string `json:"schema_version"`
	ConfigID      string `json:"config_id"`
	Rev           string `json:"rev"`
	Version       uint64 `json:"version"` // monotonic → replay/rollback block; agent rejects < version_floor (§10)

	Policy      Policy            `json:"policy"`      // mirror of policy.Policy
	Sensitivity SensitivityPolicy `json:"sensitivity"` // mirror of policy.SensitivityPolicy; carried INSIDE the signed unit (ADR-S14)

	Release *ReleasePtr  `json:"release,omitempty"`
	Waves   []Wave       `json:"waves,omitempty"`
	Window  DeployWindow `json:"window"`
	Freeze  *FreezeRef   `json:"freeze,omitempty"`

	Trust    *TrustBundle `json:"trust,omitempty"` // OPTIONAL ROOT-signed key-set update (ADR-S24); nil=no change; verify+merge BEFORE Sig
	SignedBy string       `json:"signed_by"`       // ONLINE SUB-KEY key-id that signed this unit (ADR-S29)
	Sig      []byte       `json:"sig,omitempty"`   // ed25519 over canonical-JSON(all fields except Sig)
}

// Policy mirrors policy.Policy (owner: headless) — the parsed tokenomic_choices
// document DesiredState carries and signs. wire never imports policy (VAL-WIRE-001).
type Policy struct {
	Version      int          `json:"version"`
	Organization string       `json:"organization,omitempty"`
	Tools        []ToolPolicy `json:"tools"`
}

// ToolPolicy mirrors policy.ToolPolicy: one tool's desired state. Desired is a
// pointer so an omitted value means "wanted".
type ToolPolicy struct {
	ID      string `json:"id"`
	Desired *bool  `json:"desired"`
	Note    string `json:"note,omitempty"`
}

// SensitivityPolicy mirrors policy.SensitivityPolicy (owner: headless, RES-4):
// the personal-account sensitive-work gate. Fail-closed — work is sensitive
// unless proven otherwise. Carried inside the signed DesiredState; SF enforces
// (adjacent).
type SensitivityPolicy struct {
	DefaultSensitive         bool     `json:"default_sensitive"`           // fail-closed = true
	NonSensitiveRepos        []string `json:"non_sensitive_repos"`         // git-remote globs
	RequiredAuthForSensitive []string `json:"required_auth_for_sensitive"` // e.g. ["api","enterprise"]
}

// TrustBundle is a ROOT-signed key-set update delivered in-band (ADR-S24/ADR-S29).
// It rotates the online sub-keys that sign routine DesiredState. Sig is a ROOT
// ed25519 signature over canonical-JSON(Keys, RootKeyID).
type TrustBundle struct {
	Keys      []KeyRef `json:"keys"`
	RootKeyID string   `json:"root_key_id"`   // which pinned root signed this bundle
	Sig       []byte   `json:"sig,omitempty"` // ROOT ed25519 over canonical-JSON(Keys, RootKeyID)
}

// KeyRef is one verify key in a TrustBundle.
type KeyRef struct {
	ID       string    `json:"id"`
	Pub      []byte    `json:"pub"`
	NotAfter time.Time `json:"not_after"`
	Role     string    `json:"role"` // "root" | "subkey"
}

// ReleasePtr points at a signed release binary. Sig is a ROOT ed25519 signature
// (release binaries stay air-gapped-root signed — the online sub-key cannot forge
// them, ADR-S29).
type ReleasePtr struct {
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
	Sig     []byte `json:"sig,omitempty"` // ROOT ed25519
	Ring    string `json:"ring"`
}

// Wave is one staged rollout wave.
type Wave struct {
	Pct           int    `json:"pct"`
	BakeHours     int    `json:"bake_hours"`
	HaltOnFailPct int    `json:"halt_on_fail_pct"`
	Ring          string `json:"ring"`
}

// DeployWindow describes device-local quiet hours (NOT the deploy schedule).
type DeployWindow struct {
	Days  []int  `json:"days"`
	Start string `json:"start"`
	End   string `json:"end"`
	TZ    string `json:"tz"` // "device-local"
}

// FreezeRef is an org-signed freeze reference, honored from cache offline up to a
// bounded window, then fail-safe resume.
type FreezeRef struct {
	ID           string    `json:"id"`
	TTLExpiresAt time.Time `json:"ttl_expires_at"`
	Sig          []byte    `json:"sig,omitempty"`
}

// SigningBytes returns the canonical JSON over which DesiredState.Sig is computed:
// every field except Sig. Sig carries json:"sig,omitempty", so clearing it in a
// copy omits it from the canonical form entirely (RES-7).
func (d DesiredState) SigningBytes() ([]byte, error) {
	c := d
	c.Sig = nil
	return canonicalJSON(c)
}

// Sign sets d.Sig to an ed25519 signature over d.SigningBytes().
func (d *DesiredState) Sign(priv ed25519.PrivateKey) error {
	b, err := d.SigningBytes()
	if err != nil {
		return fmt.Errorf("wire: sign desired state: %w", err)
	}
	d.Sig = ed25519.Sign(priv, b)
	return nil
}

// Verify checks d.Sig against pub over d.SigningBytes(). It returns ErrUnsigned
// when Sig is empty and ErrBadSignature when the signature does not verify —
// which happens if any non-Sig field was mutated after signing.
func (d DesiredState) Verify(pub ed25519.PublicKey) error {
	if len(d.Sig) == 0 {
		return ErrUnsigned
	}
	// ed25519.Verify PANICS on a non-32-byte key; a malformed/truncated key is a
	// failed verification, not a crash (VAL-WIRE-004 never-panic; RES-7 clean
	// rejection). Guard it into ErrBadSignature.
	if len(pub) != ed25519.PublicKeySize {
		return ErrBadSignature
	}
	b, err := d.SigningBytes()
	if err != nil {
		return fmt.Errorf("wire: verify desired state: %w", err)
	}
	if !ed25519.Verify(pub, b, d.Sig) {
		return ErrBadSignature
	}
	return nil
}

// SigningBytes returns the canonical JSON over which TrustBundle.Sig is computed:
// (Keys, RootKeyID) — i.e. every field except Sig (ADR-S24).
func (t TrustBundle) SigningBytes() ([]byte, error) {
	c := t
	c.Sig = nil
	return canonicalJSON(c)
}

// Sign sets t.Sig to a ROOT ed25519 signature over t.SigningBytes().
func (t *TrustBundle) Sign(root ed25519.PrivateKey) error {
	b, err := t.SigningBytes()
	if err != nil {
		return fmt.Errorf("wire: sign trust bundle: %w", err)
	}
	t.Sig = ed25519.Sign(root, b)
	return nil
}

// Verify checks t.Sig against the ROOT public key over t.SigningBytes().
func (t TrustBundle) Verify(root ed25519.PublicKey) error {
	if len(t.Sig) == 0 {
		return ErrUnsigned
	}
	// A non-32-byte root key would panic ed25519.Verify; reject cleanly instead
	// (VAL-WIRE-004 never-panic on malformed input).
	if len(root) != ed25519.PublicKeySize {
		return ErrBadSignature
	}
	b, err := t.SigningBytes()
	if err != nil {
		return fmt.Errorf("wire: verify trust bundle: %w", err)
	}
	if !ed25519.Verify(root, b, t.Sig) {
		return ErrBadSignature
	}
	return nil
}
