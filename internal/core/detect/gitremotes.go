package detect

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// gitRemoteTimeout caps a single `git remote -v` probe so detection never hangs
// the binary when git is slow, blocked, or waiting on a network remote. The cap
// is applied INSIDE GitRemotes (not left to the Sources.Run implementation) so it
// holds even under an injected fake seam (RES-13, P21).
const gitRemoteTimeout = 5 * time.Second

// GitRemotes returns the working repo's git remote URLs, deduplicated in
// first-seen order, by running `git remote -v` through the injected Sources.Run
// seam — never a raw os/exec — so it is deterministically testable with a fake
// Sources and honors a hard 5 s cap plus full ctx cancellation (RES-13, P21
// cross-platform seam). The headless sensitivity classifier consumes this to
// decide whether the current repo is on a non-sensitive allowlist.
//
// It derives a 5 s-deadline child context from ctx and passes it to Sources.Run;
// a cancellation-respecting Run (the real exec.CommandContext seam, or a
// well-behaved fake) returns promptly when ctx is cancelled or the deadline
// fires, so GitRemotes leaks no goroutine — it spawns none, and blocks only on
// the single, context-bound Run call. A Run error (git absent, not a repo,
// timeout, cancellation) is returned to the caller, which degrades to "no
// remotes / unknown" rather than crashing.
func GitRemotes(ctx context.Context, srcs Sources) ([]string, error) {
	if srcs.Run == nil {
		return nil, fmt.Errorf("detect: git remotes: no Run seam configured")
	}
	ctx, cancel := context.WithTimeout(ctx, gitRemoteTimeout)
	defer cancel()

	out, err := srcs.Run(ctx, "git", "remote", "-v")
	if err != nil {
		return nil, fmt.Errorf("detect: git remote -v: %w", err)
	}
	return parseGitRemotes(out), nil
}

// parseGitRemotes extracts the unique remote URLs from `git remote -v` output.
// Each line is `<name>\t<url> (fetch|push)`; fetch and push list the same URL, so
// results are deduplicated while preserving first-seen order. Blank and
// malformed lines (fewer than two whitespace-separated fields) are skipped, so a
// noisy or empty git returns an empty (non-nil-behaving) slice, never a panic.
func parseGitRemotes(out string) []string {
	var (
		urls []string
		seen = map[string]bool{}
	)
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue // blank line or unexpected shape → skip
		}
		url := fields[1]
		if seen[url] {
			continue
		}
		seen[url] = true
		urls = append(urls, url)
	}
	return urls
}
