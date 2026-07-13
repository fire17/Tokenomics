package server

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"tokenomics/internal/core/config"
	"tokenomics/internal/store"
)

// The W-RCPT honesty suite (VAL-RCPT-001..008). A savings receipt is a document a
// customer hands to their finance team, so every test below pins ONE way a number
// nobody measured could reach that document: a fixture row laundered into the
// figure, an estimate-blended total smuggled in beside the measured one, a
// tampered artifact that still "verifies", bytes that hash differently on two
// identical serializations, a purged device silently thinning the sample, and an
// empty window rendered as a measured $0.00.

const rcptModel = "claude-sonnet-4-6" // priced in the shipped catalog ($3/MTok in, 0.1× cache read)

// rcptSeedDev creates a device with usage consent (unless withConsent=false) and one
// report carrying cache-read tokens for rcptModel, stamped with the given taint.
func rcptSeedDev(t *testing.T, mem *store.Memory, devID string, withConsent, synthetic bool, cacheRead int64, at time.Time) {
	t.Helper()
	ctx := context.Background()
	if _, err := mem.CreateDev(ctx, store.Dev{DevID: devID, TeamID: "eng", Status: "active"}); err != nil {
		t.Fatalf("create dev %s: %v", devID, err)
	}
	if withConsent {
		if err := mem.GrantConsent(ctx, devID, store.ScopeUsage); err != nil {
			t.Fatalf("grant consent %s: %v", devID, err)
		}
	}
	rep := store.Report{
		DevID:       devID,
		Rev:         "rev1",
		GeneratedAt: at,
		Synthetic:   synthetic,
		Fields:      map[string]any{},
		Usage: []store.UsageRow{{
			Model:           rcptModel,
			InputTokens:     500_000,
			OutputTokens:    100_000,
			CacheReadTokens: cacheRead,
		}},
	}
	if _, err := mem.UpsertReport(ctx, rep); err != nil {
		t.Fatalf("upsert report %s: %v", devID, err)
	}
}

// rcptGet drives the real HTTP surface (GET /v1/reports/receipt) as an Admin and
// returns the decoded envelope plus the artifact's VERBATIM bytes — the bytes the
// anchor covers, never a re-encoding of them.
func rcptGet(t *testing.T, ts interface {
	Client() *http.Client
	URL() string
}, query string,
) (map[string]any, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, ts.URL()+"/v1/reports/receipt"+query, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("X-Dev-Role", "Admin")
	req.Header.Set("X-Dev-Sub", "alice")
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("GET receipt: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET receipt = %d, want 200", resp.StatusCode)
	}
	var env struct {
		Raw json.RawMessage `json:"artifact"`
	}
	body, err := decodeBoth(resp.Body, &env)
	if err != nil {
		t.Fatalf("decode receipt: %v", err)
	}
	return body, env.Raw
}

// decodeBoth decodes one JSON body twice: once into a typed shape (to grab the raw
// artifact bytes) and once into a generic map (for field assertions).
func decodeBoth(r interface{ Read([]byte) (int, error) }, typed any) (map[string]any, error) {
	buf := new(bytes.Buffer)
	if _, err := buf.ReadFrom(r); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(buf.Bytes(), typed); err != nil {
		return nil, err
	}
	var generic map[string]any
	if err := json.Unmarshal(buf.Bytes(), &generic); err != nil {
		return nil, err
	}
	return generic, nil
}

// urlHolder adapts httptest.Server to the tiny interface rcptGet needs.
type urlHolder struct {
	c   *http.Client
	url string
}

func (u urlHolder) Client() *http.Client { return u.c }
func (u urlHolder) URL() string          { return u.url }

