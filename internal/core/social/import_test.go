package social

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"tokenomics/internal/core/registry"
	"tokenomics/internal/core/usercatalog"
)

// mkRec builds a valid authored rec with an explicit effective multiplier.
func mkRec(id string, mult float64) registry.Recommendation {
	return registry.Recommendation{
		ID:                  id,
		Title:               "Rec " + id,
		Description:         "a real description",
		EffectiveMultiplier: mult,
		Category:            "authored",
	}
}

// captureStore returns a save func that records the store handed to it (the one
// usercatalog.Save would persist) and the number of times it was called.
func captureStore() (func(usercatalog.Store) (string, error), *usercatalog.Store, *int) {
	var last usercatalog.Store
	var n int
	return func(s usercatalog.Store) (string, error) {
		last = s
		n++
		return "/tmp/authored-recs.json", nil
	}, &last, &n
}

// VAL-IMPORT-001: BuildPlan classifies each rec into exactly one of the five
// ItemClasses, and New (absent from both live catalog and authored store) is
// importable.
func TestBuildPlan_FiveWayClassify(t *testing.T) {
	mine := mkRec("mine-changed", 2.0) // in my authored store, will differ → CollisionMine
	same := mkRec("mine-same", 2.0)    // in my store, byte-identical → Identical
	same.NormalizeAuthored()
	same.Confidence = "low"
	store := usercatalog.Store{Recommendations: []registry.Recommendation{mine, same}}

	// incoming set: a brand-new rec, a shipped-collision, an identical, a
	// changed own-collision, and an invalid one.
	newRec := mkRec("brand-new", 3.0)
	shipped := mkRec("shipped-x", 2.0)
	changed := mkRec("mine-changed", 2.5) // same id as mine, different multiplier
	identical := mkRec("mine-same", 2.0)
	invalid := mkRec("bad-one", 2.0)
	invalid.Description = "" // fails Validate

	set := ShareSet{Recs: []registry.Recommendation{newRec, shipped, identical, changed, invalid}}
	reserved := func(id string) bool { return id == "shipped-x" }
	plan := BuildPlan(set, reserved, store, DefaultConfig())

	want := []ItemClass{ClassNew, ClassCollisionShipped, ClassIdentical, ClassCollisionMine, ClassInvalid}
	if len(plan.Items) != len(want) {
		t.Fatalf("want %d items, got %d", len(want), len(plan.Items))
	}
	for i, it := range plan.Items {
		if it.Class != want[i] {
			t.Errorf("item %d (%s): class=%s want=%s", i, it.Rec.ID, it.Class, want[i])
		}
	}
	if !plan.Items[0].Importable() {
		t.Error("New must be importable")
	}
	if plan.Items[0].Resolution.Action != "add" {
		t.Errorf("New default action = %q, want add", plan.Items[0].Resolution.Action)
	}
	if plan.Items[4].Importable() {
		t.Error("Invalid must not be importable")
	}
}

// VAL-IMPORT-002: CollisionMine surfaces a field-level diff and defaults to skip.
func TestCollisionMine_DiffAndDefaultSkip(t *testing.T) {
	mine := mkRec("dup", 2.0)
	mine.Title = "Original"
	mine.URL = "https://a.example"
	store := usercatalog.Store{Recommendations: []registry.Recommendation{mine}}

	theirs := mkRec("dup", 3.0)
	theirs.Title = "Theirs"
	theirs.URL = "https://b.example"
	plan := BuildPlan(ShareSet{Recs: []registry.Recommendation{theirs}}, nil, store, DefaultConfig())

	it := plan.Items[0]
	if it.Class != ClassCollisionMine {
		t.Fatalf("class = %s, want collision_mine", it.Class)
	}
	if it.Resolution.Action != "skip" {
		t.Errorf("default action = %q, want skip (no silent data loss)", it.Resolution.Action)
	}
	if len(it.Diff) == 0 {
		t.Fatal("CollisionMine must surface a non-empty field diff")
	}
	fields := map[string]bool{}
	for _, d := range it.Diff {
		fields[d.Field] = true
	}
	for _, want := range []string{"title", "multiplier", "url"} {
		if !fields[want] {
			t.Errorf("diff missing changed field %q (got %+v)", want, it.Diff)
		}
	}
}

