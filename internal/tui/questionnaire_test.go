package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	teatest "github.com/charmbracelet/x/exp/teatest/v2"

	"tokenomics/internal/core/profile"
	"tokenomics/internal/core/snapshot"
)

// Keys used to drive the single-screen questionnaire programmatically
// (tui-evidence method 1). Focus moves with tab/shift+tab; the focused field
// handles its own arrows/space; enter or ctrl+s submits; esc/ctrl+c cancels.
var (
	kEnter     = tea.KeyPressMsg{Code: tea.KeyEnter}
	kDown      = tea.KeyPressMsg{Code: tea.KeyDown}
	kSpace     = tea.KeyPressMsg{Code: tea.KeySpace}
	kShiftUp   = tea.KeyPressMsg{Code: tea.KeyUp, Mod: tea.ModShift}
	kShiftDown = tea.KeyPressMsg{Code: tea.KeyDown, Mod: tea.ModShift}
	kTab       = tea.KeyPressMsg{Code: tea.KeyTab}
	kShiftTab  = tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
	kEsc       = tea.KeyPressMsg{Code: tea.KeyEsc}
	kCtrlC     = tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	kCtrlS     = tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl}
)

var testTime = time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)

// questSnapshot is a deterministic fixture: a DELIBERATELY non-alphabetical
// core ranking (opus > gpt > haiku), one fully-detected harness (claude:
// oauth/Max 20x) and one with unknown auth+plan (codex) so both the detected
// and the manual-fallback AUTH-001 paths are exercised.
func questSnapshot() snapshot.Snapshot {
	return snapshot.Snapshot{
		SchemaVersion: "1",
		Harnesses: []snapshot.HarnessUsage{
			{Name: "claude", Present: true, AuthMode: "oauth", Plan: "Max 20x"},
			{Name: "codex", Present: true}, // AuthMode/Plan empty → unknown → manual
		},
		DailyDrivers: snapshot.DailyDrivers{
			Models: []snapshot.RankedDriver{
				{Key: "claude-opus-4-8", TotalTokens: 500_000_000, Rank: 1},
				{Key: "gpt-5.5", TotalTokens: 300_000_000, Rank: 2},
				{Key: "claude-haiku-4-5", TotalTokens: 100_000_000, Rank: 3},
			},
			Efforts: []snapshot.RankedDriver{
				{Key: "high", TotalTokens: 400_000_000, Rank: 1},
				{Key: "medium", TotalTokens: 200_000_000, Rank: 2},
				{Key: "low", TotalTokens: 50_000_000, Rank: 3},
			},
		},
	}
}

// tempSave returns a SaveFunc that persists through the real core profile path
// under a temp $XDG_CONFIG_HOME, plus a getter to reload what was written.
func tempSave(t *testing.T) SaveFunc {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	return func(p profile.Profile) (string, error) { return profile.Save(p, testTime) }
}

// drive feeds messages through the model synchronously (deterministic, no
// goroutines) and returns the resulting model — a valid form of tui-evidence
// method 1 (send KeyMsgs, assert state).
func drive(m Questionnaire, msgs ...tea.Msg) Questionnaire {
	var model tea.Model = m
	for _, msg := range msgs {
		model, _ = model.Update(msg)
	}
	return model.(Questionnaire)
}

// plainView renders the model's single screen and strips ANSI for assertions.
func plainView(m Questionnaire) string { return ansi.Strip(m.View().Content) }

// idxOf returns the byte index of sub in s, or -1.
func idxOf(s, sub string) int { return strings.Index(s, sub) }

func harnessByName(hs []profile.HarnessAuth, name string) profile.HarnessAuth {
	for _, h := range hs {
		if h.Name == name {
			return h
		}
	}
	return profile.HarnessAuth{}
}

// crossFieldTitle returns the title of the conditional cross-harness field so a
// test can assert its LIVE prompt (COND-001). It is the field whose prompt asks
// "How often do you use ...".
func crossFieldTitle(m Questionnaire) string {
	for _, f := range m.fields {
		if strings.Contains(f.title(), "How often do you use") {
			return f.title()
		}
	}
	return ""
}

