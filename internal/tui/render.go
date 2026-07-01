// Package tui is frontend-candidate #1: the Charm v2 terminal renderer. It is
// one frontend behind a clear seam (VAL-ARCH-003) — it consumes ONLY the core
// snapshot type and the standard library, and the core never imports it
// (VAL-ARCH-001). An alternate frontend (Node+Ink, Python+Textual, ...) would
// consume the same snapshot/JSON contract without touching the core.
//
// Rendering is split into pure string builders (this file: banner + panels)
// and an interactive bubbletea program (model.go / run.go). Every number shown
// comes from the snapshot — this frontend computes none of the economics.
package tui

import (
	"fmt"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"

	"tokenomics/internal/core/snapshot"
)

// Dashboard renders the full snapshot as a static, non-interactive dashboard
// string (banner + subtitle + panels) in the default banner font. It requires no
// TTY, so it doubles as the plain/piped output and as the deterministic surface
// for tests. The interactive program (model.go) reuses the same panel builders.
func Dashboard(s snapshot.Snapshot) string { return DashboardWithFont(s, DefaultBannerFont) }

// DashboardWithFont is Dashboard with an explicit banner font (used by the
// --font flag for piped/plain output). An unknown font falls back safely.
func DashboardWithFont(s snapshot.Snapshot, font string) string {
	return lipgloss.JoinVertical(lipgloss.Left,
		BannerFull(font, false, 0),
		subtitleStyle.Render("diagnose and optimize your AI-harness token economics"),
		kpiStrip(s, 0),
		"",
		panelsView(s, 0, Spotlight{}),
	)
}

// panelsView lays out the four dashboard panels (system/info, usage, rating &
// savings, recommendations) — the scrollable body of the interactive program and
// the tail of the static Dashboard.
//
// It is responsive to terminal width (#21): when the terminal is wide enough to
// seat two panels side by side, it renders a 2-column grid — more information per
// line and less vertical scrolling — and otherwise stacks them in a single
// column. The threshold is measured from the panels' own natural widths (not a
// magic constant), so panels never wrap or truncate; width==0 (static/piped
// output) always stacks, preserving the plain-text layout.
func panelsView(s snapshot.Snapshot, width int, spot Spotlight) string {
	sys := systemPanel(s)
	use := usagePanel(s, spot) // #10 spotlight filter applied to the per-model table
	rat := ratingPanel(s)
	rec := recommendationsPanel(s)

	const gap = 2
	spacer := strings.Repeat(" ", gap)
	// Each pair goes side by side independently when it alone fits the width, so a
	// merely-wide terminal already benefits from the narrower pair even if the wider
	// pair still stacks — and nothing ever overflows or wraps.
	pair := func(a, b string) string {
		if width >= lipgloss.Width(a)+gap+lipgloss.Width(b) {
			return lipgloss.JoinHorizontal(lipgloss.Top, a, spacer, b)
		}
		return lipgloss.JoinVertical(lipgloss.Left, a, b)
	}
	return lipgloss.JoinVertical(lipgloss.Left, pair(sys, use), pair(rat, rec))
}

// ---------------------------------------------------------------------------
// DASH-001: system / info panel
// ---------------------------------------------------------------------------

func systemPanel(s snapshot.Snapshot) string {
	var b strings.Builder

	fmt.Fprintf(&b, "%s %s/%s · host %s\n",
		labelStyle.Render("os    "), valueStyle.Render(s.System.OS), s.System.Arch, s.System.Hostname)
	fmt.Fprintf(&b, "%s tokenomics %s (%s) · %s\n",
		labelStyle.Render("build "), s.System.ToolVersion, s.System.GoVersion,
		s.GeneratedAt.Format("2006-01-02 15:04 MST"))

	b.WriteString("\n" + labelStyle.Render("harnesses") + "\n")
	if !anyHarnessPresent(s) {
		b.WriteString("  " + warnStyle.Render("no AI harness detected — install Claude Code or Codex to populate usage") + "\n")
	}
	for _, h := range s.Harnesses {
		b.WriteString("  " + harnessLine(h) + "\n")
	}

	b.WriteString("\n" + labelStyle.Render("daily drivers") + " " + dailyDrivers(s))
	return panel("System / info", strings.TrimRight(b.String(), "\n"))
}

