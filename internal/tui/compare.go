package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"tokenomics/internal/core/economics"
	"tokenomics/internal/core/engine"
	"tokenomics/internal/core/snapshot"
)

// columnKind identifies a comparison column's role (VAL-COMPARE-001).
type columnKind int

const (
	colZero    columnKind = iota // "0 optimizations": all methods off, ×1 baseline reference
	colCurrent                   // "CURRENT": the detected active recommendation set
	colMock                      // a user-editable mock scenario
)

// compareColumn is one column of the side-by-side comparison: a display name, its
// role, and the per-recommendation on/off set it scores. The "0" and "CURRENT"
// columns are read-only reference points; mock columns are user-toggleable
// (VAL-COMPARE-002). The score is never stored — it is recomputed live from the
// on-set through the core scoring seam so it always reflects the current toggles.
type compareColumn struct {
	name string
	kind columnKind
	on   map[string]bool
}

// readOnly reports whether the column's on/off set is fixed (0 and CURRENT are
// references and cannot be toggled or removed; VAL-COMPARE-002/003).
func (c compareColumn) readOnly() bool { return c.kind != colMock }

// compareInteractions projects the catalog's pairwise incompatibilities into the
// ECON-002 interaction table so the comparison multipliers honor flagged pairs
// exactly as the engine's rating does (overlap → the weaker method is suppressed).
// This is the SAME projection engine.rating uses; the comparison view adds no
// scoring rules of its own.
func compareInteractions(cat []snapshot.CatalogEntry) economics.InteractionTable {
	var t economics.InteractionTable
	for _, e := range cat {
		for _, other := range e.IncompatibleWith {
			t.Pairs = append(t.Pairs, economics.MethodInteraction{A: e.ID, B: other, Kind: economics.Overlap})
		}
	}
	return t
}

// columnMultiplier scores an on/off recommendation set through the core scoring
// seam (economics.MultiplierSet / VAL-ECON-002) — the comparison view calls the
// engine and computes no economics of its own. Baseline (no methods on) is ×1;
// independent methods compound; flagged pairs are adjusted. Usage is the
// snapshot's total token volume, so with zero usage every column is honestly the
// baseline ×1.
func columnMultiplier(s snapshot.Snapshot, on map[string]bool) float64 {
	// recstate #11 R3: route through the engine's set-parameterizable helper so the
	// comparison view, the menu's live effective set, and the engine's rating all score
	// through the ONE MultiplierSet seam (VAL-ECON-002).
	return engine.EffectiveMultiplier(s.Catalog, on, s.Windows.Total.Tokens.TotalTokens)
}

// currentOnSet is the detected active recommendation set: every catalog entry
// whose presence detection fired, projected onto the snapshot as Present. This is
// what the "CURRENT" column reflects (VAL-COMPARE-001).
func currentOnSet(s snapshot.Snapshot) map[string]bool {
	on := map[string]bool{}
	for _, e := range s.Catalog {
		if e.Present {
			on[e.ID] = true
		}
	}
	return on
}

// allOnSet turns every catalog entry on — the "all-on" mock, which shows the
// maximum achievable compounding multiplier for the current catalog
// (VAL-COMPARE-003). Since every catalog multiplier is ≥ 1, turning everything on
// never lowers the product, so all-on is genuinely the ceiling.
func allOnSet(s snapshot.Snapshot) map[string]bool {
	on := map[string]bool{}
	for _, e := range s.Catalog {
		on[e.ID] = true
	}
	return on
}

// cloneOnSet copies an on-set so mutating a mock column never aliases another
// column's map (the model is passed by value but maps are references).
func cloneOnSet(in map[string]bool) map[string]bool {
	out := make(map[string]bool, len(in))
	for k, v := range in {
		if v {
			out[k] = true
		}
	}
	return out
}

// newCompareColumns builds the default three-column layout: "0 optimizations"
// (all off → ×1 baseline reference), "CURRENT" (the live baseline set), and one mock
// seeded from that set to tweak (VAL-COMPARE-001: default = 3 columns). The baseline
// set is passed in: the caller feeds the menu's EFFECTIVE ACTIVE SET (recstate #11 R3)
// so the CURRENT column reflects the user's live toggles, while mock columns remain
// INDEPENDENT scenarios once created (VAL-COMPARE-002).
func newCompareColumns(current map[string]bool) []compareColumn {
	return []compareColumn{
		{name: "0 optimizations", kind: colZero, on: map[string]bool{}},
		{name: "CURRENT", kind: colCurrent, on: cloneOnSet(current)},
		{name: "mock 1", kind: colMock, on: cloneOnSet(current)},
	}
}

