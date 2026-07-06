# Tokenomics quality gates (T2-quality DESIGN §1/§11). One source of truth for the
# local pre-push hook, GitHub Actions, and the Zenith validator lanes — every gate
# is a `make` target that emits a specifically-named evidence artifact.
#
# Bash + pipefail so a failing command in a `| tee` pipeline still fails the gate.
SHELL := /bin/bash
.SHELLFLAGS := -o pipefail -c

GO ?= go
COVERCHECK := $(GO) run ./internal/core/testutil/covercheck
BENCHCHECK := $(GO) run ./internal/core/testutil/benchcheck
QUARANTINE := $(GO) run ./internal/core/testutil/quarantine

.PHONY: all build install vet lint test race cover-check coverage-baseline bench-check leak test-pty test-pty-load quarantine fuzz-smoke ci help \
        govulncheck vuln gosec vuln-demo dep-allowlist dep-allowlist-update sbom repro repro-build sweep-check hooks security golden golden-update spa-gates man man-check release release-check

GOVULNCHECK ?= $(GO) run golang.org/x/vuln/cmd/govulncheck@latest
GOSEC ?= $(GO) run github.com/securego/gosec/v2/cmd/gosec@latest
# golangci-lint is pinned (build-time only, ADR-Q12). `go run` fetches+caches it, so
# the lint gate needs no separate install step in CI or the pre-push hook.
GOLANGCILINT ?= $(GO) run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.12.2
DIST ?= dist

# Per-target duration for the fuzz smoke gate. `go test -fuzz` matches exactly ONE
# target per package, so fuzz-smoke invokes it once per (package, target).
FUZZTIME ?= 30s

help:
	@echo "Tokenomics:"
	@echo "  make build          - build the CLI into ./dist/tokenomics"
	@echo "  make install        - install 'tokenomics' onto your PATH (runs from ANY dir; config in ~/.config/tokenomics)"
	@echo "Quality gates:"
	@echo "  make vet            - go vet ./..."
	@echo "  make lint           - VAL-LINT-001..003: curated golangci-lint policy -> lint.log"
	@echo "  make test           - default (binary-free) test lane: go test ./..."
	@echo "  make race           - VAL-TEST-006: go test -race ./... -> race.log"
	@echo "  make cover-check    - VAL-TEST-001/002: two-tier floors + ratchet -> cover-report.txt"
	@echo "  make bench-check    - VAL-TEST-009/010: Phase-1 perf budgets -> bench.txt"
	@echo "  make leak           - VAL-TEST-007: goroutine/fd net-delta==0 -> leak.txt"
	@echo "  make test-pty       - VAL-TEST-011/012: real-binary PTY suite (serial) -> pty.log"
	@echo "  make test-pty-load  - VAL-TEST-014: nightly under-load deflake -> pty-load.log"
	@echo "  make quarantine     - VAL-TEST-013: flake-quarantine -count=20 gate"
	@echo "  make fuzz-smoke     - VAL-FUZZ-001..010: each fuzz target $(FUZZTIME), 0 crashers -> fuzz-smoke.log"
	@echo "  make govulncheck    - VAL-SEC-011: fail on a known-vulnerable reachable dep"
	@echo "  make gosec          - static security scan (G402 TLS-verification live; triaged excludes)"
	@echo "  make vuln-demo      - VAL-SEC-011 DEMONSTRATION: clean=0 vs vulnerable=non-zero (network)"
	@echo "  make security       - VAL-SEC-011..014: supply-chain + build gates"
	@echo "  make golden         - VAL-GOLDEN-001..012: byte-compare every JSON/wire contract golden -> golden.evidence.txt"
	@echo "  make golden-update  - regenerate every golden (UPDATE_GOLDEN=1) after a DELIBERATE, versioned shape change"
	@echo "  make vuln           - VAL-LINT-008: govulncheck ./... -> vuln.log"
	@echo "  make repro          - VAL-LINT-009: two -trimpath CLI builds, BuildID must match -> repro.log"
	@echo "  make sweep-check    - VAL-SWEEP-002 (stub): no junk build artifacts tracked (P11)"
	@echo "  make hooks          - VAL-LINT-007: install scripts/hooks/pre-push (runs 'make ci')"
	@echo "  make ci             - VAL-LINT-005: canonical ordered merge gate (see the 'ci' target)"

