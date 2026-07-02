package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	teatest "github.com/charmbracelet/x/exp/teatest/v2"

	"tokenomics/internal/core/providers"
	"tokenomics/internal/core/snapshot"
)

// okColorSGR is the decimal RGB of colOK ("#3FD07A") as it appears inside a
// truecolor SGR sequence. Its presence in a row's raw output means the row is
// styled green (detected/active); its absence means it is not.
const okColorSGR = "63;208;122"

// menuFixtureSnapshot builds a snapshot whose catalog is the REAL default
// catalog (ordered biggest-savings-first by rank) with cship detected present
// and the three method items given detection results: plan-arbitrage active,
// codex-utilization active, auto-compaction NA. This lets the menu's
// detection-driven green/NA rendering be proven against the true catalog data.
func menuFixtureSnapshot() snapshot.Snapshot {
	s := fixtureSnapshot()
	present := map[string]bool{"cship": true, "plan-arbitrage": true, "codex-utilization": true}
	var cat []snapshot.CatalogEntry
	for _, rec := range providers.DefaultCatalog().List() {
		cat = append(cat, snapshot.CatalogEntry{
			ID: rec.ID, Title: rec.Title, Category: rec.Category, Present: present[rec.ID],
			Confidence:          rec.Confidence,
			EffectiveMultiplier: rec.EffectiveMultiplier, Formula: rec.Formula, Rationale: rec.Rationale,
			TokenMultiplier: rec.TokenMultiplier, CostMultiplier: rec.CostMultiplier,
			ActionOptions: rec.ActionOptions, Blurb: rec.Blurb, Placeholder: rec.Placeholder,
		})
	}
	s.Catalog = cat
	s.Detection.Methods = []snapshot.MethodStatus{
		{ID: "plan-arbitrage", Present: true, Confidence: "high"},
		{ID: "codex-utilization", Present: true, Confidence: "high"},
		{ID: "auto-compaction", Present: false, Confidence: "na"},
	}
	return s
}

func sizeModel(m Model, w, h int) Model {
	next, _ := m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return next.(Model)
}

func press(m Model, s string) Model {
	var msg tea.KeyPressMsg
	switch s {
	case "enter":
		msg = tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		msg = tea.KeyPressMsg{Code: tea.KeyEsc}
	case "up":
		msg = tea.KeyPressMsg{Code: tea.KeyUp}
	case "down":
		msg = tea.KeyPressMsg{Code: tea.KeyDown}
	default:
		msg = tea.KeyPressMsg{Code: []rune(s)[0], Text: s}
	}
	next, _ := m.Update(msg)
	return next.(Model)
}

// lineContaining returns the first line of s that contains sub (or "").
func lineContaining(s, sub string) string {
	for _, ln := range strings.Split(s, "\n") {
		if strings.Contains(ln, sub) {
			return ln
		}
	}
	return ""
}

// VAL-MENU-001: the menu lists EVERY recommendation from the vision, grouped and
// ordered biggest-savings-first: plan arbitrage, Codex utilization,
// auto-compaction, then the no-brainer skills, then the super tools, then the
// extended data-only entries. Proven against the real catalog data.
func TestMenu_ListsFullCatalogInOrder(t *testing.T) {
	m := press(NewModel(menuFixtureSnapshot(), true), "m") // dashboard → menu
	if m.view != viewMenu {
		t.Fatalf("did not enter menu view, got %v", m.view)
	}
	out := plain(m.menuView())

	// The exact biggest-savings-first order of every catalog title.
	wantOrder := []string{
		"Plan arbitrage",    // (1) method
		"Codex utilization", // (2) method
		"Auto-compaction",   // (3) method
		"cship statusline",  // (4) no-brainer skills
		"ponytail", "caveman", "Semble", "headroom",
		"codebase-memory-mcp", "deepwiki-rs",
		"Agent-Reach", // (5) super tools
		"no-mistakes pipeline", "Babysitter",
		"Model auto-select", // extended (data-only)
		"Claude→Codex deferral",
	}
	prev := -1
	for _, title := range wantOrder {
		idx := strings.Index(out, title)
		if idx < 0 {
			t.Errorf("menu missing catalog item %q", title)
			continue
		}
		if idx <= prev {
			t.Errorf("catalog item %q out of biggest-savings-first order (idx %d after %d)", title, idx, prev)
		}
		prev = idx
	}

	// Section grouping headers are present.
	for _, hdr := range []string{"Top methods", "No-brainer skills", "Super tools", "Extended"} {
		mustContain(t, out, hdr, "MENU-001 group header")
	}
}

