package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"tokenomics/internal/core/registry"
)

// emptyProvider yields no usage records so catalog-focused engine tests stay
// fast (no live log scan) while still exercising the full Assemble pipeline.
type emptyProvider struct{}

func (emptyProvider) ID() string                     { return "empty" }
func (emptyProvider) DisplayName() string            { return "Empty" }
func (emptyProvider) Available(context.Context) bool { return true }
func (emptyProvider) Usage(context.Context, registry.Query) (registry.UsageResult, error) {
	return registry.UsageResult{}, nil
}

// VAL-MENU-REG-001 (engine wiring): a recommendation added to the user-editable
// catalog file appears AUTOMATICALLY in the assembled snapshot's catalog (what
// the menu renders), carrying its multipliers and presentation fields — with no
// logic change. Defaults remain and stay in rank order.
func TestAssemble_UserCatalogEntryAppearsInSnapshot(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "catalog.json")
	userJSON := `[{"id":"my-extra-tool","title":"My Extra Tool","category":"skill","rank":18,
	  "token_multiplier":1.5,"cost_multiplier":0.7,"action_options":["View details"],
	  "blurb":"extra blurb","placeholder":"extra placeholder body"}]`
	if err := os.WriteFile(path, []byte(userJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	srcs := injectedSources()
	snap, err := Assemble(context.Background(), Options{
		ToolVersion:   "test",
		Now:           time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC),
		DetectSources: &srcs,
		Provider:      emptyProvider{},
		CatalogPath:   path,
	})
	if err != nil {
		t.Fatalf("Assemble: %v", err)
	}

	var found bool
	for _, c := range snap.Catalog {
		if c.ID == "my-extra-tool" {
			found = true
			if c.TokenMultiplier != 1.5 || c.CostMultiplier != 0.7 {
				t.Errorf("multipliers not projected: %+v", c)
			}
			if c.Blurb != "extra blurb" || c.Placeholder != "extra placeholder body" {
				t.Errorf("presentation fields not projected: blurb=%q placeholder=%q", c.Blurb, c.Placeholder)
			}
		}
	}
	if !found {
		t.Error("user catalog entry did not appear in snapshot.Catalog (the menu)")
	}

	// Defaults preserved and still ordered biggest-savings-first, with the pinned
	// mock spotlight (0shot-distilation, Rank 0) at the very top.
	if len(snap.Catalog) == 0 || snap.Catalog[0].ID != "0shot-distilation" {
		t.Errorf("default ordering disturbed by the user file")
	}
	// Placeholder bodies flow to the snapshot for the detail view.
	for _, c := range snap.Catalog {
		if c.Placeholder == "" {
			t.Errorf("catalog entry %s has empty placeholder in the snapshot", c.ID)
		}
	}
}

// A malformed user catalog file degrades to the embedded defaults rather than
// failing snapshot assembly (the menu is never lost).
func TestAssemble_MalformedUserCatalogDegrades(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "catalog.json")
	if err := os.WriteFile(path, []byte("{bad json"), 0o600); err != nil {
		t.Fatal(err)
	}
	srcs := injectedSources()
	snap, err := Assemble(context.Background(), Options{
		ToolVersion:   "test",
		Now:           time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC),
		DetectSources: &srcs,
		Provider:      emptyProvider{},
		CatalogPath:   path,
	})
	if err != nil {
		t.Fatalf("Assemble should degrade, not fail: %v", err)
	}
	if len(snap.Catalog) == 0 || snap.Catalog[0].ID != "0shot-distilation" {
		t.Error("malformed user catalog should degrade to embedded defaults")
	}
}
