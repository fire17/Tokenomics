#!/usr/bin/env bash
# VAL-LINT-004 write-primitive grep pre-filter (VAL-SAFETY-001, P9).
#
# Fails if any non-test product file OUTSIDE internal/core/safeio calls a filesystem
# write primitive, so every write is funneled through the escape-guarded safeio
# (safeio.ConfigPath / WriteConfigFileAtomic). This is the FAST pre-filter; gosec
# (G302/G306) in `make lint` is the authoritative belt for loose-perm writes.
#
# Ratchet: the ALLOWLIST below is the set of files that currently write directly —
# the pre-safeio-migrate core sites (cache, msg) plus by-design persistence in the
# enterprise server plane / dev tooling. A write primitive in ANY other product file
# (or a brand-new file) turns the gate red. As safeio-migrate lands, entries leave the
# allowlist — never add one without a reason.
set -euo pipefail

cd "$(git rev-parse --show-toplevel 2>/dev/null || echo .)"

PATTERN='\b(os\.(WriteFile|Create|OpenFile|Mkdir|MkdirAll|Rename|Remove|RemoveAll)|ioutil\.WriteFile)\b'

# Allowlisted files (exact repo-relative paths). Keep sorted; annotate the WHY.
ALLOW_RE='^(cmd/sbom/main\.go|cmd/tokenomics/agent_sync\.go|cmd/tokenomics/apply_exec\.go|cmd/tokenomicsd/apigen\.go|cmd/tokenomicsd/web\.go|cmd/tokenomicsd/web2\.go|internal/consent/consent\.go|internal/core/cache/cache\.go|internal/core/msg/store\.go|internal/enroll/enroll\.go|internal/enroll/keystore\.go|internal/selfupdate/selfupdate\.go|internal/store/admin\.go|internal/store/persist\.go)$'
#   cmd/sbom, cmd/tokenomicsd/{apigen,web,web2} : build/dev tooling + generated-artifact + SPA static writes (by design;
#                                                 web2.go is the v2 esbuild driver — //go:build ignore, same class as web.go)
#   cmd/tokenomics/agent_sync                   : agent-mode local sync (safeio-migrate candidate)
#   cmd/tokenomics/apply_exec                   : flock lock-file handle at safeio.ConfigPath("apply.lock") — needs an
#                                                 open FD for syscall.Flock, which safeio's atomic-write API can't give
#   internal/consent, internal/enroll/*         : enterprise enrollment keystore/consent persistence (by design)
#   internal/selfupdate                         : self-update atomic binary swap (tmp cleanup + rename onto the exe
#                                                 path) — target is the executable, not config; safeio out of scope
#   internal/store/admin                        : admin store JSON persistence (by design, not harness data) — the
#                                                 former internal/server/adminstore.go entry, relocated with the
#                                                 AdminStore (SEAM-STORE relayering, VAL-SEAM-STORE-001)
#   internal/store/persist                       : durable fleet-store snapshot (SEAM-STORE, atomic temp+rename; server state, not harness data)
#   internal/core/cache, internal/core/msg/store: pre-safeio-migrate core persistence (§8 backlog)

hits=$(grep -rlE "$PATTERN" --include='*.go' cmd internal 2>/dev/null \
  | grep -vE '_test\.go|/safeio/|/testutil/|(^|/)\.deify/' \
  | sort -u || true)

violations=$(printf '%s\n' "$hits" | grep -vE "$ALLOW_RE" | grep -v '^$' || true)

if [ -n "$violations" ]; then
	echo "write-primitive-guard: FAIL — filesystem write primitive outside internal/core/safeio:" >&2
	printf '%s\n' "$violations" | while IFS= read -r f; do
		[ -n "$f" ] && grep -nE "$PATTERN" "$f" | sed "s|^|  $f:|" >&2
	done
	echo "  → route the write through internal/core/safeio (VAL-SAFETY-001/VAL-LINT-004)," >&2
	echo "    or, if legitimate server/dev persistence, add the file to ALLOW_RE with a reason." >&2
	exit 1
fi

allow_n=$(printf '%s\n' "$hits" | grep -cE "$ALLOW_RE" || true)
echo "write-primitive-guard: clean — no unsanctioned write primitives outside safeio (${allow_n} allowlisted by-design/pre-migrate sites)"
