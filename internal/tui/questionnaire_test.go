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

// Keys used to drive the questionnaire programmatically (tui-evidence method 1).
var (
	kEnter     = tea.KeyPressMsg{Code: tea.KeyEnter}
	kDown      = tea.KeyPressMsg{Code: tea.KeyDown}
	kUp        = tea.KeyPressMsg{Code: tea.KeyUp}
	kSpace     = tea.KeyPressMsg{Code: tea.KeySpace}
	kShiftUp   = tea.KeyPressMsg{Code: tea.KeyUp, Mod: tea.ModShift}
	kShiftDown = tea.KeyPressMsg{Code: tea.KeyDown, Mod: tea.ModShift}
	kCtrlC     = tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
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

// idxOf returns the byte index of sub in s, or -1.
func idxOf(s, sub string) int { return strings.Index(s, sub) }

// ---------------------------------------------------------------------------
// VAL-QA-RANK-001: the questionnaire DISPLAYS the core-ranked daily drivers.
// ---------------------------------------------------------------------------

func TestQuestionnaire_Rank_ShowsCoreRankedOrder(t *testing.T) {
	tm := teatest.NewTestModel(t, NewQuestionnaire(questSnapshot(), tempSave(t)),
		teatest.WithInitialTermSize(120, 40))

	// Capture the first frame that carries the baseline-model step with all three
	// ranked models, then assert they appear in the INJECTED core order (opus >
	// gpt > haiku) — which is NOT their alphabetical order — proving the
	// questionnaire surfaces the core ranking verbatim, not its own sort.
	// (tm.Output() is a consumed stream, so all assertions use this one frame.)
	var frame string
	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		s := ansi.Strip(string(b))
		if strings.Contains(s, "Which model is your usual baseline?") &&
			strings.Contains(s, "gpt-5.5") && strings.Contains(s, "claude-haiku-4-5") {
			frame = s
			return true
		}
		return false
	}, teatest.WithDuration(10*time.Second))

	opus, gpt, haiku := idxOf(frame, "claude-opus-4-8"), idxOf(frame, "gpt-5.5"), idxOf(frame, "claude-haiku-4-5")
	if !(opus >= 0 && opus < gpt && gpt < haiku) {
		t.Fatalf("ranked order not surfaced: opus=%d gpt=%d haiku=%d\n%s", opus, gpt, haiku, frame)
	}
	// Rank numbers are shown too.
	if !strings.Contains(frame, "1. claude-opus-4-8") {
		t.Errorf("rank label missing:\n%s", frame)
	}

	tm.Send(kCtrlC)
	tm.WaitFinished(t, teatest.WithFinalTimeout(10*time.Second))
}

// ---------------------------------------------------------------------------
// Full flow — VAL-QA-FLOW-001 (persist), SELECT-001, REORDER-001, COND-001,
// AUTH-001 — driven end-to-end through teatest, asserting the WRITTEN profile.
// ---------------------------------------------------------------------------

func TestQuestionnaire_FullFlow_PersistsAllAnswers(t *testing.T) {
	save := tempSave(t)
	tm := teatest.NewTestModel(t, NewQuestionnaire(questSnapshot(), save),
		teatest.WithInitialTermSize(120, 40))

	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		return strings.Contains(ansi.Strip(string(b)), "Which model is your usual baseline?")
	}, teatest.WithDuration(10*time.Second))

	// Step 1 baseline model: pick gpt-5.5 (index 1, non-default).
	tm.Send(kDown)
	tm.Send(kEnter)
	// Step 2 baseline effort: keep "high" (index 0).
	tm.Send(kEnter)
	// Step 3 preferred stack: select opus, select gpt, move gpt above opus.
	tm.Send(kSpace)   // select opus (cursor 0)
	tm.Send(kDown)    // cursor -> gpt (1)
	tm.Send(kSpace)   // select gpt
	tm.Send(kShiftUp) // move gpt above opus -> order [gpt, opus]
	tm.Send(kEnter)
	// Step 4 primary driver: claude (index 0).
	tm.Send(kEnter)
	// Step 5 cross frequency (Codex): pick "weekly" (index 1).
	tm.Send(kDown)
	tm.Send(kEnter)
	// Step 6 auth review note.
	tm.Send(kEnter)
	// Step 7 codex plan manual: pick "Pro" (index 1).
	tm.Send(kDown)
	tm.Send(kEnter)
	// Step 8 codex auth manual: pick "api" (index 1).
	tm.Send(kDown)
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

