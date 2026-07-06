package server_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"tokenomics/internal/server"
	"tokenomics/internal/store"
	"tokenomics/internal/wire"
)

// ---- report/skills/openapi/idempotency harness -----------------------------
//
// rHarness wires the full agent+admin surface: the seeded Store, the admin
// HeaderAuth seam, the agent HeaderAgentID seam (X-Dev-ID), and an in-memory
// MessageStore so the outbox client_uuid dedupe (IDEM-003) is exercisable.

type rHarness struct {
	ts  *httptest.Server
	srv *server.Server
	fx  *store.Fixture
	mdb *store.MessageDB
}

func newReportHarness(t *testing.T) *rHarness {
	t.Helper()
	fx, err := store.Seed()
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i*11 + 3)
	}
	mdb, err := store.OpenMessageDB(":memory:", key)
	if err != nil {
		t.Fatalf("open message db: %v", err)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := server.New(server.Config{
		Store: fx.Store, Auth: server.HeaderAuth, AgentID: server.HeaderAgentID,
		Messages: mdb, Logger: quiet,
	})
	ts := httptest.NewUnstartedServer(srv)
	ts.EnableHTTP2 = true
	ts.StartTLS()
	t.Cleanup(ts.Close)
	t.Cleanup(func() { _ = mdb.Close() })
	return &rHarness{ts: ts, srv: srv, fx: fx, mdb: mdb}
}

// do issues a request with arbitrary headers set from h.
func (h *rHarness) do(t *testing.T, method, path string, headers map[string]string, body []byte) *http.Response {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	r, err := http.NewRequest(method, h.ts.URL+path, rdr)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	resp, err := h.ts.Client().Do(r)
	if err != nil {
		t.Fatalf("do %s %s: %v", method, path, err)
	}
	return resp
}

// agent issues a request as the dev-agent devID (X-Dev-ID seam).
func (h *rHarness) agent(t *testing.T, method, path, devID string, headers map[string]string, body []byte) *http.Response {
	m := map[string]string{"X-Dev-ID": devID}
	for k, v := range headers {
		m[k] = v
	}
	return h.do(t, method, path, m, body)
}

// admin issues a request as an admin principal (role/sub).
func (h *rHarness) admin(t *testing.T, method, path, role, sub string, headers map[string]string, body []byte) *http.Response {
	m := map[string]string{"X-Dev-Role": role, "X-Dev-Sub": sub}
	for k, v := range headers {
		m[k] = v
	}
	return h.do(t, method, path, m, body)
}

func gz(b []byte) []byte {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	_, _ = w.Write(b)
	_ = w.Close()
	return buf.Bytes()
}

// crBody builds a POST /v1/report submission: a cr report at schemaVer with the
// given generated_at, the consented fields subset, and an optional skill roster.
func crBody(schemaVer string, gen time.Time, rev string, fields map[string]any, skills []map[string]string) []byte {
	cr := map[string]any{
		"schema_version": schemaVer,
		"generated_at":   gen.UTC().Format(time.RFC3339Nano),
		"policy":         map[string]any{"version": 2, "organization": "acme", "rev": rev},
		"summary":        map[string]any{"total": 1},
	}
	sub := map[string]any{"report": cr}
	if fields != nil {
		sub["fields"] = fields
	}
	if skills != nil {
		sub["skills"] = skills
	}
	b, _ := json.Marshal(sub)
	return b
}

func respMap(t *testing.T, resp *http.Response) map[string]any {
	t.Helper()
	defer resp.Body.Close()
	var m map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&m); err != nil {
		t.Fatalf("decode json: %v", err)
	}
	return m
}

// ---- VAL-REPORT-001: verbatim ingest, 204, no re-derivation, read-back ------

