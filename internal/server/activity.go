package server

import "net/http"

// Activity backfill route (mission-003, VAL-ACT-001). STUB FILE — created by
// W-FOUND; W-NOTIF is its sole owner (the activity + notification rail share
// the bus) and fills the handler. The SSE side already exists — this route is
// the MISSING backfill a fresh page load renders before any event arrives.
// Backfill event ids must be IDENTICAL to the SSE event ids so a client dedupes
// across backfill+stream with no duplicate rows and no gap (the sse.go replay
// ring is the id source of truth).
//
// Route (registered in routes.go):
//   GET /v1/activity  CapReadFleet  (?limit=, newest-first, honest empty)

func (s *Server) handleActivityBackfill(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}
	notImplemented(w, r, "W-NOTIF")
}
