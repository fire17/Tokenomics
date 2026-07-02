package wire

import (
	"bytes"
	"encoding/json"
)

// canonicalJSON returns a deterministic JSON encoding of v: HTML escaping off and
// the trailing newline the encoder appends trimmed. The signed wire shapes carry
// no map fields, so struct field-declaration order makes this byte-stable for a
// given value — a hard requirement for signature verification (Sign/Verify) and
// the golden tests. It matches the snapshot.JSON()/CentralReport.JSON()
// convention (RES-9).
func canonicalJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}
