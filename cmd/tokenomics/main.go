// Command tokenomics is the single static-binary entrypoint. It assembles the
// core snapshot and renders it through one of two frontends that consume the
// same value (VAL-ARCH-002/003): the Charm TUI (default) or headless JSON
// (--json). It owns flag parsing only; all economics live in the core engine.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/charmbracelet/x/term"

	"tokenomics/internal/core/config"
	"tokenomics/internal/core/engine"
	"tokenomics/internal/core/profile"
	"tokenomics/internal/core/registry"
	"tokenomics/internal/core/snapshot"
	"tokenomics/internal/core/usercatalog"
	"tokenomics/internal/tui"
	ver "tokenomics/internal/version"
)

// authorSave persists a locally-authored recommendation through the
// safeio/usercatalog store (LOCAL RECOMMENDATION AUTHORING): load the authored
// store, Add the new rec (validated + collision-guarded), and write it back
// atomically, returning the absolute path. It is the seam both the --author flag
// and the in-TUI 'a'-key form persist through.
func authorSave(rec registry.Recommendation) (string, error) {
	s, err := usercatalog.Load()
	if err != nil {
		return "", err
	}
	if err := s.Add(rec); err != nil {
		return "", err
	}
	return usercatalog.Save(s)
}

// version is the release string shown by --version, in the dashboard System panel,
// and as the reload banner's version. It defaults to the single source of truth
// (internal/version.Version) so all three agree, and stays overridable at build
// time: -ldflags "-X main.version=1.2.3".
var version = ver.Version

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr *os.File) int {
	// Headless subcommands (VAL-HEADLESS-001/002/003): `report` and `policy` are
	// non-interactive by construction and dispatch before any flag/TTY logic, so
	// they never prompt and are safe under a pipe. A leading flag (e.g. --json)
	// falls through to the classic flag-based behavior below (back-compat).
	if code, handled := dispatchHeadless(args, stdout, stderr); handled {
		return code
	}

	fs := flag.NewFlagSet("tokenomics", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var (
		showVersion   bool
		showHelp      bool
		asJSON        bool
		tuiMode       bool
		inlineMode    bool
		reconfigure   bool
		provider      string
		font          string
		watch         bool
		dev           bool
		resumeView    string
		reloaded      bool
		dynamicColors bool
		authorRec     bool
	)
	fs.BoolVar(&showVersion, "version", false, "print version and exit")
	fs.BoolVar(&showHelp, "help", false, "print help and exit")
	fs.BoolVar(&showHelp, "h", false, "print help and exit (shorthand)")
	fs.BoolVar(&asJSON, "json", false, "print the snapshot as JSON (headless contract) and exit")
	fs.BoolVar(&tuiMode, "tui", false, "force the fullscreen (alt-screen) dashboard")
	fs.BoolVar(&inlineMode, "inline", false, "force the inline (scrolling) dashboard")
	fs.BoolVar(&reconfigure, "reconfigure", false, "re-run the first-run setup questionnaire")
	fs.BoolVar(&reconfigure, "init", false, "re-run the first-run setup questionnaire (alias)")
	fs.StringVar(&provider, "provider", "native", "usage data provider: native (default) or ccusage")
	fs.StringVar(&font, "font", "", "banner FIGlet font (e.g. alligator2, roman); unknown → safe fallback")
	fs.BoolVar(&watch, "watch", false, "start the dashboard in watch mode (live refresh; toggle with 'w')")
	fs.BoolVar(&dev, "dev", true, "dev-mode auto-reload (re-exec) when the binary is rebuilt — ON by default in the feel-test phase (ctrl+r toggles at runtime; pass --dev=false to disable)")
	fs.StringVar(&resumeView, "resume-view", "", "reopen this view after a dev-mode reload (internal: dashboard|menu|compare|rating)")
	fs.BoolVar(&reloaded, "reloaded", false, "internal: mark this process as a dev-mode reload (shows the ~20s reload banner)")
	fs.BoolVar(&dynamicColors, "dynamic-colors", false, "start with the dynamic score-band banner gradient (toggle at runtime with 'C'; default is the static cyan→purple)")
	fs.BoolVar(&authorRec, "author", false, "author a new local recommendation (also reachable with 'a' in the recs menu)")
	fs.BoolVar(&authorRec, "author-rec", false, "author a new local recommendation (alias)")
	fs.Usage = func() { usage(stderr, fs) }

	if err := fs.Parse(args); err != nil {
		// flag already printed the error + usage.
		return 2
	}

	if tuiMode && inlineMode {
		fmt.Fprintln(stderr, "tokenomics: --tui and --inline are mutually exclusive")
		return 2
	}

	if showHelp {
		usage(stdout, fs)
		return 0
	}
	if showVersion {
		fmt.Fprintf(stdout, "tokenomics %s (%s %s/%s)\n", version, runtime.Version(), runtime.GOOS, runtime.GOARCH)
		return 0
	}

	cfg, _, err := config.LoadOrDefault(config.UserConfigPath())
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics: config error: %v\n", err)
		return 1
	}

	snap, err := engine.Assemble(context.Background(), engine.Options{
		ToolVersion:    version,
		Config:         cfg,
		DataProviderID: provider,
	})
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics: %v\n", err)
		return 1
	}

	if asJSON {
		data, err := snap.JSON()
		if err != nil {
			fmt.Fprintf(stderr, "tokenomics: encode: %v\n", err)
			return 1
		}
		fmt.Fprintln(stdout, string(data))
		return 0
	}

	// LOCAL RECOMMENDATION AUTHORING (--author / --author-rec): run the standalone
	// authoring form and exit. It needs an interactive TTY (we cannot drive a form
	// on a pipe); the drafted rec is validated and persisted to the safeio-guarded
	// authored-recs store, then it shows up in recs/compare/projection on the next
	// run through the existing open-closed catalog seam.
	if authorRec {
		if !term.IsTerminal(stdout.Fd()) {
			fmt.Fprintln(stderr, "tokenomics: --author needs an interactive terminal")
			return 2
		}
		res, err := tui.RunRecAuthor(authorSave, os.Stdin, stdout)
		if err != nil {
			fmt.Fprintf(stderr, "tokenomics: author: %v\n", err)
			return 1
		}
		if res.Aborted() {
			fmt.Fprintln(stdout, "authoring canceled — nothing saved")
			return 0
		}
		fmt.Fprintf(stdout, "recommendation saved to %s\nrun `tokenomics` to see it in the recommendations menu\n", res.SavedPath())
		return 0
	}

	// First-run setup questionnaire (VAL-QA-FLOW-001): launch it when no profile
	// exists yet, or when --reconfigure/--init is passed, but only when we can
	// actually prompt (interactive TTY — piped/non-TTY runs skip it and show the
	// dashboard). After setup the tool exits; the next run shows the dashboard.
	if shouldRunQuestionnaire(profile.Exists(), reconfigure, term.IsTerminal(stdout.Fd())) {
		save := func(p profile.Profile) (string, error) { return profile.Save(p, time.Now()) }
		res, err := tui.RunQuestionnaire(snap, save, os.Stdin, stdout)
		if err != nil {
			fmt.Fprintf(stderr, "tokenomics: questionnaire: %v\n", err)
			return 1
		}
		if res.Aborted {
			fmt.Fprintln(stdout, "setup canceled — no profile saved")
			return 0
		}
		fmt.Fprintf(stdout, "profile saved to %s\nrun `tokenomics` again to see your dashboard\n", res.SavedPath)
		return 0
	}

	// Banner font: the --font flag wins; otherwise the saved profile preference;
	// otherwise the tool default. The frontend validates the name and falls back
	// safely, so an unknown value never crashes. saveFont persists a live font
	// change (the 'f' key) back to the profile under the tool's own config dir.
	bannerFont := resolveBannerFont(font)
	saveFont := func(name string) error {
		p, err := profile.Load()
		if err != nil {
			p = profile.Profile{} // no profile yet → start a minimal one
		}
		p.BannerFont = name
		_, err = profile.Save(p, time.Now())
		return err
	}

	// Bottom status-line mode: seeded from the saved profile, and persisted back on
	// the '.' cycle key so the user's pick becomes the default across launches.
	statusMode := 0
	if p, err := profile.Load(); err == nil {
		statusMode = p.StatusMode
	}
	saveStatusMode := func(mode int) error {
		p, err := profile.Load()
		if err != nil {
			p = profile.Profile{}
		}
		p.StatusMode = mode
		_, err = profile.Save(p, time.Now())
		return err
	}

	// Banner color mode: seeded from the profile, persisted back on the 'C' cycle key
	// so the user's pick becomes the default across launches (#44/#45).
	bannerColorMode := 0
	if p, err := profile.Load(); err == nil {
		bannerColorMode = p.BannerColorMode
	}
	// --dynamic-colors forces the dynamic score-band mode on for this launch (the 'C'
	// key still cycles at runtime; the persisted profile default is otherwise honored).
	if dynamicColors {
		bannerColorMode = 1
	}
	saveBannerColorMode := func(mode int) error {
		p, err := profile.Load()
		if err != nil {
			p = profile.Profile{}
		}
		p.BannerColorMode = mode
		_, err = profile.Save(p, time.Now())
		return err
	}

	// Tips: rotating feature-hint cursor + hidden flag, seeded from the profile and
	// persisted on the 'T' (next tip) / 'H' (hide) keys so the rotation continues and
	// the hidden choice sticks across launches (#35).
	tipIndex := 0
	tipsDisabled := false
	if p, err := profile.Load(); err == nil {
		tipIndex = p.TipIndex
		tipsDisabled = p.TipsDisabled
	}
	saveTipIndex := func(idx int) error {
		p, err := profile.Load()
		if err != nil {
			p = profile.Profile{}
		}
		p.TipIndex = idx
		_, err = profile.Save(p, time.Now())
		return err
	}
	saveTipsDisabled := func(disabled bool) error {
		p, err := profile.Load()
		if err != nil {
			p = profile.Profile{}
		}
		p.TipsDisabled = disabled
		_, err = profile.Save(p, time.Now())
		return err
	}

	// Settings screen (#52): seed the previously live-only banner toggles (ï wordmark,
	// prefix glyph) and the two new controls (anim speed, band width) + the watch
	// interval from the profile, and persist each change back — mirroring the
	// StatusMode/BannerColorMode seed/save pattern above.
	bannerDottedI := false
	bannerPrefixIdx := 0
	animSpeed := 0.0
	bandWidth := 0.0
	bandOffset := 0.0
	hueShift := 0.0
	watchIntervalSec := 0
	if p, err := profile.Load(); err == nil {
		bannerDottedI = p.BannerDottedI
		bannerPrefixIdx = p.BannerPrefixIdx
		animSpeed = p.AnimSpeed
		bandWidth = p.BandWidth // legacy, migrated to the signed offset by the frontend
		bandOffset = p.BandOffset
		hueShift = p.HueShift
		watchIntervalSec = p.WatchIntervalSec
	}
	saveBannerDottedI := func(v bool) error {
		p, err := profile.Load()
		if err != nil {
			p = profile.Profile{}
		}
		p.BannerDottedI = v
		_, err = profile.Save(p, time.Now())
		return err
	}
	saveBannerPrefixIdx := func(v int) error {
		p, err := profile.Load()
		if err != nil {
			p = profile.Profile{}
		}
		p.BannerPrefixIdx = v
		_, err = profile.Save(p, time.Now())
		return err
	}
	saveAnimSpeed := func(v float64) error {
		p, err := profile.Load()
		if err != nil {
			p = profile.Profile{}
		}
		p.AnimSpeed = v
		_, err = profile.Save(p, time.Now())
		return err
	}
	saveBandOffset := func(v float64) error {
		p, err := profile.Load()
		if err != nil {
			p = profile.Profile{}
		}
		p.BandOffset = v
		_, err = profile.Save(p, time.Now())
		return err
	}
	saveHueShift := func(v float64) error {
		p, err := profile.Load()
		if err != nil {
			p = profile.Profile{}
		}
		p.HueShift = v
		_, err = profile.Save(p, time.Now())
		return err
	}
	saveWatchInterval := func(sec int) error {
		p, err := profile.Load()
		if err != nil {
			p = profile.Profile{}
		}
		p.WatchIntervalSec = sec
		_, err = profile.Save(p, time.Now())
		return err
	}

	// #2 First-Run Quick-Wins card: show it once (until the user dismisses it), seeded
	// from the profile and persisted back so it does not reappear every launch.
	firstRunSeen := false
	if p, err := profile.Load(); err == nil {
		firstRunSeen = p.FirstRunCardSeen
	}
	saveFirstRunCardSeen := func(seen bool) error {
		p, err := profile.Load()
		if err != nil {
			p = profile.Profile{}
		}
		p.FirstRunCardSeen = seen
		_, err = profile.Save(p, time.Now())
		return err
	}

	// Watch-mode reloader: re-assemble the snapshot on demand. It is passed to the
	// TUI as a plain closure so the presentation layer never imports the engine
	// directly (VAL-ARCH-001); the TUI calls it off the render path (VAL-WATCH-001).
	reload := func() (snapshot.Snapshot, error) {
		return engine.Assemble(context.Background(), engine.Options{
			ToolVersion:    version,
			Config:         cfg,
			DataProviderID: provider,
		})
	}

	// Dual-mode dashboard (VAL-UI-MODE-001): one model, fullscreen (alt-screen)
	// or inline (scrolling), selectable by flag with TTY/height auto-detection.
	// A non-interactive output (pipe/file) prints the static dashboard once.
	base := tui.RunOptions{
		Input: os.Stdin, Output: stdout, Font: bannerFont, SaveFont: saveFont,
		Watch: watch, Reload: reload, Dev: dev, ResumeView: resumeView, Reloaded: reloaded,
		StatusMode: statusMode, SaveStatusMode: saveStatusMode,
		BannerColorMode: bannerColorMode, SaveBannerColorMode: saveBannerColorMode,
		TipIndex: tipIndex, SaveTipIndex: saveTipIndex,
		TipsDisabled: tipsDisabled, SaveTipsDisabled: saveTipsDisabled,
		BannerDottedI: bannerDottedI, SaveBannerDottedI: saveBannerDottedI,
		BannerPrefixIdx: bannerPrefixIdx, SaveBannerPrefixIdx: saveBannerPrefixIdx,
		AnimSpeed: animSpeed, SaveAnimSpeed: saveAnimSpeed,
		BandOffset: bandOffset, SaveBandOffset: saveBandOffset, BandWidth: bandWidth,
		HueShift: hueShift, SaveHueShift: saveHueShift,
		WatchIntervalSec: watchIntervalSec, SaveWatchInterval: saveWatchInterval,
		AuthorSave: authorSave,
		// #2 first-run card (show once); #7/#8 session count is not yet threaded from
		// the parse layer, so pass 0 (freshness/unit-econ degrade honestly).
		ShowFirstRunCard: !firstRunSeen, SaveFirstRunCardSeen: saveFirstRunCardSeen,
	}
	switch tui.ResolveMode(tuiMode, inlineMode, stdout) {
	case tui.ModePlain:
		fmt.Fprintln(stdout, tui.RenderPlain(snap, bannerFont))
		return 0
	case tui.ModeFullscreen:
		base.Fullscreen = true
		res, err := tui.Run(snap, base)
		if err != nil {
			fmt.Fprintf(stderr, "tokenomics: tui: %v\n", err)
			return 1
		}
		if code, did := maybeReload(res, stderr); did {
			return code
		}
	default: // ModeInline
		base.Fullscreen = false
		res, err := tui.Run(snap, base)
		if err != nil {
			fmt.Fprintf(stderr, "tokenomics: tui: %v\n", err)
			return 1
		}
		if code, did := maybeReload(res, stderr); did {
			return code
		}
	}
	return 0
}