# ---- User-facing build / install ------------------------------------------------
# Portable by construction: config + data live under $XDG_CONFIG_HOME/tokenomics
# (default ~/.config/tokenomics), never a working-directory ".tokenomics", so an
# installed binary runs from ANY directory (VAL-DOCS / agent-control usability).
BIN ?= tokenomics
INSTALL_DIR := $(shell $(GO) env GOBIN)
ifeq ($(strip $(INSTALL_DIR)),)
INSTALL_DIR := $(shell $(GO) env GOPATH)/bin
endif

build:
	@mkdir -p $(DIST)
	$(GO) build -o $(DIST)/$(BIN) ./cmd/tokenomics
	@echo "built $(DIST)/$(BIN)"

install:
	$(GO) install ./cmd/tokenomics
	@echo "installed '$(BIN)' -> $(INSTALL_DIR)"
	@echo "add $(INSTALL_DIR) to your PATH if it isn't already, then run 'tokenomics' from anywhere."
	@echo "config/data live in \$$XDG_CONFIG_HOME/tokenomics (default ~/.config/tokenomics), independent of the working directory."

vet:
	$(GO) vet ./...

# VAL-LINT-001..004: the lint gate — a fast write-primitive grep pre-filter (VAL-LINT-004)
# followed by the curated golangci-lint policy (.golangci.yml, ADR-Q12). Build-time only,
# red on ANY finding. depguard (VAL-LINT-002) forbids Charm/tui/banner imports in
# internal/core/**; forbidigo (VAL-LINT-003) bans fmt.Print* there; gosec G302/G306 is the
# write-permission belt behind the grep pre-filter (VAL-LINT-004). The standalone
# `make gosec` is retained for its triaged-exclude report. Explicit `set -o pipefail` so a
# finding fails the gate even where GNU make 3.81 drops the global .SHELLFLAGS.
lint:
	@set -o pipefail; echo "=== write-primitive guard (VAL-LINT-004 grep pre-filter) ===" | tee lint.log; \
	 bash scripts/write-primitive-guard.sh 2>&1 | tee -a lint.log
	@set -o pipefail; echo "=== golangci-lint run ===" | tee -a lint.log; \
	 $(GOLANGCILINT) run ./... 2>&1 | tee -a lint.log

# Default test lane: binary-free (the //go:build pty real-binary suite is excluded),
# so it never builds/executes the CLI or reads live ~/.claude/~/.codex (VAL-TEST-012).
test:
	$(GO) test ./...

# VAL-TEST-006: -race green on every merge; data.mapFilesParallel is the primary race target.
race:
	@set -o pipefail; $(GO) test -race ./... 2>&1 | tee race.log

# VAL-TEST-001/002: per-package Tier-1 floors + no-regression ratchet. The ratchet
# base is max(origin/main-measured, coverage-baseline.txt). The committed baseline
# is the safety net: when origin/main fails to build (the enterprise spine isn't on
# it), the gate enforces the baseline floor instead of trivially passing at base 0.0.
cover-check:
	$(COVERCHECK)

# make coverage-baseline — regenerate coverage-baseline.txt from the CURRENT tree.
# Run after a DELIBERATE coverage change and commit the result; the ratchet only
# ever ratchets UP from this floor.
coverage-baseline:
	$(GO) run ./internal/core/testutil/covercheck -writebaseline

# VAL-TEST-009/010: measure Phase-1 budgets, fail on >10% regression; Phase-3 are skip stubs.
bench-check:
	$(BENCHCHECK)

# spa-gates runs the admin-SPA CI gates as a NAMED, visible step (they also run
# under `test`): VAL-SPA-002 gzip bundle-size cap (<=50KB initial critical path),
# VAL-SPA-003 warm-cache 304/ETag proxy, VAL-SPA-004 code-split (>1 chunk; HTML
# links only the entry), VAL-SPA-006 api.gen.ts golden (== generator(snapshot)),
# VAL-SPA-007 openapi.snapshot drift vs the live doc, VAL-SPA-014 mid-session 403
# role refresh. Measures the COMMITTED embedded bundle — regenerate with
# `go generate ./cmd/tokenomicsd/` after a deliberate SPA change.
spa-gates:
	$(GO) test ./cmd/tokenomicsd/ -run 'TestSPABundle|TestSPAWarmCache|TestSPACodeSplit|TestAPIGen_MatchesGenerator|TestOpenAPISnapshot|TestSPASession403'

