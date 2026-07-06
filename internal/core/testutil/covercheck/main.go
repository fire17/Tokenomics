package main

import (
	"bufio"
	"bytes"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const (
	modulePath   = "tokenomics"
	ratchetDrop  = 1.0                     // max allowed Tier-1 pp drop vs base (VAL-TEST-002)
	baselinePath = "coverage-baseline.txt" // committed per-package coverage floor (VAL-TEST-002)
)

// target is one ledger row.
type target struct {
	pkg   string // import path relative to module root ("tokenomics" for the root pkg)
	floor float64
	tier  int
}

func main() {
	ratchet := flag.Bool("ratchet", true, "run the no-regression ratchet against the base ref")
	base := flag.String("base", "", "base ref for the ratchet (default origin/main or $COVER_BASE_REF)")
	out := flag.String("o", "cover-report.txt", "report output path")
	writeBaseline := flag.Bool("writebaseline", false, "measure the current tree and (re)write "+baselinePath+", then exit")
	flag.Parse()

	// -writebaseline snapshots the current tree's per-package coverage as the new
	// committed floor (make coverage-baseline). This is the safety net the ratchet
	// falls back to when the base ref fails to build.
	if *writeBaseline {
		cov, _, err := measure(".")
		if err != nil {
			fmt.Fprintf(os.Stderr, "covercheck: -writebaseline: %v\n", err)
			os.Exit(2)
		}
		if err := writeBaselineFile(baselinePath, cov); err != nil {
			fmt.Fprintf(os.Stderr, "covercheck: write %s: %v\n", baselinePath, err)
			os.Exit(2)
		}
		fmt.Fprintf(os.Stderr, "covercheck: wrote %s (%d packages)\n", baselinePath, len(cov))
		return
	}

	baseRef := *base
	if baseRef == "" {
		baseRef = os.Getenv("COVER_BASE_REF")
	}
	if baseRef == "" {
		baseRef = "origin/main"
	}

	ledger, err := parseLedger("coverage-targets.md")
	if err != nil {
		fmt.Fprintf(os.Stderr, "covercheck: %v\n", err)
		os.Exit(2)
	}

	cov, funcTable, err := measure(".")
	if err != nil {
		fmt.Fprintf(os.Stderr, "covercheck: measuring current tree: %v\n", err)
		os.Exit(2)
	}

	// Committed baseline floor (empty map if the file is absent). It is the safety
	// net: when the base ref fails to build (the enterprise spine isn't on
	// origin/main), the ratchet enforces against this file instead of trivially
	// passing at base 0.0.
	baseline := loadBaseline(baselinePath)

	var measuredBase map[string]float64
	measuredRan := false
	if *ratchet {
		bc, rerr := measureBase(baseRef)
		if rerr != nil {
			fmt.Fprintf(os.Stderr, "covercheck: origin ratchet skipped (base %q unavailable: %v)\n", baseRef, rerr)
		} else {
			measuredBase = bc
			measuredRan = true
		}
	}

	// Effective base per package = max(origin/main-measured, committed baseline).
	// Enforce whenever EITHER source is available: a present baseline file means
	// the gate never silently passes at base 0.0 just because the base ref won't
	// build.
	haveBaseline := len(baseline) > 0
	enforce := *ratchet && (measuredRan || haveBaseline)
	effectiveBase := mergeMaxBase(measuredBase, baseline)

	report, failures := evaluate(ledger, cov, effectiveBase, enforce, haveBaseline, baseRef)
	report += "\n\n## Per-function coverage (go tool cover -func)\n\n```\n" + funcTable + "```\n"

	if werr := os.WriteFile(*out, []byte(report), 0o644); werr != nil {
		fmt.Fprintf(os.Stderr, "covercheck: write %s: %v\n", *out, werr)
		os.Exit(2)
	}
	fmt.Print(report)

	if len(failures) > 0 {
		fmt.Fprintf(os.Stderr, "\ncovercheck: FAIL — %d Tier-1 violation(s):\n", len(failures))
		for _, f := range failures {
			fmt.Fprintf(os.Stderr, "  - %s\n", f)
		}
		os.Exit(1)
	}
	fmt.Fprintln(os.Stderr, "\ncovercheck: OK — all Tier-1 floors met"+ratchetSuffix(enforce))
}

func ratchetSuffix(ran bool) string {
	if ran {
		return " and no > 1.0pp regression"
	}
	return " (ratchet skipped)"
}

// parseLedger reads the pipe-table under "## Ledger" in coverage-targets.md.
func parseLedger(path string) ([]target, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read ledger %s: %w", path, err)
	}
	var targets []target
	inLedger := false
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "## Ledger") {
			inLedger = true
			continue
		}
		if inLedger && strings.HasPrefix(line, "## ") {
			break // next section ends the ledger
		}
		if !inLedger || !strings.HasPrefix(line, "|") {
			continue
		}
		cols := splitRow(line)
		if len(cols) != 3 {
			continue
		}
		// skip the header ("package|floor|tier") and the separator ("---|---|---").
		if cols[0] == "package" || strings.HasPrefix(cols[0], "---") {
			continue
		}
		floor, ferr := strconv.ParseFloat(cols[1], 64)
		tier, terr := strconv.Atoi(cols[2])
		if ferr != nil || terr != nil {
			continue
		}
		targets = append(targets, target{pkg: cols[0], floor: floor, tier: tier})
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(targets) == 0 {
		return nil, fmt.Errorf("no ledger rows parsed from %s", path)
	}
	return targets, nil
}

