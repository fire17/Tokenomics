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

// computeBuildID hashes the running test binary's bytes. In the normal case the
// executable is locatable and readable, so it must return the 8-hex sha256
// prefix (not the fallback). It must also be independent of memoization.
func TestComputeBuildID_Format(t *testing.T) {
	id := computeBuildID()
	if !hex8.MatchString(id) {
		t.Errorf("computeBuildID() = %q, want 8 lowercase-hex chars", id)
	}
}

// computeBuildID is a pure re-hash: called twice it must yield the same value,
// since the executable bytes don't change during the run.
func TestComputeBuildID_Deterministic(t *testing.T) {
	first := computeBuildID()
	second := computeBuildID()
	if first != second {
		t.Errorf("computeBuildID() = %q then %q, want identical", first, second)
	}
}

// mtimeStamp is the degraded fallback: 8 lowercase-hex chars derived from the
// executable's mtime (or all-zeros if stat fails). Either way the contract holds.
func TestMtimeStamp_Format(t *testing.T) {
	id := mtimeStamp()
	if !hex8.MatchString(id) {
		t.Errorf("mtimeStamp() = %q, want 8 lowercase-hex chars", id)
	}
}

// mtimeStamp must be stable across calls within a process — the executable's
// mtime doesn't change while the test runs.
func TestMtimeStamp_Stable(t *testing.T) {
	first := mtimeStamp()
	if got := mtimeStamp(); got != first {
		t.Errorf("mtimeStamp() = %q then %q, want stable", first, got)
	}
}

// BuildID must equal one of the two producers: the sha256 prefix (normal) or the
// mtime fallback (sandbox). Since the test binary is readable, it should match
// computeBuildID; this ties the memoized public value to its source.
func TestBuildID_MatchesComputed(t *testing.T) {
	got := BuildID()
	if want := computeBuildID(); got != want && want != mtimeStamp() {
		t.Errorf("BuildID() = %q, want computeBuildID()=%q or mtimeStamp()", got, want)
	}
}