// tui-evidence method 1 (teatest): drive the real bubbletea loop — from the
// dashboard press 'm' to open the menu and assert the catalog renders on the
// live model, then quit.
func TestMenu_Teatest_EntersAndListsCatalog(t *testing.T) {
	tm := teatest.NewTestModel(t, NewModel(menuFixtureSnapshot(), true), teatest.WithInitialTermSize(200, 60))
	tm.Type("m")
	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		s := ansi.Strip(string(b))
		return strings.Contains(s, "Recommendations — biggest savings first") &&
			strings.Contains(s, "Plan arbitrage") &&
			strings.Contains(s, "cship") &&
			strings.Contains(s, "Agent-Reach") &&
			strings.Contains(s, "Model auto-select")
	}, teatest.WithDuration(10*time.Second))
	tm.Type("q")
	tm.WaitFinished(t, teatest.WithFinalTimeout(10*time.Second))
}

// VAL-MENU-GREEN-001: green is detection-DRIVEN. The SAME cship entry renders
// green/active when detected present and NOT green / "not present" when absent —
// proving the styling follows the detection result, not a hardcoded cship rule.
func TestMenu_GreenIsDetectionDriven(t *testing.T) {
	// Present variant.
	mPresent := press(NewModel(menuFixtureSnapshot(), true), "m")
	rawP := mPresent.menuView()
	lineP := lineContaining(rawP, "cship statusline")
	if !strings.Contains(lineP, okColorSGR) {
		t.Errorf("cship present row is not green (missing %s):\n%q", okColorSGR, lineP)
	}
	// #43 dropped the "active" WORD; status is conveyed by the green ● dot alone.
	mustContain(t, plain(lineP), "●", "GREEN-001 present cship shows the active dot")

	// Absent variant: flip ONLY cship's detection result.
	absent := menuFixtureSnapshot()
	for i := range absent.Catalog {
		if absent.Catalog[i].ID == "cship" {
			absent.Catalog[i].Present = false
		}
	}
	mAbsent := press(NewModel(absent, true), "m")
	rawA := mAbsent.menuView()
	lineA := lineContaining(rawA, "cship statusline")
	if strings.Contains(lineA, okColorSGR) {
		t.Errorf("cship absent row must NOT be green:\n%q", lineA)
	}
	// Not-present is the dim ○ dot (no "not present" word after #43).
	mustContain(t, plain(lineA), "○", "GREEN-001 absent cship shows the not-present dot")
}

// VAL-MENU-GREEN-001 / recstate #11 R1: method items reflect active/not-available
// correctly. plan-arbitrage (detected on a Max plan) is active/green; auto-compaction
// (not detected present) is the dim NOT-AVAILABLE ○ dot — never falsely green.
func TestMenu_MethodItemsActiveAndNA(t *testing.T) {
	m := press(NewModel(menuFixtureSnapshot(), true), "m")
	raw := m.menuView()

	planLine := lineContaining(raw, "Plan arbitrage")
	if !strings.Contains(planLine, okColorSGR) {
		t.Errorf("active method plan-arbitrage should be green:\n%q", planLine)
	}
	// #43: status is the dot, not a word — active is the green ● dot.
	mustContain(t, plain(planLine), "●", "GREEN-001 active method shows the active dot")

	compLine := lineContaining(raw, "Auto-compaction")
	if strings.Contains(compLine, okColorSGR) {
		t.Errorf("not-available method auto-compaction must NOT be green:\n%q", compLine)
	}
	// Not available is the dim ○ dot (R1) — never green.
	mustContain(t, plain(compLine), "○", "R1 not-available method shows the dim empty dot, never falsely green")
}

