package tui

import (
	"strings"
	"testing"
)

// footerFor renders the (ansi-stripped) footer help string for a view.
func footerFor(v viewState) string {
	m := NewModel(fixtureSnapshot(), true)
	m.view = v
	return plain(m.footerView())
}

// bindingsText flattens a view's help-overlay bindings (this-view + globals) into one
// searchable string.
func bindingsText(v viewState) string {
	m := NewModel(fixtureSnapshot(), true)
	m.view = v
	var b strings.Builder
	for _, kb := range m.viewBindings() {
		b.WriteString(kb.keys + " " + kb.desc + "\n")
	}
	for _, g := range globalGroups() {
		b.WriteString(g.name + "\n")
		for _, kb := range g.keys {
			b.WriteString(kb.keys + " " + kb.desc + "\n")
		}
	}
	return b.String()
}

// #5: the dashboard footer lists the real current keys (jump / spotlight / recs).
func TestKeybindingsAudit_DashboardFooter(t *testing.T) {
	f := footerFor(viewDashboard)
	for _, want := range []string{"n/N jump", "/ spotlight", "m recs", "x insights", "y yank"} {
		if !strings.Contains(f, want) {
			t.Errorf("dashboard footer missing %q\n%s", want, f)
		}
	}
}

// #5: the menu footer/help shows 'd details' — the OLD 'p descriptions' is gone.
func TestKeybindingsAudit_MenuDetailsNotDescriptions(t *testing.T) {
	f := footerFor(viewMenu)
	if !strings.Contains(f, "d details") {
		t.Errorf("menu footer should show 'd details', got:\n%s", f)
	}
	b := bindingsText(viewMenu)
	if strings.Contains(strings.ToLower(b), "p descriptions") || strings.Contains(strings.ToLower(b), "p:") {
		t.Errorf("menu help still references the stale 'p descriptions' binding:\n%s", b)
	}
	if !strings.Contains(b, "toggle details section") {
		t.Errorf("menu help should describe the details toggle, got:\n%s", b)
	}
}

// #5: the settings footer + help advertise mouse adjustment alongside the keys.
func TestKeybindingsAudit_SettingsMentionsMouse(t *testing.T) {
	f := footerFor(viewSettings)
	if !strings.Contains(f, "mouse adjust") {
		t.Errorf("settings footer should mention mouse adjust, got:\n%s", f)
	}
	b := bindingsText(viewSettings)
	if !strings.Contains(strings.ToLower(b), "mouse") {
		t.Errorf("settings help should mention the mouse, got:\n%s", b)
	}
}

// #5: the help overlay's global section documents mouse behavior (fullscreen only).
func TestKeybindingsAudit_GlobalsMentionMouse(t *testing.T) {
	b := bindingsText(viewDashboard)
	if !strings.Contains(strings.ToLower(b), "mouse") {
		t.Errorf("global help groups should include a mouse note, got:\n%s", b)
	}
	// The corrected dashboard bindings list the newer keys.
	for _, want := range []string{"spotlight", "yank", "insights", "jump"} {
		if !strings.Contains(strings.ToLower(b), want) {
			t.Errorf("dashboard help missing %q\n%s", want, b)
		}
	}
}

// #5: 'S' on the dashboard opens Settings (the dead sparkline-cycle case was removed);
// the global handler wins before per-view dispatch.
func TestKeybindingsAudit_DashboardSOpensSettings(t *testing.T) {
	m := sizeModel(NewModel(fixtureSnapshot(), true), 100, 40)
	after := mustModel(m.Update(key('S')))
	if after.view != viewSettings {
		t.Errorf("'S' on the dashboard should open Settings, got view %v", after.view)
	}
}
