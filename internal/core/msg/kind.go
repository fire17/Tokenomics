package msg

import (
	"fmt"
	"log"
	"sync"
)

// KindSpec describes a registered message Kind. It is the open-closed registry
// entry that allows callers to introduce new Kinds at init time without editing
// internal/core/msg (ADR-M7, P2/P24) — spine registers admin-msg/system-notice,
// T5-social registers its kinds, all via Register with zero core edit.
type KindSpec struct {
	Name string
	// Doc is optional documentation of the Kind's purpose and expected body format.
	Doc string
	// Persisted marks the kind as stored in the local NDJSON log (every
	// built-in kind is; a future transient kind may opt out).
	Persisted bool
	// NotifyBadge marks an inbound message of this kind as counting toward
	// the unread badge (DESIGN §4 default table: chat/suggestion/share badge,
	// feedback and control frames do not).
	NotifyBadge bool
	// Validate is the optional kind-specific cheap-gate (DESIGN §4), run at
	// BOTH send (Enqueue) and ingest (P16) against the envelope_v "1" message
	// and its decoded SealedBody. It must be cheap, pure, and nil-safe on any
	// field. A nil Validate means "no kind-specific rules".
	Validate func(Message, SealedBody) error
	// NormalizeIngest is the optional kind-specific ingest-side normalizer +
	// guard (additive KindSpec field per ADR-M7), run by Store.Ingest on the
	// decoded envelope_v "1" body BEFORE the Validate cheap-gate — mirroring
	// the send path, where normalization precedes validation (e.g. suggestion
	// applies registry.NormalizeAuthored plus the injected ReservedRecID
	// shipped-rec shadow guard, VAL-SUGGEST-003). It may rewrite the message
	// and body (the store re-marshals); a non-nil error rejects that message
	// (skipped, never failing the rest of the batch). Sealed ("2") bodies are
	// not visible here and skip it.
	NormalizeIngest func(*Message, *SealedBody) error
}

// kindRegistry is the global open-closed Kind registry. Registration is init-time-only
// so concurrent Resolve on the ingest path is race-free (P24). Access is serialized by mu.
var (
	mu   sync.Mutex
	spec = make(map[string]KindSpec)
)

// Register installs a new Kind into the injected registry. It must be called at
// init time (package init() or startup wiring), before any concurrent Resolve
// runs on the sync/ingest goroutines — all writes complete during
// single-threaded init, so the hot path needs no lock discipline beyond mu
// (DESIGN §4 registry concurrency contract, P24). Duplicate registrations
// panic (init-time safety). Unknown, never-registered kinds are still ACCEPTED
// by the store (log+ack, stored opaquely — P20); registration only adds
// badge/validation semantics, it is never required for ingest.
func Register(kind string, ks KindSpec) {
	mu.Lock()
	defer mu.Unlock()
	if _, exists := spec[kind]; exists {
		log.Panicf("msg.Register: kind %q already registered", kind)
	}
	spec[kind] = ks
}

// Resolve returns the KindSpec for a registered Kind, or (KindSpec{}, false) if
// not registered. Forward-compat: unknown Kinds are accepted (never rejected),
// logged, and stored opaquely (ADR-M7, P20). Concurrent Resolve calls are race-free
// because spec is never modified after init time.
func Resolve(kind string) (KindSpec, bool) {
	mu.Lock()
	defer mu.Unlock()
	ks, ok := spec[kind]
	return ks, ok
}

// validateRecPayload is the shared suggestion/share cheap-gate (DESIGN §4):
// the carried recommendation(s) — SealedBody.Rec or .Recs, reused VERBATIM
// from registry.Recommendation (no third schema, RES-17/P12) — must each pass
// registry.Recommendation.Validate. Exactly one of Rec/Recs must be present.
func validateRecPayload(_ Message, sb SealedBody) error {
	switch {
	case sb.Rec != nil && len(sb.Recs) > 0:
		return fmt.Errorf("carries both rec and recs (want exactly one)")
	case sb.Rec != nil:
		return sb.Rec.Validate()
	case len(sb.Recs) > 0:
		for i := range sb.Recs {
			if err := sb.Recs[i].Validate(); err != nil {
				return fmt.Errorf("recs[%d]: %w", i, err)
			}
		}
		return nil
	default:
		return fmt.Errorf("carries no recommendation payload")
	}
}

// validateFeedback is the feedback cheap-gate (DESIGN §4, finding-added):
// rating within 1..5 and the NL experience under its 4 KB cap, rejected at
// Enqueue before a bad record can reach the admin dashboard. The range and
// length checks themselves run inside DecodeBody/Validate for every kind;
// here we require feedback to actually carry a rating or experience.
func validateFeedback(m Message, sb SealedBody) error {
	if sb.Rating == nil && m.Rating == nil && sb.Experience == "" {
		return fmt.Errorf("carries neither a rating nor an experience")
	}
	return nil
}

func init() {
	// The default kind table (DESIGN §4): chat{Persisted,NotifyBadge},
	// feedback{Persisted,Validate}, suggestion{Persisted,NotifyBadge,Validate},
	// share{Persisted,NotifyBadge,Validate}. Registered at package init time so
	// they are serialized with any user-supplied init-time Register calls.
	Register("chat", KindSpec{
		Name:        "chat",
		Doc:         "Free-form chat text in SealedBody.Text (dev↔admin or peer).",
		Persisted:   true,
		NotifyBadge: true,
	})
	Register("feedback", KindSpec{
		Name:      "feedback",
		Doc:       "Rating 1..5 + NL experience (≤4KB); general vs rec-scoped via SealedBody.RecScope.",
		Persisted: true,
		Validate:  validateFeedback,
	})
	Register("suggestion", KindSpec{
		Name:            "suggestion",
		Doc:             "Dev-authored registry.Recommendation carried verbatim in SealedBody.Rec for admin review.",
		Persisted:       true,
		NotifyBadge:     true,
		Validate:        validateRecPayload,
		NormalizeIngest: normalizeIngestSuggestion,
	})
	Register("share", KindSpec{
		Name:        "share",
		Doc:         "Recommendation share: SealedBody.Rec (single) or .Recs (whole config) verbatim (RES-17, no third schema).",
		Persisted:   true,
		NotifyBadge: true,
		Validate:    validateRecPayload,
	})
	// T5-social's kinds, pre-registered as built-ins (VAL-MSG-010/011).
	Register("friend-msg", KindSpec{
		Name:      "friend-msg",
		Doc:       "Social friend-control message carrying opaque FriendControl body (T5 social-owned; spine is the authoritative decoder/applier). Control frame: does not badge.",
		Persisted: true,
	})
	Register("rec-share", KindSpec{
		Name:        "rec-share",
		Doc:         "Recommendation share carrying SealedBody.Rec/Recs (no new payload type, RES-17).",
		Persisted:   true,
		NotifyBadge: true,
		Validate:    validateRecPayload,
	})
}
