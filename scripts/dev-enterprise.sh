#!/usr/bin/env bash
# dev-enterprise.sh — run the Tokenomics ENTERPRISE server (tokenomicsd) + embedded
# admin SPA locally with HOT-RELOAD, so you can use enterprise features AS they land
# (while Zenith keeps building them) instead of waiting for a final polished drop.
#
#   scripts/dev-enterprise.sh
#   then open the printed https URL (self-signed TLS → accept the browser warning).
#
# It is a DEV convenience only — NOT part of the product build, and it edits nothing.
# On each quiet moment it rebuilds the SPA (esbuild via `go generate`) + the server,
# restarts it, and (macOS) pops a "what's new" notification listing any API routes
# that just appeared. A failing build (e.g. caught mid-write by a Zenith worker) is
# non-fatal: the last good server keeps running and it retries on the next change.
set -uo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO" || exit 1

ADDR="${TOK_ADDR:-127.0.0.1:8443}"
URL="https://${ADDR}"
# Sandboxed sessions can't write /tmp or the default mktemp dir — honor $TMPDIR.
LOGDIR="${TMPDIR:-/tmp}"
BINDIR="$(mktemp -d "${LOGDIR%/}/tok-dev.XXXXXX")"; BIN="$BINDIR/tokenomicsd"
MARKER="$BINDIR/.built"
# Persistent stores so your Owner identity + messages survive hot-reloads/restarts.
ADMIN_DB="${TMPDIR:-/tmp}/tokenomics-dev-admin.json"
MSG_DB="${TMPDIR:-/tmp}/tokenomics-dev-messages.db"
# Trusted dev TLS (no browser warning): if mkcert-minted certs exist (see README —
# `mkcert -install && mkcert -cert-file … 127.0.0.1 localhost ::1`), serve with them;
# otherwise fall back to the ephemeral self-signed cert + browser warning.
CERTDIR="${XDG_CONFIG_HOME:-$HOME/.config}/tokenomics/dev-certs"
TLS_ARGS=()
if [ -f "$CERTDIR/dev-cert.pem" ] && [ -f "$CERTDIR/dev-key.pem" ]; then
  TLS_ARGS=(--tls-cert "$CERTDIR/dev-cert.pem" --tls-key "$CERTDIR/dev-key.pem")
fi
WATCH_DIRS=(web/src web2/src internal/server cmd/tokenomicsd internal/store internal/core/msg internal/wire)
NAMES=(-name '*.go' -o -name '*.tsx' -o -name '*.ts' -o -name '*.css' -o -name '*.html')
SRV_PID=""
PROBE_PREV=""

notify() { osascript -e "display notification \"$2\" with title \"$1\"" >/dev/null 2>&1 || true; }

newest_mtime() { # epoch mtime of the most-recently-touched watched source file
  find "${WATCH_DIRS[@]}" -type f \( "${NAMES[@]}" \) -print0 2>/dev/null \
    | xargs -0 stat -f '%m' 2>/dev/null | sort -rn | head -1
}

build() {
  echo "▶ $(date +%H:%M:%S) building SPA (esbuild) + server…"
  if ! go generate ./cmd/tokenomicsd/ >"$LOGDIR/tok-gen.log" 2>&1; then
    echo "✗ SPA generate failed (likely a mid-write race) — keeping last good server:"; tail -6 "$LOGDIR/tok-gen.log"; return 1
  fi
  if ! go build -o "$BIN" ./cmd/tokenomicsd >"$LOGDIR/tok-build.log" 2>&1; then
    echo "✗ server build failed — keeping last good server:"; tail -6 "$LOGDIR/tok-build.log"; return 1
  fi
  touch "$MARKER"; return 0
}

start() {
  [ -n "$SRV_PID" ] && kill "$SRV_PID" 2>/dev/null
  # Make the dev-SSO identity (admin@corp.test) an OWNER so you can use the whole
  # console — a fresh SSO user is only a Viewer. Idempotent (refuses if already set).
  "$BIN" --admin-db "$ADMIN_DB" --bootstrap-owner admin@corp.test >/dev/null 2>&1 || true
  # NO --dev-auth: it forces the X-Dev header seam so the server IGNORES the SSO
  # session cookie → /v1/me 401 → the login page just refreshes. --dev-sso alone
  # makes the cookie-session OIDC login authoritative.
  "$BIN" --addr "$ADDR" --dev-sso --dev-events --seed-devs 30 --admin-db "$ADMIN_DB" --messages-db "$MSG_DB" ${TLS_ARGS[@]+"${TLS_ARGS[@]}"} >"$LOGDIR/tok-server.log" 2>&1 &
  SRV_PID=$!
  sleep 2
  if ! kill -0 "$SRV_PID" 2>/dev/null; then
    echo "✗ server exited on start — see "$LOGDIR/tok-server.log":"; tail -8 "$LOGDIR/tok-server.log"; return 1
  fi
  # "What's new" signal: the SPA bundle is content-hashed (main-<HASH>.js/css in the
  # public index), so its name changes exactly when the SPA is rebuilt with new code —
  # an auth-free, meaningful "something shipped" trigger (openapi.json is auth-gated).
  local sig; sig="$(curl -sk "$URL/" 2>/dev/null | grep -oE 'main-[A-Za-z0-9]+\.(js|css)' | sort -u)"
  if [ -n "$PROBE_PREV" ] && [ "$sig" != "$PROBE_PREV" ]; then
    echo "🆕 $(date +%H:%M:%S) reloaded — SPA bundle changed: $(printf '%s\n' "$sig" | tr '\n' ' ')"
    notify "Tokenomics enterprise — what's new" "SPA rebuilt with new code. Refresh $URL"
  else
    echo "✓ $(date +%H:%M:%S) server up at $URL  (dev-sso cookie login · Owner=admin@corp.test · seeded fleet)"
    notify "Tokenomics enterprise running" "$URL — open in a browser, accept the TLS warning"
  fi
  PROBE_PREV="$sig"
}

trap 'echo; echo "stopping dev server"; kill "$SRV_PID" 2>/dev/null; exit 0' INT TERM

echo "════════════════════════════════════════════════════════════════"
echo "  Tokenomics ENTERPRISE — hot-reloading dev server"
if [ ${#TLS_ARGS[@]} -gt 0 ]; then
  echo "  URL:  $URL   (mkcert dev CA — TRUSTED, no browser warning)"
else
  echo "  URL:  $URL   (self-signed TLS → accept the browser warning)"
fi
echo "  auth: --dev-sso (in-process OIDC login; --dev-auth deliberately OFF)"
echo "  Rebuilds automatically as Zenith lands features. Ctrl-C to stop."
echo "════════════════════════════════════════════════════════════════"

# Initial build: retry a few times to ride past a transient mid-write from Zenith.
for attempt in 1 2 3 4 5; do
  if build; then start && break; fi
  echo "  (initial build attempt $attempt failed; retrying in 6s — Zenith may be writing)"; sleep 6
done
[ -n "$SRV_PID" ] || echo "  initial build still failing; will keep retrying on file changes."

# Debounced poll loop (no fswatch on this box): rebuild once the newest source mtime
# stops advancing (quiet) AND is newer than the last successful build.
prev_newest=0
while true; do
  sleep 2
  cur_newest="$(newest_mtime)"; cur_newest="${cur_newest:-0}"
  built="$(stat -f '%m' "$MARKER" 2>/dev/null || echo 0)"
  if [ "$cur_newest" -gt "$built" ] && [ "$cur_newest" = "$prev_newest" ]; then
    build && start
  fi
  prev_newest="$cur_newest"
done
