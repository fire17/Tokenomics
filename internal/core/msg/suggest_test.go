package msg

import (
	"encoding/json"
	"os/exec"
	"reflect"
	"strings"
	"testing"

	"tokenomics/internal/core/registry"
	"tokenomics/internal/core/testutil/goldentest"
)

// suggestRec returns a fully-specified valid authored recommendation, so
// NormalizeAuthored is a no-op and byte-identity assertions are exact.
func suggestRec() registry.Recommendation {
	return registry.Recommendation{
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
}

// pinClientUUID makes newClientUUID deterministic for the duration of a test.
func pinClientUUID(t *testing.T, uuid string) {
	t.Helper()
	old := newClientUUID
	newClientUUID = func() string { return uuid }
	t.Cleanup(func() { newClientUUID = old })
}

// TestSuggestion_WrapsRecVerbatim pins VAL-SUGGEST-001: Suggestion(rec, "")
// produces kind:suggestion carrying the dev's authored registry.Recommendation
// VERBATIM in SealedBody.Rec plus the same top-level Message.Rec v1
// server-visible projection — reusing the authored-rec object, no third schema
// (Vision D L40, RES-17).
func TestSuggestion_WrapsRecVerbatim(t *testing.T) {
	rec := suggestRec()
	wantBytes, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}

	m, err := Suggestion(rec, "")
	if err != nil {
		t.Fatalf("Suggestion: %v", err)
	}
	if m.Kind != "suggestion" {
		t.Errorf("Kind = %q, want suggestion", m.Kind)
	}
	if m.EnvelopeV != "1" || !m.Unsent() {
		t.Errorf("want envelope_v 1 outbox record (server-visible review projection), got envelope_v=%q seq=%d", m.EnvelopeV, m.Seq)
	}
	if err := m.Validate(); err != nil {
		t.Fatalf("suggestion message fails its own cheap-gate: %v", err)
	}

	// Top-level v1 projection is set and byte-identical to the authored rec.
	if m.Rec == nil {
		t.Fatal("suggestion must set the top-level Message.Rec v1 projection")
	}
	gotTop, _ := json.Marshal(m.Rec)
	if string(gotTop) != string(wantBytes) {
		t.Errorf("top-level Rec projection diverged:\n got %s\nwant %s", gotTop, wantBytes)
	}

	// SealedBody.Rec carries the authored rec byte-for-byte.
	sb, err := DecodeBody(m.EnvelopeV, m.Body)
	if err != nil {
		t.Fatalf("DecodeBody: %v", err)
	}
	if sb.Rec == nil || len(sb.Recs) != 0 {
		t.Fatalf("suggestion must carry SealedBody.Rec only (rec=%v recs=%d)", sb.Rec != nil, len(sb.Recs))
	}
	gotBody, _ := json.Marshal(sb.Rec)
	if string(gotBody) != string(wantBytes) {
		t.Errorf("SealedBody.Rec diverged:\n got %s\nwant %s", gotBody, wantBytes)
	}

	// No third schema (RES-17): the body is exactly a SealedBody carrying the
	// rec under its "rec" key — no suggestion-specific payload type/keys.
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(m.Body, &raw); err != nil {
		t.Fatal(err)
	}
	if len(raw) != 1 || raw["rec"] == nil {
		t.Errorf("suggestion body must carry exactly the SealedBody rec key, got keys %v", keysOf(raw))
	}
}

// TestSuggestion_Golden pins the full emitted suggestion message as a disk
// golden (VAL-SUGGEST-001 evidence): deterministic modulo the pinned client
// UUID, with At left zero for Enqueue/server stamping. Regenerate with
// `go test ./internal/core/msg -run TestSuggestion_Golden -update`.
func TestSuggestion_Golden(t *testing.T) {
	pinClientUUID(t, "00000000-0000-4000-8000-000000000000")
	m, err := Suggestion(suggestRec(), "")
	if err != nil {
		t.Fatalf("Suggestion: %v", err)
	}
	got, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')

	// Routed through the single repo helper (VAL-GOLDEN-001); this golden predates
	// the testdata/golden layout, so it is compared in place via AssertFile.
	goldentest.AssertFile(t, got, "testdata/suggestion_golden.json")
}

