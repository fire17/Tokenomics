package tui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"tokenomics/internal/core/snapshot"
)

// statusMode is the bottom-status-line candidate: three modes the user cycles
// through (the '.' key) to pick a favorite default, persisted to the profile.
type statusMode int

const (
	statusNextAction statusMode = iota // the single highest-leverage move + $/mo
	statusLiveValue                    // live tokenomics ×, projection, % wasted
	statusContext                      // harness/plan/model + watch/dev + clock
	statusModeCount
)

// statusModeName is the short label for a mode (footer hint / tests).
func statusModeName(m statusMode) string {
	switch m {
	case statusLiveValue:
		return "value"
	case statusContext:
		return "context"
	default:
		return "action"
	}
}

// statusBarStyle is the persistent bottom bar: a subtle full-width band that
// carries contextual detail about whatever item is currently focused.
var (
	statusBarStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#E6E8F0")).
			Background(colBorder)
	statusBarKeyStyle = lipgloss.NewStyle().
				Foreground(colAccent).
				Background(colBorder).
				Bold(true)
)

// fmtMult formats a tokenomics multiplier compactly: trailing zeros trimmed but
// always at least one decimal (so ×40 reads as "40.0", while 3.36 stays "3.36").
func fmtMult(v float64) string {
	s := strconv.FormatFloat(v, 'f', 2, 64)
	s = strings.TrimRight(s, "0")
	s = strings.TrimRight(s, ".")
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return s
}

// focusedEntry returns the catalog entry the current view has focused/selected —
// the menu/detail/action cursor, or the comparison view's selected row — so the
// status bar can describe exactly what the user is looking at. The dashboard has
// no per-item focus, so it reports ok=false and the bar shows a summary instead.
func (m Model) focusedEntry() (snapshot.CatalogEntry, bool) {
	if len(m.snap.Catalog) == 0 {
		return snapshot.CatalogEntry{}, false
	}
	var idx int
	switch m.view {
	case viewMenu, viewDetail, viewAction:
		idx = m.menuIdx
	case viewCompare:
		idx = m.compareRow
	default:
		return snapshot.CatalogEntry{}, false
	}
	if idx < 0 || idx >= len(m.snap.Catalog) {
		return snapshot.CatalogEntry{}, false
	}
	return m.snap.Catalog[idx], true
}

// statusBarView renders the persistent bottom status band pinned as the very last
// line — a cyclable 3-mode candidate ('.' cycles; the choice persists as the
// default). The band always spans the full terminal width and is a single row
// (content is truncated ANSI-aware, never wrapped).
func (m Model) statusBarView() string {
	w := m.width
	if w <= 0 {
		w = 80
	}
	var content string
	switch m.statusMode {
	case statusLiveValue:
		content = m.statusLiveValue()
	case statusContext:
		content = m.statusContext()
	default:
		content = m.statusNextAction()
	}
	line := " " + content
	if ansi.StringWidth(line) > w {
		line = ansi.Truncate(line, w, "")
	}
	if pad := w - ansi.StringWidth(line); pad > 0 {
		line += strings.Repeat(" ", pad)
	}
	return statusBarStyle.Render(line)
}

// statusNextAction (mode 1) surfaces the single highest-leverage move: the core-
// derived snapshot.NextBestAction (the not-yet-active recommendation projected to
// yield the largest monthly $ gain). It shows the compounding × the user would
// reach by activating it and the $/mo that frees. Both fields come straight from
// the snapshot (engine.Assemble computes them from real spend), so this line never
// re-derives economics the core already owns. Empty RecName is the honest
// "nothing left to activate / no usage yet" state.
func (m Model) statusNextAction() string {
	nba := m.snap.NextBestAction
	if nba.RecName == "" {
		return dimStyle.Render("next best action: top methods already active — nicely optimized")
	}
	// Frame the × as the PROJECTED COMPOUNDING TOTAL you'd reach by ADDING this rec —
	// "+Rec → ×N total" — so it never misreads as the rec's standalone multiplier
	// (#46; e.g. auto-compaction is ×3.67 alone but takes the compounding total to
	// ×542.57).
	line := "💡 " + statusBarKeyStyle.Render("Biggest win") + dimStyle.Render(": ") +
		valueStyle.Render("+"+nba.RecName) +
		dimStyle.Render(" → ") +
		accentStyle.Render("×"+fmtMult(nba.ProjectedMultiplier)) + dimStyle.Render(" total")
	// $/mo gain is 0 when there is no measured monthly spend (the multiplier still
	// rises but the gain can't be priced) — show the lift alone rather than "~$0/mo".
	if nba.ProjectedMonthlyUSDGain > 0 {
		line += okStyle.Render(" (~" + fmtUSD(nba.ProjectedMonthlyUSDGain) + "/mo)")
	}
	return line + dimStyle.Render("  ·  press m to explore")
}

