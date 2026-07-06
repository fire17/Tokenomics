package msg

import (
	"encoding/json"
	"fmt"
)

// Sealer is the ONLY crypto touchpoint in core messaging (SEAM-E2E, RES-10,
// ADR-M3): core/msg marshals/stores/unmarshals JSON and hands the bytes across
// this boundary; the injected impl owns keys, base64, and AEAD. At v "2" the
// env returned by Seal MUST be the valid-JSON frame {"ct":"<b64>","n":"<b64>"}
// (never bare ciphertext), so Body stays json.RawMessage-legal at every
// envelope_v (DESIGN §3.2, INTERFACES §6).
//
// The real HPKESealer is spine-provided and activates when key custody lands
// (peer chat/share → device-keychain enrollment; dev↔admin chat → admin
// WebCrypto custody, OQ-2). Flipping NopSealer→HPKESealer is a DI-only change:
// no schema or wire migration (CHAT-011, P20/P26).
type Sealer interface {
	// Seal wraps the marshalled SealedBody for the peer, returning the body to
	// store and the envelope_v it produced ("1" plaintext, "2" sealed frame).
	// peer is the recipient hint (the thread id; the impl resolves the key —
	// core stays identity-free).
	Seal(peer string, plain []byte) (env []byte, v string, err error)
	// Open reverses Seal for the given envelope_v, returning the marshalled
	// SealedBody bytes.
	Open(env []byte, v string) ([]byte, error)
}

// NopSealer is the honest no-op default (ADR-M3, CHAT-008): envelope_v "1",
// Body == json.Marshal(SealedBody) verbatim — plaintext-in-TLS. The binary is
// fully functional offline with no crypto dependency; the seam ships as this
// no-op until keychain/custody lands (SEAM-E2E activation, RES-10).
type NopSealer struct{}

// Seal returns the plain bytes unchanged at envelope_v "1".
func (NopSealer) Seal(_ string, plain []byte) ([]byte, string, error) { return plain, "1", nil }

// Open returns the env unchanged for "1" (or ""), and refuses a sealed "2"
// body it has no key for (fail-closed, never garbage).
func (NopSealer) Open(env []byte, v string) ([]byte, error) {
	if v == "2" {
		return nil, ErrSealed
	}
	return env, nil
}

// DefaultSealer is the wired default Sealer (CHAT-008): NopSealer until the
// DI layer (main.go) flips it to the spine HPKESealer when custody exists.
// Zero schema/wire migration on the flip (CHAT-011).
var DefaultSealer Sealer = NopSealer{}

// e2eKinds is the per-kind seal policy (ADR-M3 per-kind split, DESIGN §9,
// CHAT-009): ONLY kind:chat bodies route through the Sealer. kind:suggestion
// and kind:feedback deliberately stay envelope_v "1" — their Rec/Rating
// projection is what the admin review/feedback dashboards index (server-
// visible by design, OQ-2). kind:share joins when peer keychain E2E lands
// (data change here, no code shape change).
var e2eKinds = map[string]bool{"chat": true}

// KindSealsE2E reports whether the kind routes through the Sealer seam.
func KindSealsE2E(kind string) bool { return e2eKinds[kind] }

// Compose builds an outbox Message for the kind/thread from the canonical
// inner SealedBody, applying the per-kind seal policy through s (nil ⇒
// DefaultSealer). It is the ONE send-side encoder every surface (TUI compose,
// headless verbs, payload helpers) uses:
//
//   - a sealing kind (chat) crosses the Sealer: NopSealer yields envelope_v
//     "1" with the plain marshalled body; an active E2E sealer yields "2"
//     with the {ct,n} frame and the top-level Rec/Rating projection FOLDED
//     into the sealed body — top-level stays nil, schema_version stays "1"
//     (OQ-4, CHAT-009/010);
//   - a non-sealing kind (feedback/suggestion/share) is always envelope_v "1"
//     with the v1 server-visible Rec/Rating projection.
//
// Compose never sets From (the DI layer stamps the dev's own dev_id — core is
// identity-free, CHAT-005/006) and never sets At (Enqueue stamps a provisional
// local time; the server At is authoritative).
func Compose(s Sealer, kind, threadID string, sb SealedBody) (Message, error) {
	if kind == "" {
		return Message{}, fmt.Errorf("msg: compose: kind is required")
	}
	if err := ValidateThreadID(threadID); err != nil {
		return Message{}, err
	}
	plain, err := json.Marshal(sb)
	if err != nil {
		return Message{}, fmt.Errorf("msg: marshal body: %w", err)
	}
	if s == nil {
		s = DefaultSealer
	}
	m := Message{
		SchemaVersion: CurrentSchemaVersion,
		Seq:           0, // unsent-local sentinel; the server assigns ≥1
		ThreadID:      threadID,
		Kind:          kind,
		ClientUUID:    newClientUUID(),
	}
	if KindSealsE2E(kind) {
		env, v, err := s.Seal(threadID, plain)
		if err != nil {
			return Message{}, fmt.Errorf("msg: seal %s body: %w", kind, err)
		}
		switch v {
		case "1":
			m.EnvelopeV, m.Body = "1", env
			projectV1(&m, sb)
		case "2":
			// Folded: Rec/Rating live inside the sealed body only; the
			// top-level projection stays nil so the server is blind (OQ-4).
			m.EnvelopeV, m.Body = "2", env
		default:
			return Message{}, fmt.Errorf("msg: sealer produced unknown envelope_v %q (want \"1\" or \"2\")", v)
		}
		return m, nil
	}
	m.EnvelopeV, m.Body = "1", plain
	projectV1(&m, sb)
	return m, nil
}

// projectV1 copies the v1 server-visible top-level projection out of the body
// (single rec + rating, INTERFACES §1). Whole-config shares (Recs) carry no
// top-level projection.
func projectV1(m *Message, sb SealedBody) {
	if sb.Rec != nil && len(sb.Recs) == 0 {
		m.Rec = sb.Rec
	}
	if sb.Rating != nil {
		m.Rating = sb.Rating
	}
}

// OpenBody is the single body decoder for BOTH envelope versions (CHAT-011):
// envelope_v "1" (or "") decodes the plaintext SealedBody via DecodeBody;
// envelope_v "2" opens the sealed frame through s (nil ⇒ DefaultSealer, which
// fails closed with ErrSealed) and decodes the recovered plaintext. One
// decoder, so flipping the wired Sealer is a DI change with no wire migration.
func OpenBody(s Sealer, m Message) (SealedBody, error) {
	if m.EnvelopeV != "2" {
		return DecodeBody(m.EnvelopeV, m.Body)
	}
	if len(m.Body) > MaxBodyBytes {
		return SealedBody{}, fmt.Errorf("msg: body %d bytes exceeds the %d-byte cap", len(m.Body), MaxBodyBytes)
	}
	if s == nil {
		s = DefaultSealer
	}
	plain, err := s.Open(m.Body, "2")
	if err != nil {
		return SealedBody{}, err
	}
	var sb SealedBody
	if err := json.Unmarshal(plain, &sb); err != nil {
		return SealedBody{}, fmt.Errorf("msg: opened body is not valid SealedBody JSON: %w", err)
	}
	if sb.Rating != nil && (*sb.Rating < 1 || *sb.Rating > 5) {
		return SealedBody{}, fmt.Errorf("msg: rating %d out of range 1..5", *sb.Rating)
	}
	if len(sb.Experience) > MaxExperienceBytes {
		return SealedBody{}, fmt.Errorf("msg: experience %d bytes exceeds the %d-byte cap", len(sb.Experience), MaxExperienceBytes)
	}
	return sb, nil
}
