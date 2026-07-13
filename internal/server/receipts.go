package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"tokenomics/internal/audit"
	"tokenomics/internal/core/config"
	"tokenomics/internal/core/economics"
	"tokenomics/internal/core/registry"
	"tokenomics/internal/store"
)

// Savings-receipt routes (mission-003, VAL-RCPT-001..008). Store substrate
// (store.Receipt + ReceiptAnchor, audit-chain anchor shape per FORK-3; the
// Report.Synthetic taint field per VAL-RCPT-008) is already landed; this lane
// owns the MEASURED-ONLY figure set (cache savings alone — never the
// estimate-blended TotalUSD), byte-deterministic canonical serialization, the
// AppendAudit anchoring, the verify surface, the consent-revoke caveat, and the
// synthetic-row disclosure (stamping the fixture/devevents writers with the
// taint is also this lane's — the field exists, the writers don't set it yet).
//
//   GET  /v1/reports/receipt         CapReadFleet  (?from=&to=; issues + anchors)
//   POST /v1/reports/receipt/verify  CapReadFleet  compute-only verification of a
//        SUPPLIED artifact against its anchor — deliberately NOT CSRF/idempotency
//        wrapped (writes nothing; the configs-preview precedent)
//
// A receipt is a document a customer hands to their finance team. Every rule
// below exists because breaking it puts a number on that document that nobody
// measured:
//
//   - MEASURED-ONLY. The artifact carries CACHE SAVINGS ALONE — cache-read tokens
//     priced against each model's own configured input and cache-read rates
//     (economics.CacheSavingsUSD, the SINGLE derivation). snapshot.Savings.TotalUSD
//     blends catalog estimates (compaction fraction, model-swap projections) into
//     one headline; it is a projection, not a receipt line, and it appears nowhere
//     here. There is no total field to accidentally fill.
//   - SYNTHETIC ROWS ARE EXCLUDED AND DISCLOSED (VAL-RCPT-008). store.Seed() runs
//     unconditionally, so EVERY live server holds fixture reports whose data is
//     perfectly well-formed — only the persisted taint marker betrays them.
//   - REPORTS ARE NEVER DIFFERENCED OR SUMMED ACROSS TIME. Report.Usage rows are
//     point-in-time CUMULATIVE per-model totals as of GeneratedAt (agent_push.go
//     aggregates the whole snapshot). Summing two reports double-counts; diffing
//     them fabricates a delta nobody measured. Each device contributes exactly its
//     latest non-synthetic report inside the window, and the artifact says so.
//   - THE WINDOW IS DATA-DERIVED WHEN UNSPECIFIED, never clock-derived: a wall-clock
//     `to` would make the same fleet state serialize to different bytes on every
//     call, which would break both the anchor and the dedupe below.
//   - CONSENT-REVOKE CAVEAT. RevokeConsent purges the device's usage rows outright
//     (CONSENT-006), so a receipt covering that window can no longer be fully
//     reconstructed. Silently dropping the device would present a thin sample as a
//     full one — the artifact names the count.

// receiptSchema versions the artifact. A consumer (finance, an auditor, a future
// verifier) branches on it; it is part of the canonical bytes.
const receiptSchema = "tokenomics.receipt/1"

// receiptAnchorAlgo is the only anchor algorithm this server issues or accepts:
// SHA-256 over the canonical bytes, anchored into the hash-chained audit log
// (D-001/FORK-3 — no new key custody). A future real signature is an ADDITIVE
// sibling field, never a reshape of this one (VAL-RCPT-006).
const receiptAnchorAlgo = "sha256+auditchain"

// receiptAuditAction is the audit action the anchor entry carries. Verification
// re-reads it, so it is a contract, not a log string.
const receiptAuditAction = "receipt.issue"

// receiptUSDPrecision rounds every money figure to 1e-6 USD. Float summation
// noise (…0000004) is not a measurement; pinning the precision keeps the bytes
// stable AND keeps the printed figure honest to its own accuracy.
const receiptUSDPrecision = 1e6

