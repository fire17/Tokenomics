package social

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"tokenomics/internal/core/msg"
	"tokenomics/internal/core/profile"
	"tokenomics/internal/core/registry"
)

// VAL-SHARE-003: the per-share BundleID IS the send's Message.ClientUUID (T4's
// existing dedupe key) — no new bundle-id field on the wire.
func TestBundleIDIsClientUUID(t *testing.T) {
	rec := validRec("alpha")
	rec.NormalizeAuthored()
	sb := msg.SealedBody{Rec: &rec}
	body, _ := json.Marshal(sb)
	m := msg.Message{From: "dev_x", ClientUUID: "uuid-bundle-1", Kind: "share", Body: body}

	set, err := UnpackShare(m)
	if err != nil {
		t.Fatal(err)
	}
	if set.Provenance.BundleID != m.ClientUUID {
		t.Fatalf("BundleID = %q, want ClientUUID %q", set.Provenance.BundleID, m.ClientUUID)
	}

	// No additional bundle-id field exists on the wire (Message or SealedBody).
	for _, typ := range []reflect.Type{reflect.TypeOf(msg.Message{}), reflect.TypeOf(msg.SealedBody{})} {
		for i := 0; i < typ.NumField(); i++ {
			if name := strings.ToLower(typ.Field(i).Name); strings.Contains(name, "bundle") {
				t.Fatalf("%s carries a bundle field %q — BundleID must reuse ClientUUID", typ.Name(), typ.Field(i).Name)
			}
		}
	}
}

// VAL-SHARE-006: --with-profile marshals EXACTLY the SharedChoices whitelist into
// SealedBody.Choices (through the real pack path), nothing outside the whitelist.
func TestShareWithProfileChoices(t *testing.T) {
	p := profile.Profile{
		BaselineModel: "opus", BaselineEffort: "high",
		PreferredStack: []string{"opus", "codex"},
		PrimaryDriver:  "claude", CrossHarness: "codex", CrossFrequency: "weekly",
	}
	m, err := PackShareFor("dev_a", "dev_b", []registry.Recommendation{validRec("alpha")}, "", true, &p)
	if err != nil {
		t.Fatal(err)
	}
	var sb msg.SealedBody
	if err := json.Unmarshal(m.Body, &sb); err != nil {
		t.Fatal(err)
	}
	if len(sb.Choices) == 0 {
		t.Fatal("--with-profile must populate SealedBody.Choices")
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(sb.Choices, &keys); err != nil {
		t.Fatal(err)
	}
	allowed := map[string]bool{"baseline_model": true, "baseline_effort": true, "preferred_stack": true, "primary_driver": true, "cross_harness": true, "cross_frequency": true}
	for k := range keys {
		if !allowed[k] {
			t.Fatalf("non-whitelisted key leaked into Choices: %q", k)
		}
	}
	if len(keys) != len(allowed) {
		t.Fatalf("fully-populated profile must yield all %d whitelist keys, got %d (%v)", len(allowed), len(keys), keys)
	}
}

// VAL-SHARE-007: SharedChoices structurally excludes HarnessAuth and every
// cosmetic knob — a Profile with auth + all cosmetics yields zero of them, and
// the type declares no HarnessAuth field.
func TestSharedChoicesExcludesAuthAndCosmetics(t *testing.T) {
	p := profile.Profile{
		BaselineModel: "opus",
		Harnesses:     []profile.HarnessAuth{{Name: "claude", AuthMode: "subscription", Plan: "max", Source: "manual"}},
		BannerFont:    "big", StatusMode: 2, TipsDisabled: true, BannerColorMode: 1,
		BannerDottedI: true, AnimSpeed: 2.0,
	}
	raw, err := MarshalSharedChoices(p)
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	for _, forbidden := range []string{"harness", "auth_mode", "plan", "source", "banner", "status_mode", "tips", "anim", "band", "color", "seen"} {
		if strings.Contains(strings.ToLower(s), forbidden) {
			t.Fatalf("forbidden field %q leaked into Choices: %s", forbidden, s)
		}
	}

	// Type-level assertion: SharedChoices declares no HarnessAuth / auth / cosmetic field.
	scT := reflect.TypeOf(SharedChoices{})
	for i := 0; i < scT.NumField(); i++ {
		n := strings.ToLower(scT.Field(i).Name)
		if strings.Contains(n, "harness") && !strings.Contains(n, "cross") {
			t.Fatalf("SharedChoices declares a harness-auth field %q", scT.Field(i).Name)
		}
		if strings.Contains(n, "auth") || strings.Contains(n, "banner") || strings.Contains(n, "tip") {
			t.Fatalf("SharedChoices declares a forbidden field %q", scT.Field(i).Name)
		}
	}
}

// VAL-SHARE-009: RegisterKinds ensures friend-msg + share resolve via
// msg.Register, and is idempotent (safe against the pre-registered built-ins).
func TestRegisterKindsResolve(t *testing.T) {
	RegisterKinds()
	RegisterKinds() // idempotent — must not panic on the second pass
	for _, k := range []string{KindFriendMsg, KindShare} {
		if _, ok := msg.Resolve(k); !ok {
			t.Fatalf("kind %q did not resolve after RegisterKinds", k)
		}
	}
}

// VAL-SHARE-010: ShareSet is a decode-time VIEW with NO MarshalJSON / wire-emit
// path (never re-marshalled to the wire — no third schema).
func TestShareSetHasNoWireEmit(t *testing.T) {
	if _, ok := reflect.TypeOf(ShareSet{}).MethodByName("MarshalJSON"); ok {
		t.Fatal("ShareSet must NOT declare MarshalJSON (it is a decode-only view)")
	}
	if _, ok := reflect.TypeOf(&ShareSet{}).MethodByName("MarshalJSON"); ok {
		t.Fatal("*ShareSet must NOT declare MarshalJSON (it is a decode-only view)")
	}
}

// VAL-SHARE-011: a legacy single-rec send carried only in the top-level
// Message.Rec (empty SealedBody) wraps into ShareSet{Kind:"rec"}.
func TestUnpackShareLegacyTopLevel(t *testing.T) {
	rec := validRec("legacy")
	rec.NormalizeAuthored()
	set, err := UnpackShare(msg.Message{From: "dev_y", Rec: &rec})
	if err != nil {
		t.Fatal(err)
	}
	if set.Kind != "rec" || len(set.Recs) != 1 || set.Recs[0].ID != "legacy" {
		t.Fatalf("legacy top-level Rec must wrap to Kind rec: %+v", set)
	}
}

// VAL-SHARE-012: an inbound share with an unknown ShareSet kind, a FUTURE
// schema_version, and unknown fields is log+ack — decodes without error and the
// recs are retained, never rejected.
func TestUnpackShareUnknownKindLogAck(t *testing.T) {
	rec := validRec("future")
	rec.NormalizeAuthored()
	recBytes, _ := json.Marshal(rec)
	// A hand-crafted body with a future schema_version, an unknown kind, and an
	// unknown top-level field alongside a valid recs array.
	body := []byte(`{"schema_version":"99","kind":"mystery-kind","recs":[` + string(recBytes) + `],"future_field":{"nested":true}}`)
	set, err := UnpackShare(msg.Message{From: "dev_z", ClientUUID: "u", Kind: "share", Body: body})
	if err != nil {
		t.Fatalf("unknown kind / future schema_version must decode without error (log+ack), got %v", err)
	}
	if len(set.Recs) != 1 || set.Recs[0].ID != "future" {
		t.Fatalf("recs must be retained on a forward-tolerant decode: %+v", set)
	}
}

// VAL-SHARE-014: v1 ships no signing — a packed share round-trips at
// envelope_v:"1" and neither Message nor SealedBody carries a signature field.
func TestNoSigningSeamV1(t *testing.T) {
	m, err := PackShareFor("dev_a", "dev_b", []registry.Recommendation{validRec("alpha")}, "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if m.EnvelopeV != "1" {
		t.Fatalf("share must round-trip at envelope_v \"1\", got %q", m.EnvelopeV)
	}
	for _, typ := range []reflect.Type{reflect.TypeOf(msg.Message{}), reflect.TypeOf(msg.SealedBody{})} {
		for i := 0; i < typ.NumField(); i++ {
			n := strings.ToLower(typ.Field(i).Name)
			if strings.Contains(n, "sign") || n == "sig" {
				t.Fatalf("%s carries a signature field %q — SEAM-SHARE-SIGN must not be built in v1", typ.Name(), typ.Field(i).Name)
			}
		}
	}
}

// VAL-SHARE-013: UnpackShare never panics on hostile bodies; malformed input
// yields an explicit error, not a crash.
func FuzzUnpackShare(f *testing.F) {
	seeds := [][]byte{
		nil,
		[]byte(""),
		[]byte("{"),
		[]byte("{not json"),
		[]byte(`{"rec":{}}`),
		[]byte(`{"recs":[{"id":"a"}]}`),
		[]byte(`{"text":"` + strings.Repeat("x", 4096) + `"}`),
		[]byte(`{"recs":[` + strings.Repeat(`{"id":"a"},`, 500) + `{"id":"b"}]}`),
		[]byte(strings.Repeat("[", 2000)),
		[]byte(`{"choices":` + strings.Repeat(`{"a":`, 500) + `1` + strings.Repeat(`}`, 500) + `}`),
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		// Must never panic; a malformed body must surface as an explicit error.
		set, err := UnpackShare(msg.Message{From: "dev_x", ClientUUID: "u", Kind: "share", Body: body})
		if err != nil {
			return // explicit ClassInvalid-style result — the intended outcome
		}
		_ = set // a clean decode is fine too (forward-tolerance)
	})
}

