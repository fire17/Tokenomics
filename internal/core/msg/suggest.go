package msg

import (
	"encoding/json"
	"fmt"

	"tokenomics/internal/core/registry"
)

// ReservedRecID reports (when set) whether a recommendation id collides with a
// SEEDED/shipped catalog entry, so an ingested suggestion can never shadow a
// shipped rec in the review queue (ADR-M7, P16 — VAL-SUGGEST-003). It is
// injected exactly like usercatalog.Reserved (providers wires both in init):
// dependency inversion keeps core/msg free of any catalog import
// (VAL-MSG-016). nil means "no reserved IDs" (e.g. under a hermetic unit
// test).
var ReservedRecID func(id string) bool

// Suggestion wraps a dev's locally-authored recommendation into a
// kind:suggestion message submitted for org review (DESIGN §5.1 #5, Vision §D
// L40). The rec is carried VERBATIM as the authored registry.Recommendation —
// no third schema (RES-17, P12): it rides SealedBody.Rec AND the top-level
// Message.Rec v1 server-visible projection (OQ-4; suggestions deliberately
// stay envelope_v "1" so the admin review queue can index them — DESIGN §9).
//
// The thread id is the canonical stable/content-addressable grammar
// "suggestion:" + registry.Slugify(rec.Title) (RES-19, unifying the earlier
// suggestion:<id>). threadID may be "" (derive it) or must equal the
// canonical id — a mismatched thread is refused at this cheap-gate.
//
// NormalizeAuthored + Validate run first — the send cheap-gate, reused
// verbatim from the authoring pipeline (DESIGN §4, VAL-SUGGEST-003). The
// returned message is an outbox record: Seq 0 (unsent sentinel), From left
// for the DI layer (core is identity-free), At left zero for Enqueue/server
// stamping.
//
// Emission stops HERE (VAL-SUGGEST-004): accept/reject of a suggestion is the
// spine route POST /v1/suggestions/{id}/accept|reject invoked by the admin
// SPA (OQ-accept, RES-19) — core/msg performs no org-catalog accept/upsert
// write.
func Suggestion(rec registry.Recommendation, threadID string) (Message, error) {
	rec.NormalizeAuthored()
	if err := rec.Validate(); err != nil {
		return Message{}, fmt.Errorf("msg: suggestion rec: %w", err)
	}
	canonical := SuggestionThread(rec.Title)
	if threadID == "" {
		threadID = canonical
	} else if threadID != canonical {
		return Message{}, fmt.Errorf("msg: suggestion thread id %q does not match the canonical %q (RES-19: suggestion:<slug> from the rec title)", threadID, canonical)
	}
	if err := ValidateThreadID(threadID); err != nil {
		return Message{}, err
	}

	sb := SealedBody{Rec: &rec}
	body, err := json.Marshal(sb)
	if err != nil {
		return Message{}, fmt.Errorf("msg: marshal suggestion body: %w", err)
	}
	return Message{
		SchemaVersion: CurrentSchemaVersion,
		Seq:           0,
		ThreadID:      threadID,
		Kind:          "suggestion",
		EnvelopeV:     "1",
		Body:          body,
		Rec:           &rec,
		ClientUUID:    newClientUUID(),
	}, nil
}

// normalizeIngestSuggestion is the suggestion ingest-side normalizer + guard
// (VAL-SUGGEST-003): ingest mirrors send, so the carried rec(s) get
// registry.NormalizeAuthored exactly as the authoring pipeline applies it
// before validation, the top-level v1 projection is kept in lockstep with the
// body (the body is the authoritative carrier), and a rec id that would
// shadow a SEEDED/shipped catalog entry is refused via the injected
// ReservedRecID guard (ADR-M7, P16). Validation itself (rec.Validate via the
// kind Validate hook) still runs in Message.Validate after this normalizer.
func normalizeIngestSuggestion(m *Message, sb *SealedBody) error {
	guard := func(r *registry.Recommendation) error {
		r.NormalizeAuthored()
		if ReservedRecID != nil && ReservedRecID(r.ID) {
			return fmt.Errorf("suggested rec id %q collides with a shipped recommendation (reserved id)", r.ID)
		}
		return nil
	}
	if sb.Rec != nil {
		if err := guard(sb.Rec); err != nil {
			return err
		}
		if m.Rec != nil {
			m.Rec = sb.Rec
		}
	}
	for i := range sb.Recs {
		if err := guard(&sb.Recs[i]); err != nil {
			return fmt.Errorf("recs[%d]: %w", i, err)
		}
	}
	return nil
}
