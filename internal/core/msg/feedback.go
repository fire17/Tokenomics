package msg

import (
	"fmt"
	"strings"
)

// Feedback wraps a dev→admin feedback submission — a rating 1..5 plus the NL
// experience text — into a kind:feedback outbox message (Vision §D L39,
// DESIGN §5.1 #5, CHAT-002). General vs rec-scoped feedback is recScope == ""
// vs a rec id; the thread stays the dev↔admin thread either way (the caller
// passes it — see below).
//
// threadID is EXPLICIT (CHAT-005, INTERFACES §2): core/msg holds no identity
// and never derives self. The DI layer (main.go, which holds the spine
// identity) computes the dev's own admin thread "admin:<dev>" and passes it
// in, symmetric with Suggestion/Share.
//
// Send cheap-gate (CHAT-003, P16): a rating outside 1..5 or an experience
// over the 4 KB cap is rejected HERE, before a record exists; Enqueue and
// Ingest re-run the same checks via Message.Validate (defense-in-depth at
// both ends). Feedback deliberately stays envelope_v "1": its Rating
// projection feeds the admin feedback dashboard (per-kind seal split,
// DESIGN §9, CHAT-009).
func Feedback(rating int, experience, recScope, threadID string) (Message, error) {
	if rating < 1 || rating > 5 {
		return Message{}, fmt.Errorf("msg: rating %d out of range 1..5", rating)
	}
	if len(experience) > MaxExperienceBytes {
		return Message{}, fmt.Errorf("msg: experience %d bytes exceeds the %d-byte cap", len(experience), MaxExperienceBytes)
	}
	sb := SealedBody{
		Rating:     &rating,
		Experience: experience,
		RecScope:   recScope,
	}
	return Compose(DefaultSealer, "feedback", threadID, sb)
}

// Chat wraps free-form text into a kind:chat outbox message for the thread —
// the dev→admin request / dev↔dev chat payload helper (Vision §D L35-37).
// threadID is explicit like every payload helper (CHAT-005). Chat routes
// through the wired Sealer (DefaultSealer = NopSealer → envelope_v "1"; an
// active E2E sealer seals it to "2" with zero migration — CHAT-008/009).
func Chat(text, threadID string) (Message, error) {
	if strings.TrimSpace(text) == "" {
		return Message{}, fmt.Errorf("msg: chat text is required")
	}
	return Compose(DefaultSealer, "chat", threadID, SealedBody{Text: text})
}