func TestReport_VerbatimIngest_204_NoRederivation(t *testing.T) {
	h := newReportHarness(t)
	gen := time.Date(2026, 7, 2, 13, 0, 0, 0, time.UTC) // newer than the seeded base

	// dev-alice consents to inventory+economics+usage. The eff_current we submit is
	// an ARBITRARY value a re-derivation would NOT produce (999.0) — proving the
	// server stores the client's numbers verbatim (RES-6).
	fields := map[string]any{
		"inventory.system.os":          "darwin",
		"economics.rating.score":       88.0,
		"economics.report.eff_current": 999.0,
		"economics.report.eff_desired": 1234.5,
		"economics.report.delta_ratio": 1.2358,
	}
	resp := h.agent(t, "POST", "/v1/report", "dev-alice", map[string]string{"Content-Encoding": "gzip"},
		gz(crBody("cr2", gen, "rev-xyz", fields, nil)))
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("ingest status = %d, want 204", resp.StatusCode)
	}
	resp.Body.Close()

	// Read back the verbatim numbers via GET /v1/inventory/{dev}.
	inv := respMap(t, h.admin(t, "GET", "/v1/inventory/dev-alice", "Admin", "admin-1", nil, nil))
	f, _ := inv["fields"].(map[string]any)
	if got := f["economics.report.eff_current"]; got != 999.0 {
		t.Fatalf("eff_current read-back = %v, want 999 (verbatim, not recomputed)", got)
	}
	if got := f["economics.report.delta_ratio"]; got != 1.2358 {
		t.Fatalf("delta_ratio read-back = %v, want 1.2358 verbatim", got)
	}

	// The store row itself carries the byte-faithful raw bytes and verbatim eff.
	rows, _ := h.fx.Store.DevReports(context.Background(), "dev-alice")
	var mine *store.Report
	for i := range rows {
		if rows[i].GeneratedAt.Equal(gen) {
			mine = &rows[i]
		}
	}
	if mine == nil {
		t.Fatal("no stored report row at the submitted generated_at")
	}
	if mine.EffCurrent != 999.0 || mine.EffDesired != 1234.5 {
		t.Fatalf("stored eff = %v/%v, want 999/1234.5 verbatim", mine.EffCurrent, mine.EffDesired)
	}
	if len(mine.Raw) == 0 || !bytes.Contains(mine.Raw, []byte("rev-xyz")) {
		t.Fatal("stored Raw is not the byte-faithful submitted report")
	}
}

// ---- VAL-REPORT-002: server-side consent re-check strips unconsented --------

func TestReport_ConsentRecheck_StripsUnconsented(t *testing.T) {
	h := newReportHarness(t)
	gen := time.Date(2026, 7, 2, 14, 0, 0, 0, time.UTC)

	// dev-bob consents to inventory+economics but NOT usage. Submit usage data
	// anyway; the server must strip it at ingest (client filtering not trusted).
	fields := map[string]any{
		"inventory.system.os":    "linux",
		"economics.rating.score": 70.0,
		"usage.records.total":    424242, // NOT consented → must be stripped
	}
	resp := h.agent(t, "POST", "/v1/report", "dev-bob", map[string]string{"Content-Encoding": "gzip"},
		gz(crBody("cr2", gen, "r", fields, nil)))
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("ingest = %d, want 204", resp.StatusCode)
	}
	resp.Body.Close()

	// The stored row must not carry the usage field (stripped at ingest).
	rows, _ := h.fx.Store.DevReports(context.Background(), "dev-bob")
	for _, r := range rows {
		if r.GeneratedAt.Equal(gen) {
			if _, ok := r.Fields["usage.records.total"]; ok {
				t.Fatal("unconsented usage field was stored (consent re-check failed)")
			}
			if _, ok := r.Fields["economics.rating.score"]; !ok {
				t.Fatal("consented economics field was wrongly dropped")
			}
		}
	}
	// And it is absent from the inventory read.
	inv := respMap(t, h.admin(t, "GET", "/v1/inventory/dev-bob", "Admin", "admin-1", nil, nil))
	f, _ := inv["fields"].(map[string]any)
	if _, ok := f["usage.records.total"]; ok {
		t.Fatal("unconsented usage surfaced from inventory read")
	}
}

// ---- VAL-REPORT-003: 256KB body cap → 413; under-cap → 204 -----------------

