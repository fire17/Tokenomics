package server

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
)

// Activity backfill route (mission-003, VAL-ACT-001). W-NOTIF owns this file.
//
// THE GAP this closes: the bus + SSE already emit fleet activity, and the SPA's
// ActivityEvent is deliberately identical to its LiveEvent (web2/src/live.ts).
// But the SSE replay ring only replays against a Last-Event-ID (sse.go), so a
// FRESH page load subscribes with no id and the rail is EMPTY until the next
// event happens to fire. Pulse renders a list — an empty rail on load is the
// defect. GET /v1/activity serves the recent activity a first load renders
// BEFORE any SSE event arrives.
//
// ID IDENTITY: the backfill draws from the SAME s.hub replay ring the SSE stream
// replays from, so each row's `seq` IS the SSE event id (wire.EventID). A client
// that seeds from this route then opens the stream with Last-Event-ID = the
// newest backfilled seq dedupes across backfill+stream by seq with no duplicate
// rows and no gap. (Required client wiring — read seq off the SSE frame id and
// dedupe on it — is VAL-CROSS-006, reported not shipped: this lane never edits
// web2/.)
//
// SHAPE: rows are the LiveEvent shape {seq, kind, tag, msg, at}, summarized
// server-side by summarizeActivity — a faithful port of live.ts summarize() so a
// backfilled row reads the same as the streamed one it dedupes against. `at` is
// stamped at page-load time (the ring retains no emit timestamp, and live.ts
// itself stamps at=receive-time), so it is honest as "as of load", not emit
// instant.

// activityEvent is the served row — identical to the SPA LiveEvent/ActivityEvent
// (web2/src/live.ts:12, web2/src/pulse/data.ts). `seq` is the SSE event id.
type activityEvent struct {
	Seq  int64  `json:"seq"`
	Kind string `json:"kind"`
	Tag  string `json:"tag"`
	Msg  string `json:"msg"`
	At   int64  `json:"at"` // epoch ms
}

// activityTopics is the fleet event-name set the activity rail renders — exactly
// the SPA's live-channel topics (web2/src/live.ts TOPICS) MINUS the content-free
// `notification` ping (not activity; it only triggers a feed refetch) and `chat`
// (no server emitter — chat activity is delivered under `inbox`). A server topic
// outside this set is not activity and is not backfilled.
//
// SPA-kind -> server-event map (gaps NAMED, VAL-ACT-001):
//
//	fleet-tile        -> EventFleetTile         (fleetsummary.go)
//	dev-revoked       -> EventDevRevoked        (offboard.go)
//	fleet-summary     -> EventFleetSummary      (fleetsummary.go)
//	freeze            -> EventFreeze            (rbac_ops.go)
//	rollout           -> EventRollout           (rollout.go; deploy + halt)
//	assignment-changed-> EventAssignmentChanged (assignments.go, deploy_sched.go)
//	inbox             -> EventInbox             (messaging.go, threads_post.go)
//
// GAPS (SPA names a source but NO server event produces it):
//
//	approve  -> (none) — approvals resolve without a fleet SSE topic.
//	enroll   -> (none) — enrollment emits no fleet activity event.
//	chat     -> folded into `inbox`; there is no distinct `chat` server topic.
var activityTopics = map[string]bool{
	EventFleetTile:         true,
	EventDevRevoked:        true,
	EventFleetSummary:      true,
	EventFreeze:            true,
	EventRollout:           true,
	EventAssignmentChanged: true,
	EventInbox:             true,
}