// enterCompare opens the side-by-side comparison view, building the default
// columns on first entry so they reflect the current snapshot (VAL-COMPARE-001).
func (m Model) enterCompare() (tea.Model, tea.Cmd) {
	if len(m.columns) == 0 {
		m.columns = newCompareColumns(m.effectiveOnSet())
	}
	if m.compareCol < 0 || m.compareCol >= len(m.columns) {
		m.compareCol = 0
	}
	if m.compareRow < 0 || m.compareRow >= len(m.snap.Catalog) {
		m.compareRow = 0
	}
	m.view = viewCompare
	return m, nil
}

// updateCompare handles the comparison view: move focus between columns, move the
// selected recommendation, toggle it in a mock column (VAL-COMPARE-002), add or
// remove mock columns (VAL-COMPARE-003), or go back.
func (m Model) updateCompare(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	n := len(m.snap.Catalog)
	switch msg.String() {
	case "esc", "b":
		m.view = viewDashboard
		return m, nil
	case "left", "h":
		if m.compareCol > 0 {
			m.compareCol--
		}
		return m, nil
	case "right", "l":
		if m.compareCol < len(m.columns)-1 {
			m.compareCol++
		}
		return m, nil
	case "up", "k":
		if m.compareRow > 0 {
			m.compareRow--
		}
		return m, nil
	case "down", "j":
		if m.compareRow < n-1 {
			m.compareRow++
		}
		return m, nil
	case "g", "home":
		m.compareRow = 0
		return m, nil
	case "G", "end":
		if n > 0 {
			m.compareRow = n - 1
		}
		return m, nil
	case "space", "enter":
		return m.toggleCompare(), nil
	case "a":
		return m.addMockColumn(false), nil
	case "A":
		return m.addMockColumn(true), nil
	case "d", "x":
		return m.removeMockColumn(), nil
	}
	return m, nil
}

// toggleCompare flips the selected recommendation on/off in the focused mock
// column. The 0 and CURRENT columns are read-only references and never change
// (VAL-COMPARE-002). It clones the column's on-set and the columns slice so no
// other column aliases the mutated map.
func (m Model) toggleCompare() Model {
	if m.compareCol < 0 || m.compareCol >= len(m.columns) {
		return m
	}
	col := m.columns[m.compareCol]
	if col.readOnly() {
		return m // 0 / CURRENT are fixed reference points
	}
	if m.compareRow < 0 || m.compareRow >= len(m.snap.Catalog) {
		return m
	}
	id := m.snap.Catalog[m.compareRow].ID
	next := cloneOnSet(col.on)
	if next[id] {
		delete(next, id)
	} else {
		next[id] = true
	}
	cols := make([]compareColumn, len(m.columns))
	copy(cols, m.columns)
	cols[m.compareCol] = compareColumn{name: col.name, kind: col.kind, on: next}
	m.columns = cols
	return m
}

// addMockColumn appends a mock column to the right and focuses it
// (VAL-COMPARE-003). A normal mock is seeded from the current detected set to
// tweak; an all-on mock turns every recommendation on to show the maximum
// achievable multiplier.
func (m Model) addMockColumn(allOn bool) Model {
	var col compareColumn
	if allOn {
		col = compareColumn{name: "all-on (max)", kind: colMock, on: allOnSet(m.snap)}
	} else {
		mockCount := 0
		for _, c := range m.columns {
			if c.kind == colMock {
				mockCount++
			}
		}
		col = compareColumn{name: fmt.Sprintf("mock %d", mockCount+1), kind: colMock, on: cloneOnSet(currentOnSet(m.snap))}
	}
	cols := make([]compareColumn, 0, len(m.columns)+1)
	cols = append(cols, m.columns...)
	cols = append(cols, col)
	m.columns = cols
	m.compareCol = len(cols) - 1
	return m
}

// removeMockColumn removes the focused column when it is a mock; the 0 and
// CURRENT columns cannot be removed (VAL-COMPARE-003). Focus clamps to the new
// column count.
func (m Model) removeMockColumn() Model {
	if m.compareCol < 0 || m.compareCol >= len(m.columns) {
		return m
	}
	if m.columns[m.compareCol].readOnly() {
		return m // 0 / CURRENT are not removable
	}
	cols := make([]compareColumn, 0, len(m.columns)-1)
	cols = append(cols, m.columns[:m.compareCol]...)
	cols = append(cols, m.columns[m.compareCol+1:]...)
	m.columns = cols
	if m.compareCol >= len(cols) {
		m.compareCol = len(cols) - 1
	}
	return m
}

