//go:build !race

package store

// raceDetectorOn is false in every normal (non -race) build, where the full
// perf-floor assertions run. See race_on_test.go.
const raceDetectorOn = false
