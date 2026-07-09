package selfupdate

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompareSemver(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.0.0", "0.9.9", 1},
		{"0.1.25", "0.1.24", 1},
		{"0.1.25", "0.1.25", 0},
		{"0.1.24", "0.1.25", -1},
		{"1.0.0", "1.0.0-rc1", 1},     // full release beats its prerelease
		{"1.0.0-rc1", "1.0.0", -1},    // and vice versa
		{"1.0.0-rc2", "1.0.0-rc1", 1}, // prereleases compare lexically
		{"2.0.0", "1.99.99", 1},
		{"1.2.0", "1.10.0", -1}, // numeric, not lexical, on the minor field
		{"v1.0.0", "1.0.0", 0},  // callers strip the v, but be defensive
	}
	for _, c := range cases {
		if got := compareSemver(strings.TrimPrefix(c.a, "v"), strings.TrimPrefix(c.b, "v")); got != c.want {
			t.Errorf("compareSemver(%q,%q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

// makeTarGz builds a goreleaser-shaped tar.gz containing a tokenomics binary with
// the given bytes (plus a decoy file, to prove basename matching).
func makeTarGz(t *testing.T, binBytes []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	files := []struct {
		name string
		data []byte
	}{
		{"LICENSE", []byte("apache")},
		{"tokenomics", binBytes},
	}
	for _, f := range files {
		if err := tw.WriteHeader(&tar.Header{Name: f.name, Mode: 0o755, Size: int64(len(f.data)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(f.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// testBase is the fake host the mock channel answers on. The httptest socket
// server cannot bind a port in this sandbox, so requests are routed in-process
// through a RoundTripper (no live network at all — see handlerRT).
const testBase = "http://gh.test"

// handlerRT serves an http.Handler entirely in-memory (httptest.NewRecorder never
// opens a socket), so the updater's *http.Client hits the mock without networking.
type handlerRT struct{ h http.Handler }

func (rt handlerRT) RoundTrip(r *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	rt.h.ServeHTTP(rec, r)
	return rec.Result(), nil
}

// mockChannel serves a GitHub releases/latest payload plus the archive and a
// checksums.txt whose digest can be corrupted to exercise the mismatch path.
type mockChannel struct {
	tag       string
	assetName string
	archive   []byte
	sum       string // hex sha256 recorded in checksums.txt (may be wrong on purpose)
	notFound  bool
}

func (m *mockChannel) client() *http.Client {
	mux := http.NewServeMux()
	relPayload := func(w http.ResponseWriter) {
		fmt.Fprintf(w, `{"tag_name":%q,"assets":[{"name":%q,"browser_download_url":%q},{"name":"checksums.txt","browser_download_url":%q}]}`,
			m.tag, m.assetName, testBase+"/dl/"+m.assetName, testBase+"/dl/checksums.txt")
	}
	mux.HandleFunc("/repos/fire17/Tokenomics/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		if m.notFound {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		relPayload(w)
	})
	// releases/tags/v{version} — the version-pinned enterprise resolve path.
	mux.HandleFunc("/repos/fire17/Tokenomics/releases/tags/", func(w http.ResponseWriter, r *http.Request) {
		if m.notFound {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		relPayload(w)
	})
	mux.HandleFunc("/dl/", func(w http.ResponseWriter, r *http.Request) {
		switch filepath.Base(r.URL.Path) {
		case m.assetName:
			w.Write(m.archive)
		case "checksums.txt":
			fmt.Fprintf(w, "%s  %s\n", m.sum, m.assetName)
		default:
			http.Error(w, "nope", http.StatusNotFound)
		}
	})
	return &http.Client{Transport: handlerRT{mux}}
}

func testUpdater(current string, m *mockChannel) *GitHubUpdater {
	u := NewGitHubUpdater(current)
	u.apiBase = testBase
	u.client = m.client()
	u.goos, u.goarch = "linux", "amd64"
	return u
}

func TestCheck_NewerAvailable(t *testing.T) {
	m := &mockChannel{tag: "v1.0.0", assetName: "tokenomics_1.0.0_linux_amd64.tar.gz", archive: []byte("x"), sum: "deadbeef"}
	rel, err := testUpdater("0.1.25", m).Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if rel == nil {
		t.Fatal("expected a release, got nil")
	}
	if rel.Version != "1.0.0" {
		t.Errorf("Version = %q, want 1.0.0", rel.Version)
	}
	if rel.AssetURL == "" || rel.ChecksumURL == "" {
		t.Errorf("asset/checksum URL unset: %+v", rel)
	}
}

func TestCheck_NotNewer_NoDowngrade(t *testing.T) {
	m := &mockChannel{tag: "v0.1.24", assetName: "tokenomics_0.1.24_linux_amd64.tar.gz", archive: []byte("x"), sum: "d"}
	rel, err := testUpdater("0.1.25", m).Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if rel != nil {
		t.Errorf("expected nil (no downgrade), got %+v", rel)
	}
}

func TestCheck_NoStableRelease_404(t *testing.T) {
	m := &mockChannel{notFound: true}
	rel, err := testUpdater("0.1.25", m).Check(context.Background())
	if err != nil {
		t.Fatalf("404 should be nil,nil not error: %v", err)
	}
	if rel != nil {
		t.Errorf("expected nil release on 404, got %+v", rel)
	}
}

func TestCheck_MissingAssetForPlatform(t *testing.T) {
	// Release exists but has no linux/amd64 archive.
	m := &mockChannel{tag: "v1.0.0", assetName: "tokenomics_1.0.0_darwin_arm64.tar.gz", archive: []byte("x"), sum: "d"}
	_, err := testUpdater("0.1.25", m).Check(context.Background())
	if err == nil {
		t.Fatal("expected an error for missing platform asset")
	}
}

func TestApply_EndToEnd_AtomicSwap(t *testing.T) {
	newBin := []byte("#!/bin/sh\necho tokenomics 1.0.0\n")
	archive := makeTarGz(t, newBin)
	sum := sha256.Sum256(archive)
	m := &mockChannel{
		tag:       "v1.0.0",
		assetName: "tokenomics_1.0.0_linux_amd64.tar.gz",
		archive:   archive,
		sum:       hex.EncodeToString(sum[:]),
	}

	// Point the swap at a temp "installed binary" instead of the test process.
	fake := filepath.Join(t.TempDir(), "tokenomics")
	if err := os.WriteFile(fake, []byte("OLD BINARY"), 0o755); err != nil {
		t.Fatal(err)
	}
	orig := executablePath
	executablePath = func() (string, error) { return fake, nil }
	t.Cleanup(func() { executablePath = orig })

	u := testUpdater("0.1.25", m)
	rel, err := u.Check(context.Background())
	if err != nil || rel == nil {
		t.Fatalf("Check: rel=%v err=%v", rel, err)
	}
	if err := u.Apply(context.Background(), rel); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	got, err := os.ReadFile(fake)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, newBin) {
		t.Errorf("binary not swapped: got %q", got)
	}
	fi, err := os.Stat(fake)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o755 {
		t.Errorf("mode = %v, want 0755", fi.Mode().Perm())
	}
}

func TestApply_ChecksumMismatch_Refuses(t *testing.T) {
	archive := makeTarGz(t, []byte("real bytes"))
	m := &mockChannel{
		tag:       "v1.0.0",
		assetName: "tokenomics_1.0.0_linux_amd64.tar.gz",
		archive:   archive,
		sum:       "0000000000000000000000000000000000000000000000000000000000000000", // wrong
	}

	fake := filepath.Join(t.TempDir(), "tokenomics")
	if err := os.WriteFile(fake, []byte("OLD BINARY"), 0o755); err != nil {
		t.Fatal(err)
	}
	orig := executablePath
	executablePath = func() (string, error) { return fake, nil }
	t.Cleanup(func() { executablePath = orig })

	u := testUpdater("0.1.25", m)
	rel, err := u.Check(context.Background())
	if err != nil || rel == nil {
		t.Fatalf("Check: rel=%v err=%v", rel, err)
	}
	err = u.Apply(context.Background(), rel)
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("expected checksum mismatch refusal, got %v", err)
	}
	// The on-disk binary must be UNTOUCHED.
	got, _ := os.ReadFile(fake)
	if string(got) != "OLD BINARY" {
		t.Errorf("binary was modified despite checksum mismatch: %q", got)
	}
	// And no leftover temp files in the dir.
	entries, _ := os.ReadDir(filepath.Dir(fake))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".tokenomics-update-") {
			t.Errorf("leftover temp file: %s", e.Name())
		}
	}
}

// ReleaseFor resolves the EXACT pinned version (enterprise server-driven path),
// with no newer/older comparison — the caller already chose the version.
func TestReleaseFor_ResolvesPinnedVersion(t *testing.T) {
	m := &mockChannel{tag: "v0.9.0", assetName: "tokenomics_0.9.0_linux_amd64.tar.gz", archive: []byte("x"), sum: "d"}
	// current is NEWER than the pinned target — ReleaseFor must still resolve it
	// (downgrade is the caller's guarded decision, not ReleaseFor's).
	rel, err := testUpdater("1.5.0", m).ReleaseFor(context.Background(), "0.9.0")
	if err != nil {
		t.Fatal(err)
	}
	if rel.Version != "0.9.0" {
		t.Errorf("Version = %q, want 0.9.0", rel.Version)
	}
	if rel.AssetURL == "" || rel.ChecksumURL == "" {
		t.Errorf("asset/checksum URL unset: %+v", rel)
	}
}

// A pinned version that is not published (404) is a real error, not "nothing to do".
func TestReleaseFor_UnpublishedVersion_Errors(t *testing.T) {
	m := &mockChannel{notFound: true}
	if _, err := testUpdater("1.0.0", m).ReleaseFor(context.Background(), "9.9.9"); err == nil {
		t.Fatal("expected an error for an unpublished pinned version")
	}
}

// WantSHA256 binds Apply to a ROOT-signed digest: even when checksums.txt AGREES
// with the archive, a mismatch against the authorized digest refuses the swap.
func TestApply_WantSHA256Mismatch_Refuses(t *testing.T) {
	archive := makeTarGz(t, []byte("real bytes"))
	sum := sha256.Sum256(archive)
	m := &mockChannel{
		tag:       "v1.0.0",
		assetName: "tokenomics_1.0.0_linux_amd64.tar.gz",
		archive:   archive,
		sum:       hex.EncodeToString(sum[:]), // checksums.txt is CORRECT
	}

	fake := filepath.Join(t.TempDir(), "tokenomics")
	if err := os.WriteFile(fake, []byte("OLD BINARY"), 0o755); err != nil {
		t.Fatal(err)
	}
	orig := executablePath
	executablePath = func() (string, error) { return fake, nil }
	t.Cleanup(func() { executablePath = orig })

	u := testUpdater("0.1.25", m)
	rel, err := u.Check(context.Background())
	if err != nil || rel == nil {
		t.Fatalf("Check: rel=%v err=%v", rel, err)
	}
	// Authorize a DIFFERENT digest than the (valid) archive.
	rel.WantSHA256 = "1111111111111111111111111111111111111111111111111111111111111111"
	err = u.Apply(context.Background(), rel)
	if err == nil || !strings.Contains(err.Error(), "authorized release digest") {
		t.Fatalf("expected authorized-digest refusal, got %v", err)
	}
	if got, _ := os.ReadFile(fake); string(got) != "OLD BINARY" {
		t.Errorf("binary was swapped despite digest mismatch: %q", got)
	}
}

// The happy path: WantSHA256 that MATCHES the archive lets the swap proceed.
func TestApply_WantSHA256Match_Swaps(t *testing.T) {
	newBin := []byte("#!/bin/sh\necho new\n")
	archive := makeTarGz(t, newBin)
	sum := sha256.Sum256(archive)
	m := &mockChannel{
		tag:       "v1.0.0",
		assetName: "tokenomics_1.0.0_linux_amd64.tar.gz",
		archive:   archive,
		sum:       hex.EncodeToString(sum[:]),
	}

	fake := filepath.Join(t.TempDir(), "tokenomics")
	if err := os.WriteFile(fake, []byte("OLD BINARY"), 0o755); err != nil {
		t.Fatal(err)
	}
	orig := executablePath
	executablePath = func() (string, error) { return fake, nil }
	t.Cleanup(func() { executablePath = orig })

	u := testUpdater("0.1.25", m)
	rel, err := u.ReleaseFor(context.Background(), "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	rel.WantSHA256 = hex.EncodeToString(sum[:]) // matches the archive
	if err := u.Apply(context.Background(), rel); err != nil {
		t.Fatalf("Apply with matching digest: %v", err)
	}
	if got, _ := os.ReadFile(fake); !bytes.Equal(got, newBin) {
		t.Errorf("binary not swapped: %q", got)
	}
}