// columnScore is the live compounding multiplier for column i (VAL-ECON-002).
func (m Model) columnScore(i int) float64 {
	if i < 0 || i >= len(m.columns) {
		return 1.0
	}
	return columnMultiplier(m.snap, m.columns[i].on)
}

// currentColumnScore is the multiplier of the CURRENT (detected active set)
// column — the reference every other column's savings delta is measured against.
// Falls back to the ×1 baseline when there is no CURRENT column.
func (m Model) currentColumnScore() float64 {
	for i, c := range m.columns {
		if c.kind == colCurrent {
			return m.columnScore(i)
		}
	}
	return 1.0
}

// columnDelta is the savings simulation for column i measured against the CURRENT
// column (VAL-COMPARE-DELTA-001). At monthly spend M and multipliers curMult /
// colMult, moving to this column changes monthly cost by M·(1 − curMult/colMult):
// positive = saved, negative = costs more (e.g. the "0 optimizations" column). The
// token figure applies the same ratio to the month's token volume, and the
// annualized figure is the monthly saving ×12. isCurrent marks the reference
// column (delta 0); hasData is false when there is no spend to project from, so
// the view degrades to showing nothing.
type columnDelta struct {
	monthlyUSD float64
	annualUSD  float64
	tokens     float64
	isCurrent  bool
	hasData    bool
}

func (m Model) columnDelta(i int) columnDelta {
	if i < 0 || i >= len(m.columns) {
		return columnDelta{}
	}
	if m.columns[i].kind == colCurrent {
		return columnDelta{isCurrent: true, hasData: true}
	}
	monthly := monthlySpendUSD(m.snap)
	if monthly <= 0 {
		return columnDelta{} // no spend → nothing honest to project
	}
	cur := m.currentColumnScore()
	col := m.columnScore(i)
	if col <= 0 {
		return columnDelta{}
	}
	ratio := 1 - cur/col
	monthlyTok := m.snap.Windows.Month.Tokens.TotalTokens
	if monthlyTok == 0 {
		monthlyTok = m.snap.Windows.Total.Tokens.TotalTokens
	}
	return columnDelta{
		monthlyUSD: monthly * ratio,
		annualUSD:  monthly * ratio * 12,
		tokens:     float64(monthlyTok) * ratio,
		hasData:    true,
	}
}

// ---------------------------------------------------------------------------
// rendering
// ---------------------------------------------------------------------------

// compareColInner is the MINIMUM content width of each comparison column box (its
// 1-cell horizontal padding included); on a wider terminal the columns grow to fill
// the space (compareInnerWidth), up to compareColMax so they never become absurdly
// sparse. A row spends ~4 cells on the cursor + on/off glyph + gap, so titles are
// truncated with headroom (inner-8) to keep every row on a single line.
const (
	compareColInner = 24
	compareColMax   = 46
)

var (
	compareBoxStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colBorder).
			Padding(0, 1).
			Width(compareColInner)
	compareFocusBoxStyle = lipgloss.NewStyle().
				Border(lipgloss.RoundedBorder()).
				BorderForeground(colAccent).
				Padding(0, 1).
				Width(compareColInner)
)

// compareInnerWidth spreads the N comparison columns across the terminal so the
// side-by-side view fills the available width (#51). Each box spends 4 cells on its
// rounded border + horizontal padding; the remaining width is split evenly and
// clamped to [compareColInner, compareColMax] — so it never shrinks below the
// legible fixed width (narrow terminals, or width==0 for piped/static output) nor
// grows unreadably wide.
func compareInnerWidth(width, n int) int {
	if width <= 0 || n <= 0 {
		return compareColInner
	}
	const boxChrome = 4 // rounded border (2) + Padding(0,1) (2)
	inner := width/n - boxChrome
	if inner < compareColInner {
		return compareColInner
	}
	if inner > compareColMax {
		return compareColMax
	}
	return inner
}

// compareView renders the side-by-side comparison: each column shows its name,
// its live compounding multiplier (via ECON-002), a read-only/editable hint, and
// the full recommendation list with each item's on/off state (VAL-COMPARE-001).
// The focused column is accent-bordered; the selected recommendation row carries
// the cursor there. Columns lay out horizontally and reflow as mocks are added or
// removed (VAL-COMPARE-003).
func (m Model) compareView() string {
	var head strings.Builder
	head.WriteString(panelTitleStyle.Render("Compare tokenomics — side by side") + "\n")
	head.WriteString(dimStyle.Render("each column = a recommendation set + its compounding ×multiplier (baseline ×1)") + "\n")

	if len(m.columns) == 0 {
		m.columns = newCompareColumns(m.effectiveOnSet())
	}
	inner := compareInnerWidth(m.width, len(m.columns))
	boxes := make([]string, 0, len(m.columns))
	for i := range m.columns {
		boxes = append(boxes, m.compareColumnBox(i, inner))
	}
	grid := lipgloss.JoinHorizontal(lipgloss.Top, boxes...)
	return head.String() + "\n" + grid
}

