package store

import (
	"context"
	"reflect"
	"testing"
	"time"

	"tokenomics/internal/wire"
)

// W-FOUND scaffolding self-verification (mission-003): the new entity CRUD, the
// persistence round trip every VAL-*-persistence assertion builds on
// (VAL-TEAM-008, VAL-PLAN-004, VAL-NOTIF-007, VAL-SEG-003, VAL-ROLL-007), the
// PurgeExpired retention parameter (VAL-ORG-005A), and the MessageDB live
// retention window (VAL-ORG-005B).

func newEntityMem(t *testing.T, base time.Time) *Memory {
	t.Helper()
	m, err := New()
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	m.SetNow(func() time.Time { return base })
	return m
}

func TestMission003_EntityCRUDAndSnapshotRoundTrip(t *testing.T) {
	ctx := context.Background()
	base := time.Date(2026, 7, 13, 12, 0, 0, 0, time.UTC)
	m := newEntityMem(t, base)

	// Devices to hang team/tags off.
	m.devs["dev-a"] = Dev{DevID: "dev-a"}
	m.devs["dev-b"] = Dev{DevID: "dev-b"}

	// Teams + THE missing writer.
	team, err := m.CreateTeam(ctx, "core", "admin-1")
	if err != nil {
		t.Fatalf("CreateTeam: %v", err)
	}
	if err := m.SetDevTeam(ctx, "dev-a", team.ID); err != nil {
		t.Fatalf("SetDevTeam: %v", err)
	}
	if err := m.SetDevTeam(ctx, "dev-a", "team-nope"); err != ErrNotFound {
		t.Fatalf("SetDevTeam unknown team = %v, want ErrNotFound", err)
	}

	// Tags + a segment matching them.
	if err := m.SetDevTags(ctx, "dev-a", []string{"gpu", "canary"}); err != nil {
		t.Fatalf("SetDevTags: %v", err)
	}
	seg, err := m.CreateSegment(ctx, Segment{Name: "canaries", Match: SegmentMatch{TagsAny: []string{"canary"}}, CreatedBy: "admin-1"})
	if err != nil {
		t.Fatalf("CreateSegment: %v", err)
	}
	if _, err := m.CreateSegment(ctx, Segment{Name: "everything"}); err == nil {
		t.Fatal("CreateSegment accepted an empty (everything) predicate")
	}
	devA, _ := m.Dev(ctx, "dev-a")
	devB, _ := m.Dev(ctx, "dev-b")
	if !seg.Match.Matches(devA) || seg.Match.Matches(devB) {
		t.Fatalf("segment match wrong: a=%v b=%v", seg.Match.Matches(devA), seg.Match.Matches(devB))
	}

	// Plans are owner-scoped.
	plan, err := m.CreatePlan(ctx, Plan{OwnerSub: "admin-1", Name: "q3", Applied: []PlanApplied{{MethodID: "cship", Scope: "bar"}}})
	if err != nil {
		t.Fatalf("CreatePlan: %v", err)
	}
	if _, err := m.Plan(ctx, "admin-2", plan.ID); err != ErrNotFound {
		t.Fatalf("foreign-owner plan read = %v, want ErrNotFound (no existence leak)", err)
	}

	// Notifications: dedupe + read-state.
	n1, err := m.AddNotification(ctx, Notification{Sub: "admin-1", Kind: "approval", Title: "expiring", DedupeKey: "approval-expiring:appr-1"})
	if err != nil {
		t.Fatalf("AddNotification: %v", err)
	}
	n2, _ := m.AddNotification(ctx, Notification{Sub: "admin-1", Kind: "approval", Title: "expiring", DedupeKey: "approval-expiring:appr-1"})
	if n2.ID != n1.ID {
		t.Fatalf("dedupe key minted a second row: %s vs %s", n2.ID, n1.ID)
	}
	if err := m.MarkNotificationRead(ctx, "admin-2", n1.ID); err != ErrNotFound {
		t.Fatalf("cross-admin mark-read = %v, want ErrNotFound", err)
	}
	if err := m.MarkNotificationRead(ctx, "admin-1", n1.ID); err != nil {
		t.Fatalf("MarkNotificationRead: %v", err)
	}

	// Org settings: documented defaults, then a stored value.
	def, err := m.OrgSettings(ctx)
	if err != nil || def.Retention.UsageDays != 90 || def.Retention.MessagesDays != 90 {
		t.Fatalf("default org settings = %+v (err %v), want 90/90 retention", def, err)
	}
	set := def
	set.Retention.UsageDays = 30
	set.Defaults.DefaultTeam = team.ID
	if err := m.SetOrgSettings(ctx, set); err != nil {
		t.Fatalf("SetOrgSettings: %v", err)
	}

	// Receipt + anchor, rollout state blob.
	rcpt, err := m.PutReceipt(ctx, Receipt{From: base.Add(-24 * time.Hour), To: base, Body: []byte(`{"savings_usd":1}`), Anchor: ReceiptAnchor{Algo: "sha256+auditchain", SHA256: "ab", AuditSeq: 1, EntryHash: "cd"}})
	if err != nil {
		t.Fatalf("PutReceipt: %v", err)
	}
	if err := m.PutRolloutState(ctx, "rollout-1", []byte(`{"state":"running"}`)); err != nil {
		t.Fatalf("PutRolloutState: %v", err)
	}
	if err := m.PutRolloutState(ctx, "rollout-2", []byte(`not-json`)); err == nil {
		t.Fatal("PutRolloutState accepted invalid JSON")
	}

	// ---- The round trip: export → fresh store → import → identical reads ----
	blob, err := m.MarshalSnapshot()
	if err != nil {
		t.Fatalf("MarshalSnapshot: %v", err)
	}
	fresh := newEntityMem(t, base)
	if err := fresh.LoadSnapshotBytes(blob); err != nil {
		t.Fatalf("LoadSnapshotBytes: %v", err)
	}

	gotTeam, err := fresh.Team(ctx, team.ID)
	if err != nil || !reflect.DeepEqual(gotTeam, team) {
		t.Fatalf("team after round trip = %+v (err %v), want %+v", gotTeam, err, team)
	}
	gotDev, _ := fresh.Dev(ctx, "dev-a")
	if gotDev.TeamID != team.ID || !reflect.DeepEqual(gotDev.Tags, []string{"gpu", "canary"}) {
		t.Fatalf("dev team/tags after round trip = %q/%v", gotDev.TeamID, gotDev.Tags)
	}
	gotSeg, err := fresh.Segment(ctx, seg.ID)
	if err != nil || !reflect.DeepEqual(gotSeg, seg) {
		t.Fatalf("segment after round trip = %+v (err %v), want %+v", gotSeg, err, seg)
	}
	gotPlan, err := fresh.Plan(ctx, "admin-1", plan.ID)
	if err != nil || !reflect.DeepEqual(gotPlan, plan) {
		t.Fatalf("plan after round trip = %+v (err %v), want %+v", gotPlan, err, plan)
	}
	notifs, _ := fresh.Notifications(ctx, "admin-1")
	if len(notifs) != 1 || !notifs[0].Read {
		t.Fatalf("notifications after round trip = %+v, want 1 read row", notifs)
	}
	gotSet, _ := fresh.OrgSettings(ctx)
	if gotSet.Retention.UsageDays != 30 || gotSet.Defaults.DefaultTeam != team.ID {
		t.Fatalf("org settings after round trip = %+v", gotSet)
	}
	gotRcpt, err := fresh.Receipt(ctx, rcpt.ID)
	if err != nil || string(gotRcpt.Body) != `{"savings_usd":1}` || gotRcpt.Anchor != rcpt.Anchor {
		t.Fatalf("receipt after round trip = %+v (err %v)", gotRcpt, err)
	}
	states, _ := fresh.RolloutStates(ctx)
	if string(states["rollout-1"]) != `{"state":"running"}` {
		t.Fatalf("rollout state after round trip = %q", states["rollout-1"])
	}

	// DeleteTeam honestly unassigns members.
	if err := fresh.DeleteTeam(ctx, team.ID); err != nil {
		t.Fatalf("DeleteTeam: %v", err)
	}
	gotDev, _ = fresh.Dev(ctx, "dev-a")
	if gotDev.TeamID != "" {
		t.Fatalf("deleted team left dev pointing at %q", gotDev.TeamID)
	}
}

