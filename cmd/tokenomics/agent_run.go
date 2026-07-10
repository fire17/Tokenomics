package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"math/rand"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"tokenomics/internal/enroll"
	"tokenomics/internal/selfupdate"
	"tokenomics/internal/sign"
	"tokenomics/internal/wire"
)

// releaseUpdater is the fetch+swap seam the run loop drives for a SERVER-PINNED
// release (DesiredState.Release). It is the version-targeted subset of
// selfupdate.Updater: resolve the exact version the fleet named, then verify +
// atomically swap it. Tests inject a fake so no live network is touched.
type releaseUpdater interface {
	ReleaseFor(ctx context.Context, version string) (*selfupdate.Release, error)
	Apply(ctx context.Context, rel *selfupdate.Release) error
}

// newReleaseUpdater is the production constructor (the public GitHub releases
// channel). The run-loop tests replace it with an in-memory fake.
var newReleaseUpdater = func() releaseUpdater { return selfupdate.NewGitHubUpdater(version) }

// runCfg bundles the resident loop's flag-derived configuration so the loop,
// its ticks, and the nudge subscriber all read one immutable value (and the
// integration test can drive runLoop directly against a stub server).
type runCfg struct {
	server         string
	stateDir       string
	devID          string
	insecure       bool
	dryRun         bool
	allowDowngrade bool
	interval       time.Duration
	renewBefore    time.Duration
}

// loopState carries what one resident loop remembers ACROSS ticks: the policy
// version last converged (the desired-change trigger), the release version
// already swapped to (so a restart-pending update never re-downloads), and the
// last release version we emitted a terminal status for (so a steady-state or
// permanently-refused pointer is not re-logged every tick).
type loopState struct {
	lastApplied     uint64
	updatedTo       string
	releaseReported string
	frozen          bool // last-known fleet-freeze state, so the read-only edge logs once (not per tick)
}

// runAgentRun implements `tokenomics agent run` — the resident device control
// loop (B3), the ONE consumer that closes the severed sync→apply→report→renew
// triangle (B1-B6). Each tick it: syncs the signed DesiredState, applies it
// FROM CACHE only when the desired version advanced (the unified desired-change
// reaction site — one-shot verbs stay unaffected), pushes the apply-built
// reconcile report after a converged apply so the fleet console sees reality
// (server report.go ingests cr.Reconcile), and renews the device cert once
// inside the renewal window. Between ticks it IDLES nudged: a single dispatching
// SSE client (subscribeNudges + dispatchAgentNudge, nudge_client.go) wakes the
// next tick on desired-changed/freeze/release, with the jittered interval as the
// authoritative poll floor. It exits cleanly on SIGINT/SIGTERM. --once runs a
// single tick with no SSE (the test seam; clock is TOKENOMICS_NOW-pinnable).
// Exit: 0 clean, 1 fatal (not enrolled / config).
//
// This is the state machine of A2 dossier architecture 1
// (.deify/revamp-A2-agent-loop.md:37, closing loop-breaks B1-B5 :7-17), states →
// code sites: ENROLLED (the enroll.Load gate below) → SYNCING (runAgentSync) →
// APPLYING (runApply --from-cache on desired advance) → REPORTING
// (pushReport with the reconcile brief) → IDLE(nudged) (runLoop's select on the
// wake channel) → RENEWING (renewOnce inside the window) → READ-ONLY (the
// freeze gate skipping both mutation sites while sync/report/renew continue).
func runAgentRun(args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("tokenomics agent run", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		server         string
		interval       time.Duration
		renewBefore    time.Duration
		devID          string
		insecure       bool
		dryRun         bool
		once           bool
		allowDowngrade bool
	)
	fs.StringVar(&server, "server", "", "control-plane base URL, e.g. https://host:8443 (required)")
	fs.DurationVar(&interval, "interval", 5*time.Minute, "poll interval between ticks")
	fs.DurationVar(&renewBefore, "renew-before", 7*24*time.Hour, "renew the cert once it is within this window of expiry")
	fs.StringVar(&devID, "dev-id", "", "dev id for the --dev-auth seam (real mTLS transport uses the client cert CN)")
	fs.BoolVar(&insecure, "insecure", false, "skip TLS verification (dev/test only; real transport pins server SPKI + mTLS)")
	fs.BoolVar(&dryRun, "dry-run", false, "plan applies without mutating and skip the report push")
	fs.BoolVar(&once, "once", false, "run a single tick then exit (no sleep)")
	fs.BoolVar(&allowDowngrade, "allow-downgrade", false, "permit a server-pinned release OLDER than the running version (default: refuse — forward-only)")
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

	cfg := runCfg{
		server: server, stateDir: stateDir, devID: devID,
		insecure: insecure, dryRun: dryRun, allowDowngrade: allowDowngrade,
		interval: interval, renewBefore: renewBefore,
	}
	if once {
		var st loopState
		runTick(cfg.server, cfg.stateDir, cfg.devID, cfg.insecure, cfg.dryRun, cfg.allowDowngrade, cfg.renewBefore, &st, stdout, stderr)
		return 0
	}
	runLoop(ctx, cfg, stdout, stderr)
	return 0
}

