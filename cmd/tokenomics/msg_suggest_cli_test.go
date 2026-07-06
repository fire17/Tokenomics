package main

import (
	"encoding/json"
	"strings"
	"testing"

	"tokenomics/internal/core/msg"
	"tokenomics/internal/core/registry"
	"tokenomics/internal/core/usercatalog"
)

// seedAuthoredRec writes one fully-specified authored recommendation into the
// hermetic config dir through the REAL usercatalog package, so the on-disk
// authored-recs.json is exactly what the binary reads (VAL-SUGGEST-005 "seeded
// local rec"). It returns the rec as persisted (post-Add normalization).
func seedAuthoredRec(t *testing.T) registry.Recommendation {
	t.Helper()
	rec := registry.Recommendation{
		ID:                  "prompt-cache-warmer",
		Title:               "Prompt Cache Warmer",
		Category:            "authored",
		Rank:                100,
		EffectiveMultiplier: 1.8,
		TokenMultiplier:     1.8,
		CostMultiplier:      0.7,
		ActionOptions:       []string{"View details"},
		Description:         "Keeps the prompt cache warm across sessions to cut cold-start input costs.",
		Confidence:          "low",
		Source:              "authored",
	}
	var uc usercatalog.Store
	if err := uc.Add(rec); err != nil {
		t.Fatalf("seed authored rec: %v", err)
	}
	if _, err := usercatalog.Save(uc); err != nil {
		t.Fatalf("save authored-recs: %v", err)
	}
	return uc.Recommendations[0]
}

// VAL-SUGGEST-005: `tokenomics msg suggest --rec ID` loads the dev's local
// authored rec and emits a kind:suggestion — non-interactive (captureRun's
// temp-file stdio is never a TTY), JSON on stdout, exit 0, the authored rec
// carried verbatim (no third schema).
func TestMsgSuggest_EmitsSuggestionJSON(t *testing.T) {
	hermeticHome(t)
	seeded := seedAuthoredRec(t)
	wantRec, _ := json.Marshal(seeded)

	code, out, errOut := captureRun(t, "msg", "suggest", "--rec", seeded.ID)
	if code != 0 {
		t.Fatalf("exit %d, stderr=%s", code, errOut)
	}
	var payload struct {
		SchemaVersion string      `json:"schema_version"`
		Suggested     msg.Message `json:"suggested"`
		QueueDepth    int         `json:"queue_depth"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("stdout is not valid JSON: %v\n%s", err, out)
	}
	if payload.SchemaVersion != msg.CurrentSchemaVersion {
		t.Errorf("schema_version = %q", payload.SchemaVersion)
	}
	m := payload.Suggested
	if m.Kind != "suggestion" {
		t.Errorf("kind = %q, want suggestion", m.Kind)
	}
	if want := msg.SuggestionThread(seeded.Title); m.ThreadID != want {
		t.Errorf("thread_id = %q, want %q", m.ThreadID, want)
	}
	if !m.Unsent() || m.ClientUUID == "" {
		t.Errorf("want an unsent outbox record with a client uuid, got seq=%d uuid=%q", m.Seq, m.ClientUUID)
	}
	if payload.QueueDepth != 1 {
		t.Errorf("queue_depth = %d, want 1", payload.QueueDepth)
	}

	// The authored rec rides verbatim: top-level projection AND SealedBody.Rec.
	gotTop, _ := json.Marshal(m.Rec)
	if string(gotTop) != string(wantRec) {
		t.Errorf("top-level rec diverged:\n got %s\nwant %s", gotTop, wantRec)
	}
	sb, err := msg.DecodeBody(m.EnvelopeV, m.Body)
	if err != nil {
		t.Fatalf("DecodeBody: %v", err)
	}
	gotBody, _ := json.Marshal(sb.Rec)
	if string(gotBody) != string(wantRec) {
		t.Errorf("SealedBody.Rec diverged:\n got %s\nwant %s", gotBody, wantRec)
	}

	// The suggestion landed in the real store: inbox shows one queued message.
	code, out, errOut = captureRun(t, "msg", "inbox", "--json")
	if code != 0 {
		t.Fatalf("msg inbox exit %d, stderr=%s", code, errOut)
	}
	var inbox struct {
		Health map[string]float64 `json:"health"`
	}
	if err := json.Unmarshal([]byte(out), &inbox); err != nil {
		t.Fatalf("msg inbox JSON: %v", err)
	}
	if inbox.Health["msg_queue_depth"] != 1 || inbox.Health["msg_enqueue_total"] != 1 {
		t.Errorf("store after suggest: queue_depth=%v enqueue_total=%v, want 1/1",
			inbox.Health["msg_queue_depth"], inbox.Health["msg_enqueue_total"])
	}
}

// VAL-SUGGEST-005 exit ladder: missing --rec is a usage error (2, silent
// stdout); an unknown rec id and a bad store are runtime errors (1).
func TestMsgSuggest_ExitCodes(t *testing.T) {
	hermeticHome(t)
	seedAuthoredRec(t)

	code, out, errOut := captureRun(t, "msg", "suggest")
	if code != 2 || out != "" {
		t.Errorf("bare suggest: exit=%d stdout=%q, want 2 with empty stdout", code, out)
	}
	if !strings.Contains(errOut, "--rec ID is required") {
		t.Errorf("bare suggest stderr missing usage: %s", errOut)
	}

	code, out, errOut = captureRun(t, "msg", "suggest", "--rec", "no-such-rec")
	if code != 1 || out != "" {
		t.Errorf("unknown rec: exit=%d stdout=%q, want 1 with empty stdout", code, out)
	}
	if !strings.Contains(errOut, "no-such-rec") {
		t.Errorf("unknown-rec stderr should name the id: %s", errOut)
	}

	if code, _, _ = captureRun(t, "msg", "suggest", "--rec", "prompt-cache-warmer", "--store", "bogus.txt"); code != 1 {
		t.Errorf("bad store name: exit=%d, want 1", code)
	}
}