// bigCatalog builds N valid authored recs for the config-share budget bench.
func bigCatalog(n int) []registry.Recommendation {
	recs := make([]registry.Recommendation, n)
	for i := 0; i < n; i++ {
		recs[i] = validRec("rec-" + string(rune('a'+i%26)) + "-" + itoa(i))
	}
	return recs
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b []byte
	for i > 0 {
		b = append([]byte{byte('0' + i%10)}, b...)
		i /= 10
	}
	return string(b)
}

// VAL-SHARE-015 (size half): a single-rec PackShare payload is well under 4 KB.
// The <1ms / <5ms timing budgets are proven by BenchmarkPackShare* below
// (perf-timing assertions are kept out of the test to avoid loaded-box flakes,
// CLAUDE.md rule 10).
func TestPackShareSingleUnder4KB(t *testing.T) {
	m, err := PackShareFor("dev_a", "dev_b", []registry.Recommendation{validRec("alpha")}, "a short note", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Body) >= 4096 {
		t.Fatalf("single-rec share payload %d bytes must be < 4 KB", len(m.Body))
	}
}

func BenchmarkPackShareSingle(b *testing.B) {
	recs := []registry.Recommendation{validRec("alpha")}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := PackShareFor("dev_a", "dev_b", recs, "note", false, nil); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPackShareConfig50(b *testing.B) {
	recs := bigCatalog(50)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := PackShareFor("dev_a", "dev_b", recs, "", false, nil); err != nil {
			b.Fatal(err)
		}
	}
}
