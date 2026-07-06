//go:build !race

package tui

// raceDetectorOn is false in every normal (non -race) build, where the full
// teatest suite runs. See race_on_test.go.
const raceDetectorOn = false
