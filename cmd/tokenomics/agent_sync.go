package main

import (
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"tokenomics/internal/sign"
	"tokenomics/internal/wire"
)

// Agent state-dir file names (all written 0600). The trust anchor + version_floor
// come from enroll (root_pub[] + the handed-out floor); a production agent
// populates trust.json from that handout and the served TrustBundle.
const (
	desiredCacheFile = "desired.json" // last signature-verified DesiredState (offline authority)
	trustPinFile     = "trust.json"   // pinned trust list + anti-replay version_floor
	syncMetaFile     = "meta.json"    // last served ETag (304 fast path)
)

// trustPins is the persisted agent trust anchor: the pinned root + known sub-keys
// plus the server-current version_floor (§10).
type trustPins struct {
	Keys         []wire.KeyRef `json:"keys"`
	VersionFloor uint64        `json:"version_floor"`
}

// syncMeta persists the last server ETag so the next sync rides the 304 path.
type syncMeta struct {
	ETag string `json:"etag"`
}

// desiredResponse is the GET /v1/desired 200 body.
type desiredResponse struct {
	Desired wire.DesiredState `json:"desired"`
	ETag    string            `json:"etag"`
}

// runAgentSync implements `tokenomics agent sync`: fetch the signed DesiredState,
// verify it BEFORE caching (root-signed trust bundle first, then the sub-key
// signature, then a monotonic Version >= the anti-replay floor), and cache it
// only when it verifies. On any failure it keeps the last-good cache byte-for-
// byte, emits the compliance code policy_sig_invalid, and does NOT apply. It
// prints one JSON status line to stdout (code: unchanged|ok|policy_sig_invalid|
// error) and returns exit 0 on a clean pull/no-change, 1 on a rejected unit or a
// transport error.
func runAgentSync(args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("tokenomics agent sync", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		server   string
		stateDir string
		devID    string
		insecure bool
	)
	fs.StringVar(&server, "server", "", "control-plane base URL, e.g. https://host:8443 (required)")
	fs.StringVar(&stateDir, "state", "", "agent state directory holding desired.json + trust.json (default: <config>/agent)")
	fs.StringVar(&devID, "dev-id", "", "dev id for the --dev-auth seam (real transport uses the mTLS client cert CN)")
	fs.BoolVar(&insecure, "insecure", false, "skip TLS verification (dev/test only; real transport pins server SPKI + mTLS)")
	fs.Usage = func() {
		fmt.Fprintf(stderr, `tokenomics agent sync — pull + verify the signed DesiredState (headless)

Usage:
  tokenomics agent sync --server https://host:8443 --state DIR [--dev-id ID] [--insecure]

Fetches GET /v1/desired, verifies it BEFORE caching (root-signed trust bundle
first, then the sub-key signature, then a monotonic Version >= the anti-replay
floor), and writes %s only when it verifies. On any failure it keeps the
last-good cache, emits the compliance code %s, and does NOT apply.
`, desiredCacheFile, sign.CodeSigInvalid)
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if server == "" {
		fmt.Fprintln(stderr, "tokenomics agent sync: --server is required")
		return 2
	}
	if stateDir == "" {
		d, err := agentStateDir()
		if err != nil {
			fmt.Fprintf(stderr, "tokenomics agent sync: config dir: %v\n", err)
			return 1
		}
		stateDir = d
	}

	// Offline-grace gate (VAL-SEC-005, DESIGN §10): once the device cert has been
	// expired for longer than the 7-day offline grace, the agent goes
	// read-only-local — it stops attempting authenticated server pushes and operates
	// from cache until re-enrolled. It makes ZERO network calls in that state.
	if roLocal, until := graceExceeded(stateDir, agentNow()); roLocal {
		printSyncStatus(stdout, map[string]any{
			"code": "read-only-local", "reason": "cert expired past 7-day offline grace",
			"grace_ended": until.UTC().Format(time.RFC3339), "applied_from_cache": true, "pushed": false,
		})
		return 0
	}

	pins, err := loadTrustPins(stateDir)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics: %v\n", err)
		return 1
	}
	cached, haveCached := loadCachedDesired(stateDir)
	ts := sign.TrustStore{Keys: pins.Keys, VersionFloor: pins.VersionFloor}
	if haveCached {
		ts.LastVersion = cached.Version
	}

	client, err := agentClient(stateDir, insecure, 15*time.Second)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics: agent transport: %v\n", err)
		return 1
	}
	resp, status, err := fetchDesired(client, server, devID, loadSyncETag(stateDir))
	if err != nil {
		printSyncStatus(stdout, map[string]any{"code": "error", "reason": err.Error()})
		return 1
	}
	if status == http.StatusNotModified {
		printSyncStatus(stdout, map[string]any{"code": "unchanged"})
		return 0
	}

	merged, verr := sign.VerifyBeforeCache(resp.Desired, ts, agentNow())
	if verr != nil {
		var ve *sign.VerifyError
		compliance, reason := sign.CodeSigInvalid, verr.Error()
		if errors.As(verr, &ve) {
			compliance, reason = ve.Code, ve.Reason
		}
		// Keep the last-good cache; do NOT apply.
		printSyncStatus(stdout, map[string]any{
			"code": compliance, "reason": reason, "applied": false, "cached": false,
		})
		return 1
	}

	// Verified: cache the unit (new offline authority) and persist any rotated
	// trust keys. Apply is the headless reconcile loop, not sync.
	if err := cacheDesired(stateDir, resp.Desired); err != nil {
		fmt.Fprintf(stderr, "tokenomics: cache desired: %v\n", err)
		return 1
	}
	if resp.Desired.Trust != nil {
		pins.Keys = merged
		if err := saveTrustPins(stateDir, pins); err != nil {
			fmt.Fprintf(stderr, "tokenomics: persist rotated trust: %v\n", err)
			return 1
		}
	}
	_ = saveSyncETag(stateDir, resp.ETag)
	printSyncStatus(stdout, map[string]any{
		"code": "ok", "version": resp.Desired.Version, "signed_by": resp.Desired.SignedBy,
		"config_id": resp.Desired.ConfigID, "rev": resp.Desired.Rev, "applied": false, "cached": true,
	})
	return 0
}

