package msg

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"testing"
)

// chatFakeSealer is a REVERSIBLE fake E2E sealer (a stand-in HPKESealer with
// admin-key custody): Seal XORs the plaintext with its key material and emits
// the {ct,n} valid-JSON frame at envelope_v "2"; Open reverses it. The key
// bytes never appear in the frame (the ciphertext is the XOR), which is what
// lets CHAT-012 assert key material never reaches disk.
type chatFakeSealer struct {
	key   []byte
	nonce []byte
}

func newChatFakeSealer() *chatFakeSealer {
	return &chatFakeSealer{
		key:   []byte("KEYMATERIAL-SENTINEL-99-KEYMATERIAL-SENTINEL-99"),
		nonce: []byte("fake-nonce-000001"),
	}
}

func (f *chatFakeSealer) xor(in []byte) []byte {
	out := make([]byte, len(in))
	for i := range in {
		out[i] = in[i] ^ f.key[i%len(f.key)]
	}
	return out
}

func (f *chatFakeSealer) Seal(_ string, plain []byte) ([]byte, string, error) {
	frame, err := json.Marshal(sealedFrame{
		Ct: base64.StdEncoding.EncodeToString(f.xor(plain)),
		N:  base64.StdEncoding.EncodeToString(f.nonce),
	})
	if err != nil {
		return nil, "", err
	}
	return frame, "2", nil
}

func (f *chatFakeSealer) Open(env []byte, v string) ([]byte, error) {
	if v != "2" {
		return env, nil
	}
	var fr sealedFrame
	if err := json.Unmarshal(env, &fr); err != nil {
		return nil, err
	}
	ct, err := base64.StdEncoding.DecodeString(fr.Ct)
	if err != nil {
		return nil, err
	}
	return f.xor(ct), nil
}

// TestChat007_SealedBodyIsValidJSONCtNFrame: at envelope_v "2" the Body is the
// valid-JSON {ct,n} frame produced by Sealer.Seal, and Sealer.Open reproduces
// the identical SealedBody (VAL-CHAT-007, RES-10).
func TestChat007_SealedBodyIsValidJSONCtNFrame(t *testing.T) {
	fake := newChatFakeSealer()
	rating := 4
	original := SealedBody{Text: "seal me", Rating: &rating, RecScope: "auto-compaction"}

	m, err := Compose(fake, "chat", AdminThread("dev-a"), original)
	if err != nil {
		t.Fatal(err)
	}
	if m.EnvelopeV != "2" {
		t.Fatalf("envelope_v = %q, want \"2\"", m.EnvelopeV)
	}
	// Body is syntactically valid JSON with non-empty ct and n keys.
	var frame map[string]string
	if err := json.Unmarshal(m.Body, &frame); err != nil {
		t.Fatalf("sealed Body is not valid JSON: %v", err)
	}
	if frame["ct"] == "" || frame["n"] == "" {
		t.Fatalf("sealed frame missing ct/n: %s", m.Body)
	}
	// Open reproduces the identical SealedBody.
	got, err := OpenBody(fake, m)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, original) {
		t.Fatalf("Open(Seal(sb)) = %+v, want %+v", got, original)
	}
}

