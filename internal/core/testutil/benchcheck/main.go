package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"tokenomics/internal/core/cache"
	"tokenomics/internal/core/data"
	"tokenomics/internal/core/detect"
	"tokenomics/internal/core/engine"
	"tokenomics/internal/core/testutil/perfbudget"
)

// hermeticSources pins Assemble's detection Home to a temp dir seeded with the
// COMMITTED representative corpus (internal/core/data/testdata/{claude,codex} →
// $TMP/.claude, $TMP/.codex). The budgets were silently measuring the live
// ~/.claude of whoever ran the gate — an unbounded input that grew past the
// budget from ordinary product usage (observed 2026-07-13: 1.6GB of transcripts
// → 655ms, while an empty HOME measured 121ms; the last-green baseline commit
// "regressed" identically, proving the input, not the code, moved). A budget is
// only meaningful over a pinned corpus.
var hermeticSrcs *detect.Sources

func hermeticSources() *detect.Sources {
	if hermeticSrcs != nil {
		return hermeticSrcs
	}
	home := mustTemp()
	for src, dst := range map[string]string{
		"internal/core/data/testdata/claude": ".claude",
		"internal/core/data/testdata/codex":  ".codex",
	} {
		if err := copyTree(src, filepath.Join(home, dst)); err != nil {
			fmt.Fprintf(os.Stderr, "benchcheck: seed corpus %s: %v\n", src, err)
			os.Exit(2)
		}
	}
	// The native data provider resolves ~ via os.UserHomeDir itself (it doesn't
	// flow through detect.Sources), so pin the process HOME too — benchcheck is
	// a standalone binary, the env is ours.
	os.Setenv("HOME", home)
	os.Setenv("USERPROFILE", home) // windows spelling
	s := detect.DefaultSources()
	s.Home = home
	hermeticSrcs = &s
	return hermeticSrcs
}

func copyTree(src, dst string) error {
	return filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o644)
	})
}

func main() {
	reg, err := perfbudget.Load("bench-budgets.json")
	if err != nil {
		fmt.Fprintf(os.Stderr, "benchcheck: %v\n", err)
		os.Exit(2)
	}

	var report strings.Builder
	report.WriteString("# bench.txt — Phase-1 perf budgets (VAL-TEST-009)\n\n")
	fmt.Fprintf(&report, "goos: %s  goarch: %s  cpus: %d\n\n", runtime.GOOS, runtime.GOARCH, runtime.NumCPU())

	obs := measureAll()

	var failures []string
	for _, b := range reg.Phase1() {
		o, ok := obs[b.Name]
		if !ok {
			failures = append(failures, fmt.Sprintf("%s: not measured", b.Name))
			fmt.Fprintf(&report, "%-22s  NOT MEASURED\n", b.Name)
			continue
		}
		line := fmt.Sprintf("%-22s  %-28s budget:%s", b.Name, describe(b.Kind, o), budgetStr(b))
		if err := perfbudget.Check(b, o); err != nil {
			line += "  REGRESSION"
			failures = append(failures, err.Error())
		} else {
			line += "  ok"
		}
		report.WriteString(line + "\n")
	}

	report.WriteString("\n# Phase-3 (skip stubs — not measured, VAL-TEST-010):\n")
	for _, b := range reg.Phase3() {
		fmt.Fprintf(&report, "%-22s  SKIP phase-3  (%s)\n", b.Name, b.Note)
	}

	out := report.String()
	if werr := os.WriteFile("bench.txt", []byte(out), 0o644); werr != nil {
		fmt.Fprintf(os.Stderr, "benchcheck: write bench.txt: %v\n", werr)
		os.Exit(2)
	}
	fmt.Print(out)

	if len(failures) > 0 {
		fmt.Fprintf(os.Stderr, "\nbenchcheck: FAIL — %d budget regression(s):\n", len(failures))
		for _, f := range failures {
			fmt.Fprintf(os.Stderr, "  - %s\n", f)
		}
		os.Exit(1)
	}
	fmt.Fprintln(os.Stderr, "\nbenchcheck: OK — all Phase-1 budgets within +10% tolerance")
}

func budgetStr(b perfbudget.Budget) string {
	switch b.Kind {
	case perfbudget.LatencyCap:
		return "<=" + b.Max.String()
	case perfbudget.RSSCap:
		return fmt.Sprintf("<=%dB", b.Bytes)
	case perfbudget.ThroughputFloor:
		return fmt.Sprintf(">=%dB/s", b.Bytes)
	}
	return "?"
}