func TestReport_BodyCap_413(t *testing.T) {
	h := newReportHarness(t)
	gen := time.Date(2026, 7, 2, 15, 0, 0, 0, time.UTC)

	// Under-cap (raw, no gzip) → 204.
	under := crBody("cr2", gen, "r", map[string]any{"inventory.system.os": "darwin"}, nil)
	if resp := h.agent(t, "POST", "/v1/report", "dev-alice", nil, under); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("under-cap ingest = %d, want 204", resp.StatusCode)
		resp.Body.Close()
	}

	// Over-cap: pad past 256KB → 413 (rejected before the handler buffers it).
	big := make([]byte, 300*1024)
	for i := range big {
		big[i] = 'a'
	}
	over := crBody("cr2", gen, "r", map[string]any{"inventory.system.os": string(big)}, nil)
	resp := h.agent(t, "POST", "/v1/report", "dev-alice", nil, over)
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("over-cap ingest = %d, want 413", resp.StatusCode)
	}
	resp.Body.Close()
}

// ---- VAL-REPORT-004: unknown/older schema_version log+ack (204) -------------

func TestReport_SchemaTolerance_LogAndAck(t *testing.T) {
	h := newReportHarness(t)
	for i, ver := range []string{"cr3", "cr1"} {
		gen := time.Date(2026, 7, 2, 16, i, 0, 0, time.UTC)
		fields := map[string]any{"inventory.system.os": "darwin", "economics.rating.score": 50.0}
		resp := h.agent(t, "POST", "/v1/report", "dev-alice", map[string]string{"Content-Encoding": "gzip"},
			gz(crBody(ver, gen, "r", fields, nil)))
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("schema %s ingest = %d, want 204 (log+ack)", ver, resp.StatusCode)
		}
		resp.Body.Close()
		// Known fields still stored.
		rows, _ := h.fx.Store.DevReports(context.Background(), "dev-alice")
		found := false
		for _, r := range rows {
			if r.GeneratedAt.Equal(gen) {
				found = true
			}
		}
		if !found {
			t.Fatalf("schema %s: known fields not stored", ver)
		}
	}
}

// ---- VAL-REPORT-005 + VAL-REPORT-006: missing-sha reconcile + CAS upload ----

func TestReport_MissingSkills_And_BlobUpload(t *testing.T) {
	h := newReportHarness(t)
	gen := time.Date(2026, 7, 2, 17, 0, 0, 0, time.UTC)

	// A new blob the server does NOT yet have.
	blob := []byte("# skill: new-thing\ndo the new thing.\n")
	sum := sha256.Sum256(blob)
	newSHA := hex.EncodeToString(sum[:])

	// Roster: one sha the server already has (alice's seeded skill) + the new one.
	roster := []map[string]string{
		{"name": "token-budget", "harness": "claude", "sha256": h.fx.SkillSHA},
		{"name": "new-thing", "harness": "claude", "sha256": newSHA},
	}
	fields := map[string]any{"skills.list.name": "token-budget"}
	resp := h.agent(t, "POST", "/v1/report", "dev-alice", nil, crBody("cr2", gen, "r", fields, roster))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("report-with-roster = %d, want 200", resp.StatusCode)
	}
	out := respMap(t, resp)
	missing := toStrings(out["missing_skills"])
	if len(missing) != 1 || missing[0] != newSHA {
		t.Fatalf("missing_skills = %v, want exactly [%s] (existing sha excluded)", missing, newSHA)
	}

	// PUT the missing blob (dev-alice has skills.content consent) → 201 new.
	up := h.agent(t, "PUT", "/v1/skills/"+newSHA, "dev-alice", nil, blob)
	if up.StatusCode != http.StatusCreated {
		t.Fatalf("blob upload = %d, want 201", up.StatusCode)
	}
	up.Body.Close()
	// Re-upload the same sha → 204 dedupe (no re-encrypt/re-transfer).
	up2 := h.agent(t, "PUT", "/v1/skills/"+newSHA, "dev-alice", nil, blob)
	if up2.StatusCode != http.StatusNoContent {
		t.Fatalf("blob re-upload = %d, want 204 dedupe", up2.StatusCode)
	}
	up2.Body.Close()

	// Re-report the SAME roster → missing list now empty (server has both).
	resp2 := h.agent(t, "POST", "/v1/report", "dev-alice", nil,
		crBody("cr2", gen.Add(time.Minute), "r", fields, roster))
	out2 := respMap(t, resp2)
	if m := toStrings(out2["missing_skills"]); len(m) != 0 {
		t.Fatalf("missing after upload = %v, want empty", m)
	}
}

