package social

import (
	"encoding/json"
	"fmt"
	"time"

	"tokenomics/internal/core/msg"
	"tokenomics/internal/core/registry"
)

// Provenance is the ENVELOPE-projected attribution of a share, built at DECODE
// time (VAL-SHARE-010). FromDevID mirrors Message.From and BundleID mirrors the
// send's ClientUUID (VAL-SHARE-003). IMPORTANT: FromDevID is ADVISORY DISPLAY
// only — authorization keys off the server-stamped Message.From, never this
// field (VAL-SOC-016).
type Provenance struct {
	FromDevID string
	BundleID  string
	Note      string
	SharedAt  time.Time
}

// ShareSet is the DECODE-TIME VIEW of an inbound share (VAL-SHARE-010). It is a
// read-only projection — it has NO MarshalJSON / wire-emit path, so it is never
// re-marshalled to the wire (no third schema, RES-17). Kind records the decode
// shape: "recs" for a SealedBody share, "rec" for a legacy top-level Message.Rec
// only (VAL-SHARE-011).
type ShareSet struct {
	Kind       string
	Recs       []registry.Recommendation
	Provenance Provenance
}

// UnpackShare builds a decode-time ShareSet VIEW from an inbound Message. Recs =
// SealedBody.Rec ∪ SealedBody.Recs; Provenance is envelope-projected (Note ==
// SealedBody.Text). It is TOLERANT (P20): a legacy single-rec send carried only
// in the top-level Message.Rec (empty SealedBody) wraps into ShareSet{Kind:"rec"}
// for old-client interop (VAL-SHARE-011); an unknown kind / future
// schema_version / unknown fields decode WITHOUT error — json ignores unknown
// fields, so the item is retained (log+ack), not rejected (VAL-SHARE-012); a
// hostile / malformed body yields an EXPLICIT error, never a panic
// (VAL-SHARE-013).
func UnpackShare(m msg.Message) (ShareSet, error) {
	set := ShareSet{
		Kind: "recs",
		Provenance: Provenance{
			FromDevID: m.From,
			BundleID:  m.ClientUUID,
			SharedAt:  m.At,
		},
	}

	var sb msg.SealedBody
	if len(m.Body) > 0 {
		if err := json.Unmarshal(m.Body, &sb); err != nil {
			return ShareSet{}, fmt.Errorf("social: unpack share: %w", err)
		}
	}
	set.Provenance.Note = sb.Text

	if sb.Rec != nil {
		set.Recs = append(set.Recs, *sb.Rec)
	}
	set.Recs = append(set.Recs, sb.Recs...)

	// Legacy interop: a top-level Message.Rec with an empty SealedBody payload.
	if len(set.Recs) == 0 && m.Rec != nil {
		set.Kind = "rec"
		set.Recs = append(set.Recs, *m.Rec)
	}
	return set, nil
}
