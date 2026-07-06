//go:build race

package server_test

// raceDetectorOn reports whether the test binary was built with -race. It lets the
// timing-sensitive perf/latency/load-budget probes (VAL-REPORT-001, VAL-DESIRED-001,
// PROTO-003) be quarantined from the race lane VISIBLY (a printed t.Skip reason)
// rather than flaking on a loaded box — race instrumentation inflates wall-clock
// ~10x and guarantees a latency-budget violation that says nothing about races.
// See CLAUDE.md rule 10 and VAL-TEST-006. Mirrors internal/tui/race_on_test.go.
const raceDetectorOn = true
