package ledger

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"tokenomics/internal/core/snapshot"
)

// hermetic points the config dir (XDG) at a temp dir so no test ever touches the
// user's real ~/.config/tokenomics.
func hermetic(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	return filepath.Join(dir, "tokenomics", FileName)
}

func mustTime(t *testing.T, s string) time.Time {
	t.Helper()
	ts, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatalf("parse time %q: %v", s, err)
	}
	return ts
}

// TestLoadMissingIsEmpty pins the first-run tolerance: no file is an empty ledger,
// never an error (same contract as recoverride/usercatalog).
func TestLoadMissingIsEmpty(t *testing.T) {
	hermetic(t)
	s, err := Load()
	if err != nil {
		t.Fatalf("Load on missing file: %v", err)
	}
	if s.SchemaVersion != SchemaVersion || len(s.Entries) != 0 {
		t.Fatalf("want empty store v%s, got %+v", SchemaVersion, s)
	}
}

// TestRoundTrip: record install + verification, save, reload → identical evidence,
// written 0600, inside the config dir.
func TestRoundTrip(t *testing.T) {
	want := hermetic(t)
	now := mustTime(t, "2026-07-13T10:00:00Z")

	s, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := s.RecordInstall(Receipt{RecID: "semble", Method: "install-engine", Version: "1.2.3", OK: true}, now); err != nil {
		t.Fatalf("RecordInstall: %v", err)
	}
	if err := s.RecordVerification("semble", Verification{Result: ResultPass, Source: "sandbox", Fingerprint: "abc123"}, now); err != nil {
		t.Fatalf("RecordVerification: %v", err)
	}
	path, err := Save(s)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if path != want {
		t.Fatalf("saved to %q, want %q (must live under safeio.ConfigPath)", path, want)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if got := fi.Mode().Perm(); got != 0o600 {
		t.Fatalf("mode %v, want 0600", got)
	}

	back, err := Load()
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	e, ok := back.Get("semble")
	if !ok {
		t.Fatal("entry lost on round trip")
	}
	if e.Receipt == nil || !e.Receipt.OK || e.Receipt.Version != "1.2.3" || e.Receipt.InstalledAt != "2026-07-13T10:00:00Z" {
		t.Fatalf("receipt round-trip lost data: %+v", e.Receipt)
	}
	if e.Verification == nil || e.Verification.Result != ResultPass || e.Verification.At != "2026-07-13T10:00:00Z" || e.Verification.Fingerprint != "abc123" {
		t.Fatalf("verification round-trip lost data: %+v", e.Verification)
	}
}

// TestRecordVerificationRejectsBadResult: the cheap gate before any write.
func TestRecordVerificationRejectsBadResult(t *testing.T) {
	hermetic(t)
	var s Store
	if err := s.RecordVerification("x", Verification{Result: "greenish"}, time.Now()); err == nil {
		t.Fatal("want error for invalid result, got nil")
	}
	if err := s.RecordInstall(Receipt{RecID: ""}, time.Now()); err == nil {
		t.Fatal("want error for empty rec id, got nil")
	}
}

// TestClassifyTransitions walks a rec through EVERY state transition the ledger
// promises, in one table: the promotion ladder and every demotion.
func TestClassifyTransitions(t *testing.T) {
	now := mustTime(t, "2026-07-13T12:00:00Z")
	fresh := now.Add(-1 * time.Hour).Format(time.RFC3339)
	old := now.Add(-30 * 24 * time.Hour).Format(time.RFC3339) // past DefaultTTL (14d)
	const fp = "fp-today"

	pass := func(at, fingerprint string) *Verification {
		return &Verification{Result: ResultPass, Source: "sandbox", At: at, Fingerprint: fingerprint}
	}

	cases := []struct {
		name      string
		in        Input
		entry     Entry
		wantState string
		wantStale bool
	}{
		{
			name:      "no evidence at all → idea-only",
			in:        Input{ID: "r", Probed: true, Fingerprint: fp},
			wantState: StateIdeaOnly,
		},
		{
			name:      "unprobed rec: absence is unproven, still idea-only but flagged",
			in:        Input{ID: "0shot-distilation", Probed: false, Fingerprint: fp},
			wantState: StateIdeaOnly,
		},
		{
			name:      "failed install receipt never promotes",
			in:        Input{ID: "r", Probed: true, Fingerprint: fp},
			entry:     Entry{Receipt: &Receipt{RecID: "r", Method: "install-engine", OK: false}},
			wantState: StateIdeaOnly,
		},
		{
			name:      "detection probe present → installed-untested",
			in:        Input{ID: "r", Present: true, Probed: true, Fingerprint: fp},
			wantState: StateInstalledUntested,
		},
		{
			name:      "OK receipt with detection not caught up → installed-untested",
			in:        Input{ID: "r", Probed: true, Fingerprint: fp},
			entry:     Entry{Receipt: &Receipt{RecID: "r", Method: "install-engine", OK: true}},
			wantState: StateInstalledUntested,
		},
		{
			name:      "installed + FAILING verification → installed-untested (never active)",
			in:        Input{ID: "r", Present: true, Probed: true, Fingerprint: fp},
			entry:     Entry{Verification: &Verification{Result: ResultFail, Source: "sandbox", At: fresh, Fingerprint: fp}},
			wantState: StateInstalledUntested,
		},
		{
			name:      "installed + fresh matching PASS → active-tested",
			in:        Input{ID: "r", Present: true, Probed: true, Fingerprint: fp},
			entry:     Entry{Verification: pass(fresh, fp)},
			wantState: StateActiveTested,
		},
		{
			name:      "pass against a DIFFERENT fingerprint → stale, demoted",
			in:        Input{ID: "r", Present: true, Probed: true, Fingerprint: fp},
			entry:     Entry{Verification: pass(fresh, "fp-yesterday")},
			wantState: StateInstalledUntested,
			wantStale: true,
		},
		{
			name:      "pass older than the TTL → stale, demoted",
			in:        Input{ID: "r", Present: true, Probed: true, Fingerprint: fp},
			entry:     Entry{Verification: pass(old, fp)},
			wantState: StateInstalledUntested,
			wantStale: true,
		},
		{
			name:      "unreadable verification timestamp fails closed",
			in:        Input{ID: "r", Present: true, Probed: true, Fingerprint: fp},
			entry:     Entry{Verification: pass("last tuesday", fp)},
			wantState: StateInstalledUntested,
			wantStale: true,
		},
		{
			name:      "UNINSTALLED since it was verified → demoted all the way to idea-only",
			in:        Input{ID: "r", Present: false, Probed: true, Fingerprint: fp},
			entry:     Entry{Verification: pass(fresh, fp)},
			wantState: StateIdeaOnly,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Classify(tc.in, tc.entry, now, DefaultTTL)
			if got.State != tc.wantState {
				t.Fatalf("state = %q, want %q (reason: %s)", got.State, tc.wantState, got.Reason)
			}
			if got.Stale != tc.wantStale {
				t.Fatalf("stale = %v, want %v (reason: %s)", got.Stale, tc.wantStale, got.Reason)
			}
			if got.Reason == "" {
				t.Fatal("every row must carry an honest reason")
			}
		})
	}
}

