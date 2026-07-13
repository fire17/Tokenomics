package server

import "net/http"

// Econ-catalog / provenance routes (mission-003, VAL-CAT-001 · VAL-LEDGER-001 ·
// VAL-NBA-001 · VAL-GAP-002). STUB FILE — created by W-FOUND; W-ECON is its
// sole owner and fills every handler. VAL-CAT-001 is the SINGLE provenance
// contract: every band ships its true mark (ProvAssumed | ProvVendorClaimed),
// NOTHING is stamped ProvMeasured (all 20 catalog seeds are estimates), and the
// ledger/NBA consume that contract rather than defining a second catalog truth.
// VAL-GAP-002 (pulse.vitals) is a FINDING, not a route — no vitals route exists
// here by design.
//
// Routes (registered in routes.go; all read-only):
//   GET /v1/econ/catalog  CapReadFleet  (real internal/core/econ catalog, marks intact)
//   GET /v1/econ/ledger   CapReadFleet  (provenance ledger; "what would make this
//        measured" per row — trust.ledger's honest form)
//   GET /v1/fleet/nba     CapReadFleet  (fleet-level next-best-action aggregated from
//        economics-consented per_rec_compliance; honest empty when none consents)

func (s *Server) handleEconCatalog(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}
	notImplemented(w, r, "W-ECON")
}

func (s *Server) handleEconLedger(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}
	notImplemented(w, r, "W-ECON")
}

func (s *Server) handleFleetNBA(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}
	notImplemented(w, r, "W-ECON")
}