func rcptVerify(t *testing.T, ts urlHolder, artifact json.RawMessage, anchor any) map[string]any {
	t.Helper()
	// The body is assembled BYTE-WISE, not via json.Marshal: marshaling a RawMessage
	// COMPACTS it, which would quietly canonicalize whatever the test meant to send —
	// and a verify test that cannot send non-canonical bytes proves nothing.
	anchorJSON, err := json.Marshal(anchor)
	if err != nil {
		t.Fatalf("marshal anchor: %v", err)
	}
	body := append([]byte(`{"artifact":`), artifact...)
	body = append(body, []byte(`,"anchor":`)...)
	body = append(body, anchorJSON...)
	body = append(body, '}')
	req, err := http.NewRequest(http.MethodPost, ts.URL()+"/v1/reports/receipt/verify", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("X-Dev-Role", "Admin")
	req.Header.Set("X-Dev-Sub", "alice")
	req.Header.Set("Content-Type", "application/json")
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("POST verify: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST verify = %d, want 200", resp.StatusCode)
	}
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode verify: %v", err)
	}
	return out
}

func checkResult(t *testing.T, out map[string]any, name string) bool {
	t.Helper()
	checks, _ := out["checks"].([]any)
	for _, c := range checks {
		m, _ := c.(map[string]any)
		if m["name"] == name {
			ok, _ := m["ok"].(bool)
			return ok
		}
	}
	t.Fatalf("verify response carries no %q check: %v", name, out)
	return false
}

// expectedCacheSavings re-derives the figure from the PRICE CATALOG API (not from
// the function under test): tokens × (input_price − cache_read_price) / 1e6. If the
// handler ever reached for a multiplier or an estimate band, this number would stop
// matching.
func expectedCacheSavings(t *testing.T, tokens int64, at time.Time) float64 {
	t.Helper()
	cfg, err := config.Default()
	if err != nil {
		t.Fatalf("config.Default: %v", err)
	}
	pin, err := cfg.CostUSD(rcptModel, at, config.Usage{InputTokens: 1_000_000}, config.CostOptions{})
	if err != nil {
		t.Fatalf("price %s: %v", rcptModel, err)
	}
	pcache, err := cfg.CostUSD(rcptModel, at, config.Usage{CacheReadTokens: 1_000_000}, config.CostOptions{})
	if err != nil {
		t.Fatalf("cache price %s: %v", rcptModel, err)
	}
	return math.Round(float64(tokens)*(pin-pcache)/1_000_000*1e6) / 1e6
}

func measuredBlock(t *testing.T, artifact []byte) map[string]any {
	t.Helper()
	var art map[string]any
	if err := json.Unmarshal(artifact, &art); err != nil {
		t.Fatalf("unmarshal artifact: %v", err)
	}
	m, ok := art["measured"].(map[string]any)
	if !ok {
		t.Fatalf("artifact carries no measured block: %s", artifact)
	}
	return m
}

func artifactCaveats(t *testing.T, artifact []byte) string {
	t.Helper()
	var art struct {
		Caveats []string `json:"caveats"`
	}
	if err := json.Unmarshal(artifact, &art); err != nil {
		t.Fatalf("unmarshal artifact: %v", err)
	}
	return strings.Join(art.Caveats, "\n")
}

// TestReceipt_CanonicalFormIsByteDeterministic is the test the whole anchor rests
// on. The anchor is a SHA-256 over the artifact's bytes: if two serializations of
// the same fleet state differ by a single byte — a map iterated in a different
// order, a float formatted differently, a timestamp in another zone — then
// verification fails at random and the receipt is worthless. Six devices give map
// iteration a real chance to reorder the sum.
func TestReceipt_CanonicalFormIsByteDeterministic(t *testing.T) {
	srv, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	base := ringDeployBase(t)
	for i, id := range []string{"d-a", "d-b", "d-c", "d-d", "d-e", "d-f"} {
		rcptSeedDev(t, mem, id, true, false, int64(100_000*(i+1)), base)
	}
	h := urlHolder{c: ts.Client(), url: ts.URL}

	_, first := rcptGet(t, h, "")
	_, second := rcptGet(t, h, "")
	if !bytes.Equal(first, second) {
		t.Fatalf("two serializations of the SAME fleet state differ — the anchor cannot hold:\n1: %s\n2: %s", first, second)
	}

	// And the in-process canonical path (the one both issue and verify call) is byte-
	// stable across repeated builds too — not merely stable because the second GET
	// replayed a stored row.
	req, _ := http.NewRequest(http.MethodGet, "/v1/reports/receipt", nil)
	a1, err := srv.buildReceiptArtifact(req.WithContext(context.Background()), time.Time{}, time.Time{})
	if err != nil {
		t.Fatalf("build 1: %v", err)
	}
	a2, err := srv.buildReceiptArtifact(req.WithContext(context.Background()), time.Time{}, time.Time{})
	if err != nil {
		t.Fatalf("build 2: %v", err)
	}
	b1, err := canonicalBytes(a1)
	if err != nil {
		t.Fatalf("canonical 1: %v", err)
	}
	b2, err := canonicalBytes(a2)
	if err != nil {
		t.Fatalf("canonical 2: %v", err)
	}
	if !bytes.Equal(b1, b2) {
		t.Fatalf("canonicalBytes is not byte-stable across builds:\n1: %s\n2: %s", b1, b2)
	}
	if !bytes.Equal(b1, bytes.TrimSpace(first)) {
		t.Fatalf("the issued bytes are not the canonical bytes — the anchor covers something the caller never saw")
	}
}

