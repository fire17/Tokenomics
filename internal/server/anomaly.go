package server

import "net/http"

// Anomaly-detection route (mission-003, VAL-ANOM-001..006). STUB FILE — created
// by W-FOUND; W-ANOM is its sole owner and fills the handler. The SANCTIONED
// input is the shared devDailySeries reader (dailyseries.go): per-device
// usage.daily_series, strictly validated — a malformed series (the always-seeded
// fixture writes []int{1,2,3}) contributes NOTHING plus an honest coverage note.
// NEVER sum or difference /v1/fleet/usage/timeseries buckets into spend deltas
// (they are point-in-time sampled snapshots). Baseline statistic must be STATED
// (e.g. median + robust deviation), deterministic under TOKENOMICS_NOW.
//
// Route (registered in routes.go):
//   GET /v1/fleet/anomalies  CapReadFleet  (AnomalyPoint{t,usd,z,label} shape)

func (s *Server) handleFleetAnomalies(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}
	notImplemented(w, r, "W-ANOM")
}