# VAL-DOCS-001: man/tokenomics.1 is generated from the SAME flag registry the CLI
# parses (cmd/tokenomics/mangen.go, hidden `__gen-man` verb), so it can never drift
# from `tokenomics --help`. `make man` writes the page; `make man-check` regenerates
# and diffs (ignoring only the cosmetic .TH date), so a stale flag/command set fails.
man:
	@mkdir -p man
	$(GO) run ./cmd/tokenomics __gen-man > man/tokenomics.1
	@echo "wrote man/tokenomics.1"

man-check:
	@set -o pipefail; tmp=$$(mktemp); $(GO) run ./cmd/tokenomics __gen-man > $$tmp; \
	 norm() { sed -E 's/^(\.TH TOKENOMICS 1 )"[0-9-]+"/\1"DATE"/'; }; \
	 if ! diff -u <(norm < man/tokenomics.1) <(norm < $$tmp); then \
	   echo "man-check: man/tokenomics.1 is STALE vs the flag registry — run 'make man'"; rm -f $$tmp; exit 1; fi; \
	 rm -f $$tmp; echo "man-check: man/tokenomics.1 in sync with the flag registry"

# VAL-RELEASE-001/002/003: scripts/release.sh is the release cutter — a READER of
# internal/version/version.go + RELEASE_NOTES.md (it NEVER edits them; the main-owned
# single-writer does). `release-check` is the fast discipline gate (asserts the version
# constant and the newest RELEASE_NOTES entry advanced together; exits nonzero on drift).
# The full `release` cut additionally runs `make ci`, builds reproducible -trimpath
# artifacts + SBOM, records checksums, and creates (never pushes) the annotated tag.
# The discipline invariant is also enforced in CI via relnotes_version_test.go, so it
# rides `make ci` through `test` without touching the VAL-LINT-005 canonical ci line.
release-check:
	scripts/release.sh --check-only

release:
	scripts/release.sh

# VAL-TEST-007: net goroutine/fd delta == 0 after engine.Assemble + a CLI run.
leak:
	@set -o pipefail; $(GO) test -tags leak -run '^TestLeak' -count=1 ./cmd/tokenomics 2>&1 | tee leak.txt

# VAL-TEST-011/012: the //go:build pty real-binary suite, env-pinned + --dev=false,
# serialized (-p 1 -parallel 1). No blind -count retries — determinism is the fix.
test-pty:
	@set -o pipefail; $(GO) test -tags pty -p 1 -parallel 1 ./cmd/tokenomics 2>&1 | tee pty.log

# VAL-TEST-014: nightly under-load deflake of the quarantined PTY suite (-count=400
# under an N=GOMAXPROCS CPU stressor). Reports loaded-vs-unloaded failure counts.
test-pty-load:
	@set -o pipefail; $(QUARANTINE) -load 2>&1 | tee pty-load.log

# VAL-TEST-013: every quarantined test runs -count=20; red on any single failure.
quarantine:
	$(QUARANTINE)

# VAL-FUZZ-001..012: bounded hostile-input fuzzing. Each fuzz target runs for
# FUZZTIME (default 30s) against its seed corpus + generated mutations; any
# crasher fails the gate. -run='^$$' skips the package's ordinary tests so only
# the fuzz engine runs. Targets: the JSONL parsers (Codex/Claude incl. the
# >16MB-line drain class), policy YAML (alias-bomb-bounded), economics config,
# the snapshot round-trip, the wire envelope decoders, the message-body decoder
# (256KB cap), the share-unpack decoder, the harness `--version` parser
# (detect.ParseVersion), and the SSE frame decoder (wire.DecodeSSEFrame).
# The whole gate is ONE bash invocation with an explicit `set -o pipefail` and a
# `|| exit 1` after each pipe, so a crasher fails the target regardless of the
# make version (GNU make 3.81 — macOS's default — silently ignores the global
# .SHELLFLAGS pipefail, which would otherwise let `| tee` mask a failure).
fuzz-smoke:
	@set -o pipefail; rm -f fuzz-smoke.log; \
	for spec in \
	  "FuzzParseCodex ./internal/core/data" \
	  "FuzzParseClaude ./internal/core/data" \
	  "FuzzPolicyParse ./internal/core/policy" \
	  "FuzzConfigParse ./internal/core/config" \
	  "FuzzSnapshotRoundTrip ./internal/core/snapshot" \
	  "FuzzWire ./internal/wire" \
	  "FuzzMessageBody ./internal/core/msg" \
	  "FuzzUnpackShare ./internal/core/social" \
	  "FuzzParseVersion ./internal/core/detect" \
	  "FuzzDecodeSSEFrame ./internal/wire"; do \
	    set -- $$spec; name=$$1; pkg=$$2; \
	    echo "=== fuzz $$name ($$pkg) $(FUZZTIME) ===" | tee -a fuzz-smoke.log; \
	    $(GO) test -run='^$$' -fuzz="^$$name$$" -fuzztime=$(FUZZTIME) $$pkg 2>&1 | tee -a fuzz-smoke.log || exit 1; \
	  done; \
	echo "fuzz-smoke: 0 crashers across all fuzz targets"

