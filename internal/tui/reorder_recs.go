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

// recCategoryFileName holds the presentational display-section overrides (rec ID
// → category) produced when a rec is dragged across a section boundary. Like
// rec_order.json it is PURELY PRESENTATIONAL: it changes only which section a rec
// renders under, never detection or any tokenomics figure (the engine used the
// real category during assembly, before this override is applied for display).
const recCategoryFileName = "rec_category.json"

// loadRecCategory reads the persisted display-category overrides, or nil when
// absent/unreadable (missing/corrupt → no overrides, catalog categories stand).
func loadRecCategory() map[string]string {
	path, err := safeio.ConfigPath(recCategoryFileName)
	if err != nil {
		return nil
	}
	data, err := safeio.ReadFile(path)
	if err != nil {
		return nil
	}
	var m map[string]string
	if json.Unmarshal(data, &m) != nil {
		return nil
	}
	return m
}

// saveRecCategoryToDisk persists the display-category overrides atomically.
// Best-effort, matching the other TUI persisters.
func saveRecCategoryToDisk(overrides map[string]string) error {
	data, err := json.Marshal(overrides)
	if err != nil {
		return err
	}
	_, err = safeio.WriteConfigFileAtomic(recCategoryFileName, data, 0o644)
	return err
}

// applyRecCategory relabels catalog entries' display Category from the override
// map (identity for a nil/empty map). It mutates only the Category field of a
// copy the caller owns; it never reorders and never touches any economics field.
func applyRecCategory(cat []snapshot.CatalogEntry, overrides map[string]string) []snapshot.CatalogEntry {
	if len(overrides) == 0 || len(cat) == 0 {
		return cat
	}
	out := make([]snapshot.CatalogEntry, len(cat))
	copy(out, cat)
	for i := range out {
		if c, ok := overrides[out[i].ID]; ok && c != "" {
			out[i].Category = c
		}
	}
	return out
}

// RecCategoryFileName / LoadRecCategory / SaveRecCategory / ApplyRecCategory are
// the exported twins of the rec-order helpers, so the headless CLI can read and
// drive the same presentational section overrides the TUI reorder produces.
const RecCategoryFileName = recCategoryFileName

// LoadRecCategory is the exported reader for persisted display-category overrides.
func LoadRecCategory() map[string]string { return loadRecCategory() }

// SaveRecCategory persists display-category overrides atomically (0644).
func SaveRecCategory(overrides map[string]string) error { return saveRecCategoryToDisk(overrides) }

// ApplyRecCategory relabels a catalog's display categories from an override map.
func ApplyRecCategory(cat []snapshot.CatalogEntry, overrides map[string]string) []snapshot.CatalogEntry {
	return applyRecCategory(cat, overrides)
}

// RecOrderFileName is the persisted rec-ID display-order file, exported so the
// headless `tokenomics recs` control surface writes the exact same file the TUI
// reorder feature reads (Goal 3b: every TUI capability drivable from the CLI).
const RecOrderFileName = recOrderFileName

// LoadRecOrder is the exported reader for the persisted rec-ID display order
// (nil when absent/unreadable). It lets the headless CLI show and edit the same
// order the interactive reorder ('r' / mouse-drag) produces.
func LoadRecOrder() []string { return loadRecOrder() }

// SaveRecOrder persists a rec-ID display order atomically (0644), the write the
// headless `tokenomics recs order|move|reset` commands go through.
func SaveRecOrder(order []string) error { return saveRecOrderToDisk(order) }

// ApplyRecOrder reorders a catalog by a persisted rec-ID order (identity for a
// nil/empty order); exported so the CLI lists recs in the same effective order
// the dashboard renders.
func ApplyRecOrder(cat []snapshot.CatalogEntry, order []string) []snapshot.CatalogEntry {
	return applyRecOrder(cat, order)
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
	if len(m.snap.Catalog) == 0 || m.menuIdx < 0 {
		return m // nothing to reorder: empty catalog or the hidden sentinel slot
	}
	m.reordering = true
	m.reorderBackup = append([]snapshot.CatalogEntry(nil), m.snap.Catalog...)
	m.snap.Catalog = append([]snapshot.CatalogEntry(nil), m.snap.Catalog...)
	m.recCategoryBackup = cloneStrMap(m.recCategory) // restore on esc-cancel
	return m
}

// cloneStrMap returns a shallow copy of a string map (nil-safe), so reorder can
// snapshot the category overrides for cancel without aliasing the live map.
func cloneStrMap(in map[string]string) map[string]string {
	if in == nil {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// reorderMove moves the held rec one slot in the given direction (-1 up, +1
// down), swapping it with its neighbour and following it with the cursor. Bounds
// are clamped so it never falls off either end.
func (m Model) reorderMove(delta int) Model {
	i := m.menuIdx
	j := i + delta
	if !m.reordering || i < 0 || j < 0 || j >= len(m.snap.Catalog) {
		return m
	}
	m.snap.Catalog[i], m.snap.Catalog[j] = m.snap.Catalog[j], m.snap.Catalog[i]
	m.menuIdx = j
	// The held rec (now at j) just crossed past the rec now at i. If that rec is in
	// a different section, the held rec has moved INTO that section — adopt its
	// category so the grouped view stays clean (contiguous sections) and the rec
	// visibly switches category. Recorded as a presentational override, persisted on
	// commit; the engine's detection/econ already used the real category at assembly.
	if m.snap.Catalog[j].Category != m.snap.Catalog[i].Category {
		newCat := m.snap.Catalog[i].Category
		m.snap.Catalog[j].Category = newCat
		if m.recCategory == nil {
			m.recCategory = map[string]string{}
		}
		m.recCategory[m.snap.Catalog[j].ID] = newCat
	}
	return m
}

// commitReorder ends reorder mode, records the new global rec-ID order, and
// persists it (best-effort via the injected saveRecOrder, nil in tests).
func (m Model) commitReorder() Model {
	m.reordering = false
	m.reorderBackup = nil
	m.recCategoryBackup = nil
	order := make([]string, len(m.snap.Catalog))
	for i, e := range m.snap.Catalog {
		order[i] = e.ID
	}
	m.recOrder = order
	if m.saveRecOrder != nil {
		m.saveRecOrder(order)
	}
	if m.saveRecCategory != nil {
		m.saveRecCategory(m.recCategory)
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
	m.recCategory = m.recCategoryBackup // discard in-flight category switches
	m.recCategoryBackup = nil
	return m
}
