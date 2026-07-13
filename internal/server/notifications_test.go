package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"tokenomics/internal/store"
)

// ---- harness ---------------------------------------------------------------

// notifHarness builds a server over a fresh Memory store with HeaderAuth (so an
// HTTP transcript authenticates as a real Admin/Approver/Viewer) and a MUTABLE
// pinned clock (returned setter) shared race-safely with the SSE goroutines.
func notifHarness(t *testing.T, start time.Time) (*Server, *store.Memory, func(time.Time), *httptest.Server) {
	t.Helper()
	mem, err := store.New()
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	var mu sync.Mutex
	clock := start
	getNow := func() time.Time { mu.Lock(); defer mu.Unlock(); return clock }
	mem.SetNow(getNow)
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := New(Config{Store: mem, Auth: HeaderAuth, Logger: quiet, Now: getNow})
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	set := func(tt time.Time) { mu.Lock(); clock = tt; mu.Unlock() }
	return srv, mem, set, ts
}

type notifListResp struct {
	Notifications []notifDTO `json:"notifications"`
	NextCursor    string     `json:"next_cursor"`
}

func getNotifs(t *testing.T, ts *httptest.Server, role Role, sub, query string) (int, notifListResp) {
	t.Helper()
	req, _ := http.NewRequest("GET", ts.URL+"/v1/notifications"+query, nil)
	if role != "" {
		req.Header.Set("X-Dev-Role", string(role))
		req.Header.Set("X-Dev-Sub", sub)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET notifications: %v", err)
	}
	defer resp.Body.Close()
	var out notifListResp
	if resp.StatusCode == http.StatusOK {
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatalf("decode notifications: %v", err)
		}
	}
	return resp.StatusCode, out
}

