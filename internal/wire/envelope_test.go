package wire

import (
	"bytes"
	"encoding/json"
	"testing"
)

// TestUnknownKindLogAck (VAL-WIRE-005): an envelope with a kind from the future
// decodes with NO error, the unknown Kind preserved and Body intact — so the
// caller can log-and-ack, never reject (ADR-18).
func TestUnknownKindLogAck(t *testing.T) {
	body := `{"anything":"at all","nested":{"x":1}}`
	raw := `{"schema_version":"1","kind":"kind-from-the-future","id":"01JXYZ","dev_id":"dev_1","sent_at":"2026-01-02T03:04:05Z","body":` + body + `}`

	e, err := DecodeEnvelope([]byte(raw))
	if err != nil {
		t.Fatalf("DecodeEnvelope returned error for unknown kind: %v", err)
	}
	if e.Kind != "kind-from-the-future" {
		t.Errorf("Kind: got %q, want preserved unknown value", e.Kind)
	}
	if KnownKind(e.Kind) {
		t.Errorf("KnownKind(%q) = true, want false", e.Kind)
	}
	// Body preserved intact (byte-equal JSON).
	if !bytes.Equal(bytes.TrimSpace(e.Body), []byte(body)) {
		t.Errorf("Body: got %s, want %s", e.Body, body)
	}
	// And it still decodes to a usable inner payload.
	var got map[string]any
	if err := json.Unmarshal(e.Body, &got); err != nil {
		t.Fatalf("Body is not valid JSON: %v", err)
	}
}

// TestKnownKinds pins the known-kind classifier and the /v1/outbox accepted set.
func TestKnownKinds(t *testing.T) {
	for _, k := range []string{KindChat, KindFeedback, KindSuggestion, KindShare, KindFriendMsg, KindRecShare} {
		if !KnownKind(k) {
			t.Errorf("KnownKind(%q) = false, want true", k)
		}
	}
	if KnownKind("nope") {
		t.Error("KnownKind(nope) = true")
	}

	// VAL-PROTO-002 accepted set on /v1/outbox: chat|feedback|suggestion|share.
	wantOutbox := map[string]bool{KindChat: true, KindFeedback: true, KindSuggestion: true, KindShare: true}
	for _, k := range OutboxKinds {
		if !wantOutbox[k] {
			t.Errorf("OutboxKinds has unexpected %q", k)
		}
		if !OutboxKind(k) {
			t.Errorf("OutboxKind(%q) = false", k)
		}
	}
	if len(OutboxKinds) != len(wantOutbox) {
		t.Errorf("OutboxKinds len = %d, want %d", len(OutboxKinds), len(wantOutbox))
	}
	// friend-msg rides the outbox but is not in the PROTO-002 named set.
	if OutboxKind(KindFriendMsg) {
		t.Error("OutboxKind(friend-msg) = true, want false (not in VAL-PROTO-002 set)")
	}
}

// TestDecodeEnvelopeMalformed: only malformed JSON errors.
func TestDecodeEnvelopeMalformed(t *testing.T) {
	if _, err := DecodeEnvelope([]byte(`{not json`)); err == nil {
		t.Error("expected error for malformed JSON")
	}
}
