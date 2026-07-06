package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"tokenomics/internal/core/registry"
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

// ---------------------------------------------------------------------------
// Exhaustive help↔handler guard (#5 upgrade).
//
// Every key advertised by the help overlay (viewBindings + globalGroups, help.go)
// and the footer legends (footerView, model.go) must resolve to a REAL handler in
// its view. A "phantom" binding — a help line whose key no handler answers, like
// the removed dashboard 's' sparkline-cycle case or the dead menu 's' help entry
// (GAP-003) — is a documentation-vs-behavior bug this guard catches. For each
// advertised key we synthesize the KeyPressMsg the dispatch reads (msg.String())
// and assert an observable effect: a view change, a quit, or a re-render. Entries
// that are not a single dispatchable keypress (mouse/wheel, informational labels)
// or that are exercised in a different view are explicitly allowlisted with a
// reason (kbAllow), so the allowlist is auditable and small.
// ---------------------------------------------------------------------------

// kbMsgFor maps a normalized help-key token to the KeyPressMsg whose String()
// the dispatch switches on. ok=false means the token is not a single
// dispatchable key (a mouse verb or a multi-word label) and is skipped.
func kbMsgFor(tok string) (tea.KeyPressMsg, bool) {
	switch tok {
	case "up", "↑":
		return tea.KeyPressMsg{Code: tea.KeyUp}, true
	case "down", "↓":
		return tea.KeyPressMsg{Code: tea.KeyDown}, true
	case "left", "←":
		return tea.KeyPressMsg{Code: tea.KeyLeft}, true
	case "right", "→":
		return tea.KeyPressMsg{Code: tea.KeyRight}, true
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEsc}, true
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}, true
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}, true
	case "shift+tab":
		return tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}, true
	case "space":
		// No Text, so String() falls back to "space" — matched by both the menu
		// (`case " ", "space"`) and compare (`case "space", "enter"`) handlers.
		return tea.KeyPressMsg{Code: tea.KeySpace}, true
	case "backspace":
		return tea.KeyPressMsg{Code: tea.KeyBackspace}, true
	case "home":
		return tea.KeyPressMsg{Code: tea.KeyHome}, true
	case "end":
		return tea.KeyPressMsg{Code: tea.KeyEnd}, true
	case "ctrl+r":
		return tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl}, true
	case "ctrl+s":
		return tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl}, true
	case "ctrl+c":
		return tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}, true
	}
	// A single printable rune is a literal key (f, ?, /, ., S, ',', -, +, …); its
	// Text drives String() exactly like a real keypress.
	if r := []rune(tok); len(r) == 1 {
		return tea.KeyPressMsg{Code: r[0], Text: tok}, true
	}
	return tea.KeyPressMsg{}, false
}

// kbTokens splits a help "keys" field into individual key tokens, dropping the
// "·" group separators and "/" alternative separators (e.g. "j / k · ↓/↑" →
// [j k ↓ ↑], "S / ," → [S ,], "esc / b / h / ← / enter" → [esc b h ← enter]).
// Multi-word labels like "Release notes" survive as separate multi-char tokens
// that kbMsgFor rejects, so they are skipped as informational.
func kbTokens(keys string) []string {
	repl := strings.NewReplacer(
		"·", " ", "/", " ",
		"↑", " up ", "↓", " down ", "←", " left ", "→", " right ",
	)
	return strings.Fields(repl.Replace(keys))
}

// kbFeed applies a key token to a model (skipping non-dispatchable tokens) and
// returns the resulting model.
func kbFeed(m Model, tok string) Model {
	msg, ok := kbMsgFor(tok)
	if !ok {
		return m
	}
	next, _ := m.Update(msg)
	return next.(Model)
}

// kbSig is a structural signature of the model. fmt "%+v" prints every top-level
// field (exported and unexported) so a change in menuIdx, scroll offset, a
// toggle, the view, quitting, etc. shows — while func fields (authorSave,
// importFromShare) print as their shared address, stable across an unchanged
// copy. (reflect.DeepEqual is unusable here: it reports ANY two non-nil funcs as
// unequal, so it would treat every model as changed and mask phantoms.) The
// rendered frame is appended because fmt prints NESTED pointers (e.g. the
// *authoring form) as an address, not their fields — so pointer-hidden edits
// (tab focus, typed text) only show through the render. The render is
// deterministic here (static banner, pinned fixture clock); the phantom self-test
// guards against any nondeterminism sneaking in.
func kbSig(m Model) string {
	return fmt.Sprintf("%+v", m) + "\x00" + kbRender(m)
}

