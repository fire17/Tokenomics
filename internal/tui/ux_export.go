package tui

// ux_export.go implements UX backlog item #9: "Yank / Export Shareable Summary".
//
// It turns a snapshot into a single, human-readable one-paragraph summary
// (grade, tokenomics ×, $/mo, and the top recommendation) suitable for pasting
// into a standup, an issue, or a chat, and provides an OSC 52 clipboard path so
// the running TUI can copy it straight to the user's system clipboard over the
// terminal — fulfilling the tips-catalog "press to copy the current snapshot"
// promise that previously had no clipboard implementation.
//
// This file is self-contained (one new file, package tui). The integrator wires
// it to a key (suggested: `y`) and, optionally, to a `--report` flag by printing
// ShareSummary(snap) to stdout.

import (
	"encoding/base64"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"tokenomics/internal/core/snapshot"
)

// ShareSummary builds the plain-text, one-paragraph shareable summary of a
// snapshot: the letter grade (and 0-100 score), the compounding tokenomics
// multiplier, the recent monthly spend at API list prices, the measured monthly
// savings, and the single highest-value next recommendation. It is a pure
// function of the snapshot (no styling, no ANSI) so it is equally safe to copy
// to the clipboard, write to a `--report`, or embed in an issue.
//
// Every field degrades honestly: an empty grade reads "N/A", a ×1 baseline is
// still shown, and when there is no next recommendation to suggest the "Top
// rec" clause is simply omitted rather than fabricated.
func ShareSummary(s snapshot.Snapshot) string {
	grade := s.Rating.Grade
	if grade == "" {
		grade = "N/A"
	}

	monthly := monthlySpendUSD(s)

	var b strings.Builder
	fmt.Fprintf(&b, "Tokenomics: grade %s (%d/100), efficiency ×%s",
		grade, s.Rating.Score, fmtMult(s.Rating.TokenomicsMultiplier))
	fmt.Fprintf(&b, ", ~%s/mo at API list prices", fmtUSD(monthly))
	if s.Savings.TotalUSD > 0 {
		fmt.Fprintf(&b, ", saving %s/mo", fmtUSD(s.Savings.TotalUSD))
	}
	b.WriteString(".")

	if rec := shareTopRec(s); rec != "" {
		fmt.Fprintf(&b, " Top rec: %s.", rec)
	}
	return b.String()
}

// shareTopRec renders the single highest-value next action from the snapshot's
// derived NextBestAction: the recommendation name, its projected compounding
// multiplier, and the projected monthly-$ gain (omitted when it cannot be priced
// because there is no measured monthly spend). Returns "" when there is nothing
// left to suggest (no usage yet, or every recommendation already active).
func shareTopRec(s snapshot.Snapshot) string {
	nba := s.NextBestAction
	if nba.RecName == "" {
		return ""
	}
	out := nba.RecName
	if nba.ProjectedMultiplier > s.Rating.TokenomicsMultiplier {
		out += " (→ ×" + fmtMult(nba.ProjectedMultiplier)
		if nba.ProjectedMonthlyUSDGain > 0 {
			out += ", +" + fmtUSD(nba.ProjectedMonthlyUSDGain) + "/mo"
		}
		out += ")"
	}
	return out
}

// ShareSummaryStyled is the colored TUI rendering of the same one-paragraph
// summary, for an in-app preview (e.g. a confirmation panel or a peek before the
// user yanks). It carries real ANSI styling via the package lipgloss styles; the
// clipboard/report path uses the plain ShareSummary instead so pasted text is
// never polluted with escape codes.
func ShareSummaryStyled(s snapshot.Snapshot) string {
	grade := s.Rating.Grade
	if grade == "" {
		grade = "N/A"
	}
	var b strings.Builder
	b.WriteString(dimStyle.Render("grade "))
	b.WriteString(gradeStyle(grade).Render(grade))
	b.WriteString(dimStyle.Render(fmt.Sprintf(" (%d/100)", s.Rating.Score)))
	b.WriteString(dimStyle.Render("  ·  ×"))
	b.WriteString(accentStyle.Render(fmtMult(s.Rating.TokenomicsMultiplier)))
	b.WriteString(dimStyle.Render("  ·  "))
	b.WriteString(valueStyle.Render(fmtUSD(monthlySpendUSD(s)) + "/mo"))
	if s.Savings.TotalUSD > 0 {
		b.WriteString(dimStyle.Render("  ·  saving "))
		b.WriteString(okStyle.Render(fmtUSD(s.Savings.TotalUSD) + "/mo"))
	}
	if rec := shareTopRec(s); rec != "" {
		b.WriteString("\n")
		b.WriteString(dimStyle.Render("top rec: "))
		b.WriteString(valueStyle.Render(rec))
	}
	return b.String()
}

// OSC52 returns the raw OSC 52 terminal escape sequence that instructs a
// supporting terminal to place text on the system clipboard. It base64-encodes
// the payload per the spec and terminates with BEL. Write it directly to the
// terminal (stdout) from a non-bubbletea context (e.g. a `--report --copy`
// path); inside the running TUI prefer CopySummaryCmd, which routes the copy
// through bubbletea's own OSC 52 handling.
func OSC52(text string) string {
	enc := base64.StdEncoding.EncodeToString([]byte(text))
	return "\x1b]52;c;" + enc + "\x07"
}

// CopySummaryCmd is the bubbletea command the integrator returns from Update
// when the yank key is pressed: it copies the snapshot's plain-text ShareSummary
// to the system clipboard via OSC 52 (bubbletea's tea.SetClipboard). Pair it
// with ShareConfirmation for the on-screen "copied" notice.
func CopySummaryCmd(s snapshot.Snapshot) tea.Cmd {
	return tea.SetClipboard(ShareSummary(s))
}

// ShareConfirmation is the short, styled one-line toast to show after a yank so
// the user gets feedback that the summary was copied. Store it on the model
// (like submitNotice) and render it wherever transient notices appear; clear it
// on the next key.
func ShareConfirmation() string {
	return okStyle.Render("✔ summary copied to clipboard")
}
