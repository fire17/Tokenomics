package tui

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"tokenomics/internal/core/snapshot"
)

// fixtureSnapshot is a deterministic snapshot with two present harnesses, real
// per-window/per-model usage, savings and a rating, used to prove the panels
// render the snapshot faithfully without touching live machine data.
func fixtureSnapshot() snapshot.Snapshot {
	return snapshot.Snapshot{
		SchemaVersion: "1",
		GeneratedAt:   time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC),
		System:        snapshot.SystemInfo{OS: "darwin", Arch: "arm64", Hostname: "testhost", ToolVersion: "9.9.9", GoVersion: "go1.26.1"},
		Harnesses: []snapshot.HarnessUsage{
			{
				Name: "claude", Present: true, Version: "2.1.197", Path: "/usr/local/bin/claude",
				Plan: "Max 20x", AuthMode: "oauth",
				Models: []snapshot.ModelUsage{
					{Model: "claude-opus-4-8", Tokens: snapshot.TokenTotals{TotalTokens: 77_200_000, CacheReadTokens: 40_000_000}, CostUSD: 180.00},
					{Model: "claude-haiku-4-5", Tokens: snapshot.TokenTotals{TotalTokens: 1_200_000}, CostUSD: 0.02},
				},
				Totals: snapshot.TokenTotals{TotalTokens: 78_400_000, CacheReadTokens: 40_000_000}, CostUSD: 180.02,
			},
			{
				Name: "codex", Present: true, Version: "0.129.0-alpha.15", Plan: "free", AuthMode: "oauth",
				Models: []snapshot.ModelUsage{
					{Model: "gpt-5.5", Effort: "medium", Tokens: snapshot.TokenTotals{TotalTokens: 2_350_000_000}, CostUSD: 30.00},
				},
				Totals: snapshot.TokenTotals{TotalTokens: 2_350_000_000}, CostUSD: 30.00,
			},
		},
		Windows: snapshot.UsageWindows{
			Day:   snapshot.WindowSummary{Tokens: snapshot.TokenTotals{TotalTokens: 83_300_000}, CostUSD: 12.34},
			Week:  snapshot.WindowSummary{Tokens: snapshot.TokenTotals{TotalTokens: 88_400_000}, CostUSD: 13.01},
			Month: snapshot.WindowSummary{Tokens: snapshot.TokenTotals{TotalTokens: 88_400_000}, CostUSD: 13.01},
			Total: snapshot.WindowSummary{Tokens: snapshot.TokenTotals{TotalTokens: 2_440_000_000, CacheReadTokens: 40_000_000}, CostUSD: 210.00},
		},
		Savings: snapshot.Savings{
			CacheUSD: 180.00, PlanSubsidyMultiplier: 0.67, ModelSwapUSD: 2.00,
			CompactionUSD: 5.00, CompactionPct: 70,
			TokensSaved: 40_000_000, TokensSavedPct: 44.0, TotalUSD: 185.00,
			Estimates: []string{"compaction_usd", "model_swap_usd"},
			Caveats: []string{
				"cache_usd is measured from real cache-read tokens",
				"compaction_usd is a CONFIGURABLE ESTIMATE",
			},
		},
		Rating: snapshot.Rating{Score: 51, Grade: "C", TokenomicsMultiplier: 1.30, Components: []snapshot.RatingComponent{
			{Name: "cache_hit", Weight: 30, Score: 60},
			{Name: "model_right_size", Weight: 20, Score: 40},
			{Name: "context_hygiene", Weight: 20, Score: 50},
			{Name: "batch", Weight: 15, Score: 0}, // biggest lever: weight×(100−score) = 1500
			{Name: "plan_utilization", Weight: 15, Score: 100},
		}},
		Detection: snapshot.Detection{AuthMode: "oauth", PlanConfidence: "high"},
		DailySeries: []snapshot.DailyPoint{
			{Date: "2026-06-25", Tokens: 20_000_000, CostUSD: 3.10},
			{Date: "2026-06-26", Tokens: 55_000_000, CostUSD: 7.80},
			{Date: "2026-06-27", Tokens: 12_000_000, CostUSD: 1.90},
			{Date: "2026-06-28", Tokens: 0, CostUSD: 0},
			{Date: "2026-06-29", Tokens: 83_000_000, CostUSD: 11.40},
			{Date: "2026-06-30", Tokens: 40_000_000, CostUSD: 6.20},
			{Date: "2026-07-01", Tokens: 88_400_000, CostUSD: 13.01},
		},
		Catalog: []snapshot.CatalogEntry{
			{ID: "cship", Title: "cship statusline", Category: "skill", Present: true, TokenMultiplier: 1.05},
			{ID: "ponytail", Title: "ponytail", Category: "skill", Present: false, TokenMultiplier: 1.10},
		},
		// Core-derived bottom-line economics: the single highest-leverage move (the
		// status line's mode-1 reads these straight from the snapshot) and the
		// optimization headroom (mode-2's "% wasted" ≈ 100 − rating score).
		NextBestAction: snapshot.NextBestAction{
			RecKey: "ponytail", RecName: "ponytail",
			ProjectedMultiplier: 1.43, ProjectedMonthlyUSDGain: 8.50,
		},
		WastedPct: 49,
	}
}

