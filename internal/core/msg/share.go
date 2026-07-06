package msg

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"

	"tokenomics/internal/core/registry"
)

// newClientUUID generates a fresh client idempotency UUID (P15 — the dedupe
// mechanism). It is a package variable so tests inject a deterministic
// source (P19). The default is a UUIDv4-shaped random id from math/rand/v2
// (runtime-entropy-seeded ChaCha8) — an idempotency key, not a secret, so
// core/msg stays free of any crypto import (VAL-MSG-016, CH4).
var newClientUUID = func() string {
	hi, lo := rand.Uint64(), rand.Uint64()
	hi = hi&^(uint64(0xf)<<48) | uint64(4)<<48 // version 4 nibble
	lo = lo&^(uint64(3)<<62) | uint64(2)<<62   // RFC 4122 variant bits
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		uint32(hi>>32), uint16(hi>>16), uint16(hi), uint16(lo>>48), lo&0xffffffffffff)
}

// Share wraps authored/caught recommendations into a kind:share message for
// threadID — the T5-driven peer-share payload (DESIGN §5.1 #5, §6). The recs
// are carried VERBATIM as registry.Recommendation objects (RES-17, P12 — no
// third schema): a single rec rides SealedBody.Rec AND the top-level
// Message.Rec v1 server-visible projection (OQ-4); several recs (whole-config
// share) ride SealedBody.Recs with no top-level projection. Each rec passes
// NormalizeAuthored + Validate (the send cheap-gate, reused verbatim from the
// authoring pipeline — DESIGN §4). The returned message is an outbox record:
// Seq 0 (unsent sentinel), envelope_v "1" (the Sealer seam upgrades share to
// "2" when peer E2E lands — §9), From left for the DI layer (core is
// identity-free), At left zero for Enqueue/server stamping.
func Share(recs []registry.Recommendation, threadID string) (Message, error) {
	if len(recs) == 0 {
		return Message{}, fmt.Errorf("msg: share needs at least one recommendation")
	}
	if err := ValidateThreadID(threadID); err != nil {
		return Message{}, err
	}
	normalized := make([]registry.Recommendation, len(recs))
	for i, r := range recs {
		r.NormalizeAuthored()
		if err := r.Validate(); err != nil {
			return Message{}, fmt.Errorf("msg: share rec %d: %w", i, err)
		}
		normalized[i] = r
	}

	var sb SealedBody
	m := Message{
		SchemaVersion: CurrentSchemaVersion,
		Seq:           0,
		ThreadID:      threadID,
		Kind:          "share",
		EnvelopeV:     "1",
		ClientUUID:    newClientUUID(),
	}
	if len(normalized) == 1 {
		sb.Rec = &normalized[0]
		m.Rec = &normalized[0]
	} else {
		sb.Recs = normalized
	}
	body, err := json.Marshal(sb)
	if err != nil {
		return Message{}, fmt.Errorf("msg: marshal share body: %w", err)
	}
	m.Body = body
	return m, nil
}
