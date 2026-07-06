package wire

import (
	"encoding/json"
	"fmt"
	"time"
)

// Envelope is the outer frame an agent POSTs to /v1/outbox and the server frames
// on delivery. ID is the client UUID/ULID idempotency key (RES-11c). SentAt is
// advisory — server time is authoritative. Body carries a marshalled Message (or
// other kind-specific payload) opaquely.
//
// An unrecognized Kind is NEVER rejected on decode: it is preserved so the caller
// can log-and-ack (ADR-18). See DecodeEnvelope and KnownKind.
type Envelope struct {
	SchemaVersion string          `json:"schema_version"`   // "1"
	Kind          string          `json:"kind"`             // chat|feedback|suggestion|share|friend-msg|rec-share|<unknown>
	ID            string          `json:"id"`               // client UUID/ULID = idempotency key
	DevID         string          `json:"dev_id,omitempty"` // server-authoritative once enrolled
	SentAt        time.Time       `json:"sent_at"`          // advisory; server time authoritative
	Body          json.RawMessage `json:"body"`             // opaque; a marshalled Message at kinds chat|feedback|suggestion|share
}

// Envelope kind constants. chat|feedback|suggestion|share are the /v1/outbox
// accepted set (VAL-PROTO-002). friend-msg|rec-share also ride the outbox but are
// registered by the social track via msg.Register (RES-FRIEND).
const (
	KindChat       = "chat"
	KindFeedback   = "feedback"
	KindSuggestion = "suggestion"
	KindShare      = "share"
	KindFriendMsg  = "friend-msg"
	KindRecShare   = "rec-share"
)

// OutboxKinds is the /v1/outbox accepted kind set named by VAL-PROTO-002 — the
// single source of truth for that set (OutboxKind is derived from it).
var OutboxKinds = []string{KindChat, KindFeedback, KindSuggestion, KindShare}

// outboxKindSet is the O(1) membership index over OutboxKinds.
var outboxKindSet = func() map[string]bool {
	m := make(map[string]bool, len(OutboxKinds))
	for _, k := range OutboxKinds {
		m[k] = true
	}
	return m
}()

// knownKinds is the full set of message kinds this build recognizes. Anything
// outside it decodes cleanly (log+ack) but is reported unknown by KnownKind.
var knownKinds = map[string]bool{
	KindChat:       true,
	KindFeedback:   true,
	KindSuggestion: true,
	KindShare:      true,
	KindFriendMsg:  true,
	KindRecShare:   true,
}

// KnownKind reports whether kind is a message kind this build recognizes. It is
// the log+ack discriminator: an unknown kind is accepted and preserved, and the
// caller uses this to decide whether to log it as forward-compat traffic.
func KnownKind(kind string) bool { return knownKinds[kind] }

// OutboxKind reports whether kind is in the /v1/outbox accepted set
// (VAL-PROTO-002: chat|feedback|suggestion|share). It is derived from OutboxKinds
// so the accepted set is defined in exactly one place.
func OutboxKind(kind string) bool { return outboxKindSet[kind] }

// DecodeEnvelope parses an Envelope. It errors ONLY on malformed JSON; an unknown
// Kind or an unknown schema_version is preserved with no error so the caller can
// log-and-ack, never reject (VAL-WIRE-005 / ADR-18). Body is preserved intact.
func DecodeEnvelope(data []byte) (Envelope, error) {
	var e Envelope
	if err := json.Unmarshal(data, &e); err != nil {
		return Envelope{}, fmt.Errorf("wire: decode envelope: %w", err)
	}
	return e, nil
}

// DecodeMessage parses a Message from an Envelope body (or any wire bytes). Like
// DecodeEnvelope it errors only on malformed JSON; an unknown message Kind or
// schema_version is preserved (log+ack).
func DecodeMessage(data []byte) (Message, error) {
	var m Message
	if err := json.Unmarshal(data, &m); err != nil {
		return Message{}, fmt.Errorf("wire: decode message: %w", err)
	}
	return m, nil
}
