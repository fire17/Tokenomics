package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"tokenomics/internal/core/profile"
)

// runProfile is the headless profile control surface (Goal 3b): read and write
// every user-facing preference the TUI settings screen and questionnaire manage
// — display knobs (banner font, colours, animation, hue) AND identity fields
// (baseline model/effort, driver) — without launching the TUI. It reads/writes
// the SAME ~/.config/tokenomics/profile.json the interactive app persists.
//
//	tokenomics profile [list]            — print the whole profile as JSON
//	tokenomics profile path              — print the profile.json path
//	tokenomics profile keys              — list every settable key
//	tokenomics profile get <key>         — print one value
//	tokenomics profile set <key> <value> — set a value and persist it (atomic, 0600)
//
// profileFields is the single EXTENSION POINT — add a line there when a new
// preference lands (standing "keep extending" directive).
func runProfile(args []string, stdout, stderr *os.File) int {
	sub := "list"
	if len(args) > 0 {
		sub = args[0]
	}

	switch sub {
	case "list", "dump":
		p, code, ok := loadProfileForRead(stderr)
		if !ok {
			return code
		}
		data, err := p.JSON()
		if err != nil {
			fmt.Fprintf(stderr, "profile: marshal: %v\n", err)
			return 1
		}
		fmt.Fprintln(stdout, string(data))
		return 0
	case "path":
		p, err := profile.Path()
		if err != nil {
			fmt.Fprintf(stderr, "profile: path: %v\n", err)
			return 1
		}
		fmt.Fprintln(stdout, p)
		return 0
	case "keys":
		for _, k := range profileKeys() {
			fmt.Fprintln(stdout, k)
		}
		return 0
	case "get":
		if len(args) < 2 {
			fmt.Fprintln(stderr, "usage: tokenomics profile get <key>")
			return 2
		}
		p, code, ok := loadProfileForRead(stderr)
		if !ok {
			return code
		}
		f, ok := profileFields[args[1]]
		if !ok {
			fmt.Fprintf(stderr, "profile: unknown key %q (see `tokenomics profile keys`)\n", args[1])
			return 2
		}
		fmt.Fprintln(stdout, f.get(p))
		return 0
	case "set":
		if len(args) < 3 {
			fmt.Fprintln(stderr, "usage: tokenomics profile set <key> <value>")
			return 2
		}
		f, ok := profileFields[args[1]]
		if !ok {
			fmt.Fprintf(stderr, "profile: unknown key %q (see `tokenomics profile keys`)\n", args[1])
			return 2
		}
		// Start from the saved profile, or an empty one on a fresh machine so
		// agents can configure preferences before the questionnaire has run.
		p, err := profile.Load()
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintf(stderr, "profile: load: %v\n", err)
			return 1
		}
		if err := f.set(&p, args[2]); err != nil {
			fmt.Fprintf(stderr, "profile: set %s: %v\n", args[1], err)
			return 2
		}
		if _, err := profile.Save(p, time.Now()); err != nil {
			fmt.Fprintf(stderr, "profile: write: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "set %s = %s\n", args[1], args[2])
		return 0
	default:
		fmt.Fprintf(stderr, "unknown profile subcommand %q (list|get|set|keys|path)\n", sub)
		return 2
	}
}

// loadProfileForRead loads the profile for a read command, treating a missing
// file as an empty profile (so `get`/`list` work on a fresh machine and simply
// report defaults). A genuinely unreadable/corrupt profile is a hard error.
func loadProfileForRead(stderr *os.File) (profile.Profile, int, bool) {
	p, err := profile.Load()
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return profile.Profile{}, 0, true
		}
		fmt.Fprintf(stderr, "profile: load: %v\n", err)
		return profile.Profile{}, 1, false
	}
	return p, 0, true
}

type profileField struct {
	kind string // string | int | float | bool | list
	get  func(profile.Profile) string
	set  func(*profile.Profile, string) error
}

func pfString(get func(profile.Profile) string, set func(*profile.Profile, string)) profileField {
	return profileField{"string", get, func(p *profile.Profile, v string) error { set(p, v); return nil }}
}

func pfInt(get func(profile.Profile) int, set func(*profile.Profile, int)) profileField {
	return profileField{
		"int",
		func(p profile.Profile) string { return strconv.Itoa(get(p)) },
		func(p *profile.Profile, v string) error {
			n, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil {
				return fmt.Errorf("%q is not an integer", v)
			}
			set(p, n)
			return nil
		},
	}
}

func pfFloat(get func(profile.Profile) float64, set func(*profile.Profile, float64)) profileField {
	return profileField{
		"float",
		func(p profile.Profile) string { return strconv.FormatFloat(get(p), 'g', -1, 64) },
		func(p *profile.Profile, v string) error {
			f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
			if err != nil {
				return fmt.Errorf("%q is not a number", v)
			}
			set(p, f)
			return nil
		},
	}
}

