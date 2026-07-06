package main

import (
	"crypto/tls"
	"net/http"
	"time"

	"tokenomics/internal/enroll"
)

// agentClient returns the HTTP client every dev-agent verb (sync,
// verify-release) uses to reach the control plane.
//
// Enrolled state dir (identity.json present) → the pinned mTLS client built
// from the enrolled identity: TLS 1.3 minimum, server SPKI pinned (no TOFU),
// device cert presented (VAL-SEC-001/002 — mTLS + TLS1.3 + SPKI-pin on ALL
// dev-agent traffic). The private key is read from the OS keychain when
// SaveSecure stored it there, else the 0600 dev.key file. An enrolled identity
// that cannot produce this client is an ERROR — never a silent downgrade to an
// unpinned transport.
//
// Un-enrolled state dir → the --dev-auth seam transports: --insecure skips
// verification (dev/test only), otherwise standard system-CA verification.
func agentClient(stateDir string, insecure bool, timeout time.Duration) (*http.Client, error) {
	if id, err := enroll.Load(stateDir); err == nil {
		if len(id.KeyPEM) == 0 {
			// SaveSecure keychain path: the key is not on disk.
			if key, kerr := enroll.LoadKey(stateDir, id.DevID, agentKeychain()); kerr == nil {
				id.KeyPEM = key
			}
		}
		return id.Client(timeout)
	}
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				MinVersion:         tls.VersionTLS13,
				InsecureSkipVerify: insecure, // #nosec G402 -- explicit --insecure dev/test opt-in only; the enrolled path above pins SPKI + mTLS
			},
		},
	}, nil
}
