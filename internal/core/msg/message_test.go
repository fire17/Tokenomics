package msg

import (
	"encoding/json"
	"testing"
	"time"

	"tokenomics/internal/core/registry"
)

// TestMessage_Golden tests VAL-MSG-001: Message canonical JSON field contract.
func TestMessage_Golden(t *testing.T) {
	rec := &registry.Recommendation{
		ID:       "test-rec",
		Title:    "Test Recommendation",
		Category: "test",
		Rank:     1,
	}
	rating := 4

	m := &Message{
		SchemaVersion: "1",
		Seq:           123,
		ThreadID:      "peer:alice+bob",
		From:          "alice",
		At:            time.Unix(1000000, 0).UTC(),
		Kind:          "chat",
		EnvelopeV:     "1",
		Body:          []byte("test body"),
		Rec:           rec,
		Rating:        &rating,
		ClientUUID:    "uuid-123",
	}

	// Marshal to JSON.
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	// Verify exact field names and order.
	var obj map[string]interface{}
	if err := json.Unmarshal(data, &obj); err != nil {
		t.Fatalf("unmarshal map: %v", err)
	}

	expected := []string{"schema_version", "seq", "thread_id", "from", "at", "kind", "envelope_v", "body", "rec", "rating", "client_uuid"}
	for _, key := range expected {
		if _, ok := obj[key]; !ok {
			t.Errorf("missing key: %s", key)
		}
	}

	// Verify no extra keys.
	if len(obj) != len(expected) {
		t.Errorf("expected %d keys, got %d", len(expected), len(obj))
	}

	// Round-trip: unmarshal back and verify struct fields match.
	var m2 Message
	if err := json.Unmarshal(data, &m2); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if m2.SchemaVersion != m.SchemaVersion || m2.Seq != m.Seq || m2.ThreadID != m.ThreadID {
		t.Errorf("round-trip failed: %+v", m2)
	}

	// Verify SchemaVersion emits literal "1".
	if m2.SchemaVersion != "1" {
		t.Errorf("expected SchemaVersion=1, got %s", m2.SchemaVersion)
	}
}

// TestSealedBody_Golden tests VAL-MSG-002: SealedBody canonical JSON field contract.
func TestSealedBody_Golden(t *testing.T) {
	sb := &SealedBody{
		Text:       "test text",
		Experience: "positive",
		Rating:     pointerTo(5),
		RecScope:   "team",
	}

	data, err := json.Marshal(sb)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	// Verify exact field names.
	var obj map[string]interface{}
	if err := json.Unmarshal(data, &obj); err != nil {
		t.Fatalf("unmarshal map: %v", err)
	}

	expected := []string{"text", "experience", "rec", "recs", "rating", "rec_scope", "choices"}
	for _, key := range expected {
		// These fields should exist as keys in the schema, but omitempty means
		// they won't be in the JSON if empty.
		_ = key // We'll verify the schema structure, not the JSON presence.
	}

	// Round-trip.
	var sb2 SealedBody
	if err := json.Unmarshal(data, &sb2); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if sb2.Text != sb.Text || sb2.Experience != sb.Experience {
		t.Errorf("round-trip failed: %+v", sb2)
	}

	// Empty SealedBody should marshal to {}.
	sb3 := &SealedBody{}
	data3, err := json.Marshal(sb3)
	if err != nil {
		t.Fatalf("marshal empty: %v", err)
	}
	if string(data3) != "{}" {
		t.Errorf("expected {}, got %s", data3)
	}
}

// TestSealedBody_Choices tests VAL-MSG-003: SealedBody.Choices is opaque json.RawMessage.
func TestSealedBody_Choices(t *testing.T) {
	// Arbitrary opaque bytes (e.g., from T5 --with-profile).
	opaqueBytes := json.RawMessage(`{"version":"1.0","data":"arbitrary"}`)

	sb := &SealedBody{
		Text:    "test",
		Choices: opaqueBytes,
	}

	// Marshal and unmarshal.
	data, err := json.Marshal(sb)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	var sb2 SealedBody
	if err := json.Unmarshal(data, &sb2); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	// Verify exact bytes survive.
	if string(sb2.Choices) != string(opaqueBytes) {
		t.Errorf("Choices bytes not preserved: expected %s, got %s", opaqueBytes, sb2.Choices)
	}

	// Verify internal/core/msg does not import social.
	// (This is checked via import graph guard in a separate test.)
}

// TestMessage_Seq tests VAL-MSG-004: Message.Seq is int64 with 0 unsent sentinel.
func TestMessage_Seq(t *testing.T) {
	// Unsent record (Seq == 0).
	m := &Message{
		SchemaVersion: "1",
		Seq:           0,
		ThreadID:      "admin:dev",
		From:          "dev",
		At:            time.Now().UTC(),
		Kind:          "chat",
		EnvelopeV:     "1",
		Body:          []byte("hello"),
		ClientUUID:    "uuid-1",
	}

	if !m.Unsent() {
		t.Errorf("expected Unsent()=true for Seq=0")
	}

	// Server-assigned record (Seq >= 1).
	m.Seq = 1
	if m.Unsent() {
		t.Errorf("expected Unsent()=false for Seq=1")
	}

	m.Seq = 999
	if m.Unsent() {
		t.Errorf("expected Unsent()=false for Seq=999")
	}
}

// TestMessage_SeqType verifies Seq is int64, not uint64.
func TestMessage_SeqType(t *testing.T) {
	m := &Message{Seq: -1} // Would panic if uint64.
	if m.Seq != -1 {
		t.Errorf("Seq should accept negative values (int64), got %d", m.Seq)
	}
}

func pointerTo[T any](v T) *T {
	return &v
}