// harnessLine renders one harness: a green/○ presence mark, name, version, auth
// mode + plan, and resolved path. Missing pieces degrade to "unknown"/blank so
// an absent harness never crashes or shows garbage (EMPTY-001).
func harnessLine(h snapshot.HarnessUsage) string {
	mark := dimStyle.Render("○")
	if h.Present {
		mark = okStyle.Render("●")
	}
	name := fmt.Sprintf("%-8s", h.Name)
	ver := h.Version
	if ver == "" {
		ver = "—"
	}
	auth := h.AuthMode
	if auth == "" {
		auth = "unknown"
	}
	plan := h.Plan
	if plan == "" {
		plan = "unknown"
	}
	line := fmt.Sprintf("%s %s %-10s %s · %s", mark, valueStyle.Render(name), ver,
		dimStyle.Render("auth "+auth), dimStyle.Render("plan "+plan))
	if h.Path != "" {
		line += " " + dimStyle.Render("["+shortenPath(h.Path)+"]")
	}
	return line
}

// dailyDrivers reports the detected daily-driver harness·model pairs: for each
// present harness with usage, its top model by token volume. It is derived from
// the snapshot only. Degrades to "unknown" when nothing is detected.
func dailyDrivers(s snapshot.Snapshot) string {
	var drivers []string
	for _, h := range s.Harnesses {
		if !h.Present {
			continue
		}
		top := topModel(h)
		if top == "" {
			drivers = append(drivers, h.Name)
			continue
		}
		drivers = append(drivers, h.Name+"·"+top)
	}
	if len(drivers) == 0 {
		return dimStyle.Render("unknown")
	}
	return accentStyle.Render(strings.Join(drivers, " · "))
}

func topModel(h snapshot.HarnessUsage) string {
	best := ""
	var bestTok int64 = -1
	for _, m := range h.Models {
		if m.Tokens.TotalTokens > bestTok {
			best, bestTok = m.Model, m.Tokens.TotalTokens
		}
	}
	return best
}

// ---------------------------------------------------------------------------
// DASH-002: usage panel — cost & tokens for 1D/1W/1M/Total + per-model
// ---------------------------------------------------------------------------

func usagePanel(s snapshot.Snapshot, spot Spotlight) string {
	var b strings.Builder

	fmt.Fprintf(&b, "%s\n", dimStyle.Render(fmt.Sprintf("%-8s %-12s %s", "window", "tokens", "cost")))
	for _, row := range []struct {
		label string
		win   snapshot.WindowSummary
	}{
		{"1D", s.Windows.Day},
		{"1W", s.Windows.Week},
		{"1M", s.Windows.Month},
		{"Total", s.Windows.Total},
	} {
		fmt.Fprintf(&b, "%-8s %-12s %s\n",
			valueStyle.Render(row.label), fmtTokens(row.win.Tokens.TotalTokens), fmtUSD(row.win.CostUSD))
	}

	b.WriteString("\n" + labelStyle.Render("per model") + "\n")
	rows := perModelRows(s)
	if len(rows) == 0 {
		b.WriteString("  " + warnStyle.Render("no usage recorded yet — nothing to price") + "\n")
	}
	// #10 Type-Ahead Model Spotlight: when the filter is open, show a prompt line with
	// a live match tally beneath the header.
	if spot.Active() {
		matched := 0
		for _, r := range rows {
			if SpotlightMatch(spot.Query(), r.name) {
				matched++
			}
		}
		b.WriteString(spot.PromptLine(matched, len(rows)) + "\n")
	}
	// Cost heat-coloring: each row's cost figure is tinted by its share of total
	// spend (green cheap → amber → red dominant) so the big spenders pop. The
	// number itself is unchanged and degrades cleanly on no-color terminals.
	var totalCost float64
	for _, r := range rows {
		totalCost += r.cost
	}
	for _, r := range rows {
		share := 0.0
		if totalCost > 0 {
			share = r.cost / totalCost
		}
		cost := heatStyle(share).Render(fmtUSD(r.cost))
		// #10 DecorateRow supplies its own 2-col gutter (accent marker for matches,
		// blanks otherwise) and dims non-matching rows; drop the old "  " indent.
		body := fmt.Sprintf("%-28s %-12s %s", r.name, fmtTokens(r.tokens), cost)
		b.WriteString(spot.DecorateRow(body, r.name) + "\n")
	}

	// Trailing daily trend strip — a single toggle-selected metric sparkline (#4:
	// $/day · tokens/day · cache-read-share/day, cycled via CycleSparkMetric) with
	// inline anomaly-spike annotation (#19). Omitted on the empty state, and
	// degrading to a note with fewer than two days of usage.
	if trend := trendSection(s); trend != "" {
		b.WriteString("\n" + labelStyle.Render("trend (daily)") + "\n" + trend + "\n")
	}
	return panel("Usage · cost & tokens", strings.TrimRight(b.String(), "\n"))
}

