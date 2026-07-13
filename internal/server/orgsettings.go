package server

import "net/http"

// Org-settings routes + requester-cancel (mission-003, VAL-ORG-001..006 +
// VAL-CANCEL-001). STUB FILE — created by W-FOUND; W-ORG is its sole owner and
// fills every handler. Store substrate (store.OrgSettings + accessor/setter,
// DefaultOrgSettings; NO sso secret field, NO audit_days — FORK-7/FORK-6) is
// already landed, as is the retention plumbing (server retention sweeper +
// MessageDB.SetMaxAge): this lane only wires settings→effect (calling
// s.applyRetention after a retention change gives immediate effect) and owns
// the sensitive-set four-eyes flow (VAL-ORG-002/003: branding applies directly;
// sso/retention/defaults park 202-pending behind a DISTINCT approver).
//
// Routes (registered in routes.go; mutations CSRF+idempotency wrapped):
//   GET  /v1/org/settings             CapReadFleet     (sso-block visibility: state it)
//   PUT  /v1/org/settings             CapSetOrgDefault mutation (sensitive set ⇒ four-eyes)
//   POST /v1/approvals/{id}/cancel    CapReadFleet     mutation (requester-only, in-handler
//                                     approved_by == sub gate; withdraws, NEVER applies)

func (s *Server) handleGetOrgSettings(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}
	notImplemented(w, r, "W-ORG")
}

func (s *Server) handlePutOrgSettings(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapSetOrgDefault); !ok {
		return
	}
	notImplemented(w, r, "W-ORG")
}

func (s *Server) handleCancelApproval(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}
	notImplemented(w, r, "W-ORG")
}