// VAL-MENU-DETAIL-001: pressing enter on a menu item opens an ACTION-OPTIONS
// view (View details + a mocked Install, prep & enable), and choosing an action
// shows placeholder/mock markdown. The detail text carries each item's vision
// key points. NO install/enable is performed (mock text only).
func TestDetail_ActionOptionsAndVisionKeyPoints(t *testing.T) {
	// Focus plan-arbitrage explicitly (order-robust: a pinned rank-0 entry may lead).
	m := menuAt(NewModel(menuFixtureSnapshot(), true), "plan-arbitrage")
	m = press(m, "enter") // menu → action-options (detail)
	if m.view != viewDetail {
		t.Fatalf("enter did not open the action-options view, got %v", m.view)
	}
	detail := plain(m.detailView())
	mustContain(t, detail, "View details", "DETAIL-001 action option: View details")
	mustContain(t, detail, "Install, prep & enable", "DETAIL-001 mocked install action")
	// The detail view makes the no-install guarantee explicit.
	if !strings.Contains(strings.ToLower(detail), "nothing is installed") {
		t.Errorf("DETAIL-001 detail view must state nothing is installed:\n%s", detail)
	}

	// Open an action → placeholder markdown (rendered via Glamour).
	m = press(m, "enter") // detail → action markdown
	if m.view != viewAction {
		t.Fatalf("enter did not open the action markdown view, got %v", m.view)
	}
	rendered := plain(m.actionView())
	if strings.TrimSpace(rendered) == "" {
		t.Fatal("DETAIL-001 action view rendered empty (Glamour produced nothing)")
	}
	mustContain(t, rendered, "multi-account", "DETAIL-001 plan-arbitrage: multi-account router key point rendered")

	// The source markdown (what Glamour renders) carries the full vision points,
	// robust to word-wrapping.
	var plan snapshot.CatalogEntry
	for _, e := range menuFixtureSnapshot().Catalog {
		if e.ID == "plan-arbitrage" {
			plan = e
		}
	}
	planMD := plain(actionMarkdown(plan, "View details"))
	for _, kp := range []string{"multi-account router", "trained on", "non-sensitive"} {
		mustContain(t, planMD, kp, "DETAIL-001 plan-arbitrage vision key point")
	}
}

// VAL-MENU-DETAIL-001: codex-utilization and auto-compaction placeholders carry
// their own vision key points (not empty stubs).
func TestDetail_CodexAndCompactionKeyPoints(t *testing.T) {
	s := menuFixtureSnapshot()
	// Locate codex-utilization and auto-compaction entries.
	var codex, comp snapshot.CatalogEntry
	for _, e := range s.Catalog {
		switch e.ID {
		case "codex-utilization":
			codex = e
		case "auto-compaction":
			comp = e
		}
	}
	codexMD := plain(actionMarkdown(codex, "View details"))
	for _, kp := range []string{"Claude can spawn a Codex subagent", "cheaper", "estimate"} {
		mustContain(t, codexMD, kp, "DETAIL-001 codex vision key point")
	}
	compMD := plain(actionMarkdown(comp, "View details"))
	for _, kp := range []string{"50%", "long-running"} {
		mustContain(t, compMD, kp, "DETAIL-001 auto-compaction vision key point")
	}
}