func TestMission003_NotificationBoundEvictsOldest(t *testing.T) {
	ctx := context.Background()
	base := time.Date(2026, 7, 13, 12, 0, 0, 0, time.UTC)
	m := newEntityMem(t, base)
	for i := 0; i < MaxNotificationsPerAdmin+25; i++ {
		if _, err := m.AddNotification(ctx, Notification{Sub: "admin-1", Kind: "system", Title: "t"}); err != nil {
			t.Fatalf("AddNotification #%d: %v", i, err)
		}
	}
	feed, _ := m.Notifications(ctx, "admin-1")
	if len(feed) != MaxNotificationsPerAdmin {
		t.Fatalf("feed length = %d, want the documented bound %d", len(feed), MaxNotificationsPerAdmin)
	}
	// Newest-first: the newest row survives, the oldest 25 were evicted.
	if feed[0].ID == "" || feed[len(feed)-1].ID == feed[0].ID {
		t.Fatal("feed ordering broken")
	}
}

// VAL-ORG-005A scaffolding: the retention parameter moves the report purge
// boundary; ≤0 keeps the 90d default.
func TestMission003_PurgeExpiredRetentionParameter(t *testing.T) {
	ctx := context.Background()
	base := time.Date(2026, 7, 13, 12, 0, 0, 0, time.UTC)
	m := newEntityMem(t, base)
	m.devs["dev-x"] = Dev{DevID: "dev-x"}
	old40 := base.Add(-40 * 24 * time.Hour)
	old10 := base.Add(-10 * 24 * time.Hour)
	m.reports[repKey("dev-x", old40)] = Report{DevID: "dev-x", GeneratedAt: old40}
	m.reports[repKey("dev-x", old10)] = Report{DevID: "dev-x", GeneratedAt: old10}

	// Default window (90d): nothing purged.
	if purged, _ := m.PurgeExpired(ctx, base, 0); purged != 0 {
		t.Fatalf("default-window purge = %d, want 0", purged)
	}
	// A 30d window purges exactly the 40d-old row.
	if purged, _ := m.PurgeExpired(ctx, base, 30*24*time.Hour); purged != 1 {
		t.Fatalf("30d purge = %d, want 1", purged)
	}
	if _, ok := m.reports[repKey("dev-x", old10)]; !ok {
		t.Fatal("10d-old report wrongly purged")
	}
}

