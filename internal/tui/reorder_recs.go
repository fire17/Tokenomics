package tui

import (
	"encoding/json"
	"sort"

	"tokenomics/internal/core/safeio"
	"tokenomics/internal/core/snapshot"
)

// Recommendation reorder (drag a rec up/down across ALL categories).
//
// The recs view lists the catalog as one flat list (biggest-savings-first by
// Rank). Pressing 'r' on the selected rec enters reorder mode: up/down move the
// held rec through the whole list — crossing category boundaries — and 'r'/enter
// commit while esc cancels. The committed order is persisted as a plain rec-ID
// list and re-applied to the catalog on load and after every watch refresh.
//
// It is PURELY PRESENTATIONAL: it changes display order only, never the effective
// active set or any tokenomics figure. Persistence is a small dedicated file
// (rec_order.json) written atomically through safeio — it deliberately touches
// neither the shared catalog engine nor the profile, so the display preference
// stays a TUI concern.

const recOrderFileName = "rec_order.json"

// loadRecOrder reads the persisted rec-ID display order, or nil when absent or
// unreadable (a missing/corrupt file simply means "no custom order" — the
// catalog then renders in its default Rank order).
func loadRecOrder() []string {
	path, err := safeio.ConfigPath(recOrderFileName)
	if err != nil {
		return nil
	}
	data, err := safeio.ReadFile(path)
	if err != nil {
		return nil
	}
	var order []string
	if json.Unmarshal(data, &order) != nil {
		return nil
	}
	return order
}

// saveRecOrderToDisk persists the rec-ID display order atomically. Best-effort:
// a write failure is non-fatal (the order is still applied live this session),
// matching the other TUI persisters.
func saveRecOrderToDisk(order []string) error {
	data, err := json.Marshal(order)
	if err != nil {
		return err
	}
	_, err = safeio.WriteConfigFileAtomic(recOrderFileName, data, 0o644)
	return err
}

// applyRecOrder returns cat reordered so entries appear in the sequence given by
// order (a list of rec IDs). Entries whose ID is not in order keep their incoming
// relative order and sort after all listed ones (so a newly-added catalog entry
// lands at the end until the user reorders again). A nil/empty order is identity.
// The sort is stable, so the result is deterministic.
func applyRecOrder(cat []snapshot.CatalogEntry, order []string) []snapshot.CatalogEntry {
	if len(order) == 0 || len(cat) == 0 {
		return cat
	}
	pos := make(map[string]int, len(order))
	for i, id := range order {
		pos[id] = i
	}
	out := make([]snapshot.CatalogEntry, len(cat))
	copy(out, cat)
	sort.SliceStable(out, func(a, b int) bool {
		pa, oka := pos[out[a].ID]
		pb, okb := pos[out[b].ID]
		if oka && okb {
			return pa < pb
		}
		if oka != okb {
			return oka // listed entries before unlisted ones
		}
		return false // both unlisted: preserve incoming (Rank) order
	})
	return out
}

// enterReorder begins reorder mode on the currently-selected rec. It snapshots
// the current order for cancel and works on a private copy so in-flight moves
// never mutate a shared backing array. A no-op on an empty catalog.
func (m Model) enterReorder() Model {
	if len(m.snap.Catalog) == 0 {
		return m
	}
	m.reordering = true
	m.reorderBackup = append([]snapshot.CatalogEntry(nil), m.snap.Catalog...)
	m.snap.Catalog = append([]snapshot.CatalogEntry(nil), m.snap.Catalog...)
	return m
}

// reorderMove moves the held rec one slot in the given direction (-1 up, +1
// down), swapping it with its neighbour and following it with the cursor. Bounds
// are clamped so it never falls off either end.
func (m Model) reorderMove(delta int) Model {
	j := m.menuIdx + delta
	if !m.reordering || j < 0 || j >= len(m.snap.Catalog) {
		return m
	}
	m.snap.Catalog[m.menuIdx], m.snap.Catalog[j] = m.snap.Catalog[j], m.snap.Catalog[m.menuIdx]
	m.menuIdx = j
	return m
}

// commitReorder ends reorder mode, records the new global rec-ID order, and
// persists it (best-effort via the injected saveRecOrder, nil in tests).
func (m Model) commitReorder() Model {
	m.reordering = false
	m.reorderBackup = nil
	order := make([]string, len(m.snap.Catalog))
	for i, e := range m.snap.Catalog {
		order[i] = e.ID
	}
	m.recOrder = order
	if m.saveRecOrder != nil {
		m.saveRecOrder(order)
	}
	return m
}

// cancelReorder ends reorder mode and restores the order captured on enter,
// discarding any in-flight moves.
func (m Model) cancelReorder() Model {
	m.reordering = false
	if m.reorderBackup != nil {
		m.snap.Catalog = m.reorderBackup
		m.reorderBackup = nil
	}
	return m
}