// TestChat008_NopSealerIsTheWiredDefault: the default wired Sealer is
// NopSealer producing envelope_v "1" with Body == json.Marshal(SealedBody)
// verbatim — fully functional offline, no crypto dependency (VAL-CHAT-008,
// ADR-M3).
func TestChat008_NopSealerIsTheWiredDefault(t *testing.T) {
	setupStoreEnv(t)
	if _, ok := DefaultSealer.(NopSealer); !ok {
		t.Fatalf("DefaultSealer is %T, want NopSealer", DefaultSealer)
	}
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	grantChat(t, s)

	// A default-path send (Chat rides DefaultSealer; Compose(nil,…) does too).
	original := SealedBody{Text: "plaintext-in-TLS"}
	m, err := Chat(original.Text, AdminThread("dev-a"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Send(m); err != nil {
		t.Fatal(err)
	}
	sent := s.Outbox()[0]
	if sent.EnvelopeV != "1" {
		t.Fatalf("default-sealer send envelope_v = %q, want \"1\"", sent.EnvelopeV)
	}
	var got SealedBody
	if err := json.Unmarshal(sent.Body, &got); err != nil {
		t.Fatalf("Body is not direct SealedBody JSON (framing wrapper leaked in): %v", err)
	}
	if !reflect.DeepEqual(got, original) {
		t.Fatalf("Body = %+v, want the original %+v with no wrapper", got, original)
	}
}

// TestChat009_E2EIsPerKind: with an admin-custody Sealer active, ONLY
// kind:chat on "admin:<dev>" seals to "2" (nil top-level Rec/Rating);
// suggestion and feedback stay "1" with their server-visible Rec/Rating
// projection — the admin review/feedback dashboards keep working
// (VAL-CHAT-009, ADR-M3/OQ-2 per-kind split).
func TestChat009_E2EIsPerKind(t *testing.T) {
	fake := newChatFakeSealer()
	thread := AdminThread("dev-a")
	rec := chatAuthoredRec(t, "Warm The Cache")
	rating := 3

	chat, err := Compose(fake, "chat", thread, SealedBody{Text: "secret", Rec: &rec, Rating: &rating})
	if err != nil {
		t.Fatal(err)
	}
	if chat.EnvelopeV != "2" || chat.Rec != nil || chat.Rating != nil {
		t.Fatalf("sealed chat: envelope=%q rec=%v rating=%v, want \"2\"/nil/nil", chat.EnvelopeV, chat.Rec, chat.Rating)
	}

	sugg, err := Compose(fake, "suggestion", SuggestionThread(rec.Title), SealedBody{Rec: &rec})
	if err != nil {
		t.Fatal(err)
	}
	if sugg.EnvelopeV != "1" || sugg.Rec == nil {
		t.Fatalf("suggestion: envelope=%q rec=%v, want \"1\" with the Rec projection", sugg.EnvelopeV, sugg.Rec)
	}

	fb, err := Compose(fake, "feedback", thread, SealedBody{Rating: &rating, Experience: "fine"})
	if err != nil {
		t.Fatal(err)
	}
	if fb.EnvelopeV != "1" || fb.Rating == nil {
		t.Fatalf("feedback: envelope=%q rating=%v, want \"1\" with the Rating projection", fb.EnvelopeV, fb.Rating)
	}
}

// TestChat010_FoldedRecRatingNoSchemaBump: encoding a rec/rating-bearing
// message at "2" leaves top-level Rec/Rating nil, folds them into the sealed
// body (recoverable via Open), and schema_version stays "1" (VAL-CHAT-010,
// OQ-4).
func TestChat010_FoldedRecRatingNoSchemaBump(t *testing.T) {
	fake := newChatFakeSealer()
	rec := chatAuthoredRec(t, "Fold Me In")
	rating := 5

	m, err := Compose(fake, "chat", AdminThread("dev-a"), SealedBody{Text: "with payload", Rec: &rec, Rating: &rating})
	if err != nil {
		t.Fatal(err)
	}
	if m.Rec != nil || m.Rating != nil {
		t.Fatalf("top-level rec/rating not nil at envelope_v 2: %v %v", m.Rec, m.Rating)
	}
	// The wire form carries no rec/rating keys at all (omitempty pointers).
	wire := mustJSON(t, m)
	if bytes.Contains(wire, []byte(`"rating":`)) || bytes.Contains(wire, []byte(`"rec":`)) {
		t.Fatalf("sealed wire form leaks top-level rec/rating: %s", wire)
	}
	// Recover them by opening the sealed body.
	sb, err := OpenBody(fake, m)
	if err != nil {
		t.Fatal(err)
	}
	if sb.Rec == nil || sb.Rec.ID != rec.ID || sb.Rating == nil || *sb.Rating != 5 {
		t.Fatalf("folded rec/rating not recovered from the sealed body: %+v", sb)
	}
	if m.SchemaVersion != "1" {
		t.Fatalf("schema_version bumped to %q, want constant \"1\"", m.SchemaVersion)
	}
}

// TestChat011_E2EActivationIsDIOnlyFlip: messages produced by the Nop sealer
// and by a fake HPKE sealer decode through the SAME decoder with
// schema_version constant at "1" and no wire-shape change — activating E2E is
// a zero-migration DI flip (VAL-CHAT-011, ADR-M3, P20/P26).
func TestChat011_E2EActivationIsDIOnlyFlip(t *testing.T) {
	thread := AdminThread("dev-a")
	original := SealedBody{Text: "same decoder either way"}

	nop, err := Compose(NopSealer{}, "chat", thread, original)
	if err != nil {
		t.Fatal(err)
	}
	fake := newChatFakeSealer()
	sealed, err := Compose(fake, "chat", thread, original)
	if err != nil {
		t.Fatal(err)
	}

	// ONE decoder handles both (the envelope_v seam + opaque Body).
	for name, m := range map[string]Message{"nop": nop, "hpke": sealed} {
		got, err := OpenBody(fake, m)
		if err != nil {
			t.Fatalf("%s: decode: %v", name, err)
		}
		if got.Text != original.Text {
			t.Fatalf("%s: decoded %+v, want %+v", name, got, original)
		}
		if m.SchemaVersion != "1" {
			t.Fatalf("%s: schema_version %q, want \"1\"", name, m.SchemaVersion)
		}
	}

	// No wire-shape change: both marshal to the identical JSON key set.
	keys := func(m Message) []string {
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(mustJSON(t, m), &raw); err != nil {
			t.Fatal(err)
		}
		out := make([]string, 0, len(raw))
		for k := range raw {
			out = append(out, k)
		}
		return out
	}
	nk, sk := keys(nop), keys(sealed)
	if fmt.Sprintf("%v", sortedCopy(nk)) != fmt.Sprintf("%v", sortedCopy(sk)) {
		t.Fatalf("wire shapes differ across the flip: nop=%v hpke=%v", nk, sk)
	}
	// Both validate under the same send/ingest cheap-gate.
	nop.ClientUUID, sealed.ClientUUID = "u1", "u2"
	if err := nop.Validate(); err != nil {
		t.Fatalf("nop message fails the shared gate: %v", err)
	}
	if err := sealed.Validate(); err != nil {
		t.Fatalf("sealed message fails the shared gate: %v", err)
	}
}

// TestChat012_StorePersistsCiphertextAndModeLabelsOnly: sealed chat bodies at
// rest are ciphertext plus mode labels; no plaintext and no key material ever
// reaches the log, the index, or the message JSON (VAL-CHAT-012, P9).
func TestChat012_StorePersistsCiphertextAndModeLabelsOnly(t *testing.T) {
	logPath := setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	grantChat(t, s)
	fake := newChatFakeSealer()

	const plaintextSentinel = "TOPSECRET-PLAINTEXT-77"
	m, err := Compose(fake, "chat", AdminThread("dev-a"), SealedBody{Text: plaintextSentinel})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Send(m); err != nil {
		t.Fatal(err)
	}

	for name, path := range map[string]string{"log": logPath, "index": indexPathFor(t)} {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		// Body is []byte, so the record embeds it base64-wrapped (the wire
		// parity form) — scan for the sentinel and key material in BOTH the
		// raw and the base64 encoding a []byte field would smuggle them in.
		for enc, needle := range map[string][]byte{
			"raw plaintext":    []byte(plaintextSentinel),
			"base64 plaintext": []byte(base64.StdEncoding.EncodeToString([]byte(plaintextSentinel))),
			"raw key":          fake.key,
			"base64 key":       []byte(base64.StdEncoding.EncodeToString(fake.key)),
		} {
			if bytes.Contains(raw, needle) {
				t.Errorf("%s persists %s of a sealed body", name, enc)
			}
		}
	}
	// What IS on disk: the envelope mode label, and a body that decodes to the
	// {ct,n} ciphertext frame — nothing else (only ciphertext + mode labels).
	raw, _ := os.ReadFile(logPath)
	if !bytes.Contains(raw, []byte(`"envelope_v":"2"`)) {
		t.Fatalf("log lacks the envelope mode label:\n%s", raw)
	}
	var onDisk Message
	if err := json.Unmarshal(bytes.Split(bytes.TrimSpace(raw), []byte("\n"))[0], &onDisk); err != nil {
		t.Fatalf("log line does not decode as a Message: %v", err)
	}
	var frame sealedFrame
	if err := json.Unmarshal(onDisk.Body, &frame); err != nil || frame.Ct == "" || frame.N == "" {
		t.Fatalf("persisted body is not the {ct,n} ciphertext frame (err=%v): %s", err, onDisk.Body)
	}
	// The emitted message JSON (what any log/wire surface would print) is
	// equally clean.
	wire := mustJSON(t, m)
	if bytes.Contains(wire, []byte(plaintextSentinel)) || bytes.Contains(wire, fake.key) {
		t.Fatalf("message JSON leaks plaintext or key material: %s", wire)
	}
}

// sortedCopy returns a sorted copy of ss.
func sortedCopy(ss []string) []string {
	out := append([]string(nil), ss...)
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}
