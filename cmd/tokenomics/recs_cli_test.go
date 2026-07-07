package main

import (
	"encoding/json"
	"strings"
	"testing"

	"tokenomics/internal/core/registry"
)

// TestRecs_OrderRoundTrip drives the headless recs control surface end-to-end
// through the real run() entrypoint (hermetic HOME/XDG): list, move, order
// read-back, reset, and the unknown-id error path — the CLI half of Goal 3b.
func TestRecs_OrderRoundTrip(t *testing.T) {
	hermeticHome(t)

	// list yields the catalog in default order (plan-arbitrage is pinned top).
	code, out, errOut := captureRun(t, "recs", "list")
	if code != 0 {
		t.Fatalf("recs list exit=%d stderr=%s", code, errOut)
	}
	if !strings.Contains(out, "plan-arbitrage") {
		t.Fatalf("recs list missing plan-arbitrage:\n%s", out)
	}
	firstLine := strings.SplitN(strings.TrimSpace(out), "\n", 2)[0]
	if !strings.Contains(firstLine, "plan-arbitrage") {
		t.Errorf("expected plan-arbitrage first, got %q", firstLine)
	}

	// move it down to position 3, then confirm the persisted order read-back.
	if code, _, errOut = captureRun(t, "recs", "move", "plan-arbitrage", "3"); code != 0 {
		t.Fatalf("recs move exit=%d stderr=%s", code, errOut)
	}
	_, order, _ := captureRun(t, "recs", "order")
	lines := strings.Split(strings.TrimSpace(order), "\n")
	if len(lines) < 3 || lines[2] != "plan-arbitrage" {
		t.Fatalf("after move to 3, order[2] should be plan-arbitrage, got:\n%s", order)
	}

	// list now reflects the custom order.
	_, out, _ = captureRun(t, "recs", "list")
	if strings.HasPrefix(strings.TrimSpace(out), " 1  plan-arbitrage") {
		t.Errorf("plan-arbitrage should no longer be first after move:\n%s", out)
	}

	// reset clears the custom order.
	if code, _, _ = captureRun(t, "recs", "reset"); code != 0 {
		t.Fatalf("recs reset exit=%d", code)
	}
	_, order, _ = captureRun(t, "recs", "order")
	if strings.TrimSpace(order) != "" {
		t.Errorf("after reset, order should be empty, got:\n%s", order)
	}

	// unknown id → usage error (exit 2).
	if code, _, _ = captureRun(t, "recs", "move", "does-not-exist", "1"); code != 2 {
		t.Errorf("recs move unknown-id exit=%d, want 2", code)
	}
	// unknown subcommand → exit 2.
	if code, _, _ = captureRun(t, "recs", "frobnicate"); code != 2 {
		t.Errorf("recs frobnicate exit=%d, want 2", code)
	}
}

// TestRecs_OrderExplicitList sets the full order via a comma-joined arg and
// confirms `recs order` reads it back verbatim.
func TestRecs_OrderExplicitList(t *testing.T) {
	hermeticHome(t)
	if code, _, errOut := captureRun(t, "recs", "order", "auto-compaction,plan-arbitrage"); code != 0 {
		t.Fatalf("recs order set exit=%d stderr=%s", code, errOut)
	}
	_, out, _ := captureRun(t, "recs", "order")
	got := strings.Split(strings.TrimSpace(out), "\n")
	if len(got) != 2 || got[0] != "auto-compaction" || got[1] != "plan-arbitrage" {
		t.Errorf("order read-back = %v, want [auto-compaction plan-arbitrage]", got)
	}
}

