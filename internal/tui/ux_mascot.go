package tui

// UX backlog #12 — Reactive Rating Mascot.
//
// A small ASCII companion that stands beside the rating and speaks a
// condition-keyed one-liner ("Opus for a one-line rename? Bold." / "Cache hit
// rate is chef's-kiss today.") pulled from a quip table keyed to the user's
// ACTUAL model mix and cost trend. It reads only the snapshot (no economics of
// its own, no persisted state) so it is a pure, deterministic render — distinct
// from the neutral rotating tip line (notes.go tipView).
//
// This file is self-contained: it derives the mood from the snapshot, picks a
// face + quip for that mood, and renders a compact block the integrator can set
// beside the rating panel. See the exported API at the bottom for the seam the
// integrator calls.

import (
	"strings"

	"charm.land/lipgloss/v2"

	"tokenomics/internal/core/snapshot"
)

// MascotMood is the single condition the mascot reacts to, chosen by priority
// from the snapshot's model mix and cost trend. It is exported so a caller (or a
// test) can assert which condition fired without re-deriving it.
type MascotMood string

const (
	// MoodNoData fires when nothing is parsed yet — the mascot waves the user in.
	MoodNoData MascotMood = "no_data"
	// MoodChefsKiss fires when cache leverage is excellent (high tokens-saved share).
	MoodChefsKiss MascotMood = "chefs_kiss"
	// MoodCacheCold fires on real usage but poor cache leverage — the biggest leak.
	MoodCacheCold MascotMood = "cache_cold"
	// MoodOpusBold fires when the top-tier model dominates the token mix — likely oversized.
	MoodOpusBold MascotMood = "opus_bold"
	// MoodTrendUp fires when daily cost is trending up over the trailing series.
	MoodTrendUp MascotMood = "trend_up"
	// MoodTrendDown fires when daily cost is trending down — frugality is paying off.
	MoodTrendDown MascotMood = "trend_down"
	// MoodSolid fires on a strong overall grade with no louder condition — quiet approval.
	MoodSolid MascotMood = "solid"
	// MoodShrug is the neutral default when nothing stands out.
	MoodShrug MascotMood = "shrug"
)

// Mascot is the fully-resolved companion for one snapshot: the condition it is
// reacting to, its multi-line ASCII face, and the quip it speaks. It carries no
// styling so a caller may render it however it likes; Render applies the package
// palette for the standard dashboard look.
type Mascot struct {
	Mood MascotMood
	Face string // multi-line ASCII art, no trailing newline
	Quip string
}

// mascotFaces maps each mood to a compact 3-line ASCII companion. Faces are kept
// to the same visual width so the block lines up whichever mood fires.
var mascotFaces = map[MascotMood]string{
	MoodNoData:    " .--. \n ( -- )\n  '--' ",
	MoodChefsKiss: " .--. \n ( ^◡^)\n  '--'👌",
	MoodCacheCold: " .--. \n ( ;︵;)\n  '--' ",
	MoodOpusBold:  " .--. \n ( 0o0)\n  '--' ",
	MoodTrendUp:   " .--. \n ( >_<)\n  '--'↑",
	MoodTrendDown: " .--. \n ( ^_^)\n  '--'↓",
	MoodSolid:     " .--. \n ( ·◡·)\n  '--' ",
	MoodShrug:     " .--. \n ( ._.)\n  '--' ",
}

// mascotQuips is the quip TABLE: several condition-keyed one-liners per mood so
// the companion has an opinionated voice without repeating verbatim. The chosen
// line is picked deterministically from the snapshot (see quipIndex) so it is
// stable across re-renders of the same frame and never flickers.
var mascotQuips = map[MascotMood][]string{
	MoodNoData: {
		"No usage yet — run a session and I'll have opinions.",
		"Empty logs, blank slate. Let's earn a grade.",
	},
	MoodChefsKiss: {
		"Cache hit rate is chef's-kiss today.",
		"That's a lot of tokens served from cache. Beautiful.",
		"Reusing context like a pro — keep it up.",
	},
	MoodCacheCold: {
		"Cache is running cold — you're re-paying for context.",
		"Lots of uncached re-reads. Stabilize those prompts.",
		"Every cache miss is full price. Let's warm it up.",
	},
	MoodOpusBold: {
		"Opus for a one-line rename? Bold.",
		"Top-tier model doing grunt work — brave budget.",
		"Right-size a few turns and the premium mix eases up.",
	},
	MoodTrendUp: {
		"Spend is trending up this week — keep an eye on it.",
		"Costs are climbing. Worth a look before it snowballs.",
	},
	MoodTrendDown: {
		"Burn is trending down — frugality is paying off.",
		"Nice — daily cost is sliding the right way.",
	},
	MoodSolid: {
		"Solid tokenomics. Nothing to nag about.",
		"Grade's looking good — steady as she goes.",
	},
	MoodShrug: {
		"Nothing dramatic to report. Carry on.",
		"Middle of the road — a lever or two could help.",
	},
}

// modelMix summarizes the token mix across every harness: the share of tokens
// attributed to the top-tier ("opus") model vs the total, so the mascot can spot
// an oversized-model habit. Shares are 0 when there is no usage.
type modelMix struct {
	totalTokens   int64
	premiumTokens int64 // tokens on a top-tier (opus-class) model
}

func (mx modelMix) premiumShare() float64 {
	if mx.totalTokens <= 0 {
		return 0
	}
	return float64(mx.premiumTokens) / float64(mx.totalTokens)
}

