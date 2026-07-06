package main

import (
	"encoding/json"
	"testing"

	"tokenomics/internal/core/msg"
	"tokenomics/internal/core/registry"
	"tokenomics/internal/core/usercatalog"
)

// seedAuthored writes an authored-recs.json into the hermetic config dir so the
// `msg share` CLI has recs to share. usercatalog.Save does NOT validate (only
// Add/Upsert do), so a deliberately-invalid or oversize rec can be seeded to
// exercise the SEND cheap-gate (VAL-SHARE-004/005).
func seedAuthored(t *testing.T, recs ...registry.Recommendation) {
	t.Helper()
	if _, err := usercatalog.Save(usercatalog.Store{Recommendations: recs}); err != nil {
		t.Fatalf("seed authored catalog: %v", err)
	}
}

func validAuthored(id string) registry.Recommendation {
	return registry.Recommendation{
		ID: id, Title: "Rec " + id, Description: "a real description",
		EffectiveMultiplier: 2.0, Category: "authored", Source: "authored",
	}
}

// captured decodes a `msg share --json` stdout into the enqueued Message + its
// SealedBody (the "fake substrate" = the hermetic local store, read back).
func capturedShare(t *testing.T, out string) (msg.Message, msg.SealedBody) {
	t.Helper()
	var p struct {
		Shared     msg.Message `json:"shared"`
		QueueDepth int         `json:"queue_depth"`
	}
	if err := json.Unmarshal([]byte(out), &p); err != nil {
		t.Fatalf("stdout not valid share JSON: %v\n%s", err, out)
	}
	var sb msg.SealedBody
	if len(p.Shared.Body) > 0 {
		if err := json.Unmarshal(p.Shared.Body, &sb); err != nil {
			t.Fatalf("share body not a SealedBody: %v", err)
		}
	}
	return p.Shared, sb
}

// outboxDepth reads the local store's queue depth (zero-send assertion oracle).
func outboxDepth(t *testing.T) int {
	t.Helper()
	code, out, errOut := captureRun(t, "msg", "inbox", "--json")
	if code != 0 {
		t.Fatalf("msg inbox exit %d: %s", code, errOut)
	}
	var p struct {
		Health struct {
			QueueDepth int `json:"msg_queue_depth"`
		} `json:"health"`
	}
	if err := json.Unmarshal([]byte(out), &p); err != nil {
		t.Fatalf("inbox json: %v", err)
	}
	return p.Health.QueueDepth
}

// VAL-SHARE-001: `msg share <rec-id> --to DEV` fills SealedBody.Rec AND the
// top-level Message.Rec projection, kind:"share", thread peer:<a>+<b>, exit 0.
func TestMsgShare_SingleRec(t *testing.T) {
	hermeticHome(t)
	seedAuthored(t, validAuthored("alpha"), validAuthored("beta"))

	code, out, errOut := captureRun(t, "msg", "share", "alpha", "--to", "dev_b", "--from", "dev_a")
	if code != 0 {
		t.Fatalf("exit %d, stderr=%s", code, errOut)
	}
	m, sb := capturedShare(t, out)
	if m.Kind != "share" {
		t.Errorf("kind = %q, want share", m.Kind)
	}
	if m.ThreadID != msg.PeerThread("dev_a", "dev_b") {
		t.Errorf("thread = %q, want %q", m.ThreadID, msg.PeerThread("dev_a", "dev_b"))
	}
	if sb.Rec == nil || sb.Rec.ID != "alpha" {
		t.Errorf("SealedBody.Rec = %+v, want alpha", sb.Rec)
	}
	if m.Rec == nil || m.Rec.ID != "alpha" {
		t.Errorf("top-level Message.Rec = %+v, want alpha", m.Rec)
	}
	if len(sb.Recs) != 0 {
		t.Errorf("SealedBody.Recs must be empty for a single-rec share, got %d", len(sb.Recs))
	}
	// BundleID identity: the store stamped a ClientUUID (VAL-SHARE-003).
	if m.ClientUUID == "" {
		t.Error("enqueued share must carry a ClientUUID (the BundleID)")
	}
}