// fetchDesired issues GET {server}/v1/desired with the optional If-None-Match and
// dev-id header over the caller's transport (the pinned mTLS client when the
// state dir is enrolled — see agentClient). It returns the decoded body (on
// 200), the HTTP status (200 or 304), or an error on a transport/decode failure
// or an unexpected status.
func fetchDesired(client *http.Client, server, devID, etag string) (desiredResponse, int, error) {
	res, err := doWithRetry(client, func() (*http.Request, error) {
		req, err := http.NewRequest(http.MethodGet, server+"/v1/desired", nil)
		if err != nil {
			return nil, err
		}
		if etag != "" {
			req.Header.Set("If-None-Match", etag)
		}
		if devID != "" {
			req.Header.Set("X-Dev-ID", devID)
		}
		return req, nil
	}, agentRetryAttempts, agentRetryBackoff)
	if err != nil {
		return desiredResponse{}, 0, err
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusNotModified:
		return desiredResponse{}, http.StatusNotModified, nil
	case http.StatusOK:
		var dr desiredResponse
		if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&dr); err != nil {
			return desiredResponse{}, res.StatusCode, fmt.Errorf("decode desired: %w", err)
		}
		return dr, http.StatusOK, nil
	default:
		body, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		return desiredResponse{}, res.StatusCode, fmt.Errorf("server returned %s: %s", res.Status, string(body))
	}
}

// ---- agent state I/O -------------------------------------------------------

func loadTrustPins(dir string) (trustPins, error) {
	b, err := os.ReadFile(filepath.Join(dir, trustPinFile))
	if err != nil {
		return trustPins{}, fmt.Errorf("read %s: %w (enroll first)", trustPinFile, err)
	}
	var p trustPins
	if err := json.Unmarshal(b, &p); err != nil {
		return trustPins{}, fmt.Errorf("parse %s: %w", trustPinFile, err)
	}
	return p, nil
}

func saveTrustPins(dir string, p trustPins) error {
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return agentWriteFile(filepath.Join(dir, trustPinFile), b)
}

func loadCachedDesired(dir string) (wire.DesiredState, bool) {
	b, err := os.ReadFile(filepath.Join(dir, desiredCacheFile))
	if err != nil {
		return wire.DesiredState{}, false
	}
	var d wire.DesiredState
	if err := json.Unmarshal(b, &d); err != nil {
		return wire.DesiredState{}, false
	}
	return d, true
}

func cacheDesired(dir string, d wire.DesiredState) error {
	b, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	return agentWriteFile(filepath.Join(dir, desiredCacheFile), b)
}

func loadSyncETag(dir string) string {
	b, err := os.ReadFile(filepath.Join(dir, syncMetaFile))
	if err != nil {
		return ""
	}
	var m syncMeta
	if err := json.Unmarshal(b, &m); err != nil {
		return ""
	}
	return m.ETag
}

func saveSyncETag(dir, etag string) error {
	b, err := json.Marshal(syncMeta{ETag: etag})
	if err != nil {
		return err
	}
	return agentWriteFile(filepath.Join(dir, syncMetaFile), b)
}

// agentWriteFile writes b to path 0600 via a temp file + rename so a crash never
// leaves a torn cache (the desired.json byte-identity the contract checks depends
// on an all-or-nothing write).
func agentWriteFile(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// printSyncStatus emits one compact JSON status line to stdout.
func printSyncStatus(stdout *os.File, m map[string]any) {
	b, _ := json.Marshal(m)
	fmt.Fprintln(stdout, string(b))
}

// offlineGrace is the hard offline grace after cert expiry (ADR-S7, §10): beyond
// not_after + 7d the agent goes read-only-local.
const offlineGrace = 7 * 24 * time.Hour

// deviceCertNotAfter returns the NotAfter of the device leaf in stateDir/dev.crt.
// ok is false when no parseable cert is present (an un-enrolled/state-only dir).
func deviceCertNotAfter(stateDir string) (time.Time, bool) {
	pemBytes, err := os.ReadFile(filepath.Join(stateDir, "dev.crt"))
	if err != nil {
		return time.Time{}, false
	}
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return time.Time{}, false
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return time.Time{}, false
	}
	return cert.NotAfter, true
}

// graceExceeded reports whether the device cert in stateDir/dev.crt has been
// expired for longer than the 7-day offline grace as of now. It returns the
// instant grace ended (not_after + 7d). When no cert is present it returns false
// (an un-enrolled/state-only dir syncs normally, backward compatible).
func graceExceeded(stateDir string, now time.Time) (bool, time.Time) {
	na, ok := deviceCertNotAfter(stateDir)
	if !ok {
		return false, time.Time{}
	}
	graceEnd := na.Add(offlineGrace)
	return now.After(graceEnd), graceEnd
}

// agentNow honors the TOKENOMICS_NOW seam (via envNow) for deterministic
// key-expiry checks under test; otherwise it is wall-clock.
func agentNow() time.Time {
	if t := envNow(); !t.IsZero() {
		return t
	}
	return time.Now()
}