var sgrFG = regexp.MustCompile(`\x1b\[38[;0-9]*m`)

func plain(s string) string { return ansi.Strip(s) }

func mustContain(t *testing.T, hay, needle, why string) {
	t.Helper()
	if !strings.Contains(hay, needle) {
		t.Errorf("%s: missing %q", why, needle)
	}
}

// BANNER-001: the banner is FIGlet-style large lettering with a color gradient
// (multiple distinct foreground colors across its glyphs).
func TestBanner_GradientAndLettering(t *testing.T) {
	raw := bannerText()
	if strings.Count(raw, "\n") < 3 {
		t.Fatalf("banner should be multi-line FIGlet lettering, got:\n%s", raw)
	}
	b := Banner()
	colors := map[string]struct{}{}
	for _, m := range sgrFG.FindAllString(b, -1) {
		colors[m] = struct{}{}
	}
	if len(colors) < 5 {
		t.Errorf("banner gradient should use many distinct foreground colors, got %d", len(colors))
	}
	if plain(b) != raw {
		t.Errorf("stripping color from Banner() should recover the raw lettering")
	}
}

// DASH-001: system/info panel shows OS, harnesses+versions, account/plan+auth,
// and the detected daily drivers.
func TestDashboard_SystemPanel(t *testing.T) {
	out := plain(Dashboard(fixtureSnapshot()))
	for _, want := range []string{
		"System / info", "darwin", "arm64", "testhost",
		"claude", "2.1.197", "codex", "0.129.0-alpha.15",
		"auth oauth", "plan Max 20x", "plan free",
		"daily drivers", "claude·claude-opus-4-8", "codex·gpt-5.5",
	} {
		mustContain(t, out, want, "DASH-001 system panel")
	}
}

// DASH-002: usage panel shows 1D/1W/1M/Total cost & tokens plus per-model
// (incl. Codex), and the displayed numbers are the snapshot's numbers.
func TestDashboard_UsagePanel_MatchesSnapshot(t *testing.T) {
	s := fixtureSnapshot()
	out := plain(Dashboard(s))
	for _, want := range []string{"Usage · cost & tokens", "1D", "1W", "1M", "Total", "per model"} {
		mustContain(t, out, want, "DASH-002 usage panel")
	}
	// Cross-check: the humanized window totals and costs are exactly those of
	// the snapshot (frontend renders, core computes).
	for _, w := range []snapshot.WindowSummary{s.Windows.Day, s.Windows.Week, s.Windows.Month, s.Windows.Total} {
		mustContain(t, out, fmtTokens(w.Tokens.TotalTokens), "DASH-002 window tokens match snapshot")
		mustContain(t, out, fmtUSD(w.CostUSD), "DASH-002 window cost match snapshot")
	}
	// Per-model incl. Codex, with its cost from the snapshot.
	mustContain(t, out, "codex·gpt-5.5", "DASH-002 per-model incl codex")
	mustContain(t, out, fmtUSD(30.00), "DASH-002 codex model cost from snapshot")
	mustContain(t, out, "claude·claude-opus-4-8", "DASH-002 per-model claude")
}