func roundUSD(v float64) float64 { return math.Round(v*receiptUSDPrecision) / receiptUSDPrecision }

// receiptWindow is the reported span the artifact attests. From/To are the
// earliest/latest GeneratedAt among CONTRIBUTING reports when the caller does not
// pin them — never time.Now (see the header).
type receiptWindow struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

// receiptFigures is the measured figure set. Cache savings is the ONLY money line
// on a receipt: it is the one number derived end-to-end from reported token
// counts and published prices. It is a pointer on the artifact so that "no device
// contributed" serializes as an ABSENT figure rather than a $0.00 saving that a
// finance team would read as "the product saved us nothing".
type receiptFigures struct {
	CacheSavingsUSD float64 `json:"cache_savings_usd"`
	CacheReadTokens int64   `json:"cache_read_tokens"`
	DevicesCounted  int     `json:"devices_counted"`
}

// receiptModelLine is one per-model row of the figure's derivation, so the total
// is auditable rather than asserted.
type receiptModelLine struct {
	Model           string  `json:"model"`
	CacheReadTokens int64   `json:"cache_read_tokens"`
	CacheSavingsUSD float64 `json:"cache_savings_usd"`
	// Unpriced models have measured tokens but no price row, so they contribute
	// $0.00. Marking the row is the difference between "we saved nothing on this
	// model" and "we cannot price this model".
	Unpriced bool `json:"unpriced,omitempty"`
}

// receiptCoverage is the sample the figure was drawn from. A reader who cannot
// see the sample cannot judge the figure.
type receiptCoverage struct {
	DevsTotal          int `json:"devs_total"`
	DevsConsented      int `json:"devs_consented"`
	DevsContributing   int `json:"devs_contributing"`
	DevsNoUsableReport int `json:"devs_no_usable_report_in_window"`
	// DevsUsageRevoked had their usage rows PURGED on revoke — their contribution
	// to this window is gone and is not reconstructible (CONSENT-006).
	DevsUsageRevoked int `json:"devs_usage_consent_revoked"`
	// ReportsSyntheticExcluded were skipped because their WRITER stamped them
	// synthetic (fixture / dev-events seam) — VAL-RCPT-008.
	ReportsSyntheticExcluded int `json:"reports_synthetic_excluded"`
}

// receiptArtifact is the canonical, hashable document. It is a STRUCT, never a
// map: field order is fixed by declaration, every slice is sorted, every float is
// rounded, every time is UTC — the four ways a receipt's bytes could otherwise
// wobble between two identical serializations and silently break its own anchor.
//
// It carries no issued-at timestamp BY DESIGN: the issue time lives on the audit
// entry (which is trusted and chained), and keeping the clock out of the hashed
// bytes is what makes the same fleet state hash to the same receipt.
type receiptArtifact struct {
	Schema   string             `json:"schema"`
	Window   receiptWindow      `json:"window"`
	Basis    string             `json:"basis"`
	Measured *receiptFigures    `json:"measured,omitempty"`
	ByModel  []receiptModelLine `json:"by_model"`
	Coverage receiptCoverage    `json:"coverage"`
	Caveats  []string           `json:"caveats"`
}

// canonicalBytes serializes the artifact to its ONE canonical byte form.
// json.Marshal over a map-free struct is deterministic; this function is the only
// place the bytes are produced, on both the issue and the verify path, so the two
// can never drift apart.
func canonicalBytes(a receiptArtifact) ([]byte, error) { return json.Marshal(a) }

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// parseReceiptBound parses a ?from=/?to= bound: RFC3339, or a bare YYYY-MM-DD
// date (interpreted UTC). A bound we cannot parse is a 400, never a silently
// ignored filter — a receipt over the wrong window is a wrong receipt.
func parseReceiptBound(v string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t.UTC(), nil
	}
	t, err := time.Parse("2006-01-02", v)
	if err != nil {
		return time.Time{}, err
	}
	return t.UTC(), nil
}

