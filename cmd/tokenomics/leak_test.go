//go:build leak

package main

import (
	"context"
	"os"
	"runtime"
	"testing"
	"time"

	"tokenomics/internal/core/engine"
)

// VAL-TEST-007: the leak gate asserts the NET goroutine and file-descriptor delta
// after engine.Assemble + a CLI run is 0 — subtracting known long-lived runtime
// goroutines (handled by warming them up before the baseline), polling a
// settle-and-retry window (runtime.GC + up to 2s) before comparing, and skipping
// the fd check on Windows (platform seam) while still running the goroutine check.
//
// This lives behind `//go:build leak` so it runs only under `make leak`
// (go test -tags leak), keeping the default lane fast.
func TestLeak_AssembleAndRun_NetDeltaZero(t *testing.T) {
	// Warm up: one full Assemble + CLI run so lazy/one-time runtime goroutines and
	// fds (the allowlist) are already up before we snapshot the baseline.
	doLeakWork(t)
	runtime.GC()
	time.Sleep(100 * time.Millisecond)

	g0 := runtime.NumGoroutine()
	f0, fdOK := openFDs()

	// Do the work several more times — a per-run leak would accumulate.
	for i := 0; i < 5; i++ {
		doLeakWork(t)
	}

	// Settle-and-retry: background/lazy-singleton goroutines wind down asynchronously.
	deadline := time.Now().Add(2 * time.Second)
	g1 := runtime.NumGoroutine()
	for g1 > g0 && time.Now().Before(deadline) {
		runtime.GC()
		time.Sleep(50 * time.Millisecond)
		g1 = runtime.NumGoroutine()
	}
	if g1 > g0 {
		t.Errorf("goroutine leak: net delta %d (%d -> %d) after Assemble+Run", g1-g0, g0, g1)
	}

	if fdOK {
		f1, _ := openFDs()
		if f1 > f0 {
			t.Errorf("fd leak: net delta %d (%d -> %d) after Assemble+Run", f1-f0, f0, f1)
		}
	} else {
		t.Log("fd check skipped on this platform (windows seam); goroutine check still enforced")
	}
}

// doLeakWork exercises both surfaces the gate governs: a direct engine.Assemble
// and a full headless CLI run() (config load → assemble → JSON encode → exit).
func doLeakWork(t *testing.T) {
	t.Helper()
	hermeticHome(t)
	if _, err := engine.Assemble(context.Background(), engine.Options{
		ToolVersion: "leak",
		Now:         time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("assemble: %v", err)
	}
	if code, _, _ := captureRun(t, "--json", "--dev=false"); code != 0 {
		t.Fatalf("cli run exit = %d, want 0", code)
	}
}

// openFDs counts this process's open file descriptors. It is a unix seam: /dev/fd
// (darwin/bsd) or /proc/self/fd (linux). On a platform without either (windows)
// it returns ok=false so the caller skips the fd assertion.
func openFDs() (int, bool) {
	for _, dir := range []string{"/proc/self/fd", "/dev/fd"} {
		if entries, err := os.ReadDir(dir); err == nil {
			return len(entries), true
		}
	}
	return 0, false
}
