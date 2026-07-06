package tui

// Efficiency Streak Flame (UX backlog #3).
//
// Persist a tiny "did you show up and stay frugal" state in its OWN json file
// under the tool config dir (~/.config/tokenomics/streak.json) — deliberately
// SEPARATE from profile.json so this feature owns its schema and can evolve
// without touching the questionnaire profile. The state counts CONSECUTIVE
// calendar days the user opened the tool while HOLDING their efficiency bar
// (rating ≥ baseline, or under a burn target — the caller decides and passes a
// single `held` bool). The streak upgrades a rendered flame at 7 / 30 / 100
// days and visibly CRACKS when the user skips a day or regresses below the bar.
//
// All persistence routes through core/safeio, so the write is structurally
// confined to the tool config dir (AGENTS.md hard rule #1) and can never land
// in a harness data directory. This file adds ONLY read/update/render helpers
// and its own state type; wiring it into the Model/header is a later stage.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"tokenomics/internal/core/safeio"
	"tokenomics/internal/core/snapshot"
)

// StreakFileName is this feature's fixed JSON file inside the tool config dir.
// It is intentionally NOT profile.json — the streak owns its own small file.
const StreakFileName = "streak.json"

// StreakSchemaVersion identifies the streak JSON contract. Bump it when the
// shape changes in a way a reader must notice.
const StreakSchemaVersion = "1"

// Streak tier thresholds (consecutive qualifying days). The flame upgrades as
// the current streak crosses each boundary; below the first it is an "ember".
const (
	StreakTierFlameDays   = 7
	StreakTierBlazeDays   = 30
	StreakTierInfernoDays = 100
)

// dayLayout is the civil-date (no time-of-day, no zone) key the state stores so
// "consecutive days" is a pure calendar comparison, independent of clock time.
const dayLayout = "2006-01-02"

// StreakState is the persisted efficiency-streak state. It lives in its own file
// (StreakFileName) under the config dir. Field order is fixed for deterministic
// JSON. All fields degrade to a sensible zero value, so a missing/blank file is
// a valid "no streak yet" state.
type StreakState struct {
	SchemaVersion string `json:"schema_version"`

	// LastActiveDay is the civil date (YYYY-MM-DD) of the most recent recorded
	// visit. Empty means the streak has never been recorded.
	LastActiveDay string `json:"last_active_day"`

	// Current is the length, in consecutive qualifying days, of the streak as of
	// LastActiveDay. Best is the longest streak ever reached (a keepsake that is
	// never reduced by a crack).
	Current int `json:"current"`
	Best    int `json:"best"`

	// Cracked is true when the most recent recorded visit BROKE the streak —
	// either the user skipped one or more days (a gap) or showed up but regressed
	// below the bar (held == false). It drives the cracked flame rendering and is
	// cleared on the next clean qualifying day.
	Cracked bool `json:"cracked"`

	// LastHeld records whether the bar was held on LastActiveDay (mostly for
	// display/debugging; the streak math derives from Current/Cracked).
	LastHeld bool `json:"last_held"`
}

// StreakTier is the rendered flame level derived from a current streak length.
type StreakTier int

const (
	// TierEmber is below the first threshold (getting started).
	TierEmber StreakTier = iota
	// TierFlame is ≥ 7 consecutive qualifying days.
	TierFlame
	// TierBlaze is ≥ 30 consecutive qualifying days.
	TierBlaze
	// TierInferno is ≥ 100 consecutive qualifying days.
	TierInferno
)

// Tier reports the flame tier for the state's current streak length.
func (s StreakState) Tier() StreakTier {
	switch {
	case s.Current >= StreakTierInfernoDays:
		return TierInferno
	case s.Current >= StreakTierBlazeDays:
		return TierBlaze
	case s.Current >= StreakTierFlameDays:
		return TierFlame
	default:
		return TierEmber
	}
}

