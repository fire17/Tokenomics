package tui

import (
	"reflect"
	"testing"

	"tokenomics/internal/core/snapshot"
)

// catWithCat builds a catalog from id:category pairs for the cross-category
// reorder tests (a rec dragged across a section header adopts that section).
func catWithCat(pairs ...[2]string) []snapshot.CatalogEntry {
	out := make([]snapshot.CatalogEntry, len(pairs))
	for i, p := range pairs {
		out[i] = snapshot.CatalogEntry{ID: p[0], Category: p[1]}
	}
	return out
}

func catsOf(cat []snapshot.CatalogEntry) []string {
	out := make([]string, len(cat))
	for i, e := range cat {
		out[i] = e.Category
	}
	return out
}

// TestReorderCrossCategoryAdopt: dragging a method rec down past a skill makes it
// adopt "skill" (so the grouped view stays contiguous), records the presentational
// override, and persists both order + category on commit.
func TestReorderCrossCategoryAdopt(t *testing.T) {
	m := Model{snap: snapshot.Snapshot{Catalog: catWithCat(
		[2]string{"m1", "method"}, [2]string{"m2", "method"},
		[2]string{"s1", "skill"}, [2]string{"s2", "skill"},
	)}, menuIdx: 1} // hold m2 (method)
	var savedOrder []string
	var savedCat map[string]string
	m.saveRecOrder = func(o []string) { savedOrder = o }
	m.saveRecCategory = func(c map[string]string) { savedCat = c }

	m = m.enterReorder()
	m = m.reorderMove(1) // m2 down past s1: [m1, s1, m2, s2]; m2 adopts skill
	if got := idsOf(m.snap.Catalog); !reflect.DeepEqual(got, []string{"m1", "s1", "m2", "s2"}) {
		t.Fatalf("order after move: got %v", got)
	}
	if got := m.snap.Catalog[m.menuIdx].Category; got != "skill" {
		t.Fatalf("held rec should adopt destination category, got %q", got)
	}
	if got := catsOf(m.snap.Catalog); !reflect.DeepEqual(got, []string{"method", "skill", "skill", "skill"}) {
		t.Fatalf("categories after cross-move: got %v", got)
	}
	if m.recCategory["m2"] != "skill" {
		t.Fatalf("override not recorded: %v", m.recCategory)
	}

	m = m.commitReorder()
	if !reflect.DeepEqual(savedOrder, []string{"m1", "s1", "m2", "s2"}) {
		t.Fatalf("order not persisted: %v", savedOrder)
	}
	if savedCat["m2"] != "skill" {
		t.Fatalf("category override not persisted: %v", savedCat)
	}

	// Bring m2 back to methods: after commit it is the MIDDLE skill
	// ([m1, s1, m2, s2]), so one step up stays within the skill group and a second
	// step crosses back past m1 to re-adopt method — categories follow position.
	m.menuIdx = 2
	m = m.enterReorder()
	m = m.reorderMove(-1) // [m1, m2, s1, s2]; m2 now first skill, still skill
	if m.snap.Catalog[m.menuIdx].Category != "skill" {
		t.Fatalf("one step up within skills should stay skill, got %q", m.snap.Catalog[m.menuIdx].Category)
	}
	m = m.reorderMove(-1) // [m2, m1, s1, s2]; m2 crosses m1 → re-adopts method
	if m.snap.Catalog[m.menuIdx].Category != "method" {
		t.Fatalf("crossing back past a method should re-adopt method, got %q", m.snap.Catalog[m.menuIdx].Category)
	}
	if m.recCategory["m2"] != "method" {
		t.Fatalf("override should update to method, got %v", m.recCategory)
	}
}

// TestReorderCancelRestoresCategory: esc discards in-flight category switches.
func TestReorderCancelRestoresCategory(t *testing.T) {
	m := Model{snap: snapshot.Snapshot{Catalog: catWithCat(
		[2]string{"m1", "method"}, [2]string{"s1", "skill"},
	)}, menuIdx: 0} // hold m1
	m.saveRecOrder = func([]string) {}
	m.saveRecCategory = func(map[string]string) {}

	m = m.enterReorder()
	m = m.reorderMove(1) // m1 down past s1 → adopts skill
	if m.recCategory["m1"] != "skill" {
		t.Fatalf("precondition: m1 should have adopted skill, got %v", m.recCategory)
	}
	m = m.cancelReorder()
	if len(m.recCategory) != 0 {
		t.Fatalf("cancel should discard in-flight category switch, got %v", m.recCategory)
	}
	if got := catsOf(m.snap.Catalog); !reflect.DeepEqual(got, []string{"method", "skill"}) {
		t.Fatalf("cancel should restore original categories, got %v", got)
	}
}

// TestApplyRecCategory relabels only overridden ids and never mutates its input.
func TestApplyRecCategory(t *testing.T) {
	cat := catWithCat([2]string{"a", "method"}, [2]string{"b", "skill"})
	got := applyRecCategory(cat, map[string]string{"a": "skill"})
	if got[0].Category != "skill" || got[1].Category != "skill" {
		t.Fatalf("override not applied: %v", catsOf(got))
	}
	if cat[0].Category != "method" {
		t.Fatal("applyRecCategory mutated its input")
	}
	// nil/empty override is identity.
	if out := applyRecCategory(cat, nil); !reflect.DeepEqual(catsOf(out), []string{"method", "skill"}) {
		t.Fatalf("nil override should be identity: %v", catsOf(out))
	}
}
