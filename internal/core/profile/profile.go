package profile

import (
	"encoding/json"
	"fmt"
	"os"
	"time"

	"tokenomics/internal/core/safeio"
)

// SchemaVersion identifies the profile JSON contract version. Bump it when the
// shape changes in a way a reader must notice.
const SchemaVersion = "1"

// FileName is the profile's fixed name inside the tool config dir.
const FileName = "profile.json"

// Source records whether a per-harness auth/plan value was auto-detected or
// selected manually by the user (the AUTH-001 manual fallback).
const (
	SourceDetected = "detected"
	SourceManual   = "manual"
)

// HarnessAuth captures one harness's auth mode + plan as surfaced/answered in
// the questionnaire (VAL-QA-AUTH-001). Source distinguishes auto-detected values
// from manually selected ones. No secret value is ever stored here.
type HarnessAuth struct {
	Name     string `json:"name"`
	AuthMode string `json:"auth_mode"`
	Plan     string `json:"plan"`
	Source   string `json:"source"`
}

// Profile is the persisted answers of the first-run questionnaire. It is the
// handoff schema other milestones (headless policy, dashboard personalization)
// read. Field order is fixed for stable, deterministic JSON.
type Profile struct {
	SchemaVersion string    `json:"schema_version"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`

	// BaselineModel and BaselineEffort are the user's usual model + effort
	// (VAL-QA-SELECT-001), single-selected from the core-ranked daily drivers.
	BaselineModel  string `json:"baseline_model"`
	BaselineEffort string `json:"baseline_effort"`

	// PreferredStack is the user's preferred model/tool stack in their chosen
	// priority order (VAL-QA-REORDER-001) — persisted in the reordered order,
	// not the input/default order.
	PreferredStack []string `json:"preferred_stack"`

	// PrimaryDriver is the harness the user reaches for first ("claude" or
	// "codex"). CrossHarness is the OTHER harness the conditional follow-up asks
	// about, and CrossFrequency is how often they use it (VAL-QA-COND-001).
	PrimaryDriver  string `json:"primary_driver"`
	CrossHarness   string `json:"cross_harness"`
	CrossFrequency string `json:"cross_frequency"`

	// Harnesses is the per-harness auth mode + plan, auto-detected where possible
	// and manually selected where detection returned "unknown" (VAL-QA-AUTH-001).
	Harnesses []HarnessAuth `json:"harnesses"`

	// BannerFont is the chosen FIGlet banner font (persisted from the --font flag
	// or the live 'f'-key toggle). Empty means "use the tool default"; the frontend
	// validates it and falls back safely for an unknown value.
	BannerFont string `json:"banner_font,omitempty"`

	// StatusMode is the chosen bottom-status-line mode (0 next-best-action,
	// 1 live-value, 2 context), persisted from the live cycle key so the user's
	// favorite becomes the default across launches. Out-of-range values are
	// normalized by the frontend.
	StatusMode int `json:"status_mode,omitempty"`

	// BannerColorMode is the chosen banner color mode (0 static cyan→purple [default],
	// 1 dynamic score-band, 2+ animated), persisted from the live color-cycle key so
	// the user's favorite becomes the default across launches. Out-of-range values are
	// normalized by the frontend.
	BannerColorMode int `json:"banner_color_mode,omitempty"`

	// TipIndex is the rotating bottom-cluster tip cursor, persisted from the live
	// 'T' (next tip) key so rotation is deterministic and CONTINUES across launches
	// rather than being random per run. The frontend wraps it modulo the tip count.
	TipIndex int `json:"tip_index,omitempty"`

	// TipsDisabled, when true, hides the rotating bottom-cluster tips line entirely
	// (the 'H' key toggles + persists this; 'T' advances to the next tip). Off by
	// default, so tips show for new users.
	TipsDisabled bool `json:"tips_disabled,omitempty"`

	// ---- Settings screen (#52) persisted preferences ----

	// BannerDottedI persists the banner WORDMARK toggle (Tokenomics ↔ Tokenomïcs),
	// previously live-only ('i' key). Off by default.
	BannerDottedI bool `json:"banner_dotted_i,omitempty"`

	// BannerPrefixIdx persists the decorative banner PREFIX glyph index (0 = none),
	// previously live-only ('t' key). The frontend wraps it modulo the glyph count.
	BannerPrefixIdx int `json:"banner_prefix_idx,omitempty"`

	// AnimSpeed persists the banner animation SPEED multiplier (1.0 = default ~15fps).
	// 0/unset is normalized to 1.0 by the frontend (like the other omitempty knobs).
	AnimSpeed float64 `json:"anim_speed,omitempty"`

	// BandWidth persists the LEGACY gradient score-band WIDTH on the 0..1 rainbow axis
	// (superseded by BandOffset). It is retained ONLY for best-effort back-compat: when
	// BandOffset is unset (0) but a legacy non-default BandWidth exists, the frontend
	// seeds the signed offset from it via gradient.OffsetForWidth. New writes go to
	// BandOffset. 0/unset normalizes to gradient.NarrowBandWidth (~1/6).
	BandWidth float64 `json:"band_width,omitempty"`

	// BandOffset persists the SIGNED, CENTERED gradient band-width offset (the settings
	// source of truth, #52/#8): 0 = default/center (+0%), negative pulls the score-band
	// colors CLOSER together, positive spreads them FARTHER apart, over the full ±3
	// (±300%) range. 0/unset reads as the center default; supersedes BandWidth.
	BandOffset float64 `json:"band_offset,omitempty"`

	// HueShift persists the SIGNED, CENTERED banner HUE-SHIFT in DEGREES (#9): 0 =
	// default/center (+0°, a HARD IDENTITY — today's exact colors), negative rotates every
	// banner color counter-clockwise around the wheel, positive clockwise, over the full
	// ±180° range. It applies GLOBALLY to every banner color mode. 0/unset reads as the
	// identity default.
	HueShift float64 `json:"hue_shift,omitempty"`

	// WatchIntervalSec persists how often watch mode ('w') reloads data, in seconds.
	// 0/unset falls back to the built-in default via the frontend's effectiveInterval.
	WatchIntervalSec int `json:"watch_interval_sec,omitempty"`
	// FirstRunCardSeen, when true, suppresses the first-run Quick-Wins triage card
	// (#2) — it is set the first time the user dismisses the card so the onboarding
	// card shows once, not on every launch. Off by default so new users see it.
	FirstRunCardSeen bool `json:"first_run_card_seen,omitempty"`

	// UsageMix is the per-user activity-mix vector: section id → dollar-share weight
	// of the Platonic Context Bar (the sections in econ.DefaultSections). It is the
	// DATA HOME for the three-tier weighting (population default → per-user → manual):
	// empty/unset means "use the population default", a populated map re-weights the
	// bar via econ.SectionsFromMix. Forward-tolerant + omitempty, so an older
	// profile.json without it loads unchanged and needs no migration.
	//
	// ponytail: populated today only by a manual edit; the background-analysis writer
	// that derives these weights from real usage traces is a later hook that writes
	// this same map — no schema change when it lands.
	UsageMix map[string]float64 `json:"usage_mix,omitempty"`
}

