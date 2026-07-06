package msg

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"tokenomics/internal/core/testutil/goldentest"
)

// TestPeerThread_SortsDeterministically pins VAL-MSG-013: the peer thread id
// is "peer:<a>+<b>" with the two dev ids sorted, identical regardless of
// argument order.
func TestPeerThread_SortsDeterministically(t *testing.T) {
	cases := []struct{ a, b, want string }{
		{"alice", "bob", "peer:alice+bob"},
		{"bob", "alice", "peer:alice+bob"},
		{"2f00c9aa11d0b3e4", "0a1c9d00e2f14b55", "peer:0a1c9d00e2f14b55+2f00c9aa11d0b3e4"},
		{"0a1c9d00e2f14b55", "2f00c9aa11d0b3e4", "peer:0a1c9d00e2f14b55+2f00c9aa11d0b3e4"},
		{"same", "same", "peer:same+same"},
	}
	for _, c := range cases {
		if got := PeerThread(c.a, c.b); got != c.want {
			t.Errorf("PeerThread(%q,%q) = %q, want %q", c.a, c.b, got, c.want)
		}
	}
	// The contract's exact shape: both argument orders equal the same sorted id.
	if PeerThread("a", "b") != PeerThread("b", "a") {
		t.Fatalf("peer thread id depends on argument order")
	}
}

// TestThreadID_DerivationGolden pins the full §3.3 grammar derivations
// against testdata/thread_ids.golden (regenerate with UPDATE_GOLDEN=1).
func TestThreadID_DerivationGolden(t *testing.T) {
	var b strings.Builder
	for _, d := range []struct{ expr, got string }{
		{`AdminThread("dev-a1b2")`, AdminThread("dev-a1b2")},
		{`PeerThread("alice","bob")`, PeerThread("alice", "bob")},
		{`PeerThread("bob","alice")`, PeerThread("bob", "alice")},
		{`PeerThread("2f00","0a1c")`, PeerThread("2f00", "0a1c")},
		{`SuggestionThread("Cache Warmup Trick")`, SuggestionThread("Cache Warmup Trick")},
		{`SuggestionThread("cache-warmup-trick")`, SuggestionThread("cache-warmup-trick")},
	} {
		fmt.Fprintf(&b, "%s = %s\n", d.expr, d.got)
	}
	// Routed through the single repo helper (VAL-GOLDEN-001); this golden predates
	// the testdata/golden layout, so it is compared in place via AssertFile.
	goldentest.AssertFile(t, []byte(b.String()), filepath.Join("testdata", "thread_ids.golden"))
}

// TestThreadKind_And_Validate covers the grammar helpers: kind extraction,
// strict checks for known kinds, forward-compat acceptance of unknown kinds.
func TestThreadKind_And_Validate(t *testing.T) {
	if k := ThreadKind("admin:dev1"); k != ThreadKindAdmin {
		t.Errorf("ThreadKind(admin:dev1) = %q", k)
	}
	if k := ThreadKind("nocolon"); k != "" {
		t.Errorf("ThreadKind(nocolon) = %q, want empty", k)
	}
	valid := []string{
		"admin:dev1",
		"peer:alice+bob",
		"suggestion:cache-warmup-trick",
		"broadcast:org-wide", // unknown kind: accepted opaquely (P20)
	}
	for _, id := range valid {
		if err := ValidateThreadID(id); err != nil {
			t.Errorf("ValidateThreadID(%q) = %v, want nil", id, err)
		}
	}
	invalid := []string{
		"",               // empty
		"nocolon",        // no separator
		":rest",          // empty kind
		"admin:",         // missing dev id
		"peer:alice",     // one id
		"peer:bob+alice", // unsorted
		"peer:+bob",      // empty first id
		"peer:a+b+c",     // three ids
		"suggestion:",    // missing slug
		"suggestion:Not A Slug",
	}
	for _, id := range invalid {
		if err := ValidateThreadID(id); err == nil {
			t.Errorf("ValidateThreadID(%q) = nil, want error", id)
		}
	}
}
