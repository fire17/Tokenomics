package msg

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// FuzzMessageBody is the named P8 fuzz target (VAL-MSG-019, DESIGN §12): the
// message-body decoder must never panic on hostile, corrupt, or oversized
// input, and must reject any body over the 256 KB cap before parsing.
func FuzzMessageBody(f *testing.F) {
	valid, _ := json.Marshal(SealedBody{Text: "hello"})
	rec := shareRec("fuzz-seed")
	withRec, _ := json.Marshal(SealedBody{Rec: &rec})
	rating := 5
	withAll, _ := json.Marshal(SealedBody{Text: "t", Experience: "e", Rating: &rating, RecScope: "fuzz-seed", Choices: json.RawMessage(`{"a":1}`)})
	seeds := []struct {
		envelopeV string
		body      []byte
	}{
		{"1", valid},
		{"1", withRec},
		{"1", withAll},
		{"1", []byte(`{}`)},
		{"1", nil},
		{"1", []byte(`{"rating":99}`)},
		{"1", []byte(`{"text": unquoted}`)},
		{"1", []byte(strings.Repeat(`[`, 10000))},
		{"1", []byte("\xff\xfe\x00hostile\x00")},
		{"1", bytes.Repeat([]byte("A"), MaxBodyBytes+1)},
		{"2", []byte(`{"ct":"aGk=","n":"bm9uY2U="}`)},
		{"2", []byte(`{"ct":"","n":""}`)},
		{"2", valid},
		{"3", valid},
		{"", valid},
	}
	for _, s := range seeds {
		f.Add(s.envelopeV, s.body)
	}
	f.Fuzz(func(t *testing.T, envelopeV string, body []byte) {
		// Must never panic; the cap must hold before any parse.
		sb, err := DecodeBody(envelopeV, body)
		if len(body) > MaxBodyBytes && err == nil {
			t.Fatalf("body of %d bytes passed the %d cap", len(body), MaxBodyBytes)
		}
		_ = sb
		// The full message gate over the same hostile body must not panic
		// either (it routes through DecodeBody plus kind hooks).
		m := Message{
			SchemaVersion: CurrentSchemaVersion,
			ThreadID:      AdminThread("fuzz"),
			Kind:          "chat",
			EnvelopeV:     envelopeV,
			Body:          body,
			ClientUUID:    "uuid-fuzz",
		}
		_ = m.Validate()
	})
}

// TestIngest_RejectsOversizedBodyAtCheapGate pins the second half of
// VAL-MSG-019: a >256 KB body is rejected at the ingest cheap-gate — nothing
// is applied and nothing lands in the log.
func TestIngest_RejectsOversizedBodyAtCheapGate(t *testing.T) {
	storePath := setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	over := inboundMsg(AdminThread("dev1"), 1, time.Now().UTC())
	over.Body = bytes.Repeat([]byte("x"), MaxBodyBytes+1)

	applied, err := s.Ingest([]Message{over})
	if applied != 0 {
		t.Fatalf("oversized body applied (%d), want rejection at the cheap-gate", applied)
	}
	if err == nil || !strings.Contains(err.Error(), "cap") {
		t.Fatalf("want a cap-rejection error, got %v", err)
	}
	if data, _ := os.ReadFile(storePath); len(data) != 0 {
		t.Error("rejected oversized body still reached the log")
	}
	if got := s.Health().IngestTotal; got != 0 {
		t.Errorf("msg_ingest_total = %d after a rejected ingest, want 0", got)
	}
}

// TestEnqueue_RejectsOversizedBodyAtCheapGate: same cap at the send gate
// (P16 defense-in-depth at both ends).
func TestEnqueue_RejectsOversizedBodyAtCheapGate(t *testing.T) {
	setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	m := validChat()
	m.Body = bytes.Repeat([]byte("x"), MaxBodyBytes+1)
	if _, err := s.Enqueue(m); err == nil {
		t.Fatal("Enqueue accepted a >256KB body")
	}
}
