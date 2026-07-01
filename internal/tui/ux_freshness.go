package tui

// UX backlog item #7 — Data-Freshness & Coverage Stamp.
//
// A subtle single line under the dashboard that answers "how fresh and how
// complete are these numbers?" — e.g.
//
//	data as of 14:32 (2m ago) · 3 harnesses · 128 sessions · window 1M
//
// and, when the parse is old or under-covered, appends a stale/partial flag so
// silent under-coverage never masquerades as authoritative data. Everything the
// stamp needs is already known at parse/assemble time (the snapshot's
// GeneratedAt, the present-harness set, the session count, and the newest source
// mtime); this file is pure formatting + a small amount of threshold logic, no
// economics.
//
// This is a self-contained, side-effect-free unit: the integrator builds a
// Freshness value (via NewFreshness, from the snapshot plus the two facts the
// snapshot type does not yet carry — session count and newest source mtime) and
// renders it with Render(). It references only existing package styles
// (dimStyle/accentStyle/valueStyle/okStyle/warnStyle).

import (
	"fmt"
	"strings"
	"time"

	"tokenomics/internal/core/snapshot"
)

// defaultStaleAfter is the age of the newest source file beyond which the data
// is considered stale (the underlying logs have not been touched in a while, so
// the numbers may lag reality). 15 minutes is a deliberately generous default
// for an interactive/watch session; override via FreshnessOptions.StaleAfter.
const defaultStaleAfter = 15 * time.Minute

// defaultWindowLabel is the usage window the stamp names. The dashboard's headline
// rollups are the trailing-month ("1M") window, so that is the default label; the
// integrator may override Freshness.Window if a different window is on screen.
const defaultWindowLabel = "1M"

// Freshness is the fully-resolved data-freshness & coverage stamp state. It is a
// plain value with no behavior of its own beyond formatting — build it once per
// render (cheap) and hand it to Render/String. All fields are exported so a caller
// that already has the facts can populate it directly instead of via NewFreshness.
type Freshness struct {
	// GeneratedAt is when the snapshot was assembled (snapshot.GeneratedAt). It
	// backs the "data as of HH:MM" clock time.
	GeneratedAt time.Time
	// Now is the reference clock used for the "(N ago)" delta. Injectable so the
	// output is deterministic in tests; NewFreshness defaults it to time.Now().
	Now time.Time
	// Harnesses is the number of harnesses the parse actually covered (present).
	Harnesses int
	// Sessions is the number of sessions parsed across those harnesses.
	Sessions int
	// Window is the usage-window label the numbers describe (e.g. "1M").
	Window string
	// NewestMTime is the modification time of the newest source file the parse
	// read. Zero means "unknown" — staleness then falls back to GeneratedAt.
	NewestMTime time.Time
	// Stale reports that the freshest source is older than the stale threshold.
	Stale bool
	// Partial reports under-coverage: nothing parsed, no sessions, fewer harnesses
	// than expected, or a caller-flagged incomplete parse.
	Partial bool
}

// FreshnessOptions tunes how NewFreshness derives the Stale / Partial flags.
// The zero value is usable: StaleAfter falls back to defaultStaleAfter,
// ExpectedHarnesses of 0 disables the harness-shortfall check, and ParseIncomplete
// defaults to false.
type FreshnessOptions struct {
	// StaleAfter is the age beyond which data is flagged stale. <=0 uses
	// defaultStaleAfter.
	StaleAfter time.Duration
	// ExpectedHarnesses is how many harnesses this host is expected to have. When
	// >0 and fewer are actually present, the stamp is flagged Partial (silent
	// under-coverage). 0 disables the check.
	ExpectedHarnesses int
	// ParseIncomplete lets the caller force the Partial flag when it knows the
	// parse hit an error or truncated input regardless of the counts.
	ParseIncomplete bool
}

