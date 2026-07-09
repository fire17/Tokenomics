package server_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"tokenomics/internal/server"
	"tokenomics/internal/store"
	"tokenomics/internal/wire"
)

// ---- harness ---------------------------------------------------------------

type harness struct {
	ts  *httptest.Server
	srv *server.Server
	fx  *store.Fixture
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	fx, err := store.Seed()
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := server.New(server.Config{Store: fx.Store, Auth: server.HeaderAuth, Logger: quiet})
	ts := httptest.NewUnstartedServer(srv)
	ts.EnableHTTP2 = true
	ts.StartTLS()
	t.Cleanup(ts.Close)
	return &harness{ts: ts, srv: srv, fx: fx}
}

// req issues an authenticated request as (role, sub). Empty role → anonymous.
func (h *harness) req(t *testing.T, method, path, role, sub string, body []byte) *http.Response {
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

func decodeBody(t *testing.T, resp *http.Response, v any) {
	t.Helper()
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		t.Fatalf("decode body: %v", err)
	}
}

func readAll(t *testing.T, resp *http.Response) []byte {
	t.Helper()
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return b
}

// ---- VAL-SRV-002: healthz unauth, leaks nothing ----------------------------

func TestHealthz_UnauthAndNoLeak(t *testing.T) {
	h := newHarness(t)
	resp := h.req(t, "GET", "/v1/healthz", "", "", nil) // no auth
	if resp.StatusCode != 200 {
		t.Fatalf("healthz status = %d, want 200", resp.StatusCode)
	}
	body := readAll(t, resp)
	var hb struct {
		Status string `json:"status"`
		Ready  bool   `json:"ready"`
	}
	if err := json.Unmarshal(body, &hb); err != nil {
		t.Fatalf("healthz body not json: %v (%s)", err, body)
	}
	if hb.Status != "ok" || !hb.Ready {
		t.Fatalf("healthz body = %s, want ok/ready", body)
	}
	// The full body + headers must not leak anything exploitable.
	hay := strings.ToLower(string(body))
	for k, vs := range resp.Header {
		hay += " " + strings.ToLower(k) + ":" + strings.ToLower(strings.Join(vs, ","))
	}
	leakRe := regexp.MustCompile(`(?i)(sk-|secret|api[_-]?key|token|dev-|password|bearer|private)`)
	if leakRe.MatchString(hay) {
		t.Fatalf("healthz leaked a sensitive pattern: %q", hay)
	}
	// It must NOT expose an exploitable server version.
	if strings.Contains(hay, "go1.") || strings.Contains(hay, "version") {
		t.Fatalf("healthz exposed version internals: %q", hay)
	}
}

// ---- VAL-SRV-003: SSE fleet events resume + inbox over HTTP/2 ---------------

func TestFleetEvents_SSE_MonotonicResumeInbox(t *testing.T) {
	h := newHarness(t)

	// Trigger a fleet-tile update and an admin-directed inbox message.
	id1 := h.srv.PublishFleetEvent(context.Background(), server.EventFleetTile, map[string]any{"tile": "fleet", "n": 500})
	id2 := h.srv.PublishFleetEvent(context.Background(), server.EventInbox, wire.InboxEvent{Since: 7})
	if id2 <= id1 {
		t.Fatalf("event ids not monotonic: %d, %d", id1, id2)
	}

	// First connection (no Last-Event-ID): both events replay, HTTP/2.
	frames, proto := h.stream(t, "", 2)
	if proto != 2 {
		t.Fatalf("SSE not over HTTP/2: ProtoMajor=%d", proto)
	}
	if len(frames) != 2 {
		t.Fatalf("want 2 frames, got %d", len(frames))
	}
	if frames[0].Event != server.EventFleetTile || frames[1].Event != server.EventInbox {
		t.Fatalf("event names = %q,%q; want fleet-tile,inbox", frames[0].Event, frames[1].Event)
	}
	fid0, _ := wire.ParseEventID(frames[0].ID)
	fid1, _ := wire.ParseEventID(frames[1].ID)
	if fid0 >= fid1 {
		t.Fatalf("frame ids not monotonic: %d, %d", fid0, fid1)
	}
	// The inbox event carries an InboxEvent payload (RES-16).
	var ie wire.InboxEvent
	if err := json.Unmarshal(frames[1].Data, &ie); err != nil || ie.Since != 7 {
		t.Fatalf("inbox payload = %s (err %v), want since=7", frames[1].Data, err)
	}

	// Reconnect with Last-Event-ID = first id → gapless resume of ONLY id2.
	resume, _ := h.stream(t, frames[0].ID, 1)
	if len(resume) != 1 {
		t.Fatalf("resume: want 1 frame, got %d", len(resume))
	}
	rid, _ := wire.ParseEventID(resume[0].ID)
	if rid != fid1 {
		t.Fatalf("resume id = %d, want %d (gapless, no dup of %d)", rid, fid1, fid0)
	}
}