type modelRow struct {
	name   string
	tokens int64
	cost   float64
}

// perModelRows flattens every harness's per-model usage (incl. Codex) into
// display rows, labelled harness·model.
func perModelRows(s snapshot.Snapshot) []modelRow {
	var rows []modelRow
	for _, h := range s.Harnesses {
		for _, m := range h.Models {
			name := h.Name + "·" + m.Model
			if m.Effort != "" {
				name += " (" + m.Effort + ")"
			}
			rows = append(rows, modelRow{name: name, tokens: m.Tokens.TotalTokens, cost: m.CostUSD})
		}
	}
	return rows
}

// ---------------------------------------------------------------------------
// DASH-003: optimization-rating + tokens-saved panel (#, %, $)
// ---------------------------------------------------------------------------

func ratingPanel(s snapshot.Snapshot) string {
	var b strings.Builder

	grade := s.Rating.Grade
	if grade == "" {
		grade = "N/A"
	}
	if grade == "N/A" {
		fmt.Fprintf(&b, "%s %s\n", labelStyle.Render("rating       "), dimStyle.Render("N/A (no usage yet)"))
	} else {
		fmt.Fprintf(&b, "%s %s  %s\n", labelStyle.Render("rating       "),
			accentStyle.Render(fmt.Sprintf("%d/100", s.Rating.Score)), gradeStyle(grade).Render("("+grade+")"))
	}
	fmt.Fprintf(&b, "%s ×%.2f\n", labelStyle.Render("tokenomics × "), s.Rating.TokenomicsMultiplier)

	// Tokens saved three ways: raw #, %, and $ (all from the core snapshot).
	fmt.Fprintf(&b, "%s %s · %s · %s\n",
		labelStyle.Render("tokens saved "),
		accentStyle.Render(fmtTokens(s.Savings.TokensSaved)),
		accentStyle.Render(fmt.Sprintf("%.1f%%", s.Savings.TokensSavedPct)),
		accentStyle.Render(fmtUSD(s.Savings.TotalUSD)))

	// $ breakdown, each tagged measured vs (estimate) from Savings.Estimates.
	fmt.Fprintf(&b, "%s cache %s · compaction %s · model-swap %s\n",
		labelStyle.Render("  breakdown "),
		savingTag(s, "cache_usd", s.Savings.CacheUSD),
		savingTag(s, "compaction_usd", s.Savings.CompactionUSD),
		savingTag(s, "model_swap_usd", s.Savings.ModelSwapUSD))

	if s.Savings.PlanSubsidyMultiplier > 0 {
		fmt.Fprintf(&b, "%s ×%.2f %s\n", labelStyle.Render("plan subsidy "),
			s.Savings.PlanSubsidyMultiplier, dimStyle.Render("(computed live)"))
	} else {
		fmt.Fprintf(&b, "%s %s\n", labelStyle.Render("plan subsidy "), dimStyle.Render("unknown (no subsidized plan detected)"))
	}

	for _, c := range s.Savings.Caveats {
		b.WriteString(warnStyle.Render("⚠ ") + dimStyle.Render(c) + "\n")
	}
	b.WriteString(dimStyle.Render("press ") + accentStyle.Render("r") + dimStyle.Render(" for the rubric breakdown (per-factor scores + biggest lever)"))
	return panel("Rating & savings", strings.TrimRight(b.String(), "\n"))
}