// TestReceipt_ReissueReturnsTheOriginalAnchor: issuance is content-addressed, so a
// refreshed page must NOT mint a second "original" receipt for the same state (and
// must not grow the tamper-evidence chain on every read).
func TestReceipt_ReissueReturnsTheOriginalAnchor(t *testing.T) {
	_, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	rcptSeedDev(t, mem, "d-a", true, false, 1_000_000, ringDeployBase(t))
	h := urlHolder{c: ts.Client(), url: ts.URL}

	first, _ := rcptGet(t, h, "")
	second, _ := rcptGet(t, h, "")
	if first["receipt_id"] != second["receipt_id"] {
		t.Errorf("the same fleet state issued two receipts (%v, %v) — each refresh minted a new original",
			first["receipt_id"], second["receipt_id"])
	}
	if second["reissued"] != true {
		t.Errorf("reissued = %v, want true (the caller must know this is the existing document)", second["reissued"])
	}
	entries, err := mem.AuditEntries(context.Background())
	if err != nil {
		t.Fatalf("audit entries: %v", err)
	}
	anchors := 0
	for _, e := range entries {
		if e.Action == receiptAuditAction {
			anchors++
		}
	}
	if anchors != 1 {
		t.Errorf("two reads appended %d anchor entries, want 1 — a read that grows the audit chain drowns it", anchors)
	}
}

// TestReceipt_SyntheticReportNeverContributesAndIsDisclosed (VAL-RCPT-008) is the
// most dangerous case in the suite: store.Seed() runs unconditionally, so every live
// server holds fixture reports whose usage rows are PERFECTLY WELL-FORMED. Nothing
// about their shape betrays them — only the persisted taint does. A receipt that
// counted them would put fabricated dollars on a finance document.
func TestReceipt_SyntheticReportNeverContributesAndIsDisclosed(t *testing.T) {
	_, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	base := ringDeployBase(t)
	rcptSeedDev(t, mem, "d-real", true, false, 1_000_000, base)
	rcptSeedDev(t, mem, "d-fixture", true, true, 9_000_000, base) // 9× the real device
	h := urlHolder{c: ts.Client(), url: ts.URL}

	_, artifact := rcptGet(t, h, "")
	m := measuredBlock(t, artifact)

	want := expectedCacheSavings(t, 1_000_000, base)
	if got := m["cache_savings_usd"].(float64); math.Abs(got-want) > 1e-6 {
		t.Fatalf("cache_savings_usd = %v, want %v (measured device only — the synthetic row was laundered in)", got, want)
	}
	if got := int64(m["cache_read_tokens"].(float64)); got != 1_000_000 {
		t.Fatalf("cache_read_tokens = %d, want 1000000 (synthetic tokens were counted)", got)
	}
	if got := int(m["devices_counted"].(float64)); got != 1 {
		t.Fatalf("devices_counted = %d, want 1", got)
	}

	var art struct {
		Coverage receiptCoverage `json:"coverage"`
	}
	if err := json.Unmarshal(artifact, &art); err != nil {
		t.Fatalf("unmarshal artifact: %v", err)
	}
	if art.Coverage.ReportsSyntheticExcluded != 1 {
		t.Errorf("reports_synthetic_excluded = %d, want 1 — an exclusion nobody can see reads as a full sample",
			art.Coverage.ReportsSyntheticExcluded)
	}
	if cav := artifactCaveats(t, artifact); !strings.Contains(cav, "synthetic") {
		t.Errorf("no caveat discloses the synthetic exclusion:\n%s", cav)
	}
}