// ---------------------------------------------------------------------------
// Single-screen layout — ALL fields render on ONE window at once, with the
// core-ranked drivers surfaced in order (VAL-QA-RANK-001) and a Submit button.
// ---------------------------------------------------------------------------

func TestQuestionnaire_SingleScreen_ShowsAllFieldsAndRanking(t *testing.T) {
	m := NewQuestionnaire(questSnapshot(), tempSave(t))
	view := plainView(m)
	t.Logf("single-screen View():\n%s", view) // rendered sample (evidence)

	// Every field's prompt appears on the SAME frame — proving one screen, not a
	// one-question-at-a-time wizard.
	for _, prompt := range []string{
		"Which model is your usual baseline?",
		"Which effort level do you usually run at?",
		"Pick your preferred stack, then reorder by priority",
		"Which is your primary daily driver?",
		"How often do you use Codex?", // COND-001 live default (primary=claude)
		"Detected auth & plan",
	} {
		if !strings.Contains(view, prompt) {
			t.Errorf("single screen missing prompt %q:\n%s", prompt, view)
		}
	}

	// A Submit affordance is present at the bottom.
	if !strings.Contains(view, "Submit") {
		t.Errorf("no Submit affordance on the form:\n%s", view)
	}

	// The baseline-model options appear in the INJECTED core order (opus > gpt >
	// haiku) — NOT alphabetical — proving the questionnaire surfaces the core
	// ranking verbatim, with rank labels.
	opus, gpt, haiku := idxOf(view, "claude-opus-4-8"), idxOf(view, "gpt-5.5"), idxOf(view, "claude-haiku-4-5")
	if !(opus >= 0 && opus < gpt && gpt < haiku) {
		t.Fatalf("ranked order not surfaced: opus=%d gpt=%d haiku=%d\n%s", opus, gpt, haiku, view)
	}
	if !strings.Contains(view, "1. claude-opus-4-8") {
		t.Errorf("rank label missing:\n%s", view)
	}
}

// Real-surface proof (teatest): the first rendered frame already carries the
// whole form — multiple prompts + Submit — confirming the single-screen render
// on an actual program loop, not just a direct View() call.
func TestQuestionnaire_SingleScreen_RealSurface(t *testing.T) {
	skipFrameDeadlineOnCI(t)
	tm := teatest.NewTestModel(t, NewQuestionnaire(questSnapshot(), tempSave(t)),
		teatest.WithInitialTermSize(120, 40))

	var frame string
	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		s := ansi.Strip(string(b))
		if strings.Contains(s, "Which model is your usual baseline?") &&
			strings.Contains(s, "Which is your primary daily driver?") &&
			strings.Contains(s, "Submit") {
			frame = s
			return true
		}
		return false
	}, teatest.WithDuration(10*time.Second))

	if !strings.Contains(frame, "How often do you use Codex?") {
		t.Errorf("cross prompt not rendered on the single screen:\n%s", frame)
	}

	tm.Send(kCtrlC)
	tm.WaitFinished(t, teatest.WithFinalTimeout(10*time.Second))
}

// ---------------------------------------------------------------------------
// Full flow — VAL-QA-FLOW-001 (persist), SELECT-001, REORDER-001, COND-001,
// AUTH-001 — driven end-to-end through teatest, asserting the WRITTEN profile.
// Focus is moved with tab; the form is submitted once with enter.
// ---------------------------------------------------------------------------

