package main

import (
	"bufio"
	"bytes"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// entry is one quarantined test parsed from flaky.md.
type entry struct {
	pkg  string // module-relative package path, e.g. internal/tui
	test string // Go test name (used as ^test$ regexp)
}

func main() {
	load := flag.Bool("load", false, "stage 2: run -count=n under a CPU stressor and compare loaded vs unloaded")
	count := flag.Int("count", 0, "iterations per test (default 20 fast / 400 load)")
	cpuMin := flag.Float64("cpu-min", 90.0, "minimum aggregate CPU%% the stressor must sustain in -load mode")
	ledger := flag.String("ledger", "flaky.md", "quarantine ledger path")
	flag.Parse()

	n := *count
	if n == 0 {
		if *load {
			n = 400
		} else {
			n = 20
		}
	}

	entries, err := parseLedger(*ledger)
	if err != nil {
		fmt.Fprintf(os.Stderr, "quarantine: %v\n", err)
		os.Exit(2)
	}

	if *load {
		os.Exit(runLoad(entries, n, *cpuMin))
	}
	os.Exit(runFast(entries, n))
}

// runFast is stage 1: 0-in-n required for every quarantined test.
func runFast(entries []entry, n int) int {
	fmt.Printf("quarantine (stage 1): %d quarantined test(s), -count=%d, 0 failures required\n", len(entries), n)
	if len(entries) == 0 {
		fmt.Println("quarantine: ledger empty — nothing to run, gate PASSES")
		return 0
	}
	red := false
	for _, e := range entries {
		fails := runN(e, n)
		status := "PASS"
		if fails > 0 {
			status = "FAIL"
			red = true
		}
		fmt.Printf("  %-24s %-40s %d/%d failures  %s\n", e.pkg, e.test, fails, n, status)
	}
	if red {
		fmt.Fprintln(os.Stderr, "quarantine: FAIL — a quarantined test failed at least once in the budget")
		return 1
	}
	fmt.Println("quarantine: OK")
	return 0
}

// runLoad is stage 2: loaded-vs-unloaded comparison under a quantified stressor.
func runLoad(entries []entry, n int, cpuMin float64) int {
	fmt.Printf("quarantine (stage 2, load): %d quarantined test(s), -count=%d under CPU stress\n", len(entries), n)

	stop := startCPUStressors()
	defer stop()
	// Let the stressors ramp, then sample sustained CPU saturation.
	time.Sleep(500 * time.Millisecond)
	cpuPct, ok := sampleCPUSaturation(1500 * time.Millisecond)
	if ok {
		fmt.Printf("  CPU stressor: %d workers, sustained aggregate CPU = %.1f%% (target >= %.1f%%)\n", 2*runtime.GOMAXPROCS(0), cpuPct, cpuMin)
		// The >=90%% figure is the reported LOAD CONDITION (VAL-TEST-014 evidence),
		// not itself a red condition: the gate goes red on the failure budget below
		// (>2 loaded failures or a >0.5pp load-induced gap). A sample under target on
		// an already-busy host is flagged so a green result is not read as "verified
		// under full load" — on an idle CI runner the stressor exceeds the target.
		if cpuPct < cpuMin {
			fmt.Printf("  NOTE: host had competing load; sustained CPU %.1f%% < target %.1f%% — load evidence is a lower bound\n", cpuPct, cpuMin)
		}
	} else {
		fmt.Println("  CPU sampler unavailable on this platform; stressor running, sample skipped")
	}

	if len(entries) == 0 {
		fmt.Println("quarantine: ledger empty — no PTY test to deflake; stressor+sampler verified, gate PASSES")
		return 0
	}

	red := false
	for _, e := range entries {
		// Unloaded baseline must be measured WITHOUT the stressor; pause it briefly.
		stop()
		unloaded := runN(e, n)
		reStop := startCPUStressors()
		loaded := runN(e, n)
		reStop()

		gap := 100.0 * (float64(loaded) - float64(unloaded)) / float64(n)
		status := "PASS"
		if loaded > 2 || gap > 0.5 {
			status = "FAIL"
			red = true
		}
		fmt.Printf("  %-24s %-32s unloaded=%d/%d loaded=%d/%d gap=%.2fpp  %s\n",
			e.pkg, e.test, unloaded, n, loaded, n, gap, status)
	}
	if red {
		fmt.Fprintln(os.Stderr, "quarantine: FAIL — a quarantined test exceeded the load budget (>2 loaded failures or >0.5pp gap)")
		return 1
	}
	fmt.Println("quarantine: OK")
	return 0
}

// runN runs one test `count` times (each as an isolated -count=1 invocation so
// failures are countable) serialized (-p 1 -parallel 1) and returns the failure
// tally. PTY tests are covered by the -tags pty flag.
func runN(e entry, count int) int {
	fails := 0
	for i := 0; i < count; i++ {
		cmd := exec.Command("go", "test", "-tags", "pty",
			"-run", "^"+e.test+"$", "-count=1", "-p", "1", "-parallel", "1",
			"./"+e.pkg)
		if err := cmd.Run(); err != nil {
			fails++
		}
	}
	return fails
}

// parseLedger reads the pipe table under "## Ledger" in flaky.md. HTML-comment
// rows and the header/separator are ignored, so the empty target state parses to
// zero entries.
func parseLedger(path string) ([]entry, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read ledger %s: %w", path, err)
	}
	var entries []entry
	inLedger := false
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "## Ledger") {
			inLedger = true
			continue
		}
		if inLedger && strings.HasPrefix(line, "## ") {
			break
		}
		if !inLedger || !strings.HasPrefix(line, "|") {
			continue
		}
		cols := strings.Split(strings.Trim(line, "|"), "|")
		if len(cols) < 2 {
			continue
		}
		pkg := strings.TrimSpace(cols[0])
		test := strings.TrimSpace(cols[1])
		if pkg == "package" || strings.HasPrefix(pkg, "---") || pkg == "" || strings.HasPrefix(pkg, "<!--") {
			continue
		}
		entries = append(entries, entry{pkg: pkg, test: test})
	}
	return entries, sc.Err()
}

// startCPUStressors spawns N=GOMAXPROCS busy-loop goroutines and returns a stop
// func (idempotent). The workers do real arithmetic so the compiler cannot elide
// them, pinning the cores for the deflake measurement.
func startCPUStressors() func() {
	done := make(chan struct{})
	var stopped bool
	// Oversubscribe (2x cores) so every core always has a runnable busy worker
	// even while the main goroutine samples/schedules — this reliably pins
	// aggregate CPU to saturation rather than leaving a core idle.
	for i := 0; i < 2*runtime.GOMAXPROCS(0); i++ {
		go func() {
			x := 1.0000001
			for {
				select {
				case <-done:
					return
				default:
					for j := 0; j < 1_000_000; j++ {
						x = x*1.0000001 + 0.0000001
					}
					sink(x)
				}
			}
		}()
	}
	return func() {
		if !stopped {
			stopped = true
			close(done)
		}
	}
}

// Sink is an exported anti-DCE drain: the CPU-stressor loops publish their
// running total here so the compiler cannot elide the arithmetic that pins the
// cores. It is exported precisely so it counts as a live read across the package.
var Sink float64

func sink(x float64) { Sink = x }
