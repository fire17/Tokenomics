package tui

import (
	"fmt"
	"io"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"tokenomics/internal/core/profile"
	"tokenomics/internal/core/snapshot"
)

// Candidate lists for steps where nothing was auto-detected (a genuine first
// run with no usage yet). When usage exists, the model/effort steps are driven
// by the core-ranked daily drivers instead (VAL-QA-RANK-001).
var (
	defaultModels    = []string{"claude-opus-4-8", "claude-sonnet-4-6", "claude-haiku-4-5", "gpt-5.5"}
	defaultEfforts   = []string{"low", "medium", "high"}
	frequencyOptions = []string{"daily", "weekly", "monthly", "rarely", "never"}
	authModeOptions  = []string{"oauth", "api"}
	claudePlanNames  = []string{"Pro", "Max 5x", "Max 20x", "Team", "Enterprise", "Free"}
	codexPlanNames   = []string{"Plus", "Pro", "Business", "Free"}
	genericPlanNames = []string{"Pro", "Team", "Enterprise", "Free"}
)

// SaveFunc persists a completed profile and returns the absolute path written.
// It is injected so the questionnaire stays hermetic under tests (temp path) and
// writes only through the core safeio guard in production.
type SaveFunc func(p profile.Profile) (string, error)

// Questionnaire is the first-run setup model. It renders ALL of its keyboard
// widgets stacked on ONE inline screen; the user fills them in any order (tab /
// shift+tab moves focus between them) and submits them all together. Answers are
// accumulated live into one profile and persisted via SaveFunc on submit. It is a
// bubbletea model driven both by teatest (logic proof) and a real PTY
// (real-surface proof), per the tui-evidence skill.
type Questionnaire struct {
	snap   snapshot.Snapshot
	fields []field
	// focus indexes the currently-focused field, or len(fields) for the Submit
	// button (the last focus stop). Non-focusable rows (read-only notes) are
	// skipped by tab/shift+tab.
	focus  int
	result profile.Profile
	save   SaveFunc

	width  int
	height int

	savedPath string
	saveErr   error
	done      bool
	aborted   bool
}

// NewQuestionnaire builds the questionnaire for a snapshot. save persists the
// answers; it must be non-nil. Detected per-harness auth/plan are seeded up
// front so they persist even when no manual question is needed (AUTH-001).
func NewQuestionnaire(snap snapshot.Snapshot, save SaveFunc) Questionnaire {
	q := Questionnaire{snap: snap, save: save}
	q.seedDetectedHarnesses()
	q.fields = q.buildFields()
	q.focus = q.firstFocusable()
	// Prime the live profile + conditional prompts from the initial (default)
	// selections so the form is coherent before the first keypress (COND-001).
	q.refresh()
	return q
}

// Init performs no I/O.
func (m Questionnaire) Init() tea.Cmd { return nil }

// Update drives the single-screen form:
//   - esc / ctrl+c   → cancel (abort, no save)
//   - enter / ctrl+s → submit ALL answers and quit
//   - tab / shift+tab → move focus between fields (skipping read-only notes)
//   - any other key   → delegated to the focused field (its cursor/selection);
//     its advance/back return is ignored — focus is tab-driven only.
//
// After every field key the form re-accumulates all answers so the live profile
// and any conditional prompts (COND-001) reflect the current selections.
func (m Questionnaire) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil

	case tea.KeyPressMsg:
		if m.done {
			return m, nil
		}
		// Cancel: esc or ctrl+c, from anywhere (preserves abort semantics).
		if msg.String() == "ctrl+c" || keyName(msg) == "esc" {
			m.aborted = true
			m.done = true
			return m, tea.Quit
		}
		// Submit: ctrl+s globally, or enter (also fires when the Submit button is
		// focused). enter is freed for this since fields need no per-field accept.
		if msg.String() == "ctrl+s" || keyName(msg) == "enter" {
			return m.finish()
		}
		// Focus navigation: tab forward, shift+tab back (skipping note rows).
		if msg.Code == tea.KeyTab {
			if msg.Mod == tea.ModShift {
				m.focusPrev()
			} else {
				m.focusNext()
			}
			return m, nil
		}
		// Otherwise the focused field handles the key (arrows/space/j/k/...).
		if m.focus >= 0 && m.focus < len(m.fields) {
			m.fields[m.focus].update(msg)
			m.refresh() // keep the live profile + conditional prompts current
		}
	}
	return m, nil
}

// refresh re-accumulates every field's current answer into the profile, in field
// order, re-running each field's enter hook first so conditional prompts recompute
// from prior answers (COND-001). Every apply overwrites (never appends duplicates)
// so this is idempotent and safe to call on every keypress and at submit.
func (m *Questionnaire) refresh() {
	for _, f := range m.fields {
		f.enter(&m.result)
		f.apply(&m.result)
	}
}

