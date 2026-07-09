package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"tokenomics/internal/enroll"
)

// runAgentRenew implements `tokenomics agent renew` — device-side cert renewal
// (B5). Authenticated by the CURRENT device mTLS cert (no enrollment token), it
// mints a fresh keypair + CSR, POSTs it to /v1/renew, and persists the reissued
// 30d cert + new key on the SAME dev_id via the same secure path enroll uses.
// Without it a 30d cert + 7d grace lapsing means a dead device that can only
// re-enroll. Exit: 0 renewed (or read-only-local past grace), 1 transport/persist
// error, 2 usage.
func runAgentRenew(args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("tokenomics agent renew", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		server   string
		stateDir string
		devID    string
		insecure bool
	)
	fs.StringVar(&server, "server", "", "control-plane base URL, e.g. https://host:8443 (required)")
	fs.StringVar(&stateDir, "state", "", "enrolled agent state dir holding dev.crt/key for the current-cert mTLS auth (default: <config>/agent)")
	fs.StringVar(&devID, "dev-id", "", "dev id for the --dev-auth seam (real mTLS transport uses the client cert CN)")
	fs.BoolVar(&insecure, "insecure", false, "skip TLS verification (dev/test only; real transport pins server SPKI + mTLS)")
	fs.Usage = func() {
		fmt.Fprintln(stderr, `tokenomics agent renew — reissue this device's mTLS cert before it expires

Usage:
  tokenomics agent renew --server https://host:8443 [--state DIR] [--insecure]

Authenticated by the CURRENT device cert (no enrollment token), it mints a fresh
keypair + CSR, POSTs /v1/renew, and persists the reissued 30d cert on the SAME
dev_id. Run it well within the 30d cert lifetime; a cert expired past the 7-day
offline grace is read-only-local and must re-enroll.`)
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if server == "" {
		fmt.Fprintln(stderr, "tokenomics agent renew: --server is required")
		return 2
	}
	if stateDir == "" {
		d, err := agentStateDir()
		if err != nil {
			fmt.Fprintf(stderr, "tokenomics agent renew: config dir: %v\n", err)
			return 1
		}
		stateDir = d
	}
	return renewOnce(server, stateDir, devID, insecure, stdout, stderr)
}

// renewOnce performs one cert-renewal exchange against server for the identity in
// stateDir and persists the reissued cert/key. It is the body shared by the
// `agent renew` verb and the resident `agent run` loop's renewal step. Exit: 0
// renewed (or read-only-local past grace), 1 transport/persist error.
func renewOnce(server, stateDir, devID string, insecure bool, stdout, stderr *os.File) int {
	// Offline-grace gate (VAL-SEC-005): a cert expired past the 7-day grace is
	// read-only-local — renewal needs the current cert for mTLS, which is dead, so
	// re-enrollment is the only path. Make ZERO network calls in that state.
	if roLocal, until := graceExceeded(stateDir, agentNow()); roLocal {
		printSyncStatus(stdout, map[string]any{
			"code": "read-only-local", "reason": "cert expired past 7-day offline grace — re-enroll required",
			"grace_ended": until.UTC().Format(time.RFC3339), "renewed": false,
		})
		return 0
	}

	// Load the enrolled identity: dev_id + server SPKI pin are preserved across
	// renew (RES-15); only the cert/key rotate.
	id, err := enroll.Load(stateDir)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics agent renew: load identity (enroll first): %v\n", err)
		return 1
	}

	// Mint a fresh keypair + CSR (placeholder CN; the server keeps the dev_id).
	keyPEM, csrPEM, err := enroll.GenerateCSR(id.DevID)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics agent renew: generate csr: %v\n", err)
		return 1
	}

	client, err := agentClient(stateDir, insecure, 15*time.Second)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics: agent transport: %v\n", err)
		return 1
	}
	renewed, err := doRenew(client, server, devID, string(csrPEM))
	if err != nil {
		printSyncStatus(stdout, map[string]any{"code": "error", "reason": err.Error(), "renewed": false})
		return 1
	}

	// Persist the reissued cert + new key via the SAME secure path enroll uses
	// (keychain when available, else 0600 file). ServerSPKI is preserved — the
	// renew response does not restate it.
	newID := &enroll.Identity{
		DevID:        id.DevID,
		VersionFloor: renewed.VersionFloor,
		ServerSPKI:   id.ServerSPKI,
		CertPEM:      []byte(renewed.Cert),
		KeyPEM:       keyPEM,
		CAPEM:        []byte(renewed.CA),
	}
	warnf := func(msg string) { fmt.Fprintln(stderr, "tokenomics agent renew: WARNING: "+msg) }
	if _, err := newID.SaveSecure(stateDir, agentKeychain(), warnf); err != nil {
		fmt.Fprintf(stderr, "tokenomics agent renew: persist identity: %v\n", err)
		return 1
	}
	printSyncStatus(stdout, map[string]any{
		"code": "ok", "renewed": true, "dev_id": renewed.DevID, "version_floor": renewed.VersionFloor,
	})
	return 0
}

// doRenew POSTs {server}/v1/renew with the fresh CSR over the caller's transport
// (the pinned mTLS client presenting the CURRENT device cert) and returns the
// decoded RenewResponse. It mirrors fetchDesired's discipline: a transient
// transport blip is retried, and any non-200 is a hard error. Split out so the
// exchange is unit-testable without a live server.
func doRenew(client *http.Client, server, devID, csrPEM string) (enroll.RenewResponse, error) {
	body, err := json.Marshal(enroll.RenewRequest{CSR: csrPEM})
	if err != nil {
		return enroll.RenewResponse{}, err
	}
	res, err := doWithRetry(client, func() (*http.Request, error) {
		req, err := http.NewRequest(http.MethodPost, server+"/v1/renew", bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		if devID != "" {
			req.Header.Set("X-Dev-ID", devID)
		}
		return req, nil
	}, agentRetryAttempts, agentRetryBackoff)
	if err != nil {
		return enroll.RenewResponse{}, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		return enroll.RenewResponse{}, fmt.Errorf("server returned %s: %s", res.Status, string(msg))
	}
	var rr enroll.RenewResponse
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&rr); err != nil {
		return enroll.RenewResponse{}, fmt.Errorf("decode renew response: %w", err)
	}
	if rr.Cert == "" {
		return enroll.RenewResponse{}, fmt.Errorf("renew response missing cert")
	}
	return rr, nil
}
