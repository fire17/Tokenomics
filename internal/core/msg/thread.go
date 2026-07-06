package msg

import (
	"fmt"
	"sort"
	"strings"

	"tokenomics/internal/core/registry"
)

// Thread-ID grammar (DESIGN §3.3, adopted verbatim; RECONCILIATION RES-19):
//
//	admin:<dev>          — the per-dev dev↔admin thread
//	peer:<a>+<b>         — dev↔dev thread; the two dev ids are SORTED so the
//	                       id is identical regardless of argument order
//	suggestion:<slug>    — suggestion review thread; <slug> = registry.Slugify
//	                       output (stable / content-addressable)
//
// Unknown "<kind>:<rest>" prefixes are accepted by ValidateThreadID
// (forward-compat, P20): spine may introduce new thread kinds without a core
// edit. Only the three known grammars above are shape-checked.
const (
	// ThreadKindAdmin/Peer/Suggestion are the ThreadMeta.Kind values for the
	// three known grammars (DESIGN §3.4).
	ThreadKindAdmin      = "admin"
	ThreadKindPeer       = "peer"
	ThreadKindSuggestion = "suggestion"
)

// AdminThread returns the per-dev dev↔admin thread id "admin:<dev>"
// (DESIGN §3.3; §D L38 per-dev threading falls straight out of it).
func AdminThread(devID string) string {
	return ThreadKindAdmin + ":" + devID
}

// PeerThread returns the dev↔dev thread id "peer:<a>+<b>" with the two dev
// ids sorted lexicographically, so PeerThread(a,b) == PeerThread(b,a) —
// the deterministic grammar VAL-MSG-013 pins. Empty or '+'-bearing ids are
// caught by ValidateThreadID at the send/ingest cheap-gate, not here.
func PeerThread(a, b string) string {
	if b < a {
		a, b = b, a
	}
	return ThreadKindPeer + ":" + a + "+" + b
}

// SuggestionThread returns the suggestion thread id "suggestion:<slug>". The
// input is slugified via registry.Slugify (idempotent on an already-slugified
// id), keeping the grammar stable/content-addressable (RES-19).
func SuggestionThread(titleOrSlug string) string {
	return ThreadKindSuggestion + ":" + registry.Slugify(titleOrSlug)
}

// ThreadKind returns the "<kind>" prefix of a thread id ("admin", "peer",
// "suggestion", or whatever unknown kind the id carries), or "" when the id
// has no ":" separator. It feeds ThreadMeta.Kind.
func ThreadKind(threadID string) string {
	kind, _, ok := strings.Cut(threadID, ":")
	if !ok {
		return ""
	}
	return kind
}

// ValidateThreadID shape-checks a thread id against the grammar. The three
// known kinds are checked strictly; an unknown "<kind>:<rest>" is accepted
// (forward-compat, P20). An id with no ":" separator, or a known kind with a
// malformed remainder, is rejected — this is part of the send/ingest
// cheap-gate (Message.Validate).
func ValidateThreadID(threadID string) error {
	kind, rest, ok := strings.Cut(threadID, ":")
	if !ok || kind == "" {
		return fmt.Errorf("msg: thread id %q: want \"<kind>:<rest>\" (grammar §3.3)", threadID)
	}
	switch kind {
	case ThreadKindAdmin:
		if rest == "" {
			return fmt.Errorf("msg: thread id %q: admin thread needs a dev id (admin:<dev>)", threadID)
		}
	case ThreadKindPeer:
		a, b, ok := strings.Cut(rest, "+")
		if !ok || a == "" || b == "" {
			return fmt.Errorf("msg: thread id %q: peer thread needs two dev ids (peer:<a>+<b>)", threadID)
		}
		if strings.Contains(b, "+") {
			return fmt.Errorf("msg: thread id %q: peer thread carries exactly two dev ids", threadID)
		}
		if !sort.StringsAreSorted([]string{a, b}) {
			return fmt.Errorf("msg: thread id %q: peer dev ids must be sorted (use PeerThread)", threadID)
		}
	case ThreadKindSuggestion:
		if rest == "" || registry.Slugify(rest) != rest {
			return fmt.Errorf("msg: thread id %q: suggestion thread needs a slug (suggestion:<slug>)", threadID)
		}
	default:
		// Unknown thread kind: accepted opaquely (forward-compat, P20).
	}
	return nil
}
