package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"sort"
	"time"

	"tokenomics/internal/core/config"
	"tokenomics/internal/store"
)

// tsModelUsage is one per-model row of a timeseries bucket. Cost is a pointer so an
// UNPRICED model omits it entirely (honest "—", never a fabricated zero, matching
// the per-dev usage projection). It mirrors devModelUsage's honesty contract.
type tsModelUsage struct {
	Model        string       `json:"model"`
	InputTokens  int64        `json:"input_tokens"`
	OutputTokens int64        `json:"output_tokens"`
	TotalTokens  int64        `json:"total_tokens"`
	Cost         *moneyAmount `json:"cost,omitempty"`
}

// tsBucket is one time bucket of the fleet usage series: the bucket's UTC start,
// the fleet-summed tokens SAMPLED in that bucket, the derived cost for the priced
// portion, and the per-model ("by section") breakdown. Cost/ByModel are the finest
// grain the store retains (per model), and both are OMITTED when no contributing
// report carries per-model usage rows — the honest thin-report reality, never a
// fabricated split (PRIV-001).
type tsBucket struct {
	BucketStart time.Time      `json:"bucket_start"`
	TotalTokens int64          `json:"total_tokens"`
	Cost        *moneyAmount   `json:"cost,omitempty"`
	ByModel     []tsModelUsage `json:"by_model,omitempty"`
}

// tsCoverage is the honest data-freshness stamp the UI renders (VAL-FLEET-030-style
// window honesty). Status is "complete" when retained report history reaches back
// to or before the requested `from`, else "partial" — the store keeps sampled
// snapshots, so a `partial` series is a genuine gap, never padded. Since is the
// earliest retained report among the contributing (usage-consenting) devices.
type tsCoverage struct {
	Status string     `json:"status"`
	Since  *time.Time `json:"since,omitempty"`
}

// timeseriesReport is the GET /v1/fleet/usage/timeseries body. Series is the
// per-bucket fleet roll-up over [from,to] at the requested bucket. Metric is
// "sampled": each point is the fleet SUM of every device's latest report within
// the bucket — the store retains point-in-time snapshots, so this is an observed
// sample, NOT a reconstructed spend-rate (no fabricated deltas). Total is the full
// bucket count and NextCursor pages it (ADDITIVE — default is the full series).
type timeseriesReport struct {
	Series     []tsBucket `json:"series"`
	From       time.Time  `json:"from"`
	To         time.Time  `json:"to"`
	Bucket     string     `json:"bucket"`
	Metric     string     `json:"metric"`
	Coverage   tsCoverage `json:"coverage"`
	Total      int        `json:"total"`
	NextCursor string     `json:"next_cursor,omitempty"`
}

// bucketDur maps a ?bucket= label to its fixed truncation width. Only fixed-width
// buckets are offered (calendar months are not a fixed duration); an unknown label
// falls back to "day" — forward-tolerant, never a 4xx (matches pageParams).
func bucketDur(label string) (string, time.Duration) {
	switch label {
	case "hour":
		return "hour", time.Hour
	case "week":
		return "week", 7 * 24 * time.Hour
	default:
		return "day", 24 * time.Hour
	}
}

// parseTSTime accepts an RFC3339 instant or a bare YYYY-MM-DD date (interpreted as
// UTC midnight). A blank or unparseable value returns (fallback, false) — the
// forward-tolerant default, never a hard rejection.
func parseTSTime(q string, fallback time.Time) (time.Time, bool) {
	if q == "" {
		return fallback, false
	}
	if t, err := time.Parse(time.RFC3339, q); err == nil {
		return t.UTC(), true
	}
	if t, err := time.Parse("2006-01-02", q); err == nil {
		return t.UTC(), true
	}
	return fallback, false
}

// tsAgg accumulates one bucket's fleet roll-up as devices are folded in. byModel
// holds per-model summed token types (priced once at render, at the bucket start);
// totalTokens includes BOTH the per-model-attributed tokens and the scalar-only
// fallback tokens from thin reports that carry no per-model rows.
type tsAgg struct {
	byModel     map[string]*config.Usage
	totalTokens int64
}

