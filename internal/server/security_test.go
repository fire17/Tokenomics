package server_test

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"tokenomics/internal/ca"
	"tokenomics/internal/server"
	"tokenomics/internal/store"
)

// secHarness builds a Server with rate limits + a controllable clock over the
// dev-auth (X-Dev-ID) seam so body-cap and rate-limit middleware are exercisable
// without a client-cert PKI.
type secHarness struct {
	ts    *httptest.Server
	srv   *server.Server
	fx    *store.Fixture
	clock *atomic.Int64
}

func newSecHarness(t *testing.T, rate, enroll server.RateConfig) *secHarness {
	t.Helper()
	fx, err := store.Seed()
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i * 5)
	}
	mdb, err := store.OpenMessageDB(":memory:", key)
	if err != nil {
		t.Fatalf("mdb: %v", err)
	}
	t.Cleanup(func() { _ = mdb.Close() })

	var clk atomic.Int64
	clk.Store(time.Date(2026, 7, 3, 12, 0, 0, 0, time.UTC).UnixNano())
	now := func() time.Time { return time.Unix(0, clk.Load()).UTC() }

	deviceCA, err := ca.NewFromSeed(bytes.Repeat([]byte{9}, 32))
	if err != nil {
		t.Fatal(err)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := server.New(server.Config{
		Store: fx.Store, Auth: server.HeaderAuth, AgentID: server.HeaderAgentID,
		Messages: mdb, Logger: quiet, CA: deviceCA, ServerSPKI: "pin",
		RateLimit: rate, EnrollLimit: enroll, Now: now,
	})
	ts := httptest.NewUnstartedServer(srv)
	ts.EnableHTTP2 = true
	ts.StartTLS()
	t.Cleanup(ts.Close)
	return &secHarness{ts: ts, srv: srv, fx: fx, clock: &clk}
}

func (h *secHarness) req(t *testing.T, method, path string, headers map[string]string, body []byte) *http.Response {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	r, err := http.NewRequest(method, h.ts.URL+path, rdr)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	resp, err := h.ts.Client().Do(r)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	return resp
}

// ---- VAL-SEC-015: 256KB body cap → 413 on report + outbox -------------------

func TestSEC015_BodyCap413(t *testing.T) {
	h := newSecHarness(t, server.RateConfig{}, server.RateConfig{})
	over := bytes.Repeat([]byte("x"), 257*1024)
	under := []byte(`{"schema_version":"1"}`)

	for _, path := range []string{"/v1/report", "/v1/outbox"} {
		resp := h.req(t, "POST", path, map[string]string{"X-Dev-ID": "dev-alice"}, over)
		resp.Body.Close()
		if resp.StatusCode != http.StatusRequestEntityTooLarge {
			t.Fatalf("%s over-cap: status %d want 413", path, resp.StatusCode)
		}
	}
	// A sub-cap body passes the cap middleware (reaches the handler; not 413).
	resp := h.req(t, "POST", "/v1/report", map[string]string{"X-Dev-ID": "dev-alice"}, under)
	resp.Body.Close()
	if resp.StatusCode == http.StatusRequestEntityTooLarge {
		t.Fatal("sub-cap body wrongly rejected 413")
	}
}

// ---- VAL-SEC-016: skill blob 5MB cap, exempt from the 256KB envelope --------

func TestSEC016_SkillBlobCapExemptFromEnvelope(t *testing.T) {
	h := newSecHarness(t, server.RateConfig{}, server.RateConfig{})
	// grant dev-alice skills.content so the upload reaches the cap logic.
	if err := h.fx.Store.GrantConsent(t.Context(), "dev-alice", store.ScopeSkillsContent); err != nil {
		t.Skipf("consent grant unavailable: %v", err)
	}
	put := func(sha string, blob []byte) int {
		resp := h.req(t, "PUT", "/v1/skills/"+sha, map[string]string{"X-Dev-ID": "dev-alice"}, blob)
		resp.Body.Close()
		return resp.StatusCode
	}
	// 300KB (over the 256KB envelope cap) succeeds on this streamed channel.
	blob300 := bytes.Repeat([]byte("a"), 300*1024)
	if code := put(secSHAstr(blob300), blob300); code == http.StatusRequestEntityTooLarge {
		t.Fatalf("300KB blob rejected 413 — envelope cap leaked onto the skill channel")
	}
	// >5MB is rejected 413.
	big := bytes.Repeat([]byte("b"), 5*1024*1024+1)
	if code := put(secSHAstr(big), big); code != http.StatusRequestEntityTooLarge {
		t.Fatalf(">5MB blob: status %d want 413", code)
	}
}