func TestQuestionnaire_FullFlow_PersistsAllAnswers(t *testing.T) {
	skipFrameDeadlineOnCI(t)
	save := tempSave(t)
	tm := teatest.NewTestModel(t, NewQuestionnaire(questSnapshot(), save),
		teatest.WithInitialTermSize(120, 40))

	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		return strings.Contains(ansi.Strip(string(b)), "Which model is your usual baseline?")
	}, teatest.WithDuration(10*time.Second))

	// Field 0 (focused first) baseline model: pick gpt-5.5 (index 1, non-default).
	tm.Send(kDown)
	// -> field 1 baseline effort: keep "high" (index 0).
	tm.Send(kTab)
	// -> field 2 preferred stack: select opus, select gpt, move gpt above opus.
	tm.Send(kTab)
	tm.Send(kSpace)   // select opus (cursor 0)
	tm.Send(kDown)    // cursor -> gpt (1)
	tm.Send(kSpace)   // select gpt
	tm.Send(kShiftUp) // move gpt above opus -> order [gpt, opus]
	// -> field 3 primary driver: keep claude (index 0).
	tm.Send(kTab)
	// -> field 4 cross frequency (Codex): pick "weekly" (index 1).
	tm.Send(kTab)
	tm.Send(kDown)
	// -> field 6 codex plan manual (field 5 note is skipped): pick "Pro" (index 1).
	tm.Send(kTab)
	tm.Send(kDown)
	// -> field 7 codex auth manual: pick "api" (index 1).
	tm.Send(kTab)
	tm.Send(kDown)
	// Submit the whole form.
	tm.Send(kEnter)

	tm.WaitFinished(t, teatest.WithFinalTimeout(10*time.Second))

	// Assert the WRITTEN profile (real core persistence path).
	got, err := profile.Load()
	if err != nil {
		t.Fatalf("load written profile: %v", err)
	}
	if got.BaselineModel != "gpt-5.5" {
		t.Errorf("BaselineModel = %q, want gpt-5.5", got.BaselineModel)
	}
	if got.BaselineEffort != "high" {
		t.Errorf("BaselineEffort = %q, want high", got.BaselineEffort)
	}
	if strings.Join(got.PreferredStack, ",") != "gpt-5.5,claude-opus-4-8" {
		t.Errorf("PreferredStack = %v, want [gpt-5.5 claude-opus-4-8] (reordered)", got.PreferredStack)
	}
	if got.PrimaryDriver != "claude" || got.CrossHarness != "codex" || got.CrossFrequency != "weekly" {
		t.Errorf("cond mismatch: primary=%q cross=%q freq=%q", got.PrimaryDriver, got.CrossHarness, got.CrossFrequency)
	}
	claude := harnessByName(got.Harnesses, "claude")
	if claude.AuthMode != "oauth" || claude.Plan != "Max 20x" || claude.Source != profile.SourceDetected {
		t.Errorf("claude harness = %+v, want detected oauth/Max 20x", claude)
	}
	codex := harnessByName(got.Harnesses, "codex")
	if codex.AuthMode != "api" || codex.Plan != "Pro" || codex.Source != profile.SourceManual {
		t.Errorf("codex harness = %+v, want manual api/Pro", codex)
	}
}

// ---------------------------------------------------------------------------
// VAL-QA-SELECT-001: single-select baseline model + effort record live (no
// per-field "enter to accept" — the current cursor IS the answer).
// ---------------------------------------------------------------------------

func TestQuestionnaire_Select_BaselineModelAndEffort(t *testing.T) {
	m := NewQuestionnaire(questSnapshot(), tempSave(t))
	// Field 0 model: down twice -> haiku (index 2). tab -> field 1 effort: down
	// once -> medium. No submit needed; refresh keeps the result live.
	m = drive(m, kDown, kDown, kTab, kDown)
	if m.result.BaselineModel != "claude-haiku-4-5" {
		t.Errorf("BaselineModel = %q, want claude-haiku-4-5", m.result.BaselineModel)
	}
	if m.result.BaselineEffort != "medium" {
		t.Errorf("BaselineEffort = %q, want medium", m.result.BaselineEffort)
	}
}

// ---------------------------------------------------------------------------
// VAL-QA-REORDER-001: multi-select + reorder yields a NON-default order.
// ---------------------------------------------------------------------------