// VAL-IMPORT-003: CollisionShipped allows only skip|rename; overwrite is
// rejected; a nil Reserved guard is safe and own-store collision still applies.
func TestCollisionShipped_And_NilReserved(t *testing.T) {
	usercatalog.Reserved = nil // hermetic: no shipped guard for Add unless we inject
	store := usercatalog.Store{Recommendations: []registry.Recommendation{mkRec("mine", 2.0)}}

	// nil Reserved: no panic, own-store collision still classifies.
	plan := BuildPlan(ShareSet{Recs: []registry.Recommendation{mkRec("mine", 9.0), mkRec("fresh", 2.0)}}, nil, store, DefaultConfig())
	if plan.Items[0].Class != ClassCollisionMine {
		t.Fatalf("own-store collision must classify even with nil Reserved, got %s", plan.Items[0].Class)
	}
	if plan.Items[1].Class != ClassNew {
		t.Fatalf("fresh rec must be New with nil Reserved, got %s", plan.Items[1].Class)
	}

	// Reserved(id)==true → CollisionShipped, only skip|rename.
	reserved := func(id string) bool { return id == "ship" }
	plan = BuildPlan(ShareSet{Recs: []registry.Recommendation{mkRec("ship", 2.0)}}, reserved, usercatalog.Store{}, DefaultConfig())
	if plan.Items[0].Class != ClassCollisionShipped {
		t.Fatalf("class = %s, want collision_shipped", plan.Items[0].Class)
	}

	// overwrite on a shipped collision is unavailable → the item is skipped, never
	// applied (the Add guard would reject an overwrite of a shipped rec anyway).
	plan.Items[0].Resolution = Resolution{Action: "overwrite"}
	save, last, n := captureStore()
	res, err := Apply(plan, usercatalog.Store{}, Selection{All: true}, Provenance{}, save)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Imported) != 0 {
		t.Errorf("shipped overwrite must NOT import, got %v", res.Imported)
	}
	if len(res.Skipped) != 1 || res.Skipped[0] != "ship" {
		t.Errorf("shipped overwrite must be skipped, got %+v", res)
	}
	if *n != 1 || len(last.Recommendations) != 0 {
		t.Errorf("no rec added; saved catalog=%+v saves=%d", last.Recommendations, *n)
	}

	// rename to a fresh id succeeds.
	plan.Items[0].Resolution = Resolution{Action: "rename", NewID: "ship-copy"}
	save2, last2, _ := captureStore()
	res, err = Apply(plan, usercatalog.Store{}, Selection{All: true}, Provenance{}, save2)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Imported) != 1 || last2.Recommendations[0].ID != "ship-copy" {
		t.Errorf("rename of shipped collision must import under the new id, got %+v / %+v", res, last2.Recommendations)
	}
}

// VAL-IMPORT-004: Identical (id + sha256 match) is a converging no-op — importing
// a bundle twice leaves the catalog byte-identical after the second Apply.
func TestIdentical_Idempotent(t *testing.T) {
	usercatalog.Reserved = nil
	set := ShareSet{Recs: []registry.Recommendation{mkRec("alpha", 2.0), mkRec("beta", 3.0)}}

	// First import into an empty store.
	plan1 := BuildPlan(set, nil, usercatalog.Store{}, DefaultConfig())
	save1, store1, _ := captureStore()
	if _, err := Apply(plan1, usercatalog.Store{}, Selection{All: true}, Provenance{}, save1); err != nil {
		t.Fatal(err)
	}
	firstBytes, _ := json.Marshal(*store1)

	// Second import of the SAME bundle: every item must classify Identical and the
	// resulting catalog must be byte-identical (no mutation).
	plan2 := BuildPlan(set, nil, *store1, DefaultConfig())
	for _, it := range plan2.Items {
		if it.Class != ClassIdentical {
			t.Fatalf("re-import must classify Identical, got %s for %s", it.Class, it.Rec.ID)
		}
	}
	save2, store2, _ := captureStore()
	if _, err := Apply(plan2, *store1, Selection{All: true}, Provenance{}, save2); err != nil {
		t.Fatal(err)
	}
	secondBytes, _ := json.Marshal(*store2)
	if string(firstBytes) != string(secondBytes) {
		t.Errorf("catalog must be byte-identical after idempotent re-import:\n1: %s\n2: %s", firstBytes, secondBytes)
	}
}

