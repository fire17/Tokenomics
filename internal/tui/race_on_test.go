//go:build race

package tui

// raceDetectorOn reports whether the test binary was built with -race. It lets a
// specific heavy teatest be quarantined from the race lane VISIBLY (a printed
// t.Skip reason + a flaky.md entry) rather than silently, while still running in
// every other lane. See flaky.md and VAL-TEST-006/013.
const raceDetectorOn = true
