package tokenomics

import (
	"strings"
	"testing"
)

// LatestEntry must return the FIRST (newest) "## " section of RELEASE_NOTES.md: its
// heading as the title, and a concise, emphasis-stripped, bounded bulleted body.
// The assertions are content-AGNOSTIC — derived from the embedded file itself — so
// rolling a new release entry never breaks this test.
func TestLatestEntry_ParsesNewestSection(t *testing.T) {
	title, body := LatestEntry()

	// The first two "## " headings straight from the source, for bounding checks.
	var heads []string
	for _, ln := range strings.Split(releaseNotes, "\n") {
		if strings.HasPrefix(ln, "## ") {
			heads = append(heads, strings.TrimSpace(strings.TrimPrefix(ln, "## ")))
		}
	}
	if len(heads) < 2 {
		t.Fatalf("expected >=2 release sections to test section bounding, found %d", len(heads))
	}

	// Title is exactly the newest heading, never the next-older one.
	if title != heads[0] {
		t.Errorf("title = %q, want the newest heading %q", title, heads[0])
	}
	if heads[1] != "" && strings.Contains(title, heads[1]) {
		t.Errorf("title leaked the older heading %q", heads[1])
	}

	if body == "" {
		t.Fatal("LatestEntry body is empty; expected concise bullets")
	}
	if !strings.Contains(body, "•") {
		t.Errorf("body should be bulleted, got:\n%s", body)
	}
	// Markdown emphasis stripped so the banner shows no literal ** or `.
	if strings.Contains(body, "**") || strings.Contains(body, "`") {
		t.Errorf("body should strip markdown emphasis, got:\n%s", body)
	}
	// Concise: capped bullet count.
	if n := strings.Count(body, "\n") + 1; n > maxLatestBullets {
		t.Errorf("body has %d lines, want <= %d", n, maxLatestBullets)
	}
	// Bounded: the body must not bleed into the next-older section's heading.
	if heads[1] != "" && strings.Contains(body, heads[1]) {
		t.Errorf("body bled into the older section %q:\n%s", heads[1], body)
	}
}
