// Package tokenomics is the module root. Its only job is to embed the release
// notes so the binary can show "what changed" on a dev-mode reload fully offline:
// the go:embed directive can only reach files at or below the embedding file's directory, and
// RELEASE_NOTES.md lives here at the module root — so the embed and its parser
// live here too, importable as "tokenomics" by the TUI (internal/tui).
package tokenomics
