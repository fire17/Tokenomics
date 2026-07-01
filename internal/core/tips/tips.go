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
	"Press space on a recommendation to project its compounding impact.",
	"f cycles the banner font, i toggles the ï.",
	"r opens the rating breakdown and your biggest lever.",
	"w toggles live watch mode so numbers refresh as you work.",
	"Hit ? anywhere to see every keybinding for the current view.",
	"Press tab to switch between the Claude and Codex economy panes.",
	"m opens the recommendation menu; enter drills into action options.",
	"Your Max-$200 multiplier is computed live from real usage, never hardcoded.",
	"Toggle a method with x to see the multiplier recompute side by side.",
	"Press c to copy the current snapshot as JSON to your clipboard.",
	"Run with --headless to emit the central-report payload for scripting.",
	"g jumps to the top of any list; G jumps to the bottom.",
	"Press / to filter the catalog, then esc to clear the filter.",
	"d toggles the daily / weekly / monthly usage breakdown.",
	"Estimated savings are labelled ESTIMATE and stay fully configurable.",
	"Press v to reveal the provenance and access date behind each price.",
	"o sorts recommendations by impact so your biggest win floats to the top.",
	"Sidechain and subagent usage is flagged so totals stay honest.",
	"Press s to save your current method selection to your profile.",
	"q quits, but your last snapshot is cached for an instant next launch.",
}
