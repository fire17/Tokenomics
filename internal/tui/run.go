package tui

import (
	"io"
	"os"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/term"

	"tokenomics/internal/core/gradient"
	"tokenomics/internal/core/snapshot"
)

// Mode is the resolved presentation mode.
type Mode int

const (
	// ModePlain prints the static dashboard once and exits (non-interactive,
	// e.g. piped output). No bubbletea program runs.
	ModePlain Mode = iota
	// ModeInline runs the interactive dashboard inline (scrolling, no
	// alt-screen).
	ModeInline
	// ModeFullscreen runs the interactive dashboard in the alt-screen buffer.
	ModeFullscreen
)

func (m Mode) String() string {
	switch m {
	case ModeInline:
		return "inline"
	case ModeFullscreen:
		return "fullscreen"
	default:
		return "plain"
	}
}

// minFullscreenHeight is the terminal height at/above which auto-detection
// prefers fullscreen; shorter terminals fall back to inline scrolling.
const minFullscreenHeight = 20

// ResolveMode chooses the presentation mode. Explicit flags win; otherwise it
// auto-detects from the output TTY and its height (VAL-UI-MODE-001): a non-TTY
// output yields ModePlain, a short TTY yields ModeInline, and a tall TTY yields
// ModeFullscreen.
func ResolveMode(forceTUI, forceInline bool, out *os.File) Mode {
	switch {
	case forceTUI:
		return ModeFullscreen
	case forceInline:
		return ModeInline
	}
	if out == nil || !term.IsTerminal(out.Fd()) {
		return ModePlain
	}
	_, h, err := term.GetSize(out.Fd())
	if err != nil || h < minFullscreenHeight {
		return ModeInline
	}
	return ModeFullscreen
}

// RenderPlain returns the static, non-interactive dashboard string in the given
// banner font (empty → default; an unknown font falls back safely).
func RenderPlain(s snapshot.Snapshot, font string) string {
	return DashboardWithFont(s, ResolveFont(font))
}

// RunOptions configures an interactive run.
type RunOptions struct {
	// Fullscreen selects the alt-screen presentation (VAL-UI-MODE-001).
	Fullscreen bool
	Input      io.Reader
	Output     io.Writer
	// Font is the initial banner font (empty → default). SaveFont, when set,
	// persists a live 'f'-key font change back to the profile.
	Font     string
	SaveFont func(string) error
	// Watch starts the dashboard in watch mode (live refresh); the 'w' key toggles
	// it at runtime regardless. WatchInterval overrides the default refresh cadence.
	// Reload re-assembles the snapshot; it is the injected, core-agnostic seam the
	// TUI calls off the render path so watch mode never freezes the UI and the
	// presentation layer stays decoupled from the engine (VAL-ARCH-001/WATCH-001).
	Watch         bool
	WatchInterval time.Duration
	Reload        func() (snapshot.Snapshot, error)
	// Dev starts dev-mode auto-reload on (--dev); ctrl+r toggles it at runtime.
	// ResumeView (+ ResumeMenuIdx) reopen the previous screen after a dev re-exec so
	// the reloaded process lands where the user was (see RunResult).
	Dev           bool
	ResumeView    string
	ResumeMenuIdx int
	// Reloaded marks this process as a dev-mode re-exec (the re-exec argv carries
	// --reloaded); it raises the ~20s reload banner (version + build id + what
	// changed) at startup. Independent of Dev (dev-mode may be off after a manual run).
	Reloaded bool
	// StatusMode is the initial bottom-status-line mode (from the profile); the '.'
	// key cycles it and SaveStatusMode persists the new default back to the profile.
	StatusMode     int
	SaveStatusMode func(int) error
	// BannerColorMode is the initial banner color mode (from the profile); the 'C' key
	// cycles it and SaveBannerColorMode persists the new default (#44/#45).
	BannerColorMode     int
	SaveBannerColorMode func(int) error
	// TipIndex seeds the rotating tips cursor from the profile so rotation is
	// deterministic and continues across launches (NOT random); the 'T' key advances
	// it and SaveTipIndex persists the new cursor. TipsDisabled seeds the hidden state;
	// the 'H' key toggles it and SaveTipsDisabled persists the choice (#35).
	TipIndex         int
	SaveTipIndex     func(int) error
	TipsDisabled     bool
	SaveTipsDisabled func(bool) error

	// ---- Settings screen (#52) seeds + persisters ----
	// BannerDottedI / BannerPrefixIdx were previously live-only; the Settings screen
	// (and now the profile) persist them. AnimSpeed / BandWidth are the two new
	// controls (0/unset → their defaults). WatchIntervalSec seeds the watch cadence in
	// seconds (0 → the built-in default); Save* persist a change back to the profile.
	BannerDottedI       bool
	SaveBannerDottedI   func(bool) error
	BannerPrefixIdx     int
	SaveBannerPrefixIdx func(int) error
	AnimSpeed           float64
	SaveAnimSpeed       func(float64) error
	// BandOffset is the SIGNED, CENTERED band-width offset (#8, source of truth; 0 =
	// center). BandWidth is the LEGACY absolute width, read ONLY for best-effort
	// back-compat: when BandOffset is 0 but a legacy non-default BandWidth exists, the
	// offset is seeded from it via gradient.OffsetForWidth. SaveBandOffset persists a
	// change back to the profile.
	BandOffset     float64
	SaveBandOffset func(float64) error
	BandWidth      float64
	// HueShift is the SIGNED, CENTERED banner HUE-SHIFT in DEGREES (#9, source of truth;
	// 0 = center/identity), seeded from the profile and clamped to [-180,+180]. SaveHueShift
	// persists a change back to the profile.
	HueShift          float64
	SaveHueShift      func(float64) error
	WatchIntervalSec  int
	SaveWatchInterval func(int) error
	// AuthorSave persists a locally-authored recommendation (LOCAL RECOMMENDATION
	// AUTHORING) through the safeio/usercatalog store; the menu 'a' key opens the
	// authoring form. nil disables authoring (the 'a' key becomes a no-op).
	AuthorSave AuthorSaveFunc
	// #2 First-Run Quick-Wins card. ShowFirstRunCard raises the onboarding triage
	// card on the first dashboard (seed it with !profile.FirstRunCardSeen);
	// SaveFirstRunCardSeen persists the "seen" flag when the user dismisses it so it
	// shows once, not every launch (nil = no-op in tests).
	ShowFirstRunCard     bool
	SaveFirstRunCardSeen func(bool) error

	// #7/#8 Freshness & unit-economics inputs threaded from the parse layer: the
	// parsed session count and the newest source-file mtime. Zero values degrade
	// honestly (session-derived figures are simply omitted).
	Sessions    int
	NewestMTime time.Time
}