// latestUsableInWindow picks the device's newest NON-SYNTHETIC report whose
// GeneratedAt lies inside [from,to] (zero bounds = unbounded), and counts the
// synthetic rows it skipped. Exactly ONE report per device is ever used — see the
// no-differencing rule in the header.
func latestUsableInWindow(reps []store.Report, from, to time.Time) (store.Report, int, bool) {
	skipped := 0
	for i := len(reps) - 1; i >= 0; i-- {
		rep := reps[i]
		if !from.IsZero() && rep.GeneratedAt.Before(from) {
			continue
		}
		if !to.IsZero() && rep.GeneratedAt.After(to) {
			continue
		}
		if rep.Synthetic {
			skipped++ // counted, not silently dropped
			continue
		}
		return rep, skipped, true
	}
	return store.Report{}, skipped, false
}

// modelAgg accumulates one model's measured cache-read tokens across the fleet.
type modelAgg struct {
	tokens int64
	// records keep each contributing row with its own report timestamp, because
	// pricing is DATE-AWARE: collapsing them to one timestamp would silently
	// re-price a device's tokens at another device's report date.
	records []registry.UsageRecord
}

// buildReceiptArtifact derives the receipt from the store. It is a pure read; the
// caller decides whether the result is worth anchoring.
func (s *Server) buildReceiptArtifact(r *http.Request, from, to time.Time) (receiptArtifact, error) {
	ctx := r.Context()
	var cov receiptCoverage

	devs, err := s.store.Devs(ctx)
	if err != nil {
		return receiptArtifact{}, err
	}
	cov.DevsTotal = len(devs)
	sort.Slice(devs, func(i, j int) bool { return devs[i].DevID < devs[j].DevID }) // deterministic summation order

	byModel := map[string]*modelAgg{}
	var winFrom, winTo time.Time

	for _, d := range devs {
		// A device that REVOKED usage consent had its usage rows purged (CONSENT-006).
		// It is not merely "not consented": its past contribution to this window is
		// unrecoverable, and the receipt must say so rather than quietly shrink.
		if cs, err := s.store.Consents(ctx, d.DevID); err == nil {
			for _, c := range cs {
				if c.Scope == store.ScopeUsage && c.RevokedAt != nil {
					cov.DevsUsageRevoked++
					break
				}
			}
		}

		granted, err := s.store.HasConsent(ctx, d.DevID, store.ScopeUsage)
		if err != nil {
			return receiptArtifact{}, err
		}
		if !granted {
			continue // no usage consent → contributes nothing (derivation, not collection)
		}
		cov.DevsConsented++

		reps, err := s.store.DevReports(ctx, d.DevID)
		if err != nil {
			continue
		}
		rep, skipped, ok := latestUsableInWindow(reps, from, to)
		cov.ReportsSyntheticExcluded += skipped
		if !ok || len(rep.Usage) == 0 {
			cov.DevsNoUsableReport++
			continue
		}
		cov.DevsContributing++

		if winFrom.IsZero() || rep.GeneratedAt.Before(winFrom) {
			winFrom = rep.GeneratedAt
		}
		if winTo.IsZero() || rep.GeneratedAt.After(winTo) {
			winTo = rep.GeneratedAt
		}

		for _, row := range rep.Usage {
			if row.CacheReadTokens <= 0 {
				continue // no cache read → no cache saving. Never a fabricated row.
			}
			a := byModel[row.Model]
			if a == nil {
				a = &modelAgg{}
				byModel[row.Model] = a
			}
			a.tokens += row.CacheReadTokens
			a.records = append(a.records, registry.UsageRecord{
				Model:           row.Model,
				Timestamp:       rep.GeneratedAt.UTC(),
				CacheReadTokens: row.CacheReadTokens,
			})
		}
	}

	// ---- The figure: measured cache savings, and nothing else ------------------
	models := make([]string, 0, len(byModel))
	for m := range byModel {
		models = append(models, m)
	}
	sort.Strings(models)

	lines := make([]receiptModelLine, 0, len(models))
	var totalUSD float64
	var totalTokens int64
	var unpriced []string
	for _, m := range models {
		a := byModel[m]
		// economics.CacheSavingsUSD is THE derivation (Σ cache_read × (price_in −
		// price_cache_read), date-aware, per model). Reimplementing it here would fork
		// the pricing engine — the classic way a receipt drifts from the product's own
		// number.
		usd := roundUSD(economics.CacheSavingsUSD(usageCostConfig, a.records))
		line := receiptModelLine{Model: m, CacheReadTokens: a.tokens, CacheSavingsUSD: usd}
		if !modelIsPriced(m, a.records) {
			line.Unpriced = true
			unpriced = append(unpriced, m)
		}
		lines = append(lines, line)
		totalUSD += usd
		totalTokens += a.tokens
	}
	totalUSD = roundUSD(totalUSD)

	// A caller-pinned window is the attested window; otherwise the window is the
	// span of the reports that actually contributed (data-derived, not clock-derived).
	win := receiptWindow{From: winFrom.UTC(), To: winTo.UTC()}
	if !from.IsZero() {
		win.From = from.UTC()
	}
	if !to.IsZero() {
		win.To = to.UTC()
	}

	art := receiptArtifact{
		Schema: receiptSchema,
		Window: win,
		Basis: "measured cache savings only: Σ cache_read_tokens × (input_price − cache_read_price) per model, " +
			"priced at each contributing report's generated_at. No estimate, multiplier, projection or catalog band " +
			"is blended in — the estimate-bearing total (snapshot savings total_usd) is deliberately absent.",
		ByModel:  lines,
		Coverage: cov,
		Caveats:  receiptCaveats(cov, unpriced),
	}
	if cov.DevsContributing > 0 {
		art.Measured = &receiptFigures{
			CacheSavingsUSD: totalUSD,
			CacheReadTokens: totalTokens,
			DevicesCounted:  cov.DevsContributing,
		}
	}
	return art, nil
}

