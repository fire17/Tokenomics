package server_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"tokenomics/internal/store"
)

// usageSubmission builds a POST /v1/report body carrying structured per-model
// usage rows (the usage-scoped telemetry cost is derived from) plus flat fields.
func usageSubmission(gen time.Time, rev string, fields map[string]any, usage []store.UsageRow, compliance []string, host map[string]any) []byte {
	cr := map[string]any{
		"schema_version": "cr2",
		"generated_at":   gen.UTC().Format(time.RFC3339Nano),
		"policy":         map[string]any{"version": 2, "organization": "acme", "rev": rev},
		"summary":        map[string]any{"total": 1},
	}
	if host != nil {
		cr["host"] = host
	}
	sub := map[string]any{"report": cr}
	if fields != nil {
		sub["fields"] = fields
	}
	if usage != nil {
		sub["usage"] = usage
	}
	if compliance != nil {
		sub["compliance"] = compliance
	}
	b, _ := json.Marshal(sub)
	return b
}

func devReportAt(t *testing.T, h *rHarness, devID string, gen time.Time) (store.Report, bool) {
	t.Helper()
	rows, _ := h.fx.Store.DevReports(context.Background(), devID)
	for _, r := range rows {
		if r.GeneratedAt.Equal(gen) {
			return r, true
		}
	}
	return store.Report{}, false
}

// ---- CONSENT-002: ingest re-checks consent; grant then persists ------------

func TestConsent_IngestRechecks_GrantThenPersists(t *testing.T) {
	h := newReportHarness(t)
	ctx := context.Background()
	gen := time.Date(2026, 7, 3, 9, 0, 0, 0, time.UTC)

	// dev-bob does NOT consent to usage: usage rows are dropped at ingest, 204.
	usage := []store.UsageRow{{Model: "claude-opus-4-8", InputTokens: 1000, OutputTokens: 500}}
	resp := h.agent(t, "POST", "/v1/report", "dev-bob", nil,
		usageSubmission(gen, "r", map[string]any{"usage.records.total": 1500}, usage, nil, nil))
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("ingest = %d, want 204", resp.StatusCode)
	}
	resp.Body.Close()
	if r, ok := devReportAt(t, h, "dev-bob", gen); ok && len(r.Usage) != 0 {
		t.Fatal("unconsented usage rows were persisted (server-side re-check failed)")
	}

	// Grant usage → a later report DOES persist the usage rows (defense-in-depth
	// gate follows the live consent state).
	if err := h.fx.Store.GrantConsent(ctx, "dev-bob", store.ScopeUsage); err != nil {
		t.Fatal(err)
	}
	gen2 := gen.Add(time.Hour)
	resp2 := h.agent(t, "POST", "/v1/report", "dev-bob", nil,
		usageSubmission(gen2, "r", map[string]any{"usage.records.total": 1500}, usage, nil, nil))
	resp2.Body.Close()
	r2, ok := devReportAt(t, h, "dev-bob", gen2)
	if !ok || len(r2.Usage) != 1 {
		t.Fatalf("granted usage rows not persisted: ok=%v rows=%d", ok, len(r2.Usage))
	}
	if _, present := r2.Fields["usage.records.total"]; !present {
		t.Fatal("granted usage field not stored after grant")
	}
}

// ---- CONSENT-004/005: revoke stops ingest + purges with proof + audit ------