// compareColumnBox renders one column as a bordered box sized to inner (#51).
func (m Model) compareColumnBox(i, inner int) string {
	col := m.columns[i]
	focused := i == m.compareCol

	var b strings.Builder

	nameStyle := valueStyle
	if focused {
		nameStyle = accentStyle
	}
	b.WriteString(nameStyle.Render(truncate(col.name, inner-2)) + "\n")
	b.WriteString(okStyle.Render(fmt.Sprintf("×%.2f", m.columnScore(i))) + "\n")

	// Savings simulation vs the CURRENT column: $ + token delta and an annualized
	// projection, all clearly flagged as estimates (VAL-COMPARE-DELTA-001).
	b.WriteString(m.compareDeltaBlock(i))

	role := "editable"
	if col.readOnly() {
		role = "read-only"
	}
	b.WriteString(dimStyle.Render(role) + "\n\n")

	if len(m.snap.Catalog) == 0 {
		b.WriteString(dimStyle.Render("(no catalog)"))
	}
	for r, e := range m.snap.Catalog {
		b.WriteString(m.compareRowLine(col, i, r, e, inner) + "\n")
	}

	body := strings.TrimRight(b.String(), "\n")
	if focused {
		return compareFocusBoxStyle.Width(inner).Render(body)
	}
	return compareBoxStyle.Width(inner).Render(body)
}

// compareDeltaBlock renders the per-column savings simulation lines under the
// multiplier: the monthly + annualized $ delta and the token delta versus the
// CURRENT column, each caveated as an estimate (VAL-COMPARE-DELTA-001). The
// CURRENT column shows a "reference" marker; a column with no spend data shows a
// dim note so the block never renders misleading zeros.
func (m Model) compareDeltaBlock(i int) string {
	d := m.columnDelta(i)
	if d.isCurrent {
		return dimStyle.Render("vs current: —") + "\n" + dimStyle.Render("(reference)") + "\n"
	}
	if !d.hasData {
		return dimStyle.Render("Δ vs current") + "\n" + dimStyle.Render("(no spend data)") + "\n"
	}
	var b strings.Builder
	b.WriteString(dimStyle.Render("Δ vs current (est)") + "\n")
	b.WriteString(signedUSDStyle(d.monthlyUSD).Render(signedUSD(d.monthlyUSD)+"/mo") + "\n")
	b.WriteString(signedUSDStyle(d.tokens).Render(signedTokens(d.tokens)+" tok") + "\n")
	b.WriteString(signedUSDStyle(d.annualUSD).Render("≈"+signedUSD(d.annualUSD)+"/yr") + "\n")
	return b.String()
}

// signedUSD formats a dollar delta with an explicit +/− sign (a saving vs a cost).
func signedUSD(v float64) string {
	if v < 0 {
		return "-" + fmtUSD(-v)
	}
	return "+" + fmtUSD(v)
}

// signedTokens formats a token delta with an explicit +/− sign, humanized.
func signedTokens(v float64) string {
	if v < 0 {
		return "-" + fmtTokens(int64(-v+0.5))
	}
	return "+" + fmtTokens(int64(v+0.5))
}

// signedUSDStyle greens a positive (saving) delta and warns on a negative (costs
// more) one, so the direction reads at a glance.
func signedUSDStyle(v float64) lipgloss.Style {
	if v < 0 {
		return warnStyle
	}
	return okStyle
}

// compareRowLine renders one recommendation row within a column: the cursor (only
// in the focused column, on the selected row), the on/off mark, and the title.
func (m Model) compareRowLine(col compareColumn, colIdx, row int, e snapshot.CatalogEntry, inner int) string {
	cursor := "  "
	if colIdx == m.compareCol && row == m.compareRow {
		cursor = accentStyle.Render("▶ ")
	}

	glyph := dimStyle.Render("○")
	if col.on[e.ID] {
		glyph = okStyle.Render("●")
	}

	title := truncate(e.Title, inner-8)
	style := valueStyle
	if col.on[e.ID] {
		style = okStyle
	}
	return cursor + glyph + " " + style.Render(title)
}

// truncate shortens s to at most width runes, using a trailing ellipsis when it
// must cut (so long recommendation titles fit the fixed column width).
func truncate(s string, width int) string {
	r := []rune(s)
	if len(r) <= width {
		return s
	}
	if width <= 1 {
		return string(r[:width])
	}
	return string(r[:width-1]) + "…"
}
