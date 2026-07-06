// Package gradient maps a tokenomics multiplier to a position on a
// red -> orange -> yellow -> green -> cyan -> blue -> violet rainbow and
// renders it as a hex color string.
//
// The mapping is LOG-normalized between 1x (the baseline, red end) and a
// theoretical maximum multiplier Mmax (the violet end): a multiplier climbing
// from 1x toward Mmax sweeps the full spectrum, but because the scale is
// logarithmic the early, easy gains near 1x move the hue quickly while the
// diminishing returns near Mmax move it slowly. This matches how token
// economics compounds.
//
// This is a core engine package (VAL-ARCH-001): it imports only the standard
// library and never a presentation/TUI package. A presentation layer (banner,
// TUI, etc.) imports this and applies the returned hex strings; this package
// itself knows nothing about lipgloss, terminals, or rendering.
package gradient
