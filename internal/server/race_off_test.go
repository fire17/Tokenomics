//go:build !race

package server_test

// raceDetectorOn is false in every normal (non -race) build, where the full
// perf/latency/load-budget suite runs. See race_on_test.go.
const raceDetectorOn = false