# ---- Golden JSON/wire contract gate (VAL-GOLDEN-001..012) -------------------

# Every JSON/wire contract golden is byte-compared through the ONE helper
# tokenomics/internal/core/testutil/goldentest (VAL-GOLDEN-001). Each golden test
# function name contains "Golden", so a single -run selector runs the whole set
# across the owning packages: snapshot/engine (Snapshot.JSON RES-9),
# wire (ReportFields allowlist + wire.Message≡msg.Message parity),
# policy/applyplan (cr2 CentralReport + redaction denylist), config/economics
# (date-aware CostUSD), engine (FleetDelta absolute-vs-ratio), msg (suggestion),
# cmd/tokenomics (exit-code ladder), and server (FriendControl decode parity).
GOLDEN_PKGS ?= ./internal/core/snapshot/... ./internal/core/engine/... ./internal/wire/... \
               ./internal/core/policy/... ./internal/core/applyplan/... ./internal/core/msg/... \
               ./internal/core/config/... ./internal/core/economics/... ./internal/core/testutil/goldentest/... \
               ./cmd/tokenomics/... ./internal/server/...
GOLDEN_RUN  ?= Golden

# make golden — the compare gate. Fails on any golden byte-mismatch; emits
# golden.evidence.txt. Run after any change that touches a serialized contract.
golden:
	@echo "=== golden byte-compare ($(GOLDEN_RUN)) ===" | tee golden.evidence.txt
	@set -o pipefail; $(GO) test -count=1 -run '$(GOLDEN_RUN)' $(GOLDEN_PKGS) 2>&1 | tee -a golden.evidence.txt
	@echo "golden: all JSON/wire contract goldens byte-clean" | tee -a golden.evidence.txt

# make golden-update — DELIBERATE regeneration after a versioned shape change.
# Rewrites every golden via the shared UPDATE_GOLDEN switch, then a plain
# `make golden` must compare clean.
golden-update:
	UPDATE_GOLDEN=1 $(GO) test -count=1 -run '$(GOLDEN_RUN)' $(GOLDEN_PKGS)
	@echo "golden-update: regenerated. Now run 'make golden' to confirm a clean compare."

# ---- Supply-chain / build security gates (§8, P22, VAL-SEC-011..014) --------

# govulncheck fails the build on a known-vulnerable, REACHABLE dependency or
# stdlib call path (VAL-SEC-011). Reachability-scoped so unreachable advisories
# don't red the gate; a genuinely reachable vuln (or a pinned-vulnerable dep in
# the demo) exits non-zero.
govulncheck:
	@echo "=== govulncheck ./... ==="
	$(GOVULNCHECK) ./...

# VAL-LINT-008: `make vuln` is the canonical CVE gate folded into `make ci` (so a
# vulnerable dep cannot be green locally then red on CI). It wraps the same scanner as
# the standalone `make govulncheck`; emits vuln.log.
vuln:
	@set -o pipefail; echo "=== govulncheck ./... ===" | tee vuln.log; \
	 $(GOVULNCHECK) ./... 2>&1 | tee -a vuln.log

# VAL-LINT-009: `make repro` builds the CLI twice with -trimpath and asserts the two
# version.BuildID values are byte-identical. version.BuildID() is the first 8 hex chars
# of sha256(own executable bytes) (internal/version/version.go), so `shasum -a 256 | cut`
# reproduces it exactly — two builds match iff the binaries are byte-identical. Emits
# repro.log. (The server-binary repro check is the separate `make repro-build`, VAL-SEC-013.)
repro:
	@echo "=== reproducible CLI build (-trimpath, version.BuildID compare) ===" | tee repro.log
	@mkdir -p $(DIST)
	$(GO) build -trimpath -o $(DIST)/tokenomics.repro1 ./cmd/tokenomics
	$(GO) build -trimpath -o $(DIST)/tokenomics.repro2 ./cmd/tokenomics
	@id1=$$(shasum -a 256 $(DIST)/tokenomics.repro1 | cut -c1-8); \
	 id2=$$(shasum -a 256 $(DIST)/tokenomics.repro2 | cut -c1-8); \
	 echo "BuildID A=$$id1" | tee -a repro.log; \
	 echo "BuildID B=$$id2" | tee -a repro.log; \
	 if [ "$$id1" != "$$id2" ]; then echo "NOT reproducible: BuildID mismatch" | tee -a repro.log; exit 1; fi; \
	 echo "reproducible: version.BuildID byte-identical across the two -trimpath builds" | tee -a repro.log

