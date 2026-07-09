package main

import (
	"context"
	"flag"
	"fmt"
	"math/rand"
	"os"
	"os/signal"
	"syscall"
	"time"

	"tokenomics/internal/enroll"
	"tokenomics/internal/wire"
)

// runAgentRun implements `tokenomics agent run` — the resident device control
// loop (B3), the ONE consumer that closes the severed sync→apply→report→renew
// triangle (B1-B6). Each tick it: syncs the signed DesiredState, applies it
// FROM CACHE only when the desired version advanced (the unified desired-change
// reaction site — one-shot verbs stay unaffected), pushes a fresh report after a
// converged apply so the fleet console sees reality, and renews the device cert
// once inside the renewal window. It sleeps a jittered interval between ticks and
// exits cleanly on SIGINT/SIGTERM. --once runs a single tick (the test seam;
// clock is TOKENOMICS_NOW-pinnable). Exit: 0 clean, 1 fatal (not enrolled / config).
func runAgentRun(args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("tokenomics agent run", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		server      string
		interval    time.Duration
		renewBefore time.Duration
		devID       string
		insecure    bool
		dryRun      bool
		once        bool
	)
	fs.StringVar(&server, "server", "", "control-plane base URL, e.g. https://host:8443 (required)")
	fs.DurationVar(&interval, "interval", 5*time.Minute, "poll interval between ticks")
	fs.DurationVar(&renewBefore, "renew-before", 7*24*time.Hour, "renew the cert once it is within this window of expiry")
	fs.StringVar(&devID, "dev-id", "", "dev id for the --dev-auth seam (real mTLS transport uses the client cert CN)")
	fs.BoolVar(&insecure, "insecure", false, "skip TLS verification (dev/test only; real transport pins server SPKI + mTLS)")
	fs.BoolVar(&dryRun, "dry-run", false, "plan applies without mutating and skip the report push")
	fs.BoolVar(&once, "once", false, "run a single tick then exit (no sleep)")
	fs.Usage = func() {
		fmt.Fprintln(stderr, `tokenomics agent run — resident device loop: sync → apply-on-change → report → renew

Usage:
  tokenomics agent run --server https://host:8443 [--interval 5m] [--dry-run] [--once]

State lives in <config>/agent (the enrolled identity dir). Applies FROM CACHE, so
it converges to the last signature-verified DesiredState even between ticks.`)
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if server == "" {
		fmt.Fprintln(stderr, "tokenomics agent run: --server is required")
		return 2
	}
	stateDir, err := agentStateDir()
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics agent run: config dir: %v\n", err)
		return 1
	}
	// Enrolled-check: the loop needs an identity for mTLS. Fail fast, don't spin.
	if _, err := enroll.Load(stateDir); err != nil {
		fmt.Fprintf(stderr, "tokenomics agent run: not enrolled (%v) — run `tokenomics agent enroll` first\n", err)
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	var lastApplied uint64
	for {
		runTick(server, stateDir, devID, insecure, dryRun, renewBefore, &lastApplied, stdout, stderr)
		if once {
			return 0
		}
		select {
		case <-ctx.Done():
			printSyncStatus(stdout, map[string]any{"code": "stopped", "reason": "signal"})
			return 0
		case <-time.After(sleepWithJitter(interval)):
		}
	}
}

// runTick performs one control-loop iteration: sync, apply-if-desired-advanced,
// report-after-converged, renew-if-due. It logs one JSON status line per action
// (the same shape the one-shot verbs emit). lastApplied is carried across ticks
// so an unchanged desired version is a no-op — the unified nudge/desired-change
// dispatch is exactly this version-advance test.
func runTick(server, stateDir, devID string, insecure, dryRun bool, renewBefore time.Duration, lastApplied *uint64, stdout, stderr *os.File) {
	syncArgs := []string{"--server", server, "--state", stateDir}
	if devID != "" {
		syncArgs = append(syncArgs, "--dev-id", devID)
	}
	if insecure {
		syncArgs = append(syncArgs, "--insecure")
	}
	_ = runAgentSync(syncArgs, stdout, stderr)

	// Desired-change dispatch: apply only when the cached (verified) version
	// advanced past what we last converged to. This is the single reaction site.
	if cached, ok := loadCachedDesired(stateDir); desiredAdvanced(cached, ok, *lastApplied) {
		applyArgs := []string{"--from-cache", "--json"}
		if dryRun {
			applyArgs = append(applyArgs, "--dry-run")
		}
		code := runApply(applyArgs, stdout, stderr)
		// Converged: 0 (live) or 5 (converged-from-cache advisory). Record the
		// version and push a fresh report so the fleet console sees reality.
		if code == 0 || code == 5 {
			*lastApplied = cached.Version
			if !dryRun {
				reportArgs := []string{"--server", server, "--state", stateDir}
				if devID != "" {
					reportArgs = append(reportArgs, "--dev-id", devID)
				}
				if insecure {
					reportArgs = append(reportArgs, "--insecure")
				}
				_ = runAgentPush(reportArgs, stdout, stderr)
			}
		}
	}

	// Renew when the cert is within the renewal window (reuses doRenew via
	// renewOnce). A quiet fleet still refreshes certs on this cadence.
	if inRenewalWindow(stateDir, agentNow(), renewBefore) {
		_ = renewOnce(server, stateDir, devID, insecure, stdout, stderr)
	}
}

// desiredAdvanced reports whether a freshly-cached desired unit is newer than the
// version this loop last converged to — the single desired-change trigger (the
// unified nudge dispatch). No cache, or an unchanged version, is a no-op.
func desiredAdvanced(cached wire.DesiredState, haveCached bool, lastApplied uint64) bool {
	return haveCached && cached.Version > lastApplied
}

// inRenewalWindow reports whether the device cert is within renewBefore of
// expiry as of now (and not already dead). A missing cert is false.
func inRenewalWindow(stateDir string, now time.Time, renewBefore time.Duration) bool {
	na, ok := deviceCertNotAfter(stateDir)
	if !ok {
		return false
	}
	return now.After(na.Add(-renewBefore)) && now.Before(na)
}

// sleepWithJitter returns interval plus up to 25% random jitter so a fleet
// restarting together does not thunder the server on a synchronized cadence.
func sleepWithJitter(interval time.Duration) time.Duration {
	if interval <= 0 {
		return 0
	}
	return interval + time.Duration(rand.Int63n(int64(interval/4)+1)) // #nosec G404 -- jitter spread, not security
}
