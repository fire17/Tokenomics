package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"tokenomics/internal/core/profile"
)

// The first-run questionnaire is composed from a few small keyboard-driven
// widgets (this file: single-select + read-only note; reorder.go: the custom
// reorderable multi-select). huh has no reorder widget and its async form loop
// is awkward to drive deterministically under teatest, so the questionnaire is
// hand-rolled bubbletea for full keypress control and reproducible evidence
// (see the tui-evidence skill). Each widget writes its answer into the shared
// profile via a set closure, keeping the wiring in one place (questionnaire.go).

// fieldStatus tells the questionnaire what to do after a widget handles a key.
type fieldStatus int

const (
	stayField    fieldStatus = iota // remain on this step
	advanceField                    // answer accepted → move to the next step
	backField                       // go to the previous step
)

// field is one questionnaire step. Concrete widgets are pointer types so their
// cursor/selection state mutates in place across the model's value copies.
type field interface {
	// update handles one keypress and reports whether to advance/go back/stay.
	update(msg tea.KeyPressMsg) fieldStatus
	// view renders the step body (the shared header/footer are added by the model).
	view() string
	// title is the prompt shown in the header.
	title() string
	// help is the key hint shown in the footer.
	help() string
	// apply writes this step's answer into the profile.
	apply(p *profile.Profile)
	// enter runs when the questionnaire advances INTO this step, letting a
	// conditional step refresh its prompt/target from prior answers (COND-001).
	enter(p *profile.Profile)
}

// option is a selectable choice: value is persisted, label is displayed.
type option struct {
	value string
	label string
}

// keyName normalizes a keypress to a stable name for matching. Special keys map
// to their name; printable keys map to their text; space is unified.
func keyName(msg tea.KeyPressMsg) string {
	switch msg.Code {
	case tea.KeyUp:
		return "up"
	case tea.KeyDown:
		return "down"
	case tea.KeyEnter:
		return "enter"
	case tea.KeyEsc:
		return "esc"
	case tea.KeySpace:
		return "space"
	}
	switch msg.Text {
	case " ":
		return "space"
	case "":
		return msg.String()
	default:
		return msg.Text
	}
}

// ---------------------------------------------------------------------------
// selectField: single-select list (SELECT-001, COND-001, AUTH-001 manual).
// ---------------------------------------------------------------------------

type selectField struct {
	prompt  string
	hint    string
	options []option
	cursor  int
	// set persists the chosen value into the profile.
	set func(p *profile.Profile, value string)
	// onEnter optionally refreshes the prompt/options from prior answers when the
	// step is entered (used for the conditional cross-harness question).
	onEnter func(f *selectField, p *profile.Profile)
}

func (f *selectField) title() string { return f.prompt }

func (f *selectField) help() string {
	if f.hint != "" {
		return f.hint
	}
	return "↑/↓ move · enter select · esc back"
}

func (f *selectField) enter(p *profile.Profile) {
	if f.onEnter != nil {
		f.onEnter(f, p)
	}
}

func (f *selectField) apply(p *profile.Profile) {
	if f.set == nil || len(f.options) == 0 {
		return
	}
	f.set(p, f.options[f.cursor].value)
}

func (f *selectField) update(msg tea.KeyPressMsg) fieldStatus {
	switch keyName(msg) {
	case "up", "k":
		if f.cursor > 0 {
			f.cursor--
		}
	case "down", "j":
		if f.cursor < len(f.options)-1 {
			f.cursor++
		}
	case "enter":
		return advanceField
	case "esc":
		return backField
	}
	return stayField
}

func (f *selectField) view() string {
	var b strings.Builder
	for i, o := range f.options {
		cursor := "  "
		label := dimStyle.Render(o.label)
		if i == f.cursor {
			cursor = accentStyle.Render("> ")
			label = valueStyle.Render(o.label)
		}
		b.WriteString(cursor + label + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// ---------------------------------------------------------------------------
// noteField: read-only informational step (auth/plan review — AUTH-001).
// ---------------------------------------------------------------------------

type noteField struct {
	prompt string
	body   string
}

func (f *noteField) title() string          { return f.prompt }
func (f *noteField) help() string           { return "enter continue · esc back" }
func (f *noteField) enter(*profile.Profile) {}
func (f *noteField) apply(*profile.Profile) {}
func (f *noteField) view() string           { return f.body }

func (f *noteField) update(msg tea.KeyPressMsg) fieldStatus {
	switch keyName(msg) {
	case "enter":
		return advanceField
	case "esc":
		return backField
	}
	return stayField
}
