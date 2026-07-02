package wire

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"
)

// TestVersionTolerantDecode: a record carrying an unknown schema_version AND
// unknown extra fields decodes with no error, the version preserved, and
// re-encodes round-trip (the dev-agent protocol versioning handshake — unknown
// schema_version ⇒ log+ack tolerance).
func TestVersionTolerantDecode(t *testing.T) {
	// Future version + a field this build has never seen.
	raw := `{"schema_version":"99","kind":"chat","id":"01J","sent_at":"2026-01-02T03:04:05Z","body":{"x":1},"future_field":{"nested":true}}`
	e, err := DecodeEnvelope([]byte(raw))
	if err != nil {
		t.Fatalf("decode future-version envelope: %v", err)
	}
	if e.SchemaVersion != "99" {
		t.Errorf("SchemaVersion: got %q, want preserved 99", e.SchemaVersion)
	}
	if KnownSchemaVersion(e.SchemaVersion) {
		t.Errorf("KnownSchemaVersion(99) = true, want false")
	}
	if !KnownSchemaVersion(SchemaVersion) || !KnownSchemaVersion("") {
		t.Error("current + empty schema versions should be known")
	}

	// Round-trip: re-encode and re-decode yields the same known fields.
	out, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	e2, err := DecodeEnvelope(out)
	if err != nil {
		t.Fatal(err)
	}
	if e2.SchemaVersion != e.SchemaVersion || e2.Kind != e.Kind || e2.ID != e.ID {
		t.Errorf("round-trip drift: %+v vs %+v", e, e2)
	}

	// Message decode is equally version-tolerant.
	m, err := DecodeMessage([]byte(`{"schema_version":"77","seq":3,"kind":"weird","unknown":1}`))
	if err != nil {
		t.Fatalf("decode future-version message: %v", err)
	}
	if m.SchemaVersion != "77" || m.Seq != 3 || m.Kind != "weird" {
		t.Errorf("message tolerance drift: %+v", m)
	}
}

// TestSSEFrameRoundTrip: encode/decode an SSE frame preserves id (Last-Event-ID),
// event, and multiline data (VAL-PROTO-003 wire framing).
func TestSSEFrameRoundTrip(t *testing.T) {
	f := SSEFrame{ID: "42", Event: EventInbox, Data: []byte("line1\nline2")}
	enc := f.Encode()
	if !bytes.Contains(enc, []byte("id: 42\n")) {
		t.Errorf("encoded frame missing id line:\n%s", enc)
	}
	if !bytes.Contains(enc, []byte("event: inbox\n")) {
		t.Errorf("encoded frame missing event line:\n%s", enc)
	}
	if !bytes.HasSuffix(enc, []byte("\n\n")) {
		t.Errorf("encoded frame missing blank-line terminator:\n%q", enc)
	}
	got := DecodeSSEFrame(enc)
	if got.ID != f.ID || got.Event != f.Event || !bytes.Equal(got.Data, f.Data) {
		t.Errorf("round-trip: got %+v, want %+v", got, f)
	}
}

// TestSSEUnknownEvent: an unknown SSE event name decodes cleanly, name preserved
// (log+ack symmetry with unknown Kind).
func TestSSEUnknownEvent(t *testing.T) {
	raw := "id: 7\nevent: event-from-the-future\ndata: {\"x\":1}\n\n"
	got := DecodeSSEFrame([]byte(raw))
	if got.Event != "event-from-the-future" {
		t.Errorf("Event: got %q, want preserved unknown", got.Event)
	}
	if KnownEvent(got.Event) {
		t.Errorf("KnownEvent(unknown) = true")
	}
	for _, e := range []string{EventDesiredChanged, EventInbox, EventFreeze} {
		if !KnownEvent(e) {
			t.Errorf("KnownEvent(%q) = false", e)
		}
	}
	// A frame with an unknown field / comment line does not panic and keeps data.
	got2 := DecodeSSEFrame([]byte(": keep-alive comment\nretry: 1000\nevent: inbox\ndata: {}\n\n"))
	if got2.Event != EventInbox || !bytes.Equal(got2.Data, []byte("{}")) {
		t.Errorf("tolerant decode: got %+v", got2)
	}
}

// TestInboxOutboxRoundTrip: the pull/push response shapes round-trip.
func TestInboxOutboxRoundTrip(t *testing.T) {
	in := InboxResponse{Messages: []Message{{SchemaVersion: "1", Seq: 3, Kind: "chat"}}, Next: 3}
	b, _ := json.Marshal(in)
	var got InboxResponse
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if got.Next != 3 || len(got.Messages) != 1 || got.Messages[0].Seq != 3 {
		t.Errorf("InboxResponse round-trip: %+v", got)
	}

	ob := OutboxResponse{Seq: 5}
	b, _ = json.Marshal(ob)
	if string(b) != `{"seq":5}` {
		t.Errorf("OutboxResponse json: got %s", b)
	}

	// InboxEvent hint payload.
	ev := InboxEvent{Since: 9}
	b, _ = json.Marshal(ev)
	if string(b) != `{"since":9}` {
		t.Errorf("InboxEvent json: got %s", b)
	}
}

// TestSelectAfter: the pure inbox cursor helper returns seq>since ascending and a
// correct next cursor; an empty page returns next==since (VAL-PROTO-001 wire
// semantics).
func TestSelectAfter(t *testing.T) {
	msgs := []Message{{Seq: 1}, {Seq: 2}, {Seq: 3}, {Seq: 4}, {Seq: 5}}
	page, next := SelectAfter(msgs, 2)
	if got := seqs(page); !reflect.DeepEqual(got, []int64{3, 4, 5}) {
		t.Errorf("page after 2: got %v, want [3 4 5]", got)
	}
	if next != 5 {
		t.Errorf("next after 2: got %d, want 5", next)
	}
	// Page at the tail is empty, cursor unchanged.
	page, next = SelectAfter(msgs, 5)
	if len(page) != 0 || next != 5 {
		t.Errorf("page after 5: got %v next %d, want empty next 5", seqs(page), next)
	}
	page, next = SelectAfter(nil, 0)
	if len(page) != 0 || next != 0 {
		t.Errorf("page after nil: got %v next %d", seqs(page), next)
	}
}

func seqs(ms []Message) []int64 {
	out := make([]int64, len(ms))
	for i, m := range ms {
		out[i] = m.Seq
	}
	return out
}

// TestEventID: monotonic SSE event id encode/parse round-trip for Last-Event-ID.
func TestEventID(t *testing.T) {
	for _, n := range []int64{0, 1, 42, 9999999} {
		id := EventID(n)
		got, ok := ParseEventID(id)
		if !ok || got != n {
			t.Errorf("EventID/ParseEventID(%d): got %d ok=%v", n, got, ok)
		}
	}
	if _, ok := ParseEventID(""); ok {
		t.Error("ParseEventID(empty) ok=true")
	}
	if _, ok := ParseEventID("not-a-number"); ok {
		t.Error("ParseEventID(non-numeric) ok=true")
	}
}
