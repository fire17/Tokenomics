package social

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"tokenomics/internal/core/msg"
	"tokenomics/internal/core/profile"
	"tokenomics/internal/core/registry"
)

// capErrSub embeds the smoke-test fakeSub but fails every send with a queue-cap
// error, so the never-shed refusal (VAL-SOC-006) is exercisable at the social
// surface. It records NOTHING on a refused send — proving no silent discard.
type capErrSub struct {
	fakeSub
	sendErr error
}

func (c *capErrSub) SendMessage(threadID, kind string, body msg.SealedBody) error { return c.sendErr }

func (c *capErrSub) Send(m msg.Message) error { return c.sendErr }

// VAL-SOC-006: a chat send that hits the agent-side queue cap is refused
// (never-shed) with an explicit error carrying the reason — never silently
// dropped. The prescribed evidence is a fake substrate returning a cap error.
func TestSOC006_ChatRefusesAtQueueCap_NeverShed(t *testing.T) {
	capErr := errors.New("msg: outbox at cap (1000 messages awaiting ack) — refusing send, retry after sync (never shed)")
	sub := &capErrSub{fakeSub: fakeSub{friends: []FriendView{{Peer: "dev_b", State: Accepted}}}, sendErr: capErr}
	s := New(sub, "dev_a")

	err := s.Chat("dev_b", "hi")
	if err == nil {
		t.Fatal("chat at the queue cap must refuse with an explicit error, never silently drop")
	}
	if !strings.Contains(err.Error(), "cap") || !strings.Contains(err.Error(), "never shed") {
		t.Fatalf("refusal must carry the cap reason, got %v", err)
	}
	if len(sub.composed) != 0 {
		t.Fatalf("a refused send must queue nothing (never shed), got %d composed", len(sub.composed))
	}
}

