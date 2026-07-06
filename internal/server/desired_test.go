package server_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sort"
	"testing"
	"time"

	"tokenomics/internal/server"
	"tokenomics/internal/store"
	"tokenomics/internal/wire"
)

// desiredHarness is a server wired with the agent-auth seam (X-Dev-ID) so the
// agent routes /v1/desired + /v1/trust can be driven without a client-cert PKI.
type desiredHarness struct {
	ts *httptest.Server
	fx *store.Fixture
}

func newDesiredHarness(t *testing.T) *desiredHarness {
	t.Helper()
	fx, err := store.Seed()
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := server.New(server.Config{
		Store:   fx.Store,
		Auth:    server.HeaderAuth,
		AgentID: server.HeaderAgentID, // dev-auth agent seam: X-Dev-ID → dev id
		Logger:  quiet,
	})
	ts := httptest.NewUnstartedServer(srv)
	ts.EnableHTTP2 = true
	ts.StartTLS()
	t.Cleanup(ts.Close)
	return &desiredHarness{ts: ts, fx: fx}
}

// agentGet issues GET path as devID (X-Dev-ID) with an optional If-None-Match.
func (h *desiredHarness) agentGet(t *testing.T, path, devID, ifNoneMatch string) *http.Response {
	t.Helper()
	r, err := http.NewRequest(http.MethodGet, h.ts.URL+path, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if devID != "" {
		r.Header.Set("X-Dev-ID", devID)
	}
	if ifNoneMatch != "" {
		r.Header.Set("If-None-Match", ifNoneMatch)
	}
	resp, err := h.ts.Client().Do(r)
	if err != nil {
		t.Fatalf("do %s: %v", path, err)
	}
	return resp
}

// VAL-DESIRED-001: first call returns a signed body + ETag; a second call with
// that ETag returns 304 with an empty body.
func TestDesired_SignedBodyThenETag304(t *testing.T) {
	h := newDesiredHarness(t)

	resp := h.agentGet(t, "/v1/desired", "dev-alice", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("first GET status=%d, want 200", resp.StatusCode)
	}
	etag := resp.Header.Get("ETag")
	if etag == "" {
		t.Fatal("no ETag on 200")
	}
	var body struct {
		Desired wire.DesiredState `json:"desired"`
		ETag    string            `json:"etag"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	resp.Body.Close()
	if body.ETag != etag {
		t.Fatalf("body etag %q != header etag %q", body.ETag, etag)
	}
	// The unit is signed by the active online sub-key and verifies against it
	// (VAL-DESIRED-006 emitted SignedBy + verifying Sig).
	if body.Desired.SignedBy != h.fx.SubKeyID {
		t.Fatalf("SignedBy=%q, want %q", body.Desired.SignedBy, h.fx.SubKeyID)
	}
	if len(body.Desired.Sig) == 0 {
		t.Fatal("desired has no signature")
	}
	if err := body.Desired.Verify(h.fx.SubKeyPub); err != nil {
		t.Fatalf("desired does not verify against the active sub-key: %v", err)
	}

	// Second call with the ETag → 304, empty body (the idle-sync fast path).
	resp2 := h.agentGet(t, "/v1/desired", "dev-alice", etag)
	if resp2.StatusCode != http.StatusNotModified {
		t.Fatalf("second GET status=%d, want 304", resp2.StatusCode)
	}
	b, _ := io.ReadAll(resp2.Body)
	resp2.Body.Close()
	if len(b) != 0 {
		t.Fatalf("304 body not empty: %q", b)
	}
}

// VAL-DESIRED-005: the SensitivityPolicy is carried INSIDE the signed unit with
// the RES-4 field names, and it is covered by Sig — mutating a non_sensitive_repos
// entry invalidates the signature.
func TestDesired_SensitivitySignedInside(t *testing.T) {
	h := newDesiredHarness(t)
	resp := h.agentGet(t, "/v1/desired", "dev-bob", "")
	defer resp.Body.Close()
	var body struct {
		Desired wire.DesiredState `json:"desired"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	s := body.Desired.Sensitivity
	if !s.DefaultSensitive || len(s.NonSensitiveRepos) == 0 || len(s.RequiredAuthForSensitive) == 0 {
		t.Fatalf("sensitivity not populated with RES-4 fields: %+v", s)
	}
	// Covered by Sig: mutate a non_sensitive_repos entry → signature must fail.
	if err := body.Desired.Verify(h.fx.SubKeyPub); err != nil {
		t.Fatalf("baseline verify failed: %v", err)
	}
	tampered := body.Desired
	tampered.Sensitivity.NonSensitiveRepos = append([]string{"github.com/evil/*"}, tampered.Sensitivity.NonSensitiveRepos...)
	if err := tampered.Verify(h.fx.SubKeyPub); err == nil {
		t.Fatal("mutating non_sensitive_repos did NOT invalidate the signature")
	}
}

// VAL-DESIRED-008: GET /v1/trust returns the root-signed bundle; it verifies
// against the pinned root, lists the current sub-key with not_after, and a second
// call with the returned ETag yields 304.
func TestTrust_RootSignedBundleThen304(t *testing.T) {
	h := newDesiredHarness(t)
	resp := h.agentGet(t, "/v1/trust", "dev-alice", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /v1/trust status=%d, want 200", resp.StatusCode)
	}
	etag := resp.Header.Get("ETag")
	var body struct {
		Trust wire.TrustBundle `json:"trust"`
		ETag  string           `json:"etag"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	resp.Body.Close()
	if err := body.Trust.Verify(h.fx.RootPub); err != nil {
		t.Fatalf("trust bundle does not verify against the pinned root: %v", err)
	}
	var sub *wire.KeyRef
	for i := range body.Trust.Keys {
		if body.Trust.Keys[i].ID == h.fx.SubKeyID {
			sub = &body.Trust.Keys[i]
		}
	}
	if sub == nil {
		t.Fatalf("trust bundle does not list the current sub-key %q", h.fx.SubKeyID)
	}
	if sub.NotAfter.IsZero() {
		t.Fatal("sub-key has no not_after")
	}

	resp2 := h.agentGet(t, "/v1/trust", "dev-alice", etag)
	if resp2.StatusCode != http.StatusNotModified {
		t.Fatalf("second GET /v1/trust status=%d, want 304", resp2.StatusCode)
	}
	resp2.Body.Close()
}

// VAL-DESIRED-001 p99: the 304 no-change path is fast (<50ms server-side; loopback
// round-trip is the upper bound here and stays well under).
func TestDesired_304P99UnderBudget(t *testing.T) {
	if testing.Short() {
		t.Skip("perf probe skipped in -short")
	}
	if raceDetectorOn {
		t.Skip("p99 latency-budget probe skipped under -race: instrumentation inflates wall-clock (CLAUDE.md rule 10)")
	}
	h := newDesiredHarness(t)
	first := h.agentGet(t, "/v1/desired", "dev-alice", "")
	etag := first.Header.Get("ETag")
	first.Body.Close()

	const iters = 300
	durs := make([]time.Duration, 0, iters)
	for i := 0; i < iters; i++ {
		start := time.Now()
		r := h.agentGet(t, "/v1/desired", "dev-alice", etag)
		io.Copy(io.Discard, r.Body)
		r.Body.Close()
		if r.StatusCode != http.StatusNotModified {
			t.Fatalf("iter %d status=%d, want 304", i, r.StatusCode)
		}
		durs = append(durs, time.Since(start))
	}
	sort.Slice(durs, func(i, j int) bool { return durs[i] < durs[j] })
	p99 := durs[int(float64(len(durs))*0.99)]
	if p99 > 50*time.Millisecond {
		t.Fatalf("304 p99=%v exceeds 50ms", p99)
	}
	t.Logf("304 fast-path p99=%v (n=%d)", p99, iters)
}

// Unauthenticated agent requests are refused (401) — the seam is enforced.
func TestDesired_Unauthenticated(t *testing.T) {
	h := newDesiredHarness(t)
	for _, path := range []string{"/v1/desired", "/v1/trust"} {
		resp := h.agentGet(t, path, "", "")
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("%s without X-Dev-ID status=%d, want 401", path, resp.StatusCode)
		}
		resp.Body.Close()
	}
}
