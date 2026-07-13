package server

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"tokenomics/internal/store"
)

// Per-admin notification feed + read-state + the emitters (mission-003,
// VAL-NOTIF-001..007). W-NOTIF owns this file; the store substrate (per-admin
// store.Notification rows, dedupe-on-key, the MaxNotificationsPerAdmin bound,
// persistedState round trip) is landed in internal/store/notifications.go.
//
// FAN-OUT MODEL (VAL-NOTIF-001): PER-ADMIN ROWS. Each store.Notification names
// its recipient in Sub. This makes read-state trivially per-admin
// (VAL-NOTIF-002/003), cross-admin enumeration structurally impossible (every
// read/list is keyed by the caller's sub), and the retention bound PER-ADMIN
// (VAL-NOTIF-007).
//
// DEDUPE KEY (VAL-NOTIF-001): stated per emitter and honored by
// store.AddNotification (a non-empty DedupeKey that already exists for the sub
// returns the existing row and writes nothing):
//   - approval-expiring : "approval-expiring:" + approval id
//   - rollout-halted     : "rollout-halted:"   + rollout id
// So one underlying event raises ONE notification per admin, however many
// detection passes / polls fire.
//
// DERIVATION MODEL — server is the source of truth, derived at read time. The
// two emitters translate REAL persisted control-plane state into per-admin rows
// lazily, on GET /v1/notifications, deduped by the keys above:
//   - approval-expiring : PendingApprovals within approvalExpiryWindow of their
//     ExpiresAt, addressed to admins who can co-sign (CapApprove) and are not the
//     initiator (self-approval is refused, so the initiator cannot act).
//   - rollout-halted     : rollouts the engine has auto-rolled-back
//     (RolloutRolledBack), carrying the rollout id + halt reason.
// This replaces the client-side fakes (chrome/notifications.ts polling
// /v1/approvals; the preview rollout/anomaly seeds) with server-derived truth.
// Read-state, once set, persists (the store round-trips), so a derived row is
// materialized once and thereafter re-found by its dedupe key.
//
// KIND ENUM: the SPA union is 'approval'|'rollout'|'anomaly'|'system'. This lane
// emits 'approval' and 'rollout'; 'anomaly' is W-ANOM's. 'system' is RESERVED —
// no server path emits it yet; it stays a valid served value (a future
// operational-notice source may use it) but is a documented no-emitter kind, not
// a silently dead variant (reported for the flip note, VAL-NOTIF-001).
//
// LIVE STREAM without a cross-admin leak (VAL-NOTIF-006): the SSE replay ring is
// FLEET-GLOBAL (sse.go) and this lane does not own it, so it cannot filter
// per-subscriber. The notification event is therefore CONTENT-FREE — a bare ping
// on the `notification` topic that the client resolves through the
// capability-gated GET /v1/notifications. No notification body, title, or id ever
// travels over SSE, so nothing addressed to Admin B can reach Admin A's stream,
// on first delivery or on Last-Event-ID replay.

// EventNotification is the content-free SSE topic (matches web2/src/live.ts
// TOPICS). Its payload is intentionally empty: it only tells subscribed clients
// "your feed may have changed — refetch it via the capability-gated GET". The
// v2 SPA already lists 'notification' ahead of this emitter (live.ts), so the
// listener is inert until now; the required client change (read the feed on the
// ping, key the bell off the server feed) is VAL-CROSS-006, reported not shipped.
const EventNotification = "notification"

// approvalExpiryWindow is how close to ExpiresAt a pending approval must be to
// raise a kind:'approval' notification — mirrors the SPA's client-side fake it
// replaces (chrome/notifications.ts EXPIRY_SOON_MS = 10m). Documented bound.
const approvalExpiryWindow = 10 * time.Minute

// notifDTO is the served shape, field-for-field the SPA's TS interface
// (web2/src/ui/toast.tsx:56-57): {id, kind, title, body?, when, read}. `when` is
// a string (RFC3339) — the TS type is `when: string`. `read` is always present
// so the unread count is derived from the server feed (VAL-NOTIF-002), never
// client memory.
type notifDTO struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Title string `json:"title"`
	Body  string `json:"body,omitempty"`
	When  string `json:"when"`
	Read  bool   `json:"read"`
}

func toNotifDTO(n store.Notification) notifDTO {
	return notifDTO{
		ID:    n.ID,
		Kind:  n.Kind,
		Title: n.Title,
		Body:  n.Body,
		When:  n.At.UTC().Format(time.RFC3339),
		Read:  n.Read,
	}
}

// notifSink is the 4th event-bus subscriber (registered in server.New alongside
// fleetSink/nudgeSink/auditSink). It fires the CONTENT-FREE live ping when a
// notification-worthy event occurs so a subscribed admin's bell refetches
// promptly (VAL-NOTIF-006). It persists nothing: the per-admin rows are derived
// at read time from the same durable control-plane state, so live delivery and
// the persisted feed never diverge and no admin roster is required here.
//
// Only the halt/auto-rollback rollout transition ("rollout.rollback", the sole
// halted:true emitter — rollout.go rollbackLocked) pings. The anomaly emitter is
// W-ANOM's; approval-expiring has no bus event (it is swept on GET). ctx is
// unused (the hub publish is non-blocking) but kept for the sink signature.
func (s *Server) notifSink(_ context.Context, ev Event, _ *busResult) {
	if ev.Kind != "rollout.rollback" {
		return
	}
	// Content-free: an empty object on the `notification` topic. Carries no
	// recipient, no id, no body — nothing that could cross to a non-recipient.
	s.hub.Publish(EventNotification, marshalEvent(map[string]any{}))
}