func pfBool(get func(profile.Profile) bool, set func(*profile.Profile, bool)) profileField {
	return profileField{
		"bool",
		func(p profile.Profile) string {
			if get(p) {
				return "true"
			}
			return "false"
		},
		func(p *profile.Profile, v string) error {
			switch strings.ToLower(strings.TrimSpace(v)) {
			case "true", "on", "yes", "1":
				set(p, true)
			case "false", "off", "no", "0":
				set(p, false)
			default:
				return fmt.Errorf("%q is not a boolean (use true/false)", v)
			}
			return nil
		},
	}
}

func pfList(get func(profile.Profile) []string, set func(*profile.Profile, []string)) profileField {
	return profileField{
		"list",
		func(p profile.Profile) string { return strings.Join(get(p), ",") },
		func(p *profile.Profile, v string) error {
			var out []string
			for _, s := range strings.Split(v, ",") {
				if s = strings.TrimSpace(s); s != "" {
					out = append(out, s)
				}
			}
			set(p, out)
			return nil
		},
	}
}

// profileFields is the registry of settable profile keys — the EXTENSION POINT.
// Identity/config fields and display/UI preferences alike, so an agent can drive
// everything the questionnaire and settings screen expose.
var profileFields = map[string]profileField{
	// Identity / economics config.
	"baseline_model":  pfString(func(p profile.Profile) string { return p.BaselineModel }, func(p *profile.Profile, v string) { p.BaselineModel = v }),
	"baseline_effort": pfString(func(p profile.Profile) string { return p.BaselineEffort }, func(p *profile.Profile, v string) { p.BaselineEffort = v }),
	"primary_driver":  pfString(func(p profile.Profile) string { return p.PrimaryDriver }, func(p *profile.Profile, v string) { p.PrimaryDriver = v }),
	"cross_harness":   pfString(func(p profile.Profile) string { return p.CrossHarness }, func(p *profile.Profile, v string) { p.CrossHarness = v }),
	"cross_frequency": pfString(func(p profile.Profile) string { return p.CrossFrequency }, func(p *profile.Profile, v string) { p.CrossFrequency = v }),
	"preferred_stack": pfList(func(p profile.Profile) []string { return p.PreferredStack }, func(p *profile.Profile, v []string) { p.PreferredStack = v }),
	// Display / UI preferences (the settings screen).
	"banner_font":         pfString(func(p profile.Profile) string { return p.BannerFont }, func(p *profile.Profile, v string) { p.BannerFont = v }),
	"status_mode":         pfInt(func(p profile.Profile) int { return p.StatusMode }, func(p *profile.Profile, v int) { p.StatusMode = v }),
	"banner_color_mode":   pfInt(func(p profile.Profile) int { return p.BannerColorMode }, func(p *profile.Profile, v int) { p.BannerColorMode = v }),
	"banner_dotted_i":     pfBool(func(p profile.Profile) bool { return p.BannerDottedI }, func(p *profile.Profile, v bool) { p.BannerDottedI = v }),
	"banner_prefix_idx":   pfInt(func(p profile.Profile) int { return p.BannerPrefixIdx }, func(p *profile.Profile, v int) { p.BannerPrefixIdx = v }),
	"anim_speed":          pfFloat(func(p profile.Profile) float64 { return p.AnimSpeed }, func(p *profile.Profile, v float64) { p.AnimSpeed = v }),
	"band_width":          pfFloat(func(p profile.Profile) float64 { return p.BandWidth }, func(p *profile.Profile, v float64) { p.BandWidth = v }),
	"band_offset":         pfFloat(func(p profile.Profile) float64 { return p.BandOffset }, func(p *profile.Profile, v float64) { p.BandOffset = v }),
	"hue_shift":           pfFloat(func(p profile.Profile) float64 { return p.HueShift }, func(p *profile.Profile, v float64) { p.HueShift = v }),
	"watch_interval_sec":  pfInt(func(p profile.Profile) int { return p.WatchIntervalSec }, func(p *profile.Profile, v int) { p.WatchIntervalSec = v }),
	"tip_index":           pfInt(func(p profile.Profile) int { return p.TipIndex }, func(p *profile.Profile, v int) { p.TipIndex = v }),
	"tips_disabled":       pfBool(func(p profile.Profile) bool { return p.TipsDisabled }, func(p *profile.Profile, v bool) { p.TipsDisabled = v }),
	"first_run_card_seen": pfBool(func(p profile.Profile) bool { return p.FirstRunCardSeen }, func(p *profile.Profile, v bool) { p.FirstRunCardSeen = v }),
}

func profileKeys() []string {
	keys := make([]string, 0, len(profileFields))
	for k := range profileFields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
