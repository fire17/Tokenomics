package msg

import (
	"encoding/json"
	"time"

	"tokenomics/internal/core/registry"
)

// CurrentSchemaVersion is the schema_version writers emit for both message
// records and the store index. Readers tolerate any version ≤ current
// (up-convert on Load) and skip+log future versions (P20, DESIGN §8).
const CurrentSchemaVersion = "1"

// Message is the canonical messaging type (RES-2 owner). It is field-for-field
// identical to wire.Message (via T2 parity golden); neither struct imports the
// other (ADR-S16). wire.Message serves as the transport mirror on the spine.
//
// Seq is int64 (RES-5): the server assigns a per-thread value ≥1; the value 0
// is the unsent-local sentinel denoting an outbox record not yet acked by the
// server. At is server-authoritative. Body is opaque from day one to support
// E2E sealing (envelope_v "2") without migration. Rec/Rating are top-level
// omitempty pointers at envelope_v "1" and fold into SealedBody at "2".
type Message struct {
	SchemaVersion string    `json:"schema_version"`
	Seq           int64     `json:"seq"`
	ThreadID      string    `json:"thread_id"`
	From          string    `json:"from"`
	At            time.Time `json:"at"`
	Kind          string    `json:"kind"`
	EnvelopeV     string    `json:"envelope_v"`
	Body          []byte    `json:"body"`

	Rec        *registry.Recommendation `json:"rec,omitempty"`
	Rating     *int                     `json:"rating,omitempty"`
	ClientUUID string                   `json:"client_uuid"`
}

// Unsent reports whether the message is a local, not-yet-sent record — the
// Seq==0 sentinel. The server assigns Seq ≥1 on ingest.
func (m Message) Unsent() bool { return m.Seq == 0 }

// SealedBody is the inner encrypted/sealed payload carrier (RES-14, RES-20).
// Every field is omitempty; an empty SealedBody marshals to {} (no keys).
// Choices is opaque json.RawMessage forwarded verbatim without decoding (so
// msg never imports social). At envelope_v "2", Rec/Rating migrate from
// Message top-level into SealedBody and the top-level Body becomes the
// ciphertext.
type SealedBody struct {
	Text       string                    `json:"text,omitempty"`
	Experience string                    `json:"experience,omitempty"`
	Rec        *registry.Recommendation  `json:"rec,omitempty"`
	Recs       []registry.Recommendation `json:"recs,omitempty"`
	Rating     *int                      `json:"rating,omitempty"`
	RecScope   string                    `json:"rec_scope,omitempty"`
	Choices    json.RawMessage           `json:"choices,omitempty"` // T5 --with-profile bytes forwarded verbatim
}
