package msg

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"tokenomics/internal/core/registry"
)

func validChat() Message {
	body, _ := json.Marshal(SealedBody{Text: "hello"})
	return Message{
		SchemaVersion: CurrentSchemaVersion,
		Seq:           0,
		ThreadID:      AdminThread("dev1"),
		From:          "dev1",
		Kind:          "chat",
		EnvelopeV:     "1",
		Body:          body,
		ClientUUID:    "uuid-valid-chat",
	}
}

// TestValidate_AcceptsWellFormed covers the pass side of the cheap-gate,
// including forward-compat: an UNKNOWN kind with a valid body passes (P20).
func TestValidate_AcceptsWellFormed(t *testing.T) {
	m := validChat()
	if err := m.Validate(); err != nil {
		t.Fatalf("valid chat rejected: %v", err)
	}
	unknown := validChat()
	unknown.Kind = "future-hologram" // unknown kinds pass the gate (stored opaquely)
	if err := unknown.Validate(); err != nil {
		t.Errorf("unknown kind rejected at the gate (breaks P20): %v", err)
	}
	sealed := validChat()
	sealed.EnvelopeV = "2"
	sealed.Body = []byte(`{"ct":"aGk=","n":"bm9uY2U="}`)
	if err := sealed.Validate(); err != nil {
		t.Errorf("well-formed sealed frame rejected: %v", err)
	}
	serverOnly := validChat()
	serverOnly.ClientUUID = "" // a server seq is an acceptable dedupe identity
	serverOnly.Seq = 42
	if err := serverOnly.Validate(); err != nil {
		t.Errorf("server-seq message without client_uuid rejected: %v", err)
	}
}

// TestValidate_RejectsMalformed is the reject table VAL-MSG contract evidence
// names ("Validate rejects malformed"): each mutation must fail the gate.
func TestValidate_RejectsMalformed(t *testing.T) {
	rating := func(n int) *int { return &n }
	cases := []struct {
		name   string
		mutate func(*Message)
	}{
		{"oversized body", func(m *Message) { m.Body = bytes.Repeat([]byte("x"), MaxBodyBytes+1) }},
		{"future schema_version", func(m *Message) { m.SchemaVersion = "9" }},
		{"empty schema_version", func(m *Message) { m.SchemaVersion = "" }},
		{"empty thread id", func(m *Message) { m.ThreadID = "" }},
		{"no-grammar thread id", func(m *Message) { m.ThreadID = "nocolon" }},
		{"unsorted peer thread", func(m *Message) { m.ThreadID = "peer:bob+alice" }},
		{"empty kind", func(m *Message) { m.Kind = "" }},
		{"no dedupe identity", func(m *Message) { m.ClientUUID = ""; m.Seq = 0 }},
		{"rating 0", func(m *Message) { m.Rating = rating(0) }},
		{"rating 6", func(m *Message) { m.Rating = rating(6) }},
		{"sealed rating 7", func(m *Message) {
			m.Body, _ = json.Marshal(SealedBody{Rating: rating(7)})
		}},
		{"oversized experience", func(m *Message) {
			m.Body, _ = json.Marshal(SealedBody{Experience: strings.Repeat("x", MaxExperienceBytes+1)})
		}},
		{"corrupt body JSON", func(m *Message) { m.Body = []byte(`{"text": unquoted}`) }},
		{"unknown envelope_v", func(m *Message) { m.EnvelopeV = "3" }},
		{"v2 with top-level rec", func(m *Message) {
			m.EnvelopeV = "2"
			m.Body = []byte(`{"ct":"aGk=","n":"bm9uY2U="}`)
			r := shareRec("leaky")
			m.Rec = &r
		}},
		{"v2 with top-level rating", func(m *Message) {
			m.EnvelopeV = "2"
			m.Body = []byte(`{"ct":"aGk=","n":"bm9uY2U="}`)
			m.Rating = rating(3)
		}},
		{"v2 with empty frame", func(m *Message) {
			m.EnvelopeV = "2"
			m.Body = []byte(`{}`)
		}},
		{"v2 with corrupt frame", func(m *Message) {
			m.EnvelopeV = "2"
			m.Body = []byte(`not a frame`)
		}},
		{"feedback with no payload", func(m *Message) {
			m.Kind = "feedback"
			m.Body, _ = json.Marshal(SealedBody{})
		}},
		{"share with no rec", func(m *Message) {
			m.Kind = "share"
			m.Body, _ = json.Marshal(SealedBody{Text: "empty-handed"})
		}},
		{"share with both rec and recs", func(m *Message) {
			m.Kind = "share"
			r := shareRec("both")
			m.Body, _ = json.Marshal(SealedBody{Rec: &r, Recs: []registry.Recommendation{r}})
		}},
		{"suggestion with invalid rec", func(m *Message) {
			m.Kind = "suggestion"
			r := shareRec("invalid")
			r.Description = "" // fails registry.Recommendation.Validate
			m.Body, _ = json.Marshal(SealedBody{Rec: &r})
		}},
	}
	for _, c := range cases {
		m := validChat()
		c.mutate(&m)
		if err := m.Validate(); err == nil {
			t.Errorf("%s: Validate() = nil, want error", c.name)
		}
	}
}

// TestDecodeBody_SealedReturnsErrSealed pins the v2 contract: a well-formed
// sealed frame decodes to ErrSealed (core/msg never decrypts — SEAM-E2E).
func TestDecodeBody_SealedReturnsErrSealed(t *testing.T) {
	_, err := DecodeBody("2", []byte(`{"ct":"aGk=","n":"bm9uY2U="}`))
	if !errors.Is(err, ErrSealed) {
		t.Fatalf("DecodeBody(v2 frame) = %v, want ErrSealed", err)
	}
}
