package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"tokenomics/internal/server"
	"tokenomics/internal/sign"
	"tokenomics/internal/store"
	"tokenomics/internal/wire"
)

// auditHarness wires a server with the fixture's online SUB-KEY signer (for the
// verified-rollback re-sign) and an in-memory message store (for the auditor
// chat-body carve-out).
type auditHarness struct {
	ts   *httptest.Server
	srv  *server.Server
	fx   *store.Fixture
	msgs *store.MessageDB
}

func newAuditHarness(t *testing.T) *auditHarness {
	t.Helper()
	fx, err := store.Seed()
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	subKeyID, subKeyPriv := fx.SubKeySigner()
	signer, err := sign.NewSubKeySigner(subKeyID, subKeyPriv)
	if err != nil {
		t.Fatalf("signer: %v", err)
	}
	msgs, err := store.OpenMessageDB(":memory:", bytes.Repeat([]byte{0x7f}, 32))
	if err != nil {
		t.Fatalf("open messages: %v", err)
	}
	t.Cleanup(func() { msgs.Close() })
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := server.New(server.Config{
		Store: fx.Store, Auth: server.HeaderAuth, Logger: quiet,
		Signer: signer, Messages: msgs,
	})
	ts := httptest.NewUnstartedServer(srv)
	ts.EnableHTTP2 = true
	ts.StartTLS()
	t.Cleanup(ts.Close)
	return &auditHarness{ts: ts, srv: srv, fx: fx, msgs: msgs}
}

func (h *auditHarness) req(t *testing.T, method, path, role, sub string, body []byte) *http.Response {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	r, err := http.NewRequest(method, h.ts.URL+path, rdr)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if role != "" {
		r.Header.Set("X-Dev-Role", role)
		r.Header.Set("X-Dev-Sub", sub)
	}
	resp, err := h.ts.Client().Do(r)
	if err != nil {
		t.Fatalf("do %s %s: %v", method, path, err)
	}
	return resp
}

// getAudit fetches GET /v1/audit as an Admin and returns the entries.
func (h *auditHarness) getAudit(t *testing.T) []auditRow {
	t.Helper()
	resp := h.req(t, "GET", "/v1/audit", "Admin", "admin-1", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("GET /v1/audit = %d", resp.StatusCode)
	}
	var out struct {
		Audit []auditRow `json:"audit"`
		Count int        `json:"count"`
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode audit: %v", err)
	}
	return out.Audit
}

type auditRow struct {
	Seq       int64  `json:"seq"`
	Actor     string `json:"actor"`
	Role      string `json:"role"`
	Action    string `json:"action"`
	Target    string `json:"target"`
	PrevHash  string `json:"prev_hash"`
	EntryHash string `json:"entry_hash"`
}

// VAL-AUDIT-002: every admin mutation appends an audit entry with actor/role/
// action/target; GET /v1/audit returns one per mutation. Also proves the append
// is off the hot read path and fast (<5ms).
func TestAudit_MutationsAppendEntries(t *testing.T) {
	h := newAuditHarness(t)

	// (1) a config-rev create (suggestion accept writes an org-config draft rev).
	if resp := h.req(t, "POST", "/v1/suggestions/sug-1/accept", "Admin", "admin-1", nil); resp.StatusCode != 201 {
		t.Fatalf("accept = %d, want 201", resp.StatusCode)
	}
	// (2) an assignment deploy (PUT org default → pending four-eyes op; still an
	// admin mutation that must be audited).
	rev := firstRevOf(t, h, "cfg-baseline")
	body, _ := json.Marshal(map[string]string{"rev": rev})
	if resp := h.req(t, "PUT", "/v1/configs/cfg-baseline/default", "Admin", "admin-1", body); resp.StatusCode != 202 {
		t.Fatalf("set default = %d, want 202", resp.StatusCode)
	}

	entries := h.getAudit(t)
	if len(entries) < 2 {
		t.Fatalf("audit entries = %d, want ≥2 (one per mutation)", len(entries))
	}
	// Each entry carries actor + role + action + target.
	sawAccept, sawDeploy := false, false
	for _, e := range entries {
		if e.Actor != "admin-1" {
			t.Fatalf("entry actor = %q, want admin-1", e.Actor)
		}
		if e.Role != "Admin" {
			t.Fatalf("entry role = %q, want Admin", e.Role)
		}
		if e.EntryHash == "" {
			t.Fatal("entry missing entry_hash (not hash-chained)")
		}
		if strings.Contains(e.Action, "/v1/suggestions/sug-1/accept") {
			sawAccept = true
		}
		if strings.Contains(e.Action, "/v1/configs/cfg-baseline/default") && e.Target != "" {
			sawDeploy = true
		}
	}
	if !sawAccept || !sawDeploy {
		t.Fatalf("missing an audit entry: accept=%v deploy=%v", sawAccept, sawDeploy)
	}

	// A read (GET) must NOT be audited — audit is off the hot read path.
	before := len(h.getAudit(t))
	h.req(t, "GET", "/v1/configs", "Admin", "admin-1", nil).Body.Close()
	if after := len(h.getAudit(t)); after != before {
		t.Fatalf("a GET added an audit entry (%d→%d): reads must not be audited", before, after)
	}

	// Append is fast (<5ms/op) — a single in-memory hash off the hot path.
	start := time.Now()
	const N = 500
	for i := 0; i < N; i++ {
		if _, err := h.fx.Store.AppendAudit(context.Background(), "a", "Admin", "x", "y", nil); err != nil {
			t.Fatalf("append: %v", err)
		}
	}
	if per := time.Since(start) / N; per > 5*time.Millisecond {
		t.Fatalf("audit append = %v/op, want <5ms", per)
	}
}

