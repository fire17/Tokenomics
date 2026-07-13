package server

import "net/http"

// Savings-receipt routes (mission-003, VAL-RCPT-001..008). STUB FILE — created
// by W-FOUND; W-RCPT is its sole owner and fills every handler. Store substrate
// (store.Receipt + ReceiptAnchor, audit-chain anchor shape per FORK-3; the
// Report.Synthetic taint field per VAL-RCPT-008) is already landed; this lane
// owns the MEASURED-ONLY figure set (cache savings alone — never the
// estimate-blended TotalUSD), byte-deterministic canonical serialization, the
// AppendAudit anchoring, the verify surface, the consent-revoke caveat, and the
// synthetic-row disclosure (stamping the fixture/devevents writers with the
// taint is also this lane's — the field exists, the writers don't set it yet).
//
// Routes (registered in routes.go):
//   GET  /v1/reports/receipt         CapReadFleet  (?from=&to=; issues + anchors)
//   POST /v1/reports/receipt/verify  CapReadFleet  compute-only verification of a
//        SUPPLIED artifact against its anchor — deliberately NOT CSRF/idempotency
//        wrapped (writes nothing; the configs-preview precedent)

func (s *Server) handleReceipt(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}
	notImplemented(w, r, "W-RCPT")
}

func (s *Server) handleVerifyReceipt(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}
	notImplemented(w, r, "W-RCPT")
}
