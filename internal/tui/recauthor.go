package tui

import (
	"io"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"tokenomics/internal/core/profile"
	"tokenomics/internal/core/registry"
)

// RecAuthor is the LOCAL RECOMMENDATION AUTHORING form: a near-clone of the
// first-run Questionnaire that REUSES the same single-screen stacked-form idiom
// (a `field` per row, tab/shift+tab focus, widgets writing into a shared draft
// via set closures — see qwidgets.go). A dev fills in a full new recommendation
// and on submit it is built into a registry.Recommendation, validated, and
// persisted through the injected AuthorSaveFunc (the safeio-guarded usercatalog
// store). It runs inline (no alt-screen) and off the render path, per doctrine.
//
// It differs from the Questionnaire in ONE deliberate way: submit is ctrl+s
// ONLY (not enter), so enter is free to insert newlines in the multi-line
// textareaFields (description / use-case / per-harness scripts).
//
// The draft is a POINTER so the widget set closures (captured once at build
// time) keep writing into the same draft across bubbletea's value-copies of the
// model; the widgets themselves are pointer types for the same reason.
type RecAuthor struct {
	draft  *recDraft
	fields []field
	focus  int
	save   AuthorSaveFunc

	width  int
	height int

	savedPath     string
	validationErr error
	saveErr       error
	done          bool
	aborted       bool
}

// AuthorSaveFunc persists an authored recommendation and returns the absolute
// path written. It is injected so the form stays hermetic under tests (temp
// path) and writes only through the core safeio/usercatalog guard in production.
type AuthorSaveFunc func(rec registry.Recommendation) (string, error)

// authorHarnesses is the per-harness setup block order — the existing harness-id
// vocabulary (providers.DefaultHarnesses / displayHarness).
var authorHarnesses = []string{"claude", "codex"}

// authorCategories is the category choice list for an authored rec.
var authorCategories = []string{"method", "skill", "super-tool", "extended", "authored"}

// recDraft accumulates the raw (string) answers before they are parsed and
// assembled into a registry.Recommendation on submit.
type recDraft struct {
	name        string
	url         string
	mult        string
	rangeMode   string // "no" | "yes"
	multMin     string
	multMax     string
	description string
	useCase     string
	category    string
	confidence  string
	setups      map[string]*harnessDraft
}

// harnessDraft is one harness's raw setup answers.
type harnessDraft struct {
	install  string
	prep     string
	activate string
	skills   string // comma-separated
}

// NewRecAuthor builds the authoring form. save persists the result; it may be
// nil under tests that only exercise the draft/build.
func NewRecAuthor(save AuthorSaveFunc) RecAuthor {
	d := &recDraft{setups: map[string]*harnessDraft{}}
	m := RecAuthor{draft: d, save: save}
	m.fields = m.buildFields()
	m.focus = 0
	return m
}

// buildFields lays out the authoring rows in field order (name → URL →
// multiplier → range? → min/max → description → use-case → category →
// confidence → per-harness setup blocks). Every set closure captures the shared
// draft pointer, so the same select/text/textarea widgets slot into the reused
// field machinery. Min/max are always shown (labeled optional); Validate is the
// gate that enforces range consistency when range = yes.
func (m *RecAuthor) buildFields() []field {
	d := m.draft
	var fs []field

	fs = append(fs, &textField{prompt: "Recommendation name", hint: "the title; its slug becomes the id", set: func(v string) { d.name = v }})
	fs = append(fs, &textField{prompt: "Home / docs URL (optional)", set: func(v string) { d.url = v }})
	fs = append(fs, &textField{prompt: "Tokenomics multiplier — point value (e.g. 1.3)", hint: "the value used for display AND compounding", set: func(v string) { d.mult = v }})

	fs = append(fs, &selectField{
		prompt:  "Is the multiplier a range?",
		options: []option{{value: "no", label: "no"}, {value: "yes", label: "yes"}},
		set:     func(_ *profile.Profile, v string) { d.rangeMode = v },
	})
	fs = append(fs, &textField{prompt: "Multiplier min (only if range = yes)", set: func(v string) { d.multMin = v }})
	fs = append(fs, &textField{prompt: "Multiplier max (only if range = yes)", set: func(v string) { d.multMax = v }})

	fs = append(fs, &textareaField{prompt: "Description — what it is (required)", set: func(v string) { d.description = v }})
	fs = append(fs, &textareaField{prompt: "Use case — when to reach for it", set: func(v string) { d.useCase = v }})

	fs = append(fs, &selectField{
		prompt:  "Category",
		options: stringOptions(authorCategories),
		set:     func(_ *profile.Profile, v string) { d.category = v },
	})
	fs = append(fs, &selectField{
		prompt:  "Confidence (authored estimates default low)",
		options: stringOptions([]string{"low", "medium", "high"}),
		set:     func(_ *profile.Profile, v string) { d.confidence = v },
	})

	for _, h := range authorHarnesses {
		hd := &harnessDraft{}
		d.setups[h] = hd
		label := displayHarness(h)
		fs = append(fs, &textareaField{prompt: label + " — install script (stored as text, NOT run)", set: func(v string) { hd.install = v }})
		fs = append(fs, &textareaField{prompt: label + " — prep script (stored as text, NOT run)", set: func(v string) { hd.prep = v }})
		fs = append(fs, &textareaField{prompt: label + " — activate script (stored as text, NOT run)", set: func(v string) { hd.activate = v }})
		fs = append(fs, &textField{prompt: label + " — skills (comma-separated)", set: func(v string) { hd.skills = v }})
	}
	return fs
}