// VAL-SHARE-002: `msg share --config --to DEV` fills SealedBody.Recs verbatim
// (N>=1), no top-level projection, no third schema (body IS a SealedBody).
func TestMsgShare_Config(t *testing.T) {
	hermeticHome(t)
	seedAuthored(t, validAuthored("alpha"), validAuthored("beta"))

	code, out, errOut := captureRun(t, "msg", "share", "--config", "--to", "dev_b", "--from", "dev_a")
	if code != 0 {
		t.Fatalf("exit %d, stderr=%s", code, errOut)
	}
	m, sb := capturedShare(t, out)
	if len(sb.Recs) != 2 {
		t.Fatalf("SealedBody.Recs = %d, want 2 (verbatim catalog)", len(sb.Recs))
	}
	if sb.Recs[0].ID != "alpha" || sb.Recs[1].ID != "beta" {
		t.Errorf("catalog not verbatim: %q, %q", sb.Recs[0].ID, sb.Recs[1].ID)
	}
	if sb.Rec != nil || m.Rec != nil {
		t.Error("config share must NOT set the single-rec projection")
	}
	// No-third-schema: the body round-trips as a SealedBody with no residual
	// keys (a bespoke wire type would carry foreign keys).
	var generic map[string]json.RawMessage
	_ = json.Unmarshal(m.Body, &generic)
	allowed := map[string]bool{"text": true, "experience": true, "rec": true, "recs": true, "rating": true, "rec_scope": true, "choices": true}
	for k := range generic {
		if !allowed[k] {
			t.Errorf("body carries non-SealedBody key %q (a third schema leaked)", k)
		}
	}
}

// VAL-SHARE-004: an invalid rec (EffectiveMultiplier<=0) refuses-send at the
// Validate cheap-gate — explicit error, exit 1, zero outbound sends.
func TestMsgShare_InvalidRefuses(t *testing.T) {
	hermeticHome(t)
	bad := validAuthored("bad")
	bad.EffectiveMultiplier = 0
	seedAuthored(t, bad)

	code, _, errOut := captureRun(t, "msg", "share", "bad", "--to", "dev_b", "--from", "dev_a")
	if code != 1 {
		t.Fatalf("exit %d (want 1), stderr=%s", code, errOut)
	}
	if outboxDepth(t) != 0 {
		t.Fatalf("invalid share must emit nothing, outbox depth = %d", outboxDepth(t))
	}
}

// VAL-SHARE-005: a config share whose marshalled SealedBody.Recs exceeds the
// 256 KB cap refuses-send (SEAM-BUNDLE-CHUNK not built) — exit 1, zero sends.
func TestMsgShare_OverCapRefuses(t *testing.T) {
	hermeticHome(t)
	big := validAuthored("big")
	buf := make([]byte, 300*1024) // 300 KB > 256 KB cap
	for i := range buf {
		buf[i] = 'x'
	}
	big.Description = string(buf)
	seedAuthored(t, big)

	code, _, errOut := captureRun(t, "msg", "share", "big", "--to", "dev_b", "--from", "dev_a")
	if code != 1 {
		t.Fatalf("exit %d (want 1), stderr=%s", code, errOut)
	}
	if outboxDepth(t) != 0 {
		t.Fatalf("over-cap share must emit nothing, outbox depth = %d", outboxDepth(t))
	}
}

// VAL-SHARE-008: --with-profile is gated (exit 2, nothing sent) while rec-only
// config share ships (exit 0).
func TestMsgShare_WithProfileGated(t *testing.T) {
	hermeticHome(t)
	seedAuthored(t, validAuthored("alpha"))

	code, _, errOut := captureRun(t, "msg", "share", "--config", "--to", "dev_b", "--from", "dev_a", "--with-profile")
	if code != 2 {
		t.Fatalf("--with-profile exit %d (want 2), stderr=%s", code, errOut)
	}
	if outboxDepth(t) != 0 {
		t.Fatalf("gated profile-share must emit nothing, outbox depth = %d", outboxDepth(t))
	}

	code2, _, errOut2 := captureRun(t, "msg", "share", "--config", "--to", "dev_b", "--from", "dev_a")
	if code2 != 0 {
		t.Fatalf("rec-only config share exit %d (want 0), stderr=%s", code2, errOut2)
	}
}