// firstFocusable returns the index of the first field focus may land on, or the
// Submit-button index (len(fields)) if there are no focusable fields.
func (m *Questionnaire) firstFocusable() int {
	for i, f := range m.fields {
		if f.focusable() {
			return i
		}
	}
	return len(m.fields)
}

// focusNext / focusPrev move focus to the next/previous focusable stop, wrapping
// around. len(fields) is the Submit button, always a valid stop.
func (m *Questionnaire) focusNext() { m.focus = m.focusStep(+1) }
func (m *Questionnaire) focusPrev() { m.focus = m.focusStep(-1) }

func (m *Questionnaire) focusStep(dir int) int {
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

// finish records every field's answer (submit semantics), persists the profile,
// and quits.
func (m Questionnaire) finish() (tea.Model, tea.Cmd) {
	m.refresh()
	if m.save != nil {
		path, err := m.save(m.result)
		m.savedPath, m.saveErr = path, err
	}
	m.done = true
	return m, tea.Quit
}

// View renders the current step (or the completion note). The questionnaire runs
// inline (no alt-screen) — it is a pre-dashboard wizard, not the dual-mode
// dashboard.
func (m Questionnaire) View() tea.View {
	var content string
	switch {
	case m.done:
		content = m.doneView()
	case len(m.fields) == 0:
		content = dimStyle.Render("nothing to configure")
	default:
		content = m.stepView()
	}
	v := tea.NewView(content)
	v.AltScreen = false
	return v
}

// stepView renders every field stacked on ONE screen, the focused one accented
// and the rest dimmed, with a Submit button and a global key-hint footer. Field
// blocks are packed with no blank separators so the whole form fits a short
// (~40-row) terminal without the top scrolling off; the accent/dim titles give
// the visual grouping instead.
func (m Questionnaire) stepView() string {
	parts := []string{
		headerStyle.Render("Tokenomics · first-run setup"),
		subtitleStyle.Render("tab / shift+tab to move · fill in any order, then Submit"),
	}
	for i, f := range m.fields {
		parts = append(parts, m.fieldBlock(f, i == m.focus))
	}
	parts = append(
		parts,
		m.submitBlock(m.focus == len(m.fields)),
		footerStyle.Render(m.footerHint()),
	)
	return lipgloss.JoinVertical(lipgloss.Left, parts...)
}

// fieldBlock renders one field's title + body. A focusable field that holds focus
// gets an accent marker + title; everything else is dimmed.
func (m Questionnaire) fieldBlock(f field, focused bool) string {
	live := focused && f.focusable()
	marker, title := "  ", dimStyle.Render(f.title())
	if live {
		marker, title = accentStyle.Render("▸ "), panelTitleStyle.Render(f.title())
	}
	return lipgloss.JoinVertical(lipgloss.Left, marker+title, f.view(live))
}

// submitBlock renders the Submit affordance at the bottom, accented when focused.
func (m Questionnaire) submitBlock(focused bool) string {
	if focused {
		return accentStyle.Render("▸ [ Submit ]")
	}
	return "  " + dimStyle.Render("[ Submit ]")
}

// footerHint shows the global keys plus the focused field's own hint.
func (m Questionnaire) footerHint() string {
	base := "tab/shift+tab move · enter or ctrl+s submit · esc cancel"
	if m.focus >= 0 && m.focus < len(m.fields) {
		if h := m.fields[m.focus].help(); h != "" {
			return h + "   ·   " + base
		}
	}
	return base
}

func (m Questionnaire) doneView() string {
	switch {
	case m.aborted:
		return dimStyle.Render("setup canceled — no profile saved")
	case m.saveErr != nil:
		return warnStyle.Render("could not save profile: " + m.saveErr.Error())
	default:
		return okStyle.Render("✓ profile saved") + "  " + dimStyle.Render(m.savedPath)
	}
}

// Result returns the accumulated answers (whatever was collected so far).
func (m Questionnaire) Result() profile.Profile { return m.result }

// SavedPath returns where the profile was written (empty if not saved/aborted).
func (m Questionnaire) SavedPath() string { return m.savedPath }

// Aborted reports whether the user canceled before completing.
func (m Questionnaire) Aborted() bool { return m.aborted }

// ---------------------------------------------------------------------------
// Field construction from the snapshot.
// ---------------------------------------------------------------------------

// seedDetectedHarnesses pre-fills the profile with each harness's auto-detected
// auth mode + plan (or "unknown"), marked as detected. Manual steps later
// overwrite the unknown ones (AUTH-001).
func (m *Questionnaire) seedDetectedHarnesses() {
	for _, h := range m.snap.Harnesses {
		m.result.Harnesses = append(m.result.Harnesses, profile.HarnessAuth{
			Name:     h.Name,
			AuthMode: orUnknown(h.AuthMode),
			Plan:     orUnknown(h.Plan),
			Source:   profile.SourceDetected,
		})
	}
}

func (m *Questionnaire) buildFields() []field {
	var fields []field

	// SELECT-001 + RANK-001: baseline model, single-selected from the
	// core-ranked daily-driver models (order owned by the core).
	fields = append(fields, &selectField{
		prompt:  "Which model is your usual baseline?",
		options: rankedOptions(m.snap.DailyDrivers.Models, defaultModels),
		set:     func(p *profile.Profile, v string) { p.BaselineModel = v },
	})

	// SELECT-001: baseline effort level, from the core-ranked effort drivers.
	fields = append(fields, &selectField{
		prompt:  "Which effort level do you usually run at?",
		options: rankedOptions(m.snap.DailyDrivers.Efforts, defaultEfforts),
		set:     func(p *profile.Profile, v string) { p.BaselineEffort = v },
	})

	// REORDER-001: preferred stack — multi-select + reorder into priority order.
	fields = append(fields, &reorderField{
		prompt: "Pick your preferred stack, then reorder by priority",
		items:  reorderItemsFrom(m.snap.DailyDrivers.Models, defaultModels),
		set:    func(p *profile.Profile, ordered []string) { p.PreferredStack = ordered },
	})

	// COND-001 setup: primary daily driver (which harness you reach for first).
	fields = append(fields, &selectField{
		prompt:  "Which is your primary daily driver?",
		options: harnessOptions(m.snap),
		set:     func(p *profile.Profile, v string) { p.PrimaryDriver = v },
	})

	// COND-001: conditional cross-question. onEnter picks the OTHER harness from
	// the just-chosen primary and rewrites the prompt; set() records both the
	// target harness and the frequency.
	cross := &selectField{
		prompt:  "How often do you use the other harness?",
		options: stringOptions(frequencyOptions),
	}
	cross.onEnter = func(f *selectField, p *profile.Profile) {
		other := otherHarness(m.snap, p.PrimaryDriver)
		f.prompt = fmt.Sprintf("How often do you use %s?", displayHarness(other))
	}
	cross.set = func(p *profile.Profile, v string) {
		p.CrossHarness = otherHarness(m.snap, p.PrimaryDriver)
		p.CrossFrequency = v
	}
	fields = append(fields, cross)

	// AUTH-001: surface detected auth/plan per harness (always shown).
	fields = append(fields, &noteField{
		prompt: "Detected auth & plan",
		body:   authReviewBody(m.snap),
	})

	// AUTH-001: for any value detection could not resolve, ask manually and mark
	// the answer as manual so it is distinguishable from a detected value.
	for _, h := range m.snap.Harnesses {
		name := h.Name
		if h.Plan == "" {
			fields = append(fields, &selectField{
				prompt:  fmt.Sprintf("%s plan was not auto-detected — select it", displayHarness(name)),
				options: stringOptions(planNamesFor(name)),
				set:     func(p *profile.Profile, v string) { setHarnessPlan(p, name, v) },
			})
		}
		if h.AuthMode == "" {
			fields = append(fields, &selectField{
				prompt:  fmt.Sprintf("%s auth mode was not auto-detected — select it", displayHarness(name)),
				options: stringOptions(authModeOptions),
				set:     func(p *profile.Profile, v string) { setHarnessAuth(p, name, v) },
			})
		}
	}

	return fields
}

// ---------------------------------------------------------------------------
// Helpers.
// ---------------------------------------------------------------------------

// rankedOptions turns the core-ranked drivers into select options, labelling
// each with its rank + token volume so the questionnaire visibly surfaces the
// core order (RANK-001). Falls back to a static candidate list when nothing was
// detected (a fresh machine).
func rankedOptions(drivers []snapshot.RankedDriver, fallback []string) []option {
	if len(drivers) == 0 {
		return stringOptions(fallback)
	}
	opts := make([]option, 0, len(drivers))
	for _, d := range drivers {
		opts = append(opts, option{
			value: d.Key,
			label: fmt.Sprintf("%d. %-22s %s", d.Rank, d.Key, fmtTokens(d.TotalTokens)),
		})
	}
	return opts
}

// reorderItemsFrom builds the preferred-stack candidates from the ranked models
// (or the fallback list), all initially unselected.
func reorderItemsFrom(drivers []snapshot.RankedDriver, fallback []string) []reorderItem {
	values := fallback
	if len(drivers) > 0 {
		values = make([]string, 0, len(drivers))
		for _, d := range drivers {
			values = append(values, d.Key)
		}
	}
	items := make([]reorderItem, 0, len(values))
	for _, v := range values {
		items = append(items, reorderItem{value: v})
	}
	return items
}

func stringOptions(values []string) []option {
	opts := make([]option, 0, len(values))
	for _, v := range values {
		opts = append(opts, option{value: v, label: v})
	}
	return opts
}

// harnessOptions lists the harnesses the user can name as primary. It always
// offers claude and codex so both COND-001 branches are reachable, appending any
// other harness the snapshot carries.
func harnessOptions(s snapshot.Snapshot) []option {
	seen := map[string]bool{}
	var opts []option
	add := func(name string) {
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		opts = append(opts, option{value: name, label: displayHarness(name)})
	}
	add("claude")
	add("codex")
	for _, h := range s.Harnesses {
		add(h.Name)
	}
	return opts
}

// otherHarness returns the harness that is NOT the primary — the target of the
// conditional cross-question (COND-001).
func otherHarness(s snapshot.Snapshot, primary string) string {
	for _, h := range s.Harnesses {
		if !strings.EqualFold(h.Name, primary) {
			return h.Name
		}
	}
	if strings.EqualFold(primary, "claude") {
		return "codex"
	}
	return "claude"
}

// authReviewBody renders the per-harness detected auth + plan summary shown in
// the review step, marking values detection could not resolve as "will ask".
func authReviewBody(s snapshot.Snapshot) string {
	if len(s.Harnesses) == 0 {
		return dimStyle.Render("no AI harnesses detected on this machine")
	}
	var b strings.Builder
	for _, h := range s.Harnesses {
		auth, plan := h.AuthMode, h.Plan
		note := ""
		if auth == "" || plan == "" {
			note = warnStyle.Render("  (will ask below)")
		}
		fmt.Fprintf(&b, "%s  auth %s · plan %s%s\n",
			valueStyle.Render(fmt.Sprintf("%-8s", displayHarness(h.Name))),
			authValueStyle(auth), authValueStyle(plan), note)
	}
	return strings.TrimRight(b.String(), "\n")
}

// authValueStyle renders a detected value, or a dim "unknown" for a blank one.
func authValueStyle(v string) string {
	if v == "" {
		return dimStyle.Render("unknown")
	}
	return okStyle.Render(v)
}

func setHarnessPlan(p *profile.Profile, name, plan string) {
	for i := range p.Harnesses {
		if p.Harnesses[i].Name == name {
			p.Harnesses[i].Plan = plan
			p.Harnesses[i].Source = profile.SourceManual
			return
		}
	}
	p.Harnesses = append(p.Harnesses, profile.HarnessAuth{Name: name, Plan: plan, AuthMode: "unknown", Source: profile.SourceManual})
}

func setHarnessAuth(p *profile.Profile, name, auth string) {
	for i := range p.Harnesses {
		if p.Harnesses[i].Name == name {
			p.Harnesses[i].AuthMode = auth
			p.Harnesses[i].Source = profile.SourceManual
			return
		}
	}
	p.Harnesses = append(p.Harnesses, profile.HarnessAuth{Name: name, AuthMode: auth, Plan: "unknown", Source: profile.SourceManual})
}

func planNamesFor(name string) []string {
	switch strings.ToLower(name) {
	case "claude":
		return claudePlanNames
	case "codex":
		return codexPlanNames
	default:
		return genericPlanNames
	}
}

func displayHarness(name string) string {
	switch strings.ToLower(name) {
	case "claude":
		return "Claude"
	case "codex":
		return "Codex"
	case "":
		return "the other harness"
	default:
		return strings.ToUpper(name[:1]) + name[1:]
	}
}

func orUnknown(v string) string {
	if v == "" {
		return "unknown"
	}
	return v
}

// ---------------------------------------------------------------------------
// Runner + first-run policy.
// ---------------------------------------------------------------------------

// QuestionnaireResult is the outcome of a completed run.
type QuestionnaireResult struct {
	Profile   profile.Profile
	SavedPath string
	Aborted   bool
}

// RunQuestionnaire drives the questionnaire to completion on the given I/O,
// persisting via save, and returns the outcome.
func RunQuestionnaire(s snapshot.Snapshot, save SaveFunc, in io.Reader, out io.Writer) (QuestionnaireResult, error) {
	m := NewQuestionnaire(s, save)
	var opts []tea.ProgramOption
	if in != nil {
		opts = append(opts, tea.WithInput(in))
	}
	if out != nil {
		opts = append(opts, tea.WithOutput(out))
	}
	final, err := tea.NewProgram(m, opts...).Run()
	if err != nil {
		return QuestionnaireResult{}, err
	}
	q := final.(Questionnaire)
	return QuestionnaireResult{Profile: q.result, SavedPath: q.savedPath, Aborted: q.aborted}, q.saveErr
}