// handleFleetUsageTimeseries serves GET /v1/fleet/usage/timeseries: a per-bucket
// fleet usage/cost series DERIVED from retained report history (RES-11b keeps every
// (dev_id, generated_at) row; DevReports returns them time-ordered). For each
// usage-consenting device, the LATEST report within a bucket is its sampled state;
// tokens are summed across the fleet and cost is DERIVED server-side via
// config.CostUSD (PRIV-001) — a device without `usage` consent contributes nothing.
// The series is aggregate-only (no per-dev rows), so it is auditor-safe with no PII
// carve-out. Pagination + ETag are ADDITIVE, mirroring handleFleetVersions.
func (s *Server) handleFleetUsageTimeseries(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}

	now := s.now()
	bucketLabel, dur := bucketDur(r.URL.Query().Get("bucket"))
	to, _ := parseTSTime(r.URL.Query().Get("to"), now)
	from, _ := parseTSTime(r.URL.Query().Get("from"), to.Add(-time.Duration(dailySeriesTSDays)*24*time.Hour))
	// Tolerate an inverted range by swapping — never a 4xx (forward-tolerant).
	if from.After(to) {
		from, to = to, from
	}

	devs, err := s.store.Devs(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "device list failed")
		return
	}

	buckets := map[int64]*tsAgg{}
	var earliest time.Time // earliest retained report among contributing devices
	haveData := false
	for _, d := range devs {
		granted, err := s.store.HasConsent(r.Context(), d.DevID, store.ScopeUsage)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "consent lookup failed")
			return
		}
		if !granted {
			continue // no usage consent → contributes nothing (derivation, not collection)
		}
		reports, err := s.store.DevReports(r.Context(), d.DevID)
		if err != nil {
			continue
		}
		// Collapse to the LATEST report per bucket for this device (its sampled state
		// in that bucket) so re-sends of a near-identical cumulative snapshot within a
		// bucket are not double-counted. DevReports is ascending by GeneratedAt, so a
		// later row for the same bucket key simply overwrites the earlier one.
		latest := map[int64]store.Report{}
		for _, rep := range reports {
			g := rep.GeneratedAt
			if g.IsZero() {
				continue
			}
			if !earliest.IsZero() {
				if g.Before(earliest) {
					earliest = g
				}
			} else {
				earliest = g
			}
			haveData = true
			if g.Before(from) || g.After(to) {
				continue
			}
			key := g.UTC().Truncate(dur).Unix()
			latest[key] = rep // ascending order ⇒ last write wins = newest in bucket
		}
		for key, rep := range latest {
			a := buckets[key]
			if a == nil {
				a = &tsAgg{byModel: map[string]*config.Usage{}}
				buckets[key] = a
			}
			foldSample(a, rep)
		}
	}

	priceAt := func(model string, u *config.Usage, at time.Time) (float64, bool) {
		c, err := usageCostConfig.CostUSD(model, at, *u, config.CostOptions{})
		if err != nil {
			return 0, false
		}
		return c, true
	}

	series := make([]tsBucket, 0, len(buckets))
	for key, a := range buckets {
		start := time.Unix(key, 0).UTC()
		b := tsBucket{BucketStart: start, TotalTokens: a.totalTokens}
		models := make([]string, 0, len(a.byModel))
		for m := range a.byModel {
			models = append(models, m)
		}
		sort.Strings(models)
		var bucketCost float64
		var anyPriced bool
		for _, m := range models {
			u := a.byModel[m]
			tokens := u.InputTokens + u.OutputTokens + u.CacheReadTokens +
				u.CacheWrite5mTokens + u.CacheWrite1hTokens
			row := tsModelUsage{
				Model: m, InputTokens: u.InputTokens,
				OutputTokens: u.OutputTokens, TotalTokens: tokens,
			}
			if c, ok := priceAt(m, u, start); ok {
				row.Cost = &moneyAmount{Amount: c, Currency: "USD"}
				bucketCost += c
				anyPriced = true
			}
			b.ByModel = append(b.ByModel, row)
		}
		if anyPriced {
			b.Cost = &moneyAmount{Amount: bucketCost, Currency: "USD"}
		}
		series = append(series, b)
	}
	sort.Slice(series, func(i, j int) bool { return series[i].BucketStart.Before(series[j].BucketStart) })

	cov := tsCoverage{Status: "complete"}
	if !haveData || earliest.After(from) {
		cov.Status = "partial"
	}
	if haveData {
		e := earliest
		cov.Since = &e
	}

	out := timeseriesReport{
		Series: series, From: from, To: to, Bucket: bucketLabel,
		Metric: "sampled", Coverage: cov, Total: len(series),
	}

	// Content-addressed ETag over the FULL series + coverage + window (cheap — the
	// series is already built). Describes the full set so it stays a stable
	// conditional-GET validator regardless of the page window (VAL-PAGINATION-001).
	etag := tsETag(out)
	if match := r.Header.Get("If-None-Match"); match != "" && match == etag {
		w.Header().Set("ETag", etag)
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "no-cache")

	// Default (no ?limit=): the full series. A ?limit= caller pages the bucket list;
	// total/coverage/etag stay full-set descriptors.
	if r.URL.Query().Has("limit") {
		off, lim := pageParams(r)
		page, next := pageSlice(series, off, lim)
		out.Series = page
		out.NextCursor = next
	}
	writeJSON(w, r, http.StatusOK, out)
}

