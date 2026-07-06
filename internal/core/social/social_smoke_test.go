package social

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"tokenomics/internal/core/msg"
	"tokenomics/internal/core/profile"
	"tokenomics/internal/core/registry"
	"tokenomics/internal/core/usercatalog"
)

// fakeSub is an in-memory Substrate that records outbound sends so tests can
// assert social's send behavior without a transport.
type fakeSub struct {
	sends    []msg.Message
	composed []struct {
		Thread, Kind string
		Body         msg.SealedBody
	}
	friends []FriendView
	inbox   []msg.Message
}

func (f *fakeSub) Send(m msg.Message) error { f.sends = append(f.sends, m); return nil }
func (f *fakeSub) SendMessage(thread, kind string, body msg.SealedBody) error {
	f.composed = append(f.composed, struct {
		Thread, Kind string
		Body         msg.SealedBody
	}{thread, kind, body})
	return nil
}
func (f *fakeSub) Inbox() []msg.Message           { return f.inbox }
func (f *fakeSub) Friends() ([]FriendView, error) { return f.friends, nil }

func validRec(id string) registry.Recommendation {
	return registry.Recommendation{
		ID:                  id,
		Title:               "Rec " + id,
		Description:         "a real description",
		EffectiveMultiplier: 2.0,
		Category:            "authored",
	}
}

// VAL-FRIENDSM-001/002: enums are exactly 5 states / 7 actions, no blocked_in/declined.
func TestFriendEnums(t *testing.T) {
	if len(States) != 5 {
		t.Fatalf("want 5 states, got %d", len(States))
	}
	for _, s := range States {
		if s == "blocked_in" || s == "declined" {
			t.Fatalf("forbidden state present: %q", s)
		}
	}
	if len(Actions) != 7 {
		t.Fatalf("want 7 actions, got %d", len(Actions))
	}
}

// VAL-FRIENDSM-003/004/005: total + deterministic table; illegal leaves state unchanged; decline round-trip.
func TestTransitionTable(t *testing.T) {
	for _, s := range States {
		for _, a := range Actions {
			next1, err1 := Transition(s, a)
			next2, err2 := Transition(s, a)
			if (err1 == nil) != (err2 == nil) || next1 != next2 {
				t.Fatalf("non-deterministic transition (%s,%s)", s, a)
			}
			if err1 != nil && next1 != s {
				t.Fatalf("illegal (%s,%s) must return input state, got %s", s, a, next1)
			}
		}
	}
	if got, err := Transition(Stranger, ActAccept); err == nil || got != Stranger {
		t.Fatalf("accept-from-stranger must error and keep state, got %s err=%v", got, err)
	}
	if got, _ := Transition(PendingIn, ActDecline); got != Stranger {
		t.Fatalf("decline must return to stranger, got %s", got)
	}
	if got, _ := Transition(Stranger, ActRequest); got != PendingOut {
		t.Fatalf("re-request after decline must be pending_out, got %s", got)
	}
	if got, _ := Transition(Blocked, ActUnblock); got != Stranger {
		t.Fatalf("unblock must never restore accepted, got %s", got)
	}
}

