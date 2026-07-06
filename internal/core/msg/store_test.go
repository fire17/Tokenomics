package msg

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

// TestStore_LoadSchemaVersionUp tests VAL-MSG-005: Store reader tolerates old schema_version.
func TestStore_LoadSchemaVersionUp(t *testing.T) {
	storePath := setupStoreEnv(t)

	// Write a record with an old schema_version (empty or "0").
	oldRecord := map[string]interface{}{
		"schema_version": "0",
		"seq":            0,
		"thread_id":      "test:thread",
		"from":           "alice",
		"at":             time.Now().UTC().Format(time.RFC3339Nano),
		"kind":           "chat",
		"envelope_v":     "1",
		"body":           "dGVzdA==", // base64 encoded "test"
		"client_uuid":    "uuid-1",
	}
	data, _ := json.Marshal(oldRecord)
	os.WriteFile(storePath, append(data, '\n'), 0o644)

	// Load the store.
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}

	// The old record should be loaded with up-converted schema_version.
	inbox := s.Inbox("test:thread")
	if len(inbox) != 1 {
		t.Fatalf("expected 1 message, got %d", len(inbox))
	}

	// After loading, schema_version should be up-converted to "1" in memory.
	if inbox[0].SchemaVersion != "1" {
		t.Errorf("expected schema_version=1 after up-convert, got %s", inbox[0].SchemaVersion)
	}

	// Verify the record is still accessible.
	if inbox[0].ThreadID != "test:thread" {
		t.Errorf("thread_id mismatch")
	}
}

// TestStore_SkipFutureSchemaVersion tests VAL-MSG-006: Store skips future schema_version.
func TestStore_SkipFutureSchemaVersion(t *testing.T) {
	storePath := setupStoreEnv(t)

	// Write records: old, future, valid.
	records := []map[string]interface{}{
		{
			"schema_version": "1",
			"seq":            0,
			"thread_id":      "test:1",
			"from":           "alice",
			"at":             time.Now().UTC().Format(time.RFC3339Nano),
			"kind":           "chat",
			"envelope_v":     "1",
			"body":           "dGVzdA==",
			"client_uuid":    "uuid-1",
		},
		{
			"schema_version": "9999",
			"seq":            0,
			"thread_id":      "test:2",
			"from":           "bob",
			"at":             time.Now().UTC().Format(time.RFC3339Nano),
			"kind":           "chat",
			"envelope_v":     "1",
			"body":           "dGVzdA==",
			"client_uuid":    "uuid-2",
		},
		{
			"schema_version": "1",
			"seq":            0,
			"thread_id":      "test:3",
			"from":           "charlie",
			"at":             time.Now().UTC().Format(time.RFC3339Nano),
			"kind":           "chat",
			"envelope_v":     "1",
			"body":           "dGVzdA==",
			"client_uuid":    "uuid-3",
		},
	}

	var file *os.File
	var err error
	file, err = os.Create(storePath)
	if err != nil {
		t.Fatalf("create file: %v", err)
	}
	defer file.Close()

	for _, rec := range records {
		data, _ := json.Marshal(rec)
		file.Write(append(data, '\n'))
	}
	file.Close()

	// Load the store.
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}

	// Verify: valid record 1 and 3 loaded, future record 2 skipped.
	inbox1 := s.Inbox("test:1")
	inbox2 := s.Inbox("test:2")
	inbox3 := s.Inbox("test:3")

	if len(inbox1) != 1 {
		t.Errorf("expected 1 in thread 1, got %d", len(inbox1))
	}
	if len(inbox2) != 0 {
		t.Errorf("expected 0 in thread 2 (future schema skipped), got %d", len(inbox2))
	}
	if len(inbox3) != 1 {
		t.Errorf("expected 1 in thread 3, got %d", len(inbox3))
	}
}

