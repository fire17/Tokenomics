package sandbox

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

// ImageSpec is the G13 versioned base image a sandbox case runs in.
//
// G13 — THE VERSIONED BASE IMAGE.
//
// The sandbox is only worth anything if a red result means "the rec is broken" and not
// "the machine drifted". That requires the image to be a CONSTANT: same bytes, same
// contents, every run, forever. Three rules make it one:
//
//  1. PINNED BY DIGEST, never by tag. `debian:stable-slim` is a moving target — the same
//     tag resolves to different bytes month to month, so a test that passed in July and
//     fails in September tells you nothing about your code. A sha256 digest is immutable.
//
//  2. MINIMAL BY CONTRACT: `code` (the harness whose token economics we measure) plus the
//     tokenomics binary. NOTHING else. Every extra package is a confounder — if the image
//     ships `git`, then a rec whose install silently depends on `git` passes here and
//     fails on a user's machine, and the sandbox has certified a lie. Recs must install
//     their OWN prerequisites (that is what install.Requirement is FOR), and the image is
//     the thing that proves they do.
//
//  3. NO NETWORK AT RUN TIME (the runner's job to enforce, declared here so it cannot be
//     forgotten): a rec that reaches the internet mid-test makes the run non-reproducible
//     and, worse, dependent on someone else's uptime. Installs that need to fetch declare
//     it, and the fetch happens in a controlled, logged step.
//
// This file AUTHORS the spec and renders the Dockerfile deterministically. It builds
// nothing: there is no container runtime here (ADR-E7 is fire17-gated), and the rendered
// text is provenance "authored" — written, never executed.
type ImageSpec struct {
	// Version is the image contract version. It is bumped whenever the rendered Dockerfile
	// changes at all. A verification result is only comparable to another taken on the
	// SAME image version — that is why it is carried into the plan.
	Version string `json:"version"`
	// Base is the pinned base image, digest-addressed.
	Base string `json:"base"`
	// Digest is the base's sha256. Empty is INVALID (Validate rejects it): an unpinned
	// base is a moving floor.
	Digest string `json:"digest"`
	// ClaudeCodeVersion pins the harness under test.
	ClaudeCodeVersion string `json:"claude_code_version"`
	// TokenomicsRef pins the tokenomics build placed in the image.
	TokenomicsRef string `json:"tokenomics_ref"`
	// Provenance: "authored" until something actually builds and runs it.
	Provenance string `json:"provenance"`
}

// DefaultImage is the authored G13 spec.
//
// HONESTY NOTE, deliberately loud: the Digest below is a PLACEHOLDER. It has not been
// resolved against a registry, because resolving it requires network access this package
// does not have and must not have. Validate() therefore REJECTS the placeholder — the spec
// cannot be silently used as if it were pinned. Whoever lands ADR-E7 resolves the real
// digest (`docker buildx imagetools inspect`) and replaces it; the test suite fails until
// they do, which is the point. A fake digest that looked real would be far worse than an
// obvious hole.
const placeholderDigest = "sha256:PLACEHOLDER-RESOLVE-BEFORE-FIRST-RUN"

// DefaultImage is the image every case runs in today. Its digest is a LOUD placeholder
// that Validate rejects — resolving it needs a registry this package must not touch, so
// the suite fails until ADR-E7 lands rather than pretending a fake digest is real.
func DefaultImage() ImageSpec {
	return ImageSpec{
		Version:           "1",
		Base:              "debian:stable-slim",
		Digest:            placeholderDigest,
		ClaudeCodeVersion: "pinned-at-build",
		TokenomicsRef:     "local-build",
		Provenance:        Provenance,
	}
}

// Validate is the gate before any runner may use a spec. It fails closed on an unpinned or
// placeholder digest: running the sandbox against a floating base would produce results
// that cannot be compared to each other, which is worse than no results at all, because
// they look like evidence.
func (s ImageSpec) Validate() error {
	if strings.TrimSpace(s.Version) == "" {
		return fmt.Errorf("sandbox: image version is required")
	}
	if strings.TrimSpace(s.Base) == "" {
		return fmt.Errorf("sandbox: image base is required")
	}
	if s.Digest == "" {
		return fmt.Errorf("sandbox: image %q has no digest — an unpinned base makes every result incomparable", s.Base)
	}
	if s.Digest == placeholderDigest {
		return fmt.Errorf("sandbox: image %q still carries the PLACEHOLDER digest — resolve it against the registry before the first run (ADR-E7)", s.Base)
	}
	if !strings.HasPrefix(s.Digest, "sha256:") {
		return fmt.Errorf("sandbox: image digest %q must be sha256-addressed", s.Digest)
	}
	return nil
}

// Dockerfile renders the image deterministically. Same spec, same bytes — it is data, not
// a build. Kept as a rendered artifact (rather than a checked-in Dockerfile) so the pins
// live in ONE place, are type-checked, and are covered by a determinism test; the design
// doc carries the rendered copy for humans.
func (s ImageSpec) Dockerfile() string {
	var b strings.Builder
	b.WriteString("# GENERATED by internal/core/sandbox — do not hand-edit.\n")
	b.WriteString("# P2b sandbox base image, contract version " + s.Version + ".\n")
	b.WriteString("# Provenance: " + s.Provenance + " — this file has never been built or run.\n")
	b.WriteString("#\n")
	b.WriteString("# Contents are MINIMAL BY CONTRACT: `code` + tokenomics, nothing else.\n")
	b.WriteString("# Any extra package here is a confounder — a rec that silently depends on it\n")
	b.WriteString("# would pass in the sandbox and fail on a real machine. Recs declare their own\n")
	b.WriteString("# prerequisites (install.Requirement); this image is what forces them to.\n")
	b.WriteString("FROM " + s.Base + "@" + s.Digest + "\n\n")
	b.WriteString("# A non-root user: an install that only works as root is a bug we want to SEE.\n")
	b.WriteString("RUN useradd --create-home --shell /bin/bash tester\n")
	b.WriteString("USER tester\n")
	b.WriteString("WORKDIR /home/tester\n\n")
	b.WriteString("# The harness under test.\n")
	b.WriteString("COPY --chown=tester:tester ./code /usr/local/bin/code   # claude code, pinned: " + s.ClaudeCodeVersion + "\n")
	b.WriteString("# The tool doing the measuring.\n")
	b.WriteString("COPY --chown=tester:tester ./tokenomics /usr/local/bin/tokenomics  # ref: " + s.TokenomicsRef + "\n\n")
	b.WriteString("# No ENTRYPOINT: the runner drives each case explicitly, one command at a time,\n")
	b.WriteString("# so a case's steps are exactly what the plan said they were.\n")
	b.WriteString("CMD [\"/bin/bash\"]\n")
	return b.String()
}

// Fingerprint is the image's content hash — the thing a verification is comparable
// WITHIN. Two results taken on different image fingerprints are not the same experiment,
// and a harness that pretends otherwise is manufacturing agreement.
func (s ImageSpec) Fingerprint() string {
	sum := sha256.Sum256([]byte(s.Dockerfile()))
	return hex.EncodeToString(sum[:8])
}
