//go:build race

package main

// raceDetectorOn reports whether the test binary was built with -race. The detector
// serializes and instruments every memory access, which inflates wall-clock waits by
// roughly an order of magnitude — so tests that wait on a real end-to-end pipeline
// (agent loop → SSE nudge → apply → report) must scale their deadlines rather than
// assert the uninstrumented budget and flake. Mirrors internal/store and
// internal/server's race_on/off split (CLAUDE.md rule 10).
const raceDetectorOn = true