func harnessByName(hs []profile.HarnessAuth, name string) profile.HarnessAuth {
	for _, h := range hs {
		if h.Name == name {
			return h
		}
	}
	return profile.HarnessAuth{}
}

// ---------------------------------------------------------------------------
// VAL-QA-SELECT-001: single-select baseline model + effort persist.
// ---------------------------------------------------------------------------

func TestQuestionnaire_Select_BaselineModelAndEffort(t *testing.T) {
	m := NewQuestionnaire(questSnapshot(), tempSave(t))
	// Model: down twice -> haiku (index 2); Effort: down once -> medium.
	m = drive(m, kDown, kDown, kEnter, kDown, kEnter)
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
	// The view surfaces the resulting order for the user.
	if !strings.Contains(ansi.Strip(f.view()), "c › a") {
		t.Errorf("view missing reordered order line:\n%s", ansi.Strip(f.view()))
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
// VAL-QA-COND-001: primary=Claude asks about Codex; primary=Codex asks Claude.
// ---------------------------------------------------------------------------

func TestQuestionnaire_Cond_ClaudePrimaryAsksCodex(t *testing.T) {
	m := NewQuestionnaire(questSnapshot(), tempSave(t))
	// Reach the cross step: model, effort, reorder, primary=claude(index0).
	m = drive(m, kEnter, kEnter, kEnter, kEnter)
	cur := m.fields[m.idx]
	if got := cur.title(); !strings.Contains(got, "Codex") {
		t.Fatalf("claude-primary cross prompt = %q, want it to ask about Codex", got)
	}
	// And the answer records codex as the cross harness.
	m = drive(m, kEnter)
	if m.result.CrossHarness != "codex" {
		t.Errorf("CrossHarness = %q, want codex", m.result.CrossHarness)
	}
}

func TestQuestionnaire_Cond_CodexPrimaryAsksClaude(t *testing.T) {
	m := NewQuestionnaire(questSnapshot(), tempSave(t))
	// Reach primary step then pick codex (index 1) before entering cross step.
	m = drive(m, kEnter, kEnter, kEnter, kDown, kEnter)
	cur := m.fields[m.idx]
	if got := cur.title(); !strings.Contains(got, "Claude") {
		t.Fatalf("codex-primary cross prompt = %q, want it to ask about Claude", got)
	}
	m = drive(m, kEnter)
	if m.result.CrossHarness != "claude" {
		t.Errorf("CrossHarness = %q, want claude", m.result.CrossHarness)
	}
}

// ---------------------------------------------------------------------------
// VAL-QA-AUTH-001: detected values displayed; unknown asked manually + persisted.
// ---------------------------------------------------------------------------

func TestQuestionnaire_Auth_DetectedShownAndManualForUnknown(t *testing.T) {
	m := NewQuestionnaire(questSnapshot(), tempSave(t))
	// Reach the auth review note: model, effort, reorder, primary, cross.
	m = drive(m, kEnter, kEnter, kEnter, kEnter, kEnter)
	note := ansi.Strip(m.fields[m.idx].view())
	// Detected claude auth+plan are surfaced; codex is flagged for a manual ask.
	for _, want := range []string{"oauth", "Max 20x", "will ask"} {
		if !strings.Contains(note, want) {
			t.Errorf("auth review missing %q:\n%s", want, note)
		}
	}
	// A manual codex plan step and codex auth step must have been created.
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

	// Continue: note enter, plan -> Free (index 3), auth -> oauth (index 0).
	m = drive(m, kEnter, kDown, kDown, kDown, kEnter, kEnter)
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
// Abort path: ctrl+c cancels without saving.
// ---------------------------------------------------------------------------

func TestQuestionnaire_CtrlC_AbortsWithoutSaving(t *testing.T) {
	saved := false
	m := NewQuestionnaire(questSnapshot(), func(p profile.Profile) (string, error) {
		saved = true
		return "", nil
	})
	m = drive(m, kCtrlC)
	if !m.aborted || saved {
		t.Errorf("ctrl+c should abort without saving: aborted=%v saved=%v", m.aborted, saved)
	}
}