func describe(k perfbudget.BudgetKind, o perfbudget.Observation) string {
	switch k {
	case perfbudget.LatencyCap:
		return "observed:" + o.Dur.String()
	case perfbudget.RSSCap:
		return fmt.Sprintf("observed:%dB (%.1fMB)", o.Bytes, float64(o.Bytes)/(1<<20))
	case perfbudget.ThroughputFloor:
		return fmt.Sprintf("observed:%.0fB/s (%.1fMB/s)", o.BytesPerSec, o.BytesPerSec/1e6)
	}
	return "?"
}

// measureAll gathers every Phase-1 observation keyed by budget name.
func measureAll() map[string]perfbudget.Observation {
	m := map[string]perfbudget.Observation{}
	assembleTyp, assembleP99 := measureAssemble()
	m["engine_assemble"] = perfbudget.Observation{Dur: assembleTyp}
	m["engine_assemble_p99"] = perfbudget.Observation{Dur: assembleP99}
	m["snapshot_json"] = perfbudget.Observation{Dur: measureSnapshotJSON()}
	m["claude_parse_tput"] = perfbudget.Observation{BytesPerSec: measureClaudeThroughput()}
	m["codex_16mb_drain"] = perfbudget.Observation{Dur: measureCodexDrain()}
	m["cache_hit"] = perfbudget.Observation{Dur: measureCacheHit()}
	warm, cold := measureCLI()
	m["cli_warm_startup"] = perfbudget.Observation{Dur: warm}
	m["cli_cold_startup"] = perfbudget.Observation{Dur: cold}
	m["cli_peak_rss"] = perfbudget.Observation{Bytes: measureRSS()}
	return m
}

// measureRSS measures the headless assemble+serialize memory footprint via
// runtime.MemStats (the design's specified method — the Go-managed heap the CLI
// touches, not the OS RSS of a spawned process which is dominated by the runtime
// reservation + linked-but-untouched TUI code). It reports HeapInuse after a GC
// following an Assemble + Snapshot.JSON — the live working set of the headless
// path the budget governs.
func measureRSS() int64 {
	os.Setenv("XDG_CONFIG_HOME", mustTemp())
	snap, err := engine.Assemble(context.Background(), stubOptions())
	if err != nil {
		fmt.Fprintf(os.Stderr, "benchcheck: assemble for rss: %v\n", err)
		os.Exit(2)
	}
	if _, err := snap.JSON(); err != nil {
		fmt.Fprintf(os.Stderr, "benchcheck: json for rss: %v\n", err)
		os.Exit(2)
	}
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return int64(ms.HeapInuse)
}

func stubOptions() engine.Options {
	return engine.Options{
		ToolVersion: "benchcheck",
		Now:         time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC),
		// Hermetic: pin detection to the committed corpus, never the live
		// $HOME (see hermeticSources — live transcripts grow without bound).
		DetectSources: hermeticSources(),
	}
}

func measureAssemble() (typ, p99 time.Duration) {
	os.Setenv("XDG_CONFIG_HOME", mustTemp())
	ctx := context.Background()
	opts := stubOptions()
	_, _ = engine.Assemble(ctx, opts) // warm embedded config/catalog parse
	const n = 60
	durs := make([]time.Duration, 0, n)
	for i := 0; i < n; i++ {
		t0 := time.Now()
		if _, err := engine.Assemble(ctx, opts); err != nil {
			fmt.Fprintf(os.Stderr, "benchcheck: assemble: %v\n", err)
			os.Exit(2)
		}
		durs = append(durs, time.Since(t0))
	}
	return median(durs), percentile(durs, 0.99)
}

func measureSnapshotJSON() time.Duration {
	os.Setenv("XDG_CONFIG_HOME", mustTemp())
	snap, err := engine.Assemble(context.Background(), stubOptions())
	if err != nil {
		fmt.Fprintf(os.Stderr, "benchcheck: assemble for json: %v\n", err)
		os.Exit(2)
	}
	const n = 200
	durs := make([]time.Duration, 0, n)
	for i := 0; i < n; i++ {
		t0 := time.Now()
		if _, err := snap.JSON(); err != nil {
			fmt.Fprintf(os.Stderr, "benchcheck: snapshot.JSON: %v\n", err)
			os.Exit(2)
		}
		durs = append(durs, time.Since(t0))
	}
	return median(durs)
}

func measureClaudeThroughput() float64 {
	// Build a realistic multi-record Claude JSONL buffer (~1MB) and measure the
	// byte-seam parse throughput.
	var b strings.Builder
	line := `{"type":"assistant","requestId":"r%d","message":{"model":"claude-opus-4-8","usage":{"input_tokens":1200,"output_tokens":600,"cache_read_input_tokens":400,"cache_creation_input_tokens":100}}}` + "\n"
	for b.Len() < 1<<20 {
		fmt.Fprintf(&b, line, b.Len())
	}
	buf := []byte(b.String())
	// warm
	_ = data.ParseClaudeBytes(buf)
	const iters = 20
	t0 := time.Now()
	for i := 0; i < iters; i++ {
		_ = data.ParseClaudeBytes(buf)
	}
	elapsed := time.Since(t0).Seconds()
	return float64(len(buf)) * float64(iters) / elapsed
}

