package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	teatest "github.com/charmbracelet/x/exp/teatest/v2"
)

// MODE-001 (model level): the SAME model drives both modes, and the only
// difference is the View's AltScreen flag. The PTY test proves the real
// terminal escape sequence; this proves the wiring deterministically.
func TestModel_AltScreenFlagPerMode(t *testing.T) {
	if !NewModel(fixtureSnapshot(), true).View().AltScreen {
		t.Error("fullscreen model View().AltScreen = false, want true")
	}
	if NewModel(fixtureSnapshot(), false).View().AltScreen {
		t.Error("inline model View().AltScreen = true, want false")
	}
}

// tui-evidence method 1: drive the bubbletea model programmatically via teatest,
// assert the rendered frame contains the banner subtitle and panels, then quit
// on 'q'.
func TestModel_Teatest_RendersDashboardThenQuits(t *testing.T) {
	skipFrameDeadlineOnCI(t)
	tm := teatest.NewTestModel(t, NewModel(fixtureSnapshot(), true), teatest.WithInitialTermSize(140, 45))

	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		s := ansi.Strip(string(b))
		return strings.Contains(s, "diagnose and optimize your AI-harness") &&
			strings.Contains(s, "System / info") &&
			strings.Contains(s, "Rating & savings")
	}, teatest.WithDuration(10*time.Second))

	tm.Type("q")
	tm.WaitFinished(t, teatest.WithFinalTimeout(10*time.Second))
}

// tui-evidence method 1: programmatic keypresses drive scrolling — after a run
// of down-keys the viewport offset advances (proving the interaction took
// effect), and 'q' registers the quit.
func TestModel_Teatest_ScrollAdvancesViewport(t *testing.T) {
	skipFrameDeadlineOnCI(t)
	// A modest terminal leaves room for the (tall alligator2) banner header plus a
	// short body, so the long dashboard still overflows and scrolling has an effect.
	tm := teatest.NewTestModel(t, NewModel(fixtureSnapshot(), true), teatest.WithInitialTermSize(140, 24))

	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		return strings.Contains(ansi.Strip(string(b)), "System / info")
	}, teatest.WithDuration(10*time.Second))

	for i := 0; i < 6; i++ {
		tm.Send(tea.KeyPressMsg{Code: tea.KeyDown})
	}
	tm.Type("q")

	final := tm.FinalModel(t, teatest.WithFinalTimeout(10*time.Second)).(Model)
	if final.vp.YOffset() <= 0 {
		t.Errorf("after down-keys viewport YOffset = %d, want > 0", final.vp.YOffset())
	}
	if !final.quitting {
		t.Error("model should have registered the quit")
	}
}

// A deterministic (non-async) proof of the keypress→state flow: resize, scroll
// down, then quit — asserting viewport offset advances and 'q' returns tea.Quit.
func TestModel_Update_ResizeScrollQuit(t *testing.T) {
	m := NewModel(fixtureSnapshot(), false)

	sized, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 8})
	mm := sized.(Model)
	if !mm.ready {
		t.Fatal("model not ready after WindowSizeMsg")
	}
	start := mm.vp.YOffset()

	for i := 0; i < 6; i++ {
		next, _ := mm.Update(tea.KeyPressMsg{Code: tea.KeyDown})
		mm = next.(Model)
	}
	if mm.vp.YOffset() <= start {
		t.Errorf("viewport did not scroll: start=%d end=%d", start, mm.vp.YOffset())
	}

	// g jumps back to top.
	top, _ := mm.Update(tea.KeyPressMsg{Code: 'g', Text: "g"})
	topM := top.(Model)
	if got := topM.vp.YOffset(); got != 0 {
		t.Errorf("'g' should go to top, YOffset = %d", got)
	}

	quit, cmd := mm.Update(tea.KeyPressMsg{Code: 'q', Text: "q"})
	if !quit.(Model).quitting {
		t.Error("'q' did not set quitting")
	}
	if cmd == nil {
		t.Error("'q' did not return a quit command")
	}
}
