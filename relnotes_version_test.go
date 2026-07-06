package tokenomics

import (
	"strings"
	"testing"

	"tokenomics/internal/version"
)

// TestVersion_MatchesNewestReleaseNote enforces the RELEASE_NOTES discipline
// (hard rule 3 / release automation): internal/version.Version MUST equal the
// version tag of the newest "## " heading in RELEASE_NOTES.md. Rolling a release
// means bumping BOTH in lockstep — this test fails loudly the moment they drift,
// so a stale Version or an unrecorded release can never merge.
//
// Headings are formatted "vX.Y.Z — DATE · summary", so the newest heading's first
// whitespace-delimited token is "v"+Version. The check is content-agnostic: it
// derives the expectation from the embedded file, never a hard-coded literal, so
// a legitimate lockstep bump keeps it green.
func TestVersion_MatchesNewestReleaseNote(t *testing.T) {
	titles := VersionTitles()
	if len(titles) == 0 {
		t.Fatal("RELEASE_NOTES.md has no '## ' section headings")
	}

	fields := strings.Fields(titles[0])
	if len(fields) == 0 {
		t.Fatalf("newest RELEASE_NOTES heading is empty: %q", titles[0])
	}
	tag := fields[0]

	want := "v" + version.Version
	if tag != want {
		t.Errorf("newest RELEASE_NOTES.md heading version = %q, want %q "+
			"(== \"v\"+internal/version.Version, which is %q).\n"+
			"Bump internal/version.Version and the RELEASE_NOTES.md top entry in "+
			"lockstep (hard rule 3).", tag, want, version.Version)
	}
}