// handleListNotifications answers GET /v1/notifications — the CALLER's own feed,
// newest-first, paged, honest-empty (VAL-NOTIF-001). It first sweeps the two
// server-derived emitters into the caller's feed (idempotent via dedupe keys),
// then serves the persisted rows shaped as the SPA DTO.
func (s *Server) handleListNotifications(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapReadFleet)
	if !ok {
		return
	}
	ctx := r.Context()
	s.raiseApprovalExpiry(ctx, p)
	s.raiseRolloutHalts(ctx, p)

	feed, err := s.store.Notifications(ctx, p.Sub)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "list failed")
		return
	}
	items := make([]notifDTO, 0, len(feed))
	for _, n := range feed {
		items = append(items, toNotifDTO(n))
	}
	off, lim := pageParams(r)
	page, next := pageSlice(items, off, lim)
	writeJSON(w, r, http.StatusOK, map[string]any{"notifications": page, "next_cursor": next})
}

// handleMarkNotificationRead answers POST /v1/notifications/{id}/read — marks ONE
// of the CALLER's rows read (VAL-NOTIF-002). Because the store keys the mark by
// the caller's sub, an id belonging to another admin is ErrNotFound → 404,
// leaving that admin's state untouched and disclosing nothing (VAL-NOTIF-003).
func (s *Server) handleMarkNotificationRead(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapReadFleet)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if err := s.store.MarkNotificationRead(r.Context(), p.Sub, id); err != nil {
		writeError(w, r, http.StatusNotFound, "notification not found")
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"ok": true})
}

// handleMarkAllNotificationsRead answers POST /v1/notifications/read-all — marks
// the caller's whole feed read (VAL-NOTIF-002), returning how many rows flipped.
func (s *Server) handleMarkAllNotificationsRead(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapReadFleet)
	if !ok {
		return
	}
	marked, err := s.store.MarkAllNotificationsRead(r.Context(), p.Sub)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "mark-all failed")
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"marked": marked})
}

// raiseApprovalExpiry derives kind:'approval' notifications into p's feed for
// every pending four-eyes approval within approvalExpiryWindow of its ExpiresAt
// that p can actually act on: p must hold CapApprove and NOT be the initiator
// (self-approval is refused, so the initiator cannot co-sign). Deduped by
// approval id so it is raised once, never once per poll (VAL-NOTIF-004). A
// resolved approval is no longer pending, so no further notice is raised.
func (s *Server) raiseApprovalExpiry(ctx context.Context, p Principal) {
	if !p.Can(CapApprove) {
		return
	}
	pend, err := s.store.PendingApprovals(ctx)
	if err != nil {
		return
	}
	now := s.now()
	for _, a := range pend {
		if a.ExpiresAt.IsZero() || a.ApprovedBy == p.Sub {
			continue
		}
		remaining := a.ExpiresAt.Sub(now)
		if remaining <= 0 || remaining > approvalExpiryWindow {
			continue
		}
		mins := int((remaining + time.Minute - 1) / time.Minute) // ceil
		_, _ = s.store.AddNotification(ctx, store.Notification{
			Sub:       p.Sub,
			Kind:      "approval",
			Title:     "Approval expiring soon",
			Body:      fmt.Sprintf("%s approval %s expires in %d min", a.Kind, a.ID, mins),
			DedupeKey: "approval-expiring:" + a.ID,
		})
	}
}

// raiseRolloutHalts derives kind:'rollout' notifications into p's feed for every
// rollout the engine has auto-rolled-back (VAL-NOTIF-005), carrying the rollout
// id and the halt reason. A halted rollout is fleet-operational news every fleet
// viewer (CapReadFleet — the route gate) should see, so it is raised for any
// caller. Deduped by rollout id so the same halt raises one notification per
// admin, not one per read.
func (s *Server) raiseRolloutHalts(ctx context.Context, p Principal) {
	for _, ro := range s.rolledBackRollouts() {
		reason := ro.Reason
		if reason == "" {
			reason = "unspecified"
		}
		_, _ = s.store.AddNotification(ctx, store.Notification{
			Sub:       p.Sub,
			Kind:      "rollout",
			Title:     "Rollout halted",
			Body:      fmt.Sprintf("rollout %s halted: %s", ro.ID, reason),
			DedupeKey: "rollout-halted:" + ro.ID,
		})
	}
}

// rollbackNotice is a stable (id, reason) snapshot of one auto-rolled-back
// rollout, copied out from under rolloutMu so the caller writes notifications
// without holding the engine lock.
type rollbackNotice struct{ ID, Reason string }

// rolledBackRollouts snapshots every rollout in the auto-rollback terminal state
// under rolloutMu, in creation order.
func (s *Server) rolledBackRollouts() []rollbackNotice {
	s.rolloutMu.Lock()
	defer s.rolloutMu.Unlock()
	out := make([]rollbackNotice, 0)
	for _, id := range s.rolloutOrder {
		ro := s.rolloutsByID[id]
		if ro == nil || ro.State != RolloutRolledBack {
			continue
		}
		out = append(out, rollbackNotice{ID: ro.ID, Reason: ro.Reason})
	}
	return out
}
