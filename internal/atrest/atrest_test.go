package atrest_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"tokenomics/internal/atrest"
)

// TestInjectedProviderDrivesCipher proves the at-rest layer uses the key from the
// injected provider (VAL-SEC-008): a Cipher built from provider A cannot open
// ciphertext sealed by a Cipher from provider B — the KMS seam actually selects
// the key.
func TestInjectedProviderDrivesCipher(t *testing.T) {
	ctx := context.Background()
	keyA := bytes.Repeat([]byte{0xA1}, atrest.KeyBytes)
	keyB := bytes.Repeat([]byte{0xB2}, atrest.KeyBytes)

	cA, err := atrest.NewCipherFrom(ctx, atrest.StaticProvider{K: keyA})
	if err != nil {
		t.Fatal(err)
	}
	cB, err := atrest.NewCipherFrom(ctx, atrest.StaticProvider{K: keyB})
	if err != nil {
		t.Fatal(err)
	}

	plain := []byte("SENTINEL-at-rest-payload")
	ct, err := cA.Seal(plain)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(ct, plain) {
		t.Fatal("ciphertext contains plaintext — not encrypted")
	}
	got, err := cA.Open(ct)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("A round-trip failed: %v got=%q", err, got)
	}
	if _, err := cB.Open(ct); err == nil {
		t.Fatal("provider B decrypted provider A's ciphertext — key injection is a no-op")
	}
}

// TestEnvProviderChainFallthrough proves the resolution chain: an unset env var
// yields ErrNoKey (fall through), a set one is used, a malformed one is a hard
// error (never a silent wrong key).
func TestEnvProviderChainFallthrough(t *testing.T) {
	ctx := context.Background()
	t.Setenv(atrest.EnvKeyVar, "")
	if _, err := (atrest.EnvProvider{}).Key(ctx); err == nil {
		t.Fatal("empty env should yield ErrNoKey")
	}

	valid := atrest.KeyToText(bytes.Repeat([]byte{7}, atrest.KeyBytes))
	t.Setenv(atrest.EnvKeyVar, valid)
	k, err := (atrest.EnvProvider{}).Key(ctx)
	if err != nil || len(k) != atrest.KeyBytes {
		t.Fatalf("valid env key: %v len=%d", err, len(k))
	}

	t.Setenv(atrest.EnvKeyVar, "deadbeef") // too short
	if _, err := (atrest.EnvProvider{}).Key(ctx); err == nil {
		t.Fatal("malformed env key must be a hard error, not silent")
	}

	// Chain skips ErrNoKey providers and returns the first real key.
	t.Setenv(atrest.EnvKeyVar, "")
	chain := atrest.Chain{atrest.EnvProvider{}, atrest.StaticProvider{K: bytes.Repeat([]byte{9}, atrest.KeyBytes)}}
	if k, err := chain.Key(ctx); err != nil || len(k) != atrest.KeyBytes {
		t.Fatalf("chain fallthrough: %v", err)
	}
}