// TestRecsAdd_HappyPathMergesIntoList drives the headless authoring verb end to
// end: a valid `recs add` saves the rec (exit 0) and it then appears in `recs
// list`, proving the authored-recs store merges into the catalog the SAME way a
// TUI-authored rec does (LoadCatalog Upsert, providers/catalog.go). Hermetic
// HOME/XDG so the write lands only in a temp config dir, never ~/.config.
func TestRecsAdd_HappyPathMergesIntoList(t *testing.T) {
	hermeticHome(t)

	code, out, errOut := captureRun(t, "recs", "add",
		"--title", "My Local Rec", "--multiplier", "1.25", "--description", "does a thing")
	if code != 0 {
		t.Fatalf("recs add exit=%d stderr=%s", code, errOut)
	}
	if !strings.Contains(out, `"my-local-rec"`) {
		t.Errorf("recs add stdout should confirm the derived id, got:\n%s", out)
	}

	// The authored rec now surfaces in the catalog listing (downstream merge).
	code, list, errOut := captureRun(t, "recs", "list")
	if code != 0 {
		t.Fatalf("recs list exit=%d stderr=%s", code, errOut)
	}
	if !strings.Contains(list, "my-local-rec") {
		t.Errorf("authored rec should appear in `recs list`, got:\n%s", list)
	}
}

// TestRecsAdd_JSONShape asserts the --json echo reflects the SAME normalization
// the store applied (NormalizeAuthored): the id is derived from the title, the
// authored defaults are filled (category/confidence/rank/source), the point
// multiplier is carried, and the three mock action-options mirror the TUI form —
// so a CLI-authored rec is indistinguishable from an interactive one.
func TestRecsAdd_JSONShape(t *testing.T) {
	hermeticHome(t)

	code, out, errOut := captureRun(t, "recs", "add",
		"--title", "Jsonny Rec", "--multiplier", "1.4", "--description", "json shape", "--json")
	if code != 0 {
		t.Fatalf("recs add --json exit=%d stderr=%s", code, errOut)
	}
	var rec registry.Recommendation
	if err := json.Unmarshal([]byte(out), &rec); err != nil {
		t.Fatalf("recs add --json stdout is not a Recommendation: %v\n%s", err, out)
	}
	if rec.ID != "jsonny-rec" {
		t.Errorf("id = %q, want jsonny-rec (derived from title)", rec.ID)
	}
	if rec.Category != "authored" || rec.Confidence != "low" || rec.Source != "authored" || rec.Rank != 100 {
		t.Errorf("authored defaults not filled: category=%q confidence=%q source=%q rank=%d",
			rec.Category, rec.Confidence, rec.Source, rec.Rank)
	}
	if rec.EffectiveMultiplier != 1.4 {
		t.Errorf("effective_multiplier = %v, want 1.4", rec.EffectiveMultiplier)
	}
	if len(rec.ActionOptions) != 3 {
		t.Errorf("action_options = %v, want the 3 mock options mirroring the TUI form", rec.ActionOptions)
	}
}

// TestRecsAdd_ErrorPaths is table-driven over the usage/validation/collision
// class (all exit 2 per the verb convention): an invalid multiplier band, a
// missing required multiplier, a duplicate authored id, and a collision with a
// shipped id. Each is REUSED validation (registry.Validate / usercatalog.Add's
// Reserved + duplicate guards) — the CLI never reimplements it.
func TestRecsAdd_ErrorPaths(t *testing.T) {
	cases := []struct {
		name    string
		args    []string
		setup   []string // an add to run first (e.g. to create a duplicate)
		wantErr string   // substring the stderr must contain
	}{
		{
			name:    "invalid multiplier band (min>max)",
			args:    []string{"recs", "add", "--title", "Bad Band", "--multiplier", "1.3", "--description", "bad", "--multiplier-min", "1.5", "--multiplier-max", "1.1"},
			wantErr: "exceeds max",
		},
		{
			name:    "missing required multiplier",
			args:    []string{"recs", "add", "--title", "No Mult", "--description", "no mult"},
			wantErr: "multiplier must be",
		},
		{
			name:    "duplicate authored id",
			setup:   []string{"recs", "add", "--title", "Dup Rec", "--multiplier", "1.2", "--description", "first"},
			args:    []string{"recs", "add", "--title", "Dup Rec", "--multiplier", "1.2", "--description", "second"},
			wantErr: "already authored",
		},
		{
			name:    "collision with a shipped id",
			args:    []string{"recs", "add", "--title", "plan arbitrage", "--multiplier", "1.2", "--description", "shadow attempt"},
			wantErr: "collides with a shipped",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hermeticHome(t)
			if len(tc.setup) > 0 {
				if code, _, errOut := captureRun(t, tc.setup...); code != 0 {
					t.Fatalf("setup add exit=%d stderr=%s", code, errOut)
				}
			}
			code, _, errOut := captureRun(t, tc.args...)
			if code != 2 {
				t.Errorf("exit=%d, want 2 (usage/validation/collision); stderr=%s", code, errOut)
			}
			if !strings.Contains(errOut, tc.wantErr) {
				t.Errorf("stderr should mention %q, got:\n%s", tc.wantErr, errOut)
			}
		})
	}
}