// TestFleetEvents_LiveDelivery proves live streaming (not just replay).
func TestFleetEvents_LiveDelivery(t *testing.T) {
	h := newHarness(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r, _ := http.NewRequestWithContext(ctx, "GET", h.ts.URL+"/v1/fleet/events", nil)
	r.Header.Set("X-Dev-Role", "Admin")
	r.Header.Set("X-Dev-Sub", "admin-1")
	resp, err := h.ts.Client().Do(r)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	frameCh := make(chan wire.SSEFrame, 4)
	go readFrames(resp.Body, frameCh)
	// Give the subscription a moment to register, then publish live.
	time.Sleep(50 * time.Millisecond)
	h.srv.PublishFleetEvent(context.Background(), server.EventRollout, map[string]any{"wave": 1})
	select {
	case f := <-frameCh:
		if f.Event != server.EventRollout {
			t.Fatalf("live event = %q, want rollout", f.Event)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for live SSE event")
	}
}

// stream opens an SSE connection (Admin), reads n frames, and returns them plus
// the negotiated HTTP protocol major version.
func (h *harness) stream(t *testing.T, lastEventID string, n int) ([]wire.SSEFrame, int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	path := "/v1/fleet/events"
	if lastEventID != "" {
		path += "?last_event_id=" + lastEventID
	}
	r, _ := http.NewRequestWithContext(ctx, "GET", h.ts.URL+path, nil)
	r.Header.Set("X-Dev-Role", "Admin")
	r.Header.Set("X-Dev-Sub", "admin-1")
	resp, err := h.ts.Client().Do(r)
	if err != nil {
		cancel()
		t.Fatalf("stream connect: %v", err)
	}
	proto := resp.ProtoMajor
	frameCh := make(chan wire.SSEFrame, n+2)
	go readFrames(resp.Body, frameCh)
	var out []wire.SSEFrame
	for len(out) < n {
		select {
		case f := <-frameCh:
			out = append(out, f)
		case <-time.After(4 * time.Second):
			resp.Body.Close()
			cancel()
			t.Fatalf("timed out after %d/%d frames", len(out), n)
		}
	}
	resp.Body.Close()
	cancel()
	return out, proto
}

// readFrames parses SSE event blocks (blank-line separated) and sends each parsed
// frame on ch until the body closes.
func readFrames(body io.Reader, ch chan<- wire.SSEFrame) {
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	var block []string
	flush := func() {
		if len(block) == 0 {
			return
		}
		raw := strings.Join(block, "\n") + "\n\n"
		ch <- wire.DecodeSSEFrame([]byte(raw))
		block = nil
	}
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			flush()
			continue
		}
		block = append(block, line)
	}
	flush()
}

// ---- VAL-SRV-004: dev skills roster under skills.list consent ---------------