// handleActivityBackfill answers GET /v1/activity?limit= — the recent fleet
// activity a fresh page load renders before any SSE event arrives
// (capability-gated CapReadFleet, newest-first, honest empty). Rows carry SSE
// event ids so the client dedupes backfill against the stream (VAL-ACT-001).
func (s *Server) handleActivityBackfill(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}
	// Newest-first from the shared replay ring, filtered to activity topics.
	ring := s.hub.recent()
	nowMs := s.now().UnixMilli()
	items := make([]activityEvent, 0, len(ring))
	for i := len(ring) - 1; i >= 0; i-- {
		ev := ring[i]
		if !activityTopics[ev.name] {
			continue
		}
		kind, tag, msg := summarizeActivity(ev.name, ev.data)
		items = append(items, activityEvent{Seq: ev.id, Kind: kind, Tag: tag, Msg: msg, At: nowMs})
	}
	off, lim := pageParams(r)
	page, next := pageSlice(items, off, lim)
	writeJSON(w, r, http.StatusOK, map[string]any{"activity": page, "next_cursor": next})
}

// recent returns a snapshot copy of the replay ring (oldest-first), taken under
// the hub lock. It is the read side of the same buffer SSE replays from, so the
// ids it exposes are the SSE event ids. Defined here (activity.go) rather than
// sse.go because the activity backfill is its only reader.
func (h *eventHub) recent() []sseEvent {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]sseEvent, len(h.buf))
	copy(out, h.buf)
	return out
}

// summarizeActivity ports web2/src/live.ts summarize() to the server so a
// backfilled row renders the same as the streamed event it dedupes against. An
// unknown topic degrades generically, never fabricated (mirrors live.ts default).
func summarizeActivity(name string, data []byte) (kind, tag, msg string) {
	d := map[string]any{}
	if len(data) > 0 {
		_ = json.Unmarshal(data, &d)
	}
	dev := firstString(d, "dev_id", "dev")
	switch name {
	case EventFleetTile:
		return "tile", "TILE", withDev("device %s updated", "device updated", dev)
	case EventDevRevoked:
		return "revoke", "REVOKE", withDev("device %s revoked", "device revoked", dev)
	case EventFleetSummary:
		return "summary", "FLEET", "fleet summary updated"
	case EventFreeze:
		if active, ok := d["active"].(bool); ok && !active {
			return "freeze", "FREEZE", "fleet freeze lifted"
		}
		return "freeze", "FREEZE", "fleet frozen"
	case EventRollout:
		if halted, _ := d["halted"].(bool); halted {
			reason := strField(d, "reason")
			if reason == "" {
				reason = "unspecified"
			}
			return "alert", "HALT", "rollout halted: " + reason
		}
		aid := strField(d, "assignment_id")
		pct := numField(d, "pct")
		return "deploy", "DEPLOY", strings.TrimSpace("rollout " + aid + " " + pct + "%")
	case EventAssignmentChanged:
		return "deploy", "ASSIGN", withDev("assignment changed for %s", "assignment changed", dev)
	case EventInbox:
		return "chat", "INBOX", withDev("inbox activity from %s", "inbox activity", dev)
	default:
		up := strings.ToUpper(name)
		if len(up) > 6 {
			up = up[:6]
		}
		return name, up, name + " event"
	}
}

// withDev renders withName when dev is non-empty (formatted with dev), else the
// plain fallback — mirroring live.ts's `dev ? ... : ...` ternaries.
func withDev(withName, plain, dev string) string {
	if dev == "" {
		return plain
	}
	return strings.Replace(withName, "%s", dev, 1)
}

// firstString returns the first non-empty string value among keys.
func firstString(d map[string]any, keys ...string) string {
	for _, k := range keys {
		if v := strField(d, k); v != "" {
			return v
		}
	}
	return ""
}

// strField reads a string field, "" if absent or not a string.
func strField(d map[string]any, key string) string {
	if v, ok := d[key].(string); ok {
		return v
	}
	return ""
}

// numField renders a JSON number field the way JS `${d.pct}` would (integer when
// whole, trimmed otherwise), or "" when absent. JSON numbers decode to float64.
func numField(d map[string]any, key string) string {
	f, ok := d[key].(float64)
	if !ok {
		return ""
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}