// maybeReload performs the dev-mode re-exec when the interactive session requested
// it: it replaces the current process image with the freshly-rebuilt binary in the
// SAME terminal (syscall.Exec), passing --resume-view so it reopens where the user
// was. On success Exec never returns; a failure falls back to a normal exit. It
// returns did=false when no reload was requested.
func maybeReload(res tui.RunResult, stderr *os.File) (int, bool) {
	if !res.Reload {
		return 0, false
	}
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics: reload: %v\n", err)
		return 1, true
	}
	argv := reloadArgs(os.Args, res.ResumeView)
	if err := syscall.Exec(exe, argv, os.Environ()); err != nil {
		fmt.Fprintf(stderr, "tokenomics: reload exec: %v\n", err)
		return 1, true
	}
	return 0, true // unreachable on success (Exec replaced the image)
}

// reloadArgs builds the argv for the dev-mode re-exec: the original args with any
// prior --resume-view/--dev/--reloaded removed, then --dev, --reloaded and
// --resume-view=<view> appended — so the reloaded process stays in dev-mode, raises
// the reload banner, and reopens the same screen (with no flag accumulation across
// successive reloads).
func reloadArgs(orig []string, view string) []string {
	out := make([]string, 0, len(orig)+3)
	if len(orig) > 0 {
		out = append(out, orig[0])
	}
	for _, a := range orig[1:] {
		if a == "--dev" || a == "-dev" ||
			a == "--reloaded" || a == "-reloaded" ||
			strings.HasPrefix(a, "--resume-view") || strings.HasPrefix(a, "-resume-view") {
			continue
		}
		out = append(out, a)
	}
	return append(out, "--dev", "--reloaded", "--resume-view="+view)
}