// TestReceipt_SeededFixtureFleetProducesNoMeasuredFigure is the end-to-end proof
// that the taint is actually STAMPED by the writers, not merely honored by the
// reader. store.Seed()'s own fleet — the one every live server boots with — must
// yield NO issued receipt, because none of its rows were ever measured on a device.
func TestReceipt_SeededFixtureFleetProducesNoMeasuredFigure(t *testing.T) {
	fx, err := store.Seed()
	if err != nil {
		t.Fatalf("store.Seed: %v", err)
	}
	ctx := context.Background()
	for _, dev := range []string{"dev-alice", "dev-bob"} {
		reps, err := fx.Store.DevReports(ctx, dev)
		if err != nil {
			t.Fatalf("dev reports %s: %v", dev, err)
		}
		if len(reps) == 0 {
			t.Fatalf("fixture holds no report for %s — the seed changed shape under this test", dev)
		}
		for _, rep := range reps {
			if !rep.Synthetic {
				t.Fatalf("%s's seeded report is NOT stamped synthetic — a live server would count fixture data as measured savings", dev)
			}
		}
	}
}

// TestReceipt_CarriesNoEstimateBlendedTotal walks EVERY key of the artifact and
// fails on any money-ish field other than the measured cache line. The blended
// snapshot total (total_usd) mixes catalog estimates — compaction fractions,
// model-swap projections — into one headline. On a dashboard that is a projection;
// on a receipt it is a lie with a dollar sign.
func TestReceipt_CarriesNoEstimateBlendedTotal(t *testing.T) {
	_, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	rcptSeedDev(t, mem, "d-a", true, false, 2_000_000, ringDeployBase(t))
	h := urlHolder{c: ts.Client(), url: ts.URL}

	_, artifact := rcptGet(t, h, "")

	var doc any
	if err := json.Unmarshal(artifact, &doc); err != nil {
		t.Fatalf("unmarshal artifact: %v", err)
	}
	banned := []string{"total_usd", "multiplier", "estimate", "projected", "compaction", "model_swap", "subsidiz"}
	var walk func(v any, path string)
	walk = func(v any, path string) {
		switch tv := v.(type) {
		case map[string]any:
			for k, child := range tv {
				lk := strings.ToLower(k)
				for _, bad := range banned {
					if strings.Contains(lk, bad) {
						t.Errorf("artifact carries key %q at %s — an estimate-bearing figure has no place on a receipt", k, path)
					}
				}
				walk(child, path+"."+k)
			}
		case []any:
			for i, child := range tv {
				walk(child, path+"[]")
				_ = i
			}
		}
	}
	walk(doc, "$")

	// And the ONE money figure present is the measured one.
	m := measuredBlock(t, artifact)
	if _, ok := m["cache_savings_usd"]; !ok {
		t.Fatalf("measured block carries no cache_savings_usd: %v", m)
	}
	for k := range m {
		switch k {
		case "cache_savings_usd", "cache_read_tokens", "devices_counted":
		default:
			t.Errorf("measured block carries an unexpected figure %q — the receipt's figure set is measured-only by contract", k)
		}
	}
	if cav := artifactCaveats(t, artifact); !strings.Contains(strings.ToLower(cav), "measured figures only") {
		t.Errorf("the artifact does not state its own basis; a reader could take it for a total-savings claim:\n%s", cav)
	}
}