// TestSuggestion_ThreadID pins VAL-SUGGEST-002: the suggestion thread id is
// "suggestion:" + registry.Slugify(rec.Title) — the canonical
// stable/content-addressable grammar (RES-19) — stable across repeated calls,
// derived when threadID is "", accepted when it matches, refused otherwise.
func TestSuggestion_ThreadID(t *testing.T) {
	rec := suggestRec()
	want := "suggestion:" + registry.Slugify(rec.Title)

	m1, err := Suggestion(rec, "")
	if err != nil {
		t.Fatalf("Suggestion: %v", err)
	}
	if m1.ThreadID != want {
		t.Errorf("thread_id = %q, want %q", m1.ThreadID, want)
	}

	// Stable/content-addressable: repeated calls for the same rec agree.
	m2, err := Suggestion(rec, "")
	if err != nil {
		t.Fatalf("Suggestion (repeat): %v", err)
	}
	if m2.ThreadID != m1.ThreadID {
		t.Errorf("thread id not stable across calls: %q vs %q", m2.ThreadID, m1.ThreadID)
	}

	// An explicitly-passed canonical id is accepted; any other id is refused.
	if m3, err := Suggestion(rec, want); err != nil || m3.ThreadID != want {
		t.Errorf("Suggestion(rec, canonical) = (%q, %v), want (%q, nil)", m3.ThreadID, err, want)
	}
	if _, err := Suggestion(rec, "suggestion:some-other-slug"); err == nil {
		t.Error("Suggestion with a non-canonical thread id must error")
	}
	if _, err := Suggestion(rec, AdminThread("dev1")); err == nil {
		t.Error("Suggestion onto an admin thread must error")
	}
}

// TestSuggestion_SendGate pins the send half of VAL-SUGGEST-003: an invalid
// rec is rejected by Suggestion itself, and a hand-built invalid suggestion
// message is rejected at Enqueue (the kind Validate hook — cheap-gate at
// send).
func TestSuggestion_SendGate(t *testing.T) {
	setupStoreEnv(t)

	bad := suggestRec()
	bad.EffectiveMultiplier = 0 // fails registry.Recommendation.Validate
	if _, err := Suggestion(bad, ""); err == nil {
		t.Error("Suggestion with an invalid rec must error")
	}

	// Bypass Suggestion and hand-build the invalid message: Enqueue's own
	// cheap-gate (kind table Validate → rec.Validate) must reject it.
	body, _ := json.Marshal(SealedBody{Rec: &bad})
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Enqueue(Message{
		ThreadID: SuggestionThread(bad.Title), Kind: "suggestion", EnvelopeV: "1", Body: body,
	}); err == nil {
		t.Error("Enqueue of a suggestion with an invalid rec must error")
	}

	// The valid path enqueues cleanly.
	good, err := Suggestion(suggestRec(), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Enqueue(good); err != nil {
		t.Errorf("Enqueue of a valid suggestion: %v", err)
	}
}

// TestSuggestion_IngestNormalizesAndGuards pins the ingest half of
// VAL-SUGGEST-003: NormalizeAuthored is applied to the carried rec on ingest
// (ingest mirrors send: normalize precedes validate, so an un-normalized but
// honest rec is accepted and stored normalized, top-level projection in
// lockstep), and the injected Reserved-ID guard rejects a rec id that would
// shadow a shipped rec (ADR-M7, P16).
func TestSuggestion_IngestNormalizesAndGuards(t *testing.T) {
	setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}

	// An un-normalized authored rec: no ID, no Category/Confidence/Rank.
	sparse := registry.Recommendation{
		Title:               "Batch Nightly Sweeps",
		Description:         "Run repeatable sweeps through the batch API at half price.",
		EffectiveMultiplier: 1.4,
	}
	body, _ := json.Marshal(SealedBody{Rec: &sparse})
	thread := SuggestionThread(sparse.Title)
	applied, err := s.Ingest([]Message{{
		SchemaVersion: CurrentSchemaVersion, Seq: 1, ThreadID: thread, From: "peer",
		Kind: "suggestion", EnvelopeV: "1", Body: body, ClientUUID: "uuid-sparse-1",
		Rec: &sparse,
	}})
	if err != nil || applied != 1 {
		t.Fatalf("ingest sparse suggestion: applied=%d err=%v", applied, err)
	}
	stored := s.Inbox(thread)
	if len(stored) != 1 {
		t.Fatalf("stored %d messages, want 1", len(stored))
	}
	sb, err := DecodeBody(stored[0].EnvelopeV, stored[0].Body)
	if err != nil {
		t.Fatal(err)
	}
	wantNorm := sparse
	wantNorm.NormalizeAuthored()
	for name, got := range map[string]*registry.Recommendation{
		"SealedBody.Rec": sb.Rec, "top-level Rec projection": stored[0].Rec,
	} {
		if got == nil {
			t.Fatalf("%s missing from the stored suggestion", name)
		}
		if got.ID != wantNorm.ID || got.Category != wantNorm.Category ||
			got.Confidence != wantNorm.Confidence || got.Rank != wantNorm.Rank {
			t.Errorf("%s not normalized on ingest:\n got {id:%q cat:%q conf:%q rank:%d}\nwant {id:%q cat:%q conf:%q rank:%d}",
				name, got.ID, got.Category, got.Confidence, got.Rank,
				wantNorm.ID, wantNorm.Category, wantNorm.Confidence, wantNorm.Rank)
		}
	}

	// Reserved-ID guard: a suggestion whose rec id collides with a shipped rec
	// is refused at ingest (usercatalog.Reserved-shaped hook, injected).
	oldGuard := ReservedRecID
	ReservedRecID = func(id string) bool { return id == "auto-compaction" }
	t.Cleanup(func() { ReservedRecID = oldGuard })

	shadow := suggestRec()
	shadow.ID = "auto-compaction"
	shadowBody, _ := json.Marshal(SealedBody{Rec: &shadow})
	shadowThread := SuggestionThread(shadow.Title)
	applied, err = s.Ingest([]Message{{
		SchemaVersion: CurrentSchemaVersion, Seq: 1, ThreadID: shadowThread, From: "peer",
		Kind: "suggestion", EnvelopeV: "1", Body: shadowBody, ClientUUID: "uuid-shadow-1",
	}})
	if err == nil || applied != 0 {
		t.Fatalf("reserved-id suggestion must be guarded on ingest: applied=%d err=%v", applied, err)
	}
	if !strings.Contains(err.Error(), "collides") {
		t.Errorf("guard error should name the collision, got: %v", err)
	}
	if got := s.Inbox(shadowThread); len(got) != 0 {
		t.Errorf("guarded suggestion must not be stored, found %d messages", len(got))
	}
}