// TestRecs_ListAndStatusShowSavingsAndScope proves the display feature end to end
// through the real run() entrypoint: `recs list` and `recs status` both render the
// programmatic savings % (computed from the multiplier, never hand-typed) and the
// shipped scope one-liner. Semble's scope is fire17's canonical example.
func TestRecs_ListAndStatusShowSavingsAndScope(t *testing.T) {
	hermeticHome(t)

	code, list, errOut := captureRun(t, "recs", "list")
	if code != 0 {
		t.Fatalf("recs list exit=%d stderr=%s", code, errOut)
	}
	// The scope one-liner and a percent column both appear.
	if !strings.Contains(list, "Saves on all code lookups (replaces grep/find)") {
		t.Errorf("recs list missing semble scope one-liner, got:\n%s", list)
	}
	if !strings.Contains(list, "%") {
		t.Errorf("recs list missing a savings %% column, got:\n%s", list)
	}
	// plan-arbitrage is ×40 → 98% saving, computed from the multiplier.
	if !strings.Contains(list, "98%") {
		t.Errorf("recs list should show plan-arbitrage's computed 98%%, got:\n%s", list)
	}

	code, status, errOut := captureRun(t, "recs", "status")
	if code != 0 {
		t.Fatalf("recs status exit=%d stderr=%s", code, errOut)
	}
	if !strings.Contains(status, "Saves on all code lookups (replaces grep/find)") {
		t.Errorf("recs status text missing semble scope, got:\n%s", status)
	}
}

// TestRecsAdd_ScopeRoundTrips confirms an authored rec's --scope flag flows into
// the saved Recommendation (and thus downstream into the catalog display).
func TestRecsAdd_ScopeRoundTrips(t *testing.T) {
	hermeticHome(t)

	code, out, errOut := captureRun(t, "recs", "add",
		"--title", "Scopey Rec", "--multiplier", "2", "--description", "scope test",
		"--scope", "Saves on widgets (does the thing)", "--json")
	if code != 0 {
		t.Fatalf("recs add --json exit=%d stderr=%s", code, errOut)
	}
	var rec registry.Recommendation
	if err := json.Unmarshal([]byte(out), &rec); err != nil {
		t.Fatalf("recs add --json stdout is not a Recommendation: %v\n%s", err, out)
	}
	if rec.Scope != "Saves on widgets (does the thing)" {
		t.Errorf("scope = %q, want the flag value", rec.Scope)
	}
	// It renders in the list with its ×2 → 50% computed saving.
	code, list, _ := captureRun(t, "recs", "list")
	if code != 0 || !strings.Contains(list, "Saves on widgets (does the thing)") {
		t.Errorf("authored scope should appear in recs list, got:\n%s", list)
	}
}

// TestRecsAdd_Help confirms `recs add --help` prints the usage banner and exits
// 0 (flag.ErrHelp is mapped to a clean exit), so an agent can discover the flags
// non-interactively.
func TestRecsAdd_Help(t *testing.T) {
	hermeticHome(t)
	code, _, errOut := captureRun(t, "recs", "add", "--help")
	if code != 0 {
		t.Fatalf("recs add --help exit=%d, want 0", code)
	}
	if !strings.Contains(errOut, "Author a new local recommendation") {
		t.Errorf("--help should print the authoring usage banner, got:\n%s", errOut)
	}
}