func TestSkillUpload_Cap_And_Consent(t *testing.T) {
	h := newReportHarness(t)

	// >5MB blob → 413 (exempt from the 256KB envelope cap, own 5MB cap).
	huge := make([]byte, 6<<20)
	hsum := sha256.Sum256(huge)
	resp := h.agent(t, "PUT", "/v1/skills/"+hex.EncodeToString(hsum[:]), "dev-alice", nil, huge)
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf(">5MB upload = %d, want 413", resp.StatusCode)
	}
	resp.Body.Close()

	// 2MB blob under the cap → 201.
	two := make([]byte, 2<<20)
	for i := range two {
		two[i] = byte(i)
	}
	tsum := sha256.Sum256(two)
	tSHA := hex.EncodeToString(tsum[:])
	ok := h.agent(t, "PUT", "/v1/skills/"+tSHA, "dev-alice", nil, two)
	if ok.StatusCode != http.StatusCreated {
		t.Fatalf("2MB upload = %d, want 201", ok.StatusCode)
	}
	ok.Body.Close()

	// Compression bomb: a tiny (~15KB) gzip wire body that DECOMPRESSES past the
	// 5MB cap must be rejected 413 (not 201, not 400) and must NOT be stored. The
	// wire body slips past MaxBytesReader; the decompressed bound must catch it.
	bomb := make([]byte, 6<<20) // 6MB of zeros → tiny gzip stream
	bsum := sha256.Sum256(bomb)
	bSHA := hex.EncodeToString(bsum[:])
	var gzbuf bytes.Buffer
	gzw := gzip.NewWriter(&gzbuf)
	if _, err := gzw.Write(bomb); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := gzw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	if gzbuf.Len() > 64<<10 {
		t.Fatalf("gzip bomb wire size = %d, want tiny (<64KB) to prove the wire cap is not what bounds it", gzbuf.Len())
	}
	zresp := h.agent(t, "PUT", "/v1/skills/"+bSHA, "dev-alice",
		map[string]string{"Content-Encoding": "gzip"}, gzbuf.Bytes())
	if zresp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("gzip-bomb upload = %d, want 413 (decompressed cap)", zresp.StatusCode)
	}
	zresp.Body.Close()
	// The bomb must NOT have been stored under its sha.
	if has, err := h.fx.Store.HasBlob(context.Background(), bSHA); err != nil {
		t.Fatalf("HasBlob(bomb): %v", err)
	} else if has {
		t.Fatalf("gzip bomb was STORED under %s — 413 must reject before PutSkillBlob", bSHA)
	}

	// A device lacking skills.content consent (dev-bob) → 403.
	nc := h.agent(t, "PUT", "/v1/skills/"+tSHA, "dev-bob", nil, []byte("x"))
	if nc.StatusCode != http.StatusForbidden {
		t.Fatalf("no-consent upload = %d, want 403", nc.StatusCode)
	}
	nc.Body.Close()
}

// ---- VAL-IDEM-002: report natural key (dev_id, generated_at), no header -----