func splitRow(line string) []string {
	parts := strings.Split(strings.Trim(line, "|"), "|")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		out = append(out, strings.TrimSpace(p))
	}
	return out
}

// coverLine matches `ok  \t<pkg>\t<dur>\tcoverage: 82.3% of statements`.
var coverLine = regexp.MustCompile(`^(?:ok|FAIL)\s+(\S+).*coverage:\s+([0-9.]+)%\s+of statements`)

// measure runs the default (binary-free, no `pty` tag) test lane in dir with a
// merged coverprofile and returns per-package coverage keyed by module-relative
// import path, plus the `go tool cover -func` breakdown. It tolerates a non-zero
// `go test` exit (a flaky Tier-2 test must not wedge the coverage gate).
func measure(dir string) (map[string]float64, string, error) {
	profile := filepath.Join(os.TempDir(), "covercheck-"+sanitize(dir)+".out")
	cmd := exec.Command("go", "test", "-covermode=set", "-coverprofile="+profile, "./...")
	cmd.Dir = dir
	outBuf, _ := cmd.CombinedOutput() // exit code ignored on purpose (see doc)
	cov := parseCoverage(string(outBuf))
	if len(cov) == 0 {
		return nil, "", fmt.Errorf("no coverage produced; go test output:\n%s", truncate(string(outBuf), 4000))
	}
	funcTable := ""
	if fb, err := exec.Command("go", "tool", "cover", "-func="+profile).Output(); err == nil {
		funcTable = string(fb)
	}
	return cov, funcTable, nil
}

func parseCoverage(output string) map[string]float64 {
	cov := map[string]float64{}
	sc := bufio.NewScanner(strings.NewReader(output))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		m := coverLine.FindStringSubmatch(sc.Text())
		if m == nil {
			continue
		}
		pkg := strings.TrimPrefix(m[1], modulePath+"/")
		if m[1] == modulePath {
			pkg = modulePath // root package
		}
		if v, err := strconv.ParseFloat(m[2], 64); err == nil {
			cov[pkg] = v
		}
	}
	return cov
}

// measureBase checks out baseRef in a detached worktree and measures it. A build
// or checkout failure is returned so the caller can fall back to bootstrap.
func measureBase(baseRef string) (map[string]float64, error) {
	if _, err := exec.Command("git", "rev-parse", baseRef).Output(); err != nil {
		return nil, fmt.Errorf("rev-parse %s: %w", baseRef, err)
	}
	wt, err := os.MkdirTemp("", "covercheck-base-")
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = exec.Command("git", "worktree", "remove", "--force", wt).Run()
		_ = os.RemoveAll(wt)
	}()
	if out, err := exec.Command("git", "worktree", "add", "--detach", "--force", wt, baseRef).CombinedOutput(); err != nil {
		return nil, fmt.Errorf("worktree add: %v (%s)", err, out)
	}
	cov, _, err := measure(wt)
	if err != nil {
		// The base ref builds no measurable packages (e.g. an empty initial commit,
		// or a package that does not exist there yet). That is the BOOTSTRAP case,
		// not a ratchet failure: every current package is compared against base 0.0.
		// Returning an empty (non-nil) map lets the ratchet RUN with all-bootstrap
		// rather than skipping it.
		fmt.Fprintf(os.Stderr, "covercheck: base %q produced no coverage (%v) — bootstrap, every package base 0.0\n", baseRef, err)
		return map[string]float64{}, nil
	}
	return cov, nil
}