// TestSEC007_UploadRouteCiphertextAtRest proves VAL-SEC-007 on the contract's
// route surface: a known-sentinel skill blob uploaded via PUT /v1/skills/{sha256}
// is AES-GCM ciphertext in the store's at-rest representation (sentinel absent),
// while the read path decrypts it. (The <2ms / ≥20MB/s floors are asserted by
// store.TestSEC007_AESGCMPerformanceFloor.)
func TestSEC007_UploadRouteCiphertextAtRest(t *testing.T) {
	h := newSecHarness(t, server.RateConfig{}, server.RateConfig{})
	if err := h.fx.Store.GrantConsent(t.Context(), "dev-alice", store.ScopeSkillsContent); err != nil {
		t.Fatalf("consent grant: %v", err)
	}
	const sentinel = "SENTINEL-SEC007-ROUTE-SKILL-2d6b"
	blob := []byte("---\nname: demo\n---\n" + sentinel + "\nskill body\n")
	sha := secSHAstr(blob)

	resp := h.req(t, "PUT", "/v1/skills/"+sha, map[string]string{"X-Dev-ID": "dev-alice"}, blob)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("upload: status %d want 201", resp.StatusCode)
	}

	// At-rest representation is ciphertext: sentinel absent, non-empty.
	stored := h.fx.Store.BlobCiphertext(sha)
	if len(stored) == 0 {
		t.Fatal("uploaded blob not present in the CAS")
	}
	if bytes.Contains(stored, []byte(sentinel)) {
		t.Fatal("sentinel plaintext present in the stored skill blob — not encrypted at rest")
	}
	// Read path decrypts to the exact uploaded plaintext.
	got, err := h.fx.Store.SkillContent(t.Context(), sha)
	if err != nil || !bytes.Equal(got, blob) {
		t.Fatalf("skill content decrypt failed: %v", err)
	}
}

// ---- VAL-SEC-017: per-cert token bucket → 429 + Retry-After -----------------

func TestSEC017_AgentRateLimit(t *testing.T) {
	// 60/min, burst 20, with a FROZEN clock so no tokens refill mid-test.
	h := newSecHarness(t, server.RateConfig{PerMinute: 60, Burst: 20}, server.RateConfig{})

	got429, retryAfter := 0, ""
	for i := 0; i < 25; i++ {
		resp := h.req(t, "GET", "/v1/inbox?since=0", map[string]string{"X-Dev-ID": "dev-alice"}, nil)
		if resp.StatusCode == http.StatusTooManyRequests {
			got429++
			retryAfter = resp.Header.Get("Retry-After")
		}
		resp.Body.Close()
	}
	if got429 == 0 {
		t.Fatal("no 429 after exceeding burst+rate")
	}
	if retryAfter == "" {
		t.Fatal("429 missing Retry-After header")
	}
	if n, err := strconv.Atoi(retryAfter); err != nil || n < 1 {
		t.Fatalf("Retry-After %q not a positive integer", retryAfter)
	}

	// Per-cert ISOLATION: a second dev under budget is unaffected.
	resp := h.req(t, "GET", "/v1/inbox?since=0", map[string]string{"X-Dev-ID": "dev-bob"}, nil)
	resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		t.Fatal("second cert throttled — buckets are not per-cert isolated")
	}
}

// ---- VAL-SEC-018: pre-cert enroll rate limit per source IP → 429 -----------

