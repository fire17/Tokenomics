package wire

import (
	"reflect"
	"testing"

	"tokenomics/internal/core/msg"
	"tokenomics/internal/core/testutil/goldentest"
)

// parityHeader is the fixed comment preamble of wire_msg_parity.golden. It must
// stay byte-identical to the committed file's header (regenerate with
// -goldenupdate if this const is intentionally changed).
const parityHeader = `# wire.Message ≡ msg.Message field-set parity (VAL-GOLDEN-010, RES-2).
# Format: <GoFieldName> <json-tag> <reflect.Kind>, in declaration order.
# wire.Message (spine transport mirror) and msg.Message (messaging canonical)
# are pinned field-for-field equal; neither imports the other (mirrors-not-
# imports). A field added to one but not the other turns this red. Seq is
# int64 (0=unsent sentinel, server assigns >=1); Rec/Rating are top-level
# omitempty pointers at envelope_v "1".
`

// dumpFields renders a struct's field set as "<GoFieldName> <json-tag>
// <reflect.Kind>" lines in declaration order — the parity oracle format.
func dumpFields(t reflect.Type) string {
	var out []byte
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		out = append(out, f.Name...)
		out = append(out, ' ')
		out = append(out, f.Tag.Get("json")...)
		out = append(out, ' ')
		out = append(out, f.Type.Kind().String()...)
		out = append(out, '\n')
	}
	return string(out)
}

// TestWireMsgParityGolden (VAL-GOLDEN-010, RES-2): wire.Message (spine transport
// mirror) and msg.Message (messaging canonical) are field-for-field equal —
// neither importing the other — and both match the committed parity golden. A
// field added to one struct but not the other turns this red; this is now a REAL
// cross-package reflect compare (msg.Message exists), superseding the earlier
// transcribed message_fields.golden oracle.
func TestWireMsgParityGolden(t *testing.T) {
	wireDump := dumpFields(reflect.TypeOf(Message{}))
	msgDump := dumpFields(reflect.TypeOf(msg.Message{}))
	if wireDump != msgDump {
		t.Fatalf("wire.Message ≡ msg.Message parity broken (mirrors-not-imports drift):\n--- wire ---\n%s--- msg ---\n%s", wireDump, msgDump)
	}
	goldentest.Assert(t, []byte(parityHeader+wireDump), "wire_msg_parity.golden")
}
