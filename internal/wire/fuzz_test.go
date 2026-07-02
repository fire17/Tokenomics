package wire

import (
	"encoding/json"
	"testing"
)

// FuzzWire (VAL-WIRE-004): the wire decoders never panic and never allocate
// unbounded on arbitrary/malformed input. It exercises every decode entry point
// against fuzzer-mutated bytes; json.Unmarshal's allocation is bounded by the
// input length, so a crasher/OOM here would be a real bug. Seeds are the
// committed golden fixtures plus adversarial malformed inputs.
func FuzzWire(f *testing.F) {
	// Seed from the committed golden fixtures (valid canonical JSON).
	for _, fx := range goldenFixtures() {
		if b, err := json.Marshal(fx); err == nil {
			f.Add(b)
		}
	}
	// Adversarial seeds: truncated, deeply nested, wrong types, unknown fields,
	// future versions/kinds, huge numbers, empty, non-JSON.
	seeds := []string{
		``,
		`{`,
		`{}`,
		`null`,
		`[]`,
		`"just a string"`,
		`{"schema_version":"99","kind":"kind-from-the-future","body":{"x":[1,2,3]}}`,
		`{"seq":-9223372036854775808}`,
		`{"seq":9223372036854775807,"body":"AAAA"}`,
		`{"version":18446744073709551615}`,
		`{"policy":{"tools":[{"id":"x","desired":null}]}}`,
		`{"waves":[{"pct":1},{"pct":2}],"window":{"days":[1,2,3]}}`,
		`{"sig":"bm90LWEtc2ln","trust":{"keys":[{"pub":"AA=="}]}}`,
		`{"body":` + string(make([]byte, 0)) + `null}`,
		`id: 1
event: inbox
data: {"since":1}

`,
		`event: ` + string(rune(0)) + `
data: x`,
	}
	for _, s := range seeds {
		f.Add([]byte(s))
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		// None of these may panic on any input.
		if _, err := DecodeEnvelope(data); err == nil {
			// A successful decode must re-marshal without panic.
			e, _ := DecodeEnvelope(data)
			_, _ = json.Marshal(e)
		}
		if _, err := DecodeMessage(data); err == nil {
			m, _ := DecodeMessage(data)
			_, _ = json.Marshal(m)
			_ = m.Unsent()
		}

		var d DesiredState
		if json.Unmarshal(data, &d) == nil {
			_, _ = d.SigningBytes()
			_ = d.Verify(make([]byte, 32)) // must not panic on a wrong-size/short key path
		}
		var tb TrustBundle
		if json.Unmarshal(data, &tb) == nil {
			_, _ = tb.SigningBytes()
		}
		var ir InboxResponse
		_ = json.Unmarshal(data, &ir)

		// SSE frame decode is total (never errors, never panics).
		fr := DecodeSSEFrame(data)
		_ = fr.Encode()
		_ = KnownEvent(fr.Event)
		_, _ = ParseEventID(fr.ID)
	})
}