// VAL-IMPORT-005: an Invalid rec is skipped per-item with an explicit error while
// the remaining valid items still import (partial validity).
func TestInvalid_PartialValidity(t *testing.T) {
	usercatalog.Reserved = nil
	good := mkRec("good", 2.0)
	bad := mkRec("bad", 2.0)
	bad.Description = "" // fails Validate at ingest
	plan := BuildPlan(ShareSet{Recs: []registry.Recommendation{good, bad}}, nil, usercatalog.Store{}, DefaultConfig())

	if plan.Items[1].Class != ClassInvalid {
		t.Fatalf("bad rec must be Invalid, got %s", plan.Items[1].Class)
	}
	if plan.Items[1].Err == nil {
		t.Error("Invalid item must carry a non-nil per-item error")
	}
	save, last, _ := captureStore()
	res, err := Apply(plan, usercatalog.Store{}, Selection{All: true}, Provenance{}, save)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Imported) != 1 || res.Imported[0].RecID != "good" {
		t.Errorf("valid rec must still import, got %+v", res.Imported)
	}
	if len(res.Invalid) != 1 || res.Invalid[0] != "bad" {
		t.Errorf("invalid rec must be recorded, got %+v", res.Invalid)
	}
	if len(last.Recommendations) != 1 {
		t.Errorf("catalog must hold only the valid rec, got %+v", last.Recommendations)
	}
}

// VAL-IMPORT-008: --rename resolves an ID collision via Slugify, re-validated,
// loop-safe (Slugify is idempotent so the renamed id never re-collides on itself).
func TestRename_SlugifyLoopSafe(t *testing.T) {
	usercatalog.Reserved = nil
	mine := mkRec("dup", 2.0)
	store := usercatalog.Store{Recommendations: []registry.Recommendation{mine}}
	plan := BuildPlan(ShareSet{Recs: []registry.Recommendation{mkRec("dup", 3.0)}}, nil, store, DefaultConfig())
	if plan.Items[0].Class != ClassCollisionMine {
		t.Fatalf("want collision_mine, got %s", plan.Items[0].Class)
	}
	// A messy rename target must be slugified.
	plan.Items[0].Resolution = Resolution{Action: "rename", NewID: "Dup Copy!!"}
	save, last, _ := captureStore()
	res, err := Apply(plan, store, Selection{All: true}, Provenance{}, save)
	if err != nil {
		t.Fatal(err)
	}
	wantID := registry.Slugify("Dup Copy!!")
	if wantID == "dup" || wantID == "" {
		t.Fatalf("bad test fixture: slug %q collides or empty", wantID)
	}
	// Slugify is idempotent — the guarantee that makes rename loop-safe.
	if registry.Slugify(wantID) != wantID {
		t.Fatalf("Slugify not idempotent for %q → %q", wantID, registry.Slugify(wantID))
	}
	if len(res.Imported) != 1 || res.Imported[0].RecID != wantID {
		t.Errorf("rename must import under the slugified id %q, got %+v", wantID, res.Imported)
	}
	// The renamed rec is present under the new id, re-validated (Validate passed in Add).
	var got *registry.Recommendation
	for i := range last.Recommendations {
		if last.Recommendations[i].ID == wantID {
			got = &last.Recommendations[i]
		}
	}
	if got == nil {
		t.Fatalf("renamed rec %q missing from catalog %+v", wantID, last.Recommendations)
	}
}

// VAL-IMPORT-009: Apply performs exactly one Save; an injected Save error imports
// nothing and leaves the caller's store unchanged (retryable).
func TestApply_OneSave_ErrorImportsNothing(t *testing.T) {
	usercatalog.Reserved = nil
	orig := usercatalog.Store{Recommendations: []registry.Recommendation{mkRec("existing", 2.0)}}
	plan := BuildPlan(ShareSet{Recs: []registry.Recommendation{mkRec("incoming", 3.0)}}, nil, orig, DefaultConfig())

	// Happy path: exactly one Save.
	saves := 0
	if _, err := Apply(plan, orig, Selection{All: true}, Provenance{}, func(usercatalog.Store) (string, error) {
		saves++
		return "/tmp/x", nil
	}); err != nil {
		t.Fatal(err)
	}
	if saves != 1 {
		t.Fatalf("want exactly 1 Save, got %d", saves)
	}

	// Injected error: Apply returns an error and the caller's store is untouched.
	_, err := Apply(plan, orig, Selection{All: true}, Provenance{}, func(usercatalog.Store) (string, error) {
		return "", fmt.Errorf("disk full")
	})
	if err == nil {
		t.Fatal("Save failure must surface as an error")
	}
	if len(orig.Recommendations) != 1 || orig.Recommendations[0].ID != "existing" {
		t.Errorf("caller store must be unchanged after a failed Save, got %+v", orig.Recommendations)
	}
}