// TestSuggest_EmitOnly_NoAcceptSurface pins VAL-SUGGEST-004: core/msg only
// EMITS kind:suggestion — the Store API surface exposes no accept/upsert
// write, and core/msg never imports (so can never call) usercatalog.Upsert.
// Acceptance to an org-config-draft is the spine route POST
// /v1/suggestions/{id}/accept invoked by the admin SPA (OQ-accept, RES-19).
func TestSuggest_EmitOnly_NoAcceptSurface(t *testing.T) {
	// 1. API surface: no method on Store (or *Store) is accept/upsert-shaped.
	st := reflect.TypeOf(&Store{})
	if st.NumMethod() == 0 {
		t.Fatal("reflection found no Store methods")
	}
	for i := 0; i < st.NumMethod(); i++ {
		name := strings.ToLower(st.Method(i).Name)
		for _, banned := range []string{"accept", "upsert", "reject"} {
			if strings.Contains(name, banned) {
				t.Errorf("Store exposes %q — core/msg must not carry a suggestion %s write (VAL-SUGGEST-004)", st.Method(i).Name, banned)
			}
		}
	}

	// 2. Import surface: core/msg does not import usercatalog, so no
	// usercatalog.Upsert call can exist; the emit path stops at the message.
	cmd := exec.Command("go", "list", "-f", `{{join .Imports "\n"}}`, "tokenomics/internal/core/msg")
	cmd.Dir = repoRoot(t)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list imports: %v", err)
	}
	for _, imp := range strings.Fields(string(out)) {
		if strings.Contains(imp, "usercatalog") {
			t.Errorf("core/msg imports %q — the accept/upsert write belongs to the spine route, never here (VAL-SUGGEST-004)", imp)
		}
	}
}
