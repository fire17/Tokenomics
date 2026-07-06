package msg

import (
	"encoding/json"
	"testing"

	"tokenomics/internal/core/registry"
)

// shareRec returns a fully-specified valid recommendation, so
// NormalizeAuthored is a no-op and byte-identity assertions are exact.
func shareRec(id string) registry.Recommendation {
	return registry.Recommendation{
		ID:                  id,
		Title:               "Share fixture " + id,
		Category:            "workflow",
		Rank:                7,
		EffectiveMultiplier: 1.5,
		TokenMultiplier:     1.5,
		CostMultiplier:      0.9,
		ActionOptions:       []string{"install", "learn-more"},
		Description:         "A fixture recommendation for share round-trip tests.",
		Confidence:          "medium",
		Source:              "authored",
	}
}

// TestShare_SingleRec_RoundTripsVerbatim pins VAL-MSG-012 for the single-rec
// case: the registry.Recommendation rides SealedBody.Rec byte-identically AND
// sets the top-level Message.Rec v1 projection — no third schema.
func TestShare_SingleRec_RoundTripsVerbatim(t *testing.T) {
	rec := shareRec("cache-warmup")
	wantBytes, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}

	m, err := Share([]registry.Recommendation{rec}, PeerThread("alice", "bob"))
	if err != nil {
		t.Fatalf("Share: %v", err)
	}
	if m.Kind != "share" {
		t.Errorf("Kind = %q, want share", m.Kind)
	}
	if m.EnvelopeV != "1" || !m.Unsent() {
		t.Errorf("want envelope_v 1 outbox record, got envelope_v=%q seq=%d", m.EnvelopeV, m.Seq)
	}
	if err := m.Validate(); err != nil {
		t.Fatalf("share message fails its own cheap-gate: %v", err)
	}

	// Top-level v1 projection is set and byte-identical to the input rec.
	if m.Rec == nil {
		t.Fatal("single-rec share must set the top-level Message.Rec v1 projection")
	}
	gotTop, _ := json.Marshal(m.Rec)
	if string(gotTop) != string(wantBytes) {
		t.Errorf("top-level Rec projection diverged:\n got %s\nwant %s", gotTop, wantBytes)
	}

	// The body's SealedBody.Rec round-trips byte-identically.
	sb, err := DecodeBody(m.EnvelopeV, m.Body)
	if err != nil {
		t.Fatalf("DecodeBody: %v", err)
	}
	if sb.Rec == nil || len(sb.Recs) != 0 {
		t.Fatalf("single-rec share must carry SealedBody.Rec only (rec=%v recs=%d)", sb.Rec != nil, len(sb.Recs))
	}
	gotBody, _ := json.Marshal(sb.Rec)
	if string(gotBody) != string(wantBytes) {
		t.Errorf("SealedBody.Rec diverged:\n got %s\nwant %s", gotBody, wantBytes)
	}

	// No third schema (RES-17): the body is exactly a SealedBody carrying the
	// rec under its "rec" key — no separate share payload type/keys.
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(m.Body, &raw); err != nil {
		t.Fatal(err)
	}
	if len(raw) != 1 || raw["rec"] == nil {
		t.Errorf("share body must carry exactly the SealedBody rec key, got keys %v", keysOf(raw))
	}
}

// TestShare_SeveralRecs_RoundTripVerbatim pins VAL-MSG-012 for the
// whole-config case: recs ride SealedBody.Recs byte-identically; there is no
// top-level projection (it is single-rec only).
func TestShare_SeveralRecs_RoundTripVerbatim(t *testing.T) {
	recs := []registry.Recommendation{shareRec("cache-warmup"), shareRec("effort-tuning"), shareRec("swarm-lead")}
	wantBytes, err := json.Marshal(recs)
	if err != nil {
		t.Fatal(err)
	}

	m, err := Share(recs, PeerThread("alice", "bob"))
	if err != nil {
		t.Fatalf("Share: %v", err)
	}
	if m.Rec != nil {
		t.Error("whole-config share must not set the single-rec top-level projection")
	}
	if err := m.Validate(); err != nil {
		t.Fatalf("share message fails its own cheap-gate: %v", err)
	}
	sb, err := DecodeBody(m.EnvelopeV, m.Body)
	if err != nil {
		t.Fatalf("DecodeBody: %v", err)
	}
	if sb.Rec != nil || len(sb.Recs) != len(recs) {
		t.Fatalf("whole-config share must carry SealedBody.Recs (rec=%v recs=%d)", sb.Rec != nil, len(sb.Recs))
	}
	gotBody, _ := json.Marshal(sb.Recs)
	if string(gotBody) != string(wantBytes) {
		t.Errorf("SealedBody.Recs diverged:\n got %s\nwant %s", gotBody, wantBytes)
	}
}

// TestShare_Gate rejects an empty share, an invalid rec, and a malformed
// thread id at the send cheap-gate.
func TestShare_Gate(t *testing.T) {
	if _, err := Share(nil, PeerThread("a", "b")); err == nil {
		t.Error("Share(nil) must error")
	}
	bad := shareRec("bad-rec")
	bad.EffectiveMultiplier = 0 // fails registry.Recommendation.Validate
	if _, err := Share([]registry.Recommendation{bad}, PeerThread("a", "b")); err == nil {
		t.Error("Share with an invalid rec must error")
	}
	if _, err := Share([]registry.Recommendation{shareRec("ok")}, "peer:b+a "); err == nil {
		t.Error("Share with a malformed thread id must error")
	}
}

// TestSealedBody_ChoicesOpaqueRoundTrip pins the RES-20 seam: Choices is
// opaque json.RawMessage — bytes a T5 marshaller produced round-trip
// verbatim through SealedBody: core/msg never decodes them, never reorders
// keys, never renormalizes number/array shapes. (encoding/json still applies
// its standard escaping to U+2028/U+2029 and HTML characters when
// re-emitting RawMessage — JSON-equivalent, the opaqueness contract.)
func TestSealedBody_ChoicesOpaqueRoundTrip(t *testing.T) {
	choices := `{"profiles":["b","a"],"weights":{"z":1,"a":2},"note":"unordered keys stay put","n":[1.50,2e3]}`
	sb := SealedBody{Text: "with profile", Choices: json.RawMessage(choices)}
	data, err := json.Marshal(sb)
	if err != nil {
		t.Fatal(err)
	}
	var back SealedBody
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	if string(back.Choices) != choices {
		t.Errorf("Choices bytes not opaque:\n got %s\nwant %s", back.Choices, choices)
	}
}

func keysOf(m map[string]json.RawMessage) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
