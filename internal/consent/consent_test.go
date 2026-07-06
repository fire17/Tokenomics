package consent

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Default: inventory ON (enroll-implied), every opt-in scope OFF (CONSENT-003).
func TestDefault_OptInOff(t *testing.T) {
	d := Default()
	if !d.Granted(ScopeInventory) {
		t.Fatal("inventory must be granted by default (enroll-implied)")
	}
	for _, s := range OptIn {
		if d.Granted(s) {
			t.Fatalf("opt-in scope %q must default OFF", s)
		}
	}
}

// Filter is the chokepoint: it drops NEVER-tier keys and ungranted scopes, keeps
// allowlisted granted fields.
func TestFilter_Chokepoint(t *testing.T) {
	granted := map[string]bool{ScopeInventory: true} // only inventory
	in := map[string]any{
		"inventory.system.os":    "darwin",   // allowlisted + granted → kept
		"economics.rating.score": 90.0,       // allowlisted but ungranted → dropped
		"usage.records.total":    123,        // allowlisted but ungranted → dropped
		"secret.api_key":         "sk-nope",  // NEVER-tier / not allowlisted → dropped
		"harnesses.path":         "/Users/x", // not allowlisted → dropped
	}
	out := Filter(in, granted)
	if _, ok := out["inventory.system.os"]; !ok {
		t.Fatal("granted allowlisted field was dropped")
	}
	for _, k := range []string{"economics.rating.score", "usage.records.total", "secret.api_key", "harnesses.path"} {
		if _, ok := out[k]; ok {
			t.Fatalf("field %q must not survive the chokepoint", k)
		}
	}
}

// Load of a missing file yields the enrollment Default (managed-for-config-only).
func TestLoad_MissingIsDefault(t *testing.T) {
	l, err := Load(t.TempDir())
	if err != nil {
		t.Fatalf("Load missing: %v", err)
	}
	if !l.Granted(ScopeInventory) || l.Granted(ScopeUsage) {
		t.Fatal("missing consents.json must load as inventory-only default")
	}
}

// Grant/Save/Load round-trips and Collect reflects the new grant.
func TestGrantSaveLoad_RoundTrip(t *testing.T) {
	dir := t.TempDir()
	l := Default()
	if err := l.Grant(ScopeUsage); err != nil {
		t.Fatal(err)
	}
	if err := l.Save(dir, time.Unix(0, 0)); err != nil {
		t.Fatal(err)
	}
	l2, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !l2.Granted(ScopeUsage) {
		t.Fatal("granted usage did not persist")
	}
	out := l2.Collect(map[string]any{"usage.records.total": 1, "economics.rating.score": 2})
	if _, ok := out["usage.records.total"]; !ok {
		t.Fatal("collect must keep the now-granted usage field")
	}
	if _, ok := out["economics.rating.score"]; ok {
		t.Fatal("collect must still drop the ungranted economics field")
	}
}

// An unknown scope is refused by Grant/Revoke.
func TestGrant_UnknownScopeRefused(t *testing.T) {
	l := Default()
	if err := l.Grant("bogus"); err == nil {
		t.Fatal("granting an unknown scope must error")
	}
}

// A present-but-corrupt consents.json is an ERROR, never a silent Default. This
// is the fail-closed invariant: a torn/garbled write must not fall through to a
// permissive state — the collector should refuse rather than guess at what is
// shared (CONSENT-001 secure-by-default).
func TestLoad_CorruptIsError(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte("{ this is not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil {
		t.Fatal("a corrupt consents.json must be a hard error, not a silent default")
	}
}

// A hand-tampered consents.json that smuggles a granted UNKNOWN scope cannot feed
// that scope into the redaction chokepoint: GrantedSet emits only recognized
// tiers, and Filter drops every non-allowlisted field regardless. Defense-in-depth
// for the both-end enforcement — a forged grant is inert.
func TestGrantedSet_TamperedGrantIsInert(t *testing.T) {
	dir := t.TempDir()
	// Write a file directly (bypassing Grant's KnownScope guard) with a bogus grant
	// alongside a real one, as a tamper/forward-version file would.
	tampered := `{"version":1,"grants":{"inventory":true,"admin.everything":true,"secret.exfil":true}}`
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(tampered), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := Load(dir)
	if err != nil {
		t.Fatalf("load tampered-but-valid-json file: %v", err)
	}
	gs := l.GrantedSet()
	if !gs[ScopeInventory] {
		t.Fatal("the real inventory grant must survive")
	}
	for _, bogus := range []string{"admin.everything", "secret.exfil"} {
		if gs[bogus] {
			t.Fatalf("GrantedSet leaked a bogus scope %q into the chokepoint feed", bogus)
		}
	}
	// End to end: a planted field keyed under the bogus scope never crosses Filter.
	out := l.Collect(map[string]any{
		"inventory.system.os": "darwin",  // allowlisted + granted → kept
		"secret.exfil":        "sk-nope", // not allowlisted → dropped
		"admin.everything":    "root",    // not allowlisted → dropped
	})
	if _, ok := out["inventory.system.os"]; !ok {
		t.Fatal("granted allowlisted field was dropped")
	}
	if len(out) != 1 {
		t.Fatalf("chokepoint let a tampered field through: %v", out)
	}
}
