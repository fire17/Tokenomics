package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"path/filepath"
	"testing"
	"time"

	"tokenomics/internal/wire"
)

func secSHA(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func secKey(seed byte) []byte {
	k := make([]byte, 32)
	for i := range k {
		k[i] = seed ^ byte(i*7)
	}
	return k
}

// TestSEC006_MessageBodyCiphertextAtRest proves a chat body is AES-GCM at rest:
// the sentinel plaintext never appears in the on-disk SQLite `messages.body`
// column, while the app read-path decrypts it (VAL-SEC-006).
func TestSEC006_MessageBodyCiphertextAtRest(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "msg.db")
	db, err := OpenMessageDB(path, secKey(0x11))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	const sentinel = "SENTINEL-CHAT-BODY-PLAINTEXT-9f3a"
	m := wire.Message{
		ThreadID: ThreadPeer("dev-a", "dev-b"), From: "dev-a", Kind: "chat",
		Body: []byte(sentinel), ClientUUID: "cu-sec6",
	}
	if _, err := db.Append(ctx, m); err != nil {
		t.Fatal(err)
	}

	// Open the raw file directly (bypassing the app) and read the body BLOB.
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	var body []byte
	if err := raw.QueryRow(`SELECT body FROM messages WHERE client_uuid = ?`, "cu-sec6").Scan(&body); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(body, []byte(sentinel)) {
		t.Fatal("SENTINEL plaintext present in messages.body at rest — not encrypted")
	}
	if len(body) == 0 {
		t.Fatal("empty body column")
	}

	// App read-path decrypts.
	page, _, err := db.Since(ctx, "dev-a", 0, 10)
	if err != nil || len(page) != 1 || string(page[0].Body) != sentinel {
		t.Fatalf("read-path decrypt failed: %v page=%+v", err, page)
	}
}

// TestSEC008_AtRestKeyDrivesMessages proves the at-rest key (SEAM-KMS) actually
// selects the encryption: a body written under key A cannot be read under key B
// (VAL-SEC-008 — swapping the provider changes the key).
func TestSEC008_AtRestKeyDrivesMessages(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "msg.db")
	dbA, err := OpenMessageDB(path, secKey(0xAA))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dbA.Append(ctx, wire.Message{ThreadID: ThreadAdmin("dev-x"), From: "dev-x", Kind: "chat", Body: []byte("hi"), ClientUUID: "cu8"}); err != nil {
		t.Fatal(err)
	}
	dbA.Close()

	dbB, err := OpenMessageDB(path, secKey(0xBB)) // different key
	if err != nil {
		t.Fatal(err)
	}
	defer dbB.Close()
	if _, _, err := dbB.Since(ctx, "dev-x", 0, 10); err == nil {
		t.Fatal("decrypt succeeded under the wrong key — key injection is a no-op")
	}
}

// TestSEC007_SkillBlobCiphertextAtRest proves an uploaded skill blob is AES-GCM at
// rest: the stored bytes are ciphertext (sentinel absent), decrypting on read
// (VAL-SEC-007).
func TestSEC007_SkillBlobCiphertextAtRest(t *testing.T) {
	ctx := context.Background()
	m, err := New()
	if err != nil {
		t.Fatal(err)
	}
	const sentinel = "SENTINEL-SKILL-CONTENT-b1e7"
	plain := []byte("---\n" + sentinel + "\nskill body\n")
	sha := secSHA(plain)
	if _, err := m.PutSkillBlob(ctx, sha, plain); err != nil {
		t.Fatal(err)
	}
	// White-box: the stored value is ciphertext, not plaintext.
	stored := m.blobs[sha]
	if bytes.Contains(stored, []byte(sentinel)) {
		t.Fatal("SENTINEL present in stored skill blob — not encrypted at rest")
	}
	// Read-path decrypts.
	got, err := m.SkillContent(ctx, sha)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("skill content decrypt failed: %v", err)
	}
}

// TestSEC020_EnvelopeVersionZeroMigration proves Message.Body is opaque bytes
// tagged by envelope_v: a v1 plaintext body and a v2 {"ct","n"} frame BOTH persist
// and read back through the SAME body column + wire type with no schema change
// (VAL-SEC-020, RES-10).
func TestSEC020_EnvelopeVersionZeroMigration(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "msg.db")
	db, err := OpenMessageDB(path, secKey(0x20))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	v1 := wire.Message{
		ThreadID: ThreadAdmin("dev-e"), From: "dev-e", Kind: "chat",
		EnvelopeV: "1", Body: []byte("plaintext-v1"), ClientUUID: "cu-v1",
	}
	v2 := wire.Message{
		ThreadID: ThreadAdmin("dev-e"), From: "dev-e", Kind: "chat",
		EnvelopeV: "2", Body: []byte(`{"ct":"BASE64CIPHER","n":"BASE64NONCE"}`), ClientUUID: "cu-v2",
	}
	if _, err := db.Append(ctx, v1); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Append(ctx, v2); err != nil {
		t.Fatal(err)
	}

	page, _, err := db.Since(ctx, "dev-e", 0, 10)
	if err != nil || len(page) != 2 {
		t.Fatalf("since: %v n=%d", err, len(page))
	}
	byV := map[string]wire.Message{}
	for _, m := range page {
		byV[m.EnvelopeV] = m
	}
	if string(byV["1"].Body) != "plaintext-v1" {
		t.Fatalf("v1 body drifted: %q", byV["1"].Body)
	}
	if string(byV["2"].Body) != `{"ct":"BASE64CIPHER","n":"BASE64NONCE"}` {
		t.Fatalf("v2 frame drifted: %q", byV["2"].Body)
	}
	// The discriminator column is present and distinct.
	if byV["1"].EnvelopeV != "1" || byV["2"].EnvelopeV != "2" {
		t.Fatal("envelope_v discriminator not preserved")
	}
}

// BenchmarkSEC007_SkillBlobSeal measures the per-blob AES-GCM overhead and
// throughput floor (VAL-SEC-007: <2ms/blob, ≥20 MB/s). Run: go test -run x
// -bench BenchmarkSEC007 ./internal/store; the assertions below fail the test
// outright if the floors are missed.
func TestSEC007_AESGCMPerformanceFloor(t *testing.T) {
	if raceDetectorOn {
		t.Skip("perf floor skipped under -race: detector instrumentation inflates AES-GCM wall-clock ~2-3x (CLAUDE.md rule 10); floors stay enforced in the plain test gate")
	}
	c, err := newBlobCipher(secKey(0x77))
	if err != nil {
		t.Fatal(err)
	}
	const blobSize = 1 << 20 // 1 MiB representative skill blob
	blob := bytes.Repeat([]byte("x"), blobSize)

	const iters = 50
	start := time.Now()
	for i := 0; i < iters; i++ {
		if _, err := c.seal(blob); err != nil {
			t.Fatal(err)
		}
	}
	elapsed := time.Since(start)
	perBlob := elapsed / iters
	mbPerSec := float64(blobSize) * float64(iters) / (1 << 20) / elapsed.Seconds()

	if perBlob > 2*time.Millisecond {
		t.Fatalf("per-blob AES-GCM overhead %v exceeds 2ms floor", perBlob)
	}
	if mbPerSec < 20 {
		t.Fatalf("AES-GCM throughput %.1f MB/s below 20 MB/s floor", mbPerSec)
	}
	t.Logf("AES-GCM: %v/blob, %.0f MB/s (floors: <2ms, ≥20MB/s)", perBlob, mbPerSec)
}