func TestReorderField_MoveChangesOrder(t *testing.T) {
	f := &reorderField{items: []reorderItem{{value: "a"}, {value: "b"}, {value: "c"}}}
	// Select a and c, then move c up twice so the persisted order is c, a.
	f.update(kSpace)   // select a (cursor 0)
	f.update(kDown)    // -> b
	f.update(kDown)    // -> c
	f.update(kSpace)   // select c
	f.update(kShiftUp) // c up -> a, c, b (cursor 1)
	f.update(kShiftUp) // c up -> c, a, b (cursor 0)
	got := strings.Join(f.selectedOrder(), ",")
	if got != "c,a" {
		t.Fatalf("selectedOrder = %q, want c,a (reordered, not default a,c)", got)
	}
	// The focused view surfaces the resulting order for the user.
	if !strings.Contains(ansi.Strip(f.view(true)), "c › a") {
		t.Errorf("view missing reordered order line:\n%s", ansi.Strip(f.view(true)))
	}
}

func TestReorderField_MoveBoundsAreSafe(t *testing.T) {
	f := &reorderField{items: []reorderItem{{value: "a"}, {value: "b"}}}
	f.update(kShiftUp)   // at top: no-op
	f.update(kShiftDown) // move a down -> b, a
	f.update(kShiftDown) // at bottom now: no-op
	if f.items[0].value != "b" || f.items[1].value != "a" {
		t.Errorf("bounds handling wrong: %v", f.items)
	}
}

// ---------------------------------------------------------------------------
// VAL-QA-COND-001: the conditional cross prompt updates LIVE from the current
// primary-driver selection. primary=Claude asks about Codex; primary=Codex asks
// about Claude — both on the same single screen, recomputed on the keypress.
// ---------------------------------------------------------------------------

func TestQuestionnaire_Cond_ClaudePrimaryAsksCodex(t *testing.T) {
	m := NewQuestionnaire(questSnapshot(), tempSave(t))
	// Default primary is claude (index 0) — the cross prompt should already ask
	// about Codex without any interaction (initial live refresh).
	if got := crossFieldTitle(m); !strings.Contains(got, "Codex") {
		t.Fatalf("claude-primary cross prompt = %q, want it to ask about Codex", got)
	}
	if !strings.Contains(plainView(m), "How often do you use Codex?") {
		t.Errorf("single screen does not show the Codex cross prompt:\n%s", plainView(m))
	}
	if m.result.CrossHarness != "codex" {
		t.Errorf("CrossHarness = %q, want codex", m.result.CrossHarness)
	}
}

func TestQuestionnaire_Cond_CodexPrimaryAsksClaude(t *testing.T) {
	m := NewQuestionnaire(questSnapshot(), tempSave(t))
	// tab to the primary-driver field (index 3) and pick codex (index 1). The
	// dependent cross prompt must flip to ask about Claude LIVE.
	m = drive(m, kTab, kTab, kTab, kDown)
	if got := crossFieldTitle(m); !strings.Contains(got, "Claude") {
		t.Fatalf("codex-primary cross prompt = %q, want it to ask about Claude", got)
	}
	if !strings.Contains(plainView(m), "How often do you use Claude?") {
		t.Errorf("single screen did not update to the Claude cross prompt:\n%s", plainView(m))
	}
	if m.result.CrossHarness != "claude" {
		t.Errorf("CrossHarness = %q, want claude", m.result.CrossHarness)
	}
}

// ---------------------------------------------------------------------------
// VAL-QA-AUTH-001: detected values displayed inline; unknown asked manually via
// focusable fields and persisted, without disturbing the detected harness.
// ---------------------------------------------------------------------------

