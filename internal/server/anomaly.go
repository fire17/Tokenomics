package server

import (
	"fmt"
	"math"
	"net/http"
	"sort"
	"time"
)

// Anomaly-detection route (mission-003, VAL-ANOM-001..006). The SANCTIONED input
// is the shared devDailySeries reader (dailyseries.go): per-device
// usage.daily_series, strictly validated — a malformed series (the always-seeded
// fixture writes []int{1,2,3}) contributes NOTHING plus an honest coverage note.
// NEVER sum or difference /v1/fleet/usage/timeseries buckets into spend deltas
// (they are point-in-time sampled snapshots). Baseline statistic must be STATED
// (e.g. median + robust deviation), deterministic under TOKENOMICS_NOW.
//
// Route (registered in routes.go):
//   GET /v1/fleet/anomalies  CapReadFleet  (AnomalyPoint{t,usd,z,label} shape)
//
// AN ANOMALY IS AN ACCUSATION. Every rule this file enforces exists because a
// false anomaly sends someone to interrogate an engineer about a spike that never
// happened:
//
//   - INPUT: s.fleetDaily (measured.go) over devDailySeries — consent-gated,
//     synthetic-excluded (VAL-RCPT-008), malformed-series-dropped-and-disclosed.
//     Bucket-diffing the sampled timeseries would fabricate deltas nobody measured.
//   - BASELINE: median + MAD (median absolute deviation), i.e. the Iglewicz–Hoaglin
//     modified z-score. It is ROBUST BY CONSTRUCTION: a mean+stddev baseline over a
//     window that CONTAINS the spike is dragged by the very outlier it is hunting,
//     so real spikes hide and normal days flag. The statistic, its parameters and
//     its sample are all STATED in the response — a z-score whose baseline the
//     reader cannot see is a number they cannot argue with.
//   - ZERO-FILLED DAYS ARE PADDING, NOT TROUGHS. The engine pads the window to keep
//     the x-axis stable. They are EXCLUDED from the baseline (they would drag the
//     median toward $0 and turn ordinary days into "spikes") and are never
//     themselves flagged (a padded day is not a "drop to $0" — nobody measured it).
//   - DIRECTION: upward only. A low day is ambiguous (partial reporting, a device
//     that went quiet), and accusing someone of a drop they did not have is the same
//     fabrication in the other direction.
//   - CLOCK: s.now() (Config.Now / TOKENOMICS_NOW), never time.Now.
//   - HONEST EMPTY: zero usable measured days returns an empty result that SAYS the
//     sample was empty. A silent [] reads as "no anomalies, all clear".

const (
	// anomalyThresholdZ is the flag line on the modified z-score. 3.5 is the
	// Iglewicz–Hoaglin convention; it is served in the response so a reader can see
	// the bar a day had to clear before it got named.
	anomalyThresholdZ = 3.5
	// anomalyMinDays is the smallest sample a median/MAD baseline is allowed to be
	// computed from. Below it the "baseline" is noise wearing a statistic's name,
	// and every ordinary day is one bad sample away from becoming an accusation.
	anomalyMinDays = 4
	// madToSigma converts a MAD into a standard-deviation-equivalent scale for a
	// normal distribution (0.6745 = Φ⁻¹(0.75)).
	madToSigma = 0.6745
	// meanADToSigma is the same conversion for the mean absolute deviation — the
	// documented Iglewicz–Hoaglin fallback used when the MAD is exactly zero (a
	// baseline of identical days plus one spike: the MAD collapses to 0 and the
	// naive modified z divides by zero, silently missing the very spike it exists
	// to catch).
	meanADToSigma = 1.253314
)

// anomalyPoint is one flagged day. Shape is the SPA's AnomalyPoint{t,usd,z,label}
// (web/src/mockapi/index.ts:122). The label carries the derivation — how far above
// the median, over what sample, and how many devices contributed that day — so the
// number arrives with its own defence rather than as a bare accusation.
type anomalyPoint struct {
	T     string  `json:"t"`
	USD   float64 `json:"usd"`
	Z     float64 `json:"z"`
	Label string  `json:"label"`
}

