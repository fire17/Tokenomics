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

// fieldStatus tells a widget's own update() what it would do after a key. On the
// single-screen form the model IGNORES this for navigation (focus is driven only
// by tab/shift+tab), but the widgets keep returning it so they stay reusable and
// independently testable.
type fieldStatus int

const (
	stayField    fieldStatus = iota // remain on this field
	advanceField                    // (legacy) the widget would move on
	backField                       // (legacy) the widget would go back
)

// field is one row of the single-screen questionnaire. Concrete widgets are
// pointer types so their cursor/selection state mutates in place across the
// model's value copies. All fields render stacked on one screen; exactly one is
// focused at a time.
type field interface {
	// update handles one keypress, mutating the widget's own cursor/selection.
	// Its return is advisory only on the single-screen form (see fieldStatus).
	update(msg tea.KeyPressMsg) fieldStatus
	// view renders the field body. focused reports whether this field currently
	// holds focus so the widget can highlight (accent) vs dim itself.
	view(focused bool) string
	// title is the prompt shown above the body.
	title() string
	// help is the key hint for this field (shown in the footer when focused).
	help() string
	// apply writes this field's current answer into the profile.
	apply(p *profile.Profile)
	// enter lets a conditional field recompute its prompt/target from prior
	// answers. On the single-screen form it is re-run on every change so the
	// dependent prompt updates live (COND-001).
	enter(p *profile.Profile)
	// focusable reports whether tab/shift+tab focus can land on this field.
	// Read-only note rows return false so focus never gets stuck on them.
	focusable() bool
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

func (f *selectField) title() string   { return f.prompt }
func (f *selectField) focusable() bool { return true }

func (f *selectField) help() string {
	if f.hint != "" {
		return f.hint
	}
	return "↑/↓ choose"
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

// view renders the choices on ONE line (horizontal) so the whole single-screen
// form stays short enough to fit a ~40-row terminal even with many fields. The
// current choice is bracketed — accented when the field is focused, dim
// otherwise — and up/down (or j/k) move it.
func (f *selectField) view(focused bool) string {
	parts := make([]string, 0, len(f.options))
	for i, o := range f.options {
		switch {
		case i == f.cursor && focused:
			parts = append(parts, accentStyle.Render("["+o.label+"]"))
		case i == f.cursor:
			parts = append(parts, labelStyle.Render("["+o.label+"]"))
		default:
			parts = append(parts, dimStyle.Render(o.label))
		}
	}
	return "  " + strings.Join(parts, "   ")
}

// ---------------------------------------------------------------------------
// noteField: read-only informational step (auth/plan review — AUTH-001).
// ---------------------------------------------------------------------------

type noteField struct {
	prompt string
	body   string
}

func (f *noteField) title() string          { return f.prompt }
func (f *noteField) help() string           { return "review only" }
func (f *noteField) focusable() bool        { return false }
func (f *noteField) enter(*profile.Profile) {}
func (f *noteField) apply(*profile.Profile) {}
func (f *noteField) view(bool) string       { return f.body }

// update is inert: a note is read-only and never holds focus, so it consumes
// nothing and stays put.
func (f *noteField) update(tea.KeyPressMsg) fieldStatus { return stayField }

// ---------------------------------------------------------------------------
// textField: single-line free-text input. This is the ONE primitive the
// questionnaire idiom was missing (it had only select + read-only note), added
// so the recommendation-authoring form (recauthor.go) can collect names, URLs,
// numbers, and comma-lists on the same single-screen stacked-form machinery.
//
// Its set closure takes just the typed string (no *profile.Profile), so the same
// widget serves any shared draft: apply/enter ignore the profile pointer, letting
// it slot into the existing field interface while writing into a rec draft.
// ---------------------------------------------------------------------------

type textField struct {
	prompt string
	hint   string
	value  string
	// set persists the current text into the shared draft (captured by the caller).
	set func(string)
}

func (f *textField) title() string          { return f.prompt }
func (f *textField) focusable() bool        { return true }
func (f *textField) enter(*profile.Profile) {}
func (f *textField) apply(*profile.Profile) {
	if f.set != nil {
		f.set(f.value)
	}
}

func (f *textField) help() string {
	if f.hint != "" {
		return f.hint
	}
	return "type · backspace deletes"
}

// update edits the buffer: backspace removes the last rune; any printable text
// (including a literal space) is appended. Navigation/submit keys (tab, enter,
// esc, ctrl+s) are handled by the form model before delegation, so they never
// reach here.
func (f *textField) update(msg tea.KeyPressMsg) fieldStatus {
	if msg.Code == tea.KeyBackspace {
		if r := []rune(f.value); len(r) > 0 {
			f.value = string(r[:len(r)-1])
		}
		return stayField
	}
	// Insert only genuine printable text; ignore keys that carry no text (arrows,
	// function keys) so they don't corrupt the buffer.
	if msg.Text != "" {
		f.value += msg.Text
	}
	return stayField
}

// view shows the current value (accented when focused) with a caret, or a dim
// placeholder hint when empty.
func (f *textField) view(focused bool) string {
	var body string
	switch {
	case focused:
		body = valueStyle.Render(f.value) + accentStyle.Render("▎")
	case f.value == "":
		body = dimStyle.Render("(empty)")
	default:
		body = labelStyle.Render(f.value)
	}
	return "  " + body
}

// ---------------------------------------------------------------------------
// textareaField: multi-line free-text input (description, use-case, per-harness
// scripts). Enter inserts a newline (the authoring form submits with ctrl+s
// ONLY, so enter is free for line breaks here), backspace deletes across lines.
// ---------------------------------------------------------------------------

type textareaField struct {
	prompt string
	hint   string
	value  string
	set    func(string)
}

func (f *textareaField) title() string          { return f.prompt }
func (f *textareaField) focusable() bool        { return true }
func (f *textareaField) enter(*profile.Profile) {}
func (f *textareaField) apply(*profile.Profile) {
	if f.set != nil {
		f.set(f.value)
	}
}

func (f *textareaField) help() string {
	if f.hint != "" {
		return f.hint
	}
	return "type · enter newline · backspace deletes"
}

func (f *textareaField) update(msg tea.KeyPressMsg) fieldStatus {
	if msg.Code == tea.KeyBackspace {
		if r := []rune(f.value); len(r) > 0 {
			f.value = string(r[:len(r)-1])
		}
		return stayField
	}
	if msg.Code == tea.KeyEnter || keyName(msg) == "enter" {
		f.value += "\n"
		return stayField
	}
	if msg.Text != "" {
		f.value += msg.Text
	}
	return stayField
}

func (f *textareaField) view(focused bool) string {
	if f.value == "" {
		if focused {
			return "  " + accentStyle.Render("▎")
		}
		return "  " + dimStyle.Render("(empty)")
	}
	lines := strings.Split(f.value, "\n")
	styled := make([]string, len(lines))
	for i, ln := range lines {
		if focused {
			styled[i] = "  " + valueStyle.Render(ln)
		} else {
			styled[i] = "  " + labelStyle.Render(ln)
		}
	}
	if focused {
		styled[len(styled)-1] += accentStyle.Render("▎")
	}
	return strings.Join(styled, "\n")
}