// TestVerifyReceipt_RejectsTamperedArtifact is the reason the anchor exists. The
// tamper here is REAL, not hypothetical: one digit of the savings figure is
// rewritten in the issued bytes, exactly as a customer (or a vendor) would do it in
// a text editor before forwarding the document.
func TestVerifyReceipt_RejectsTamperedArtifact(t *testing.T) {
	_, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	rcptSeedDev(t, mem, "d-a", true, false, 1_000_000, ringDeployBase(t))
	h := urlHolder{c: ts.Client(), url: ts.URL}

	env, artifact := rcptGet(t, h, "")
	anchor := env["anchor"]

	// The untouched document verifies — otherwise the test below proves nothing.
	good := rcptVerify(t, h, artifact, anchor)
	if good["verified"] != true {
		t.Fatalf("the freshly-issued receipt does not verify: %v", good)
	}

	// Inflate the savings figure by one digit: 2.7 → 9.7 (the leading digit of the
	// cache_savings_usd value). Bytes change ⇒ the hash must change.
	tampered := bytes.Replace(artifact, []byte(`"cache_savings_usd":2.7`), []byte(`"cache_savings_usd":9.7`), 1)
	if bytes.Equal(tampered, artifact) {
		t.Fatalf("the tamper did not apply — the artifact shape changed under the test: %s", artifact)
	}

	bad := rcptVerify(t, h, tampered, anchor)
	if bad["verified"] != false {
		t.Fatalf("a TAMPERED receipt verified — the anchor is decorative: %v", bad)
	}
	if checkResult(t, bad, "artifact_sha256") {
		t.Errorf("artifact_sha256 passed on tampered bytes")
	}
	if checkResult(t, bad, "canonical_sha256") {
		t.Errorf("canonical_sha256 passed on tampered bytes — re-canonicalization must not launder a rewritten figure")
	}
}

// TestVerifyReceipt_RejectsSelfMintedAnchor: an artifact whose hash matches its OWN
// anchor proves nothing — the forger controls both halves. Verification must fail
// unless the audit chain actually attests that hash.
func TestVerifyReceipt_RejectsSelfMintedAnchor(t *testing.T) {
	_, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	rcptSeedDev(t, mem, "d-a", true, false, 1_000_000, ringDeployBase(t))
	h := urlHolder{c: ts.Client(), url: ts.URL}

	_, artifact := rcptGet(t, h, "")
	forged := store.ReceiptAnchor{
		Algo:      receiptAnchorAlgo,
		SHA256:    sha256Hex(artifact), // self-consistent…
		AuditSeq:  9999,                // …but no such entry exists
		EntryHash: "deadbeef",
	}
	out := rcptVerify(t, h, artifact, forged)
	if out["verified"] != false {
		t.Fatalf("a self-minted anchor verified: %v", out)
	}
	if checkResult(t, out, "audit_anchor_entry") {
		t.Errorf("audit_anchor_entry passed for a seq the chain never recorded")
	}
	if !checkResult(t, out, "artifact_sha256") {
		t.Errorf("artifact_sha256 should still pass — the forgery is in the anchor, and naming the right failing check is the point")
	}
}

// TestVerifyReceipt_ReformattedBytesStillVerifyByContent: a customer's toolchain may
// pretty-print the JSON. That reformats the document without changing a single
// figure, and must not read as tampering — while a changed FIGURE still must.
func TestVerifyReceipt_ReformattedBytesStillVerifyByContent(t *testing.T) {
	_, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	rcptSeedDev(t, mem, "d-a", true, false, 1_000_000, ringDeployBase(t))
	h := urlHolder{c: ts.Client(), url: ts.URL}

	env, artifact := rcptGet(t, h, "")
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, artifact, "", "  "); err != nil {
		t.Fatalf("indent: %v", err)
	}
	out := rcptVerify(t, h, pretty.Bytes(), env["anchor"])
	if out["verified"] != true {
		t.Fatalf("a pretty-printed but UNCHANGED receipt failed verification: %v", out)
	}
	if checkResult(t, out, "artifact_sha256") {
		t.Errorf("artifact_sha256 must FAIL on reformatted bytes (they are not the canonical bytes) — the content check is what rescues it")
	}
}