func TestReport_NaturalKeyIdempotent(t *testing.T) {
	h := newReportHarness(t)
	gen := time.Date(2026, 7, 2, 18, 0, 0, 0, time.UTC)
	body := crBody("cr2", gen, "r", map[string]any{"inventory.system.os": "linux", "economics.rating.score": 60.0}, nil)

	// POST twice, byte-identical, NO Idempotency-Key header.
	for i := 0; i < 2; i++ {
		resp := h.agent(t, "POST", "/v1/report", "dev-bob", nil, body)
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("ingest %d = %d, want 204", i, resp.StatusCode)
		}
		resp.Body.Close()
	}
	// Exactly one row for (dev-bob, gen).
	rows, _ := h.fx.Store.DevReports(context.Background(), "dev-bob")
	n := 0
	for _, r := range rows {
		if r.GeneratedAt.Equal(gen) {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("rows for (dev-bob, gen) = %d, want exactly 1 (natural-key dedupe)", n)
	}
}

// ---- VAL-IDEM-001: admin mutation Idempotency-Key ULID replay --------------

func TestAdminMutation_IdempotencyKey(t *testing.T) {
	h := newReportHarness(t)
	// Resolve a real (config, rev).
	cfg, err := h.fx.Store.Config(context.Background(), "cfg-baseline")
	if err != nil {
		t.Fatal(err)
	}
	rev := cfg.Revs[0].Rev
	body, _ := json.Marshal(map[string]string{"rev": rev})
	key := "01JAY7Z9Q4EXAMPLEULID000001"

	first := respMap(t, h.admin(t, "PUT", "/v1/configs/cfg-baseline/default", "Admin", "admin-1",
		map[string]string{"Idempotency-Key": key}, body))
	replay := respMap(t, h.admin(t, "PUT", "/v1/configs/cfg-baseline/default", "Admin", "admin-1",
		map[string]string{"Idempotency-Key": key}, body))

	if first["approval_id"] == nil || first["approval_id"] != replay["approval_id"] {
		t.Fatalf("replay approval_id %v != first %v (idempotent replay expected)", replay["approval_id"], first["approval_id"])
	}
	// Exactly one approval created (side effect ran once).
	appr := respMap(t, h.admin(t, "GET", "/v1/approvals", "Approver", "appr-2", nil, nil))
	list, _ := appr["approvals"].([]any)
	if len(list) != 1 {
		t.Fatalf("pending approvals = %d, want exactly 1 (replay must not create a second)", len(list))
	}
}

// ---- VAL-IDEM-003: message dedupe on Envelope.ID (client_uuid) at outbox ----

