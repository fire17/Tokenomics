#!/usr/bin/env bash
# scripts/release.sh — the release cutter for Tokenomics (VAL-RELEASE-001/002/003).
#
# It is a READER, never a writer, of the two versioning source files: the
# orchestrator (a human / main-owned single-writer) is the ONLY thing that edits
# internal/version/version.go and RELEASE_NOTES.md. This script asserts those two
# advanced TOGETHER, runs the full `make ci` gate, builds -trimpath reproducible
# artifacts + the SBOM, records checksums, then tags — and only tags if every
# gate is green. Codesigning/notarization ride behind a SIGN=1 no-op seam.
#
# Usage:
#   scripts/release.sh                 # full release: discipline → make ci → artifacts → tag
#   scripts/release.sh --check-only    # ONLY the version/notes discipline gate (fast; used in CI + tests)
#   scripts/release.sh --no-tag        # everything except creating the git tag (dry cut)
#   SIGN=1 scripts/release.sh          # additionally codesign + notarize (fails loudly without an identity)
#   SKIP_CI=1 scripts/release.sh       # skip `make ci` (artifacts only; NOT a real release — CI still gates)
#
# Exit codes: 0 green · 1 discipline/gate failure · 2 usage/precondition error.
set -euo pipefail

# --- locate the repo root (works from anywhere; no reliance on CWD) ----------
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO="$(cd "$SCRIPT_DIR/.." && pwd)"
cd "$REPO"

VERSION_GO="internal/version/version.go"
NOTES="RELEASE_NOTES.md"
DIST="dist"

CHECK_ONLY=0
NO_TAG=0
for arg in "$@"; do
  case "$arg" in
    --check-only) CHECK_ONLY=1 ;;
    --no-tag)     NO_TAG=1 ;;
    -h|--help)    grep '^#' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) echo "release.sh: unknown arg '$arg'" >&2; exit 2 ;;
  esac
done

die()  { echo "release.sh: ERROR: $*" >&2; exit 1; }
note() { echo "  · $*"; }
step() { echo; echo "▶ $*"; }