// TestResolve_FailClosed pins the secure-by-default guards on key resolution: a
// nil provider, a provider that offers a WRONG-LENGTH key, and an all-empty chain
// are each a hard error (or ErrNoKey) — never a truncated/padded key silently fed
// to AES. "A provider that returns a wrong-length key is an error, never a
// truncated key" (atrest.go) is load-bearing: a short key would weaken the cipher.
func TestResolve_FailClosed(t *testing.T) {
	ctx := context.Background()

	// nil provider → error, never a nil/zero key.
	if _, err := atrest.Resolve(ctx, nil); err == nil {
		t.Fatal("Resolve(nil) must error, not return a key")
	}

	// A provider that hands back a short key must be REJECTED at Resolve, not
	// truncated/accepted.
	short := atrest.KeyProviderFunc(func(context.Context) ([]byte, error) {
		return bytes.Repeat([]byte{0x5a}, atrest.KeyBytes-1), nil
	})
	if _, err := atrest.Resolve(ctx, short); err == nil {
		t.Fatal("Resolve accepted a short key — must fail closed, never truncate")
	}
	// ... and a long key is equally rejected (no silent slice).
	long := atrest.KeyProviderFunc(func(context.Context) ([]byte, error) {
		return bytes.Repeat([]byte{0x5a}, atrest.KeyBytes+8), nil
	})
	if _, err := atrest.Resolve(ctx, long); err == nil {
		t.Fatal("Resolve accepted an over-length key — must fail closed")
	}

	// StaticProvider with a wrong-length literal errors rather than serving it.
	if _, err := (atrest.StaticProvider{K: []byte{1, 2, 3}}).Key(ctx); err == nil {
		t.Fatal("StaticProvider served a wrong-length key")
	}

	// NewCipher rejects a wrong-length key directly.
	if _, err := atrest.NewCipher(bytes.Repeat([]byte{1}, atrest.KeyBytes-1)); err == nil {
		t.Fatal("NewCipher accepted a wrong-length key")
	}

	// An empty chain, and a chain whose every provider abstains, yields ErrNoKey
	// (fail closed) — never a fabricated key.
	if _, err := (atrest.Chain{}).Key(ctx); !errors.Is(err, atrest.ErrNoKey) {
		t.Fatalf("empty chain err=%v, want ErrNoKey", err)
	}
	t.Setenv(atrest.EnvKeyVar, "")
	if _, err := (atrest.Chain{atrest.EnvProvider{}}).Key(ctx); !errors.Is(err, atrest.ErrNoKey) {
		t.Fatalf("all-abstaining chain err=%v, want ErrNoKey", err)
	}

	// A short ciphertext is rejected by Open (no out-of-range slice on the nonce).
	c, err := atrest.NewCipher(bytes.Repeat([]byte{7}, atrest.KeyBytes))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Open([]byte{0x01, 0x02}); err == nil {
		t.Fatal("Open accepted a ciphertext shorter than the nonce")
	}
}

// TestNoHardcodedKeyMaterial is the VAL-SEC-008 source scan: no 32-byte key
// literal is compiled into the atrest package (or the tokenomicsd binary). The
// only key bytes in the package come from a provider at runtime.
func TestNoHardcodedKeyMaterial(t *testing.T) {
	// Scan the non-test source of the at-rest + binary packages for a suspicious
	// fixed key literal (a []byte{...} or hex/base64 string of key length).
	roots := map[string]string{
		"atrest": ".",
		"binary": "../../cmd/tokenomicsd",
	}
	// A byte-slice literal with >=16 explicit byte values, or a 64-hex-char string.
	byteLit := regexp.MustCompile(`\[\]byte\{[^}]*(?:0x[0-9a-fA-F]{2}\s*,\s*){15,}`)
	hexLit := regexp.MustCompile(`"[0-9a-fA-F]{64}"`)
	for label, root := range roots {
		files, _ := filepath.Glob(filepath.Join(root, "*.go"))
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			src, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			if byteLit.Match(src) {
				t.Errorf("%s: %s contains a long []byte literal that could be hardcoded key material", label, f)
			}
			if hexLit.Match(src) {
				t.Errorf("%s: %s contains a 64-hex-char string literal that could be a hardcoded key", label, f)
			}
		}
	}
}

// TestBinaryHasNoKeyString scans the compiled tokenomicsd binary strings for the
// old hardcoded dev-key pattern to confirm no key literal is embedded (best-effort
// supplement to the source scan; skipped when the binary is absent).
func TestBinaryHasNoKeyString(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a binary")
	}
	bin := filepath.Join(t.TempDir(), "tokenomicsd")
	build := exec.Command("go", "build", "-o", bin, "../../cmd/tokenomicsd")
	if out, err := build.CombinedOutput(); err != nil {
		t.Skipf("build unavailable: %v\n%s", err, out)
	}
	data, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	// The removed literal was byte(0x3b ^ i*7); assert the string "messagesKey"
	// symbol is gone (the hardcoded key function was deleted).
	if bytes.Contains(data, []byte("messagesKey")) {
		t.Error("binary still references the removed hardcoded messagesKey")
	}
}
