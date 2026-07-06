//go:build !race

package social

// importRaceEnabled: see import_race_on_test.go. False in every normal build,
// where the import latency-budget assertions run.
const importRaceEnabled = false