// VAL-SOC-012: the default share carries the rec-set ONLY; profile choices travel
// exclusively behind an explicit --with-profile flag (opt-in, minimal consent).
func TestSOC012_DefaultShareIsRecSetOnly_ProfileOptIn(t *testing.T) {
	recs := []registry.Recommendation{validRec("alpha")}

	// No flag ⇒ SealedBody.Choices is empty.
	m, err := PackShareFor("dev_a", "dev_b", recs, "note", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	var sb msg.SealedBody
	if err := json.Unmarshal(m.Body, &sb); err != nil {
		t.Fatal(err)
	}
	if len(sb.Choices) != 0 {
		t.Fatalf("default share must leave Choices empty, got %d bytes", len(sb.Choices))
	}

	// --with-profile ⇒ SealedBody.Choices is populated (and only then).
	prof := &profile.Profile{BaselineModel: "opus", BaselineEffort: "high", PrimaryDriver: "claude"}
	m2, err := PackShareFor("dev_a", "dev_b", recs, "note", true, prof)
	if err != nil {
		t.Fatal(err)
	}
	var sb2 msg.SealedBody
	if err := json.Unmarshal(m2.Body, &sb2); err != nil {
		t.Fatal(err)
	}
	if len(sb2.Choices) == 0 {
		t.Fatal("--with-profile must populate SealedBody.Choices")
	}
}

// VAL-SOC-013: the friend-visible privacy boundary exposes ONLY the display
// handle (dev id + name) across Identity.Resolve — never the profile, usage/
// snapshot, spend, other friends, or auth secrets.
func TestSOC013_PrivacyBoundary_HandleIsDevIDAndNameOnly(t *testing.T) {
	ht := reflect.TypeOf(Handle{})
	if ht.NumField() != 2 {
		t.Fatalf("Handle must expose exactly dev_id+name, got %d fields", ht.NumField())
	}
	forbidden := []string{"profile", "usage", "snapshot", "spend", "cost", "friend", "auth", "secret", "token", "plan"}
	for i := 0; i < ht.NumField(); i++ {
		name := strings.ToLower(ht.Field(i).Name)
		tag := strings.ToLower(ht.Field(i).Tag.Get("json"))
		for _, f := range forbidden {
			if strings.Contains(name, f) || strings.Contains(tag, f) {
				t.Fatalf("Handle leaks a forbidden field %q (matches %q)", ht.Field(i).Name, f)
			}
		}
	}

	id := Identity{Names: map[string]string{"dev_x": "Alice"}}
	if h := id.Resolve("dev_x"); h.DevID != "dev_x" || h.Name != "Alice" {
		t.Fatalf("Resolve must return dev_id+name only, got %+v", h)
	}
	// An unknown dev resolves to dev-id only — no other surface is reachable.
	if h := id.Resolve("dev_unknown"); h.DevID != "dev_unknown" || h.Name != "" {
		t.Fatalf("unknown dev must resolve to dev-id only, got %+v", h)
	}
}

// VAL-SOC-014: T5's anti-abuse limits are CONFIG KEYS with quantified defaults
// (not hardcoded literals); overriding the config changes the effective limit.
func TestSOC014_RateLimitsAreConfigKeysWithDefaults(t *testing.T) {
	got := DefaultConfig()
	want := Config{
		FriendRequestsPerDay:   20,
		FriendRequestBurst:     5,
		SharesPerDay:           60,
		ShareBurst:             10,
		PerPeerSharePerHour:    10,
		ReRequestCooldown:      24 * time.Hour,
		PlausibilityCeiling:    5.0,
		ImportRetentionEntries: 1000,
		ImportRetentionDays:    180,
	}
	if got != want {
		t.Fatalf("config defaults drifted (the config golden):\n got %+v\nwant %+v", got, want)
	}

	// The cooldown gate reads Config.ReRequestCooldown, not a 24h literal:
	// a 1h override silences a 30m re-request and permits a 90m one — both of
	// which the default 24h window would treat identically. This proves the
	// enforcement path is config-driven.
	g := NewCooldownGate(1 * time.Hour)
	t0 := time.Now()
	g.RecordDecline("dev_b", t0)
	if g.AllowReRequest("dev_b", t0.Add(30*time.Minute)) {
		t.Fatal("with a 1h override, a 30m re-request must still be silenced")
	}
	if !g.AllowReRequest("dev_b", t0.Add(90*time.Minute)) {
		t.Fatal("with a 1h override, a 90m re-request must proceed (config-driven, not the 24h literal)")
	}
}

// VAL-SOC-016: sender/actor identity asserted in ANY T5 payload is IGNORED for
// authorization — the sole authority is the server-stamped Message.From;
// FromDevID is advisory display attribution only.
func TestSOC016_MessageFromIsSoleAuthority_BodyIgnored(t *testing.T) {
	rec := validRec("alpha")
	rec.NormalizeAuthored()
	recJSON, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	// A hostile body embeds a spoofed "from": UnpackShare ignores it and keys
	// attribution off the server-stamped Message.From.
	body := []byte(`{"text":"hi","from":"dev_ATTACKER","rec":` + string(recJSON) + `}`)
	set, err := UnpackShare(msg.Message{From: "dev_real", ClientUUID: "b1", Kind: "share", Body: body})
	if err != nil {
		t.Fatal(err)
	}
	if set.Provenance.FromDevID != "dev_real" {
		t.Fatalf("attribution must key off Message.From (dev_real), got %q", set.Provenance.FromDevID)
	}

	// A forged FriendControl.Peer is decoded but is advisory only — it is never
	// an authorization key.
	fc, err := ParseFriendControl([]byte(`{"schema_version":"1","action":"accept","peer":"dev_VICTIM"}`))
	if err != nil {
		t.Fatal(err)
	}
	if fc.Peer != "dev_VICTIM" {
		t.Fatalf("ParseFriendControl should surface the advisory peer, got %q", fc.Peer)
	}

	// The authorization fast-path reads the authoritative friend edge keyed by
	// peer id from Friends(), NOT any body-asserted field: the real edge peer is
	// a friend; the body-forged peer is not.
	sub := &fakeSub{friends: []FriendView{{Peer: "dev_real", State: Accepted}}}
	s := New(sub, "dev_me")
	if ok, err := s.IsAcceptedFriend("dev_real"); err != nil || !ok {
		t.Fatalf("IsAcceptedFriend must key off the authoritative edge, got ok=%v err=%v", ok, err)
	}
	if ok, _ := s.IsAcceptedFriend("dev_VICTIM"); ok {
		t.Fatal("a body-asserted peer must not grant friendship")
	}
}