// statusLiveValue (mode 2) is a live value summary: current compounding ×, the
// projected × for the selected set, its $/mo potential, and the % "wasted"
// (optimization headroom = 100 − rating score).
func (m Model) statusLiveValue() string {
	// recstate #11 R3: the headline × is the LIVE effective × (detected × until the user
	// toggles the effective active set with SPACE).
	cur := m.headlineMult()
	parts := []string{dimStyle.Render("tokenomics ") + accentStyle.Render("×"+fmtMult(cur))}
	// The detected baseline and $/mo delta come from the SHARED projectionDelta, so this
	// line and the pinned effective-× summary panel always agree.
	if det, eff, sav, ok := m.projectionDelta(); ok {
		parts = append(parts, dimStyle.Render("detected ×"+fmtMult(det)+" → effective ")+projTitleStyle.Render("×"+fmtMult(eff)))
		if sav > 0 {
			parts = append(parts, okStyle.Render("≈ "+fmtUSD(sav)+"/mo potential"))
		}
	}
	if m.snap.Rating.Grade == "" || m.snap.Rating.Grade == "N/A" {
		parts = append(parts, dimStyle.Render("no usage yet"))
	} else {
		// Optimization headroom = snapshot.WastedPct — the SAME derived metric that
		// drives next-best-action (mode 1), so mode 2 aligns with it rather than using
		// a separate "100 − rating.Score" figure.
		wasted := int(m.snap.WastedPct + 0.5)
		if wasted < 0 {
			wasted = 0
		} else if wasted > 100 {
			wasted = 100
		}
		parts = append(parts, warnStyle.Render(fmt.Sprintf("%d%% wasted", wasted)))
	}
	return strings.Join(parts, dimStyle.Render("  ·  "))
}

// statusContext (mode 3) is a context strip: the primary harness + version, plan,
// active model, the watch/dev indicators, and a clock (HH:MM). The clock ticks only
// while this mode is active (see the clock tick in Update).
func (m Model) statusContext() string {
	var parts []string
	if h, ok := claudeHarness(m.snap); ok && h.Present {
		ver := h.Version
		if ver == "" {
			ver = "—"
		}
		parts = append(parts, dimStyle.Render("Claude Code ")+valueStyle.Render(ver))
		if h.Plan != "" {
			parts = append(parts, valueStyle.Render(h.Plan+" plan"))
		}
	}
	if len(m.snap.DailyDrivers.Models) > 0 {
		parts = append(parts, accentStyle.Render(m.snap.DailyDrivers.Models[0].Key))
	}
	parts = append(parts, statusIndicator("watch", m.watch), statusIndicator("dev", m.dev))
	parts = append(parts, dimStyle.Render(time.Now().Format("15:04")))
	return strings.Join(parts, dimStyle.Render(" · "))
}

// statusIndicator renders a labelled on/off dot for the context strip.
func statusIndicator(label string, on bool) string {
	if on {
		return dimStyle.Render(label+" ") + okStyle.Render("●")
	}
	return dimStyle.Render(label+" ") + dimStyle.Render("○")
}

// claudeHarness finds the Claude harness in the snapshot.
func claudeHarness(s snapshot.Snapshot) (snapshot.HarnessUsage, bool) {
	for _, h := range s.Harnesses {
		if h.Name == "claude" {
			return h, true
		}
	}
	return snapshot.HarnessUsage{}, false
}
