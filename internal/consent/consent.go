package consent

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"tokenomics/internal/wire"
)

// The five consent scopes (mirror wire.ReportScopes / store scope constants). One
// place names them for the agent side so the CLI, the collector, and the local
// consents.json all agree.
const (
	ScopeInventory     = "inventory"
	ScopeEconomics     = "economics"
	ScopeUsage         = "usage"
	ScopeSkillsList    = "skills.list"
	ScopeSkillsContent = "skills.content"
)

// EnrollImplied is the scope a device grants merely by enrolling: it is
// managed-for-config-only and may report nothing beyond enroll-implied inventory
// (CONSENT-003, P18). Inventory itself is gated too (hostname redaction, PRIV-002),
// but the tier is granted at enrollment rather than opt-in.
var EnrollImplied = []string{ScopeInventory}

// OptIn are the scopes that DEFAULT OFF at enrollment and require an explicit,
// dev-initiated grant before any of their data is collected or crosses the wire
// (CONSENT-003, no catch-all, P18).
var OptIn = []string{ScopeEconomics, ScopeUsage, ScopeSkillsList, ScopeSkillsContent}

// AllScopes is the canonical, ordered scope set (inventory first, then the opt-in
// tiers) — used to render a stable consents listing.
var AllScopes = append(append([]string{}, EnrollImplied...), OptIn...)

// KnownScope reports whether s is one of the five recognized consent scopes. An
// unknown scope is refused by the CLI and the server rather than silently stored.
func KnownScope(s string) bool {
	for _, k := range AllScopes {
		if s == k {
			return true
		}
	}
	return false
}

// ErrUnknownScope is returned when a scope outside the five recognized tiers is
// requested.
var ErrUnknownScope = errors.New("consent: unknown scope")

// Filter is THE redaction chokepoint. It returns a copy of fields containing ONLY
// keys that are (1) in the wire.ReportFields allowlist AND (2) gated by a scope
// the caller currently grants. Every other key — a NEVER-tier secret, an
// unrecognized path, or a field whose scope is ungranted — is dropped. Both the
// agent emit path and the server ingest/egress gate call this one function so the
// allowlist is enforced identically on both ends (ADR-S10 both-end enforcement).
func Filter(fields map[string]any, granted map[string]bool) map[string]any {
	out := make(map[string]any, len(fields))
	for k, v := range fields {
		scope, ok := wire.FieldScope(k)
		if !ok {
			continue // not allowlisted (NEVER-tier / unknown) → dropped
		}
		if !granted[scope] {
			continue // scope not consented → stripped
		}
		out[k] = v
	}
	return out
}

// ---- Agent-side local consent state (consents.json) ------------------------

// FileName is the on-device consent file the agent consults FIRST, before any
// collection, so an ungranted scope's data is never gathered nor placed on the
// wire (CONSENT-001).
const FileName = "consents.json"

// Local is the device's own record of which scopes it has granted. It is the
// authoritative agent-side gate: the collector reads it before assembling a report
// and emits only granted-scope fields. Grants maps each recognized scope to its
// granted flag; a missing entry is treated as not-granted (fail-closed).
type Local struct {
	Version   int             `json:"version"`
	Grants    map[string]bool `json:"grants"`
	UpdatedAt time.Time       `json:"updated_at"`
}

// Default is the enrollment default: inventory ON (enroll-implied), every opt-in
// scope OFF (CONSENT-003). A freshly enrolled device with this state is
// managed-for-config-only and reports nothing beyond inventory.
func Default() Local {
	g := map[string]bool{}
	for _, s := range EnrollImplied {
		g[s] = true
	}
	for _, s := range OptIn {
		g[s] = false
	}
	return Local{Version: 1, Grants: g}
}

// Load reads dir/consents.json. A MISSING file is not an error — it yields the
// enrollment Default (inventory-only), so a device that never ran `consent grant`
// still behaves as managed-for-config-only. A present-but-corrupt file IS an
// error so a torn write can never silently widen what is shared.
func Load(dir string) (Local, error) {
	b, err := os.ReadFile(filepath.Join(dir, FileName))
	if errors.Is(err, os.ErrNotExist) {
		return Default(), nil
	}
	if err != nil {
		return Local{}, fmt.Errorf("read %s: %w", FileName, err)
	}
	var l Local
	if err := json.Unmarshal(b, &l); err != nil {
		return Local{}, fmt.Errorf("parse %s: %w", FileName, err)
	}
	if l.Grants == nil {
		l.Grants = map[string]bool{}
	}
	return l, nil
}

// Granted reports whether scope is currently granted (fail-closed on unknown keys).
func (l Local) Granted(scope string) bool { return l.Grants[scope] }

// GrantedSet returns the set of currently-granted scopes for Filter. It emits
// ONLY recognized scopes (KnownScope): a hand-tampered or forward-version
// consents.json that carries a bogus granted key (e.g. "admin.everything") can
// never feed an unrecognized scope into the redaction chokepoint. This is
// defense-in-depth — Filter already resolves each field's scope from the wire
// allowlist, so a bogus granted scope matches no field — but it keeps the
// chokepoint's input provably confined to the five real tiers (fail-closed).
func (l Local) GrantedSet() map[string]bool {
	out := make(map[string]bool, len(l.Grants))
	for s, ok := range l.Grants {
		if ok && KnownScope(s) {
			out[s] = true
		}
	}
	return out
}

// Grant marks scope granted. It refuses an unrecognized scope (ErrUnknownScope).
func (l *Local) Grant(scope string) error {
	if !KnownScope(scope) {
		return fmt.Errorf("%w: %q", ErrUnknownScope, scope)
	}
	if l.Grants == nil {
		l.Grants = map[string]bool{}
	}
	l.Grants[scope] = true
	return nil
}

// Revoke marks scope not-granted. It refuses an unrecognized scope.
func (l *Local) Revoke(scope string) error {
	if !KnownScope(scope) {
		return fmt.Errorf("%w: %q", ErrUnknownScope, scope)
	}
	if l.Grants == nil {
		l.Grants = map[string]bool{}
	}
	l.Grants[scope] = false
	return nil
}

// Save writes the local consent state to dir/consents.json atomically at 0600
// (temp file + rename) so a crash never leaves a torn file that could widen or
// narrow sharing unexpectedly. now stamps UpdatedAt.
func (l Local) Save(dir string, now time.Time) error {
	l.UpdatedAt = now
	b, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(dir, FileName)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Collect applies the local consent state as the agent-side chokepoint: it returns
// only the allowlisted fields whose scope this device grants. It is Filter bound to
// the device's own grants — the last gate before a report leaves the machine
// (CONSENT-001).
func (l Local) Collect(fields map[string]any) map[string]any {
	return Filter(fields, l.GrantedSet())
}

// SortedGranted returns the granted scope names in canonical order for a stable
// CLI listing.
func (l Local) SortedGranted() []string {
	out := []string{}
	for _, s := range AllScopes {
		if l.Granted(s) {
			out = append(out, s)
		}
	}
	return out
}
