//go:build race

package social

// importRaceEnabled reports the instrumented -race build. The import
// latency-budget assertions (VAL-IMPORT-021) skip under -race because the race
// detector inflates wall-clock timings; correctness stays race-gated in every
// other test. Mirrors internal/core/msg's race_on/off split.
const importRaceEnabled = true
