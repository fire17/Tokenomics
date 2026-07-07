package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"tokenomics/internal/core/registry"
)

// runRecsAdd is the headless recommendation-AUTHORING control surface (Goal 3b:
// every TUI capability drivable from the CLI, so an agent never has to open the
// interactive form). It is the non-interactive twin of the `--author` flag / the
// recs-menu 'a' key: it assembles a registry.Recommendation from flags and
// persists it through the SAME authorSave seam the TUI uses (usercatalog.Add →
// NormalizeAuthored → registry.Validate → shipped-id/duplicate collision guard →
// safeio-atomic Save). Validation and collision policy are REUSED, never
// reimplemented, so a CLI-authored rec is byte-identical to a TUI-authored one and
// flows through recs/compare/projection with no engine change.
//
//	tokenomics recs add --title T --multiplier M [--description D] [--id ID]
//	    [--category C] [--confidence low|medium|high] [--use-case U] [--url URL]
//	    [--multiplier-min LO --multiplier-max HI] [--json]
//
// Exit: 0 saved · 2 usage / validation / collision (registry.Validate or
// usercatalog.Add's own message is surfaced). Per-harness setup scripts are
// interactive-only (the `--author` form) and are intentionally not exposed as
// flags; an authored rec with no setup block is valid and matches a TUI rec whose
// setup fields were left blank.
func runRecsAdd(args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("recs add", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		title      = fs.String("title", "", "recommendation title (required); its slug becomes the id when --id is omitted")
		id         = fs.String("id", "", "explicit rec id slug (optional; derived from --title when omitted)")
		desc       = fs.String("description", "", "what it is (required)")
		useCase    = fs.String("use-case", "", "when to reach for it (optional)")
		scope      = fs.String("scope", "", "short display one-liner: what the saving applies to (optional)")
		urlFlag    = fs.String("url", "", "home / docs URL (optional)")
		category   = fs.String("category", "", `category (default "authored"): method|skill|super-tool|extended|authored`)
		confidence = fs.String("confidence", "", `confidence (default "low"): low|medium|high`)
		mult       = fs.Float64("multiplier", 0, "tokenomics multiplier point value, must be > 0 (required)")
		multMin    = fs.Float64("multiplier-min", 0, "uncertainty band low bound (optional; requires --multiplier-max)")
		multMax    = fs.Float64("multiplier-max", 0, "uncertainty band high bound (optional; requires --multiplier-min)")
		asJSON     = fs.Bool("json", false, "print the saved recommendation as JSON")
	)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: tokenomics recs add --title T --multiplier M [flags]")
		fmt.Fprintln(stderr, "\nAuthor a new local recommendation (headless twin of --author / the recs-menu 'a' key).")
		fmt.Fprintln(stderr, "The drafted rec is validated and saved to the authored-recs store, then appears in")
		fmt.Fprintln(stderr, "recs / compare / projection on the next run.")
		fmt.Fprintln(stderr, "\nFlags:")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	// Mirror tui.buildRec exactly: the multiplier point value drives
	// EffectiveMultiplier, Source is "authored", and the three mock action-options
	// match the TUI form so a CLI rec is indistinguishable from an interactive one.
	rec := registry.Recommendation{
		ID:                  strings.TrimSpace(*id),
		Title:               strings.TrimSpace(*title),
		Category:            *category,
		Description:         strings.TrimSpace(*desc),
		UseCase:             strings.TrimSpace(*useCase),
		Scope:               strings.TrimSpace(*scope),
		URL:                 strings.TrimSpace(*urlFlag),
		EffectiveMultiplier: *mult,
		MultiplierMin:       *multMin,
		MultiplierMax:       *multMax,
		Confidence:          *confidence,
		Source:              "authored",
		ActionOptions: []string{
			"View details",
			"Install, prep & enable (mock)",
			"Mark as active (mock)",
		},
	}

	// authorSave is the exact persister the interactive author flow uses
	// (main.go): usercatalog.Add fills authored defaults, runs the shared
	// registry.Validate gate, and refuses a shipped-id or already-authored
	// collision. Any failure is user-input / usage class → exit 2.
	path, err := authorSave(rec)
	if err != nil {
		fmt.Fprintf(stderr, "recs add: %v\n", err)
		return 2
	}

	// Mirror the store's normalization on a local copy for an honest saved-rec
	// echo (id derived from the title, category/confidence/rank defaults filled) —
	// display only, via the same registry method usercatalog.Add already applied.
	rec.NormalizeAuthored()
	if *asJSON {
		data, merr := json.MarshalIndent(rec, "", "  ")
		if merr != nil {
			fmt.Fprintf(stderr, "recs add: encode: %v\n", merr)
			return 1
		}
		fmt.Fprintln(stdout, string(data))
		return 0
	}
	fmt.Fprintf(stdout, "recommendation %q saved to %s\nrun `tokenomics` to see it in the recommendations menu\n", rec.ID, path)
	return 0
}