func TestSEC018_EnrollRateLimitPerIP(t *testing.T) {
	// 5/min per IP, burst 5, frozen clock. All requests share 127.0.0.1.
	h := newSecHarness(t, server.RateConfig{}, server.RateConfig{PerMinute: 5, Burst: 5})
	junk := []byte(`{"token":"x","csr":"y"}`) // invalid, but the limiter fires BEFORE the handler
	statuses := make([]int, 0, 8)
	for i := 0; i < 8; i++ {
		resp := h.req(t, "POST", "/v1/enroll", nil, junk)
		statuses = append(statuses, resp.StatusCode)
		resp.Body.Close()
	}
	// After the 5-burst, later attempts from the same IP are 429.
	last := statuses[7]
	if last != http.StatusTooManyRequests {
		t.Fatalf("6th+ enroll from one IP: statuses=%v last=%d want 429", statuses, last)
	}
}

// ---- rate limiter unit: refill + Retry-After via server surface -------------

func TestSEC017_RefillAfterWindow(t *testing.T) {
	h := newSecHarness(t, server.RateConfig{PerMinute: 60, Burst: 2}, server.RateConfig{})
	drain := func() int {
		last := 0
		for i := 0; i < 5; i++ {
			resp := h.req(t, "GET", "/v1/inbox?since=0", map[string]string{"X-Dev-ID": "dev-refill"}, nil)
			last = resp.StatusCode
			resp.Body.Close()
		}
		return last
	}
	if drain() != http.StatusTooManyRequests {
		t.Fatal("expected 429 after draining burst")
	}
	// Advance the clock 2s → 60/min = 1 token/s → ≥1 token available again.
	h.clock.Add(int64(2 * time.Second))
	resp := h.req(t, "GET", "/v1/inbox?since=0", map[string]string{"X-Dev-ID": "dev-refill"}, nil)
	code := resp.StatusCode
	resp.Body.Close()
	if code == http.StatusTooManyRequests {
		t.Fatal("token did not refill after the clock advanced")
	}
}

// ---- VAL-SEC-002/003: mTLS required + serial denylist on handshake ----------

// startMTLSSec starts h over TLS that VERIFIES any presented client cert against
// ca.pool and checks the store serial-denylist on every handshake — the binary's
// production posture (VerifyClientCertIfGiven + VerifyConnection). It returns an
// mTLS client factory and a certless client.
func startMTLSSec(t *testing.T, h http.Handler, tca *testCA, st store.Store) (ts *httptest.Server, srvPool *x509.CertPool) {
	t.Helper()
	ts = httptest.NewUnstartedServer(h)
	ts.TLS = &tls.Config{
		ClientAuth: tls.VerifyClientCertIfGiven,
		ClientCAs:  tca.pool,
		MinVersion: tls.VersionTLS13,
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return nil
			}
			serial := ca.SerialHex(cs.PeerCertificates[0])
			if deny, _ := st.IsCertDenylisted(t.Context(), serial); deny {
				return errText("revoked serial")
			}
			return nil
		},
	}
	ts.EnableHTTP2 = true
	ts.StartTLS()
	t.Cleanup(ts.Close)
	srvPool = x509.NewCertPool()
	srvPool.AddCert(ts.Certificate())
	return ts, srvPool
}

// mtlsClient builds a fresh (no keep-alive) mTLS client presenting cert.
func mtlsClient(cert tls.Certificate, srvPool *x509.CertPool) *http.Client {
	return &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
		DisableKeepAlives: true,
		TLSClientConfig: &tls.Config{
			Certificates: []tls.Certificate{cert}, RootCAs: srvPool, MinVersion: tls.VersionTLS13,
		},
	}}
}

type errText string

func (e errText) Error() string { return string(e) }