func TestConsent_RevokePurgesWithProofAndAudit(t *testing.T) {
	h := newReportHarness(t)
	ctx := context.Background()

	// dev-alice consents to usage in the fixture; collect a usage report.
	gen := time.Date(2026, 7, 3, 10, 0, 0, 0, time.UTC)
	usage := []store.UsageRow{{Model: "claude-opus-4-8", InputTokens: 4000, OutputTokens: 2000}}
	resp := h.agent(t, "POST", "/v1/report", "dev-alice", nil,
		usageSubmission(gen, "r", map[string]any{"usage.records.total": 6000, "economics.rating.score": 90.0}, usage, nil, nil))
	resp.Body.Close()
	if r, ok := devReportAt(t, h, "dev-alice", gen); !ok || len(r.Usage) != 1 {
		t.Fatalf("precondition: usage not collected (ok=%v)", ok)
	}

	auditBefore, _ := h.fx.Store.AuditEntries(ctx)

	// Revoke usage via the admin plane (forced opt-out).
	body, _ := json.Marshal(map[string]string{"dev_id": "dev-alice", "scope": "usage", "action": "revoke"})
	rv := h.admin(t, "POST", "/v1/consent", "Admin", "admin-1", nil, body)
	if rv.StatusCode != http.StatusOK {
		t.Fatalf("admin revoke = %d, want 200", rv.StatusCode)
	}
	rv.Body.Close()

	// Prior usage rows purged (CONSENT-005), and the economics field survives.
	r, ok := devReportAt(t, h, "dev-alice", gen)
	if !ok {
		t.Fatal("report row vanished entirely (only the usage scope should purge)")
	}
	if len(r.Usage) != 0 {
		t.Fatal("usage rows not purged on revoke")
	}
	if _, present := r.Fields["usage.records.total"]; present {
		t.Fatal("usage field not purged from report")
	}
	if _, present := r.Fields["economics.rating.score"]; !present {
		t.Fatal("economics field wrongly purged (only usage was revoked)")
	}

	// purge_completed_at PROOF recorded on the consent row.
	crow, found, _ := h.fx.Store.ConsentRow(ctx, "dev-alice", "usage")
	if !found || crow.Granted() {
		t.Fatal("usage consent still granted after revoke")
	}
	if crow.PurgeCompletedAt == nil {
		t.Fatal("purge_completed_at proof not recorded (CONSENT-005)")
	}

	// CONSENT-004: an in-flight/next report carrying usage is rejected for usage
	// while other scopes continue to ingest.
	gen2 := gen.Add(time.Hour)
	resp2 := h.agent(t, "POST", "/v1/report", "dev-alice", nil,
		usageSubmission(gen2, "r", map[string]any{"usage.records.total": 7, "economics.rating.score": 88.0},
			[]store.UsageRow{{Model: "claude-opus-4-8", InputTokens: 9}}, nil, nil))
	resp2.Body.Close()
	r2, _ := devReportAt(t, h, "dev-alice", gen2)
	if len(r2.Usage) != 0 {
		t.Fatal("usage ingested after revoke (in-flight rejection failed, CONSENT-004)")
	}
	if _, present := r2.Fields["economics.rating.score"]; !present {
		t.Fatal("economics ingest stopped after usage revoke (other scopes must continue)")
	}

	// A corresponding audit entry was recorded.
	auditAfter, _ := h.fx.Store.AuditEntries(ctx)
	if len(auditAfter) <= len(auditBefore) {
		t.Fatal("no audit entry recorded for the consent revoke (CONSENT-005)")
	}
	found = false
	for _, e := range auditAfter {
		if e.Action == "consent.revoke" && e.Target == "dev-alice/usage" {
			found = true
		}
	}
	if !found {
		t.Fatal("audit trail missing the consent.revoke entry")
	}
}

// ---- CONSENT-006: purging skills.content refcount-GCs orphaned blobs -------

