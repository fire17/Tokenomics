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

// sourceHeadings returns every "## " heading text from the embedded file, in order
// (newest first) — the ground truth other tests bound their assertions against.
func sourceHeadings() []string {
	var heads []string
	for _, ln := range strings.Split(releaseNotes, "\n") {
		if strings.HasPrefix(ln, "## ") {
			heads = append(heads, strings.TrimSpace(strings.TrimPrefix(ln, "## ")))
		}
	}
	return heads
}

// VersionTitles must return EVERY "## " heading, heading-text only, newest first —
// matching the source order exactly. Content-agnostic: derived from the embedded file.
func TestVersionTitles_AllHeadingsInOrder(t *testing.T) {
	heads := sourceHeadings()
	got := VersionTitles()

	if len(got) != len(heads) {
		t.Fatalf("VersionTitles returned %d titles, want %d", len(got), len(heads))
	}
	for i := range heads {
		if got[i] != heads[i] {
			t.Errorf("title[%d] = %q, want %q", i, got[i], heads[i])
		}
		// Heading text only: no leftover markdown "## " prefix, no surrounding space.
		if strings.HasPrefix(got[i], "## ") {
			t.Errorf("title[%d] kept the markdown prefix: %q", i, got[i])
		}
		if got[i] != strings.TrimSpace(got[i]) {
			t.Errorf("title[%d] not trimmed: %q", i, got[i])
		}
	}
}

// Entries must return one Entry per "## " section, newest first, each with the
// heading as Title and a concise, emphasis-stripped, bounded body — the same shaping
// as LatestEntry. Content-agnostic: bounded against the source headings.
func TestEntries_AllSectionsShaped(t *testing.T) {
	heads := sourceHeadings()
	if len(heads) < 2 {
		t.Fatalf("expected >=2 release sections, found %d", len(heads))
	}
	got := Entries()

	if len(got) != len(heads) {
		t.Fatalf("Entries returned %d entries, want %d sections", len(got), len(heads))
	}
	for i, e := range got {
		if e.Title != heads[i] {
			t.Errorf("entry[%d].Title = %q, want %q", i, e.Title, heads[i])
		}
		// Body shaping mirrors LatestEntry: emphasis stripped, bounded bullet count.
		if strings.Contains(e.Body, "**") || strings.Contains(e.Body, "`") {
			t.Errorf("entry[%d] body kept markdown emphasis:\n%s", i, e.Body)
		}
		if e.Body != "" {
			if n := strings.Count(e.Body, "\n") + 1; n > maxLatestBullets {
				t.Errorf("entry[%d] body has %d lines, want <= %d", i, n, maxLatestBullets)
			}
		}
		// Bounded: a section body must not bleed into the next-older heading.
		if i+1 < len(heads) && heads[i+1] != "" && strings.Contains(e.Body, heads[i+1]) {
			t.Errorf("entry[%d] body bled into older section %q:\n%s", i, heads[i+1], e.Body)
		}
	}

	// The first Entry must equal LatestEntry — both parse the newest section.
	lt, lb := LatestEntry()
	if got[0].Title != lt || got[0].Body != lb {
		t.Errorf("Entries[0] = {%q,%q}, want LatestEntry {%q,%q}", got[0].Title, got[0].Body, lt, lb)
	}
}