// NewFreshness builds a Freshness from the snapshot plus the two coverage facts
// the snapshot type does not (yet) carry: the parsed session count and the newest
// source-file mtime (pass the zero time.Time if unknown). now is the reference
// clock for the "N ago" delta (pass time.Time{} to default to time.Now()).
//
// Harness coverage is derived from the snapshot's present-harness set, and the
// window label defaults to defaultWindowLabel (override the returned value's
// Window field if a different window is on screen). Stale/Partial are derived per
// FreshnessOptions.
func NewFreshness(snap snapshot.Snapshot, now time.Time, sessions int, newestMTime time.Time, opts FreshnessOptions) Freshness {
	if now.IsZero() {
		now = time.Now()
	}
	staleAfter := opts.StaleAfter
	if staleAfter <= 0 {
		staleAfter = defaultStaleAfter
	}

	harnesses := 0
	for _, h := range snap.Harnesses {
		if h.Present {
			harnesses++
		}
	}

	// Staleness keys off the freshest source we actually read; if that is unknown,
	// fall back to when the snapshot was generated so an old snapshot still flags.
	ref := newestMTime
	if ref.IsZero() {
		ref = snap.GeneratedAt
	}
	stale := !ref.IsZero() && now.Sub(ref) > staleAfter

	// Under-coverage: nothing parsed at all, no sessions, a caller-known incomplete
	// parse, or fewer harnesses than this host is expected to expose.
	partial := opts.ParseIncomplete ||
		harnesses == 0 ||
		sessions <= 0 ||
		(opts.ExpectedHarnesses > 0 && harnesses < opts.ExpectedHarnesses)

	return Freshness{
		GeneratedAt: snap.GeneratedAt,
		Now:         now,
		Harnesses:   harnesses,
		Sessions:    sessions,
		Window:      defaultWindowLabel,
		NewestMTime: newestMTime,
		Stale:       stale,
		Partial:     partial,
	}
}

// String returns the plain-text (unstyled, ANSI-free) stamp — handy for headless
// output, tests, and width measurement. Example:
//
//	data as of 14:32 (2m ago) · 3 harnesses · 128 sessions · window 1M · ⚠ stale
func (f Freshness) String() string {
	parts := []string{
		fmt.Sprintf("data as of %s (%s)", f.clockLabel(), f.agoLabel()),
		pluralCount(f.Harnesses, "harness", "harnesses"),
		pluralCount(f.Sessions, "session", "sessions"),
		"window " + f.windowLabel(),
	}
	if flag := f.flagLabel(); flag != "" {
		parts = append(parts, flag)
	}
	return strings.Join(parts, " · ")
}

// Render returns the styled, single-line stamp for the TUI. The body is dim so it
// reads as chrome; the clock time and coverage counts are accented, and a
// stale/partial flag is painted in warn (amber). It never wraps — it is one line.
func (f Freshness) Render() string {
	sep := dimStyle.Render(" · ")

	segs := []string{
		dimStyle.Render("data as of ") +
			accentStyle.Render(f.clockLabel()) +
			dimStyle.Render(" ("+f.agoLabel()+")"),
		accentStyle.Render(fmt.Sprintf("%d", f.Harnesses)) +
			dimStyle.Render(" "+plural(f.Harnesses, "harness", "harnesses")),
		accentStyle.Render(fmt.Sprintf("%d", f.Sessions)) +
			dimStyle.Render(" "+plural(f.Sessions, "session", "sessions")),
		dimStyle.Render("window ") + valueStyle.Render(f.windowLabel()),
	}

	line := strings.Join(segs, sep)

	if flag := f.flagLabel(); flag != "" {
		line += sep + warnStyle.Render(flag)
	} else {
		line += sep + okStyle.Render("✓ fresh")
	}
	return line
}

// clockLabel is the "data as of" wall-clock time (HH:MM) in the snapshot's own
// location; it degrades to "--:--" if GeneratedAt is unset.
func (f Freshness) clockLabel() string {
	if f.GeneratedAt.IsZero() {
		return "--:--"
	}
	return f.GeneratedAt.Format("15:04")
}

// windowLabel returns the window label, defaulting when unset.
func (f Freshness) windowLabel() string {
	if f.Window == "" {
		return defaultWindowLabel
	}
	return f.Window
}

// flagLabel is the trailing coverage/freshness warning, or "" when the data is
// both fresh and fully covered. Partial is the more serious of the two, so when
// both hold it leads.
func (f Freshness) flagLabel() string {
	switch {
	case f.Partial && f.Stale:
		return "⚠ partial · stale"
	case f.Partial:
		return "⚠ partial"
	case f.Stale:
		return "⚠ stale"
	default:
		return ""
	}
}

// agoLabel renders the elapsed time since GeneratedAt as a compact "(N ago)"
// phrase relative to Now: "just now", "Nm ago", "Nh ago", or "Nd ago". A snapshot
// somehow dated in the future (clock skew) reads as "just now".
func (f Freshness) agoLabel() string {
	if f.GeneratedAt.IsZero() {
		return "age unknown"
	}
	d := f.Now.Sub(f.GeneratedAt)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d/time.Minute))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d/time.Hour))
	default:
		return fmt.Sprintf("%dd ago", int(d/(24*time.Hour)))
	}
}

// pluralCount formats "N noun" with singular/plural agreement (plain text).
func pluralCount(n int, one, many string) string {
	return fmt.Sprintf("%d %s", n, plural(n, one, many))
}

// plural picks the singular or plural noun for n.
func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
