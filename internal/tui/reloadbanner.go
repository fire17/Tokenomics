package tui

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"tokenomics"
	"tokenomics/internal/version"
)

// Dev-mode reload banner (#37). After the binary is rebuilt and re-exec'd, the
// fresh process starts with --reloaded, which raises a prominent bordered banner
// at the very top for ~20s: the version + content-addressed build id (so the user
// can SEE the new build is live) and a concise "what changed" pulled offline from
// the embedded RELEASE_NOTES.md. It auto-dismisses after reloadBannerDuration, and
// ANY keypress dismisses it early (quit keys still quit). It renders ABOVE the
// header and is clipped by composeScreen like any top content, so the pinned bottom
// cluster (footer + status bar) is never disturbed.

// reloadBannerDuration is how long the reload banner stays up before auto-hiding.
const reloadBannerDuration = 20 * time.Second

// reloadBannerDoneMsg fires once, reloadBannerDuration after launch, to auto-dismiss
// the banner.
type reloadBannerDoneMsg struct{}

// reloadBannerCmd schedules the single auto-dismiss tick.
func reloadBannerCmd() tea.Cmd {
	return tea.Tick(reloadBannerDuration, func(time.Time) tea.Msg { return reloadBannerDoneMsg{} })
}

var (
	// reloadBannerBoxStyle frames the banner in the distinct projection hue so it
	// reads as a transient overlay, apart from the teal/violet dashboard chrome.
	reloadBannerBoxStyle = lipgloss.NewStyle().
				Border(lipgloss.RoundedBorder()).
				BorderForeground(colProjection).
				Padding(0, 1)
	reloadBannerHeadStyle  = lipgloss.NewStyle().Bold(true).Foreground(colProjection)
	reloadBannerTitleStyle = lipgloss.NewStyle().Bold(true).Foreground(colAccent)
	reloadBannerHintStyle  = lipgloss.NewStyle().Foreground(colDim).Italic(true)
)

// reloadBannerView renders the reload banner. Line 1 is the reload confirmation
// (version + build id); the next lines are the latest release-notes entry's title
// and a concise what-changed; the last line is the dismiss hint. Content wraps to
// the terminal width so the bordered box always fits (composeScreen also clips as a
// backstop).
func (m Model) reloadBannerView() string {
	w := m.width
	if w <= 0 {
		w = 80
	}
	// The box is pinned to the FULL terminal width (box.Width(m.width), like the
	// Projection panel) so it fully overwrites the row and never leaves stale columns
	// on the right during the re-exec transition. lipgloss Width() is the total
	// rendered width (border included), so the content area is width − border(2) −
	// padding(2); wrap content to that so it never overflows.
	inner := w - 4
	if inner < 24 {
		inner = 24
	}

	line1 := "🔄 Tokenomics reloaded · v" + version.Version + " · build " + version.BuildID()
	title, body := tokenomics.LatestEntry()

	var b strings.Builder
	b.WriteString(reloadBannerHeadStyle.Width(inner).Render(line1))
	if title != "" {
		b.WriteString("\n" + reloadBannerTitleStyle.Width(inner).Render("What changed · "+title))
	}
	if body != "" {
		b.WriteString("\n" + valueStyle.Width(inner).Render(body))
	}
	b.WriteString("\n" + reloadBannerHintStyle.Width(inner).Render("press any key to dismiss · auto-hides in 20s"))
	box := reloadBannerBoxStyle
	if w > 2 {
		box = box.Width(w)
	}
	return box.Render(b.String())
}