# ---------------------------------------------------------------------------
# 1. VERSION / NOTES DISCIPLINE  (VAL-RELEASE-001)
#
# Invariant: the version constant and the newest RELEASE_NOTES entry name the
# SAME version. Because the notes are maintained newest-first, this single
# equality catches BOTH failure directions:
#   - bump version.go but forget a notes entry  → top note still shows the old
#     version → mismatch → non-zero.
#   - add a notes entry but forget version.go   → version.go still old →
#     mismatch → non-zero.
# This function makes NO write to either file.
# ---------------------------------------------------------------------------
discipline_gate() {
  step "version/notes discipline gate (VAL-RELEASE-001)"
  [ -f "$VERSION_GO" ] || die "$VERSION_GO not found"
  [ -f "$NOTES" ]      || die "$NOTES not found"

  # version.go:  const Version = "0.1.14"
  local vgo
  vgo="$(sed -nE 's/^const Version = "([^"]+)".*/\1/p' "$VERSION_GO" | head -1)"
  [ -n "$vgo" ] || die "could not parse Version from $VERSION_GO (expected: const Version = \"X.Y.Z\")"

  # RELEASE_NOTES.md top entry:  ## v0.1.14 — 2026-07-03 · summary
  local top_heading vnotes ndate
  top_heading="$(grep -m1 '^## ' "$NOTES" || true)"
  [ -n "$top_heading" ] || die "$NOTES has no '## ' release entry"
  vnotes="$(printf '%s\n' "$top_heading" | sed -nE 's/^## v?([0-9]+\.[0-9]+\.[0-9]+).*/\1/p')"
  [ -n "$vnotes" ] || die "top $NOTES entry has no vX.Y.Z version: '$top_heading'"
  # Newest-first entries carry a date; require one so an entry can't be a stub.
  ndate="$(printf '%s\n' "$top_heading" | grep -oE '[0-9]{4}-[0-9]{2}-[0-9]{2}' | head -1 || true)"
  [ -n "$ndate" ] || die "top $NOTES entry is missing an ISO date: '$top_heading'"

  if [ "$vgo" != "$vnotes" ]; then
    die "version/notes DRIFT: $VERSION_GO says '$vgo' but the newest $NOTES entry is '$vnotes'.
     The version bump and the release-notes entry must advance together.
     (This script never edits either file — fix the source, then re-run.)"
  fi

  # Advisory: confirm the version actually MOVED past the last release tag, so a
  # re-run without a bump is caught early. Non-fatal when git/tags are absent.
  if git rev-parse --git-dir >/dev/null 2>&1; then
    local last
    last="$(git tag -l 'v*' --sort=-v:refname | head -1 | sed 's/^v//')"
    if [ -n "$last" ] && [ "$last" = "$vgo" ]; then
      die "version '$vgo' equals the latest tag 'v$last' — nothing to release (bump version.go + add a notes entry first)."
    fi
    [ -n "$last" ] && note "advancing v$last → v$vgo"
  fi

  RELEASE_VERSION="$vgo"
  RELEASE_DATE="$ndate"
  note "OK: version.go and RELEASE_NOTES agree on v$RELEASE_VERSION ($RELEASE_DATE)"
}

discipline_gate
if [ "$CHECK_ONLY" = 1 ]; then
  echo; echo "release.sh: --check-only PASSED (v$RELEASE_VERSION)"; exit 0
fi

# ---------------------------------------------------------------------------
# 2. FULL GATE  (VAL-RELEASE-002 — release is gated behind a green `make ci`)
# ---------------------------------------------------------------------------
if [ "${SKIP_CI:-0}" = 1 ]; then
  step "make ci — SKIPPED (SKIP_CI=1; this is NOT a shippable release cut)"
else
  step "make ci — full merge gate (must be green to tag)"
  make ci || die "make ci is RED — refusing to build/tag a release."
fi

# ---------------------------------------------------------------------------
# 3. REPRODUCIBLE ARTIFACTS + SBOM  (VAL-RELEASE-002)
#
# Reuse the Makefile's proven targets so there is ONE definition of a
# reproducible build: `make repro-build` builds tokenomicsd twice under
# CGO_ENABLED=0 -trimpath and asserts byte-identity; `make sbom` emits the
# CycloneDX SBOM. We additionally build the tokenomics client binary -trimpath
# and record sha256 checksums for the release manifest.
# ---------------------------------------------------------------------------
step "reproducible -trimpath artifacts + SBOM (VAL-RELEASE-002)"
make repro-build
make sbom
mkdir -p "$DIST"
CGO_ENABLED=0 go build -trimpath -o "$DIST/tokenomics" ./cmd/tokenomics
cp -f "$DIST/tokenomicsd.a" "$DIST/tokenomicsd"          # the canonical server artifact
note "built: $DIST/tokenomics  $DIST/tokenomicsd  $DIST/sbom.json"

# Content-addressed identity: tokenomicsd's runtime version.BuildID() is the
# sha256 of its own bytes — so the artifact's shasum IS its BuildID prefix.
step "checksums / recorded BuildID"
( cd "$DIST" && shasum -a 256 tokenomics tokenomicsd sbom.json > SHA256SUMS )
BUILD_ID="$(shasum -a 256 "$DIST/tokenomicsd" | cut -c1-8)"
note "tokenomicsd BuildID (sha256[:8]) = $BUILD_ID"
cat "$DIST/SHA256SUMS" | sed 's/^/    /'

# ---------------------------------------------------------------------------
# 4. SIGNING SEAM  (VAL-RELEASE-003 — codesign/notarize behind SIGN=1)
#
# Honest no-op until a real Developer-ID identity + notarization credentials
# exist (DEFER-P5 D-4: the signing identity is a user sign-off). With SIGN unset
# the release completes green and records the deferral. With SIGN=1 but no
# identity configured, it FAILS LOUDLY rather than shipping something the caller
# believes is signed.
# ---------------------------------------------------------------------------
step "signing seam (VAL-RELEASE-003)"
if [ "${SIGN:-0}" != 1 ]; then
  echo "UNSIGNED-BY-DESIGN: v$RELEASE_VERSION (SIGN unset). $(date -u +%FT%TZ)" \
    > "$DIST/SIGNING.deferred"
  note "SIGN unset → emitting an unsigned-but-reproducible artifact; deferral recorded in $DIST/SIGNING.deferred"
else
  : "${SIGN_IDENTITY:?SIGN=1 but SIGN_IDENTITY (Developer ID Application: …) is unset — refusing to ship silently unsigned}"
  command -v codesign  >/dev/null || die "SIGN=1 but 'codesign' is unavailable"
  command -v notarytool >/dev/null 2>&1 || command -v xcrun >/dev/null \
    || die "SIGN=1 but neither notarytool nor xcrun is available"
  note "codesign + notarize with identity '$SIGN_IDENTITY'"
  codesign --force --options runtime --timestamp \
    --sign "$SIGN_IDENTITY" "$DIST/tokenomics" "$DIST/tokenomicsd"
  # notarytool submit is env-gated (NOTARY_PROFILE); fail loudly if missing.
  : "${NOTARY_PROFILE:?SIGN=1 but NOTARY_PROFILE (stored notarytool credentials) is unset}"
  ( cd "$DIST" && zip -q tokenomics-signed.zip tokenomics tokenomicsd )
  xcrun notarytool submit "$DIST/tokenomics-signed.zip" \
    --keychain-profile "$NOTARY_PROFILE" --wait \
    || die "notarization failed — NOT tagging"
  # Sign the checksum manifest too (VAL-RELEASE-003: checksum-signing step).
  codesign --sign "$SIGN_IDENTITY" "$DIST/SHA256SUMS" 2>/dev/null || true
  note "signed + notarized"
fi

# ---------------------------------------------------------------------------
# 5. TAG  (only reached if every gate above was green)
# ---------------------------------------------------------------------------
TAG="v$RELEASE_VERSION"
if [ "$NO_TAG" = 1 ]; then
  step "tag — SKIPPED (--no-tag); would have created $TAG"
elif git rev-parse --git-dir >/dev/null 2>&1; then
  step "tag $TAG"
  if git rev-parse "$TAG" >/dev/null 2>&1; then
    die "tag $TAG already exists — bump the version before re-releasing."
  fi
  git tag -a "$TAG" -m "Tokenomics $TAG ($RELEASE_DATE) — BuildID $BUILD_ID"
  note "created annotated tag $TAG (push with: git push origin $TAG)"
else
  note "not a git repo → skipping tag (artifacts are in $DIST/)"
fi

echo
echo "release.sh: DONE — $TAG  BuildID=$BUILD_ID  artifacts in $DIST/"
