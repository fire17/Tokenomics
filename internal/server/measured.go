package server

import "net/http"

// Measured-usage routes (mission-003, VAL-DAILY-001/002 · VAL-GAP-001 ·
// VAL-COMPLY-001 · VAL-ENROLL-001). STUB FILE — created by W-FOUND; W-MEASURED
// is its sole owner and fills every handler. All per-day figures come from the
// shared devDailySeries reader (dailyseries.go) — strict shape validation,
// malformed (fixture) series excluded with an honest coverage note, zero-filled
// days MARKED (never rendered as measured $0), consent-gated (a non-consenting
// device contributes nothing). $/session is NOT served (sessions are not
// reported; the SPA's ASSUMED_SESSIONS_PER_DAY=9 divisor is a fabrication —
// FORK-5-B): omit it, never zero-fill it.
//
// Routes (registered in routes.go; all read-only):
//   GET /v1/fleet/usage/daily     CapReadFleet  (org per-day series — spend.perday)
//   GET /v1/devs/{id}/usage/daily CapReadFleet  (device trend — fleet.trend)
//   GET /v1/fleet/usage/unit      CapReadFleet  ($/1M + $/active-day; NO $/session)
//   GET /v1/fleet/compliance      CapReadFleet  (from rep.Reconcile — the REAL
//        source; Report.Compliance has no production writer, VAL-COMPLY-001)
//   GET /v1/enroll/funnel         CapReadFleet  (minted/enrolled/reporting/converged;
//        a stage the server cannot compute is OMITTED, never zero-filled)

func (s *Server) handleFleetUsageDaily(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}
	notImplemented(w, r, "W-MEASURED")
}

func (s *Server) handleDevUsageDaily(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}
	notImplemented(w, r, "W-MEASURED")
}

func (s *Server) handleFleetUsageUnit(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}
	notImplemented(w, r, "W-MEASURED")
}

func (s *Server) handleFleetCompliance(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}
	notImplemented(w, r, "W-MEASURED")
}

func (s *Server) handleEnrollFunnel(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}
	notImplemented(w, r, "W-MEASURED")
}