// modelIsPriced reports whether the pricing catalog has a row for the model at the
// contributing report dates. An unpriced model's real tokens contribute $0.00 to
// the figure — surfacing that is the difference between a measured zero and a
// missing price row.
func modelIsPriced(model string, recs []registry.UsageRecord) bool {
	for _, rec := range recs {
		if _, err := usageCostConfig.CostUSD(model, rec.Timestamp,
			config.Usage{InputTokens: 1_000_000}, config.CostOptions{}); err == nil {
			return true
		}
	}
	return false
}

// receiptCaveats is the artifact's honesty ledger. The first two entries are
// UNCONDITIONAL: they state what the figure is and what it deliberately is not,
// so a receipt cannot be read as a total-savings claim even by someone who never
// saw this code. The rest fire only when they are true.
func receiptCaveats(cov receiptCoverage, unpriced []string) []string {
	out := []string{
		"MEASURED FIGURES ONLY: this receipt carries cache savings — the one savings figure derived end-to-end " +
			"from reported token counts and published per-model prices. Estimate-based savings (compaction, model-swap, " +
			"plan-subsidy projections) and the blended savings total are NOT on this receipt at any value.",
		"Each device contributes exactly ONE report — its latest non-synthetic report inside the window. Report usage " +
			"rows are point-in-time cumulative totals, so reports are never summed or differenced across time: summing " +
			"would double-count and differencing would fabricate a delta nobody measured.",
	}
	if cov.ReportsSyntheticExcluded > 0 {
		out = append(out, plural(cov.ReportsSyntheticExcluded, "synthetic (fixture / dev-events) report was", "synthetic (fixture / dev-events) reports were")+
			" excluded from every figure on this receipt: their data is well-formed but was never measured on a real device.")
	}
	if cov.DevsUsageRevoked > 0 {
		out = append(out, plural(cov.DevsUsageRevoked, "device has", "devices have")+
			" revoked usage consent. Their usage rows were PURGED on revoke, so their contribution to this window "+
			"cannot be reconstructed — the sample behind this figure is thinner than the fleet, and no attempt was "+
			"made to estimate what was lost.")
	}
	if cov.DevsConsented < cov.DevsTotal {
		out = append(out, plural(cov.DevsTotal-cov.DevsConsented, "device does", "devices do")+
			" not currently grant usage consent and contribute nothing to this figure.")
	}
	if len(unpriced) > 0 {
		sorted := append([]string(nil), unpriced...)
		sort.Strings(sorted)
		out = append(out, "these models carry measured cache-read tokens but have NO price row, so they contribute "+
			"$0.00 to the figure (a missing price, not a measured zero): "+strings.Join(sorted, ", "))
	}
	if cov.DevsContributing == 0 {
		out = append(out, "NO device contributed measured usage in this window, so no savings figure is stated. "+
			"An absent figure is not $0.00 — nothing was measured to attest.")
	}
	return out
}

