package store

import (
	"context"
	"time"
)

// Per-admin persisted notification feed + read-state (mission-003, VAL-NOTIF-*).
//
// FAN-OUT MODEL (stated per VAL-NOTIF-001): PER-ADMIN ROWS. Each Notification
// names its recipient in Sub; an event addressed to N admins is N rows. This
// makes read-state trivially per-admin (VAL-NOTIF-002/003), makes cross-admin
// enumeration structurally impossible (every read is keyed by sub), and makes
// the retention bound PER-ADMIN (VAL-NOTIF-007).
//
// DEDUPE KEY (stated per VAL-NOTIF-001): DedupeKey, chosen by the emitter (e.g.
// "approval-expiring:<approval_id>"). AddNotification with a non-empty DedupeKey
// that already exists for that sub returns the EXISTING row and writes nothing —
// one event, one notification, however many detection passes fire.
//
// Scaffolded by W-FOUND; W-NOTIF owns the emitters, routes, and SSE topic.

// MaxNotificationsPerAdmin bounds each admin's feed: past it the OLDEST rows are
// evicted first (documented bound, VAL-NOTIF-007) so a chatty emitter cannot
// grow the store without limit.
const MaxNotificationsPerAdmin = 500

// Notification is one per-admin feed row. Kind follows the SPA union
// 'approval'|'rollout'|'anomaly'|'system' (web2/src/ui/toast.tsx:56); the route
// DTO ({id,kind,title,body?,when,read}) is shaped by the handler.
type Notification struct {
	ID        string    `json:"id"`
	Sub       string    `json:"sub"` // recipient admin (per-admin fan-out)
	Kind      string    `json:"kind"`
	Title     string    `json:"title"`
	Body      string    `json:"body,omitempty"`
	At        time.Time `json:"at"`
	Read      bool      `json:"read,omitempty"`
	DedupeKey string    `json:"dedupe_key,omitempty"`
}

// AddNotification appends a row to n.Sub's feed. Sub, Kind and Title are
// required; At defaults to now. A non-empty DedupeKey that already exists for
// the sub returns the existing row unchanged (idempotent emit). The per-admin
// bound evicts oldest-first.
func (m *Memory) AddNotification(ctx context.Context, n Notification) (Notification, error) {
	if n.Sub == "" {
		return Notification{}, errRequired("notification sub")
	}
	if n.Kind == "" {
		return Notification{}, errRequired("notification kind")
	}
	if n.Title == "" {
		return Notification{}, errRequired("notification title")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	feed := m.notifs[n.Sub]
	if n.DedupeKey != "" {
		for _, existing := range feed {
			if existing.DedupeKey == n.DedupeKey {
				return existing, nil
			}
		}
	}
	n.ID = m.nextID("notif")
	if n.At.IsZero() {
		n.At = m.now()
	}
	feed = append(feed, n)
	if len(feed) > MaxNotificationsPerAdmin {
		feed = feed[len(feed)-MaxNotificationsPerAdmin:] // evict oldest-first
	}
	m.notifs[n.Sub] = feed
	return n, nil
}

// Notifications returns sub's feed NEWEST-FIRST (the SPA's render order). An
// admin with no rows gets an empty slice, never nil surprises.
func (m *Memory) Notifications(ctx context.Context, sub string) ([]Notification, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	feed := m.notifs[sub]
	out := make([]Notification, 0, len(feed))
	for i := len(feed) - 1; i >= 0; i-- {
		out = append(out, feed[i])
	}
	return out, nil
}

// MarkNotificationRead marks ONE of sub's rows read. A row belonging to another
// admin is ErrNotFound — same as absent, no cross-admin probe (VAL-NOTIF-003).
func (m *Memory) MarkNotificationRead(ctx context.Context, sub, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	feed := m.notifs[sub]
	for i := range feed {
		if feed[i].ID == id {
			feed[i].Read = true
			return nil
		}
	}
	return ErrNotFound
}

// MarkAllNotificationsRead marks sub's whole feed read; returns how many rows
// flipped (already-read rows are not counted).
func (m *Memory) MarkAllNotificationsRead(ctx context.Context, sub string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	feed := m.notifs[sub]
	marked := 0
	for i := range feed {
		if !feed[i].Read {
			feed[i].Read = true
			marked++
		}
	}
	return marked, nil
}