// Path returns the profile's absolute path inside the tool config dir
// (~/.config/tokenomics/profile.json, honoring $XDG_CONFIG_HOME). It does not
// create anything. It errors only if the config dir cannot be resolved.
func Path() (string, error) {
	return safeio.ConfigPath(FileName)
}

// Exists reports whether a saved profile is present. A resolution error or a
// missing file reports false — the caller treats that as "first run" and
// launches the questionnaire.
func Exists() bool {
	path, err := Path()
	if err != nil {
		return false
	}
	_, err = os.Stat(path)
	return err == nil
}

// Load reads and decodes the saved profile from the tool config dir. A missing
// file returns fs.ErrNotExist (wrapped) so callers can branch on first-run.
func Load() (Profile, error) {
	path, err := Path()
	if err != nil {
		return Profile{}, err
	}
	data, err := safeio.ReadFile(path)
	if err != nil {
		return Profile{}, err
	}
	return Parse(data)
}

// Parse decodes a profile from its JSON form. Every load funnels through here,
// so the migration seam runs on this path (in memory only): a newer/unrecognized
// schema_version is preserved-and-warned, never discarded; garbage falls through
// to the malformed-document error below.
func Parse(data []byte) (Profile, error) {
	migrated, _, mErr := Migrate(data)
	if mErr != nil {
		return Profile{}, mErr
	}
	var p Profile
	if err := json.Unmarshal(migrated, &p); err != nil {
		return Profile{}, fmt.Errorf("profile: parse: %w", err)
	}
	// Stamp the current schema on an unstamped profile so a loaded profile always
	// reports which contract it satisfies (in memory only — never a disk rewrite;
	// only the user-initiated Save persists this).
	if p.SchemaVersion == "" {
		p.SchemaVersion = SchemaVersion
	}
	return p, nil
}

// Save writes the profile to the tool config dir as pretty JSON (0600 — the
// profile carries no secrets but is user-scoped), returning the absolute path
// written. It stamps SchemaVersion and the CreatedAt/UpdatedAt timestamps from
// now if they are unset. The write is confined to the config dir by safeio, so
// it can never land in a harness directory.
func Save(p Profile, now time.Time) (string, error) {
	if p.SchemaVersion == "" {
		p.SchemaVersion = SchemaVersion
	}
	if p.CreatedAt.IsZero() {
		p.CreatedAt = now.UTC()
	}
	p.UpdatedAt = now.UTC()

	data, err := p.JSON()
	if err != nil {
		return "", err
	}
	return safeio.WriteConfigFile(FileName, data, 0o600)
}

// JSON returns the deterministic, indented JSON encoding of the profile.
func (p Profile) JSON() ([]byte, error) {
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("profile: encode: %w", err)
	}
	return data, nil
}
