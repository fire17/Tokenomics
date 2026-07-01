package tui

import (
	"io"
	"os"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/term"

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
}

// Run drives the interactive bubbletea dashboard to completion using one shared
// Model. Fullscreen selects alt-screen; inline scrolls without it.
func Run(s snapshot.Snapshot, opts RunOptions) error {
	m := NewModel(s, opts.Fullscreen)
	if opts.Font != "" {
		m.bannerFont = ResolveFont(opts.Font)
	}
	m.saveFont = opts.SaveFont
	m.watch = opts.Watch
	m.watchInterval = opts.WatchInterval
	m.reload = opts.Reload
	var progOpts []tea.ProgramOption
	if opts.Input != nil {
		progOpts = append(progOpts, tea.WithInput(opts.Input))
	}
	if opts.Output != nil {
		progOpts = append(progOpts, tea.WithOutput(opts.Output))
	}
	_, err := tea.NewProgram(m, progOpts...).Run()
	return err
}
