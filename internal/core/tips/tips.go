// Package tips holds short, friendly, one-line feature tips for the
// Tokenomics CLI. It is pure content/data: a presentation layer (TUI, help
// footer, banner rotator, etc.) decides how and when to surface a tip.
//
// This is a core engine package (VAL-ARCH-001): it imports only the standard
// library and never a presentation/TUI package.
package tips

// Tips is the curated list of one-line feature tips. Each entry is a single,
// self-contained, human-friendly line (no trailing newline, no blank lines).
var Tips = []string{
	"Press space in the recommendations menu to toggle a rec active — every tokenomics number updates live.",
	"f cycles the banner font; i toggles the ï in Tokenomïcs.",
	"r opens the rating drill-down so you can see how your score is built.",
	"w toggles live watch mode so numbers refresh as you work.",
	"Hit ? anywhere to see every keybinding for the current view, plus the full release notes.",
	"t cycles the decorative banner prefix glyph.",
	"C cycles the banner colors: static, dynamic, scroll, hue-cycle, pulse, and wave.",
	"Press m or enter on the dashboard to open the menu, then enter to drill into action options.",
	"Your Max-$200 arbitrage multiplier is computed live from real usage (tokens × API list ÷ plan cost), never hardcoded.",
	"Press c to compare recommendation sets side by side in mock columns.",
	"In compare, space toggles a rec on or off in a mock column and the totals recompute side by side.",
	"In compare, a adds a mock column, A adds an all-on max column, and d or x removes one.",
	"Run with --json to emit the snapshot as the headless contract for scripting.",
	"g jumps to the top of any list; G jumps to the bottom.",
	"In the menu, p toggles the descriptions panel on the right.",
	"The . key cycles the bottom status line between action, value, and context.",
	"Configurable estimates are named in the snapshot and shown as ESTIMATE, never asserted as fact.",
	"Each price carries its provenance and access date so you can trace where a number came from.",
	"Recommendation multipliers show a confidence level, so low-confidence estimates read as estimates.",
	"Deferring token-heavy work to Codex (GPT-5.5) is a caveated ~3.36× cheaper estimate; Claude can even spawn a Codex subagent.",
	"In dev mode, ctrl+r toggles auto-reload so the binary re-execs when you rebuild it.",
	"Pass --provider ccusage to read usage from ccusage instead of the native reader.",
	"In the menu, s mock-submits your selected set — a placeholder that installs nothing.",
	"Tokens served from cache are measured and credited, so your savings stay honest.",
	"q or ctrl+c quits; a warm launch reuses the parse cache so the next start is fast.",
}
