package detect

// shame.go holds the good-natured PowerShell "shame" copy + a deterministic
// selector (mission task #33, CORE only).
//
// Scope: this is pure content + a pure selector. It answers one question —
// "given a seed, which teasing line and which color hint should we show?" — and
// nothing else. It does NOT render, style, print, or wire into any UI; the TUI
// track owns display and simply calls ShameLine(seed) with a varying runtime
// seed (e.g. time.Now().UnixNano()) and paints the returned Text in ColorHint.
//
// Architecture (AGENTS.md hard rule #2 / VAL-ARCH-001): core engine file — it
// imports only the standard library and never a presentation/TUI package.
//
// Testability (AGENTS.md "Testable seams required"): selection is a pure
// function of the caller-supplied seed. The same seed ALWAYS yields the same
// {Text, ColorHint}, so tests are fully deterministic and reproducible on any
// host, while a runtime caller passing a varying seed gets variety.

import (
	"fmt"
	"math/rand/v2"
)

// Shame is one selected teasing line plus a color hint for the presentation
// layer. It is intentionally tiny and JSON-serializable so it can fold into the
// core snapshot or be handed straight to the TUI. ColorHint is a lipgloss-ready
// hex string (e.g. "#FF5F87"); the TUI may use it directly or map it however it
// likes — core expresses no styling opinion beyond the suggestion.
type Shame struct {
	Text      string `json:"text"`
	ColorHint string `json:"colorHint"`
}

// String renders a compact, log-safe summary (no secrets, no env values).
func (s Shame) String() string {
	return fmt.Sprintf("%q [%s]", s.Text, s.ColorHint)
}

// shameLines is the pool of good-natured PowerShell ribbing. All lines are
// affectionate teasing, never insults — the point is a smile plus a nudge
// toward WSL/POSIX, not to demean anyone's setup.
var shameLines = []string{
	"only juniors use Windows PowerShell — switch to WSL!",
	"what is this, 2002?",
	"ask a friend to help you learn Linux",
	"PowerShell? bold choice. wrong, but bold.",
	"WSL is free, you know",
	"your terminal called — it wants to be a real shell",
	"cls? we say clear here",
	"real devs don't right-click to paste",
	"backslashes? in this economy?",
	"Ctrl+C to copy is not a shell command",
	"somewhere, a penguin is quietly disappointed",
	"WSL boots faster than your excuses",
	"you can apt install almost anything except taste",
	"Get-Help won't fix this, but WSL might",
}

// shameColors is the palette of color hints paired with lines. They are bright,
// playful lipgloss-ready hex values; the TUI is free to remap them. Kept as a
// separate axis from lines so line and color vary independently per seed.
var shameColors = []string{
	"#FF5F87", // hot pink
	"#FFAF00", // amber
	"#5FD7FF", // sky
	"#87FF5F", // lime
	"#D75FFF", // violet
	"#FF875F", // coral
	"#5FFFAF", // mint
	"#FFD75F", // gold
}

// ShameLine deterministically selects a teasing line and a color hint from the
// supplied seed. It is a pure function: the same seed always returns the same
// Shame (so tests are stable), while a caller passing a varying seed at runtime
// (e.g. time.Now().UnixNano()) gets pseudo-random variety. Line and color are
// drawn independently so their pairing also varies with the seed.
//
// The pools are always non-empty (compile-time constants below), so this never
// panics and never returns a zero-value Shame.
func ShameLine(seed int64) Shame {
	// PCG needs two 64-bit words; derive the second from the first with a
	// golden-ratio constant so even seed==0 produces a well-mixed stream while
	// remaining fully deterministic in the seed.
	rng := rand.New(rand.NewPCG(uint64(seed), uint64(seed)^0x9E3779B97F4A7C15))
	line := shameLines[rng.IntN(len(shameLines))]
	color := shameColors[rng.IntN(len(shameColors))]
	return Shame{Text: line, ColorHint: color}
}

// ShameLines returns a copy of the teasing-line pool. Exposed (read-only via
// copy) so the presentation layer or tests can enumerate the content without
// mutating the package's source of truth.
func ShameLines() []string {
	out := make([]string, len(shameLines))
	copy(out, shameLines)
	return out
}

// ShameColors returns a copy of the color-hint palette, mirroring ShameLines.
func ShameColors() []string {
	out := make([]string, len(shameColors))
	copy(out, shameColors)
	return out
}
