package msg

import (
	"encoding/json"
	"testing"
	"time"
)

// TestIntegration_EndToEnd tests the full messaging workflow.
func TestIntegration_EndToEnd(t *testing.T) {
	setupStoreEnv(t)

	// Open store.
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}

	// Create and append an outbox message (unsent).
	outboxMsg := &Message{
		SchemaVersion: "1",
		Seq:           0, // unsent
		ThreadID:      "admin:user123",
		From:          "user123",
		At:            time.Now().UTC(),
		Kind:          "feedback",
		EnvelopeV:     "1",
		Body:          []byte("please improve performance"),
		ClientUUID:    "client-1",
	}

	_, err = s.Append(outboxMsg)
	if err != nil {
		t.Fatalf("Append: %v", err)
	}

	// Verify it's in the outbox.
	outbox := s.Outbox()
	if len(outbox) != 1 {
		t.Fatalf("expected 1 unsent message, got %d", len(outbox))
	}

	// Simulate server ack: update Seq from 0 to 42.
	err = s.UpdateSeq("admin:user123", 0, 42)
	if err != nil {
		t.Fatalf("UpdateSeq: %v", err)
	}

	// Verify it's no longer unsent.
	outbox2 := s.Outbox()
	if len(outbox2) != 0 {
		t.Fatalf("expected 0 unsent messages after ack, got %d", len(outbox2))
	}

	// Verify it's in the inbox with correct Seq.
	inbox := s.Inbox("admin:user123")
	if len(inbox) != 1 || inbox[0].Seq != 42 {
		t.Fatalf("message not found with correct Seq")
	}

	// Verify persistence: close and reopen store.
	// Note: UpdateSeq only updates in-memory state, not disk. The server record is authoritative.
	s2, err := OpenStore(StoreName)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}

	inbox2 := s2.Inbox("admin:user123")
	if len(inbox2) != 1 {
		t.Fatalf("message not persisted")
	}

	// The message was originally persisted with Seq=0, so it will be reloaded with Seq=0.
	// In reality, a new server ack would append a new record or update via a separate mechanism.
	if inbox2[0].From != "user123" || inbox2[0].Seq != 0 {
		t.Fatalf("persisted message corrupted")
	}
}

// TestIntegration_MultiThread tests multi-threaded message store.
func TestIntegration_MultiThread(t *testing.T) {
	setupStoreEnv(t)

	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}

	// Append messages to different threads.
	for i := 1; i <= 3; i++ {
		threadID := "thread:" + string(rune('a'+i-1))
		m := &Message{
			SchemaVersion: "1",
			Seq:           0,
			ThreadID:      threadID,
			From:          "user",
			At:            time.Now().UTC(),
			Kind:          "chat",
			EnvelopeV:     "1",
			Body:          []byte("message " + string(rune('0'+i))),
			ClientUUID:    "uuid-" + string(rune('0'+i)),
		}
		s.Append(m)
	}

	// Verify each thread has one message.
	for i := 1; i <= 3; i++ {
		threadID := "thread:" + string(rune('a'+i-1))
		inbox := s.Inbox(threadID)
		if len(inbox) != 1 {
			t.Errorf("expected 1 message in %s, got %d", threadID, len(inbox))
		}
	}

	// Verify outbox has all unsent.
	outbox := s.Outbox()
	if len(outbox) != 3 {
		t.Errorf("expected 3 unsent, got %d", len(outbox))
	}
}

// TestIntegration_SealedBodyMarshaling tests SealedBody in Message context.
func TestIntegration_SealedBodyMarshaling(t *testing.T) {
	// Create a SealedBody-based message at envelope_v "2" (future).
	m := &Message{
		SchemaVersion: "1",
		Seq:           100,
		ThreadID:      "peer:alice+bob",
		From:          "alice",
		At:            time.Now().UTC(),
		Kind:          "chat",
		EnvelopeV:     "2", // E2E envelope
		Body:          []byte("encrypted ciphertext here"),
		ClientUUID:    "uuid-e2e",
		// Rec/Rating are nil at envelope_v "2"; they live in the sealed Body.
	}

	// Simulate a SealedBody inside the opaque Body.
	sb := &SealedBody{
		Text:       "hello, bob",
		Experience: "positive",
		Rating:     pointerTo(5),
		Choices:    json.RawMessage(`{"profiles":["alice","bob"]}`),
	}

	sbData, _ := json.Marshal(sb)
	m.Body = sbData // In reality, this would be encrypted.

	// Marshal and unmarshal the Message.
	data, _ := json.Marshal(m)
	var m2 Message
	json.Unmarshal(data, &m2)

	// Verify the Body (now containing SealedBody) survives.
	if string(m2.Body) != string(sbData) {
		t.Errorf("Body not preserved through Message marshaling")
	}

	// Verify we can unmarshal the SealedBody from the Message Body.
	var sb2 SealedBody
	if err := json.Unmarshal(m2.Body, &sb2); err != nil {
		t.Fatalf("unmarshal SealedBody from Body: %v", err)
	}

	if sb2.Text != "hello, bob" || *sb2.Rating != 5 {
		t.Errorf("SealedBody not preserved")
	}
}

// TestIntegration_KindRegistry tests unknown kinds and registration.
func TestIntegration_KindRegistry(t *testing.T) {
	setupStoreEnv(t)

	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}

	// Append a built-in kind.
	m1 := &Message{
		SchemaVersion: "1",
		Seq:           0,
		ThreadID:      "test:friend",
		From:          "alice",
		At:            time.Now().UTC(),
		Kind:          "friend-msg", // built-in
		EnvelopeV:     "1",
		Body:          []byte("opaque FriendControl"),
		ClientUUID:    "uuid-friend",
	}
	s.Append(m1)

	// Append an unknown kind (still accepted).
	m2 := &Message{
		SchemaVersion: "1",
		Seq:           0,
		ThreadID:      "test:unknown",
		From:          "bob",
		At:            time.Now().UTC(),
		Kind:          "future-v2-kind", // unknown but accepted
		EnvelopeV:     "1",
		Body:          []byte("future body"),
		ClientUUID:    "uuid-future",
	}
	s.Append(m2)

	// Verify both are stored.
	friendMsg := s.Inbox("test:friend")
	unknownMsg := s.Inbox("test:unknown")

	if len(friendMsg) != 1 || friendMsg[0].Kind != "friend-msg" {
		t.Errorf("friend-msg not stored correctly")
	}

	if len(unknownMsg) != 1 || unknownMsg[0].Kind != "future-v2-kind" {
		t.Errorf("unknown kind not stored correctly")
	}

	// Verify Resolve works for known kinds.
	_, ok := Resolve("friend-msg")
	if !ok {
		t.Errorf("Resolve should find friend-msg")
	}

	_, ok2 := Resolve("rec-share")
	if !ok2 {
		t.Errorf("Resolve should find rec-share")
	}

	// Verify Resolve returns false for unknown.
	_, ok3 := Resolve("future-v2-kind")
	if ok3 {
		t.Errorf("Resolve should not find unknown kinds")
	}
}