// TestClassifyUnprobedIsFlagged: a rec with no detection probe (today:
// 0shot-distilation) must not be silently reported as measured-absent.
func TestClassifyUnprobedIsFlagged(t *testing.T) {
	now := mustTime(t, "2026-07-13T12:00:00Z")
	probed := Classify(Input{ID: "a", Probed: true}, Entry{}, now, 0)
	unprobed := Classify(Input{ID: "b", Probed: false}, Entry{}, now, 0)
	if !probed.Probed || unprobed.Probed {
		t.Fatalf("Probed flag not carried: probed=%v unprobed=%v", probed.Probed, unprobed.Probed)
	}
	if probed.Reason == unprobed.Reason {
		t.Fatalf("unprobed rec must state its absence is unproven, got %q", unprobed.Reason)
	}
}

// TestRowsWith_InjectedFingerprint pins the P2a seam: when a sharper staleness key is
// available (install.Plan.PlanHash — a hash of the real step commands + effects), the
// ledger uses IT instead of the catalog fallback, WITHOUT importing the install engine.
//
// The case that matters: a rec was verified, then its install RECIPE changed. The
// catalog definition is untouched, so the catalog fingerprint still matches and the
// fallback would happily keep calling it active-tested — but what we tested is no longer
// what we would install. The injected fingerprint catches exactly that.
func TestRowsWith_InjectedFingerprint(t *testing.T) {
	now := mustTime(t, "2026-07-13T12:00:00Z")
	cat := []snapshot.CatalogEntry{{ID: "semble", Title: "Semble", Present: true, ActionOptions: []string{"install"}}}

	planHash := "planhash-v1"
	fp := func(snapshot.CatalogEntry) string { return planHash }

	var s Store
	if err := s.RecordVerification("semble", Verification{
		Result: ResultPass, Source: "sandbox", At: now.Add(-time.Hour).Format(time.RFC3339), Fingerprint: planHash,
	}, now); err != nil {
		t.Fatalf("RecordVerification: %v", err)
	}

	rows := RowsWith(cat, s, now, DefaultTTL, fp)
	if rows[0].State != StateActiveTested {
		t.Fatalf("verified against the current plan hash: state = %q (%s), want %s", rows[0].State, rows[0].Reason, StateActiveTested)
	}

	// The install RECIPE changes (new command, new effect) — the catalog entry does not.
	planHash = "planhash-v2"
	rows = RowsWith(cat, s, now, DefaultTTL, fp)
	if rows[0].State != StateInstalledUntested || !rows[0].Stale {
		t.Fatalf("install recipe changed since the test: state = %q stale = %v, want installed-untested + stale",
			rows[0].State, rows[0].Stale)
	}

	// FAIL-CLOSED ACROSS FINGERPRINT SCHEMES. A verification recorded under a PlanHash
	// cannot be validated by the catalog fingerprint — the two keys live in different
	// namespaces, so they never match. The ledger must therefore report the rec as
	// UNPROVEN (stale), not as tested. Claiming "active-tested" on a key we cannot
	// actually compare would be the single most dishonest thing this package could do.
	fallback := Rows(cat, s, now, DefaultTTL)
	if fallback[0].State != StateInstalledUntested || !fallback[0].Stale {
		t.Fatalf("a plan-hash verification read through the catalog fingerprint must fail CLOSED: state = %q stale = %v",
			fallback[0].State, fallback[0].Stale)
	}

	// A rec with NO authored spec (17 of 20 today): the resolver returns "", so BOTH the
	// recording and the classification use the catalog fingerprint. Same scheme on both
	// sides → the verification validates normally. This is the invariant that keeps the
	// fail-closed rule above from degenerating into "everything is always stale":
	// WHATEVER resolver records a verification must be the one that classifies it.
	none := func(snapshot.CatalogEntry) string { return "" }
	var specless Store
	if err := specless.RecordVerification("semble", Verification{
		Result: ResultPass, Source: "sandbox", At: now.Add(-time.Hour).Format(time.RFC3339),
		Fingerprint: Fingerprint(cat[0]), // recorded under the catalog scheme
	}, now); err != nil {
		t.Fatalf("RecordVerification: %v", err)
	}
	rows = RowsWith(cat, specless, now, DefaultTTL, none)
	if rows[0].State != StateActiveTested || rows[0].Stale {
		t.Fatalf("same fingerprint scheme on both sides must validate: state = %q stale = %v (%s)",
			rows[0].State, rows[0].Stale, rows[0].Reason)
	}
}