// kbRender returns the ansi-stripped rendered frame, recovering from a render
// panic in a data-thin view into "" (the fmt half still carries the signal).
func kbRender(m Model) (out string) {
	defer func() { _ = recover() }()
	return plain(m.View().Content)
}

// kbEffect reports whether msg produces an observable effect in ANY probe model:
// the model's signature changes. An unhandled key falls through to its view's
// `default`, returning the model unchanged, so no signature change ⇒ the key is a
// phantom in that view. Multiple probes (start + advanced position) give
// boundary-sensitive motions (k/g/↑ at the top, j/G/↓ at the bottom) room to move
// in at least one probe.
func kbEffect(probes []Model, msg tea.KeyPressMsg) bool {
	for _, base := range probes {
		// Capture the signature BEFORE Update: some views (authoring) mutate shared
		// pointer sub-state in place, so reading base again after Update would see
		// the mutation on both sides and hide the effect.
		before := kbSig(base)
		after, _ := base.Update(msg)
		if before != kbSig(after.(Model)) {
			return true
		}
	}
	return false
}

// kbEnter drives a fresh dashboard model through a sequence of keys so a view is
// reached via its REAL entry path (initializing that view's sub-state), then
// returns the resulting model. The first-run Quick-Wins card is dismissed up
// front (it swallows the first keypress by design, model.go), and the dashboard
// is sized short so its scroll keys have overflow to act on.
func kbEnter(steps ...string) Model {
	m := sizeModel(NewModel(fixtureSnapshot(), true), 100, 12)
	m.showFirstRun = false // else the first nav key just dismisses the card
	// A non-nil persister so the menu 'a' key opens the authoring form (it is a
	// no-op when authorSave is nil), and action-options on the fixture recs so the
	// detail/action views have content to move through (currentActions reads these).
	m.authorSave = func(registry.Recommendation) (string, error) { return "", nil }
	for i := range m.snap.Catalog {
		m.snap.Catalog[i].ActionOptions = []string{"View details", "Install (mock)", "Mark active (mock)"}
	}
	for _, s := range steps {
		m = kbFeed(m, s)
	}
	return m
}

// kbProbes returns positioned probe models for a view: the entered model plus one
// advanced a few rows down (so backward/first motions have room), plus — for the
// compare view — one with column focus moved right (so h/← have room).
func kbProbes(name string, m Model) []Model {
	adv := kbFeed(kbFeed(kbFeed(m, "j"), "j"), "j")
	probes := []Model{m, adv}
	if name == "compare" {
		// Column-focus motions (h/l/←/→) need room in both directions regardless of
		// the entry focus: one probe with focus moved left, one moved right.
		probes = append(probes, kbFeed(m, "l"), kbFeed(m, "h"))
	}
	return probes
}

// kbAllow lists advertised keys the effect-guard cannot exercise against the
// test fixture, each with the reason it is informational or verified elsewhere.
// Keyed by "<view>:<token>". The allowlist is intentionally small and auditable —
// every entry names a real handler or an informational surface, never hides a
// phantom. (Views are numbered by their viewState iota; see help.go/model.go.)
var kbAllow = map[string]string{
	// Mouse verbs are not key presses; they are covered by the mouse-reorder and
	// settings-slider tests (menu_mouse_reorder_test.go, settings mouse cases).
	"any:wheel": "mouse event, not a keypress",
	"any:mouse": "mouse event, not a keypress",
	"any:click": "mouse event, not a keypress",
	"any:drag":  "mouse event, not a keypress",
	// The "Release notes" label documents that the settings Release-notes ROW
	// opens on enter; it is not itself a key (enter is exercised in settings).
	"any:Release": "informational label (settings release-notes row), not a key",
	"any:notes":   "informational label (settings release-notes row), not a key",
	// The settings adjust keys are advertised globally with the note "in
	// settings:" but only act in viewSettings; they are effect-verified there via
	// the "h / l · ←/→ · -/+" binding, so the global copies are covered.
	"global:left":  "settings-scoped; effect-verified under viewSettings adjust keys",
	"global:right": "settings-scoped; effect-verified under viewSettings adjust keys",
	"global:-":     "settings-scoped; effect-verified under viewSettings adjust keys",
	"global:+":     "settings-scoped; effect-verified under viewSettings adjust keys",
}