func plural(n int, one, many string) string {
	word := many
	if n == 1 {
		word = one
	}
	return strconv.Itoa(n) + " " + word
}

// handleReceipt serves GET /v1/reports/receipt: it derives the measured receipt,
// ISSUES it (persist + audit-chain anchor) and returns the canonical bytes with
// their anchor.
//
// Issuance is CONTENT-ADDRESSED and therefore idempotent: the same fleet state
// canonicalizes to the same bytes, so a repeat GET returns the EXISTING receipt
// and its original anchor instead of appending a fresh audit row. A read that
// grew the tamper-evidence chain on every refresh would drown the chain it is
// supposed to protect.
//
// A window with NO contributing device is NOT issued: there is nothing measured to
// attest, and anchoring a figureless artifact would dress an empty sample up as a
// signed document.
func (s *Server) handleReceipt(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapReadFleet)
	if !ok {
		return
	}

	var from, to time.Time
	if v := r.URL.Query().Get("from"); v != "" {
		t, err := parseReceiptBound(v)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "from must be RFC3339 or YYYY-MM-DD")
			return
		}
		from = t
	}
	if v := r.URL.Query().Get("to"); v != "" {
		t, err := parseReceiptBound(v)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "to must be RFC3339 or YYYY-MM-DD")
			return
		}
		to = t
	}
	if !from.IsZero() && !to.IsZero() && to.Before(from) {
		writeError(w, r, http.StatusBadRequest, "to must not precede from")
		return
	}

	art, err := s.buildReceiptArtifact(r, from, to)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "receipt derivation failed")
		return
	}
	body, err := canonicalBytes(art)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "receipt serialization failed")
		return
	}

	if art.Measured == nil {
		// Honest empty: the artifact (with its coverage + caveats) is still returned so
		// the caller can see WHY there is no figure — but it is not issued or anchored.
		writeJSON(w, r, http.StatusOK, map[string]any{
			"issued":   false,
			"reason":   "no device contributed measured usage in this window — nothing to attest",
			"artifact": json.RawMessage(body),
		})
		return
	}

	sha := sha256Hex(body)

	// Content-addressed reuse: identical bytes ⇒ the receipt already exists, anchor
	// and all. Re-anchoring the same document would mint a second "original".
	if existing, found, err := s.findReceiptBySHA(r, sha); err == nil && found {
		writeJSON(w, r, http.StatusOK, receiptResponse(existing, true))
		return
	}

	// The anchor rides the event bus, like every other audited mutation (VAL-AUDIT-002:
	// ONE audit write path). It publishes synchronously and returns the SEALED entry —
	// seq + entry_hash — which is what an anchor actually is; a receipt pinned to
	// anything less is not anchored to the chain. (This handler originally called
	// store.AppendAudit directly because auditSink discarded the entry. Rather than
	// keep a second audit path — the exact divergence the bus was built to abolish —
	// busResult now carries the entry back.) The entry records the receipt's SHA-256,
	// which is what verification re-reads.
	res := s.bus.publish(r.Context(), Event{
		Kind:   receiptAuditAction,
		Target: sha,
		Actor:  p.Sub,
		Role:   string(p.Role),
		Detail: map[string]string{"sha256": sha, "algo": receiptAnchorAlgo},
		Audit:  true,
	})
	if res.auditEntry == nil {
		writeError(w, r, http.StatusInternalServerError, "receipt anchoring failed")
		return
	}
	entry := *res.auditEntry

	rec, err := s.store.PutReceipt(r.Context(), store.Receipt{
		From:      art.Window.From,
		To:        art.Window.To,
		Body:      json.RawMessage(body), // VERBATIM canonical bytes — never re-serialized
		Anchor:    store.ReceiptAnchor{Algo: receiptAnchorAlgo, SHA256: sha, AuditSeq: entry.Seq, EntryHash: entry.EntryHash},
		CreatedBy: p.Sub,
		CreatedAt: s.now().UTC(),
	})
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "receipt persist failed")
		return
	}
	writeJSON(w, r, http.StatusOK, receiptResponse(rec, false))
}

