package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"tokenomics/internal/sign"
	"tokenomics/internal/wire"
)

// releaseResponse is the GET /v1/releases/{v} 200 body.
type releaseResponse struct {
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
	Sig     string `json:"sig"` // base64 ROOT ed25519
	Ring    string `json:"ring"`
}

// runAgentVerifyRelease implements `tokenomics agent verify-release`: fetch a
// signed release pointer and verify it against the PINNED ROOT key before the
// agent would ever download/apply it (VAL-SIGN-001). A release must chain to the
// air-gapped root; a sub-key-only or unsigned release, or a sha256 that does not
// match the expected artifact, is rejected with the compliance code
// release_sig_invalid. It prints one JSON status line and returns exit 0 on accept,
// 1 on reject or transport error.
func runAgentVerifyRelease(args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("tokenomics agent verify-release", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		server   string
		stateDir string
		version  string
		sha      string
		insecure bool
	)
	fs.StringVar(&server, "server", "", "control-plane base URL, e.g. https://host:8443 (required)")
	fs.StringVar(&stateDir, "state", "", "agent state directory holding trust.json (required)")
	fs.StringVar(&version, "version", "", "release version to verify (required)")
	fs.StringVar(&sha, "sha", "", "sha256 of the downloaded artifact to match (optional; verifies the pointer alone when empty)")
	fs.BoolVar(&insecure, "insecure", false, "skip TLS verification (dev/test only)")
	fs.Usage = func() {
		fmt.Fprintf(stderr, `tokenomics agent verify-release — verify a ROOT-signed release pointer

Usage:
  tokenomics agent verify-release --server URL --state DIR --version V [--sha ARTIFACT_SHA]

Fetches GET /v1/releases/{version}, verifies its ROOT signature against the pinned
root in trust.json (a sub-key-only or unsigned release is rejected), and — when
--sha is given — that the pointer's sha256 matches the downloaded artifact. Emits
the compliance code %s on rejection.
`, sign.CodeReleaseInvalid)
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if server == "" || stateDir == "" || version == "" {
		fmt.Fprintln(stderr, "tokenomics agent verify-release: --server, --state and --version are required")
		return 2
	}

	pins, err := loadTrustPins(stateDir)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics: %v\n", err)
		return 1
	}

	client, err := agentClient(stateDir, insecure, 15*time.Second)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics: agent transport: %v\n", err)
		return 1
	}
	rel, err := fetchRelease(client, server, version)
	if err != nil {
		printSyncStatus(stdout, map[string]any{"code": "error", "reason": err.Error()})
		return 1
	}
	sig, err := base64.StdEncoding.DecodeString(rel.Sig)
	if err != nil {
		printSyncStatus(stdout, map[string]any{"code": "error", "reason": "release sig not base64"})
		return 1
	}
	ptr := wire.ReleasePtr{Version: rel.Version, SHA256: rel.SHA256, Ring: rel.Ring, Sig: sig}

	ts := sign.TrustStore{Keys: pins.Keys, VersionFloor: pins.VersionFloor}
	if verr := sign.VerifyRelease(ptr, sha, ts, agentNow()); verr != nil {
		code, reason := sign.CodeReleaseInvalid, verr.Error()
		var ve *sign.VerifyError
		if errors.As(verr, &ve) {
			code, reason = ve.Code, ve.Reason
		}
		printSyncStatus(stdout, map[string]any{"code": code, "reason": reason, "accepted": false})
		return 1
	}
	printSyncStatus(stdout, map[string]any{
		"code": "ok", "version": rel.Version, "sha256": rel.SHA256, "ring": rel.Ring, "accepted": true,
	})
	return 0
}

// fetchRelease issues GET {server}/v1/releases/{version} over the caller's
// transport (the pinned mTLS client when the state dir is enrolled — see
// agentClient).
func fetchRelease(client *http.Client, server, version string) (releaseResponse, error) {
	req, err := http.NewRequest(http.MethodGet, server+"/v1/releases/"+version, nil)
	if err != nil {
		return releaseResponse{}, err
	}
	res, err := client.Do(req)
	if err != nil {
		return releaseResponse{}, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		return releaseResponse{}, fmt.Errorf("server returned %s: %s", res.Status, string(body))
	}
	var rr releaseResponse
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&rr); err != nil {
		return releaseResponse{}, fmt.Errorf("decode release: %w", err)
	}
	return rr, nil
}
