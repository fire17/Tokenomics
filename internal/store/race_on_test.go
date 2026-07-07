//go:build race

package store

// raceDetectorOn reports whether the test binary was built with -race. It lets
// wall-clock perf-floor assertions (VAL-SEC-007) skip under -race, where the
// detector's instrumentation inflates timings (CLAUDE.md rule 10). Mirrors
// internal/server's race_on/off split.
const raceDetectorOn = true
