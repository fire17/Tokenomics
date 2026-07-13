package server

import (
	"context"
	"net/http"
)

// Notification routes + the 4th bus sink (mission-003, VAL-NOTIF-001..007).
// STUB FILE — created by W-FOUND; W-NOTIF is its sole owner and fills every
// handler + the sink. Store substrate (per-admin store.Notification rows,
// dedupe-on-key, the MaxNotificationsPerAdmin bound) is already landed; this
// lane owns the emitters (approval-expiring / rollout-halted / anomaly), the
// DTO shaping ({id,kind,title,body?,when,read}), and the SSE topic — which MUST
// be per-subscriber-filtered or content-free (the replay ring is fleet-global;
// VAL-NOTIF-006).
//
// Routes (registered in routes.go; mutations CSRF+idempotency wrapped):
//   GET  /v1/notifications            CapReadFleet  (caller's own feed)
//   POST /v1/notifications/{id}/read  CapReadFleet  mutation (own feed only)
//   POST /v1/notifications/read-all   CapReadFleet  mutation (own feed only)

// notifSink is the 4th event-bus subscriber (registered in server.New alongside
// fleetSink/nudgeSink/auditSink). W-NOTIF fills it: translate qualifying events
// into per-admin store.AddNotification rows (dedupe key stated per emitter) and
// nudge the live stream. A no-op until then — subscribing it up front keeps
// server.go sequenced under W-FOUND's single-writer window.
func (s *Server) notifSink(ctx context.Context, ev Event, _ *busResult) {
	// W-NOTIF: persist per-admin notifications for approval/rollout/anomaly
	// events here. Intentionally a no-op in the W-FOUND scaffolding.
	_ = ctx
	_ = ev
}

func (s *Server) handleListNotifications(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}
	notImplemented(w, r, "W-NOTIF")
}

func (s *Server) handleMarkNotificationRead(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}
	notImplemented(w, r, "W-NOTIF")
}

func (s *Server) handleMarkAllNotificationsRead(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}
	notImplemented(w, r, "W-NOTIF")
}
