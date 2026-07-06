package msg

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"tokenomics/internal/core/registry"
)

// TestGolden_Message tests VAL-MSG-001: Message JSON golden.
func TestGolden_Message(t *testing.T) {
	rec := &registry.Recommendation{
		ID:       "test-rec-1",
		Title:    "Test Recommendation",
		Category: "efficiency",
		Rank:     1,
	}
	rating := 5

	m := &Message{
		SchemaVersion: "1",
		Seq:           123,
		ThreadID:      "peer:alice+bob",
		From:          "alice",
		At:            time.Unix(1609459200, 0).UTC(), // 2021-01-01T00:00:00Z
		Kind:          "chat",
		EnvelopeV:     "1",
		Body:          []byte("test message"),
		Rec:           rec,
		Rating:        &rating,
		ClientUUID:    "uuid-abc123",
	}

	data, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	// Verify the JSON contains all required fields.
	var obj map[string]interface{}
	if err := json.Unmarshal(data, &obj); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	// Check required fields are present.
	requiredFields := []string{"schema_version", "seq", "thread_id", "from", "at", "kind", "envelope_v", "body", "client_uuid"}
	for _, field := range requiredFields {
		if _, ok := obj[field]; !ok {
			t.Errorf("missing required field: %s", field)
		}
	}

	// Check omitempty fields are present when non-nil.
	if _, ok := obj["rec"]; !ok {
		t.Errorf("missing rec field")
	}
	if _, ok := obj["rating"]; !ok {
		t.Errorf("missing rating field")
	}

	// Verify SchemaVersion is the literal "1".
	if schemaVersion, ok := obj["schema_version"]; !ok || schemaVersion != "1" {
		t.Errorf("schema_version should be '1', got %v", schemaVersion)
	}

	// Verify Seq is a number.
	if seq, ok := obj["seq"]; !ok || seq != float64(123) {
		t.Errorf("seq mismatch: %v", seq)
	}

	// Round-trip test.
	var m2 Message
	if err := json.Unmarshal(data, &m2); err != nil {
		t.Fatalf("round-trip unmarshal: %v", err)
	}

	if m2.SchemaVersion != "1" || m2.Seq != 123 || m2.ThreadID != "peer:alice+bob" {
		t.Errorf("round-trip failed: %+v", m2)
	}
}

// TestGolden_SealedBody tests VAL-MSG-002: SealedBody JSON golden.
func TestGolden_SealedBody(t *testing.T) {
	rec := &registry.Recommendation{
		ID:    "rec-1",
		Title: "Recommendation 1",
	}
	recs := []registry.Recommendation{
		{ID: "rec-2", Title: "Recommendation 2"},
		{ID: "rec-3", Title: "Recommendation 3"},
	}
	rating := 4

	sb := &SealedBody{
		Text:       "This is the message text",
		Experience: "positive",
		Rec:        rec,
		Recs:       recs,
		Rating:     &rating,
		RecScope:   "team",
		Choices:    json.RawMessage(`{"version":"1"}`),
	}

	data, err := json.Marshal(sb)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	// Verify all fields are present with exact json tags.
	var obj map[string]interface{}
	if err := json.Unmarshal(data, &obj); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	expectedFields := []string{"text", "experience", "rec", "recs", "rating", "rec_scope", "choices"}
	for _, field := range expectedFields {
		if _, ok := obj[field]; !ok {
			t.Errorf("missing field: %s", field)
		}
	}

	// Round-trip test.
	var sb2 SealedBody
	if err := json.Unmarshal(data, &sb2); err != nil {
		t.Fatalf("round-trip unmarshal: %v", err)
	}

	if sb2.Text != sb.Text || sb2.Experience != sb.Experience {
		t.Errorf("round-trip failed: %+v", sb2)
	}
}

// TestGolden_SealedBodyEmpty tests VAL-MSG-002: empty SealedBody marshals to {}.
func TestGolden_SealedBodyEmpty(t *testing.T) {
	sb := &SealedBody{}

	data, err := json.Marshal(sb)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	// Empty SealedBody should be {}.
	expected := []byte("{}")
	if !bytes.Equal(data, expected) {
		t.Errorf("expected %s, got %s", expected, data)
	}
}

// TestGolden_SealedBodyPartial tests VAL-MSG-002: partial SealedBody with omitempty.
func TestGolden_SealedBodyPartial(t *testing.T) {
	sb := &SealedBody{
		Text: "just text",
		// All other fields omitted.
	}

	data, err := json.Marshal(sb)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	var obj map[string]interface{}
	if err := json.Unmarshal(data, &obj); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	// Only text should be present.
	if len(obj) != 1 {
		t.Errorf("expected 1 field, got %d: %v", len(obj), obj)
	}
	if text, ok := obj["text"]; !ok || text != "just text" {
		t.Errorf("text field mismatch")
	}
}

// TestGolden_MessageUnsentSeq tests VAL-MSG-004: unsent message (Seq==0).
func TestGolden_MessageUnsentSeq(t *testing.T) {
	m := &Message{
		SchemaVersion: "1",
		Seq:           0, // unsent
		ThreadID:      "admin:dev",
		From:          "dev",
		At:            time.Now().UTC(),
		Kind:          "feedback",
		EnvelopeV:     "1",
		Body:          []byte("unsent message"),
		ClientUUID:    "uuid-unsent",
	}

	data, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	var obj map[string]interface{}
	if err := json.Unmarshal(data, &obj); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	// Seq should be 0.
	if seq, ok := obj["seq"]; !ok || seq != float64(0) {
		t.Errorf("expected seq=0 (unsent), got %v", seq)
	}

	// Unsent() helper should return true.
	var m2 Message
	if err := json.Unmarshal(data, &m2); err != nil {
		t.Fatalf("round-trip unmarshal: %v", err)
	}
	if !m2.Unsent() {
		t.Errorf("Unsent() should be true for Seq=0")
	}
}

// TestGolden_MessageServerSeq tests VAL-MSG-004: server-acked message (Seq>=1).
func TestGolden_MessageServerSeq(t *testing.T) {
	m := &Message{
		SchemaVersion: "1",
		Seq:           42, // server-assigned
		ThreadID:      "admin:dev",
		From:          "admin",
		At:            time.Unix(1609459200, 0).UTC(),
		Kind:          "feedback",
		EnvelopeV:     "1",
		Body:          []byte("server message"),
		ClientUUID:    "uuid-server",
	}

	data, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	var m2 Message
	if err := json.Unmarshal(data, &m2); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if m2.Seq != 42 {
		t.Errorf("expected seq=42, got %d", m2.Seq)
	}
	if m2.Unsent() {
		t.Errorf("Unsent() should be false for Seq>=1")
	}
}

// TestGolden_SealedBodyChoices tests VAL-MSG-003: Choices survives round-trip.
func TestGolden_SealedBodyChoices(t *testing.T) {
	// Opaque JSON bytes from T5 --with-profile.
	opaqueChoices := json.RawMessage(`{"profiles":["alice","bob"],"context":"shared"}`)

	sb := &SealedBody{
		Text:    "sharing recommendations",
		Choices: opaqueChoices,
	}

	data, err := json.Marshal(sb)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	var sb2 SealedBody
	if err := json.Unmarshal(data, &sb2); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	// Choices bytes must survive exactly.
	if !bytes.Equal(sb2.Choices, opaqueChoices) {
		t.Errorf("Choices not preserved: expected %s, got %s", opaqueChoices, sb2.Choices)
	}
}