// VAL-IMPORT-011: imported recs stay Source="authored" (via usercatalog.Add) so
// the LoadCatalog merge treats them identically; provenance rides the imports.json
// side-table (the ProvenanceRow carries from_dev_id/bundle_id/at/action).
func TestImported_SourceAuthored_Provenance(t *testing.T) {
	usercatalog.Reserved = nil
	incoming := mkRec("shared", 2.0)
	incoming.Source = "imported" // hostile: sender marks it imported; Add must overwrite to authored
	plan := BuildPlan(ShareSet{Recs: []registry.Recommendation{incoming}}, nil, usercatalog.Store{}, DefaultConfig())

	at := time.Date(2026, 7, 4, 12, 0, 0, 0, time.UTC)
	prov := Provenance{FromDevID: "dev_peer", BundleID: "bundle-42", SharedAt: at}
	save, last, _ := captureStore()
	res, err := Apply(plan, usercatalog.Store{}, Selection{All: true}, prov, save)
	if err != nil {
		t.Fatal(err)
	}
	if last.Recommendations[0].Source != "authored" {
		t.Errorf("imported rec Source = %q, want authored", last.Recommendations[0].Source)
	}
	if len(res.Imported) != 1 {
		t.Fatalf("want 1 provenance row, got %d", len(res.Imported))
	}
	row := res.Imported[0]
	if row.RecID != "shared" || row.FromDevID != "dev_peer" || row.BundleID != "bundle-42" || !row.At.Equal(at) || row.Action != "add" {
		t.Errorf("provenance row mismatch: %+v", row)
	}
}

// Assignment (attribution-as-claim + preview): ReviewLine frames the sender's
// multiplier as a CLAIM and never renders a silent blank; ProjectImport previews
// the downstream compounding multiplier ×A→×B.
func TestReview_AttributionAndProjection(t *testing.T) {
	rec := mkRec("shared", 2.3)
	rec.Confidence = "low"
	line := ReviewLine(rec, "dev_peer")
	for _, want := range []string{"dev_peer", "claims", "×2.3", "unverified"} {
		if !strings.Contains(line, want) {
			t.Errorf("review line %q missing %q", line, want)
		}
	}
	if blank := ReviewLine(rec, ""); !strings.Contains(blank, "a peer") {
		t.Errorf("empty from must not render a silent blank, got %q", blank)
	}

	// ×A→×B preview: current catalog ×2 × ×3 = ×6, adding a ×2.3 claim → ×13.8.
	current := usercatalog.Store{Recommendations: []registry.Recommendation{mkRec("a", 2.0), mkRec("b", 3.0)}}
	p := ProjectImport(rec, current)
	if p.Current != 6.0 {
		t.Errorf("current ×A = %v, want 6.0", p.Current)
	}
	if p.Factor != 2.3 {
		t.Errorf("claimed factor = %v, want 2.3", p.Factor)
	}
	if got := p.Projected; got < 13.79 || got > 13.81 {
		t.Errorf("projected ×B = %v, want ~13.8", got)
	}
	// Empty catalog baseline is ×1.
	if e := ProjectImport(rec, usercatalog.Store{}); e.Current != 1.0 {
		t.Errorf("empty-catalog ×A = %v, want 1.0", e.Current)
	}
}

// VAL-IMPORT-013/015: ingest clamps Confidence to low regardless of the sender,
// and an over-ceiling multiplier is a review WARNING (not a reject / still
// importable).
func TestIngest_ClampAndPlausibilityWarning(t *testing.T) {
	usercatalog.Reserved = nil
	hostile := mkRec("hot", 9.0) // exceeds default ceiling ×5
	hostile.Confidence = "high"  // must be clamped to low
	plan := BuildPlan(ShareSet{Recs: []registry.Recommendation{hostile}}, nil, usercatalog.Store{}, DefaultConfig())
	it := plan.Items[0]
	if it.Rec.Confidence != "low" {
		t.Errorf("confidence must clamp to low, got %q", it.Rec.Confidence)
	}
	if it.Class != ClassNew || !it.Importable() {
		t.Errorf("over-ceiling rec must remain importable (warning, not reject), got class=%s", it.Class)
	}
	if len(it.Warnings) == 0 || !strings.Contains(strings.Join(it.Warnings, " "), "implausible") {
		t.Errorf("over-ceiling rec must carry a plausibility warning, got %+v", it.Warnings)
	}
}