// TestStore_SkipCorruptLine tests VAL-MSG-007: Corrupt NDJSON line is skipped and logged.
func TestStore_SkipCorruptLine(t *testing.T) {
	storePath := setupStoreEnv(t)

	// Write records: valid, corrupt, valid.
	file, _ := os.Create(storePath)
	defer file.Close()

	// Valid record 1.
	rec1 := map[string]interface{}{
		"schema_version": "1",
		"seq":            0,
		"thread_id":      "test:1",
		"from":           "alice",
		"at":             time.Now().UTC().Format(time.RFC3339Nano),
		"kind":           "chat",
		"envelope_v":     "1",
		"body":           "dGVzdA==",
		"client_uuid":    "uuid-1",
	}
	data1, _ := json.Marshal(rec1)
	file.Write(append(data1, '\n'))

	// Corrupt line (not valid JSON).
	file.Write([]byte("this is not valid json at all\n"))

	// Valid record 2.
	rec2 := map[string]interface{}{
		"schema_version": "1",
		"seq":            0,
		"thread_id":      "test:2",
		"from":           "bob",
		"at":             time.Now().UTC().Format(time.RFC3339Nano),
		"kind":           "chat",
		"envelope_v":     "1",
		"body":           "dGVzdA==",
		"client_uuid":    "uuid-2",
	}
	data2, _ := json.Marshal(rec2)
	file.Write(append(data2, '\n'))

	file.Close()

	// Load the store (corrupt line should be skipped).
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}

	// Verify: both valid records loaded, corrupt skipped.
	inbox1 := s.Inbox("test:1")
	inbox2 := s.Inbox("test:2")

	if len(inbox1) != 1 {
		t.Errorf("expected 1 in thread 1, got %d", len(inbox1))
	}
	if len(inbox2) != 1 {
		t.Errorf("expected 1 in thread 2, got %d", len(inbox2))
	}
}

// TestStore_Append tests basic append functionality.
func TestStore_Append(t *testing.T) {
	storePath := setupStoreEnv(t)

	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}

	m := &Message{
		SchemaVersion: "1",
		Seq:           0,
		ThreadID:      "test:thread",
		From:          "alice",
		At:            time.Now().UTC(),
		Kind:          "chat",
		EnvelopeV:     "1",
		Body:          []byte("hello"),
		ClientUUID:    "uuid-1",
	}

	m2, err := s.Append(m)
	if err != nil {
		t.Fatalf("Append: %v", err)
	}

	// Verify appended message is retrievable.
	inbox := s.Inbox("test:thread")
	if len(inbox) != 1 {
		t.Fatalf("expected 1 message, got %d", len(inbox))
	}

	if inbox[0].From != "alice" {
		t.Errorf("message mismatch: %+v", inbox[0])
	}

	// Verify m2 is the same message.
	if m2.ClientUUID != m.ClientUUID {
		t.Errorf("returned message mismatch")
	}

	// Verify file was written.
	content, _ := os.ReadFile(storePath)
	if len(content) == 0 {
		t.Errorf("store file is empty")
	}
}

// TestStore_Outbox tests Outbox retrieves unsent messages.
func TestStore_Outbox(t *testing.T) {
	setupStoreEnv(t)

	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}

	// Append unsent and sent messages.
	m1 := &Message{
		SchemaVersion: "1",
		Seq:           0, // unsent
		ThreadID:      "test:1",
		From:          "alice",
		At:            time.Now().UTC(),
		Kind:          "chat",
		EnvelopeV:     "1",
		Body:          []byte("hello"),
		ClientUUID:    "uuid-1",
	}

	m2 := &Message{
		SchemaVersion: "1",
		Seq:           100, // sent
		ThreadID:      "test:1",
		From:          "bob",
		At:            time.Now().UTC(),
		Kind:          "chat",
		EnvelopeV:     "1",
		Body:          []byte("world"),
		ClientUUID:    "uuid-2",
	}

	s.Append(m1)
	s.Append(m2)

	outbox := s.Outbox()
	if len(outbox) != 1 {
		t.Fatalf("expected 1 unsent message, got %d", len(outbox))
	}

	if outbox[0].ClientUUID != "uuid-1" {
		t.Errorf("outbox contains wrong message")
	}
}

// TestStore_UpdateSeq tests UpdateSeq functionality.
func TestStore_UpdateSeq(t *testing.T) {
	setupStoreEnv(t)

	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}

	m := &Message{
		SchemaVersion: "1",
		Seq:           0,
		ThreadID:      "test:1",
		From:          "alice",
		At:            time.Now().UTC(),
		Kind:          "chat",
		EnvelopeV:     "1",
		Body:          []byte("hello"),
		ClientUUID:    "uuid-1",
	}

	s.Append(m)

	// Update Seq from 0 (unsent) to 42 (server-assigned).
	err = s.UpdateSeq("test:1", 0, 42)
	if err != nil {
		t.Fatalf("UpdateSeq: %v", err)
	}

	// Verify update.
	inbox := s.Inbox("test:1")
	if len(inbox) != 1 || inbox[0].Seq != 42 {
		t.Errorf("expected Seq=42, got %d", inbox[0].Seq)
	}
}
