package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"tokenomics/internal/core/safeio"
	"tokenomics/internal/enroll"
	"tokenomics/internal/keystore"
)

// dispatchAgent handles the `tokenomics agent <verb>` subcommand family (the
// device-side control-plane client). Today the only verb is `enroll`, which pins
// the server SPKI out-of-band, mints the device key, and enrolls for a stable
// server-authoritative dev_id + mTLS cert (VAL-ENROLL-003). It returns handled=false
// when args is not an `agent` invocation so the caller falls through to the TUI.
func dispatchAgent(args []string, stdout, stderr *os.File) (code int, handled bool) {
	if len(args) == 0 || args[0] != "agent" {
		return 0, false
	}
	if len(args) < 2 {
		fmt.Fprintln(stderr, "tokenomics agent: expected a verb (enroll, renew, sync, consent, report, push, run, verify-release)")
		return 2, true
	}
	switch args[1] {
	case "enroll":
		return runAgentEnroll(args[2:], stdout, stderr), true
	case "renew":
		return runAgentRenew(args[2:], stdout, stderr), true
	case "run":
		return runAgentRun(args[2:], stdout, stderr), true
	case "sync":
		return runAgentSync(args[2:], stdout, stderr), true
	case "consent":
		return runAgentConsent(args[2:], stdout, stderr), true
	case "report":
		return runAgentReport(args[2:], stdout, stderr), true
	case "push":
		return runAgentPush(args[2:], stdout, stderr), true
	case "verify-release":
		return runAgentVerifyRelease(args[2:], stdout, stderr), true
	default:
		fmt.Fprintf(stderr, "tokenomics agent: unknown verb %q (expected: enroll, renew, sync, consent, report, push, verify-release)\n", args[1])
		return 2, true
	}
}

// agentStateDir returns the default device state/identity dir — <config>/agent —
// where enroll persists dev.crt/key and where sync/push/consent/renew read it.
// It is the SINGLE source of that default: enroll, sync, push, consent, and renew
// all resolve it here so the whole device plane agrees on one location (B1).
// Routed through safeio.ConfigDir so it honors $XDG_CONFIG_HOME (VAL-SAFETY-001).
func agentStateDir() (string, error) {
	base, err := safeio.ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "agent"), nil
}

// enterpriseDesiredCachePath returns the canonical path of the last
// signature-verified DesiredState cache — <config>/agent/desired.json. It is the
// ONE location `agent sync` writes (default state dir) and `apply --from-cache`
// reads, so the sync→apply handoff can never point at diverging dirs (B1 loop
// break). Routed through safeio.ConfigPath (XDG-aware + escape-guarded).
func enterpriseDesiredCachePath() (string, error) {
	return safeio.ConfigPath(filepath.Join("agent", desiredCacheFile))
}

// agentKeychain returns the OS keychain the agent uses for its private key, or a
// disabled keychain (→ 0600 file fallback) when TOKENOMICS_NO_KEYCHAIN is set.
// The opt-out gives operators (and deterministic tests) the file path on demand
// without depending on host keychain availability.
func agentKeychain() keystore.Keychain {
	if os.Getenv("TOKENOMICS_NO_KEYCHAIN") != "" {
		return nil // SaveSecure falls back to a 0600 file + warning
	}
	return keystore.Default()
}

// runAgentEnroll implements `tokenomics agent enroll --token T --server URL --pin
// SPKI [--name N] [--dir D]`. It refuses to run without a --pin (no TOFU): the
// server SPKI must be supplied out-of-band, and enrollment aborts before the token
// is transmitted if the live server's SPKI does not match (ADR-S30, VAL-ENROLL-003).
func runAgentEnroll(args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("tokenomics agent enroll", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		token  = fs.String("token", "", "single-use enrollment token (required)")
		server = fs.String("server", "", "control-plane server URL, e.g. https://host:8443 (required)")
		pin    = fs.String("pin", "", "server SPKI sha256 pin, base64 — supplied OUT-OF-BAND (required; no trust-on-first-use)")
		name   = fs.String("name", "", "friendly device label (the server assigns the authoritative dev_id)")
		dir    = fs.String("dir", "", "identity output dir (default: <config>/agent)")
	)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	missing := ""
	switch {
	case *token == "":
		missing = "--token"
	case *server == "":
		missing = "--server"
	case *pin == "":
		missing = "--pin"
	}
	if missing != "" {
		fmt.Fprintf(stderr, "tokenomics agent enroll: %s is required\n", missing)
		return 2
	}

	outDir := *dir
	if outDir == "" {
		d, err := agentStateDir()
		if err != nil {
			fmt.Fprintf(stderr, "tokenomics agent enroll: config dir: %v\n", err)
			return 1
		}
		outDir = d
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	id, err := enroll.Enroll(ctx, enroll.Options{
		ServerURL: *server,
		Token:     *token,
		PinSPKI:   *pin,
		Name:      *name,
	})
	if err != nil {
		// A pin mismatch surfaces here BEFORE the token is transmitted.
		fmt.Fprintf(stderr, "tokenomics agent enroll: %v\n", err)
		return 1
	}
	warnf := func(msg string) { fmt.Fprintln(stderr, "tokenomics agent enroll: WARNING: "+msg) }
	usedKeychain, err := id.SaveSecure(outDir, agentKeychain(), warnf)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics agent enroll: persist identity: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "enrolled: dev_id=%s\n", id.DevID)
	fmt.Fprintf(stdout, "version_floor=%d\n", id.VersionFloor)
	if usedKeychain {
		fmt.Fprintf(stdout, "identity saved to %s (private key in OS keychain; cert/ca 0600)\n", outDir)
	} else {
		fmt.Fprintf(stdout, "identity saved to %s (cert/key 0600 file)\n", outDir)
	}
	return 0
}