func postNotif(t *testing.T, ts *httptest.Server, path string, role Role, sub string) int {
	t.Helper()
	req, _ := http.NewRequest("POST", ts.URL+path, nil)
	if role != "" {
		req.Header.Set("X-Dev-Role", string(role))
		req.Header.Set("X-Dev-Sub", sub)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

// ---- VAL-NOTIF-001: feed shape, newest-first, paged, honest empty, dedupe ----

func TestNotifications_FeedShapeEmptyPagedDedupe(t *testing.T) {
	t0 := time.Date(2026, 7, 13, 12, 0, 0, 0, time.UTC)
	_, mem, _, ts := notifHarness(t, t0)
	ctx := context.Background()

	// Honest empty: an admin with no rows gets [] and no cursor.
	code, resp := getNotifs(t, ts, RoleViewer, "nobody", "")
	if code != 200 || len(resp.Notifications) != 0 || resp.NextCursor != "" {
		t.Fatalf("empty feed = %d %+v, want 200 empty no-cursor", code, resp)
	}

	// Seed three rows (oldest→newest) for adm-1; the middle one carries a body.
	for i, n := range []store.Notification{
		{Sub: "adm-1", Kind: "rollout", Title: "one", DedupeKey: "k1"},
		{Sub: "adm-1", Kind: "approval", Title: "two", Body: "b2", DedupeKey: "k2"},
		{Sub: "adm-1", Kind: "anomaly", Title: "three", DedupeKey: "k3"},
	} {
		if _, err := mem.AddNotification(ctx, n); err != nil {
			t.Fatalf("seed %d: %v", i, err)
		}
	}
	// Dedupe: the same event (same key) raises ONE notification, not a second row.
	if _, err := mem.AddNotification(ctx, store.Notification{Sub: "adm-1", Kind: "rollout", Title: "one-again", DedupeKey: "k1"}); err != nil {
		t.Fatalf("dedupe add: %v", err)
	}

	code, resp = getNotifs(t, ts, RoleAdmin, "adm-1", "")
	if code != 200 {
		t.Fatalf("list = %d", code)
	}
	if len(resp.Notifications) != 3 {
		t.Fatalf("feed len = %d, want 3 (dedupe collapsed k1)", len(resp.Notifications))
	}
	// Newest-first.
	if resp.Notifications[0].Title != "three" || resp.Notifications[2].Title != "one" {
		t.Fatalf("order = %q..%q, want newest-first three..one", resp.Notifications[0].Title, resp.Notifications[2].Title)
	}
	// Field-for-field against the SPA TS interface {id,kind,title,body?,when,read}.
	for _, n := range resp.Notifications {
		if n.ID == "" || n.Kind == "" || n.Title == "" {
			t.Fatalf("row missing required field: %+v", n)
		}
		if _, err := time.Parse(time.RFC3339, n.When); err != nil {
			t.Fatalf("when %q not RFC3339: %v", n.When, err)
		}
		if n.Read {
			t.Fatalf("fresh row should be unread: %+v", n)
		}
	}

	// Paging via next_cursor: limit=2 → 2 rows + a cursor; follow it → the rest.
	code, page1 := getNotifs(t, ts, RoleAdmin, "adm-1", "?limit=2")
	if code != 200 || len(page1.Notifications) != 2 || page1.NextCursor == "" {
		t.Fatalf("page1 = %d len=%d cursor=%q, want 2 + cursor", code, len(page1.Notifications), page1.NextCursor)
	}
	_, page2 := getNotifs(t, ts, RoleAdmin, "adm-1", "?limit=2&cursor="+page1.NextCursor)
	if len(page2.Notifications) != 1 || page2.NextCursor != "" {
		t.Fatalf("page2 = len=%d cursor=%q, want 1 + no cursor", len(page2.Notifications), page2.NextCursor)
	}
}

// ---- VAL-NOTIF-002: read-state is server-side and survives reload+restart ----

func TestNotifications_ReadStatePersistsAcrossRestart(t *testing.T) {
	t0 := time.Date(2026, 7, 13, 12, 0, 0, 0, time.UTC)
	_, mem, _, ts := notifHarness(t, t0)
	ctx := context.Background()

	n, _ := mem.AddNotification(ctx, store.Notification{Sub: "adm-1", Kind: "rollout", Title: "halt", DedupeKey: "k1"})

	_, resp := getNotifs(t, ts, RoleAdmin, "adm-1", "")
	if unread := countUnread(resp.Notifications); unread != 1 {
		t.Fatalf("unread before = %d, want 1", unread)
	}
	if code := postNotif(t, ts, "/v1/notifications/"+n.ID+"/read", RoleAdmin, "adm-1"); code != 200 {
		t.Fatalf("mark-read = %d, want 200", code)
	}
	// Re-GET (reload) → read:true, unread derived from the SERVER feed.
	_, resp = getNotifs(t, ts, RoleAdmin, "adm-1", "")
	if !resp.Notifications[0].Read || countUnread(resp.Notifications) != 0 {
		t.Fatalf("after reload = %+v, want read:true / 0 unread", resp.Notifications[0])
	}

	// RESTART: snapshot → fresh store → fresh server → still read.
	blob, err := mem.MarshalSnapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	mem2, _ := store.New()
	if err := mem2.LoadSnapshotBytes(blob); err != nil {
		t.Fatalf("load: %v", err)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv2 := New(Config{Store: mem2, Auth: HeaderAuth, Logger: quiet, Now: func() time.Time { return t0 }})
	ts2 := httptest.NewServer(srv2)
	t.Cleanup(ts2.Close)
	_, resp = getNotifs(t, ts2, RoleAdmin, "adm-1", "")
	if len(resp.Notifications) != 1 || !resp.Notifications[0].Read {
		t.Fatalf("after restart = %+v, want 1 read row", resp.Notifications)
	}
}

// ---- VAL-NOTIF-003: per-admin, no cross-admin leakage ----------------------

func TestNotifications_PerAdminIsolation(t *testing.T) {
	t0 := time.Date(2026, 7, 13, 12, 0, 0, 0, time.UTC)
	_, mem, _, ts := notifHarness(t, t0)
	ctx := context.Background()

	na, _ := mem.AddNotification(ctx, store.Notification{Sub: "admin-a", Kind: "rollout", Title: "for-A", Body: "SECRET-A", DedupeKey: "ka"})
	nb, _ := mem.AddNotification(ctx, store.Notification{Sub: "admin-b", Kind: "rollout", Title: "for-B", DedupeKey: "kb"})

	// Anonymous → 401.
	if code, _ := getNotifs(t, ts, "", "", ""); code != 401 {
		t.Fatalf("anon list = %d, want 401", code)
	}

	// Each admin sees only their own row.
	_, ra := getNotifs(t, ts, RoleAdmin, "admin-a", "")
	if len(ra.Notifications) != 1 || ra.Notifications[0].ID != na.ID {
		t.Fatalf("A feed = %+v, want only %s", ra.Notifications, na.ID)
	}
	_, rb := getNotifs(t, ts, RoleAdmin, "admin-b", "")
	if len(rb.Notifications) != 1 || rb.Notifications[0].ID != nb.ID {
		t.Fatalf("B feed = %+v, want only %s", rb.Notifications, nb.ID)
	}

	// A marking A's row read does NOT touch B.
	if code := postNotif(t, ts, "/v1/notifications/"+na.ID+"/read", RoleAdmin, "admin-a"); code != 200 {
		t.Fatalf("A mark own = %d, want 200", code)
	}
	_, rb = getNotifs(t, ts, RoleAdmin, "admin-b", "")
	if rb.Notifications[0].Read {
		t.Fatalf("B row went read after A marked A's — cross-admin leak")
	}

	// A cannot mark B's id (ErrNotFound → 404) and B stays untouched.
	if code := postNotif(t, ts, "/v1/notifications/"+nb.ID+"/read", RoleAdmin, "admin-a"); code != 404 {
		t.Fatalf("A mark B's id = %d, want 404 (no cross-admin write)", code)
	}
	_, rb = getNotifs(t, ts, RoleAdmin, "admin-b", "")
	if rb.Notifications[0].Read {
		t.Fatalf("B row read after A's cross-admin attempt")
	}
	// A never sees B's id/content anywhere in its own feed.
	_, ra = getNotifs(t, ts, RoleAdmin, "admin-a", "")
	if len(ra.Notifications) != 1 || ra.Notifications[0].ID == nb.ID {
		t.Fatalf("A feed disclosed B's row: %+v", ra.Notifications)
	}
}

// ---- VAL-NOTIF-004: an approval nearing expiry raises a notification --------

func TestNotifications_ApprovalExpiring(t *testing.T) {
	t0 := time.Date(2026, 7, 13, 12, 0, 0, 0, time.UTC)
	_, mem, setNow, ts := notifHarness(t, t0)
	ctx := context.Background()

	// A pending four-eyes approval initiated by "boss"; ExpiresAt = t0 + 24h.
	appr, err := mem.CreateApproval(ctx, store.Approval{Kind: "deploy", ApprovedBy: "boss", Target: "*"})
	if err != nil {
		t.Fatalf("CreateApproval: %v", err)
	}

	// Far from expiry → no approval notice yet.
	_, resp := getNotifs(t, ts, RoleApprover, "appr-1", "")
	if hasKind(resp.Notifications, "approval") {
		t.Fatalf("approval notice raised far from expiry: %+v", resp.Notifications)
	}

	// Advance to 5m before expiry → the approver who can co-sign is notified.
	setNow(appr.ExpiresAt.Add(-5 * time.Minute))
	_, resp = getNotifs(t, ts, RoleApprover, "appr-1", "")
	appNotes := ofKind(resp.Notifications, "approval")
	if len(appNotes) != 1 {
		t.Fatalf("approval notices = %d, want 1", len(appNotes))
	}
	if !strings.Contains(appNotes[0].Body, appr.ID) {
		t.Fatalf("approval notice body %q missing approval id %s", appNotes[0].Body, appr.ID)
	}

	// Raised ONCE, not once per poll: a second GET does not add a row.
	_, resp = getNotifs(t, ts, RoleApprover, "appr-1", "")
	if len(ofKind(resp.Notifications, "approval")) != 1 {
		t.Fatalf("approval notice duplicated on re-poll: %+v", resp.Notifications)
	}

	// The INITIATOR (cannot self-co-sign) is not notified to act on it.
	_, boss := getNotifs(t, ts, RoleApprover, "boss", "")
	if hasKind(boss.Notifications, "approval") {
		t.Fatalf("initiator notified to act on own approval: %+v", boss.Notifications)
	}

	// A role without CapApprove (Viewer) is never asked to act.
	_, viewer := getNotifs(t, ts, RoleViewer, "view-1", "")
	if hasKind(viewer.Notifications, "approval") {
		t.Fatalf("viewer (no CapApprove) got an approval notice: %+v", viewer.Notifications)
	}

	// Resolving the approval stops FURTHER notices (the one already raised stays).
	if _, err := mem.ResolveApproval(ctx, appr.ID, "cosigner", "approve"); err != nil {
		t.Fatalf("resolve: %v", err)
	}
	_, appr2 := getNotifs(t, ts, RoleApprover, "appr-2", "")
	if hasKind(appr2.Notifications, "approval") {
		t.Fatalf("a fresh approver got a notice for an already-resolved approval: %+v", appr2.Notifications)
	}
}

// ---- VAL-NOTIF-005 + 006: halted rollout raises a notice; SSE never leaks ---

func TestNotifications_RolloutHaltedAndSSENoLeak(t *testing.T) {
	t0 := time.Date(2026, 7, 13, 12, 0, 0, 0, time.UTC)
	srv, mem, _, ts := notifHarness(t, t0)
	ctx := context.Background()

	// Drive a REAL auto-rollback: a one-ring rollout whose members all report
	// violations breaches its failure threshold → rollbackLocked fires (publishes
	// the rollout.rollback bus event → the fleet rail + the notifSink ping).
	seedDev(t, mem, "a", "t")
	seedDev(t, mem, "b", "t")
	rings := []*RingState{{Name: "ring0", Selector: "team:t", State: ringPending, Dwell: time.Minute, Timeout: time.Hour, Success: 1.0, Failure: 0.5}}
	ro := newRollout("ro-halt", "rev2", "team:t", rings, t0)
	srv.startScoped(ctx, ro, t0)
	seedReport(t, mem, "a", "rev2", t0, false, 1)
	seedReport(t, mem, "b", "rev2", t0, false, 2)
	srv.evaluateRollouts(ctx, t0.Add(10*time.Second))
	if ro.State != RolloutRolledBack {
		t.Fatalf("rollout state = %s, want rolled_back", ro.State)
	}

	// VAL-NOTIF-005: the halt shows up in the feed with the rollout id + reason.
	_, resp := getNotifs(t, ts, RoleAdmin, "ops-1", "")
	rollNotes := ofKind(resp.Notifications, "rollout")
	if len(rollNotes) != 1 {
		t.Fatalf("rollout notices = %d, want 1", len(rollNotes))
	}
	if !strings.Contains(rollNotes[0].Body, ro.ID) || !strings.Contains(rollNotes[0].Body, ro.Reason) {
		t.Fatalf("rollout notice body %q missing id %q or reason %q", rollNotes[0].Body, ro.ID, ro.Reason)
	}
	// No secret-shaped content leaked into the payload.
	if secretish(rollNotes[0].Body + rollNotes[0].Title) {
		t.Fatalf("rollout notice carries secret-shaped content: %+v", rollNotes[0])
	}

	// VAL-NOTIF-006: seed an A-ADDRESSED notification with distinctive content.
	na, _ := mem.AddNotification(ctx, store.Notification{Sub: "admin-a", Kind: "rollout", Title: "A-ONLY", Body: "SECRET-A-CONTENT", DedupeKey: "ka"})

	// Two CONCURRENT SSE clients replay the fleet-global ring from a STALE
	// Last-Event-ID (0). The ring already holds the rollout.rollback fan-out (the
	// `rollout` rail + the content-free `notification` ping).
	streamB := captureSSE(t, ts.URL+"/v1/fleet/events?last_event_id=0", RoleAdmin, "admin-b", 500*time.Millisecond)
	streamA := captureSSE(t, ts.URL+"/v1/fleet/events?last_event_id=0", RoleAdmin, "admin-a", 500*time.Millisecond)

	// B's stream (first delivery AND stale-id replay is the same code path) shows
	// NO A-content: not the id, not the body, not the title.
	for _, needle := range []string{na.ID, "SECRET-A-CONTENT", "A-ONLY"} {
		if strings.Contains(streamB, needle) {
			t.Fatalf("cross-admin leak: B stream contained %q\n%s", needle, streamB)
		}
	}
	// The notification event that DID reach the stream is content-free (a `{}` ping).
	if !strings.Contains(streamB, "event: notification") {
		t.Fatalf("no notification ping reached the live stream:\n%s", streamB)
	}
	if strings.Contains(streamB, `"title"`) && strings.Contains(streamB, "A-ONLY") {
		t.Fatalf("notification ping carried content")
	}
	// A's own stream ALSO carries only the content-free ping (content never rides SSE).
	if strings.Contains(streamA, "SECRET-A-CONTENT") {
		t.Fatalf("A's own notification content rode the SSE stream (must resolve via GET)")
	}
	// Gapless for the legitimate recipient: A resolves the real content via the GET.
	_, aResp := getNotifs(t, ts, RoleAdmin, "admin-a", "")
	if !containsID(aResp.Notifications, na.ID) {
		t.Fatalf("recipient A did not get its own notification via GET: %+v", aResp.Notifications)
	}
}

// ---- helpers ---------------------------------------------------------------

func captureSSE(t *testing.T, url string, role Role, sub string, window time.Duration) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), window)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	req.Header.Set("X-Dev-Role", string(role))
	req.Header.Set("X-Dev-Sub", sub)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("open SSE: %v", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body) // blocks until the context deadline cancels the stream
	return string(b)
}

func countUnread(ns []notifDTO) int {
	n := 0
	for _, x := range ns {
		if !x.Read {
			n++
		}
	}
	return n
}

func ofKind(ns []notifDTO, kind string) []notifDTO {
	var out []notifDTO
	for _, x := range ns {
		if x.Kind == kind {
			out = append(out, x)
		}
	}
	return out
}

func hasKind(ns []notifDTO, kind string) bool { return len(ofKind(ns, kind)) > 0 }

func containsID(ns []notifDTO, id string) bool {
	for _, x := range ns {
		if x.ID == id {
			return true
		}
	}
	return false
}

func secretish(s string) bool {
	for _, p := range []string{"sk-ant-", "sk-proj-", "-----BEGIN", "eyJ"} {
		if strings.Contains(s, p) {
			return true
		}
	}
	return false
}