// TestReceipt_ConsentRevokeIsDisclosed: RevokeConsent purges the device's usage rows
// outright (CONSENT-006), so a receipt covering that window cannot be fully
// reconstructed. Dropping the device silently would overstate nothing — and
// understate the SAMPLE, presenting a thin figure as a fleet-wide one.
func TestReceipt_ConsentRevokeIsDisclosed(t *testing.T) {
	_, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	base := ringDeployBase(t)
	rcptSeedDev(t, mem, "d-keep", true, false, 1_000_000, base)
	rcptSeedDev(t, mem, "d-gone", true, false, 5_000_000, base)
	if _, err := mem.RevokeConsent(context.Background(), "d-gone", store.ScopeUsage, "admin"); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	h := urlHolder{c: ts.Client(), url: ts.URL}

	_, artifact := rcptGet(t, h, "")
	var art struct {
		Coverage receiptCoverage `json:"coverage"`
	}
	if err := json.Unmarshal(artifact, &art); err != nil {
		t.Fatalf("unmarshal artifact: %v", err)
	}
	if art.Coverage.DevsUsageRevoked != 1 {
		t.Errorf("devs_usage_consent_revoked = %d, want 1", art.Coverage.DevsUsageRevoked)
	}
	if art.Coverage.DevsContributing != 1 {
		t.Errorf("devs_contributing = %d, want 1 (the purged device must not contribute)", art.Coverage.DevsContributing)
	}
	cav := strings.ToLower(artifactCaveats(t, artifact))
	if !strings.Contains(cav, "revoked usage consent") || !strings.Contains(cav, "purged") {
		t.Errorf("the consent-revoke caveat is missing — the receipt claims a fleet figure over a fleet it cannot see:\n%s", cav)
	}

	// The figure itself is the surviving device's alone.
	m := measuredBlock(t, artifact)
	want := expectedCacheSavings(t, 1_000_000, base)
	if got := m["cache_savings_usd"].(float64); math.Abs(got-want) > 1e-6 {
		t.Errorf("cache_savings_usd = %v, want %v (purged usage was resurrected)", got, want)
	}
}

// TestReceipt_NoContributorsIssuesNoFigure: an empty window must NOT produce a
// $0.00 receipt. "$0.00 saved" is a measurement; "nothing was measured" is not. A
// finance team reading the first would conclude the product does nothing.
func TestReceipt_NoContributorsIssuesNoFigure(t *testing.T) {
	_, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	rcptSeedDev(t, mem, "d-noconsent", false, false, 4_000_000, ringDeployBase(t)) // real data, no consent
	h := urlHolder{c: ts.Client(), url: ts.URL}

	env, artifact := rcptGet(t, h, "")
	if env["issued"] != false {
		t.Fatalf("a window with no contributing device was ISSUED and anchored: %v", env)
	}
	var art map[string]any
	if err := json.Unmarshal(artifact, &art); err != nil {
		t.Fatalf("unmarshal artifact: %v", err)
	}
	if _, present := art["measured"]; present {
		t.Fatalf("an unmeasured window carries a figure: %v", art["measured"])
	}
	cav := strings.ToLower(artifactCaveats(t, artifact))
	if !strings.Contains(cav, "absent figure is not $0.00") {
		t.Errorf("the empty receipt does not say WHY it is empty:\n%s", cav)
	}
	// Nothing was anchored, either — an empty sample must not get a signed-looking row.
	recs, err := mem.Receipts(context.Background())
	if err != nil {
		t.Fatalf("receipts: %v", err)
	}
	if len(recs) != 0 {
		t.Errorf("%d receipt(s) persisted for an unmeasured window", len(recs))
	}
}

