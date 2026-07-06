package social

import "tokenomics/internal/core/msg"

// The message kinds the social lane relies on (VAL-SHARE-009).
//
// KindShare is social's SINGLE canonical rec-share kind: it is the kind PackShare
// EMITS and the only one in wire.OutboxKinds (VAL-PROTO-002 accepted set =
// chat|feedback|suggestion|share). The legacy "rec-share" alias still exists as a
// forward-compat KNOWN wire kind (wire.KindRecShare, msg built-in) that RIDES the
// outbox but is NOT in the accepted set — so social never emits it (emitting it
// would be rejected by wire.OutboxKind). Inbound classification stays tolerant of
// the alias (see summary.isShareKind); the EMIT path is "share" only.
const (
	KindFriendMsg = "friend-msg"
	KindShare     = "share"
)

// RegisterKinds is social's single WIRING-TIME entrypoint that ensures its kinds
// resolve via msg.Register (VAL-SHARE-009), making ZERO edit to internal/core/msg
// (P12). It is IDEMPOTENT: in this tree msg pre-registers friend-msg + share
// as built-ins (msg/kind.go init), and msg.Register PANICS on a duplicate — so
// RegisterKinds registers a kind ONLY if msg.Resolve reports it absent. This
// keeps a single social-owned registration path while remaining safe against the
// pre-registered built-ins. (INTEGRATION NOTE for the orchestrator: if the
// built-in pre-registration is later removed from core, this call becomes the
// sole registrar with no code change here.)
func RegisterKinds() {
	if _, ok := msg.Resolve(KindFriendMsg); !ok {
		msg.Register(KindFriendMsg, msg.KindSpec{
			Name:      KindFriendMsg,
			Doc:       "Social friend-control frame carrying opaque FriendControl (spine is the authoritative applier).",
			Persisted: true,
		})
	}
	if _, ok := msg.Resolve(KindShare); !ok {
		msg.Register(KindShare, msg.KindSpec{
			Name:        KindShare,
			Doc:         "Recommendation share carrying SealedBody.Rec/Recs verbatim (no new payload type, RES-17).",
			Persisted:   true,
			NotifyBadge: true,
		})
	}
}