// findReceiptBySHA looks for an already-issued receipt with these exact canonical
// bytes.
func (s *Server) findReceiptBySHA(r *http.Request, sha string) (store.Receipt, bool, error) {
	recs, err := s.store.Receipts(r.Context())
	if err != nil {
		return store.Receipt{}, false, err
	}
	for _, rec := range recs {
		if rec.Anchor.SHA256 == sha {
			return rec, true, nil
		}
	}
	return store.Receipt{}, false, nil
}

func receiptResponse(rec store.Receipt, reissued bool) map[string]any {
	return map[string]any{
		"issued":     true,
		"reissued":   reissued, // true ⇒ identical bytes already existed; the ORIGINAL anchor is returned
		"receipt_id": rec.ID,
		"created_at": rec.CreatedAt.UTC(),
		"artifact":   json.RawMessage(rec.Body),
		"anchor":     rec.Anchor,
		"verify": "POST /v1/reports/receipt/verify with {\"artifact\":<these exact bytes>,\"anchor\":<this anchor>} — " +
			"the check is compute-only and writes nothing",
	}
}

// verifyRequest is a SUPPLIED artifact plus the anchor it claims. artifact is
// json.RawMessage so the caller's EXACT bytes reach the hash — re-serializing them
// server-side would hash our own rendering rather than the document the customer
// holds, which is precisely the check being asked for.
type verifyRequest struct {
	Artifact json.RawMessage     `json:"artifact"`
	Anchor   store.ReceiptAnchor `json:"anchor"`
}

// verifyCheck is one named, individually-failing check. A single boolean would
// tell a customer "your receipt is invalid" without telling them WHICH claim broke.
type verifyCheck struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

