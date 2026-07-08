package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"tokenomics/internal/selfupdate"
)

// newUpdater is the seam the update tests replace with an httptest-backed updater
// (no live network in tests). Production resolves from the public GitHub releases
// channel using the running version.
var newUpdater = func() selfupdate.Updater { return selfupdate.NewGitHubUpdater(version) }

// runUpdate implements `tokenomics update`: check the public GitHub releases channel
// for a newer build and (with --apply) download, checksum-verify, and atomically
// swap the running binary. Default is check-only — it prints the result and never
// mutates. It is headless by construction (never prompts) and exits 0 on success,
// 1 on a real error (transport, checksum mismatch, swap failure), 2 on a bad flag.
func runUpdate(args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("tokenomics update", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		asJSON bool
		apply  bool
	)
	fs.BoolVar(&asJSON, "json", false, "emit the result as JSON")
	fs.BoolVar(&apply, "apply", false, "download and install the update (default: check only)")
	fs.Usage = func() {
		fmt.Fprintf(stderr, `tokenomics update — check for and install a newer release (headless)

Usage:
  tokenomics update [--json]           check the GitHub releases channel; print only
  tokenomics update --apply [--json]   download, verify sha256, and swap the binary

Resolves the latest release from github.com/fire17/Tokenomics for this OS/arch,
compares it against the running version (never downgrades), and — with --apply —
verifies the archive checksum BEFORE atomically replacing the running binary.
Safe in a pipe / non-TTY; exits 0 on success, 1 on error.
`)
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}

	ctx := context.Background()
	u := newUpdater()
	rel, err := u.Check(ctx)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics: update check: %v\n", err)
		return 1
	}

	available := rel != nil
	latest := version
	if available {
		latest = rel.Version
	}

	// Check-only (default): report and stop.
	if !apply {
		if asJSON {
			return emitUpdateJSON(stdout, stderr, map[string]any{
				"current":          version,
				"latest":           latest,
				"update_available": available,
			})
		}
		if available {
			fmt.Fprintf(stdout, "update available: %s → %s (run `tokenomics update --apply`)\n", version, latest)
		} else {
			fmt.Fprintf(stdout, "up to date: %s\n", version)
		}
		return 0
	}

	// --apply with nothing newer is a no-op success.
	if !available {
		if asJSON {
			return emitUpdateJSON(stdout, stderr, map[string]any{
				"current": version, "latest": latest, "update_available": false, "applied": false,
			})
		}
		fmt.Fprintf(stdout, "up to date: %s\n", version)
		return 0
	}

	if err := u.Apply(ctx, rel); err != nil {
		fmt.Fprintf(stderr, "tokenomics: update apply: %v\n", err)
		return 1
	}
	if asJSON {
		return emitUpdateJSON(stdout, stderr, map[string]any{
			"current": version, "latest": latest, "update_available": true, "applied": true,
		})
	}
	fmt.Fprintf(stdout, "updated: %s → %s (restart to run the new binary)\n", version, latest)
	return 0
}

func emitUpdateJSON(stdout, stderr *os.File, payload map[string]any) int {
	data, err := json.Marshal(payload)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics: encode: %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, string(data))
	return 0
}