// DASH-003: rating + tokens-saved (#, %, $) with estimate caveats, all matching
// the core computation.
func TestDashboard_RatingSavings_ThreeWays(t *testing.T) {
	s := fixtureSnapshot()
	out := plain(Dashboard(s))
	mustContain(t, out, "Rating & savings", "DASH-003 panel")
	mustContain(t, out, "51/100", "DASH-003 numeric rating")
	mustContain(t, out, "(C)", "DASH-003 letter grade")
	mustContain(t, out, "×1.30", "DASH-003 tokenomics multiplier")
	// Tokens saved three ways.
	mustContain(t, out, fmtTokens(s.Savings.TokensSaved), "DASH-003 tokens saved as #")
	mustContain(t, out, "44.0%", "DASH-003 tokens saved as %")
	mustContain(t, out, fmtUSD(s.Savings.TotalUSD), "DASH-003 tokens saved as $")
	// Estimate caveat labeling.
	mustContain(t, out, "(measured)", "DASH-003 measured tag")
	mustContain(t, out, "(est)", "DASH-003 estimate tag")
	mustContain(t, out, "⚠", "DASH-003 caveat marker")
	mustContain(t, out, "CONFIGURABLE ESTIMATE", "DASH-003 estimate caveat text")
}

// DASH cross-check: the interactive dashboard and the headless JSON are two
// views of the SAME snapshot — the humanized numbers on screen correspond to
// the raw numbers in --json for the same moment (VAL-UI-DASH-002/003 evidence).
func TestDashboard_MatchesHeadlessJSON(t *testing.T) {
	s := fixtureSnapshot()
	dash := plain(Dashboard(s))
	data, err := s.JSON()
	if err != nil {
		t.Fatalf("snapshot JSON: %v", err)
	}
	js := string(data)

	for _, pair := range []struct {
		jsonFrag string
		screen   string
		why      string
	}{
		{`"total_tokens": 2440000000`, fmtTokens(2_440_000_000), "total window tokens"},
		{`"tokens_saved": 40000000`, fmtTokens(40_000_000), "tokens saved (#)"},
		{`"tokens_saved_pct": 44`, "44.0%", "tokens saved (%)"},
		{`"total_usd": 185`, fmtUSD(185.00), "savings ($)"},
	} {
		if !strings.Contains(js, pair.jsonFrag) {
			t.Errorf("headless JSON missing %s: %q", pair.why, pair.jsonFrag)
		}
		mustContain(t, dash, pair.screen, "dashboard shows "+pair.why+" from the same snapshot")
	}
}

// EMPTY-001: a zero snapshot (no harness, no usage, first run) renders friendly
// states with exit-safe formatting — no panic, no NaN, no blank output.
func TestDashboard_EmptyState_NoCrashNoNaN(t *testing.T) {
	out := Dashboard(snapshot.Snapshot{})
	stripped := plain(out)
	if strings.TrimSpace(stripped) == "" {
		t.Fatal("empty snapshot produced blank output")
	}
	if strings.Contains(stripped, "NaN") || strings.Contains(stripped, "+Inf") {
		t.Errorf("empty state produced NaN/Inf:\n%s", stripped)
	}
	mustContain(t, stripped, "no AI harness detected", "EMPTY-001 absent-harness state")
	mustContain(t, stripped, "no usage recorded yet", "EMPTY-001 no-usage state")
	mustContain(t, stripped, "N/A", "EMPTY-001 rating N/A")
	// The banner still renders on first run. Match its widest line (which is not
	// right-padded away by the vertical join).
	mustContain(t, stripped, widestBannerLine(), "EMPTY-001 banner still present")
}

func widestBannerLine() string {
	longest := ""
	for _, ln := range strings.Split(bannerText(), "\n") {
		if len(ln) > len(longest) {
			longest = ln
		}
	}
	return strings.TrimRight(longest, " ")
}

// A snapshot with an unknown plan/auth degrades to "unknown" rather than
// crashing or showing garbage.
func TestDashboard_UnknownAuthPlan(t *testing.T) {
	s := snapshot.Snapshot{
		Harnesses: []snapshot.HarnessUsage{{Name: "claude", Present: true}},
	}
	out := plain(Dashboard(s))
	mustContain(t, out, "auth unknown", "unknown auth degrades gracefully")
	mustContain(t, out, "plan unknown", "unknown plan degrades gracefully")
}