// runLoop is the resident machine body: tick, then IDLE(nudged) — wake on the
// single SSE client's dispatch (desired-changed/freeze/release), on the jittered
// interval floor, or exit on ctx cancellation (signal). A burst of nudges
// coalesces into one tick (buffered channel + drain), because a tick re-reads
// the whole desired state anyway. Split from runAgentRun so the integration
// test drives the REAL loop against a stub server with a plain cancellable ctx.
func runLoop(ctx context.Context, cfg runCfg, stdout, stderr *os.File) {
	var st loopState
	wake := make(chan string, 8)
	go nudgeLoop(ctx, cfg, wake, stdout)
	for {
		// A tick is an atomic reuse of the one-shot verbs (sync/apply/report/renew),
		// which own their contexts; cancellation is honored at the select below,
		// never mid-verb — a half-applied tick would be worse than a late exit.
		runTick(cfg.server, cfg.stateDir, cfg.devID, cfg.insecure, cfg.dryRun, cfg.allowDowngrade, cfg.renewBefore, &st, stdout, stderr) //nolint:contextcheck // ticks delegate to ctx-owning one-shot verbs by design
		select {
		case <-ctx.Done():
			printSyncStatus(stdout, map[string]any{"code": "stopped", "reason": "shutdown"})
			return
		case <-wake:
			// Coalesce any nudges that piled up while this one was pending —
			// the next tick observes the union of their effects.
		drain:
			for {
				select {
				case <-wake:
				default:
					break drain
				}
			}
		case <-time.After(sleepWithJitter(cfg.interval)):
		}
	}
}

// runTick performs one control-loop iteration: sync, freeze-gate, then (unless
// frozen) apply-if-desired-advanced + release-converge, and always renew-if-due.
// A fleet freeze carried in the verified desired unit puts this tick READ-ONLY —
// both mutation sites are skipped while sync/report/renew continue. It logs one
// JSON status line per action
// (the same shape the one-shot verbs emit). lastApplied is carried across ticks
// so an unchanged desired version is a no-op — the unified nudge/desired-change
// dispatch is exactly this version-advance test.
func runTick(server, stateDir, devID string, insecure, dryRun, allowDowngrade bool, renewBefore time.Duration, st *loopState, stdout, stderr *os.File) {
	syncArgs := []string{"--server", server, "--state", stateDir}
	if devID != "" {
		syncArgs = append(syncArgs, "--dev-id", devID)
	}
	if insecure {
		syncArgs = append(syncArgs, "--insecure")
	}
	_ = runAgentSync(syncArgs, stdout, stderr)

	cached, haveCached := loadCachedDesired(stateDir)

	// Fleet-freeze gate (kill-switch agent half): an in-window FreezeRef carried in
	// the signature-verified DesiredState puts this device READ-ONLY — the tick
	// skips BOTH mutation sites (policy apply AND release convergence) so nothing
	// on disk changes, but sync (above) + report (on the freeze edge) + renew
	// (below) keep running so visibility and cert health continue. The edge is
	// logged exactly once. A stale FreezeRef past its TTL is inactive — fail-safe
	// resume without any explicit unfreeze.
	isFrozen := freezeActive(cached, haveCached, agentNow())
	noteFreezeTransition(st, isFrozen, cached, dryRun, server, stateDir, devID, insecure, stdout, stderr)

	if !isFrozen {
		// Desired-change dispatch: apply only when the cached (verified) version
		// advanced past what we last converged to. This is the single reaction site.
		if desiredAdvanced(cached, haveCached, st.lastApplied) {
			applyArgs := []string{"--from-cache", "--json"}
			if dryRun {
				applyArgs = append(applyArgs, "--dry-run")
			}
			// Capture the cr2 report apply builds (with its .Reconcile brief) so a
			// converged tick pushes THAT — the auto reconcile report the server's
			// report.go ingests (cr.Reconcile) — not a reconcile-less policy rebuild.
			var reconcileReport []byte
			applyReportHook = func(b []byte) { reconcileReport = b }
			code := runApply(applyArgs, stdout, stderr)
			applyReportHook = nil
			// Converged: 0 (live) or 5 (converged-from-cache advisory). Record the
			// version and push a fresh report so the fleet console sees reality.
			if code == 0 || code == 5 {
				st.lastApplied = cached.Version
				if !dryRun {
					pushReport(server, stateDir, devID, insecure, reconcileReport, stdout, stderr)
				}
			}
		}

		// Release-drift dispatch: converge the running BINARY to the fleet-pinned
		// version (DesiredState.Release). Independent of the policy trigger — a
		// release can advance while policy holds. A nil pointer is a no-op
		// (forward-tolerant). Never crashes the loop; a failed update just retries
		// on the next tick.
		if haveCached {
			reconcileRelease(cached.Release, server, stateDir, devID, insecure, dryRun, allowDowngrade, st, stdout, stderr)
		}
	}

	// Renew when the cert is within the renewal window (reuses doRenew via
	// renewOnce). A quiet fleet still refreshes certs on this cadence.
	if inRenewalWindow(stateDir, agentNow(), renewBefore) {
		_ = renewOnce(server, stateDir, devID, insecure, stdout, stderr)
	}
}