func TestOutbox_ClientUUIDDedupe(t *testing.T) {
	h := newReportHarness(t)
	thread := store.ThreadPeer("dev-alice", "dev-bob")

	mkEnv := func(id string) []byte {
		msg := wire.Message{ThreadID: thread, Body: []byte("hi")}
		mb, _ := json.Marshal(msg)
		env := wire.Envelope{SchemaVersion: "1", Kind: wire.KindChat, ID: id, Body: mb}
		eb, _ := json.Marshal(env)
		return eb
	}

	// Same client_uuid twice → same seq, ONE messages row.
	r1 := respMap(t, h.agent(t, "POST", "/v1/outbox", "dev-alice", nil, mkEnv("uuid-1")))
	r2 := respMap(t, h.agent(t, "POST", "/v1/outbox", "dev-alice", nil, mkEnv("uuid-1")))
	if r1["seq"] != r2["seq"] {
		t.Fatalf("re-send seq %v != %v (client_uuid dedupe expected)", r2["seq"], r1["seq"])
	}

	// The recipient sees exactly ONE message after the duplicate send.
	page, _, err := h.mdb.Since(context.Background(), "dev-bob", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 1 {
		t.Fatalf("recipient inbox after dup = %d messages, want 1 (dedupe on client_uuid)", len(page))
	}

	// A DISTINCT client_uuid produces a second row (proving the key is client_uuid).
	_ = respMap(t, h.agent(t, "POST", "/v1/outbox", "dev-alice", nil, mkEnv("uuid-2")))
	page2, _, _ := h.mdb.Since(context.Background(), "dev-bob", 0, 0)
	if len(page2) != 2 {
		t.Fatalf("recipient inbox after distinct id = %d, want 2", len(page2))
	}
}

// ---- VAL-OPENAPI-001: /v1/openapi.json describes routes + embeds Policy -----

func TestOpenAPI_DescribesRoutes_EmbedsPolicySchema(t *testing.T) {
	h := newReportHarness(t)

	// Requires an authenticated admin.
	if anon := h.do(t, "GET", "/v1/openapi.json", nil, nil); anon.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anon openapi = %d, want 401", anon.StatusCode)
		anon.Body.Close()
	}

	doc := respMap(t, h.admin(t, "GET", "/v1/openapi.json", "Admin", "admin-1", nil, nil))
	if doc["openapi"] != "3.0.3" {
		t.Fatalf("openapi version = %v, want 3.0.3", doc["openapi"])
	}
	if _, ok := doc["info"].(map[string]any); !ok {
		t.Fatal("missing info object")
	}
	paths, _ := doc["paths"].(map[string]any)
	for _, want := range []string{
		"/v1/report", "/v1/openapi.json", "/v1/skills/{sha256}", "/v1/configs",
		"/v1/approvals", "/v1/fleet/versions", "/v1/suggestions/{id}/accept",
		"/v1/enroll/token", "/v1/releases/{v}",
	} {
		if _, ok := paths[want]; !ok {
			t.Fatalf("openapi paths missing live route %q", want)
		}
	}
	// The report path carries a POST operation.
	if rep, ok := paths["/v1/report"].(map[string]any); !ok || rep["post"] == nil {
		t.Fatal("openapi /v1/report missing post operation")
	}

	// The embedded policy.Policy JSON-schema is present and non-empty.
	comps, _ := doc["components"].(map[string]any)
	schemas, _ := comps["schemas"].(map[string]any)
	pol, ok := schemas["Policy"].(map[string]any)
	if !ok {
		t.Fatal("components.schemas.Policy absent")
	}
	props, ok := pol["properties"].(map[string]any)
	if !ok || len(props) == 0 {
		t.Fatal("Policy schema has no properties (must be non-empty)")
	}
	// Sanity: the schema reflects real policy.Policy fields.
	for _, f := range []string{"version", "tools"} {
		if _, ok := props[f]; !ok {
			t.Fatalf("Policy schema missing field %q", f)
		}
	}
}

// ---- VAL-REPORT-001 evidence: ingest p99 @500 devs < 120ms -----------------

func TestReport_IngestLatency_P99(t *testing.T) {
	if testing.Short() {
		t.Skip("latency probe")
	}
	if raceDetectorOn {
		t.Skip("latency-budget probe skipped under -race: instrumentation inflates wall-clock ~10x (CLAUDE.md rule 10)")
	}
	h := newReportHarness(t)
	h.fx.ScaleDevs(500) // fleet at scale

	const n = 500
	lat := make([]time.Duration, 0, n)
	base := time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)
	for i := 0; i < n; i++ {
		gen := base.Add(time.Duration(i) * time.Second)
		body := gz(crBody("cr2", gen, "r",
			map[string]any{"inventory.system.os": "linux", "economics.rating.score": 60.0}, nil))
		start := time.Now()
		resp := h.agent(t, "POST", "/v1/report", "dev-synth-1", map[string]string{"Content-Encoding": "gzip"}, body)
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("ingest %d = %d, want 204", i, resp.StatusCode)
		}
		resp.Body.Close()
		lat = append(lat, time.Since(start))
	}
	// p99 over the sorted latencies.
	for i := 1; i < len(lat); i++ {
		for j := i; j > 0 && lat[j] < lat[j-1]; j-- {
			lat[j], lat[j-1] = lat[j-1], lat[j]
		}
	}
	p99 := lat[int(float64(len(lat))*0.99)]
	t.Logf("ingest p99 @500 devs = %v (n=%d)", p99, n)
	if p99 > 120*time.Millisecond {
		t.Fatalf("ingest p99 = %v, want < 120ms", p99)
	}
}

func toStrings(v any) []string {
	arr, _ := v.([]any)
	out := make([]string, 0, len(arr))
	for _, e := range arr {
		if s, ok := e.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