// VAL-FRIENDSM-006: exact {schema_version,action,peer} golden bytes.
func TestFriendControlGolden(t *testing.T) {
	b, err := NewFriendControl(ActRequest, "dev_42").Marshal()
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"schema_version":"1","action":"request","peer":"dev_42"}`
	if string(b) != want {
		t.Fatalf("golden mismatch:\n got %s\nwant %s", b, want)
	}
}

// VAL-FRIENDSM-008: SetFriend emits exactly one friend-msg carrying the marshalled control.
func TestSetFriendEmitsOne(t *testing.T) {
	f := &fakeSub{}
	s := New(f, "dev_a")
	if err := s.SetFriend("dev_b", ActRequest); err != nil {
		t.Fatal(err)
	}
	if len(f.sends) != 1 {
		t.Fatalf("want 1 send, got %d", len(f.sends))
	}
	m := f.sends[0]
	if m.Kind != "friend-msg" {
		t.Fatalf("want friend-msg, got %q", m.Kind)
	}
	fc, err := ParseFriendControl(m.Body)
	if err != nil || fc.Action != ActRequest || fc.Peer != "dev_b" {
		t.Fatalf("bad control body: %+v err=%v", fc, err)
	}
}

// VAL-SOC-001/003: chat to an accepted friend sends on peer thread; to a stranger refuses with zero sends.
func TestChatGuards(t *testing.T) {
	f := &fakeSub{friends: []FriendView{{Peer: "dev_b", State: Accepted}}}
	s := New(f, "dev_a")
	if err := s.Chat("dev_b", "hi"); err != nil {
		t.Fatal(err)
	}
	if len(f.composed) != 1 || f.composed[0].Kind != "chat" || f.composed[0].Thread != msg.PeerThread("dev_a", "dev_b") {
		t.Fatalf("bad chat compose: %+v", f.composed)
	}
	if err := s.Chat("stranger", "hi"); err == nil {
		t.Fatal("chat to stranger must refuse")
	}
	if len(f.composed) != 1 {
		t.Fatalf("refused chat must emit nothing, got %d", len(f.composed))
	}
}

// VAL-SHARE-001/002/004/005: single fills Rec+top-level; config fills Recs; invalid refuses; over-cap refuses.
func TestPackShare(t *testing.T) {
	f := &fakeSub{friends: []FriendView{{Peer: "dev_b", State: Accepted}}}
	s := New(f, "dev_a")

	m, err := s.PackShare("dev_b", []registry.Recommendation{validRec("alpha")}, "note", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	var sb msg.SealedBody
	_ = json.Unmarshal(m.Body, &sb)
	if sb.Rec == nil || m.Rec == nil || len(sb.Recs) != 0 || m.Kind != "share" {
		t.Fatalf("single-rec share must fill SealedBody.Rec AND top-level Rec: %+v", m)
	}

	m2, err := s.PackShare("dev_b", []registry.Recommendation{validRec("alpha"), validRec("beta")}, "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	var sb2 msg.SealedBody
	_ = json.Unmarshal(m2.Body, &sb2)
	if len(sb2.Recs) != 2 || sb2.Rec != nil || m2.Rec != nil {
		t.Fatalf("config share must fill SealedBody.Recs only: %+v", sb2)
	}

	bad := validRec("bad")
	bad.EffectiveMultiplier = 0
	if _, err := s.PackShare("dev_b", []registry.Recommendation{bad}, "", false, nil); err == nil {
		t.Fatal("invalid rec must refuse-send")
	}

	big := validRec("big")
	big.Description = strings.Repeat("x", maxShareBodyBytes+10)
	if _, err := s.PackShare("dev_b", []registry.Recommendation{big}, "", false, nil); err == nil {
		t.Fatal("over-cap share must refuse-send")
	}
}

// VAL-SHARE-006/007: whitelist projects only the six fields; HarnessAuth/cosmetics excluded.
func TestSharedChoicesWhitelist(t *testing.T) {
	p := profile.Profile{BaselineModel: "opus", BaselineEffort: "high", PrimaryDriver: "claude"}
	raw, err := MarshalSharedChoices(p)
	if err != nil {
		t.Fatal(err)
	}
	var keys map[string]json.RawMessage
	_ = json.Unmarshal(raw, &keys)
	allowed := map[string]bool{"baseline_model": true, "baseline_effort": true, "preferred_stack": true, "primary_driver": true, "cross_harness": true, "cross_frequency": true}
	for k := range keys {
		if !allowed[k] {
			t.Fatalf("non-whitelisted key leaked: %q", k)
		}
	}
	if strings.Contains(string(raw), "harness_auth") || strings.Contains(string(raw), "plan") {
		t.Fatalf("auth field leaked into choices: %s", raw)
	}
}

// VAL-SHARE-010/011/013: decode-time view; legacy top-level wrap; never panics on garbage.
func TestUnpackShare(t *testing.T) {
	rec := validRec("alpha")
	rec.NormalizeAuthored()
	sb := msg.SealedBody{Text: "hello", Rec: &rec}
	body, _ := json.Marshal(sb)
	set, err := UnpackShare(msg.Message{From: "dev_x", ClientUUID: "uuid-1", Kind: "share", Body: body})
	if err != nil || len(set.Recs) != 1 || set.Provenance.FromDevID != "dev_x" || set.Provenance.BundleID != "uuid-1" || set.Provenance.Note != "hello" {
		t.Fatalf("bad share view: %+v err=%v", set, err)
	}

	legacy, err := UnpackShare(msg.Message{From: "dev_y", Rec: &rec})
	if err != nil || legacy.Kind != "rec" || len(legacy.Recs) != 1 {
		t.Fatalf("legacy top-level Rec must wrap to Kind rec: %+v", legacy)
	}

	if _, err := UnpackShare(msg.Message{Body: []byte("{not json")}); err == nil {
		t.Fatal("malformed body must return an explicit error (no panic)")
	}
}

// VAL-IMPORT-001/004/013: five-way classify, identical no-op, confidence clamp.
func TestBuildPlan(t *testing.T) {
	mine := validRec("alpha")
	mine.NormalizeAuthored()
	store := usercatalog.Store{Recommendations: []registry.Recommendation{mine}}

	incoming := validRec("beta")
	incoming.Confidence = "high" // hostile — must be clamped to low
	set := ShareSet{Recs: []registry.Recommendation{incoming, mine}}

	plan := BuildPlan(set, func(string) bool { return false }, store, DefaultConfig())
	if len(plan.Items) != 2 {
		t.Fatalf("want 2 items, got %d", len(plan.Items))
	}
	if plan.Items[0].Class != ClassNew {
		t.Fatalf("beta should be New, got %s", plan.Items[0].Class)
	}
	if plan.Items[0].Rec.Confidence != "low" {
		t.Fatalf("confidence must be clamped to low, got %q", plan.Items[0].Rec.Confidence)
	}
	if plan.Items[1].Class != ClassIdentical {
		t.Fatalf("re-import of same rec should be Identical, got %s", plan.Items[1].Class)
	}
}

// VAL-IMPORT-009: Apply performs exactly one Save.
func TestApplyOneSave(t *testing.T) {
	set := ShareSet{Recs: []registry.Recommendation{validRec("gamma")}}
	plan := BuildPlan(set, nil, usercatalog.Store{}, DefaultConfig())
	saves := 0
	_, err := Apply(plan, usercatalog.Store{}, Selection{All: true}, Provenance{FromDevID: "dev_x"}, func(usercatalog.Store) (string, error) {
		saves++
		return "/tmp/x", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if saves != 1 {
		t.Fatalf("want exactly 1 Save, got %d", saves)
	}
}

// VAL-SOC-008/009/010/011/015: summary derivation, consent, cooldown.
func TestCoreDerivations(t *testing.T) {
	pt := msg.PeerThread("dev_a", "dev_b")
	inbox := []msg.Message{
		{Kind: "share", ThreadID: pt},
		{Kind: "chat", ThreadID: pt},
	}
	badge := msg.Badge{PerThread: map[string]int{pt: 3}}
	friends := []FriendView{{Peer: "dev_c", State: PendingIn}, {Peer: "dev_b", State: Accepted}}
	s := Summary(inbox, badge, friends)
	if s.IncomingShares != 1 || s.UnreadChat != 2 || s.FriendPending != 1 {
		t.Fatalf("bad summary: %+v", s)
	}

	if !ReceiveConsent(Accepted, false) || ReceiveConsent(Stranger, false) || ReceiveConsent(Accepted, true) {
		t.Fatal("consent must accept accepted+unmuted only")
	}

	g := NewCooldownGate(24 * time.Hour)
	t0 := time.Now()
	g.RecordDecline("dev_b", t0)
	if g.AllowReRequest("dev_b", t0.Add(1*time.Hour)) {
		t.Fatal("re-request within cooldown must be silenced")
	}
	if !g.AllowReRequest("dev_b", t0.Add(25*time.Hour)) {
		t.Fatal("re-request after cooldown must proceed")
	}
}

// VAL-IMPORT-022: imports.json audit table is retention-bounded (entry cap).
func TestImportsRetention(t *testing.T) {
	cfg := DefaultConfig()
	cfg.ImportRetentionEntries = 3
	var tbl ImportsTable
	now := time.Now()
	for i := 0; i < 10; i++ {
		tbl.Append([]ProvenanceRow{{RecID: "r", At: now.Add(time.Duration(i) * time.Minute)}}, cfg, now.Add(time.Duration(i)*time.Minute))
	}
	if len(tbl.Rows) != 3 {
		t.Fatalf("want 3 retained rows, got %d", len(tbl.Rows))
	}
}
