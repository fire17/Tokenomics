package version

import (
	"regexp"
	"testing"
)

// hex8 matches exactly 8 lowercase hex characters — the BuildID contract.
var hex8 = regexp.MustCompile(`^[0-9a-f]{8}$`)

// BuildID must be 8 lowercase-hex chars (the sha256 prefix, or the mtime
// fallback in a sandbox that hides the executable) — never empty, never upper.
func TestBuildID_Format(t *testing.T) {
	id := BuildID()
	if !hex8.MatchString(id) {
		t.Errorf("BuildID() = %q, want 8 lowercase-hex chars", id)
	}
}

// BuildID is memoized (sync.Once): repeated calls return the identical value, so
// the banner never flickers between two ids within one process.
func TestBuildID_StableAcrossCalls(t *testing.T) {
	first := BuildID()
	for i := 0; i < 5; i++ {
		if got := BuildID(); got != first {
			t.Fatalf("BuildID() call %d = %q, want stable %q", i, got, first)
		}
	}
}

// Version must be a non-empty release string the banner can show.
func TestVersion_NonEmpty(t *testing.T) {
	if Version == "" {
		t.Error("Version must be set")
	}
}