// dailySeriesTSDays is the default trailing window (days) when no ?from= is given —
// matches the core engine's ~2-week daily-series window so the fleet series and the
// per-device sparkline share a horizon.
const dailySeriesTSDays = 14

// foldSample folds one device's in-bucket sampled report into a bucket aggregate.
// Per-model usage rows drive by_model + cost (config.Usage mirrors UsageRow so cost
// is DERIVED, never sent — PRIV-001). A THIN report with no per-model rows still
// contributes its scalar total via the consented usage.records.total field, so the
// fleet token line is honest even when cost cannot be attributed.
func foldSample(a *tsAgg, rep store.Report) {
	if len(rep.Usage) > 0 {
		for _, row := range rep.Usage {
			u := a.byModel[row.Model]
			if u == nil {
				u = &config.Usage{}
				a.byModel[row.Model] = u
			}
			u.InputTokens += row.InputTokens
			u.OutputTokens += row.OutputTokens
			u.CacheReadTokens += row.CacheReadTokens
			u.CacheWrite5mTokens += row.CacheWrite5mTokens
			u.CacheWrite1hTokens += row.CacheWrite1hTokens
			a.totalTokens += row.InputTokens + row.OutputTokens + row.CacheReadTokens +
				row.CacheWrite5mTokens + row.CacheWrite1hTokens
		}
		return
	}
	// Thin-report fallback: the consented scalar cumulative token total. It cannot be
	// priced (no per-model split), so it feeds tokens only.
	a.totalTokens += reportScalarTokens(rep)
}

// reportScalarTokens reads the consented `usage.records.total` scalar from a
// report's field map (the field the live agent emits — a cumulative input+output
// token count). Absent/other-typed ⇒ 0.
func reportScalarTokens(rep store.Report) int64 {
	switch v := rep.Fields["usage.records.total"].(type) {
	case int64:
		return v
	case int:
		return int64(v)
	case float64:
		return int64(v)
	case json.Number:
		n, _ := v.Int64()
		return n
	default:
		return 0
	}
}

// tsETag returns a stable content hash over the full timeseries payload (series +
// coverage + window + bucket). Pagination fields are excluded so the ETag describes
// the full set regardless of the page window.
func tsETag(out timeseriesReport) string {
	fp := struct {
		Series   []tsBucket `json:"s"`
		From     time.Time  `json:"f"`
		To       time.Time  `json:"t"`
		Bucket   string     `json:"b"`
		Coverage tsCoverage `json:"c"`
	}{out.Series, out.From, out.To, out.Bucket, out.Coverage}
	b, err := json.Marshal(fp)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return `"` + hex.EncodeToString(sum[:]) + `"`
}