# VAL-SWEEP-002 (MINIMAL STUB — owned by W-Q-RELEASE). `make ci` invokes sweep-check in
# the canonical order (VAL-LINT-005); this stub gates the P11 "no stray build artifacts
# tracked" intent so the aggregate is wired and green. The four sweep candidates
# (./tokenomics, ./tokenomics-review, ./banner-font-options.txt, ./.DS_Store) are already
# .gitignore'd; this fails if any is ever git-tracked. W-Q-RELEASE refines the full
# git-status-clean-but-intended check + the actual removals.
sweep-check:
	@echo "=== sweep-check: working tree clean-but-intended re: junk artifacts (P11) ===" | tee sweep-check.log
	@dirty=$$(git status --porcelain -- tokenomics tokenomics-review banner-font-options.txt .DS_Store); \
	 if [ -n "$$dirty" ]; then \
	   echo "sweep-check: FAIL — pending changes to sweep candidates:" | tee -a sweep-check.log; \
	   echo "$$dirty" | tee -a sweep-check.log; exit 1; \
	 fi
	@echo "sweep-check: clean — no pending junk-artifact changes (W-Q-RELEASE owns the removals)" | tee -a sweep-check.log

# VAL-LINT-007: install the pre-push hook — a thin wrapper over `make ci` (no duplicated
# gate logic). It is the LIVE merge gate whenever GitHub Actions is not enabled on the
# remote (ADR-Q1 degraded mode, D-3).
hooks:
	@mkdir -p .git/hooks
	@install -m 0755 scripts/hooks/pre-push .git/hooks/pre-push
	@echo "installed .git/hooks/pre-push -> runs 'make ci' as the pre-push pre-flight gate"

# gosec static security scan. The excluded classes were each TRIAGED
# (2026-07-03, §E security floor) as by-design behavior, not silenced noise:
#   G104 best-effort cleanup errors (LOW) · G204 fixed-argv exec of platform
#   tools (security(1), git — no shell interpolation) · G301/G304/G306
#   user-named data files ARE the product's input; secret-carrying files are
#   separately PROVEN 0600 by the VAL-SEC-009/019 tests · G115 reviewed bounded
#   int conversions (hash mixing, argon2 params, test fixtures) · G404
#   math/rand only for SSE reconnect jitter + TUI cosmetics (all key/nonce
#   material uses crypto/rand — proven by the VAL-SEC-006/007/008 tests) ·
#   G702/G710 taint FPs in dev-only tooling (covercheck git argv, dev-SSO
#   fixed-path redirect).
# G402 (TLS verification) stays ACTIVE: the two deliberate seams (SPKI-pin
# VerifyConnection, the --insecure dev flag) carry inline `#nosec G402`
# justifications, so any NEW unpinned InsecureSkipVerify fails this gate.
gosec:
	@echo "=== gosec ./... ==="
	$(GOSEC) -quiet -exclude=G104,G115,G204,G301,G304,G306,G404,G702,G703,G710 ./...

# vuln-demo is the VAL-SEC-011 DEMONSTRATION: it proves the govulncheck gate
# distinguishes a clean module (exit 0) from a deliberately-vulnerable one
# (exit non-zero) on a reachable call path. It fetches an old vulnerable dep over
# the network, so it is intentionally NOT part of `make ci` (which runs
# govulncheck against the real, clean module). See scripts/vuln-demo.sh.
vuln-demo:
	GOVULNCHECK="$(GOVULNCHECK)" bash scripts/vuln-demo.sh

# dep-allowlist proves the module set is bounded by the committed allowlist and
# the spine adds at most three third-party deps (VAL-SEC-012). go mod verify
# confirms every checksum.
dep-allowlist:
	@echo "=== go mod verify + dependency allowlist ==="
	$(GO) mod verify
	$(GO) test ./internal/supplychain/ -run 'TestDependencyAllowlist|TestSpineDepsPresentAndCapped|TestGoModVerify' -count=1

