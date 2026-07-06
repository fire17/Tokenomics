#!/usr/bin/env bash
# vuln-demo.sh — SEC-011 demonstration: prove the govulncheck supply-chain gate
# distinguishes a clean module (exit 0) from a deliberately-vulnerable one
# (exit non-zero) on a REACHABLE call path (P22, VAL-SEC-011).
#
# This is a DEMONSTRATION, not a merge gate: it fetches an old, known-vulnerable
# dependency over the network, so it is intentionally NOT part of `make ci`
# (whose govulncheck target runs against the real, clean module). Run it with
# `make vuln-demo` or directly.
#
# Half 1 (clean pass): `govulncheck ./...` over the real module exits 0.
# Half 2 (vulnerable fail): a throwaway module pinning golang.org/x/text v0.3.0
#   with a reachable call into the vulnerable language.ParseAcceptLanguage symbol
#   (GO-2021-0113, out-of-bounds read; fixed in v0.3.7) makes the gate exit 3.
set -u

GOVULNCHECK="${GOVULNCHECK:-go run golang.org/x/vuln/cmd/govulncheck@latest}"
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

pass=0
fail=0
note() { printf '%s\n' "$*"; }

# ---- Half 1: the real module is clean ---------------------------------------
note "=== [1/2] govulncheck on the real module (expect: clean, exit 0) ==="
( cd "$REPO_ROOT" && $GOVULNCHECK ./... )
clean_exit=$?
if [ "$clean_exit" -eq 0 ]; then
  note "PASS: real module is clean (exit 0)"
  pass=$((pass + 1))
else
  note "FAIL: real module reported vulnerabilities (exit $clean_exit) — the tree is not clean"
  fail=$((fail + 1))
fi

# ---- Half 2: a deliberately-vulnerable module fails --------------------------
note ""
note "=== [2/2] govulncheck on a deliberately-vulnerable module (expect: exit non-zero) ==="
DEMO="$(mktemp -d)"
trap 'rm -rf "$DEMO"' EXIT
cat > "$DEMO/go.mod" <<'EOF'
module vulndemo

go 1.26.1

require golang.org/x/text v0.3.0
EOF
cat > "$DEMO/main.go" <<'EOF'
package main

import "golang.org/x/text/language"

// Reachable call into the vulnerable symbol so govulncheck's reachability
// analysis flags GO-2021-0113 (out-of-bounds read in x/text/language, v<0.3.7).
func main() {
	_, _, _ = language.ParseAcceptLanguage("en-US,en;q=0.9")
}
EOF
( cd "$DEMO" && GOFLAGS=-mod=mod go mod tidy >/dev/null 2>&1 && $GOVULNCHECK ./... )
vuln_exit=$?
if [ "$vuln_exit" -ne 0 ]; then
  note "PASS: vulnerable dependency made the gate exit non-zero (exit $vuln_exit)"
  pass=$((pass + 1))
else
  note "FAIL: the gate passed a known-vulnerable, reachable dependency (exit 0)"
  fail=$((fail + 1))
fi

note ""
note "=== vuln-demo: $pass passed, $fail failed ==="
[ "$fail" -eq 0 ]
