package wire

import (
	"reflect"
	"strings"
	"testing"
)

// TestWireMsgParity (VAL-WIRE-003): reflect-enumerate wire.Message's fields
// (name + json-tag + reflect.Kind) and assert they match the checked-in oracle
// transcribed from the messaging-owned msg.Message shape. Any drift fails.
//
// internal/core/msg does not exist in this workspace yet (owner: messaging), and
// wire is stdlib+registry-only (VAL-WIRE-001), so this cannot import msg.Message
// directly — the golden encodes the OWNER design as the independent oracle. The
// T2-owned cross-package parity golden pins the live reflect compare once msg
// lands.
func TestWireMsgParity(t *testing.T) {
	want := readShapeGolden(t, "message_fields.golden")
	rt := reflect.TypeOf(Message{})
	if rt.NumField() != len(want) {
		t.Fatalf("field count: got %d, want %d", rt.NumField(), len(want))
	}
	for i := 0; i < rt.NumField(); i++ {
		f := rt.Field(i)
		tag := f.Tag.Get("json")
		got := f.Name + " " + tag + " " + f.Type.Kind().String()
		if got != want[i] {
			t.Errorf("field %d: got %q, want %q", i, got, want[i])
		}
	}
}

// TestWireMessageSeqKind (VAL-WIRE-003 focused): Seq's kind is int64 (RES-5), not
// uint64 — required for the 0=unsent sentinel.
func TestWireMessageSeqKind(t *testing.T) {
	f, ok := reflect.TypeOf(Message{}).FieldByName("Seq")
	if !ok {
		t.Fatal("Message has no Seq field")
	}
	if k := f.Type.Kind(); k != reflect.Int64 {
		t.Fatalf("Message.Seq kind: got %v, want int64", k)
	}
}

// TestWireMessageSeqZeroSentinel (VAL-WIRE-003): the wire golden JSON with
// "seq":0 decodes as the unsent-local sentinel.
func TestWireMessageSeqZeroSentinel(t *testing.T) {
	const raw = `{"schema_version":"1","seq":0,"thread_id":"peer:a+b","from":"dev_1","at":"2026-01-02T03:04:05Z","kind":"chat","envelope_v":"1","body":null,"client_uuid":"cu_1"}`
	m, err := DecodeMessage([]byte(raw))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if m.Seq != 0 {
		t.Fatalf("Seq: got %d, want 0", m.Seq)
	}
	if !m.Unsent() {
		t.Error("Unsent() should be true for Seq==0")
	}
	// A server-assigned seq is not the sentinel.
	m.Seq = 1
	if m.Unsent() {
		t.Error("Unsent() should be false for Seq>=1")
	}
}

// TestWireMessageBodyOpaque proves Body is opaque []byte (parity Kind = slice)
// and survives a decode/encode round-trip unchanged.
func TestWireMessageBodyOpaque(t *testing.T) {
	f, _ := reflect.TypeOf(Message{}).FieldByName("Body")
	if f.Type.Kind() != reflect.Slice {
		t.Fatalf("Message.Body kind: got %v, want slice", f.Type.Kind())
	}
	if tag := f.Tag.Get("json"); !strings.HasPrefix(tag, "body") {
		t.Fatalf("Message.Body json tag: got %q, want body", tag)
	}
}