# dep-allowlist-update regenerates the committed allowlist after a DELIBERATE,
# reviewed dependency change.
dep-allowlist-update:
	$(GO) list -m all | tail -n +2 | sort > internal/supplychain/allowlist.txt
	@echo "internal/supplychain/allowlist.txt updated"

# repro-build builds tokenomicsd twice with CGO_ENABLED=0 -trimpath and asserts
# the two artifacts are byte-identical (VAL-SEC-013, pure-Go deterministic build).
repro-build:
	@echo "=== reproducible pure-Go build (CGO_ENABLED=0 -trimpath) ==="
	@mkdir -p $(DIST)
	CGO_ENABLED=0 $(GO) build -trimpath -o $(DIST)/tokenomicsd.a ./cmd/tokenomicsd
	CGO_ENABLED=0 $(GO) build -trimpath -o $(DIST)/tokenomicsd.b ./cmd/tokenomicsd
	@a=$$(shasum -a 256 $(DIST)/tokenomicsd.a | cut -d' ' -f1); \
	 b=$$(shasum -a 256 $(DIST)/tokenomicsd.b | cut -d' ' -f1); \
	 echo "build A sha256=$$a"; echo "build B sha256=$$b"; \
	 if [ "$$a" != "$$b" ]; then echo "NOT reproducible"; exit 1; fi; \
	 echo "reproducible: byte-identical"
	@$(GO) version -m $(DIST)/tokenomicsd.a | grep -q 'CGO_ENABLED=0' && echo "pure-Go: CGO_ENABLED=0 confirmed" || { echo "cgo not disabled"; exit 1; }

# sbom emits a CycloneDX SBOM for the tokenomicsd binary (VAL-SEC-014). Its
# component set matches the modules compiled into the binary.
# VAL-LINT-010 / VAL-SEC-014: generate the CycloneDX SBOM AND verify module integrity
# (`go mod verify`). Red if the SBOM cannot be generated or a module hash mismatches.
sbom: repro-build
	@echo "=== SBOM (CycloneDX) + module integrity ==="
	$(GO) mod verify
	$(GO) run ./cmd/sbom -binary $(DIST)/tokenomicsd.a -name tokenomicsd -out $(DIST)/sbom.json
	@echo "wrote $(DIST)/sbom.json"

# security aggregates the supply-chain + build gates.
security: gosec govulncheck dep-allowlist repro-build sbom
	@echo "security: all supply-chain gates green"

# VAL-LINT-005: `make ci` is the canonical ordered merge gate. The target list matches
# INTERFACES §1 VERBATIM — do not reorder or pad it (the order is the contract):
#
#   vet → lint → test → race → fuzz-smoke → golden → cover-check → bench-check
#       → vuln → repro → sbom → leak → sweep-check
#
# It returns a single aggregate exit code; any red gate blocks the merge. GHA
# (VAL-LINT-006) and the pre-push hook (VAL-LINT-007) both call this same target — zero
# gate-logic duplication (ADR-Q1).
#
# Reconciliation vs the pre-lint `ci` (which listed gosec/govulncheck/repro-build and the
# extended test lanes explicitly):
#   • gosec       → folded into `lint` (golangci-lint runs gosec; `make gosec` retained).
#   • govulncheck → `vuln`.   • repro-build (server) → still gated via `sbom`'s prereq.
#   • dep-allowlist → its allowlist test runs under `test` (go test ./... covers
#     internal/supplychain) and `go mod verify` runs under `sbom`, so VAL-SEC-012 stays gated.
#   • test-pty    → deliberately OUT of the fast gate (VAL-TEST-012 segregates the slow
#     real-binary suite); run via `make test-pty` / nightly `test-pty-load`.
#   • quarantine  → NOT in the canonical set (INTERFACES §1 omits it); the flake ledger
#     (flaky.md) is currently EMPTY, so `make quarantine` is a no-op today. See VAL-TEST-013
#     tension noted in the release/quality docs. `make quarantine` is retained standalone.
#   • spa-gates   → NOT in the canonical set either (INTERFACES §1 predates the admin SPA
#     and omits it; padding the line would break the verbatim match, VAL-LINT-005). No
#     coverage is lost: the SPA gate tests are `go test ./cmd/tokenomicsd/ -run …`, a strict
#     subset of the `test` gate's `go test ./...`, so `make ci` still enforces them via
#     `test`. `make spa-gates` is retained standalone as the NAMED visible step.
ci: vet lint test race fuzz-smoke golden cover-check bench-check vuln repro sbom leak sweep-check
	@echo "ci: all gates green"
