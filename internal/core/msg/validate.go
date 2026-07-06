package msg

import (
	"encoding/json"
	"errors"
	"fmt"
)

// MaxBodyBytes is the hard message-body cap (DESIGN §12, P8/P16): a body
// larger than this is rejected at BOTH the send (Enqueue) and ingest
// cheap-gates, before any decode is attempted.
const MaxBodyBytes = 256 << 10 // 256 KB

// MaxExperienceBytes caps the feedback NL-experience text (DESIGN §4,
// finding-added), well under the body cap.
const MaxExperienceBytes = 4 << 10 // 4 KB

// ErrSealed is returned by DecodeBody for an envelope_v "2" body: the sealed
// frame is shape-checked but opening it needs the injected Sealer
// (SEAM-E2E), which never lives in core/msg.
var ErrSealed = errors.New("msg: body is sealed (envelope_v 2); opening needs the Sealer seam")

// sealedFrame is the envelope_v "2" wire encoding of Body (DESIGN §3.2): the
// JSON object {"ct":"<base64(ciphertext)>","n":"<base64(nonce)>"}, so Body
// stays syntactically valid JSON at every envelope_v.
type sealedFrame struct {
	Ct string `json:"ct"`
	N  string `json:"n"`
}

// DecodeBody decodes a message body into its canonical inner SealedBody
// (DESIGN §3.2). It is the fuzz-hardened body decoder (P8, FuzzMessageBody):
// the 256 KB cap is enforced FIRST as the cheap-gate, then the body is parsed
// by envelope version — "1" (or "", tolerated as "1") is plaintext
// SealedBody JSON; "2" shape-checks the {ct,n} sealed frame and returns
// ErrSealed (core/msg never decrypts). It never panics on hostile input.
func DecodeBody(envelopeV string, body []byte) (SealedBody, error) {
	if len(body) > MaxBodyBytes {
		return SealedBody{}, fmt.Errorf("msg: body %d bytes exceeds the %d-byte cap", len(body), MaxBodyBytes)
	}
	switch envelopeV {
	case "", "1":
		if len(body) == 0 {
			return SealedBody{}, nil
		}
		var sb SealedBody
		if err := json.Unmarshal(body, &sb); err != nil {
			return SealedBody{}, fmt.Errorf("msg: body is not valid SealedBody JSON: %w", err)
		}
		if sb.Rating != nil && (*sb.Rating < 1 || *sb.Rating > 5) {
			return SealedBody{}, fmt.Errorf("msg: rating %d out of range 1..5", *sb.Rating)
		}
		if len(sb.Experience) > MaxExperienceBytes {
			return SealedBody{}, fmt.Errorf("msg: experience %d bytes exceeds the %d-byte cap", len(sb.Experience), MaxExperienceBytes)
		}
		return sb, nil
	case "2":
		var fr sealedFrame
		if err := json.Unmarshal(body, &fr); err != nil {
			return SealedBody{}, fmt.Errorf("msg: sealed body is not a valid {ct,n} frame: %w", err)
		}
		if fr.Ct == "" || fr.N == "" {
			return SealedBody{}, fmt.Errorf("msg: sealed body frame needs non-empty ct and n")
		}
		return SealedBody{}, ErrSealed
	default:
		return SealedBody{}, fmt.Errorf("msg: unknown envelope_v %q (want \"1\" or \"2\")", envelopeV)
	}
}

// Validate is the send/ingest cheap-gate (P16, defense-in-depth at BOTH
// ends): it rejects a malformed message before it can reach the store or the
// wire. Checks, cheapest first:
//
//   - body within the 256 KB cap (DESIGN §12)
//   - schema_version "1" (writers always emit current; readers up-convert
//     on Load, not here)
//   - thread id well-formed per the §3.3 grammar (unknown kinds pass)
//   - kind non-empty; an UNKNOWN kind passes (stored opaquely — P20; the
//     unknown-kind counter is the ingest path's business, not a rejection)
//   - envelope_v "1": top-level Rating within 1..5; body decodes; a
//     registered kind's Validate hook (suggestion/share/feedback table,
//     DESIGN §4) runs against the decoded body
//   - envelope_v "2": top-level Rec/Rating MUST be nil (OQ-4 — they fold
//     into the sealed body; the server stays blind); body must be a valid
//     sealed frame
//   - a dedupe identity exists: ClientUUID, or a server Seq ≥ 1 (P15 — the
//     idempotency mechanism)
func (m Message) Validate() error {
	if len(m.Body) > MaxBodyBytes {
		return fmt.Errorf("msg: body %d bytes exceeds the %d-byte cap", len(m.Body), MaxBodyBytes)
	}
	if m.SchemaVersion != CurrentSchemaVersion {
		return fmt.Errorf("msg: schema_version %q (writers emit %q)", m.SchemaVersion, CurrentSchemaVersion)
	}
	if err := ValidateThreadID(m.ThreadID); err != nil {
		return err
	}
	if m.Kind == "" {
		return fmt.Errorf("msg: kind is required")
	}
	if m.ClientUUID == "" && m.Seq < 1 {
		return fmt.Errorf("msg: a client_uuid (or server seq) is required for dedupe (P15)")
	}
	switch m.EnvelopeV {
	case "1":
		if m.Rating != nil && (*m.Rating < 1 || *m.Rating > 5) {
			return fmt.Errorf("msg: rating %d out of range 1..5", *m.Rating)
		}
		sb, err := DecodeBody(m.EnvelopeV, m.Body)
		if err != nil {
			return err
		}
		if ks, ok := Resolve(m.Kind); ok && ks.Validate != nil {
			if err := ks.Validate(m, sb); err != nil {
				return fmt.Errorf("msg: kind %q: %w", m.Kind, err)
			}
		}
	case "2":
		if m.Rec != nil || m.Rating != nil {
			return fmt.Errorf("msg: envelope_v 2 requires top-level rec/rating to be nil (OQ-4: they fold into the sealed body)")
		}
		if _, err := DecodeBody(m.EnvelopeV, m.Body); err != nil && !errors.Is(err, ErrSealed) {
			return err
		}
	default:
		return fmt.Errorf("msg: unknown envelope_v %q (want \"1\" or \"2\")", m.EnvelopeV)
	}
	return nil
}
