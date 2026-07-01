// Package tokenomics is the module root. Its only job is to embed the release
// notes so the binary can show "what changed" on a dev-mode reload fully offline:
// go:embed can only reach files at or below the embedding file's directory, and
// RELEASE_NOTES.md lives here at the module root — so the embed and its parser
// live here too, importable as "tokenomics" by the TUI (internal/tui).
package tokenomics

import (
	_ "embed"
	"strings"
)

//go:embed RELEASE_NOTES.md
var releaseNotes string

// maxLatestBullets caps how many bullets LatestEntry surfaces so the reload
// banner stays a compact glance, not a wall of text.
const maxLatestBullets = 3

// LatestEntry parses the embedded RELEASE_NOTES.md and returns the FIRST "## …"
// section — the newest release, since the file is maintained newest-first. title
// is the heading text (e.g. "v0.1.1 — 2026-07-01 · dev-mode + live reload"); body
// is a concise what-changed: the section's first few bullets, one per line,
// prefixed "• " with markdown emphasis stripped and long lines trimmed. Both are
// "" when the file has no "## " section.
func LatestEntry() (title, body string) {
	lines := strings.Split(releaseNotes, "\n")

	// Locate the first "## " heading (the latest entry).
	head := -1
	for i, ln := range lines {
		if strings.HasPrefix(ln, "## ") {
			head = i
			break
		}
	}
	if head < 0 {
		return "", ""
	}
	title = strings.TrimSpace(strings.TrimPrefix(lines[head], "## "))

	// Collect that section's lines up to the next "## " heading.
	var section []string
	for _, ln := range lines[head+1:] {
		if strings.HasPrefix(ln, "## ") {
			break
		}
		section = append(section, ln)
	}
	return title, conciseBullets(section)
}

// Entry is one parsed release-notes section: its heading and a concise, emphasis-
// stripped bulleted body (same shaping as LatestEntry).
type Entry struct {
	Title string
	Body  string
}

// Entries returns EVERY release section (newest first) — title + concise body — for
// the scrollable release-notes panel in the help overlay. Reads the embedded file, so
// it reflects the latest notes on each rebuild/reload.
func Entries() []Entry {
	lines := strings.Split(releaseNotes, "\n")
	var out []Entry
	for i := 0; i < len(lines); {
		if !strings.HasPrefix(lines[i], "## ") {
			i++
			continue
		}
		title := strings.TrimSpace(strings.TrimPrefix(lines[i], "## "))
		var section []string
		j := i + 1
		for ; j < len(lines) && !strings.HasPrefix(lines[j], "## "); j++ {
			section = append(section, lines[j])
		}
		out = append(out, Entry{Title: title, Body: conciseBullets(section)})
		i = j
	}
	return out
}

// VersionTitles returns every release heading (newest first) — the "## …" lines,
// heading text only. The help overlay lists these as the compact version history;
// like LatestEntry it reads the embedded file, so it refreshes on a dev reload.
func VersionTitles() []string {
	var out []string
	for _, ln := range strings.Split(releaseNotes, "\n") {
		if strings.HasPrefix(ln, "## ") {
			out = append(out, strings.TrimSpace(strings.TrimPrefix(ln, "## ")))
		}
	}
	return out
}

// conciseBullets reduces a section body to at most maxLatestBullets tidy lines: it
// keeps "- "/"* " bullets (and, if a section leads with prose before any bullet,
// that lead paragraph), strips markdown emphasis, trims each to one glance-able
// line, and drops blanks and horizontal rules.
func conciseBullets(lines []string) string {
	var out []string
	for _, raw := range lines {
		t := strings.TrimSpace(raw)
		if t == "" || t == "---" {
			continue
		}
		switch {
		case strings.HasPrefix(t, "- "), strings.HasPrefix(t, "* "):
			out = append(out, "• "+trimLine(cleanInline(t[2:])))
		case len(out) == 0:
			// A lead paragraph before the first bullet — keep it as the opener.
			out = append(out, trimLine(cleanInline(t)))
		}
		if len(out) >= maxLatestBullets {
			break
		}
	}
	return strings.Join(out, "\n")
}

// cleanInline strips the markdown emphasis that would render as literal noise in a
// terminal banner: bold/italic asterisks and inline-code backticks, then collapses
// runs of whitespace.
func cleanInline(s string) string {
	r := strings.NewReplacer("**", "", "`", "")
	return strings.Join(strings.Fields(r.Replace(s)), " ")
}

// trimLine caps a bullet at maxBulletRunes runes (rune-safe), appending an ellipsis
// when it had to cut, so each banner line stays a single readable glance.
func trimLine(s string) string {
	const maxBulletRunes = 78
	rs := []rune(s)
	if len(rs) <= maxBulletRunes {
		return s
	}
	return strings.TrimRight(string(rs[:maxBulletRunes]), " ") + "…"
}
