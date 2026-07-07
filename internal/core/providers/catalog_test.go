package providers

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tokenomics/internal/core/economics"
)

// VAL-MENU-REG-001: a recommendation added to the USER-EDITABLE catalog source
// (carrying its multipliers + action options) appears in the catalog list (the
// menu, in rank order) AND is consumed by the score engine — with NO logic
// change. This is the data-driven-registry proof: adding a recommendation is a
// pure data edit.
func TestLoadCatalog_UserEntryAppearsInMenuAndScoreEngine(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "catalog.json")
	// A brand-new recommendation the Go code has never seen, with multipliers.
	userJSON := `[
	  {"id":"my-turbo-cache","title":"My Turbo Cache","category":"skill","rank":17,
	   "token_multiplier":2.0,"cost_multiplier":0.5,
	   "action_options":["View details","Install, prep & enable (mock)"],
	   "blurb":"user-added skill","placeholder":"a user-added recommendation"}
	]`
	if err := os.WriteFile(path, []byte(userJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	cat, err := LoadCatalog(path)
	if err != nil {
		t.Fatalf("LoadCatalog: %v", err)
	}

	// (1) Appears in the menu (catalog list) with its multipliers intact.
	rec, ok := cat.Get("my-turbo-cache")
	if !ok {
		t.Fatal("user entry not present in the catalog")
	}
	if rec.TokenMultiplier != 2.0 || rec.CostMultiplier != 0.5 {
		t.Errorf("user multipliers lost: token=%v cost=%v", rec.TokenMultiplier, rec.CostMultiplier)
	}
	if len(rec.ActionOptions) == 0 {
		t.Error("user action options lost")
	}

	// It is ordered by its rank (17) among the defaults: after deepwiki-rs (16),
	// before agent-reach (20). Defaults are untouched (open-closed).
	list := cat.List()
	idxNew, idxDeep, idxAgent := -1, -1, -1
	for i, e := range list {
		switch e.ID {
		case "my-turbo-cache":
			idxNew = i
		case "deepwiki-rs":
			idxDeep = i
		case "agent-reach":
			idxAgent = i
		}
	}
	if !(idxDeep >= 0 && idxDeep < idxNew && idxNew < idxAgent) {
		t.Errorf("new entry not ordered by rank: deepwiki-rs=%d new=%d agent-reach=%d", idxDeep, idxNew, idxAgent)
	}
	// plan-arbitrage leads (Bestow/0shot-distilation moved to the BOTTOM of the
	// Methods section at Rank 4), with codex-utilization the second method entry.
	// Adding a user entry still does not disturb this default ordering (open-closed).
	if list[0].ID != "plan-arbitrage" {
		t.Errorf("default ordering disturbed: first entry = %s, want plan-arbitrage", list[0].ID)
	}
	if list[1].ID != "codex-utilization" {
		t.Errorf("default ordering disturbed: second entry = %s, want codex-utilization", list[1].ID)
	}

	// (2) Consumed by the score engine with NO logic change: build active methods
	// straight from the catalog (exactly as engine.rating does) and confirm the
	// user entry's ×2.0 multiplier compounds into the tokenomics multiplier
	// (VAL-ECON-002 seam). A ×1 baseline could not produce ×2.0.
	var active []economics.Method
	for _, e := range cat.List() {
		if e.ID == "my-turbo-cache" {
			active = append(active, economics.Method{ID: e.ID, Multiplier: e.TokenMultiplier})
		}
	}
	got := economics.MultiplierSet(active, economics.MethodUsage{TotalTokens: 1000}, economics.InteractionTable{})
	if got != 2.0 {
		t.Errorf("score engine did not consume the user multiplier: got ×%.2f, want ×2.00", got)
	}
}

// VAL-MENU-REG-001: a user entry may OVERRIDE a default entry's multipliers
// (upsert-by-ID) — still a pure data edit consumed by the score engine.
func TestLoadCatalog_UserEntryOverridesDefault(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "catalog.json")
	// Override cship's token multiplier from its default 1.05 to 1.99.
	userJSON := `[{"id":"cship","title":"cship statusline","category":"skill","rank":10,
	  "token_multiplier":1.99,"cost_multiplier":0.5,"action_options":["View details"]}]`
	if err := os.WriteFile(path, []byte(userJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	cat, err := LoadCatalog(path)
	if err != nil {
		t.Fatalf("LoadCatalog: %v", err)
	}
	rec, ok := cat.Get("cship")
	if !ok || rec.TokenMultiplier != 1.99 {
		t.Errorf("override not applied: %+v (ok=%v)", rec, ok)
	}
	// No duplicate: exactly one cship, count = defaults (unchanged, override in place).
	count := 0
	for _, e := range cat.List() {
		if e.ID == "cship" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("override produced %d cship entries, want 1", count)
	}
}

// An absent user file is not an error — the embedded defaults are returned; a
// present-but-malformed file degrades to the defaults plus an error so the menu
// is never lost.
func TestLoadCatalog_AbsentAndMalformed(t *testing.T) {
	// Absent → defaults, no error.
	cat, err := LoadCatalog(filepath.Join(t.TempDir(), "does-not-exist.json"))
	if err != nil {
		t.Errorf("absent file should not error, got %v", err)
	}
	if _, ok := cat.Get("plan-arbitrage"); !ok {
		t.Error("defaults missing when user file absent")
	}
	// Empty path → defaults, no error.
	cat2, err := LoadCatalog("")
	if err != nil || cat2.Len() == 0 {
		t.Errorf("empty path should return defaults with no error, len=%d err=%v", cat2.Len(), err)
	}

	// Malformed → defaults + error (graceful degrade, catalog not lost).
	dir := t.TempDir()
	bad := filepath.Join(dir, "catalog.json")
	if err := os.WriteFile(bad, []byte("{not valid json"), 0o600); err != nil {
		t.Fatal(err)
	}
	cat3, err := LoadCatalog(bad)
	if err == nil {
		t.Error("malformed file should return an error")
	}
	if _, ok := cat3.Get("plan-arbitrage"); !ok {
		t.Error("defaults lost on malformed user file")
	}
}

// CatalogPath resolves under the tool's own config dir, honoring XDG_CONFIG_HOME
// (AGENTS.md hard rule #1 — never a harness directory).
func TestCatalogPath_HonorsXDG(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/tmp/xdgtest")
	got := CatalogPath()
	want := filepath.Join("/tmp/xdgtest", "tokenomics", "catalog.json")
	if got != want {
		t.Errorf("CatalogPath = %q, want %q", got, want)
	}
}

// The extended catalog entries (VAL-MENU-001) are present as DATA in the seed
// catalog and ordered after the super tools.
func TestDefaultCatalog_HasExtendedEntries(t *testing.T) {
	cat := DefaultCatalog()
	for _, id := range []string{"model-auto-select", "claude-codex-deferral"} {
		if _, ok := cat.Get(id); !ok {
			t.Errorf("extended entry %q missing from seed catalog", id)
		}
	}
	// Every entry carries a placeholder body so the detail view is never an empty
	// stub (VAL-MENU-DETAIL-001).
	for _, rec := range cat.List() {
		if rec.Placeholder == "" {
			t.Errorf("%s has an empty placeholder", rec.ID)
		}
	}
}

// TestDefaultCatalog_EveryEntryHasScope pins that every SHIPPED recommendation
// carries a non-empty Scope one-liner (the "what the saving applies to" text the
// menu row / recs list render after the savings %). It is honest catalog data, so
// no built-in entry may ship without it.
func TestDefaultCatalog_EveryEntryHasScope(t *testing.T) {
	for _, rec := range DefaultCatalog().List() {
		if strings.TrimSpace(rec.Scope) == "" {
			t.Errorf("%s has an empty scope one-liner", rec.ID)
		}
	}
}
