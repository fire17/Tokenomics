package tui

import (
	"charm.land/lipgloss/v2"

	"tokenomics/internal/core/detect"
)

// PowerShell shame line (#33). When Tokenomics is launched under PowerShell, the
// header carries ONE good-natured, random-colored nudge toward WSL/POSIX. It is
// purely COSMETIC and non-blocking, and it is shown ONLY for PowerShell — POSIX
// shells (bash/zsh/…, the common case) render nothing here. The line + its color
// are seeded once per session (shameSeed, set in Run) so they stay stable across
// frames and rotate across launches.

// detectPowerShell reports whether the current process is running under PowerShell,
// using the core detector. It is the single seam Run calls once at startup.
func detectPowerShell() bool {
	return detect.CurrentShell().IsPowerShell
}

// shameView renders the PowerShell shame line, or "" when not under PowerShell. The
// teasing line and its color come from detect.ShameLine(seed) — good-natured ribbing
// painted in the suggested random color hint.
func (m Model) shameView() string {
	if !m.shamePowerShell {
		return ""
	}
	s := detect.ShameLine(m.shameSeed)
	return lipgloss.NewStyle().
		Bold(true).
		Foreground(lipgloss.Color(s.ColorHint)).
		Render("⚡ " + s.Text)
}