func TestConsent_SkillsContentPurge_RefcountGC(t *testing.T) {
	h := newReportHarness(t)
	ctx := context.Background()

	// Two fresh devs both consent to skills.content and upload the SAME blob.
	blob := []byte("# skill: shared\nshared content bytes\n")
	sum := sha256.Sum256(blob)
	sha := hex.EncodeToString(sum[:])
	for _, id := range []string{"dev-x", "dev-y"} {
		if _, err := h.fx.Store.CreateDev(ctx, store.Dev{DevID: id, Status: "active"}); err != nil {
			t.Fatal(err)
		}
		if err := h.fx.Store.GrantConsent(ctx, id, store.ScopeSkillsContent); err != nil {
			t.Fatal(err)
		}
	}
	up1 := h.agent(t, "PUT", "/v1/skills/"+sha, "dev-x", nil, blob)
	if up1.StatusCode != http.StatusCreated {
		t.Fatalf("dev-x upload = %d, want 201", up1.StatusCode)
	}
	up1.Body.Close()
	up2 := h.agent(t, "PUT", "/v1/skills/"+sha, "dev-y", nil, blob) // dedupe path
	if up2.StatusCode != http.StatusNoContent {
		t.Fatalf("dev-y upload = %d, want 204 (CAS dedupe)", up2.StatusCode)
	}
	up2.Body.Close()

	if rc := h.fx.Store.BlobRefcount(sha); rc != 2 {
		t.Fatalf("refcount after two devs = %d, want 2", rc)
	}

	// dev-x purges skills.content → refcount 1, blob RETAINED.
	if _, err := h.fx.Store.RevokeConsent(ctx, "dev-x", store.ScopeSkillsContent, "dev:dev-x"); err != nil {
		t.Fatal(err)
	}
	if rc := h.fx.Store.BlobRefcount(sha); rc != 1 {
		t.Fatalf("refcount after one purge = %d, want 1", rc)
	}
	if has, _ := h.fx.Store.HasBlob(ctx, sha); !has {
		t.Fatal("blob GC'd while still referenced by dev-y (over-deletion)")
	}

	// dev-y purges → refcount 0, blob GC'd.
	if _, err := h.fx.Store.RevokeConsent(ctx, "dev-y", store.ScopeSkillsContent, "dev:dev-y"); err != nil {
		t.Fatal(err)
	}
	if rc := h.fx.Store.BlobRefcount(sha); rc != 0 {
		t.Fatalf("refcount after both purge = %d, want 0", rc)
	}
	if has, _ := h.fx.Store.HasBlob(ctx, sha); has {
		t.Fatal("orphaned blob not GC'd after last ref purged (CONSENT-006)")
	}
}

// ---- CONSENT-007: admin may revoke but never grant on a dev's behalf -------

func TestConsent_AdminRevokeOnly_NeverGrant(t *testing.T) {
	h := newReportHarness(t)

	// Admin grant-on-behalf → refused (4xx).
	grantBody, _ := json.Marshal(map[string]string{"dev_id": "dev-bob", "scope": "usage", "action": "grant"})
	g := h.admin(t, "POST", "/v1/consent", "Admin", "admin-1", nil, grantBody)
	if g.StatusCode < 400 || g.StatusCode >= 500 {
		t.Fatalf("admin grant = %d, want 4xx refusal (grant is dev-only)", g.StatusCode)
	}
	g.Body.Close()
	if granted, _ := h.fx.Store.HasConsent(context.Background(), "dev-bob", store.ScopeUsage); granted {
		t.Fatal("admin grant-on-behalf actually granted the scope (must be structurally impossible)")
	}

	// Admin revoke → success.
	revBody, _ := json.Marshal(map[string]string{"dev_id": "dev-bob", "scope": "economics", "action": "revoke"})
	rv := h.admin(t, "POST", "/v1/consent", "Admin", "admin-1", nil, revBody)
	if rv.StatusCode != http.StatusOK {
		t.Fatalf("admin revoke = %d, want 200", rv.StatusCode)
	}
	rv.Body.Close()
	if granted, _ := h.fx.Store.HasConsent(context.Background(), "dev-bob", store.ScopeEconomics); granted {
		t.Fatal("admin revoke did not take effect")
	}
}

// ---- CONSENT-008: personal-account gate is observe-only, surfaced ----------

func TestConsent_PersonalAuthGate_ObserveOnly(t *testing.T) {
	h := newReportHarness(t)
	gen := time.Date(2026, 7, 3, 11, 0, 0, 0, time.UTC)

	// A report where sensitive work ran on personal oauth carries the compliance
	// code; the server ingests it and surfaces it via the inventory read.
	body := usageSubmission(gen, "r", map[string]any{"inventory.system.os": "darwin"}, nil,
		[]string{"sensitive-work-on-personal-auth", "totally-unknown-code"}, nil)
	resp := h.agent(t, "POST", "/v1/report", "dev-alice", nil, body)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("ingest = %d, want 204", resp.StatusCode)
	}
	resp.Body.Close()

	inv := respMap(t, h.admin(t, "GET", "/v1/inventory/dev-alice", "Admin", "admin-1", nil, nil))
	codes := toStrings(inv["compliance"])
	seen := false
	for _, c := range codes {
		if c == "sensitive-work-on-personal-auth" {
			seen = true
		}
		if c == "totally-unknown-code" {
			t.Fatal("an unrecognized compliance code leaked through (must be dropped)")
		}
	}
	if !seen {
		t.Fatalf("sensitive-work-on-personal-auth not surfaced; got %v", codes)
	}
}
