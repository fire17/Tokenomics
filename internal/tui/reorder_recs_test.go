package tui

import (
	"reflect"
	"testing"

	"tokenomics/internal/core/snapshot"
)

func catFrom(ids ...string) []snapshot.CatalogEntry {
	out := make([]snapshot.CatalogEntry, len(ids))
	for i, id := range ids {
		out[i] = snapshot.CatalogEntry{ID: id}
	}
	return out
}

func idsOf(cat []snapshot.CatalogEntry) []string {
	out := make([]string, len(cat))
	for i, e := range cat {
		out[i] = e.ID
	}
	return out
}

func TestApplyRecOrder(t *testing.T) {
	cat := catFrom("a", "b", "c", "d")

	// Listed IDs come first in the given sequence; unlisted keep their relative order.
	if got := idsOf(applyRecOrder(cat, []string{"c", "a"})); !reflect.DeepEqual(got, []string{"c", "a", "b", "d"}) {
		t.Fatalf("partial order: got %v", got)
	}
	// A full custom order is honored verbatim (cross-category drag result).
	if got := idsOf(applyRecOrder(cat, []string{"d", "c", "b", "a"})); !reflect.DeepEqual(got, []string{"d", "c", "b", "a"}) {
		t.Fatalf("full order: got %v", got)
	}
	// Empty / nil order is identity.
	if got := idsOf(applyRecOrder(cat, nil)); !reflect.DeepEqual(got, []string{"a", "b", "c", "d"}) {
		t.Fatalf("nil order should be identity: got %v", got)
	}
	// An id in the order that is no longer in the catalog is ignored; a new catalog
	// id not in the order sorts after the listed ones (lands at the end).
	if got := idsOf(applyRecOrder(cat, []string{"c", "zzz"})); !reflect.DeepEqual(got, []string{"c", "a", "b", "d"}) {
		t.Fatalf("stale/new ids: got %v", got)
	}
	// applyRecOrder must not mutate its input.
	if !reflect.DeepEqual(idsOf(cat), []string{"a", "b", "c", "d"}) {
		t.Fatalf("input catalog was mutated: %v", idsOf(cat))
	}
}

func TestReorderCommit(t *testing.T) {
	m := Model{snap: snapshot.Snapshot{Catalog: catFrom("a", "b", "c")}, menuIdx: 2} // hold "c"
	var saved []string
	m.saveRecOrder = func(o []string) { saved = o }

	m = m.enterReorder()
	if !m.reordering {
		t.Fatal("enterReorder should set reordering")
	}
	m = m.reorderMove(-1) // c up: a,c,b
	m = m.reorderMove(-1) // c up: c,a,b
	m = m.reorderMove(-1) // clamped at top (no-op)
	if m.menuIdx != 0 {
		t.Fatalf("cursor should follow held rec to top, got %d", m.menuIdx)
	}
	m = m.commitReorder()
	if m.reordering {
		t.Fatal("commit should exit reorder mode")
	}
	want := []string{"c", "a", "b"}
	if got := idsOf(m.snap.Catalog); !reflect.DeepEqual(got, want) {
		t.Fatalf("committed catalog order: got %v want %v", got, want)
	}
	if !reflect.DeepEqual(saved, want) {
		t.Fatalf("committed order not persisted: got %v want %v", saved, want)
	}
	if !reflect.DeepEqual(m.recOrder, want) {
		t.Fatalf("recOrder not updated: got %v", m.recOrder)
	}
}

func TestReorderCancelRestores(t *testing.T) {
	orig := catFrom("a", "b", "c")
	m := Model{snap: snapshot.Snapshot{Catalog: orig}, menuIdx: 0} // hold "a"
	called := false
	m.saveRecOrder = func([]string) { called = true }

	m = m.enterReorder()
	m = m.reorderMove(1) // a down: b,a,c
	if got := idsOf(m.snap.Catalog); !reflect.DeepEqual(got, []string{"b", "a", "c"}) {
		t.Fatalf("mid-drag order: got %v", got)
	}
	m = m.cancelReorder()
	if m.reordering {
		t.Fatal("cancel should exit reorder mode")
	}
	if got := idsOf(m.snap.Catalog); !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Fatalf("cancel should restore original order: got %v", got)
	}
	if called {
		t.Fatal("cancel must not persist")
	}
	// The original backing slice must be intact (enter worked on a copy).
	if got := idsOf(orig); !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Fatalf("original slice mutated: %v", got)
	}
}