// StreakHeldByRating is the default "did the user hold the bar today" predicate:
// the current optimization rating score is at or above a baseline score. The
// caller may instead compute `held` from a burn target (spend under a ceiling)
// and pass that to UpdateStreak — the streak math is agnostic to how held is
// decided.
func StreakHeldByRating(snap snapshot.Snapshot, baselineScore int) bool {
	return snap.Rating.Score >= baselineScore
}

// UpdateStreak advances a streak state for a visit on `now`, given whether the
// efficiency bar was held (`held`). It is a PURE function (no I/O): load the
// prior state, call this, then save the result.
//
// Rules, all keyed off the civil date of `now` vs prev.LastActiveDay:
//   - Same calendar day as the last visit: idempotent. Re-opening the tool
//     multiple times a day never double-counts. (If the bar is now held on a day
//     that was previously a same-day regress, the crack is healed and the day
//     counts — the user recovered within the day.)
//   - Next calendar day AND held: the streak extends by one; any crack heals.
//   - Next calendar day but NOT held (a regress): the streak CRACKS and resets
//     to 0 (the user showed up but slipped below the bar).
//   - A gap of two or more days (a skip): the streak CRACKS; it restarts at 1 if
//     the bar is held today, else 0.
//   - First ever visit: starts at 1 if held, else 0 (and cracked when not held).
//
// Best is ratcheted up to the largest Current ever seen and never reduced.
func UpdateStreak(prev StreakState, now time.Time, held bool) StreakState {
	today := now.UTC().Format(dayLayout)

	next := prev
	next.SchemaVersion = StreakSchemaVersion
	next.LastActiveDay = today
	next.LastHeld = held

	last, haveLast := parseDay(prev.LastActiveDay)

	switch {
	case !haveLast:
		// First recorded visit.
		if held {
			next.Current = 1
			next.Cracked = false
		} else {
			next.Current = 0
			next.Cracked = true
		}

	case sameDay(last, now):
		// Already recorded today — idempotent, except a within-day recovery: if the
		// day was a regress (streak at 0 / cracked) and the bar is now held, count
		// today as the (re)start of a streak and heal the crack.
		if held && (prev.Cracked || prev.Current == 0) {
			next.Current = maxInt(prev.Current, 1)
			next.Cracked = false
		}

	case dayGap(last, now) == 1:
		if held {
			next.Current = prev.Current + 1
			next.Cracked = false
		} else {
			// Showed up the very next day but slipped below the bar.
			next.Current = 0
			next.Cracked = true
		}

	default:
		// A skip of one or more full days.
		if held {
			next.Current = 1
		} else {
			next.Current = 0
		}
		next.Cracked = true
	}

	if next.Current > next.Best {
		next.Best = next.Current
	}
	return next
}

// LoadStreak reads the streak state from its file in the config dir. A missing
// file returns a zero StreakState and (false, nil): "no streak yet" is a normal,
// non-error condition, so the caller can treat it as a first run. A genuine read
// or parse error is returned so the caller can log it (best-effort) without
// crashing the UI.
func LoadStreak() (state StreakState, existed bool, err error) {
	path, err := safeio.ConfigPath(StreakFileName)
	if err != nil {
		return StreakState{}, false, err
	}
	data, err := safeio.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return StreakState{}, false, nil
		}
		return StreakState{}, false, err
	}
	if err := json.Unmarshal(data, &state); err != nil {
		return StreakState{}, false, fmt.Errorf("streak: parse %s: %w", path, err)
	}
	return state, true, nil
}

// SaveStreak writes the streak state to its file in the config dir as pretty
// JSON (0600 — user-scoped, no secrets). It stamps the schema version if unset.
// The write is confined to the config dir by safeio, so it can never land in a
// harness directory. It returns the absolute path written.
func SaveStreak(s StreakState) (string, error) {
	if s.SchemaVersion == "" {
		s.SchemaVersion = StreakSchemaVersion
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return "", fmt.Errorf("streak: encode: %w", err)
	}
	return safeio.WriteConfigFile(StreakFileName, data, 0o600)
}