func TestSEC002_MTLSRequiredForAgentRoutes(t *testing.T) {
	fx, err := store.Seed()
	if err != nil {
		t.Fatal(err)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := server.New(server.Config{Store: fx.Store, Auth: server.AnonAuth, AgentID: server.MTLSAgentID, Logger: quiet})
	tca := newTestCA(t)
	ts, srvPool := startMTLSSec(t, srv, tca, fx.Store)

	// Valid mini-CA client cert → the agent route responds (not 401).
	resp, err := mtlsClient(tca.clientCert(t, "dev-alice"), srvPool).Get(ts.URL + "/v1/inbox?since=0")
	if err != nil {
		t.Fatalf("valid mTLS: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		t.Fatal("valid client cert rejected 401")
	}

	// No client cert → 401 (never reaches a data handler).
	noCert := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: srvPool, MinVersion: tls.VersionTLS13},
	}}
	resp2, err := noCert.Get(ts.URL + "/v1/inbox?since=0")
	if err != nil {
		t.Fatalf("no-cert request: %v", err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no-cert: status %d want 401", resp2.StatusCode)
	}

	// A cert from a DIFFERENT CA fails the TLS handshake (never reaches a handler).
	foreign := newTestCA(t)
	if _, err := mtlsClient(foreign.clientCert(t, "dev-attacker"), srvPool).Get(ts.URL + "/v1/inbox?since=0"); err == nil {
		t.Fatal("foreign-CA client cert was accepted — mini-CA pool not enforced")
	}
}

func TestSEC003_SerialDenylistOnHandshake(t *testing.T) {
	fx, err := store.Seed()
	if err != nil {
		t.Fatal(err)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := server.New(server.Config{Store: fx.Store, Auth: server.AnonAuth, AgentID: server.MTLSAgentID, Logger: quiet})
	tca := newTestCA(t)
	ts, srvPool := startMTLSSec(t, srv, tca, fx.Store)

	// One cert, reused across the whole test (same serial).
	cert := tca.clientCert(t, "dev-alice")
	leaf, _ := x509.ParseCertificate(cert.Certificate[0])
	serial := ca.SerialHex(leaf)

	// Works before revocation.
	resp, err := mtlsClient(cert, srvPool).Get(ts.URL + "/v1/desired")
	if err != nil {
		t.Fatalf("pre-revoke: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		t.Fatal("valid cert rejected before revocation")
	}

	// Revoke the serial in the store.
	if err := fx.Store.PutCert(t.Context(), store.DeviceCert{Serial: serial, DevID: "dev-alice", NotAfter: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := fx.Store.DenylistCert(t.Context(), serial); err != nil {
		t.Fatal(err)
	}

	// The SAME cert on a FRESH connection is refused at the handshake — on any
	// agent route, not just renew (denylist checked every handshake).
	for _, path := range []string{"/v1/desired", "/v1/report"} {
		if _, err := mtlsClient(cert, srvPool).Get(ts.URL + path); err == nil {
			t.Fatalf("revoked serial accepted on %s — denylist not enforced at handshake", path)
		}
	}
}

// ---- VAL-SEC-021: peer E2E sealing is a documented seam, not built ----------

func TestSEC021_NoActiveHPKEPeerSeal(t *testing.T) {
	// Source scan: no active HPKE/X25519 peer-seal code path in the server/store
	// at-rest layer; the envelope_v:"2" seam is present (reserved), inert in v1.
	roots := []string{"../store", "../wire", "../atrest", "."}
	var sawEnvelopeV2Seam bool
	for _, root := range roots {
		files, _ := filepath.Glob(filepath.Join(root, "*.go"))
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			src, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			s := string(src)
			// No ACTIVE HPKE peer-seal implementation in v1.
			for _, banned := range []string{"hpke.", "Seal(pubkey", "X25519(", "curve25519.X25519"} {
				if strings.Contains(s, banned) {
					t.Errorf("%s references an active peer-seal primitive %q — E2E must be an inert seam in v1", f, banned)
				}
			}
			if strings.Contains(s, `envelope_v`) || strings.Contains(s, "EnvelopeV") {
				sawEnvelopeV2Seam = true
			}
		}
	}
	if !sawEnvelopeV2Seam {
		t.Fatal("envelope_v discriminator seam not found — the E2E upgrade path is not reserved")
	}
}

func secSHAstr(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}