// anomalyBaseline is the stated statistic. Every field here exists so the reader can
// reproduce (or reject) the z-scores above without reading this file.
type anomalyBaseline struct {
	Statistic string `json:"statistic"`
	// DispersionKind is "mad", "mean_abs_dev" (the MAD-is-zero fallback) or "none"
	// (no dispersion at all — nothing is judgeable, nothing is flagged).
	DispersionKind     string  `json:"dispersion_kind"`
	MedianUSD          float64 `json:"median_usd"`
	DispersionUSD      float64 `json:"dispersion_usd"`
	SigmaUSD           float64 `json:"sigma_usd"`
	ThresholdZ         float64 `json:"threshold_z"`
	Direction          string  `json:"direction"`
	DaysConsidered     int     `json:"days_considered"`
	MinDaysRequired    int     `json:"min_days_required"`
	ZeroFilledExcluded int     `json:"zero_filled_days_excluded"`
	WindowFrom         string  `json:"window_from,omitempty"`
	WindowTo           string  `json:"window_to,omitempty"`
}

// medianOf returns the median of a copy of xs (xs is not mutated). Empty → 0.
func medianOf(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	c := append([]float64(nil), xs...)
	sort.Float64s(c)
	n := len(c)
	if n%2 == 1 {
		return c[n/2]
	}
	return (c[n/2-1] + c[n/2]) / 2
}

// robustScale returns the sigma-equivalent scale of xs about med, and which statistic
// produced it. MAD first; the mean absolute deviation only when the MAD is exactly
// zero; "none" when the sample has no dispersion at all (every day identical) — in
// which case NO day is deviant and dividing by zero would flag all of them.
func robustScale(xs []float64, med float64) (scale float64, kind string, raw float64) {
	devs := make([]float64, len(xs))
	sum := 0.0
	for i, x := range xs {
		devs[i] = math.Abs(x - med)
		sum += devs[i]
	}
	if mad := medianOf(devs); mad > 0 {
		return mad / madToSigma, "mad", mad
	}
	if len(xs) > 0 {
		if meanAD := sum / float64(len(xs)); meanAD > 0 {
			return meanAD * meanADToSigma, "mean_abs_dev", meanAD
		}
	}
	return 0, "none", 0
}