// resolveBannerFont picks the banner font: the --font flag when given, else the
// saved profile preference, else "" (the frontend's default). Validation/fallback
// for an unknown name happens in the frontend (tui.ResolveFont).
func resolveBannerFont(flagFont string) string {
	if flagFont != "" {
		return flagFont
	}
	if p, err := profile.Load(); err == nil && p.BannerFont != "" {
		return p.BannerFont
	}
	return ""
}

// shouldRunQuestionnaire decides whether to launch the first-run setup. It runs
// only on an interactive TTY (we cannot prompt on a pipe), and then only when
// there is no saved profile yet (first run) or the user forced it with
// --reconfigure. Once a profile exists, subsequent runs skip it (VAL-QA-FLOW-001).
func shouldRunQuestionnaire(profileExists, reconfigure, interactive bool) bool {
	if !interactive {
		return false
	}
	return reconfigure || !profileExists
}

func usage(w *os.File, fs *flag.FlagSet) {
	fmt.Fprintf(w, `tokenomics %s — diagnose and optimize your AI-harness token economics

Usage:
  tokenomics [flags]
  tokenomics report [--json]           emit the full snapshot as JSON (headless)
  tokenomics policy [--policy PATH]    desired-vs-detected tool-policy report (headless)

Flags:
  --version        print version and exit
  -h, --help       print this help and exit
  --json           print the snapshot as JSON (the headless/frontend contract)
  --tui            force the fullscreen (alt-screen) dashboard
  --inline         force the inline (scrolling) dashboard
  --reconfigure    re-run the first-run setup questionnaire (alias: --init)
  --provider NAME  usage data provider: native (default) or ccusage
  --font NAME      banner FIGlet font (e.g. alligator2, roman); unknown → fallback
  --watch          start in watch mode (live refresh; toggle at runtime with 'w')
  --dynamic-colors start with the dynamic score-band banner (toggle at runtime with 'C')
  --dev[=false]    dev-mode auto-reload (re-exec on rebuild) — ON by default; pass --dev=false to disable (ctrl+r toggles at runtime)
  --author         author a new local recommendation (also 'a' in the recs menu)

On first run (no saved profile) tokenomics launches a short setup questionnaire
and writes ~/.config/tokenomics/profile.json; later runs skip it. With no flags
it renders the dashboard for the current machine, auto-selecting fullscreen or
inline by terminal, or static text when piped.
`, version)
	_ = fs
}