func TestDevSkills_RosterConsentGated(t *testing.T) {
	h := newHarness(t)

	// alice: skills.list consented → roster present, no content.
	resp := h.req(t, "GET", "/v1/devs/dev-alice/skills", "Admin", "admin-1", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("alice skills status = %d", resp.StatusCode)
	}
	var out struct {
		DevID  string `json:"dev_id"`
		Skills []struct {
			Name    string `json:"name"`
			SHA256  string `json:"sha256"`
			Harness string `json:"harness"`
			SeenAt  string `json:"seen_at"`
		} `json:"skills"`
	}
	decodeBody(t, resp, &out)
	if len(out.Skills) < 2 {
		t.Fatalf("alice roster = %d entries, want ≥2", len(out.Skills))
	}
	for _, s := range out.Skills {
		if s.Name == "" || s.SHA256 == "" || s.Harness == "" || s.SeenAt == "" {
			t.Fatalf("roster entry missing field: %+v", s)
		}
	}
	// No blob content leaks in the roster JSON.
	raw, _ := json.Marshal(out)
	if bytes.Contains(raw, []byte("Use fewer tokens")) {
		t.Fatal("roster leaked blob content")
	}

	// bob: NO skills.list consent → empty roster.
	resp = h.req(t, "GET", "/v1/devs/dev-bob/skills", "Admin", "admin-1", nil)
	var bobOut struct {
		Skills []any `json:"skills"`
	}
	decodeBody(t, resp, &bobOut)
	if len(bobOut.Skills) != 0 {
		t.Fatalf("bob (no skills.list consent) roster = %d, want 0", len(bobOut.Skills))
	}
}

// ---- VAL-SRV-005: skill content under skills.content consent ---------------

func TestSkillContent_ConsentAndBytes(t *testing.T) {
	h := newHarness(t)

	// alice fully consented → content decrypts to the exact plaintext.
	resp := h.req(t, "GET", "/v1/skills/"+h.fx.SkillSHA, "Admin", "admin-1", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("skill content status = %d, want 200", resp.StatusCode)
	}
	got := readAll(t, resp)
	if !bytes.Equal(got, h.fx.SkillPlain) {
		t.Fatalf("skill content = %q, want %q", got, h.fx.SkillPlain)
	}
	// Served as text, never as an executable type.
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Fatalf("content-type = %q, want text/plain", ct)
	}

	// carol's compaction blob: carol has skills.list but NOT skills.content → 403.
	carolSHA := sha256hex([]byte("# skill: compaction\n"))
	resp = h.req(t, "GET", "/v1/skills/"+carolSHA, "Admin", "admin-1", nil)
	if resp.StatusCode != 403 {
		t.Fatalf("non-consented blob status = %d, want 403", resp.StatusCode)
	}

	// A non-capable caller (Viewer lacks CapReadSkillContent) → 403.
	resp = h.req(t, "GET", "/v1/skills/"+h.fx.SkillSHA, "Viewer", "viewer-1", nil)
	if resp.StatusCode != 403 {
		t.Fatalf("viewer status = %d, want 403", resp.StatusCode)
	}
}

// ---- VAL-SRV-006: Auditor cannot read skill content ------------------------

func TestSkillContent_AuditorDenied(t *testing.T) {
	h := newHarness(t)
	// Auditor: denied (server-side authz carve-out).
	resp := h.req(t, "GET", "/v1/skills/"+h.fx.SkillSHA, "Auditor", "aud-1", nil)
	if resp.StatusCode != 403 {
		t.Fatalf("auditor skill content = %d, want 403", resp.StatusCode)
	}
	// Same request under Admin capability succeeds → proves it's an authz decision.
	resp = h.req(t, "GET", "/v1/skills/"+h.fx.SkillSHA, "Admin", "admin-1", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("admin skill content = %d, want 200", resp.StatusCode)
	}
}

// ---- VAL-SRV-007: suggestion accept writes org-config-draft; reject none ----