// RunResult reports what the interactive session wants next. When Reload is true
// the caller should re-exec the (rebuilt) binary, passing ResumeView so the fresh
// process reopens the same screen (dev-mode auto-reload, #37).
type RunResult struct {
	Reload        bool
	ResumeView    string
	ResumeMenuIdx int
}

// Run drives the interactive bubbletea dashboard to completion using one shared
// Model. Fullscreen selects alt-screen; inline scrolls without it. It returns a
// RunResult describing whether a dev-mode reload (re-exec) was requested.
func Run(s snapshot.Snapshot, opts RunOptions) (RunResult, error) {
	m := NewModel(s, opts.Fullscreen)
	// Recs reorder (drag across all categories): seed the persisted global rec order,
	// apply it to the catalog for display, and wire the best-effort persister a
	// committed reorder calls. A self-contained TUI concern (dedicated rec_order.json
	// via safeio) — no engine/profile change. Applied here so the resume cursor and
	// every render see the user's order.
	m.recOrder = loadRecOrder()
	m.snap.Catalog = applyRecOrder(m.snap.Catalog, m.recOrder)
	m.saveRecOrder = func(order []string) { _ = saveRecOrderToDisk(order) }
	if opts.Font != "" {
		m.bannerFont = ResolveFont(opts.Font)
	}
	m.saveFont = opts.SaveFont
	m.watch = opts.Watch
	m.watchInterval = opts.WatchInterval
	m.reload = opts.Reload
	// Seed the rotating tip from the profile (NOT random) so it is stable across
	// frames within a session and rotation CONTINUES deterministically across launches.
	// The disabled flag is seeded likewise; both are persisted back via the setters.
	m.tipIdx = opts.TipIndex
	m.tipsDisabled = opts.TipsDisabled
	m.saveTipIndex = opts.SaveTipIndex
	m.saveTipsDisabled = opts.SaveTipsDisabled
	m.authorSave = opts.AuthorSave
	// Bottom status-line mode + its persister, seeded from the profile.
	if opts.StatusMode >= 0 && opts.StatusMode < int(statusModeCount) {
		m.statusMode = statusMode(opts.StatusMode)
	}
	m.saveStatusMode = opts.SaveStatusMode
	// Banner color mode + its persister, seeded from the profile (normalized).
	if opts.BannerColorMode >= 0 && opts.BannerColorMode < int(bannerColorModeCount) {
		m.bannerColorMode = bannerColorMode(opts.BannerColorMode)
	}
	m.saveBannerColorMode = opts.SaveBannerColorMode
	// Settings screen (#52): seed the previously live-only banner toggles + the two new
	// controls + watch cadence from the profile, normalizing zero/unset to the defaults,
	// and attach their persisters.
	m.dottedI = opts.BannerDottedI
	m.saveBannerDottedI = opts.SaveBannerDottedI
	if opts.BannerPrefixIdx > 0 && opts.BannerPrefixIdx < len(bannerPrefixes) {
		m.prefixIdx = opts.BannerPrefixIdx
	}
	m.saveBannerPrefixIdx = opts.SaveBannerPrefixIdx
	if opts.AnimSpeed > 0 {
		m.animSpeed = opts.AnimSpeed
	}
	m.saveAnimSpeed = opts.SaveAnimSpeed
	// #8: the signed offset is the source of truth. Seed it from BandOffset; when unset
	// (0) but a legacy non-default BandWidth exists, migrate via gradient.OffsetForWidth.
	m.bandOff = opts.BandOffset
	if opts.BandOffset == 0 && opts.BandWidth > 0 && opts.BandWidth != gradient.NarrowBandWidth {
		m.bandOff = gradient.OffsetForWidth(opts.BandWidth)
	}
	if m.bandOff < -3 {
		m.bandOff = -3
	} else if m.bandOff > 3 {
		m.bandOff = 3
	}
	m.saveBandOffset = opts.SaveBandOffset
	// #9 banner hue-shift (degrees), clamped to the ±180° range; 0 is the identity default.
	m.hueShift = opts.HueShift
	if m.hueShift < -180 {
		m.hueShift = -180
	} else if m.hueShift > 180 {
		m.hueShift = 180
	}
	m.saveHueShift = opts.SaveHueShift
	if opts.WatchIntervalSec > 0 {
		m.watchInterval = time.Duration(opts.WatchIntervalSec) * time.Second
	}
	m.saveWatchInterval = opts.SaveWatchInterval
	if opts.Dev {
		m.dev = true
		m.devStamp = exeStamp()
	}
	m.showReloadBanner = opts.Reloaded
	// #2 First-run card: seeded from the profile so it shows once; persister marks it seen.
	m.showFirstRun = opts.ShowFirstRunCard
	m.saveFirstRunCardSeen = opts.SaveFirstRunCardSeen
	// #7/#8 Freshness/unit-econ inputs from the parse layer (0 = degrade honestly).
	m.sessions = opts.Sessions
	m.newestMTime = opts.NewestMTime
	// #3 Efficiency Streak Flame: compute the daily-return streak ONCE at launch, off
	// the render path (LoadStreak/UpdateStreak/SaveStreak do I/O). StreakFragment
	// returns "" until a streak is earned, so no guard is needed at the render site.
	m.streak, _ = RecordStreakVisit(time.Now(), StreakHeldByRating(s, streakBaselineScore))
	// PowerShell shame line (#33): detect the shell once at startup and seed the
	// rotating teasing line/color. POSIX shells leave shamePowerShell false (no line).
	m.shamePowerShell = detectPowerShell()
	m.shameSeed = time.Now().UnixNano()
	if opts.ResumeView != "" {
		m.view = viewFromKey(opts.ResumeView)
		if m.view == viewMenu && opts.ResumeMenuIdx > 0 {
			m.menuIdx = opts.ResumeMenuIdx
		}
	}
	var progOpts []tea.ProgramOption
	if opts.Input != nil {
		progOpts = append(progOpts, tea.WithInput(opts.Input))
	}
	if opts.Output != nil {
		progOpts = append(progOpts, tea.WithOutput(opts.Output))
	}
	fm, err := tea.NewProgram(m, progOpts...).Run()
	if err != nil {
		return RunResult{}, err
	}
	final, _ := fm.(Model)
	return RunResult{
		Reload:        final.reloadReq,
		ResumeView:    viewKey(final.view),
		ResumeMenuIdx: final.menuIdx,
	}, nil
}