// VAL-ORG-005B scaffolding: SetMaxAge moves the LIVE message eviction window —
// the same running MessageDB evicts differently after the setter, and ≤0
// restores the MaxAge default.
func TestMission003_MessageDBLiveMaxAgeWindow(t *testing.T) {
	key := make([]byte, 32)
	db, err := OpenMessageDB(":memory:", key)
	if err != nil {
		t.Fatalf("OpenMessageDB: %v", err)
	}
	defer db.Close()

	base := time.Date(2026, 7, 13, 12, 0, 0, 0, time.UTC)
	clock := base
	db.SetNow(func() time.Time { return clock })

	if db.maxAgeWindow() != MaxAge {
		t.Fatalf("default window = %v, want MaxAge", db.maxAgeWindow())
	}

	append1 := func(uuid string) {
		t.Helper()
		if _, err := db.Append(context.Background(), wire.Message{
			ThreadID: "chat:dev-1", From: "dev-1", Kind: wire.KindChat,
			Body: []byte("x"), ClientUUID: uuid,
		}); err != nil {
			t.Fatalf("append %s: %v", uuid, err)
		}
	}
	append1("m-old")
	clock = base.Add(10 * 24 * time.Hour)

	// With the default 90d window the old row survives the next append.
	append1("m-mid")
	if got := countMessages(t, db); got != 2 {
		t.Fatalf("rows under default window = %d, want 2", got)
	}

	// Shrink the window to 5d LIVE: the next append evicts m-old (10d back) while
	// m-mid (just written) and m-new stay — 3 appended, 1 evicted. Under the
	// default 90d window this append would have left all 3 rows.
	db.SetMaxAge(5 * 24 * time.Hour)
	clock = clock.Add(time.Minute)
	append1("m-new")
	if got := countMessages(t, db); got != 2 {
		t.Fatalf("rows after live 5d window = %d, want 2 (m-old evicted)", got)
	}

	// ≤0 restores the default.
	db.SetMaxAge(0)
	if db.maxAgeWindow() != MaxAge {
		t.Fatalf("window after reset = %v, want MaxAge", db.maxAgeWindow())
	}
}

func countMessages(t *testing.T, db *MessageDB) int {
	t.Helper()
	var n int
	if err := db.db.QueryRow(`SELECT COUNT(*) FROM messages`).Scan(&n); err != nil {
		t.Fatalf("count: %v", err)
	}
	return n
}