func TestSuggestion_AcceptWritesDraft_RejectNone(t *testing.T) {
	h := newHarness(t)

	// accept sug-1 → 201 + a draft rev.
	resp := h.req(t, "POST", "/v1/suggestions/sug-1/accept", "Admin", "admin-1", nil)
	if resp.StatusCode != 201 {
		t.Fatalf("accept status = %d, want 201", resp.StatusCode)
	}
	var acc struct {
		Draft store.ConfigRev `json:"draft"`
	}
	decodeBody(t, resp, &acc)
	if acc.Draft.Rec == nil || acc.Draft.Rec.ID != "auto-compaction" {
		t.Fatalf("draft rec = %+v, want auto-compaction", acc.Draft.Rec)
	}
	if !acc.Draft.Draft {
		t.Fatal("accepted rev not flagged as draft")
	}

	// Readable via the configs surface.
	cfgs := h.listConfigs(t)
	if !hasDraftRec(cfgs, "auto-compaction") {
		t.Fatal("accepted draft not visible on configs surface")
	}

	// reject sug-2 → no draft created, suggestion marked rejected.
	resp = h.req(t, "POST", "/v1/suggestions/sug-2/reject", "Admin", "admin-1", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("reject status = %d, want 200", resp.StatusCode)
	}
	cfgs = h.listConfigs(t)
	if hasDraftRec(cfgs, "codex-bulk") {
		t.Fatal("reject wrongly created a draft")
	}
}

// ---- VAL-SRV-008: PUT org default under four-eyes --------------------------

func TestOrgDefault_SetFourEyes(t *testing.T) {
	h := newHarness(t)
	rev := h.firstRev(t, "cfg-baseline")

	// Single approver PUT → pending, NOT yet effective.
	apprID := h.setDefault(t, "cfg-baseline", rev, "admin-1")
	if cid, r, ok := h.orgDefault(t); ok {
		t.Fatalf("org default already set to %s/%s after one approver (should be pending)", cid, r)
	}

	// Distinct second approver → becomes effective, exactly one org default.
	resp := h.req(t, "POST", "/v1/approvals/"+apprID+"/approve", "Approver", "appr-2", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("co-sign status = %d, want 200", resp.StatusCode)
	}
	cid, r, ok := h.orgDefault(t)
	if !ok || cid != "cfg-baseline" || r != rev {
		t.Fatalf("org default = %s/%s ok=%v, want cfg-baseline/%s", cid, r, ok, rev)
	}
	if n := h.countOrgDefaults(t); n != 1 {
		t.Fatalf("org default count = %d, want exactly 1", n)
	}
}

// ---- VAL-SRV-009: DELETE singleton org default -----------------------------

func TestOrgDefault_ClearSingleton(t *testing.T) {
	h := newHarness(t)
	rev := h.firstRev(t, "cfg-baseline")
	apprID := h.setDefault(t, "cfg-baseline", rev, "admin-1")
	h.req(t, "POST", "/v1/approvals/"+apprID+"/approve", "Approver", "appr-2", nil).Body.Close()
	if _, _, ok := h.orgDefault(t); !ok {
		t.Fatal("precondition: org default should be set")
	}

	// Clear via the SINGLETON path, four-eyes.
	resp := h.req(t, "DELETE", "/v1/configs/default", "Admin", "admin-1", nil)
	if resp.StatusCode != 202 {
		t.Fatalf("clear status = %d, want 202 pending", resp.StatusCode)
	}
	var pend struct {
		ApprovalID string `json:"approval_id"`
	}
	decodeBody(t, resp, &pend)
	h.req(t, "POST", "/v1/approvals/"+pend.ApprovalID+"/approve", "Approver", "appr-2", nil).Body.Close()
	if n := h.countOrgDefaults(t); n != 0 {
		t.Fatalf("org default count after clear = %d, want 0", n)
	}

	// The rev-scoped DELETE shape is NOT routed (singleton path is canonical).
	resp = h.req(t, "DELETE", "/v1/configs/cfg-baseline/default", "Admin", "admin-1", nil)
	if resp.StatusCode != 404 {
		t.Fatalf("rev-scoped DELETE status = %d, want 404", resp.StatusCode)
	}
}

// ---- VAL-SRV-010: approvals queue + self-approval refused ------------------