// TestForwardTolerance: a store written by a NEWER tokenomics — unknown schema
// version, unknown entry fields, an entry for a rec this build has never heard of —
// loads without error and SURVIVES a save round-trip byte-for-byte in its unknown
// parts. Nothing is rejected, nothing is destroyed.
func TestForwardTolerance(t *testing.T) {
	path := hermetic(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	future := `{
  "schema_version": "9",
  "entries": {
    "semble": {
      "receipt": {"rec_id":"semble","method":"install-engine","installed_at":"2026-07-13T10:00:00Z","ok":true},
      "verification": {"result":"pass","source":"sandbox","at":"2026-07-13T10:05:00Z"},
      "quantum_state": {"spin": "up"},
      "sandbox_run_id": "run-42"
    },
    "rec-from-the-future": {"receipt": {"rec_id":"rec-from-the-future","method":"warp","installed_at":"2030-01-01T00:00:00Z","ok":true}}
  },
  "telemetry_budget": 7
}`
	if err := os.WriteFile(path, []byte(future), 0o600); err != nil {
		t.Fatalf("seed: %v", err)
	}

	s, err := Load()
	if err != nil {
		t.Fatalf("Load must tolerate a future store, got: %v", err)
	}
	if s.SchemaVersion != "9" {
		t.Fatalf("schema_version = %q, want it KEPT as 9 (never clamped down)", s.SchemaVersion)
	}
	if len(s.Entries) != 2 {
		t.Fatalf("entries = %d, want 2 (unknown rec ids are kept)", len(s.Entries))
	}
	e := s.Entries["semble"]
	if e.Receipt == nil || !e.Receipt.OK || e.Verification == nil || e.Verification.Result != ResultPass {
		t.Fatalf("known fields lost: %+v", e)
	}
	if len(e.Extra) != 2 {
		t.Fatalf("unknown entry fields not preserved: %+v", e.Extra)
	}

	// A save by THIS build must not destroy the future build's unknown fields.
	if _, err := Save(s); err != nil {
		t.Fatalf("Save: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("reparse: %v", err)
	}
	entries, _ := raw["entries"].(map[string]any)
	sem, _ := entries["semble"].(map[string]any)
	if sem["sandbox_run_id"] != "run-42" {
		t.Fatalf("unknown field dropped on save: %v", sem)
	}
	if _, ok := sem["quantum_state"]; !ok {
		t.Fatalf("unknown nested field dropped on save: %v", sem)
	}
	if raw["schema_version"] != "9" {
		t.Fatalf("schema_version rewritten on save: %v", raw["schema_version"])
	}
	if _, ok := entries["rec-from-the-future"]; !ok {
		t.Fatal("unknown rec id dropped on save")
	}
}

// TestRowsAndCounts: the whole-catalog seam classifies in catalog order and the
// counts summarize it. Fingerprint changes with the rec definition, which is what
// makes a verification go stale by construction.
func TestRowsAndCounts(t *testing.T) {
	now := mustTime(t, "2026-07-13T12:00:00Z")
	cat := []snapshot.CatalogEntry{
		{ID: "a", Title: "A", Present: true, Confidence: "high", ActionOptions: []string{"install"}},
		{ID: "b", Title: "B", Present: false, Confidence: "high"},
		// No probe ran for c. The engine marks that TYPED (Unprobeable), from detect's
		// own declaration — NOT inferred from an empty Confidence, which is the
		// catalog's static estimate-confidence and is set on every shipped rec.
		{ID: "c", Title: "C", Present: false, Unprobeable: true, UnprobedReason: "no detection probe exists for this rec — presence is UNKNOWN, not absent"},
	}
	var s Store
	if err := s.RecordVerification("a", Verification{Result: ResultPass, Source: "sandbox", At: now.Add(-time.Hour).Format(time.RFC3339), Fingerprint: Fingerprint(cat[0])}, now); err != nil {
		t.Fatalf("RecordVerification: %v", err)
	}
	rows := Rows(cat, s, now, DefaultTTL)
	if len(rows) != 3 || rows[0].ID != "a" || rows[2].ID != "c" {
		t.Fatalf("catalog order not preserved: %+v", rows)
	}
	if rows[0].State != StateActiveTested {
		t.Fatalf("a: state = %q (%s), want %s", rows[0].State, rows[0].Reason, StateActiveTested)
	}
	if rows[2].Probed {
		t.Fatal("c has no probe; Probed must be false")
	}
	c := Counts(rows)
	if c[StateActiveTested] != 1 || c[StateIdeaOnly] != 2 {
		t.Fatalf("counts = %v, want 1 active-tested + 2 idea-only", c)
	}

	// Change the rec definition → the stored verification no longer describes it.
	cat[0].ActionOptions = []string{"install", "activate"}
	rows = Rows(cat, s, now, DefaultTTL)
	if rows[0].State != StateInstalledUntested || !rows[0].Stale {
		t.Fatalf("rec changed since verification: state = %q stale = %v, want installed-untested + stale", rows[0].State, rows[0].Stale)
	}
}