func measureCodexDrain() time.Duration {
	// A rollout whose first line is a >16MB junk line the reader must drain, then a
	// valid token_count record. Time the whole file parse — the drain dominates.
	root := mustTemp()
	day := filepath.Join(root, "2026", "07", "01")
	if err := os.MkdirAll(day, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "benchcheck: %v\n", err)
		os.Exit(2)
	}
	junk := strings.Repeat("x", 17<<20)
	valid := `{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":800,"output_tokens":400,"total_tokens":1200}},"rate_limits":{"plan_type":"free"}}}`
	content := junk + "\n" + valid + "\n"
	if err := os.WriteFile(filepath.Join(day, "rollout-x.jsonl"), []byte(content), 0o600); err != nil {
		fmt.Fprintf(os.Stderr, "benchcheck: %v\n", err)
		os.Exit(2)
	}
	// warm the fs cache
	_, _ = data.ParseCodex(root)
	t0 := time.Now()
	if _, err := data.ParseCodex(root); err != nil {
		fmt.Fprintf(os.Stderr, "benchcheck: codex parse: %v\n", err)
		os.Exit(2)
	}
	return time.Since(t0)
}

func measureCacheHit() time.Duration {
	s := cache.Open(filepath.Join(mustTemp(), "c.json"))
	s.Put("/f", 1, 1, []byte(`{"x":1}`))
	const n = 1000
	durs := make([]time.Duration, 0, n)
	for i := 0; i < n; i++ {
		t0 := time.Now()
		s.Lookup("/f", 1, 1)
		durs = append(durs, time.Since(t0))
	}
	return median(durs)
}

// cliStartupSamples is N for the best-of-N wall-clock startup probes. A single
// process spawn is dominated by scheduler/thermal noise on a loaded box (the
// 07-05 review saw cli_cold_startup at 2.156s loaded vs 523ms quiet — a 4x
// swing on ONE sample). Best-of-N reports the least-perturbed run, which is the
// honest floor of the startup cost the budget governs; the budget is unchanged.
const cliStartupSamples = 3

// measureCLI builds the binary and times a headless (--json) run cold (fresh
// empty HOME/cache) and warm (primed cache), each as the BEST of N runs. Cold
// samples each use a FRESH empty HOME+XDG so every sample is genuinely cold
// (first-parse, empty cache) — best-of-N filters load noise without weakening
// the cold semantics. Warm samples share one primed HOME.
func measureCLI() (warm, cold time.Duration) {
	bin := filepath.Join(mustTemp(), "tokenomics")
	build := exec.Command("go", "build", "-o", bin, "./cmd/tokenomics")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "benchcheck: build cli: %v\n%s", err, out)
		os.Exit(2)
	}

	runWith := func(home, xdg string) time.Duration {
		cmd := exec.Command(bin, "--json", "--dev=false")
		cmd.Env = append(os.Environ(),
			"HOME="+home, "XDG_CONFIG_HOME="+xdg, "TOKENOMICS_NOW=2026-07-01T12:00:00Z")
		t0 := time.Now()
		if err := cmd.Run(); err != nil {
			fmt.Fprintf(os.Stderr, "benchcheck: cli run: %v\n", err)
			os.Exit(2)
		}
		return time.Since(t0)
	}

	// Cold: best-of-N, each sample against its OWN fresh empty HOME+XDG so the
	// cache is cold every time (a reused HOME would warm after the first run).
	for i := 0; i < cliStartupSamples; i++ {
		d := runWith(mustTemp(), mustTemp())
		if i == 0 || d < cold {
			cold = d
		}
	}

	// Warm: one HOME, primed once, then best-of-N against the warm cache.
	home, xdg := mustTemp(), mustTemp()
	_ = runWith(home, xdg) // prime the cache
	for i := 0; i < cliStartupSamples; i++ {
		d := runWith(home, xdg)
		if i == 0 || d < warm {
			warm = d
		}
	}
	return warm, cold
}

func median(d []time.Duration) time.Duration { return percentile(d, 0.5) }

func percentile(d []time.Duration, p float64) time.Duration {
	if len(d) == 0 {
		return 0
	}
	c := append([]time.Duration(nil), d...)
	sort.Slice(c, func(i, j int) bool { return c[i] < c[j] })
	idx := int(float64(len(c)-1) * p)
	return c[idx]
}

func mustTemp() string {
	d, err := os.MkdirTemp("", "benchcheck-")
	if err != nil {
		fmt.Fprintf(os.Stderr, "benchcheck: temp: %v\n", err)
		os.Exit(2)
	}
	return d
}