// reconcileRelease converges the running binary to the fleet-pinned release
// (DesiredState.Release), reporting an honest one-line JSON status for every
// outcome. It is the ONE consumer of the previously dead-wired release pointer
// (A2 dossier B4). Safety, in order:
//
//   - A nil pointer is a no-op (empty = "no release pinned", forward-tolerant).
//   - It never DOWNGRADES (compareSemver) unless --allow-downgrade was set.
//   - It verifies the pointer's ROOT signature (sign.VerifyRelease) against the
//     pinned trust anchor BEFORE any download — a sub-key-only or forged pointer
//     is refused, code release_sig_invalid, and never swapped.
//   - The download is bound to the ROOT-signed SHA256 (Release.WantSHA256), so a
//     forged GitHub asset cannot pass even if checksums.txt agrees.
//   - Any failure (verify, resolve, download, checksum, swap) is REPORTED and
//     returns — it never panics or exits, so the resident loop survives and the
//     next tick retries.
//
// updatedTo guards a restart-pending swap from re-downloading; releaseReported
// silences steady-state / permanently-refused pointers so only real transitions
// (and transient retryable failures) log.
func reconcileRelease(ptr *wire.ReleasePtr, server, stateDir, devID string, insecure, dryRun, allowDowngrade bool, st *loopState, stdout, stderr *os.File) {
	if ptr == nil {
		return // no release pinned — nothing to converge
	}
	target := strings.TrimPrefix(ptr.Version, "v")
	running := strings.TrimPrefix(version, "v")

	// Already swapped this version (binary on disk, awaiting restart): do not
	// re-download identical bytes every tick.
	if st.updatedTo == target {
		return
	}

	switch cmp := selfupdate.CompareSemver(target, running); {
	case cmp == 0:
		// The fleet pinned our current version — steady state. Log once.
		if st.releaseReported != target {
			printSyncStatus(stdout, map[string]any{"code": "release-current", "version": target})
			st.releaseReported = target
		}
		return
	case cmp < 0 && !allowDowngrade:
		// A pinned version OLDER than ours: refuse unless explicitly allowed. This
		// is terminal for this pointer (won't self-heal), so log once.
		if st.releaseReported != target {
			printSyncStatus(stdout, map[string]any{
				"code": "release_downgrade_refused", "running": running, "target": target,
			})
			st.releaseReported = target
		}
		return
	}

	// Verify the ROOT signature of the pointer against the pinned trust anchor
	// BEFORE downloading anything. A bad signature is terminal for this pointer.
	pins, err := loadTrustPins(stateDir)
	if err != nil {
		if st.releaseReported != target {
			printSyncStatus(stdout, map[string]any{
				"code": sign.CodeReleaseInvalid, "version": target, "reason": "no trust anchor: " + err.Error(),
			})
			st.releaseReported = target
		}
		return
	}
	ts := sign.TrustStore{Keys: pins.Keys, VersionFloor: pins.VersionFloor}
	if verr := sign.VerifyRelease(*ptr, "", ts, agentNow()); verr != nil {
		reason := verr.Error()
		var ve *sign.VerifyError
		if errors.As(verr, &ve) {
			reason = ve.Reason
		}
		if st.releaseReported != target {
			printSyncStatus(stdout, map[string]any{
				"code": sign.CodeReleaseInvalid, "version": target, "reason": reason, "accepted": false,
			})
			st.releaseReported = target
		}
		return
	}

	// Dry-run: the pointer is authorized and an update WOULD happen, but we do not
	// touch the binary.
	if dryRun {
		if st.releaseReported != target {
			printSyncStatus(stdout, map[string]any{
				"code": "release-would-update", "running": running, "target": target,
			})
			st.releaseReported = target
		}
		return
	}

	// Fetch + swap. Any error here is TRANSIENT-retryable (network/checksum): it is
	// reported but NOT marked terminal, so the next tick retries.
	ctx := context.Background()
	u := newReleaseUpdater()
	rel, err := u.ReleaseFor(ctx, target)
	if err != nil {
		printSyncStatus(stdout, map[string]any{"code": "release_update_failed", "version": target, "reason": err.Error()})
		return
	}
	rel.WantSHA256 = ptr.SHA256 // bind the swap to the ROOT-signed digest
	if err := u.Apply(ctx, rel); err != nil {
		printSyncStatus(stdout, map[string]any{"code": "release_update_failed", "version": target, "reason": err.Error()})
		return
	}

	// Swapped. The running process is still the OLD binary until it restarts, so
	// record updatedTo (no re-download) and report honestly. Push a report so the
	// fleet console sees the converging device.
	st.updatedTo = target
	printSyncStatus(stdout, map[string]any{
		"code": "release-updated", "from": running, "to": target, "restart_pending": true,
	})
	pushReport(server, stateDir, devID, insecure, nil, stdout, stderr)
}