// savingTag formats a savings dollar figure with a measured/estimate caveat tag
// derived from Savings.Estimates (VAL-UI-DASH-003 caveat labeling).
func savingTag(s snapshot.Snapshot, key string, usd float64) string {
	tag := "measured"
	for _, e := range s.Savings.Estimates {
		if e == key {
			tag = "est"
			break
		}
	}
	style := okStyle
	if tag == "est" {
		style = warnStyle
	}
	return valueStyle.Render(fmtUSD(usd)) + " " + style.Render("("+tag+")")
}

func gradeStyle(grade string) lipgloss.Style {
	switch strings.ToUpper(strings.TrimSpace(grade)) {
	case "A", "B":
		return okStyle
	case "C", "D":
		return warnStyle
	default:
		return dimStyle
	}
}

// ---------------------------------------------------------------------------
// Recommendations (read-only projection; actions are a later scope)
// ---------------------------------------------------------------------------

func recommendationsPanel(s snapshot.Snapshot) string {
	var b strings.Builder
	b.WriteString(dimStyle.Render("green = detected on this machine") + "\n")
	if len(s.Catalog) == 0 {
		b.WriteString("  " + dimStyle.Render("(catalog empty)"))
		return panel("Recommendations", b.String())
	}
	const max = 6
	for i, e := range s.Catalog {
		if i >= max {
			fmt.Fprintf(&b, "  %s\n", dimStyle.Render(fmt.Sprintf("… and %d more", len(s.Catalog)-max)))
			break
		}
		mark := dimStyle.Render("○")
		if e.Present {
			mark = okStyle.Render("●")
		}
		fmt.Fprintf(&b, "  %s %-24s %s %s\n", mark, valueStyle.Render(e.Title),
			dimStyle.Render(e.Category), dimStyle.Render(fmt.Sprintf("×%s", fmtMult(e.EffectiveMult()))))
	}
	return panel("Recommendations", strings.TrimRight(b.String(), "\n"))
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

func anyHarnessPresent(s snapshot.Snapshot) bool {
	for _, h := range s.Harnesses {
		if h.Present {
			return true
		}
	}
	return false
}

// fmtTokens renders a token count compactly (K/M/B/T), never producing NaN.
func fmtTokens(n int64) string {
	f := float64(n)
	switch {
	case n >= 1_000_000_000_000:
		return fmt.Sprintf("%.2fT", f/1e12)
	case n >= 1_000_000_000:
		return fmt.Sprintf("%.2fB", f/1e9)
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", f/1e6)
	case n >= 1_000:
		return fmt.Sprintf("%.1fK", f/1e3)
	default:
		return strconv.FormatInt(n, 10)
	}
}

// fmtUSD renders a dollar amount, widening precision for sub-cent non-zero
// values so small-but-real savings don't collapse to $0.00.
func fmtUSD(v float64) string {
	if v != 0 && v > -0.01 && v < 0.01 {
		return fmt.Sprintf("$%.4f", v)
	}
	return fmt.Sprintf("$%.2f", v)
}

// shortenPath collapses a long absolute path to its trailing segments for a
// compact, non-leaky display (paths are not secrets, but full ones are noisy).
func shortenPath(p string) string {
	parts := strings.Split(p, "/")
	if len(parts) <= 3 {
		return p
	}
	return ".../" + strings.Join(parts[len(parts)-2:], "/")
}

// RenderMarkdown renders a markdown string (e.g. a recommendation detail /
// about text) through Glamour for the interactive frontend. It degrades to the
// raw input if Glamour errors, so callers never fail on rendering.
func RenderMarkdown(md string) string {
	out, err := renderGlamour(md)
	if err != nil {
		return md
	}
	return out
}