// Init performs no I/O.
func (m RecAuthor) Init() tea.Cmd { return nil }

// Update drives the standalone (bubbletea program) form: it delegates to the
// shared handleKey and quits when the form finishes (submitted or canceled).
func (m RecAuthor) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil
	case tea.KeyPressMsg:
		if (&m).handleKey(msg) {
			return m, tea.Quit
		}
		return m, nil
	}
	return m, nil
}

// handleKey applies one keypress to the form and reports whether the form is now
// finished (done or aborted). It is shared by the standalone Update and the
// embedded (in-TUI) path so both behave identically. esc / ctrl+c cancel; ctrl+s
// submits (staying open on a validation/save error); tab / shift+tab move focus;
// every other key is delegated to the focused field.
func (m *RecAuthor) handleKey(msg tea.KeyPressMsg) bool {
	if m.done {
		return true
	}
	if msg.String() == "ctrl+c" || keyName(msg) == "esc" {
		m.aborted = true
		m.done = true
		return true
	}
	if msg.String() == "ctrl+s" {
		m.finish()
		return m.done
	}
	if msg.Code == tea.KeyTab {
		if msg.Mod == tea.ModShift {
			m.focusPrev()
		} else {
			m.focusNext()
		}
		return false
	}
	if m.focus >= 0 && m.focus < len(m.fields) {
		m.fields[m.focus].update(msg)
		// Editing may have cleared/changed a validation error's cause; drop the stale
		// message so the user isn't shown an error for input they've since fixed.
		m.validationErr, m.saveErr = nil, nil
	}
	return false
}

// finish builds the draft into a recommendation, validates it, and (on success)
// persists it via the injected save func. On a validation or save failure it
// records the error and keeps the form open (done stays false) so the message is
// rendered inline and the user can fix the input.
func (m *RecAuthor) finish() {
	m.refresh()
	rec := m.buildRec()
	rec.NormalizeAuthored()
	if err := rec.Validate(); err != nil {
		m.validationErr = err
		return
	}
	if m.save != nil {
		path, err := m.save(rec)
		if err != nil {
			m.saveErr = err
			return
		}
		m.savedPath = path
	}
	m.done = true
}

// refresh re-accumulates every field's current answer into the draft (via the
// set closures). apply overwrites, so it is idempotent and safe to call on every
// keypress and at submit.
func (m *RecAuthor) refresh() {
	var dummy profile.Profile // the set closures capture the draft and ignore this
	for _, f := range m.fields {
		f.enter(&dummy)
		f.apply(&dummy)
	}
}

// buildRec assembles the raw draft into a registry.Recommendation: the Title's
// slug becomes the ID, Source is "authored", the multiplier point value drives
// EffectiveMultiplier (the band is carried only when range = yes), the skills CSV
// is split, and the per-harness Setup map is assembled from any non-empty block.
func (m *RecAuthor) buildRec() registry.Recommendation {
	m.refresh()
	d := m.draft
	rec := registry.Recommendation{
		Title:               strings.TrimSpace(d.name),
		Category:            d.category,
		Description:         strings.TrimSpace(d.description),
		UseCase:             strings.TrimSpace(d.useCase),
		URL:                 strings.TrimSpace(d.url),
		EffectiveMultiplier: parseMult(d.mult),
		Confidence:          d.confidence,
		Source:              "authored",
		ActionOptions: []string{
			"View details",
			"Install, prep & enable (mock)",
			"Mark as active (mock)",
		},
	}
	rec.ID = registry.Slugify(rec.Title)
	if d.rangeMode == "yes" {
		rec.MultiplierMin = parseMult(d.multMin)
		rec.MultiplierMax = parseMult(d.multMax)
	}
	setup := map[string]registry.HarnessSetup{}
	for id, h := range d.setups {
		hs := registry.HarnessSetup{
			Install:  strings.TrimSpace(h.install),
			Prep:     strings.TrimSpace(h.prep),
			Activate: strings.TrimSpace(h.activate),
			Skills:   splitCSV(h.skills),
		}
		if hs.Install != "" || hs.Prep != "" || hs.Activate != "" || len(hs.Skills) > 0 {
			setup[id] = hs
		}
	}
	if len(setup) > 0 {
		rec.Setup = setup
	}
	return rec
}