func (s *Server) handleFleetAnomalies(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}

	// The ONLY sanctioned input: the consent-gated, synthetic-excluded, strictly
	// validated per-day series. Never the sampled timeseries buckets.
	days, cov, err := s.fleetDaily(r)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "usage read failed")
		return
	}

	// Padding is not data. A zero-filled day is a day the engine invented to keep the
	// window 14 wide; feeding it to the baseline manufactures a "drop to $0" on a day
	// nobody measured, and drags the median low enough to make ordinary days spike.
	measured := make([]dayPoint, 0, len(days))
	zeroFilled := 0
	for _, d := range days {
		if d.ZeroFilled {
			zeroFilled++
			continue
		}
		measured = append(measured, d)
	}

	base := anomalyBaseline{
		Statistic:          "median + MAD (median absolute deviation); modified z = (usd - median) / (MAD / 0.6745), over MEASURED days only — zero-filled padding excluded",
		DispersionKind:     "none",
		ThresholdZ:         anomalyThresholdZ,
		Direction:          "upward only — a low day is ambiguous (partial reporting, a quiet device), so drops are not flagged",
		DaysConsidered:     len(measured),
		MinDaysRequired:    anomalyMinDays,
		ZeroFilledExcluded: zeroFilled,
	}
	if len(measured) > 0 {
		base.WindowFrom = measured[0].Date
		base.WindowTo = measured[len(measured)-1].Date
	}

	points := []anomalyPoint{} // never nil: a null rail and an empty rail read differently

	// Honest empty: nothing measured is NOT "no anomalies, all clear".
	if len(measured) == 0 {
		writeJSON(w, r, http.StatusOK, map[string]any{
			"points": points, "baseline": base, "coverage": cov,
			"sample_empty": true,
			"note": fmt.Sprintf("empty sample: no measured day survived (of %d devices, %d consented, %d carried a conforming series, %d were malformed and dropped, %d synthetic reports excluded). This is 'nothing was measured', NOT 'no anomalies'.",
				cov.DevsTotal, cov.DevsConsented, cov.DevsWithSeries, cov.DevsMalformed, cov.ReportsSynthetic),
			"as_of": s.now().UTC().Format(time.RFC3339),
		})
		return
	}

	// Too thin to have a baseline. Flagging against 1–3 days would name whichever day
	// happened to be busiest — an accusation manufactured out of a small sample.
	if len(measured) < anomalyMinDays {
		writeJSON(w, r, http.StatusOK, map[string]any{
			"points": points, "baseline": base, "coverage": cov,
			"sample_empty": false,
			"note": fmt.Sprintf("insufficient sample: %d measured days, minimum %d — a median/MAD baseline this thin flags noise, so nothing is flagged. This is not an all-clear.",
				len(measured), anomalyMinDays),
			"as_of": s.now().UTC().Format(time.RFC3339),
		})
		return
	}

	vals := make([]float64, len(measured))
	for i, d := range measured {
		vals[i] = d.CostUSD
	}
	med := medianOf(vals)
	sigma, kind, raw := robustScale(vals, med)
	base.MedianUSD = med
	base.DispersionKind = kind
	base.DispersionUSD = raw
	base.SigmaUSD = sigma
	if kind == "mean_abs_dev" {
		base.Statistic = "median + mean absolute deviation (the MAD was exactly zero — an identical-day baseline; modified z = (usd - median) / (meanAD * 1.253314)), over MEASURED days only — zero-filled padding excluded"
	}

	// Zero dispersion: every measured day is the same. Nothing can be deviant from a
	// baseline with no spread, and dividing by zero would flag every day at once.
	if sigma <= 0 {
		writeJSON(w, r, http.StatusOK, map[string]any{
			"points": points, "baseline": base, "coverage": cov,
			"sample_empty": false,
			"note": fmt.Sprintf("no dispersion: all %d measured days are identical ($%.2f), so the baseline has zero spread and no day can be judged deviant — nothing flagged rather than flagging everything.",
				len(measured), med),
			"as_of": s.now().UTC().Format(time.RFC3339),
		})
		return
	}

	for _, d := range measured {
		z := (d.CostUSD - med) / sigma
		if z < anomalyThresholdZ {
			continue // upward only; a low day is not an accusation we can defend
		}
		z = math.Round(z*100) / 100
		points = append(points, anomalyPoint{
			T:     d.Date,
			USD:   d.CostUSD,
			Z:     z,
			Label: anomalyLabel(d, med, z, kind, len(measured)),
		})
	}
	sort.Slice(points, func(i, j int) bool { return points[i].T < points[j].T })

	out := map[string]any{
		"points": points, "baseline": base, "coverage": cov,
		"sample_empty": false,
		"as_of":        s.now().UTC().Format(time.RFC3339),
	}
	if len(points) == 0 {
		// The one honest all-clear on this endpoint: a real baseline, a real sample, and
		// no day cleared the bar. Still says what the sample WAS.
		out["note"] = fmt.Sprintf("no measured day reached %.1fσ above the median ($%.2f) across %d measured days.",
			anomalyThresholdZ, med, len(measured))
	}
	writeJSON(w, r, http.StatusOK, out)
}

// anomalyLabel states the derivation, not a verdict. It names the day's spend, how it
// compares to the median measured day, the statistic that judged it, the sample size —
// and HOW MANY DEVICES contributed that day, because the commonest innocent explanation
// for an org-wide spike is that more devices reported, not that anyone spent more.
func anomalyLabel(d dayPoint, med, z float64, kind string, n int) string {
	stat := "median+MAD"
	if kind == "mean_abs_dev" {
		stat = "median+meanAD (MAD was zero)"
	}
	multiple := ""
	if med > 0 {
		multiple = fmt.Sprintf(" — %.1f× the median measured day ($%.2f)", d.CostUSD/med, med)
	}
	return fmt.Sprintf("$%.2f on %s%s; robust z %.2f vs a %s baseline over %d measured days; %d device(s) contributed that day",
		d.CostUSD, d.Date, multiple, z, stat, n, d.Devs)
}