// kbViews is the driven view catalog: a label, the model reached via its real
// entry path, and the viewState it should be in. Views whose lists are empty in
// the fixture (messages/thread/friends) still initialize their handlers; their
// data-dependent motions are allowlisted per-view below.
func kbViews() []struct {
	name  string
	model Model
} {
	return []struct {
		name  string
		model Model
	}{
		{"dashboard", kbEnter()},
		{"menu", kbEnter("m")},
		{"detail", kbEnter("m", "enter")},
		{"action", kbEnter("m", "enter", "enter")},
		{"compare", kbEnter("c", "a")}, // pre-add a column so h/l focus has room
		{"rating", kbEnter("r")},
		{"settings", kbEnter("S")},
		{"authoring", kbEnter("m", "a")},
		{"messages", kbEnter("M")},
		{"friends", kbEnter("P")},
	}
}

// TestKeybindingsGuard_OverlayKeysResolve is the exhaustive help↔handler guard:
// every key in every view's help overlay (this-view bindings + the global groups)
// must produce an observable effect in that view, or be allowlisted with a
// reason. Adding a phantom binding to help.go (a key no handler answers) makes
// this test fail — proven by TestKeybindingsGuard_DetectsPhantom below.
func TestKeybindingsGuard_OverlayKeysResolve(t *testing.T) {
	// Per-view data-dependent motions with real handlers that no-op on the empty
	// fixture list (verified by reading updateMessages/updateThread/updateFriendsView).
	perViewAllow := map[string]string{
		"dashboard:n": "jump-to-next-actionable; handler at updateDashboard 'n' → jumpTo; no jump targets in fixture",
		"dashboard:N": "jump-to-prev-actionable; handler at updateDashboard 'N' → jumpTo; no jump targets in fixture",
		"messages:n":  "compose chat to admin; handler at updateMessages 'n' → startMsgCompose; inert w/o admin DI",
		"messages:F":  "send feedback; handler at updateMessages 'F' → startMsgCompose; inert w/o admin DI",
		// The authoring form delegates every editing key to RecAuthor.handleKey
		// (updateAuthoring, model.go); its focus/text state is pointer-hidden and
		// color-only, so a structural+render signature can't see the change. These
		// keys are effect-verified directly against handleKey in recauthor_test.go;
		// the guard still proves the authoring view is reached and routes (esc → cancel
		// is effect-detected). ctrl+s on the empty fixture form is a no-op by design
		// (invalid ⇒ handleKey returns false ⇒ no view change).
		"authoring:tab":       "field focus move; updateAuthoring → RecAuthor.handleKey; covered by recauthor_test.go",
		"authoring:shift+tab": "field focus move; updateAuthoring → RecAuthor.handleKey; covered by recauthor_test.go",
		"authoring:enter":     "newline in a text area; updateAuthoring → RecAuthor.handleKey; covered by recauthor_test.go",
		"authoring:backspace": "delete a char; updateAuthoring → RecAuthor.handleKey; covered by recauthor_test.go",
		"authoring:ctrl+s":    "save/validate; updateAuthoring → RecAuthor.handleKey; empty-form save no-ops; covered by recauthor_test.go",
		"messages:up":         "list motion; handler at updateMessages; inert on empty thread list",
		"messages:k":          "list motion; handler at updateMessages; inert on empty thread list",
		"messages:down":       "list motion; handler at updateMessages; inert on empty thread list",
		"messages:j":          "list motion; handler at updateMessages; inert on empty thread list",
		"messages:enter":      "opens a thread; handler at updateMessages; inert with no thread",
		"messages:l":          "opens a thread; handler at updateMessages; inert with no thread",
		"messages:right":      "opens a thread; handler at updateMessages; inert with no thread",
		"messages:r":          "async inbox refresh; handler at updateMessages case 'r' (command-only)",
		"friends:up":          "list motion; handler at updateFriendsView; inert on empty friend list",
		"friends:k":           "list motion; handler at updateFriendsView; inert on empty friend list",
		"friends:down":        "list motion; handler at updateFriendsView; inert on empty friend list",
		"friends:j":           "list motion; handler at updateFriendsView; inert on empty friend list",
		"friends:r":           "async friend-list refresh; handler at updateFriendsView case 'r' (command-only)",
	}

	for _, v := range kbViews() {
		probes := kbProbes(v.name, v.model)
		for _, kb := range v.model.viewBindings() {
			checkBindingKeys(t, v.name, probes, kb.keys, perViewAllow)
		}
	}
	// Global groups are handled before per-view dispatch (Update), so they are
	// verified once against a live dashboard model where every global is active.
	dashProbes := kbProbes("dashboard", kbEnter())
	for _, g := range globalGroups() {
		for _, kb := range g.keys {
			checkBindingKeys(t, "global", dashProbes, kb.keys, nil)
		}
	}
}

