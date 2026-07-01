package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"tokenomics/internal/core/profile"
)

// reorderField is the custom bubbletea widget for VAL-QA-REORDER-001: the user
// multi-selects items for a "preferred stack" AND reorders them (move up/down)
// into a chosen priority order. huh has no reorder widget, so this is hand-rolled.
//
// Keys:
//   - ↑/↓ (or k/j): move the cursor
//   - space:        toggle selection of the item under the cursor
//   - shift+↑/↓ (or K/J): move the item under the cursor up/down in the list
//   - enter:        confirm — the persisted stack is the SELECTED items in the
//     current (possibly reordered) list order
//
// Reordering acts on the full list; the persisted order is the selected subset
// read top-to-bottom, so a move that carries a selected item above another
// selected item changes the saved priority order.
type reorderItem struct {
	value    string
	selected bool
}

type reorderField struct {
	prompt string
	items  []reorderItem
	cursor int
	// set persists the ordered selection into the profile.
	set func(p *profile.Profile, ordered []string)
}

func (f *reorderField) title() string   { return f.prompt }
func (f *reorderField) focusable() bool { return true }
func (f *reorderField) help() string {
	return "↑/↓ cursor · space select · shift+↑/↓ reorder"
}
func (f *reorderField) enter(*profile.Profile) {}

func (f *reorderField) apply(p *profile.Profile) {
	if f.set != nil {
		f.set(p, f.selectedOrder())
	}
}

// selectedOrder returns the selected items' values in the current list order —
// the priority order that gets persisted.
func (f *reorderField) selectedOrder() []string {
	var out []string
	for _, it := range f.items {
		if it.selected {
			out = append(out, it.value)
		}
	}
	return out
}

func (f *reorderField) update(msg tea.KeyPressMsg) fieldStatus {
	// Reorder (shift+arrow) is checked before plain navigation, since a shift+up
	// carries the same Code as a bare up.
	if msg.Mod == tea.ModShift {
		switch msg.Code {
		case tea.KeyUp:
			f.moveUp()
			return stayField
		case tea.KeyDown:
			f.moveDown()
			return stayField
		}
	}
	switch keyName(msg) {
	case "up", "k":
		if f.cursor > 0 {
			f.cursor--
		}
	case "down", "j":
		if f.cursor < len(f.items)-1 {
			f.cursor++
		}
	case "space":
		if len(f.items) > 0 {
			f.items[f.cursor].selected = !f.items[f.cursor].selected
		}
	case "K": // shift+k fallback for terminals that report capitals not shift+arrow
		f.moveUp()
	case "J":
		f.moveDown()
	case "enter":
		return advanceField
	case "esc":
		return backField
	}
	return stayField
}

// moveUp swaps the cursor item with the one above it, carrying the cursor.
func (f *reorderField) moveUp() {
	if f.cursor <= 0 || len(f.items) == 0 {
		return
	}
	f.items[f.cursor-1], f.items[f.cursor] = f.items[f.cursor], f.items[f.cursor-1]
	f.cursor--
}

// moveDown swaps the cursor item with the one below it, carrying the cursor.
func (f *reorderField) moveDown() {
	if f.cursor >= len(f.items)-1 {
		return
	}
	f.items[f.cursor+1], f.items[f.cursor] = f.items[f.cursor], f.items[f.cursor+1]
	f.cursor++
}

func (f *reorderField) view(focused bool) string {
	var b strings.Builder
	for i, it := range f.items {
		marker := "  "
		label := dimStyle.Render(it.value)
		if i == f.cursor {
			if focused {
				marker = accentStyle.Render("> ")
				label = valueStyle.Render(it.value)
			} else {
				marker = labelStyle.Render("· ")
				label = labelStyle.Render(it.value)
			}
		}
		box := dimStyle.Render("[ ]")
		if it.selected {
			box = okStyle.Render("[x]")
		}
		fmt.Fprintf(&b, "%s%s %s\n", marker, box, label)
	}
	// order line sits directly under the items (no blank separator) to keep the
	// single-screen form compact enough to fit an 80x24-ish terminal.
	order := f.selectedOrder()
	if len(order) == 0 {
		b.WriteString(labelStyle.Render("order: ") + dimStyle.Render("(none selected)"))
	} else {
		b.WriteString(labelStyle.Render("order: ") + accentStyle.Render(strings.Join(order, " › ")))
	}
	return b.String()
}