// handleVerifyReceipt serves POST /v1/reports/receipt/verify. It is COMPUTE-ONLY:
// it takes an artifact the caller supplies, recomputes its hash, and checks that
// hash against the audit chain. It writes NOTHING — which is why it is deliberately
// not CSRF/idempotency wrapped (the configs-preview precedent). A POST here is a
// read with a body.
func (s *Server) handleVerifyReceipt(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}
	var req verifyRequest
	if err := decodeJSON(r, &req); err != nil {
		writeBodyError(w, r, err)
		return
	}
	if len(req.Artifact) == 0 {
		writeError(w, r, http.StatusBadRequest, "artifact is required")
		return
	}

	checks := make([]verifyCheck, 0, 5)

	// 1. Algorithm. An anchor whose algo we do not implement is not "probably fine".
	algoOK := req.Anchor.Algo == receiptAnchorAlgo
	checks = append(checks, verifyCheck{
		Name: "anchor_algo", OK: algoOK,
		Detail: "expected " + receiptAnchorAlgo + ", got " + shortSafe(req.Anchor.Algo),
	})

	// 2. The bytes AS SUPPLIED. This is the real tamper check: one flipped digit in
	// the savings figure changes this hash.
	rawSHA := sha256Hex(req.Artifact)
	rawOK := rawSHA == req.Anchor.SHA256
	checks = append(checks, verifyCheck{
		Name: "artifact_sha256", OK: rawOK,
		Detail: "sha256 of the supplied bytes = " + rawSHA,
	})

	// 3. The bytes RE-CANONICALIZED. A pretty-printer or a JSON round-trip in the
	// customer's toolchain reformats the document without changing its content; that
	// must not read as tampering. Strict decode (unknown field ⇒ fail) then re-marshal
	// through the ONE canonical path: if that hashes to the anchor, the CONTENT is the
	// anchored content even though the transport bytes differ.
	canonOK := false
	canonDetail := ""
	var supplied receiptArtifact
	if err := strictDecodeArtifact(req.Artifact, &supplied); err != nil {
		canonDetail = "supplied artifact is not a well-formed receipt document"
	} else if cb, err := canonicalBytes(supplied); err == nil {
		canonSHA := sha256Hex(cb)
		canonOK = canonSHA == req.Anchor.SHA256
		canonDetail = "sha256 of the canonical re-serialization = " + canonSHA
		if canonOK && !rawOK {
			canonDetail += " (the supplied bytes were reformatted, not canonical — content still matches the anchor)"
		}
	}
	checks = append(checks, verifyCheck{Name: "canonical_sha256", OK: canonOK, Detail: canonDetail})

	// 4. The anchor's audit entry: it must exist, chain-hash as claimed, and name this
	// receipt's SHA. Without this, an attacker could hand over a self-consistent
	// artifact+anchor pair they minted themselves.
	entryOK, entryDetail := s.verifyAnchorEntry(r, req.Anchor)
	checks = append(checks, verifyCheck{Name: "audit_anchor_entry", OK: entryOK, Detail: entryDetail})

	// 5. The chain itself. An intact hash chain is what makes the anchor evidence
	// rather than an assertion.
	chainOK, chainDetail := s.verifyAuditChainIntact(r)
	checks = append(checks, verifyCheck{Name: "audit_chain_intact", OK: chainOK, Detail: chainDetail})

	verified := algoOK && canonOK && entryOK && chainOK
	writeJSON(w, r, http.StatusOK, map[string]any{
		"verified": verified,
		"checks":   checks,
		"note": "compute-only verification of the SUPPLIED artifact against its anchor — nothing was written, " +
			"and this endpoint never re-derives the figure (a receipt is verified against what was anchored, " +
			"not against today's data)",
	})
}

// strictDecodeArtifact decodes into the canonical struct with DisallowUnknownFields:
// an artifact carrying a field this schema does not define is NOT the document that
// was anchored, and quietly ignoring the extra field is how a smuggled line item
// would survive verification.
func strictDecodeArtifact(b []byte, out *receiptArtifact) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	return dec.Decode(out)
}

func (s *Server) verifyAnchorEntry(r *http.Request, anchor store.ReceiptAnchor) (bool, string) {
	entries, err := s.store.AuditEntries(r.Context())
	if err != nil {
		return false, "audit chain unreadable"
	}
	for _, e := range entries {
		if e.Seq != anchor.AuditSeq {
			continue
		}
		if e.Action != receiptAuditAction {
			return false, "audit entry at this seq is not a receipt anchor"
		}
		if e.EntryHash != anchor.EntryHash {
			return false, "audit entry hash does not match the anchor"
		}
		if e.Detail["sha256"] != anchor.SHA256 {
			return false, "the anchoring audit entry attests a different receipt hash"
		}
		return true, "anchored by audit entry seq " + strconv.FormatInt(e.Seq, 10)
	}
	return false, "no audit entry at the anchor's seq — this receipt was not issued by this server"
}

func (s *Server) verifyAuditChainIntact(r *http.Request) (bool, string) {
	entries, err := s.store.AuditEntries(r.Context())
	if err != nil {
		return false, "audit chain unreadable"
	}
	if at, ok := audit.VerifyChain(entries); !ok {
		return false, "audit chain is BROKEN at index " + strconv.Itoa(at) + " — anchors cannot be trusted"
	}
	return true, "audit chain intact"
}

// shortSafe bounds an echoed caller-supplied string so a verify response cannot be
// used to reflect an arbitrary blob back through the API.
func shortSafe(v string) string {
	const max = 32
	if len(v) > max {
		return v[:max] + "…"
	}
	if v == "" {
		return "(empty)"
	}
	return v
}