// checkBindingKeys asserts every token in a help "keys" field resolves to a
// non-noop handler in one of the probe models, consulting the global kbAllow and
// a per-context allow map first.
func checkBindingKeys(t *testing.T, view string, probes []Model, keys string, extra map[string]string) {
	t.Helper()
	for _, tok := range kbTokens(keys) {
		if reason, ok := kbAllow["any:"+tok]; ok {
			t.Logf("[%s] %q allowed: %s", view, tok, reason)
			continue
		}
		if reason, ok := kbAllow[view+":"+tok]; ok {
			t.Logf("[%s] %q allowed: %s", view, tok, reason)
			continue
		}
		if extra != nil {
			if reason, ok := extra[view+":"+tok]; ok {
				t.Logf("[%s] %q allowed: %s", view, tok, reason)
				continue
			}
		}
		msg, dispatchable := kbMsgFor(tok)
		if !dispatchable {
			t.Logf("[%s] %q treated as informational (not a single key)", view, tok)
			continue
		}
		if !kbEffect(probes, msg) {
			t.Errorf("[%s] advertised key %q resolves to NO handler (phantom binding) — "+
				"either wire it, remove the help line, or allowlist it with a reason", view, tok)
		}
	}
}

// TestKeybindingsGuard_FooterKeysDocumented proves each footer legend advertises
// only keys that the help overlay also documents for that view — the overlay
// keys are handler-verified by the test above, so a footer key that is in the
// overlay is transitively handled, and a footer key that DRIFTS out of the
// overlay (a footer-only phantom) is caught here.
func TestKeybindingsGuard_FooterKeysDocumented(t *testing.T) {
	globalToks := map[string]bool{}
	for _, g := range globalGroups() {
		for _, kb := range g.keys {
			for _, tok := range kbTokens(kb.keys) {
				globalToks[tok] = true
			}
		}
	}
	for _, v := range kbViews() {
		overlay := map[string]bool{}
		for k := range globalToks {
			overlay[k] = true
		}
		for _, kb := range v.model.viewBindings() {
			for _, tok := range kbTokens(kb.keys) {
				overlay[tok] = true
			}
		}
		footer := plain(footerFor(v.model.view))
		for _, tok := range footerKeyTokens(footer) {
			if _, informational := kbMsgFor(tok); !informational {
				continue // mouse/label token — not a dispatchable key
			}
			if !overlay[tok] {
				t.Errorf("[%s] footer advertises key %q not documented in the help overlay "+
					"(footer/overlay drift)", v.name, tok)
			}
		}
	}
}

// footerKeyTokens extracts the key tokens from a footer legend. The footer is
// "<keyspec> <words> · <keyspec> <words> · …"; the first field of each " · "
// segment is its key-spec, plus any interior field that is itself a "/"-joined
// alternative group (e.g. "-/+"). Description words are ignored.
func footerKeyTokens(footer string) []string {
	var out []string
	for _, seg := range strings.Split(footer, "·") {
		fields := strings.Fields(seg)
		for i, f := range fields {
			isKeySpec := false
			switch {
			case f == "/": // a bare separator between two key groups
				continue
			case strings.Contains(f, "/"): // n/N, esc/b, ↑/↓, -/+, ←/→
				isKeySpec = true
			case i == 0: // the leading key-spec of the segment
				isKeySpec = true
			}
			if !isKeySpec {
				continue
			}
			out = append(out, kbTokens(f)...)
		}
	}
	return out
}

// TestKeybindingsGuard_DetectsPhantom is the guard's own red-proof: it shows the
// effect-detector correctly classifies an UNHANDLED key as a no-op, so a real
// phantom binding added to help.go would fail TestKeybindingsGuard_OverlayKeysResolve.
// 'Z' is bound in no view; feeding it to the menu (which does NOT forward unknown
// keys to a viewport) must produce no effect.
func TestKeybindingsGuard_DetectsPhantom(t *testing.T) {
	menu := kbEnter("m")
	if menu.view != viewMenu {
		t.Fatalf("setup: expected viewMenu, got %v", menu.view)
	}
	probes := kbProbes("menu", menu)
	msg, _ := kbMsgFor("Z")
	if kbEffect(probes, msg) {
		t.Fatal("effect-detector reported an effect for the unbound key 'Z'; the guard " +
			"would then MISS a real phantom binding")
	}
	// And a genuinely-bound menu key ('j', move selection) MUST register an effect,
	// so the detector is not simply always-false.
	if jm, _ := kbMsgFor("j"); !kbEffect(probes, jm) {
		t.Fatal("effect-detector missed the real 'j' menu-motion handler")
	}
}
