package tui

import glamour "charm.land/glamour/v2"

// renderGlamour renders markdown via Glamour with terminal-aware styling. It
// is isolated here so the Glamour dependency is confined to the presentation
// layer. Used for recommendation detail / about panels in the interactive
// frontend.
func renderGlamour(md string) (string, error) {
	return glamour.Render(md, "auto")
}
