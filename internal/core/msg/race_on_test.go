//go:build race

package msg

// raceDetectorEnabled reports the instrumented -race build: perf-budget
// ASSERTIONS are skipped there (the detector multiplies marshal-heavy paths
// ~5-15x, measuring the instrumentation, not the product). The budgets are
// asserted by the normal `go test` run; -race gates correctness (P24).
const raceDetectorEnabled = true
