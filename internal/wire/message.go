package wire

import (
	"time"

	"tokenomics/internal/core/registry"
)

// Message is the TRANSPORT MIRROR of the messaging-owned msg.Message (RES-2). It
// is field-for-field identical to msg.Message (name / json-tag / reflect-kind);
// neither struct imports the other (ADR-S16). Field TYPES are set by the owner
// (messaging); this mirror conforms. A T2 golden pins wire.Message ≡ msg.Message
// once the owner package lands; TestWireMsgParity here guards against drift from
// the owner design in the meantime.
//
// Seq is int64 (NOT uint64, RES-5): the server assigns a per-thread value ≥1;
// the value 0 is the unsent-local sentinel. At is server-authoritative. Body is
// opaque from day one so the peer-E2E seam (envelope_v "2") lands without
// migration. Rec/Rating are top-level omitempty pointers at envelope_v "1"
// (server-visible) and fold into the sealed Body at "2" with no schema bump.
type Message struct {
	SchemaVersion string    `json:"schema_version"`
	Seq           int64     `json:"seq"`        // server-assigned ≥1; 0 = unsent-local sentinel (RES-5)
	ThreadID      string    `json:"thread_id"`  // "admin:<dev>" | "peer:<a>+<b>" | "suggestion:<slug>"
	From          string    `json:"from"`       // dev-id | "admin" | "system"
	At            time.Time `json:"at"`         // server-assigned (authoritative)
	Kind          string    `json:"kind"`       // chat|feedback|suggestion|share|friend-msg|rec-share — unknown ⇒ log+ack
	EnvelopeV     string    `json:"envelope_v"` // "1" plaintext-in-TLS | "2" reserved E2E ciphertext (SEAM-E2E)
	Body          []byte    `json:"body"`       // opaque from day one — E2E lands without migration

	Rec        *registry.Recommendation `json:"rec,omitempty"`    // top-level omitempty at envelope_v "1"; nil + folded into SealedBody at "2"
	Rating     *int                     `json:"rating,omitempty"` // feedback 1..5
	ClientUUID string                   `json:"client_uuid"`      // dedupe key = Envelope.ID (RES-11c)
}

// Unsent reports whether the message is a local, not-yet-sent record — the
// Seq==0 sentinel. The server assigns Seq ≥1 on ingest, so a decoded message
// with Seq==0 has never round-tripped through the spine (RES-5).
func (m Message) Unsent() bool { return m.Seq == 0 }