// VAL-MENU-DETAIL-001: the mocked "Install, prep & enable" action shows an
// explicit MOCK banner and performs no install (text only).
func TestDetail_InstallActionIsMockOnly(t *testing.T) {
	e := menuFixtureSnapshot().Catalog[0]
	md := plain(actionMarkdown(e, "Install, prep & enable (mock)"))
	if !strings.Contains(strings.ToUpper(md), "MOCK") {
		t.Errorf("install action must show a MOCK banner:\n%s", md)
	}
	if !strings.Contains(strings.ToLower(md), "no install") {
		t.Errorf("install action must state no install is performed:\n%s", md)
	}
}

// VAL-MENU-NAV-001 (model level): the full navigation stack works in BOTH
// modes: dashboard → menu → recommendation detail → action → back all the way,
// then quit cleanly. Only the AltScreen flag differs between modes.
func TestNav_FullStackBothModes(t *testing.T) {
	for _, fullscreen := range []bool{true, false} {
		mode := "inline"
		if fullscreen {
			mode = "fullscreen"
		}
		m := sizeModel(NewModel(menuFixtureSnapshot(), fullscreen), 200, 60)
		if m.view != viewDashboard {
			t.Fatalf("[%s] initial view = %v, want dashboard", mode, m.view)
		}
		if m.View().AltScreen != fullscreen {
			t.Errorf("[%s] AltScreen = %v, want %v", mode, m.View().AltScreen, fullscreen)
		}

		// Forward: dashboard → menu → detail → action.
		m = press(m, "m")
		if m.view != viewMenu {
			t.Fatalf("[%s] dashboard→menu failed: %v", mode, m.view)
		}
		m = press(m, "down") // move selection to prove menu navigation works
		if m.menuIdx != 1 {
			t.Errorf("[%s] menu down did not move selection: idx=%d", mode, m.menuIdx)
		}
		m = press(m, "enter")
		if m.view != viewDetail {
			t.Fatalf("[%s] menu→detail failed: %v", mode, m.view)
		}
		m = press(m, "enter")
		if m.view != viewAction {
			t.Fatalf("[%s] detail→action failed: %v", mode, m.view)
		}

		// Back: action → detail → menu → dashboard.
		m = press(m, "esc")
		if m.view != viewDetail {
			t.Fatalf("[%s] action→detail back failed: %v", mode, m.view)
		}
		m = press(m, "esc")
		if m.view != viewMenu {
			t.Fatalf("[%s] detail→menu back failed: %v", mode, m.view)
		}
		// 'b' backs straight to the dashboard (esc close-first for the details section is
		// covered by TestMenu_Esc_ClosesDetailsFirst; at this wide size details is shown).
		m = press(m, "b")
		if m.view != viewDashboard {
			t.Fatalf("[%s] menu→dashboard back failed: %v", mode, m.view)
		}

		// Quit cleanly.
		next, cmd := m.Update(tea.KeyPressMsg{Code: 'q', Text: "q"})
		if !next.(Model).quitting {
			t.Errorf("[%s] 'q' did not set quitting", mode)
		}
		if cmd == nil {
			t.Errorf("[%s] 'q' did not return a quit command", mode)
		}
	}
}

// tui-evidence method 1 (teatest): drive the real loop through the whole
// navigation stack and back, asserting the detail placeholder renders, then quit.
func TestNav_Teatest_ForwardAndBack(t *testing.T) {
	tm := teatest.NewTestModel(t, NewModel(menuFixtureSnapshot(), true), teatest.WithInitialTermSize(200, 60))
	tm.Type("m")                                 // dashboard → menu
	tm.Send(tea.KeyPressMsg{Code: tea.KeyDown})  // skip the pinned rank-0 entry → focus plan-arbitrage
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter}) // menu → detail (enter)
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter}) // detail → action (enter)
	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		return strings.Contains(ansi.Strip(string(b)), "multi-account")
	}, teatest.WithDuration(10*time.Second))
	tm.Type("q")
	tm.WaitFinished(t, teatest.WithFinalTimeout(10*time.Second))
}
