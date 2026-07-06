package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"tokenomics/internal/core/registry"
	"tokenomics/internal/core/social"
	"tokenomics/internal/core/usercatalog"
)

// The IMPORT PICKER (viewImport, VAL-IMPORT-014): the recipient's interactive
// review-before-accept surface for an inbound rec/config share. It renders each
// incoming rec with HONEST attribution — the sender's multiplier is always shown
// as THEIR claim ("Peer X claims ×N"), never silently adopted — and a preview of
// the projected downstream compounding multiplier ("projected ×A -> ×B") BEFORE
// any accept, so the human weighs an unverified peer number with eyes open
// (ADR-T5-5, P18). Selection is per-rec (space toggles); enter accepts the
// SELECTED subset, esc cancels. The picker itself performs no store write — the
// accept hands the chosen ids to the apply path (social.Apply), keeping review
// side-effect-free.

// importItem is one reviewed row: the classified rec plus its attribution line,
// projection preview, and whether it is currently selected for import.
type importItem struct {
	rec      registry.Recommendation
	class    social.ItemClass
	review   string            // "Peer X claims ×N (confidence low, unverified)" (social.ReviewLine)
	proj     social.Projection // ×A→×B preview against the current catalog
	invalid  bool
	selected bool
}

// importPickerModel is a self-contained bubbletea model for the import picker,
// exercised as its own view (viewImport). It is constructed from a classified
// ImportPlan and the recipient's current authored catalog (the ×A baseline).
type importPickerModel struct {
	from      string
	items     []importItem
	current   usercatalog.Store
	cursor    int
	accepted  bool
	cancelled bool
}

// NewImportPicker builds the picker from a classified plan. Importable items are
// selected by default (the ALL path); invalid items are shown but never
// selectable. from is the advisory display dev id (Provenance.FromDevID).
func NewImportPicker(plan social.ImportPlan, current usercatalog.Store, from string) importPickerModel {
	m := importPickerModel{from: from, current: current}
	for _, it := range plan.Items {
		row := importItem{
			rec:      it.Rec,
			class:    it.Class,
			review:   social.ReviewLine(it.Rec, from),
			proj:     social.ProjectImport(it.Rec, current),
			invalid:  it.Class == social.ClassInvalid,
			selected: it.Importable(),
		}
		m.items = append(m.items, row)
	}
	return m
}

// SelectedIDs returns the ids the user chose to import — the input to the
// Selection.Only apply path (never mutated by the picker itself).
func (m importPickerModel) SelectedIDs() []string {
	var ids []string
	for _, it := range m.items {
		if it.selected && !it.invalid {
			ids = append(ids, it.rec.ID)
		}
	}
	return ids
}

// Accepted / Cancelled report the terminal decision after the program exits.
func (m importPickerModel) Accepted() bool  { return m.accepted }
func (m importPickerModel) Cancelled() bool { return m.cancelled }

func (m importPickerModel) Init() tea.Cmd { return nil }

func (m importPickerModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	// Space toggles the item under the cursor (both the rune and the named key
	// map here, matching how teatest sends tea.KeySpace).
	if key.Code == tea.KeySpace || key.String() == " " || key.String() == "space" {
		if m.cursor >= 0 && m.cursor < len(m.items) && !m.items[m.cursor].invalid {
			m.items[m.cursor].selected = !m.items[m.cursor].selected
		}
		return m, nil
	}
	switch key.String() {
	case "ctrl+c", "esc", "q":
		m.cancelled = true
		return m, tea.Quit
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "j":
		if m.cursor < len(m.items)-1 {
			m.cursor++
		}
	case "enter":
		m.accepted = true
		return m, tea.Quit
	}
	return m, nil
}

func (m importPickerModel) View() tea.View { return tea.NewView(m.render()) }

// render draws the picker frame: a header, one row per incoming rec with its
// checkbox, class, attribution-as-claim, and ×A→×B projection preview, then the
// aggregate projected multiplier for the currently-selected set and the key
// legend. It is pure formatting — no store call.
func (m importPickerModel) render() string {
	who := m.from
	if who == "" {
		who = "a peer"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Import shared recommendations from %s\n\n", who)

	for i, it := range m.items {
		marker := "  "
		if i == m.cursor {
			marker = "> "
		}
		box := "[ ]"
		switch {
		case it.invalid:
			box = "[-]"
		case it.selected:
			box = "[x]"
		}
		// Row 1: selection + id + class.
		fmt.Fprintf(&b, "%s%s %-24s %s\n", marker, box, it.rec.ID, it.class)
		// Row 2: honest attribution — the sender's number as a CLAIM.
		fmt.Fprintf(&b, "      %s\n", it.review)
		// Row 3: the projected downstream multiplier preview BEFORE accept.
		fmt.Fprintf(&b, "      projected ×%.3g -> ×%.3g\n", it.proj.Current, it.proj.Projected)
	}

	// Aggregate preview for the currently-selected set: ×A (current catalog) →
	// ×B (that product with every selected rec's claimed factor folded in).
	a := 1.0
	if len(m.items) > 0 {
		a = m.items[0].proj.Current // Current is the same baseline for every row
	}
	b2 := a
	for _, it := range m.items {
		if it.selected && !it.invalid {
			b2 *= it.rec.EffectiveMult()
		}
	}
	fmt.Fprintf(&b, "\nSelected projected: ×%.3g -> ×%.3g\n", a, b2)
	b.WriteString("\n[space] toggle  [↑/↓] move  [enter] import selected  [esc] cancel\n")
	return b.String()
}