// VAL-AUDIT-001: the audit log is tamper-evident. An untampered chain verifies
// clean; mutating a stored row's detail breaks the chain and ?verify reports it.
func TestAudit_TamperEvidentOverHTTP(t *testing.T) {
	h := newAuditHarness(t)
	// Generate a few audited mutations.
	h.req(t, "POST", "/v1/suggestions/sug-1/accept", "Admin", "admin-1", nil).Body.Close()
	h.req(t, "POST", "/v1/suggestions/sug-2/reject", "Admin", "admin-1", nil).Body.Close()

	// Clean chain verifies.
	verify := func() (bool, int) {
		resp := h.req(t, "GET", "/v1/audit?verify=1", "Auditor", "aud-1", nil)
		if resp.StatusCode != 200 {
			t.Fatalf("verify = %d", resp.StatusCode)
		}
		var v struct {
			OK       bool `json:"ok"`
			BrokenAt int  `json:"broken_at"`
		}
		defer resp.Body.Close()
		json.NewDecoder(resp.Body).Decode(&v)
		return v.OK, v.BrokenAt
	}
	if ok, _ := verify(); !ok {
		t.Fatal("clean audit chain reported tampered")
	}

	// Tamper: mutate a stored row's detail directly in the store (a DB edit).
	h.fx.Store.MutateAuditForTest(0, map[string]string{"injected": "true"})
	ok, at := verify()
	if ok {
		t.Fatal("tampered audit chain verified clean over HTTP")
	}
	if at != 0 {
		t.Fatalf("break reported at %d, want 0", at)
	}
}

// VAL-AUDIT-003: a read-only auditor cannot read chat message bodies — a thread
// read returns metadata only, while a full Admin sees the body.
func TestAudit_AuditorNoChatBody(t *testing.T) {
	h := newAuditHarness(t)
	const sentinel = "TOP-SECRET-CHAT-SENTINEL-42"
	if _, err := h.msgs.Append(context.Background(), wire.Message{
		ThreadID: store.ThreadAdmin("dev-alice"), From: "admin", Kind: "chat",
		Body: []byte(sentinel), ClientUUID: "u-1",
	}); err != nil {
		t.Fatalf("append message: %v", err)
	}
	path := "/v1/threads/" + store.ThreadAdmin("dev-alice")

	// Admin sees the body.
	adminBody := readAllBody(t, h.req(t, "GET", path, "Admin", "admin-1", nil))
	if !strings.Contains(adminBody, sentinel) {
		t.Fatalf("admin thread read missing the sentinel body: %s", adminBody)
	}

	// Auditor gets metadata ONLY — the body is filtered server-side.
	audResp := h.req(t, "GET", path, "Auditor", "aud-1", nil)
	if audResp.StatusCode != 200 {
		t.Fatalf("auditor thread read = %d", audResp.StatusCode)
	}
	audBody := readAllBody(t, audResp)
	if strings.Contains(audBody, sentinel) {
		t.Fatalf("AUDITOR saw a chat body — carve-out breached: %s", audBody)
	}
	// Metadata is still present (seq/from/kind) — proves it's a filter, not a 403.
	if !strings.Contains(audBody, `"from":"admin"`) || !strings.Contains(audBody, `"body_redacted":true`) {
		t.Fatalf("auditor thread read missing metadata/redaction flag: %s", audBody)
	}
}