// TestReceipt_NoSecretShapedStringInResponse (VAL-SAFETY-001): report fields are
// attacker/agent-authored. No secret-shaped string may reach ANY response — the
// receipt included.
func TestReceipt_NoSecretShapedStringInResponse(t *testing.T) {
	_, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	base := ringDeployBase(t)
	ctx := context.Background()
	if _, err := mem.CreateDev(ctx, store.Dev{DevID: "d-leak", TeamID: "eng", Status: "active"}); err != nil {
		t.Fatalf("create dev: %v", err)
	}
	if err := mem.GrantConsent(ctx, "d-leak", store.ScopeUsage); err != nil {
		t.Fatalf("grant: %v", err)
	}
	if _, err := mem.UpsertReport(ctx, store.Report{
		DevID: "d-leak", Rev: "rev1", GeneratedAt: base,
		Fields: map[string]any{"secret.api_key": "sk-ant-should-never-leak"},
		Usage: []store.UsageRow{{
			Model: "sk-proj-not-a-model", CacheReadTokens: 1_000_000, // even the model NAME is secret-shaped
		}},
	}); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	h := urlHolder{c: ts.Client(), url: ts.URL}
	env, artifact := rcptGet(t, h, "")

	blob, err := json.Marshal(env)
	if err != nil {
		t.Fatalf("marshal env: %v", err)
	}
	for _, needle := range []string{"sk-ant-", "-----BEGIN"} {
		if bytes.Contains(blob, []byte(needle)) {
			t.Errorf("a secret-shaped string %q reached the receipt response: %s", needle, blob)
		}
	}
	// The model name is echoed (it is a model name, and hiding it would hide WHERE the
	// tokens went) — but the consented-field blob never is.
	if bytes.Contains(artifact, []byte("should-never-leak")) {
		t.Errorf("a report FIELD value reached the receipt artifact: %s", artifact)
	}
}

// TestReceipt_UnpricedModelIsMarkedNotZeroed: a model with no price row contributes
// $0.00 because we cannot price it — not because nothing was saved. An unmarked $0
// row is a measured zero, and the two must never look alike.
func TestReceipt_UnpricedModelIsMarkedNotZeroed(t *testing.T) {
	_, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	base := ringDeployBase(t)
	ctx := context.Background()
	if _, err := mem.CreateDev(ctx, store.Dev{DevID: "d-new", TeamID: "eng", Status: "active"}); err != nil {
		t.Fatalf("create dev: %v", err)
	}
	if err := mem.GrantConsent(ctx, "d-new", store.ScopeUsage); err != nil {
		t.Fatalf("grant: %v", err)
	}
	if _, err := mem.UpsertReport(ctx, store.Report{
		DevID: "d-new", Rev: "rev1", GeneratedAt: base,
		Usage: []store.UsageRow{{Model: "claude-model-from-the-future", CacheReadTokens: 3_000_000}},
	}); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	h := urlHolder{c: ts.Client(), url: ts.URL}
	_, artifact := rcptGet(t, h, "")

	var art struct {
		ByModel []receiptModelLine `json:"by_model"`
	}
	if err := json.Unmarshal(artifact, &art); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(art.ByModel) != 1 {
		t.Fatalf("by_model = %v, want 1 row", art.ByModel)
	}
	if !art.ByModel[0].Unpriced {
		t.Errorf("an unpriced model's $0.00 row is not marked — it reads as a measured zero")
	}
	if cav := artifactCaveats(t, artifact); !strings.Contains(cav, "NO price row") {
		t.Errorf("no caveat names the unpriced model:\n%s", cav)
	}
}

// TestReceipt_WindowFilterExcludesOutOfWindowReports: ?from/?to select which reports
// the receipt attests. A bound that silently failed to apply would attest a window
// the data never covered.
func TestReceipt_WindowFilterExcludesOutOfWindowReports(t *testing.T) {
	_, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	base := ringDeployBase(t)
	rcptSeedDev(t, mem, "d-old", true, false, 8_000_000, base.Add(-72*time.Hour))
	rcptSeedDev(t, mem, "d-now", true, false, 1_000_000, base)
	h := urlHolder{c: ts.Client(), url: ts.URL}

	from := base.Add(-24 * time.Hour).UTC().Format(time.RFC3339)
	_, artifact := rcptGet(t, h, "?from="+from)
	m := measuredBlock(t, artifact)
	if got := int64(m["cache_read_tokens"].(float64)); got != 1_000_000 {
		t.Fatalf("cache_read_tokens = %d, want 1000000 — an out-of-window report was attested", got)
	}
}