// RecordStreakVisit is the one-call convenience the integrator should use at
// startup: it loads the prior state, advances it for a visit on `now` with the
// given `held` verdict, saves the result, and returns the NEW state to render.
// It is best-effort — a load/save error is returned alongside the freshly
// computed state so the flame can still render this session even if persistence
// fails (the caller may ignore the error).
func RecordStreakVisit(now time.Time, held bool) (StreakState, error) {
	prev, _, loadErr := LoadStreak()
	next := UpdateStreak(prev, now, held)
	if _, err := SaveStreak(next); err != nil {
		return next, err
	}
	return next, loadErr
}

// StreakFragment renders the flame fragment for placement beside the banner. It
// returns a compact, ANSI-styled string like "🔥 30d" whose glyph and color rise
// with the tier, and a cracked variant ("🔥̸ 4d ✗") when the last visit broke the
// streak. An empty/zero streak (never recorded, and never cracked) renders "" so
// a brand-new user shows nothing until they earn an ember. Styling reuses the
// package palette (dim/ok/warn/accent) and downsamples cleanly on no-color
// terminals.
func StreakFragment(s StreakState) string {
	if s.Current == 0 && !s.Cracked && s.LastActiveDay == "" {
		return ""
	}

	glyph := streakGlyph(s.Tier())
	days := fmt.Sprintf("%dd", s.Current)

	if s.Cracked {
		// A broken streak: the crack glyph (combining long solidus overlay) defaces
		// the flame and a trailing ✗ makes the regress unmistakable even where the
		// combining mark doesn't compose.
		body := glyph + "̸ " + days + " ✗"
		return warnStyle.Render(body)
	}

	body := glyph + " " + days
	switch s.Tier() {
	case TierInferno:
		return accentStyle.Render(body) // bold teal — the top achievement
	case TierBlaze:
		return warnStyle.Render(body) // amber — hot
	case TierFlame:
		return okStyle.Render(body) // green — established
	default:
		return dimStyle.Render(body) // ember — getting started
	}
}

// streakGlyph is the flame glyph for a tier: an ember spark below the first
// threshold, then one/two/three flames as the streak climbs.
func streakGlyph(t StreakTier) string {
	switch t {
	case TierInferno:
		return "🔥🔥🔥"
	case TierBlaze:
		return "🔥🔥"
	case TierFlame:
		return "🔥"
	default:
		return "✦"
	}
}

// StreakTooltip is an optional one-line human summary the integrator can surface
// in a help/status context (not required for the flame itself): the current and
// best streak plus a cracked note. Empty for a never-recorded streak.
func StreakTooltip(s StreakState) string {
	if s.Current == 0 && !s.Cracked && s.LastActiveDay == "" {
		return ""
	}
	base := fmt.Sprintf("efficiency streak: %d day(s) · best %d", s.Current, s.Best)
	if s.Cracked {
		return base + " · cracked (skipped or regressed)"
	}
	return base
}

// parseDay parses a stored civil-date key; ok is false for an empty/invalid one.
func parseDay(day string) (t time.Time, ok bool) {
	if day == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(dayLayout, day)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

// sameDay reports whether now (UTC) falls on the same civil date as the parsed
// day key `last`.
func sameDay(last, now time.Time) bool {
	return now.UTC().Format(dayLayout) == last.Format(dayLayout)
}

// dayGap returns the whole-calendar-day difference between the civil date of now
// (UTC) and the parsed day key `last`. 0 = same day, 1 = consecutive, ≥2 = skip.
// Negative (clock moved backward) is treated as a skip by callers via the
// default branch; it is returned as-is here.
func dayGap(last, now time.Time) int {
	nowDay, _ := time.Parse(dayLayout, now.UTC().Format(dayLayout))
	lastDay, _ := time.Parse(dayLayout, last.Format(dayLayout))
	return int(nowDay.Sub(lastDay).Hours() / 24)
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
