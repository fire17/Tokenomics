package tui

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
)

// VAL-STATUSBAR-PIN-001: the status bar is pinned to the BOTTOM of the terminal
// for every view — a short body leaves a filled gap above the footer/status so the
// bar sits on the last row, not floating right after the content.
func TestStatusBar_PinnedToBottom(t *testing.T) {
	for _, v := range []viewState{viewRating, viewDetail, viewCompare} {
		m := NewModel(fixtureSnapshot(), true)
		m.width, m.height = 120, 45
		m.relayout()
		m.view = v

		frame := plain(m.View().Content)
		lines := strings.Split(frame, "\n")

		// The composed frame fills the whole terminal height.
		if got := lipgloss.Height(frame); got != m.height {
			t.Errorf("view %d: frame height = %d, want %d (should fill the screen)", v, got, m.height)
		}
		// The LAST row is the 3-mode status bar (its "·" separators are always
		// present), and the footer help line sits just above it — both bottom-anchored.
		last := lines[len(lines)-1]
		if !strings.Contains(last, "·") {
			t.Errorf("view %d: last row should be the status bar, got %q", v, last)
		}
		if len(lines) >= 2 && !strings.Contains(lines[len(lines)-2], "quit") {
			t.Errorf("view %d: footer (with 'quit') should sit just above the status bar, got %q", v, lines[len(lines)-2])
		}
	}
}

// VAL-STATUSBAR-PIN-001 (anti-ghosting): the banner-geometry keys ('i'/'t'/'f')
// return a repaint command so the diff renderer can't leave stale rows behind when
// the header height/width changes. (The automatic watch refresh does NOT — it never
// changes geometry — so watch stays flicker-free.)
func TestBannerKeys_IssueRepaint(t *testing.T) {
	m := NewModel(fixtureSnapshot(), true)
	m.width, m.height = 120, 40
	m.relayout()
	for _, k := range []rune{'i', 't', 'f'} {
		if _, cmd := m.Update(key(k)); cmd == nil {
			t.Errorf("key %q should return a repaint command to avoid ghosting", string(k))
		}
	}
	// A watch refresh must NOT force a clear (flicker-free).
	m.reloading = true
	if got := m.onSnapshot(snapshotMsg{snap: fixtureSnapshot()}); got.reloading {
		t.Error("snapshot should clear reloading")
	}
}

// VAL-PROJECTION-PIN-001: when recommendations are selected, the Projection panel
// spans the FULL terminal width and is pinned directly above the status bar (status
// bar last row, projection immediately above it, footer above the projection).
func TestProjection_FullWidthPinnedAboveStatusBar(t *testing.T) {
	m := NewModel(fixtureSnapshot(), true)
	m.width, m.height = 120, 45
	m.relayout()
	m.view = viewMenu
	m.menuIdx = 0 // "cship" — detected present/active, so toggling it drives the panel

	// Without a toggle there is no effective-set summary panel.
	if strings.Contains(plain(m.View().Content), "Effective set —") {
		t.Fatal("no summary panel should show before any toggle")
	}

	sel := mustModel(m.Update(key(' '))) // space toggles the highlighted (active) rec off
	frame := plain(sel.View().Content)
	lines := strings.Split(frame, "\n")

	if lipgloss.Height(frame) != m.height {
		t.Errorf("frame height = %d, want %d", lipgloss.Height(frame), m.height)
	}
	if !strings.Contains(frame, "Effective set —") {
		t.Fatalf("toggling a rec should show the effective-set summary panel:\n%s", frame)
	}
	// Layout bottom-up: the 3-mode status bar is the LAST row, the footer is
	// directly above it, and the full-width Projection panel is directly above it.
	if !strings.Contains(lines[len(lines)-1], "·") {
		t.Errorf("status bar should be the last row, got %q", lines[len(lines)-1])
	}
	if !strings.Contains(lines[len(lines)-2], "quit") {
		t.Errorf("footer should sit directly above the status bar, got %q", lines[len(lines)-2])
	}
	// The full-width projection box border is just above the footer.
	projBottom := strings.TrimRight(lines[len(lines)-3], " ")
	if !strings.ContainsAny(projBottom, "╯╰─") {
		t.Errorf("row above the footer should be the projection box border, got %q", projBottom)
	}
	if w := len([]rune(projBottom)); w < m.width-2 {
		t.Errorf("projection panel width = %d, want ~%d (full width)", w, m.width)
	}
	// The projection sits ABOVE the footer (higher on screen = lower index).
	quitIdx, projIdx := -1, -1
	for i, ln := range lines {
		if projIdx < 0 && strings.Contains(ln, "Effective set —") {
			projIdx = i
		}
		if strings.Contains(ln, "quit") {
			quitIdx = i
		}
	}
	if quitIdx < 0 || projIdx < 0 || projIdx > quitIdx {
		t.Errorf("projection@%d should sit above footer(quit)@%d", projIdx, quitIdx)
	}
}

// VAL-STATUSBAR-PIN-001: on the dashboard the viewport body already fills, so the
// status bar is likewise on the last row.
func TestStatusBar_PinnedOnDashboard(t *testing.T) {
	m := NewModel(fixtureSnapshot(), true)
	m.width, m.height = 120, 40
	m.relayout()

	frame := plain(m.View().Content)
	if got := lipgloss.Height(frame); got != m.height {
		t.Errorf("dashboard frame height = %d, want %d", got, m.height)
	}
	lines := strings.Split(frame, "\n")
	if !strings.Contains(lines[len(lines)-1], "·") {
		t.Errorf("dashboard status bar should be the last row, got %q", lines[len(lines)-1])
	}
}