// evaluate builds the report body and the list of Tier-1 failures.
func evaluate(ledger []target, cov, effectiveBase map[string]float64, enforce, haveBaseline bool, baseRef string) (string, []string) {
	var b strings.Builder
	var failures []string

	baseDesc := "skipped/bootstrap → base 0.0"
	if enforce {
		if haveBaseline {
			baseDesc = "max(origin/main-measured, committed " + baselinePath + ")"
		} else {
			baseDesc = "measured"
		}
	}
	fmt.Fprintf(&b, "# cover-report.txt\n\nTwo-tier coverage gate (VAL-TEST-001/002). Ratchet base: %s (%s).\n\n",
		baseRef, baseDesc)
	fmt.Fprintf(&b, "%-28s %8s %7s %5s  %-6s %s\n", "package", "cover%", "floor", "tier", "status", "ratchet(base→now)")
	fmt.Fprintf(&b, "%s\n", strings.Repeat("-", 92))

	sort.Slice(ledger, func(i, j int) bool {
		if ledger[i].tier != ledger[j].tier {
			return ledger[i].tier < ledger[j].tier
		}
		return ledger[i].pkg < ledger[j].pkg
	})

	for _, t := range ledger {
		got, have := cov[t.pkg]
		status := "PASS"
		ratchetNote := "-"

		if t.tier == 1 {
			switch {
			case !have:
				status = "MISSING"
				failures = append(failures, fmt.Sprintf("%s: no coverage produced (build broken or no tests?)", t.pkg))
			case got+1e-9 < t.floor:
				status = "FAIL"
				failures = append(failures, fmt.Sprintf("%s: %.1f%% < floor %.0f%%", t.pkg, got, t.floor))
			}
			if have && enforce {
				base := effectiveBase[t.pkg] // 0.0 if absent from both sources
				ratchetNote = fmt.Sprintf("%.1f→%.1f", base, got)
				if got < base-ratchetDrop {
					status = "REGRESS"
					ratchetNote += fmt.Sprintf(" (drop %.1fpp > %.1f)", base-got, ratchetDrop)
					failures = append(failures, fmt.Sprintf("%s: regressed %.1fpp (%.1f→%.1f) vs %s", t.pkg, base-got, base, got, baseRef))
				}
			}
		} else {
			status = "EXEMPT"
		}

		covStr := "n/a"
		if have {
			covStr = fmt.Sprintf("%.1f", got)
		}
		fmt.Fprintf(&b, "%-28s %8s %6.0f%% %5d  %-6s %s\n", t.pkg, covStr, t.floor, t.tier, status, ratchetNote)
	}
	return b.String(), failures
}

// loadBaseline reads coverage-baseline.txt: one "<import-path> <percent>" row
// per line; '#' comments and blank lines are ignored, malformed rows skipped. A
// missing file yields an empty map (the pre-baseline bootstrap state).
func loadBaseline(path string) map[string]float64 {
	out := map[string]float64{}
	b, err := os.ReadFile(path)
	if err != nil {
		return out // absent file → empty (bootstrap)
	}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		if v, verr := strconv.ParseFloat(fields[1], 64); verr == nil {
			out[fields[0]] = v
		}
	}
	return out
}

// writeBaselineFile writes cov as the committed per-package coverage floor,
// sorted by import path for a stable diff.
func writeBaselineFile(path string, cov map[string]float64) error {
	pkgs := make([]string, 0, len(cov))
	for p := range cov {
		pkgs = append(pkgs, p)
	}
	sort.Strings(pkgs)
	var b strings.Builder
	b.WriteString("# coverage-baseline.txt — committed per-package coverage floor (VAL-TEST-002).\n")
	b.WriteString("# The ratchet enforces max(origin/main-measured, this file), so the gate never\n")
	b.WriteString("# silently passes at base 0.0 when the base ref fails to build (the enterprise\n")
	b.WriteString("# spine is not on origin/main). Regenerate after a DELIBERATE coverage change\n")
	b.WriteString("# with `make coverage-baseline` and commit. Format: <import-path> <percent>.\n")
	for _, p := range pkgs {
		fmt.Fprintf(&b, "%s %.1f\n", p, cov[p])
	}
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

// mergeMaxBase returns the per-package maximum of the origin-measured base and
// the committed baseline floor — the effective ratchet base.
func mergeMaxBase(measured, baseline map[string]float64) map[string]float64 {
	out := map[string]float64{}
	for k, v := range measured {
		out[k] = v
	}
	for k, v := range baseline {
		if cur, ok := out[k]; !ok || v > cur {
			out[k] = v
		}
	}
	return out
}

func sanitize(s string) string {
	return strings.NewReplacer("/", "_", ".", "d", string(os.PathSeparator), "_").Replace(s)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "\n...(truncated)"
}
