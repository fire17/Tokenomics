package wire

import (
	"reflect"
	"testing"
)

// FuzzDecodeSSEFrame (VAL-FUZZ-012) fuzzes the SSE event-block parser against
// stranger bytes with an SSE-shaped seed corpus (distinct from FuzzWire, whose
// seeds are JSON envelopes). DecodeSSEFrame is a TOTAL function — it never
// returns an error and never panics, by design, so the transport stays
// forward-compatible (log+ack). This target pins that contract plus determinism.
//
// It deliberately does NOT assert a full Encode∘Decode round-trip: Decode strips
// a trailing "\r" from every line (CRLF normalization), so a data value carrying
// a lone CR is normalized away on re-decode. That asymmetry is benign — the
// transport only ever carries JSON payloads (InboxEvent), which never contain a
// lone CR — but it makes byte-exact round-trip false for arbitrary fuzz input, so
// pinning it would report a non-bug. Never-panic + determinism is the real,
// total contract.
func FuzzDecodeSSEFrame(f *testing.F) {
	seeds := []string{
		"id: 42\nevent: inbox\ndata: line1\ndata: line2\n\n",
		"id: 7\nevent: event-from-the-future\ndata: {\"x\":1}\n\n",
		": keep-alive comment\nretry: 1000\nevent: inbox\ndata: {}\n\n",
		"data: no-trailing-newline",
		"data:\ndata:\n\n",                   // empty data lines
		"event: inbox\r\ndata: crlf\r\n\r\n", // CRLF line endings
		"field-without-colon\n\n",
		"data: a\x00b\xff\xfe\n\n", // control bytes + invalid UTF-8 in a value
		"",
		"\n\n\n",
		"id:no-space-after-colon\ndata:tight\n",
	}
	for _, s := range seeds {
		f.Add([]byte(s))
	}

	f.Fuzz(func(t *testing.T, raw []byte) {
		got := DecodeSSEFrame(raw) // total: never panics, never errors

		// Deterministic: the same bytes decode to the same frame twice.
		if again := DecodeSSEFrame(raw); !reflect.DeepEqual(got, again) {
			t.Fatalf("DecodeSSEFrame not deterministic:\n a=%+v\n b=%+v", got, again)
		}

		// Downstream helpers over the decoded frame must also be total (they run
		// on every received event on the reconnect/replay path).
		_ = got.Encode()
		_ = KnownEvent(got.Event)
		_, _ = ParseEventID(got.ID)
	})
}