func TestApprovals_QueueAndSelfApproveRefused(t *testing.T) {
	h := newHarness(t)
	rev := h.firstRev(t, "cfg-baseline")
	apprID := h.setDefault(t, "cfg-baseline", rev, "admin-1")

	// The op is listed in the four-eyes queue.
	if !h.approvalListed(t, apprID) {
		t.Fatal("pending op not in GET /v1/approvals")
	}

	// The initiator's own approve is refused.
	resp := h.req(t, "POST", "/v1/approvals/"+apprID+"/approve", "Admin", "admin-1", nil)
	if resp.StatusCode != 403 {
		t.Fatalf("self-approve status = %d, want 403", resp.StatusCode)
	}

	// A distinct approver moves it out of the queue and applies the op.
	resp = h.req(t, "POST", "/v1/approvals/"+apprID+"/approve", "Approver", "appr-2", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("distinct approve status = %d, want 200", resp.StatusCode)
	}
	if h.approvalListed(t, apprID) {
		t.Fatal("approved op still in queue")
	}
	if _, _, ok := h.orgDefault(t); !ok {
		t.Fatal("underlying op did not take effect after co-sign")
	}
}

// ---- VAL-SRV-011: version histogram + ETag + p99 ---------------------------

func TestFleetVersions_HistogramETagP99(t *testing.T) {
	h := newHarness(t)
	resp := h.req(t, "GET", "/v1/fleet/versions", "Admin", "admin-1", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("versions status = %d", resp.StatusCode)
	}
	etag := resp.Header.Get("ETag")
	if etag == "" {
		t.Fatal("missing ETag")
	}
	var hist store.VersionHistogram
	decodeBody(t, resp, &hist)
	sum := 0
	for _, b := range hist.Buckets {
		sum += b.Count
	}
	if sum != hist.Total || hist.Total != 5 {
		t.Fatalf("bucket sum = %d, total = %d, want 5/5", sum, hist.Total)
	}
	// Seeded distribution: 1.4.0/0.1.13 ×2, 1.3.0/0.1.12 ×2, 1.2.0/0.1.10 ×1.
	want := map[string]int{"1.4.0|0.1.13": 2, "1.3.0|0.1.12": 2, "1.2.0|0.1.10": 1}
	for _, b := range hist.Buckets {
		if want[b.AgentVer+"|"+b.CLIVer] != b.Count {
			t.Fatalf("bucket %s/%s = %d, want %d", b.AgentVer, b.CLIVer, b.Count, want[b.AgentVer+"|"+b.CLIVer])
		}
	}

	// If-None-Match → 304.
	r, _ := http.NewRequest("GET", h.ts.URL+"/v1/fleet/versions", nil)
	r.Header.Set("X-Dev-Role", "Admin")
	r.Header.Set("X-Dev-Sub", "admin-1")
	r.Header.Set("If-None-Match", etag)
	resp2, err := h.ts.Client().Do(r)
	if err != nil {
		t.Fatalf("cond get: %v", err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != 304 {
		t.Fatalf("conditional GET = %d, want 304", resp2.StatusCode)
	}

	// p99 < 50ms over 200 requests (aggregation is off the hot path).
	const N = 200
	durs := make([]time.Duration, N)
	for i := 0; i < N; i++ {
		start := time.Now()
		rr := h.req(t, "GET", "/v1/fleet/versions", "Admin", "admin-1", nil)
		rr.Body.Close()
		durs[i] = time.Since(start)
	}
	sort.Slice(durs, func(i, j int) bool { return durs[i] < durs[j] })
	p99 := durs[int(float64(N)*0.99)]
	if p99 > 50*time.Millisecond {
		t.Fatalf("p99 = %v, want < 50ms", p99)
	}
}

// ---- VAL-SRV-012: inventory ReportFields-bounded + consent-scoped ----------

func TestInventory_ReportFieldsBounded(t *testing.T) {
	h := newHarness(t)
	resp := h.req(t, "GET", "/v1/inventory/dev-bob", "Admin", "admin-1", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("inventory status = %d", resp.StatusCode)
	}
	var inv struct {
		DevID  string         `json:"dev_id"`
		Scopes []string       `json:"scopes"`
		Fields map[string]any `json:"fields"`
	}
	decodeBody(t, resp, &inv)

	granted := map[string]bool{"inventory": true, "economics": true} // bob's consent
	for k := range inv.Fields {
		scope, ok := wire.FieldScope(k)
		if !ok {
			t.Fatalf("field %q not in the ReportFields allowlist", k)
		}
		if !granted[scope] {
			t.Fatalf("field %q is in an unconsented scope %q", k, scope)
		}
		if strings.Contains(k, "path") || strings.HasPrefix(k, "secret") {
			t.Fatalf("NEVER-tier field surfaced: %q", k)
		}
	}
	// usage.* (not consented) and the planted secret must be absent.
	for _, banned := range []string{"usage.records.total", "usage.daily_series", "secret.api_key"} {
		if _, present := inv.Fields[banned]; present {
			t.Fatalf("field %q must not be surfaced", banned)
		}
	}
	// inventory.hostname is present (bob has inventory consent).
	if inv.Fields["inventory.hostname"] != "bob-box" {
		t.Fatalf("hostname = %v, want bob-box (inventory-consented)", inv.Fields["inventory.hostname"])
	}
	// economics fields ARE surfaced (bob consented).
	if inv.Fields["economics.rating.score"] == nil {
		t.Fatal("expected consented economics field to be present")
	}
}

// ---- VAL-SRV-013: signed release pointer -----------------------------------

func TestReleases_SignedPointerVerifies(t *testing.T) {
	h := newHarness(t)
	resp := h.req(t, "GET", "/v1/releases/1.5.0", "Viewer", "viewer-1", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("release status = %d", resp.StatusCode)
	}
	shaHdr := resp.Header.Get("X-Release-SHA256")
	sigHdr := resp.Header.Get("X-Release-Sig")
	ringHdr := resp.Header.Get("X-Release-Ring")
	if shaHdr == "" || sigHdr == "" || ringHdr == "" {
		t.Fatalf("missing release headers: sha=%q sig=%q ring=%q", shaHdr, sigHdr, ringHdr)
	}
	sig, err := base64.StdEncoding.DecodeString(sigHdr)
	if err != nil {
		t.Fatalf("sig not base64: %v", err)
	}
	msg := store.ReleaseSigMessage("1.5.0", shaHdr, ringHdr)
	if !ed25519.Verify(h.fx.RootPub, msg, sig) {
		t.Fatal("release signature does not verify against the pinned ROOT key")
	}
	// A forged sig (server holds only online sub-key) must NOT verify.
	bad := make([]byte, len(sig))
	copy(bad, sig)
	bad[0] ^= 0xff
	if ed25519.Verify(h.fx.RootPub, msg, bad) {
		t.Fatal("a tampered signature verified — ROOT anchor broken")
	}
	// Unknown version → 404.
	resp = h.req(t, "GET", "/v1/releases/9.9.9", "Viewer", "viewer-1", nil)
	if resp.StatusCode != 404 {
		t.Fatalf("unknown release = %d, want 404", resp.StatusCode)
	}
}

// ---- middleware: 404 / 405 / 413 / 401 (assignment evidence) ---------------

func TestRouting_404_405(t *testing.T) {
	h := newHarness(t)
	// Unknown path → 404.
	resp := h.req(t, "GET", "/v1/does-not-exist", "Admin", "admin-1", nil)
	if resp.StatusCode != 404 {
		t.Fatalf("unknown path = %d, want 404", resp.StatusCode)
	}
	resp.Body.Close()
	// Known path, wrong method → 405.
	resp = h.req(t, "POST", "/v1/healthz", "", "", nil)
	if resp.StatusCode != 405 {
		t.Fatalf("wrong method = %d, want 405", resp.StatusCode)
	}
	resp.Body.Close()
}

func TestBodyCap_413(t *testing.T) {
	h := newHarness(t)
	big := bytes.Repeat([]byte("x"), 300*1024) // > 256KB report ceiling
	resp := h.req(t, "POST", "/v1/suggestions/sug-1/accept", "Admin", "admin-1", big)
	if resp.StatusCode != 413 {
		t.Fatalf("oversized body = %d, want 413", resp.StatusCode)
	}
	var eb struct {
		Error string `json:"error"`
	}
	decodeBody(t, resp, &eb)
	if eb.Error != "payload_too_large" {
		t.Fatalf("error code = %q, want payload_too_large", eb.Error)
	}
}

func TestAuth_401_Anonymous(t *testing.T) {
	h := newHarness(t)
	resp := h.req(t, "GET", "/v1/fleet/versions", "", "", nil) // anonymous
	if resp.StatusCode != 401 {
		t.Fatalf("anon admin route = %d, want 401", resp.StatusCode)
	}
	resp.Body.Close()
}

func TestRequestIDHeaderPresent(t *testing.T) {
	h := newHarness(t)
	resp := h.req(t, "GET", "/v1/healthz", "", "", nil)
	resp.Body.Close()
	if resp.Header.Get("X-Request-ID") == "" {
		t.Fatal("missing X-Request-ID header")
	}
}

// ---- helpers ---------------------------------------------------------------

func (h *harness) listConfigs(t *testing.T) []store.Config {
	t.Helper()
	resp := h.req(t, "GET", "/v1/configs", "Admin", "admin-1", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("list configs = %d", resp.StatusCode)
	}
	var out struct {
		Configs []store.Config `json:"configs"`
	}
	decodeBody(t, resp, &out)
	return out.Configs
}

func hasDraftRec(cfgs []store.Config, recID string) bool {
	for _, c := range cfgs {
		for _, r := range c.Revs {
			if r.Draft && r.Rec != nil && r.Rec.ID == recID {
				return true
			}
		}
	}
	return false
}

func (h *harness) firstRev(t *testing.T, configID string) string {
	t.Helper()
	for _, c := range h.listConfigs(t) {
		if c.ID == configID && len(c.Revs) > 0 {
			return c.Revs[0].Rev
		}
	}
	t.Fatalf("config %s has no revs", configID)
	return ""
}

func (h *harness) setDefault(t *testing.T, configID, rev, sub string) string {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"rev": rev})
	resp := h.req(t, "PUT", "/v1/configs/"+configID+"/default", "Admin", sub, body)
	if resp.StatusCode != 202 {
		t.Fatalf("set default = %d, want 202 pending", resp.StatusCode)
	}
	var pend struct {
		ApprovalID string `json:"approval_id"`
	}
	decodeBody(t, resp, &pend)
	if pend.ApprovalID == "" {
		t.Fatal("no approval_id returned")
	}
	return pend.ApprovalID
}

func (h *harness) orgDefault(t *testing.T) (string, string, bool) {
	t.Helper()
	resp := h.req(t, "GET", "/v1/configs", "Admin", "admin-1", nil)
	var out struct {
		OrgDefault struct {
			Set      bool   `json:"set"`
			ConfigID string `json:"config_id"`
			Rev      string `json:"rev"`
		} `json:"org_default"`
	}
	decodeBody(t, resp, &out)
	return out.OrgDefault.ConfigID, out.OrgDefault.Rev, out.OrgDefault.Set
}

func (h *harness) countOrgDefaults(t *testing.T) int {
	t.Helper()
	n := 0
	for _, c := range h.listConfigs(t) {
		for _, r := range c.Revs {
			if r.IsOrgDefault {
				n++
			}
		}
	}
	return n
}

func (h *harness) approvalListed(t *testing.T, id string) bool {
	t.Helper()
	resp := h.req(t, "GET", "/v1/approvals", "Approver", "appr-2", nil)
	var out struct {
		Approvals []store.Approval `json:"approvals"`
	}
	decodeBody(t, resp, &out)
	for _, a := range out.Approvals {
		if a.ID == id {
			return true
		}
	}
	return false
}

func sha256hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}