// VAL-AUDIT-005: a read-only auditor sees aggregate/compliance data only — raw
// per-dev PII (usage rows, hostname) is filtered out, while an Admin sees it.
func TestAudit_AuditorNoRawPII(t *testing.T) {
	h := newAuditHarness(t)

	inv := func(role string) map[string]any {
		resp := h.req(t, "GET", "/v1/inventory/dev-bob", role, "who-1", nil)
		if resp.StatusCode != 200 {
			t.Fatalf("%s inventory = %d", role, resp.StatusCode)
		}
		var out struct {
			Fields map[string]any `json:"fields"`
		}
		defer resp.Body.Close()
		json.NewDecoder(resp.Body).Decode(&out)
		return out.Fields
	}

	// Admin: hostname present (bob consented to inventory).
	adminFields := inv("Admin")
	if adminFields["inventory.hostname"] != "bob-box" {
		t.Fatalf("admin inventory hostname = %v, want bob-box", adminFields["inventory.hostname"])
	}

	// Auditor: hostname filtered out; any usage.* filtered out; economics (aggregate)
	// still present.
	audFields := inv("Auditor")
	if _, present := audFields["inventory.hostname"]; present {
		t.Fatal("AUDITOR saw the raw hostname — PII carve-out breached")
	}
	for k := range audFields {
		if strings.HasPrefix(k, "usage.") {
			t.Fatalf("AUDITOR saw a raw usage row %q — PII carve-out breached", k)
		}
	}
	if audFields["economics.rating.score"] == nil {
		t.Fatal("auditor should still see aggregate economics data")
	}
}

// VAL-SIGN-004: a verified rollback re-assigns a prior immutable rev, bumps
// DesiredState.Version monotonically, re-signs the unit (verifies), and is audited.
func TestSign_VerifiedRollback(t *testing.T) {
	h := newAuditHarness(t)
	ctx := context.Background()

	// The seeded deploy uses cfg-baseline's SECOND rev. Roll back to the FIRST
	// (prior) rev.
	cfg, _ := h.fx.Store.Config(ctx, "cfg-baseline")
	if len(cfg.Revs) < 2 {
		t.Fatalf("cfg-baseline has %d revs, want ≥2", len(cfg.Revs))
	}
	priorRev := cfg.Revs[0].Rev

	before, _, err := h.fx.Store.Desired(ctx, "dev-alice")
	if err != nil {
		t.Fatalf("desired before: %v", err)
	}

	body, _ := json.Marshal(map[string]string{"rev": priorRev})
	resp := h.req(t, "POST", "/v1/configs/cfg-baseline/rollback", "Admin", "admin-1", body)
	if resp.StatusCode != 200 {
		t.Fatalf("rollback = %d, want 200 (%s)", resp.StatusCode, readAllBody(t, resp))
	}
	resp.Body.Close()

	// The new assignment references the prior rev's content hash.
	after, _, err := h.fx.Store.Desired(ctx, "dev-alice")
	if err != nil {
		t.Fatalf("desired after: %v", err)
	}
	if after.Rev != priorRev {
		t.Fatalf("rolled-back rev = %q, want %q", after.Rev, priorRev)
	}
	// Version increments monotonically forward (no downgrade).
	if after.Version != before.Version+1 {
		t.Fatalf("version = %d, want %d (monotonic +1)", after.Version, before.Version+1)
	}
	// The re-signed unit verifies against the online sub-key.
	if err := after.Verify(h.fx.SubKeyPub); err != nil {
		t.Fatalf("rolled-back unit does not verify: %v", err)
	}
	// The rollback is audited.
	sawRollback := false
	for _, e := range h.getAudit(t) {
		if strings.Contains(e.Action, "rollback") && e.Actor == "admin-1" {
			sawRollback = true
		}
	}
	if !sawRollback {
		t.Fatal("rollback was not recorded in the audit log")
	}
}

// ---- helpers ---------------------------------------------------------------

func readAllBody(t *testing.T, resp *http.Response) string {
	t.Helper()
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

func firstRevOf(t *testing.T, h *auditHarness, configID string) string {
	t.Helper()
	cfg, err := h.fx.Store.Config(context.Background(), configID)
	if err != nil || len(cfg.Revs) == 0 {
		t.Fatalf("config %s revs: %v", configID, err)
	}
	return cfg.Revs[0].Rev
}
