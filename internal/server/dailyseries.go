package server

import (
	"bytes"
	"encoding/json"
	"time"

	"tokenomics/internal/core/snapshot"
	"tokenomics/internal/store"
)

// The shared usage.daily_series reader (mission-003, W-FOUND — consumed by
// W-ANOM and W-MEASURED so the two lanes run in parallel; VAL-ANOM-001 /
// VAL-DAILY-001/002).
//
// rep.Fields["usage.daily_series"] carries the engine-computed trailing daily
// usage series — []snapshot.DailyPoint{date,tokens,cost_usd}, 14 calendar days,
// zero-filled (engine/usage.go) — stored verbatim at ingest and, until this
// mission, read by NO handler.
//
// STRICTNESS IS THE CONTRACT: the always-run store fixture writes the WRONG
// SHAPE under this exact key ([]int{1,2,3}, fixture.go) and store.Seed() is
// unconditional, so every live server holds at least one malformed, fabricated
// series. A non-conforming value is REJECTED — the device contributes NOTHING
// and callers surface an honest coverage note. It is never coerced, truncated,
// or read positionally.
//
// Zero-filled days are REAL series members (stable 14-day window) but are not
// measured troughs — callers must mark them, never render them as $0 spend.

// dailySeriesKey is the consented report field the series rides under
// (usage scope; wire.ReportFields).
const dailySeriesKey = "usage.daily_series"

// dailySeriesStatus classifies one device report's daily-series read.
type dailySeriesStatus int

const (
	// dailySeriesAbsent: the field is missing, null, or an empty (but
	// well-formed) series — the device contributes nothing, silently.
	dailySeriesAbsent dailySeriesStatus = iota
	// dailySeriesOK: a conforming, validated []snapshot.DailyPoint.
	dailySeriesOK
	// dailySeriesMalformed: the field exists but does not conform — the device
	// contributes nothing and the caller MUST surface an honest coverage note
	// (this is the always-seeded fixture's []int{1,2,3} case).
	dailySeriesMalformed
)

// devDailySeries decodes rep.Fields["usage.daily_series"] into a validated
// []snapshot.DailyPoint. The decode is STRICT: it re-marshals the stored value
// and unmarshals with DisallowUnknownFields, then validates every point (a
// parseable YYYY-MM-DD date, non-negative tokens and cost). Any deviation is
// dailySeriesMalformed with a nil series — never a coerced partial read.
//
// NOTE (VAL-ANOM-001): this reader is the ONLY sanctioned per-day input. Do NOT
// derive per-day spend by summing or differencing /v1/fleet/usage/timeseries
// buckets — those are point-in-time sampled snapshots, and diffing them
// fabricates deltas that were never measured.
func devDailySeries(rep store.Report) ([]snapshot.DailyPoint, dailySeriesStatus) {
	raw, present := rep.Fields[dailySeriesKey]
	if !present || raw == nil {
		return nil, dailySeriesAbsent
	}
	// Re-marshal whatever the ingest stored (post-JSON []any values, or typed Go
	// values written by fixtures) so one strict decoder judges both.
	b, err := json.Marshal(raw)
	if err != nil {
		return nil, dailySeriesMalformed
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var pts []snapshot.DailyPoint
	if err := dec.Decode(&pts); err != nil {
		return nil, dailySeriesMalformed
	}
	for _, p := range pts {
		if _, err := time.Parse("2006-01-02", p.Date); err != nil {
			return nil, dailySeriesMalformed
		}
		if p.Tokens < 0 || p.CostUSD < 0 {
			return nil, dailySeriesMalformed
		}
	}
	if len(pts) == 0 {
		return nil, dailySeriesAbsent
	}
	return pts, dailySeriesOK
}