func TestQuestionnaire_Auth_DetectedShownAndManualForUnknown(t *testing.T) {
	m := NewQuestionnaire(questSnapshot(), tempSave(t))

	// The detected auth/plan review renders inline (a non-focusable note).
	note := ansi.Strip(plainView(m))
	for _, want := range []string{"oauth", "Max 20x", "will ask"} {
		if !strings.Contains(note, want) {
			t.Errorf("auth review missing %q:\n%s", want, note)
		}
	}
	// Manual codex plan + auth fields exist for the undetected values.
	titles := ""
	for _, f := range m.fields {
		titles += f.title() + "\n"
	}
	if !strings.Contains(titles, "Codex plan was not auto-detected") {
		t.Errorf("no manual codex plan step:\n%s", titles)
	}
	if !strings.Contains(titles, "Codex auth mode was not auto-detected") {
		t.Errorf("no manual codex auth step:\n%s", titles)
	}

	// Fill them: tab past model/effort/reorder/primary/cross (note is skipped) to
	// the codex plan field, pick "Free" (index 3), tab to codex auth, keep "oauth".
	m = drive(m, kTab, kTab, kTab, kTab, kTab, kDown, kDown, kDown, kTab)
	codex := harnessByName(m.result.Harnesses, "codex")
	if codex.Plan != "Free" || codex.AuthMode != "oauth" || codex.Source != profile.SourceManual {
		t.Errorf("manual codex answer = %+v, want Free/oauth/manual", codex)
	}
	// Detected claude value untouched.
	claude := harnessByName(m.result.Harnesses, "claude")
	if claude.Plan != "Max 20x" || claude.Source != profile.SourceDetected {
		t.Errorf("detected claude changed: %+v", claude)
	}
}

// ---------------------------------------------------------------------------
// Focus never gets stuck on the read-only note: tabbing through the whole form
// visits every focusable field + the Submit button and skips the note.
// ---------------------------------------------------------------------------

func TestQuestionnaire_Focus_SkipsNoteAndReachesSubmit(t *testing.T) {
	m := NewQuestionnaire(questSnapshot(), tempSave(t))
	noteIdx := -1
	for i, f := range m.fields {
		if !f.focusable() {
			noteIdx = i
		}
	}
	if noteIdx < 0 {
		t.Fatal("fixture should include a non-focusable note field")
	}
	submit := len(m.fields)
	seen := map[int]bool{}
	for k := 0; k <= len(m.fields)+2; k++ {
		seen[m.focus] = true
		m = drive(m, kTab)
	}
	if seen[noteIdx] {
		t.Errorf("focus landed on the read-only note field (idx %d)", noteIdx)
	}
	if !seen[submit] {
		t.Errorf("focus never reached the Submit button (idx %d)", submit)
	}
	// shift+tab walks backward too.
	before := m.focus
	m = drive(m, kShiftTab)
	if m.focus == before {
		t.Errorf("shift+tab did not move focus (stuck at %d)", before)
	}
}

// ---------------------------------------------------------------------------
// Submit paths: enter and ctrl+s both persist the whole form.
// ---------------------------------------------------------------------------

func TestQuestionnaire_Submit_CtrlSPersists(t *testing.T) {
	saved := false
	m := NewQuestionnaire(questSnapshot(), func(p profile.Profile) (string, error) {
		saved = true
		if p.BaselineModel == "" || p.PrimaryDriver == "" {
			t.Errorf("submit persisted an empty profile: %+v", p)
		}
		return "/tmp/profile.json", nil
	})
	m = drive(m, kCtrlS)
	if !saved || !m.done || m.aborted {
		t.Errorf("ctrl+s should submit+save: saved=%v done=%v aborted=%v", saved, m.done, m.aborted)
	}
	if m.SavedPath() != "/tmp/profile.json" {
		t.Errorf("SavedPath = %q, want /tmp/profile.json", m.SavedPath())
	}
}

// ---------------------------------------------------------------------------
// Abort paths: esc AND ctrl+c cancel without saving.
// ---------------------------------------------------------------------------

func TestQuestionnaire_CtrlC_AbortsWithoutSaving(t *testing.T) {
	saved := false
	m := NewQuestionnaire(questSnapshot(), func(p profile.Profile) (string, error) {
		saved = true
		return "", nil
	})
	m = drive(m, kCtrlC)
	if !m.aborted || saved || !m.Aborted() {
		t.Errorf("ctrl+c should abort without saving: aborted=%v saved=%v", m.aborted, saved)
	}
}

func TestQuestionnaire_Esc_AbortsWithoutSaving(t *testing.T) {
	saved := false
	m := NewQuestionnaire(questSnapshot(), func(p profile.Profile) (string, error) {
		saved = true
		return "", nil
	})
	m = drive(m, kEsc)
	if !m.aborted || saved {
		t.Errorf("esc should abort without saving: aborted=%v saved=%v", m.aborted, saved)
	}
}
