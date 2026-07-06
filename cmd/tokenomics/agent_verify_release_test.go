package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"tokenomics/internal/sign"
	"tokenomics/internal/wire"
)

// releaseHTTP serves a settable release pointer at GET /v1/releases/{v}.
type releaseHTTP struct {
	version, sha, ring string
	sig                []byte
}

func (h *releaseHTTP) serve() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/v1/releases/") {
			http.NotFound(w, r)
			return
		}
		b, _ := json.Marshal(map[string]any{
			"version": h.version, "sha256": h.sha, "ring": h.ring,
			"sig": base64.StdEncoding.EncodeToString(h.sig),
		})
		w.WriteHeader(http.StatusOK)
		w.Write(b)
	}))
}

// runVerifyRelease invokes the CLI verb capturing stdout + exit code.
func runVerifyRelease(t *testing.T, args ...string) (string, int) {
	t.Helper()
	out, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatalf("temp: %v", err)
	}
	defer out.Close()
	errf, _ := os.CreateTemp(t.TempDir(), "err")
	defer errf.Close()
	code := runAgentVerifyRelease(args, out, errf)
	b, _ := os.ReadFile(out.Name())
	return string(b), code
}

// VAL-SIGN-001 (cli surface): `tokenomics agent verify-release` accepts a
// ROOT-signed release, rejects a sub-key-only release, and rejects a
// sha256-mismatch — the release gate stays behind the offline root even when the
// online sub-key is available.
func TestAgentVerifyRelease_RootRequiredCLI(t *testing.T) {
	rootPub, rootPriv := syncKey(0x01)
	subPub, subPriv := syncKey(0x02)
	const version, sha, ring = "1.6.0", "artifactsha256", "stable"

	// Agent trust pins the root + a sub-key.
	dir := t.TempDir()
	writeTrust(t, dir, []wire.KeyRef{
		{ID: "root-1", Pub: rootPub, NotAfter: farFuture, Role: sign.RoleRoot},
		{ID: "subkey-1", Pub: subPub, NotAfter: farFuture, Role: sign.RoleSubkey},
	}, 7)

	msg := []byte(version + "|" + sha + "|" + ring)

	// (a) ROOT-signed → accepted.
	rootSrv := (&releaseHTTP{version: version, sha: sha, ring: ring, sig: ed25519.Sign(rootPriv, msg)}).serve()
	defer rootSrv.Close()
	out, code := runVerifyRelease(t, "--server", rootSrv.URL, "--state", dir, "--version", version, "--sha", sha)
	if code != 0 {
		t.Fatalf("ROOT-signed release rejected (exit %d): %s", code, out)
	}
	if !strings.Contains(out, `"code":"ok"`) {
		t.Fatalf("expected ok, got: %s", out)
	}

	// (b) sub-key-only signed → rejected release_sig_invalid.
	subSrv := (&releaseHTTP{version: version, sha: sha, ring: ring, sig: ed25519.Sign(subPriv, msg)}).serve()
	defer subSrv.Close()
	out, code = runVerifyRelease(t, "--server", subSrv.URL, "--state", dir, "--version", version, "--sha", sha)
	if code == 0 {
		t.Fatalf("sub-key-only release accepted: %s", out)
	}
	if !strings.Contains(out, sign.CodeReleaseInvalid) {
		t.Fatalf("expected %s, got: %s", sign.CodeReleaseInvalid, out)
	}

	// (c) sha256 mismatch (ROOT-signed the pointer, but the artifact differs) → rejected.
	out, code = runVerifyRelease(t, "--server", rootSrv.URL, "--state", dir, "--version", version, "--sha", "a-different-artifact-sha")
	if code == 0 {
		t.Fatalf("sha-mismatched release accepted: %s", out)
	}
	if !strings.Contains(out, sign.CodeReleaseInvalid) {
		t.Fatalf("expected %s on sha mismatch, got: %s", sign.CodeReleaseInvalid, out)
	}
}