// deriveModelMix walks the snapshot's per-harness model usage and classifies each
// model as top-tier by name (an "opus" substring, case-insensitive) — a cheap
// heuristic that matches Claude Code's model naming without importing pricing.
func deriveModelMix(s snapshot.Snapshot) modelMix {
	var mx modelMix
	for _, h := range s.Harnesses {
		for _, m := range h.Models {
			t := m.Tokens.TotalTokens
			mx.totalTokens += t
			if strings.Contains(strings.ToLower(m.Model), "opus") {
				mx.premiumTokens += t
			}
		}
	}
	return mx
}

// costTrend classifies the trailing daily cost series as rising, falling, or
// flat by comparing the mean of the last third against the mean of the first
// third. It returns 0 (flat/unknown) when the series is too short to be
// meaningful, so a brand-new user is never told a spurious trend.
func costTrend(series []snapshot.DailyPoint) int {
	n := len(series)
	if n < 6 {
		return 0
	}
	seg := n / 3
	var early, late float64
	for i := 0; i < seg; i++ {
		early += series[i].CostUSD
	}
	for i := n - seg; i < n; i++ {
		late += series[i].CostUSD
	}
	early /= float64(seg)
	late /= float64(seg)
	// Require a meaningful (>10%) move over a nonzero base to call a trend.
	if early <= 0 {
		if late > 0 {
			return 1
		}
		return 0
	}
	change := (late - early) / early
	switch {
	case change > 0.10:
		return 1
	case change < -0.10:
		return -1
	default:
		return 0
	}
}

// moodFor chooses the single condition the mascot reacts to, by PRIORITY:
// no-data first, then the loudest actionable signal (cold cache, oversized model
// mix), then trend, then a quiet approval/shrug on overall grade. Only one mood
// fires so the companion speaks with one clear voice.
func moodFor(s snapshot.Snapshot) MascotMood {
	mx := deriveModelMix(s)
	if mx.totalTokens <= 0 {
		return MoodNoData
	}

	saved := s.Savings.TokensSavedPct
	switch {
	case saved >= 60:
		return MoodChefsKiss
	case saved > 0 && saved < 20:
		return MoodCacheCold
	}

	if mx.premiumShare() >= 0.60 {
		return MoodOpusBold
	}

	switch costTrend(s.DailySeries) {
	case 1:
		return MoodTrendUp
	case -1:
		return MoodTrendDown
	}

	switch strings.ToUpper(strings.TrimSpace(s.Rating.Grade)) {
	case "A", "B":
		return MoodSolid
	}
	return MoodShrug
}

// quipIndex picks a stable quip for a mood from a snapshot-derived seed (the
// rating score, falling back to token volume), so the same frame always shows
// the same line — no per-frame flicker — while different states rotate the voice.
func quipIndex(s snapshot.Snapshot, n int) int {
	if n <= 0 {
		return 0
	}
	seed := s.Rating.Score
	if seed == 0 {
		seed = int(s.Windows.Total.Tokens.TotalTokens % int64(n))
	}
	i := seed % n
	if i < 0 {
		i += n
	}
	return i
}

// ---------------------------------------------------------------------------
// Exported API — the seam the integrator calls.
// ---------------------------------------------------------------------------

// MascotFor resolves the reactive mascot for a snapshot: its mood, ASCII face,
// and the quip it speaks. It is a pure function of the snapshot (deterministic,
// no persisted state, no side effects), so a caller can render it, test it, or
// inspect the chosen Mood directly.
func MascotFor(s snapshot.Snapshot) Mascot {
	mood := moodFor(s)
	face := mascotFaces[mood]
	if face == "" {
		face = mascotFaces[MoodShrug]
	}
	quips := mascotQuips[mood]
	quip := ""
	if len(quips) > 0 {
		quip = quips[quipIndex(s, len(quips))]
	}
	return Mascot{Mood: mood, Face: face, Quip: quip}
}

// Render draws the mascot as a compact block: the ASCII face colored by the
// package accent, then the quip word-wrapped to width (dim, italic so it reads
// as an aside next to the rating's hard numbers). width is the quip's text
// column; pass the space available beside the rating panel (a value around 24–40
// works well). A width < 1 falls back to 28.
func (mc Mascot) Render(width int) string {
	if width < 1 {
		width = 28
	}
	face := accentStyle.Render(mc.Face)
	if mc.Quip == "" {
		return face
	}
	quip := subtitleStyle.Width(width).Render(mc.Quip)
	return lipgloss.JoinVertical(lipgloss.Left, face, quip)
}

// MascotView is the one-call convenience the integrator will most likely use:
// resolve the mascot for the snapshot and render it at the given quip width. It
// returns a ready-to-place block (no surrounding border) so it drops straight
// into a JoinHorizontal beside the rating panel.
func MascotView(s snapshot.Snapshot, width int) string {
	return MascotFor(s).Render(width)
}

// MascotBesideRating composes the rating (or any) panel with the mascot to its
// RIGHT, top-aligned, with a one-space gutter — the exact "beside the rating"
// placement backlog #12 calls for. The mascot's quip width is derived from the
// space remaining after the panel (clamped to a sane 24–40) so it adapts to the
// terminal; pass total = the frame/content width available. When total leaves no
// room, the rating panel is returned unchanged so nothing overflows.
func MascotBesideRating(ratingPanel string, s snapshot.Snapshot, total int) string {
	panelW := lipgloss.Width(ratingPanel)
	avail := total - panelW - 2 // gutter
	if avail < 24 {
		return ratingPanel
	}
	quipW := avail
	if quipW > 40 {
		quipW = 40
	}
	mascot := MascotView(s, quipW)
	return lipgloss.JoinHorizontal(lipgloss.Top, ratingPanel, " ", mascot)
}