// focusNext / focusPrev move focus to the next/previous focusable stop, wrapping;
// len(fields) is the Submit button (always a valid stop).
func (m *RecAuthor) focusNext() { m.focus = m.focusStep(+1) }
func (m *RecAuthor) focusPrev() { m.focus = m.focusStep(-1) }

func (m *RecAuthor) focusStep(dir int) int {
	total := len(m.fields) + 1 // fields + Submit
	i := m.focus
	for k := 0; k < total; k++ {
		i = (i + dir + total) % total
		if i == len(m.fields) || m.fields[i].focusable() {
			return i
		}
	}
	return m.focus
}

// View renders the form inline (no alt-screen) for the standalone runner.
func (m RecAuthor) View() tea.View {
	var content string
	if m.done {
		content = m.doneView()
	} else {
		content = m.bodyView()
	}
	v := tea.NewView(content)
	v.AltScreen = false
	return v
}

// bodyView renders every field stacked on ONE screen (focused one accented), the
// Submit button, any inline validation/save error, and a key-hint footer. It is
// reused by the embedded in-TUI authoring view.
func (m RecAuthor) bodyView() string {
	parts := []string{
		headerStyle.Render("Tokenomics · author a recommendation"),
		subtitleStyle.Render("tab / shift+tab to move · enter adds a newline · ctrl+s saves · esc cancels"),
	}
	for i, f := range m.fields {
		parts = append(parts, m.fieldBlock(f, i == m.focus))
	}
	if m.focus == len(m.fields) {
		parts = append(parts, accentStyle.Render("▸ [ Save recommendation ]"))
	} else {
		parts = append(parts, "  "+dimStyle.Render("[ Save recommendation ]"))
	}
	if m.validationErr != nil {
		parts = append(parts, warnStyle.Render("cannot save: "+m.validationErr.Error()))
	} else if m.saveErr != nil {
		parts = append(parts, warnStyle.Render("could not save: "+m.saveErr.Error()))
	}
	parts = append(parts, footerStyle.Render("tab/shift+tab move · ctrl+s save · esc cancel"))
	return lipgloss.JoinVertical(lipgloss.Left, parts...)
}

// fieldBlock renders one field's title + body (accent when focused, dim else).
func (m RecAuthor) fieldBlock(f field, focused bool) string {
	live := focused && f.focusable()
	marker, title := "  ", dimStyle.Render(f.title())
	if live {
		marker, title = accentStyle.Render("▸ "), panelTitleStyle.Render(f.title())
	}
	return lipgloss.JoinVertical(lipgloss.Left, marker+title, f.view(live))
}

func (m RecAuthor) doneView() string {
	switch {
	case m.aborted:
		return dimStyle.Render("authoring canceled — nothing saved")
	case m.saveErr != nil:
		return warnStyle.Render("could not save recommendation: " + m.saveErr.Error())
	default:
		return okStyle.Render("✓ recommendation saved") + "  " + dimStyle.Render(m.savedPath)
	}
}

// SavedPath returns where the authored rec was written (empty if not saved).
func (m RecAuthor) SavedPath() string { return m.savedPath }

// Aborted reports whether the user canceled before saving.
func (m RecAuthor) Aborted() bool { return m.aborted }

// parseMult parses a multiplier string to a float, returning 0 on any parse
// failure so Validate rejects it with an honest "must be > 0" message.
func parseMult(s string) float64 {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return 0
	}
	return v
}

// splitCSV splits a comma-separated list into trimmed, non-empty items (nil when
// none), used for the per-harness skills list.
func splitCSV(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// RunRecAuthor drives the authoring form to completion on the given I/O,
// persisting via save, mirroring RunQuestionnaire (inline, no alt-screen).
func RunRecAuthor(save AuthorSaveFunc, in io.Reader, out io.Writer) (RecAuthor, error) {
	m := NewRecAuthor(save)
	var opts []tea.ProgramOption
	if in != nil {
		opts = append(opts, tea.WithInput(in))
	}
	if out != nil {
		opts = append(opts, tea.WithOutput(out))
	}
	final, err := tea.NewProgram(m, opts...).Run()
	if err != nil {
		return RecAuthor{}, err
	}
	return final.(RecAuthor), nil
}
