package msg

import "errors"

// ConsentScopeChat is the ONE enumerated messaging consent scope (ADR-M10/M13,
// P18, CHAT-013/014). It gates ALL dev→admin messaging — kind chat, feedback,
// and suggestion — as one trust relationship (this dev ↔ their org admin) with
// one lifecycle (grant → collect → revoke → purge) and one purge domain.
// It is a sibling of the report-consent scopes (internal/consent), not a
// member: report scopes gate which FIELDS cross the wire; this scope gates
// whether the messaging channel exists at all. It DEFAULTS OFF — the first
// compose is the opt-in gesture (a one-time prompt, never a dead settings
// toggle).
const ConsentScopeChat = "chat"

// chatConsentKinds is the kind set the single chat scope gates (ADR-M13):
// the dev→admin trust domain. kind:share (peer sharing) is T5-social's own
// consent surface and is deliberately NOT gated here (the scope stays
// enumerated and minimal — it never silently covers peer messaging).
var chatConsentKinds = map[string]bool{
	"chat":       true,
	"feedback":   true,
	"suggestion": true,
}

// ChatConsentGated reports whether the kind is gated by the chat scope.
func ChatConsentGated(kind string) bool { return chatConsentKinds[kind] }

// ErrConsentRequired is returned by Send when the chat scope has never been
// granted (the default-OFF state): the surface should raise the one-time
// opt-in prompt (CHAT-013) rather than silently sending.
var ErrConsentRequired = errors.New("msg: chat consent not granted — messaging is opt-in (the first send is the opt-in gesture)")

// ErrMessagingDisabled is returned when the chat scope has been REVOKED:
// new-message writes are blocked and the surface shows the honest
// "messaging disabled" empty state (CHAT-019/020, DESIGN §10, P13).
var ErrMessagingDisabled = errors.New("msg: messaging disabled — chat consent was revoked")

// ChatConsent reports the persisted chat-scope state: set is false while the
// scope has never been decided (the default-OFF opt-in state); granted is
// meaningful only when set.
func (s *Store) ChatConsent() (granted, set bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.idx.ChatConsent == nil {
		return false, false
	}
	return *s.idx.ChatConsent, true
}

// SetChatConsent persists a chat-scope grant (true) or revoke (false) in the
// index. It deliberately never touches PurgeIntent: a pending server-purge
// intent SURVIVES both the revoke that created it and any later re-grant
// (CHAT-016) — only the server ack clears it (MarkServerPurged). Revoking
// consent is the state flip only; the caller runs Store.Purge(PurgeChat) for
// the two-phase purge (DESIGN §10 sequence).
func (s *Store) SetChatConsent(granted bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	g := granted
	s.idx.ChatConsent = &g
	return saveIndex(s.indexName, s.idx)
}

// chatConsentBlockedLocked reports the hard revoke-block for a kind: once the
// scope is explicitly revoked, new-message store writes of gated kinds are
// refused at the raw Enqueue layer too (CHAT-020 — blocked at every write
// path, not only the product surface). The never-decided default state does
// NOT block here: opt-in enforcement (default OFF → prompt) is Send's job, so
// the raw primitive stays usable for ingest-side fixtures and tests.
func (s *Store) chatConsentBlockedLocked(kind string) error {
	if ChatConsentGated(kind) && s.idx.ChatConsent != nil && !*s.idx.ChatConsent {
		return ErrMessagingDisabled
	}
	return nil
}

// Send is the consent-gated product send path (DESIGN §10): every surface
// (TUI compose, headless `msg send`, DI closures) sends through here. For a
// gated kind it enforces the full opt-in lifecycle — never-granted ⇒
// ErrConsentRequired (raise the one-time prompt), revoked ⇒
// ErrMessagingDisabled (honest disabled state) — then delegates to Enqueue
// (which validates, refuses at the outbox cap, and appends O(1)).
func (s *Store) Send(m Message) (string, error) {
	if ChatConsentGated(m.Kind) {
		granted, set := s.ChatConsent()
		if !set {
			return "", ErrConsentRequired
		}
		if !granted {
			return "", ErrMessagingDisabled
		}
	}
	return s.Enqueue(m)
}