// pushReport sends a consent-filtered report to the control plane (the
// post-converge fleet-console refresh), reusing the loop's transport flags. When
// reconcile carries the apply-built cr2 report it is pushed VERBATIM through the
// same consent chokepoint (pushCentralReport) so the server ingests its
// .Reconcile brief; a nil reconcile (freeze edge, post-update refresh) falls back
// to a fresh policy-path report. It is a package var so the loop tests can stub
// the network side effect.
var pushReport = func(server, stateDir, devID string, insecure bool, reconcile []byte, stdout, stderr *os.File) {
	if len(reconcile) > 0 {
		_ = pushCentralReport(server, stateDir, stateDir, devID, insecure, reconcile, stdout, stderr)
		return
	}
	reportArgs := []string{"--server", server, "--state", stateDir}
	if devID != "" {
		reportArgs = append(reportArgs, "--dev-id", devID)
	}
	if insecure {
		reportArgs = append(reportArgs, "--insecure")
	}
	_ = runAgentPush(reportArgs, stdout, stderr)
}

// freezeActive reports whether the signature-verified cached desired unit carries
// an in-window fleet freeze (DesiredState.Freeze). A nil Freeze, no cache, or a
// FreezeRef past its TTLExpiresAt is inactive — the fail-safe resume the TTL
// encodes (a bounded honor window, then normal ticks even if the field lingers).
// The enclosing DesiredState.Sig already authenticates the Freeze field, so no
// separate FreezeRef.Sig check is needed here.
func freezeActive(cached wire.DesiredState, haveCached bool, now time.Time) bool {
	return haveCached && cached.Freeze != nil && now.Before(cached.Freeze.TTLExpiresAt)
}

// noteFreezeTransition logs the freeze/resume EDGE exactly once (never per tick),
// carrying st.frozen across ticks. On entering freeze it also pushes one report so
// the fleet console sees the device go read-only immediately (skipped under
// --dry-run, which makes no network mutations). Resume just logs the lift.
func noteFreezeTransition(st *loopState, isFrozen bool, cached wire.DesiredState, dryRun bool, server, stateDir, devID string, insecure bool, stdout, stderr *os.File) {
	if isFrozen == st.frozen {
		return
	}
	st.frozen = isFrozen
	if !isFrozen {
		printSyncStatus(stdout, map[string]any{"code": "freeze-lifted", "frozen": false})
		return
	}
	fields := map[string]any{"code": "frozen-read-only", "frozen": true}
	if cached.Freeze != nil {
		fields["freeze_id"] = cached.Freeze.ID
		fields["ttl_expires_at"] = cached.Freeze.TTLExpiresAt.UTC().Format(time.RFC3339)
	}
	printSyncStatus(stdout, fields)
	if !dryRun {
		pushReport(server, stateDir, devID, insecure, nil, stdout, stderr)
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
