//go:build !race

package main

// raceDetectorOn is false in a normal build: wall-clock deadlines assert the real,
// uninstrumented budget. See race_on_test.go.
const raceDetectorOn = false
