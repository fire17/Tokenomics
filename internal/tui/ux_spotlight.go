package tui

// UX backlog #10 — Type-Ahead Model Spotlight.
//
// A tiny type-ahead filter for the usage panel's per-model table: the user
// starts typing a model name and non-matching rows dim while matches stay lit,
// collapsing a dense many-model breakdown into a focused view of the exact
// model whose spend they're chasing. This file owns ONLY the filter state and
// the match/dim/highlight render helpers; a later integration stage wires the
// key input into the Model and the row decoration into the usage panel.

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// Spotlight is the type-ahead model-name filter state for the usage per-model
// table. The zero value is an inactive, empty filter, so a plain `Spotlight`
// field on Model needs no initialization. When Active() and Query() is
// non-empty the filter is "live": matching rows highlight, others dim.
type Spotlight struct {
	active bool
	query  string
}

// Active reports whether the filter is currently capturing input / applied.
func (s Spotlight) Active() bool { return s.active }

// Query returns the current filter text (lower-cased comparison is done in
// Match; this returns the raw typed text for display).
func (s Spotlight) Query() string { return s.query }

// Filtering reports whether the filter should actually dim/highlight rows —
// i.e. it is active AND has at least one typed character. An active-but-empty
// filter shows the prompt but leaves every row untouched.
func (s Spotlight) Filtering() bool { return s.active && s.query != "" }

// Activate opens the filter for input, preserving any prior query so re-opening
// resumes where the user left off. Call this from the Model's key handler when
// the spotlight hotkey (suggested '/') is pressed on the dashboard view.
func (s *Spotlight) Activate() { s.active = true }

// Deactivate closes the filter AND clears the query, restoring the full table.
// Suggested binding: esc while the filter is active.
func (s *Spotlight) Deactivate() {
	s.active = false
	s.query = ""
}

// HandleKey consumes a key press while the filter is active, mutating the query
// (typed rune appends, backspace deletes, esc clears+closes). It returns true
// when it handled the key so the caller can early-return and NOT let the key
// fall through to normal dashboard navigation. When the filter is inactive it
// returns false immediately and the caller proceeds as usual (including the
// hotkey that calls Activate()).
func (s *Spotlight) HandleKey(msg tea.KeyPressMsg) bool {
	if !s.active {
		return false
	}
	switch msg.Code {
	case tea.KeyEsc:
		s.Deactivate()
		return true
	case tea.KeyBackspace:
		if r := []rune(s.query); len(r) > 0 {
			s.query = string(r[:len(r)-1])
		}
		return true
	case tea.KeyEnter:
		// Commit: stop capturing keystrokes but keep the filter applied so the
		// dimmed view persists and navigation keys work again.
		s.active = false
		return true
	}
	// Any printable text (msg.Text is empty for pure control/navigation keys)
	// extends the query. This naturally ignores arrows, tab, etc.
	if msg.Text != "" && !strings.ContainsAny(msg.Text, "\n\r\t") {
		s.query += msg.Text
		return true
	}
	return false
}

// Match reports whether a model row NAME satisfies the current filter. An empty
// query (or an inactive filter with no text) matches everything, so callers can
// use it unconditionally. Matching is case-insensitive substring — good enough
// for "type a few letters of the model" triage.
func (s Spotlight) Match(name string) bool {
	return SpotlightMatch(s.query, name)
}

// SpotlightMatch is the free-standing case-insensitive substring test used by
// Match; exported so the integrator can count matches for the prompt line
// (e.g. how many of the per-model rows survive the filter) without a Spotlight
// value in hand.
func SpotlightMatch(query, name string) bool {
	q := strings.TrimSpace(strings.ToLower(query))
	if q == "" {
		return true
	}
	return strings.Contains(strings.ToLower(name), q)
}

// DecorateRow applies the spotlight's match/dim/highlight styling to a single,
// already-formatted per-model table row.
//
//   - line is the fully rendered row body WITHOUT its leading gutter — e.g.
//     fmt.Sprintf("%-28s %-12s %s", name, tokens, heatColoredCost). DecorateRow
//     supplies a 2-column gutter itself (a highlight marker for matches, blanks
//     otherwise), so the integrator should drop the current "  " indent.
//   - name is the plain (un-styled) model name used for matching.
//
// When the filter is not live (inactive or empty) the row is returned with a
// neutral 2-space gutter and otherwise untouched. When live, matching rows get
// a bold accent "▸" marker and keep their heat colors; non-matching rows are
// stripped of color and re-rendered dim so the eye slides past them.
func (s Spotlight) DecorateRow(line, name string) string {
	if !s.Filtering() {
		return "  " + line
	}
	if SpotlightMatch(s.query, name) {
		return accentStyle.Render("▸ ") + line
	}
	// Non-match: remove any existing ANSI (heat color etc.) and dim the whole
	// row so the color contrast reinforces the focus.
	return dimStyle.Render("  " + ansi.Strip(line))
}

// PromptLine renders the type-ahead status line shown beneath the "per model"
// header while the filter is active (return "" to render nothing when
// inactive). It shows the live query with a cursor block and, when a query is
// present, a match tally so the user knows how aggressively they've narrowed
// the table.
//
// matched/total are the row counts the integrator computes with SpotlightMatch
// over perModelRows; pass the same total on both when it wants to omit the
// tally.
func (s Spotlight) PromptLine(matched, total int) string {
	if !s.active {
		return ""
	}
	var b strings.Builder
	b.WriteString(dimStyle.Render("filter "))
	if s.query == "" {
		b.WriteString(dimStyle.Render("type a model name…"))
		b.WriteString(accentStyle.Render("▎"))
	} else {
		b.WriteString(accentStyle.Render(s.query))
		b.WriteString(accentStyle.Render("▎"))
		b.WriteString(dimStyle.Render(" (" + itoa(matched) + "/" + itoa(total) + ")"))
	}
	b.WriteString(dimStyle.Render("  esc clear"))
	return b.String()
}

// itoa is a tiny int→string helper kept local so this file has no fmt/strconv
// coupling beyond what it needs (the row bodies are formatted by the caller).
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
