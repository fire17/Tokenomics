package tui

import (
	"fmt"
	"os"
	"time"

	tea "charm.land/bubbletea/v2"
)

// Dev-mode auto-reload (#37). When dev-mode is on, a lightweight poller watches
// the RUNNING binary's file stamp (mtime+size); when it changes — i.e. the binary
// was rebuilt — the model requests a clean re-exec: it flags reloadReq and quits,
// letting bubbletea restore the terminal, after which cmd/main.go replaces the
// process image with the fresh binary (syscall.Exec) in the SAME terminal,
// reopening the current view. This is DISTINCT from watch mode: watch re-parses
// usage data in-process; dev-mode swaps the whole executable.

// devPollInterval is how often dev-mode checks the binary's file stamp.
const devPollInterval = 750 * time.Millisecond

// devTickMsg is the dev-mode heartbeat; devReloadMsg signals the binary changed.
type (
	devTickMsg   struct{}
	devReloadMsg struct{}
)

// exeStamp is a cheap identity for the running binary: its modification time and
// size. An empty string means the executable path/stat is unavailable (dev-mode
// then simply never triggers rather than erroring).
func exeStamp() string {
	p, err := os.Executable()
	if err != nil {
		return ""
	}
	fi, err := os.Stat(p)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%d|%d", fi.ModTime().UnixNano(), fi.Size())
}

// devPollCmd schedules the next binary-stamp check off the render path. When the
// stamp differs from the baseline it emits devReloadMsg; otherwise devTickMsg to
// keep the loop alive.
func devPollCmd(baseline string) tea.Cmd {
	return tea.Tick(devPollInterval, func(time.Time) tea.Msg {
		if cur := exeStamp(); cur != "" && cur != baseline {
			return devReloadMsg{}
		}
		return devTickMsg{}
	})
}

// toggleDev flips dev-mode. Turning it on captures the current binary stamp as the
// baseline and starts the poll loop; turning it off lets the loop die on its next
// tick. It is a global toggle (ctrl+r), independent of watch/font/banner keys.
func (m Model) toggleDev() (Model, tea.Cmd) {
	m.dev = !m.dev
	if m.dev {
		m.devStamp = exeStamp()
		return m, devPollCmd(m.devStamp)
	}
	return m, nil
}

// onDevTick handles a dev heartbeat: reschedule while dev-mode is on (the loop
// stops when it is off).
func (m Model) onDevTick() (Model, tea.Cmd) {
	if !m.dev {
		return m, nil
	}
	return m, devPollCmd(m.devStamp)
}

// onDevReload records that a re-exec is wanted and quits so bubbletea restores the
// terminal; cmd/main.go performs the actual syscall.Exec after Run returns. A brief
// "↻ reloading…" footer flashes for one short tick so the reload is visible.
func (m Model) onDevReload() (Model, tea.Cmd) {
	m.reloadReq = true
	return m, tea.Tick(90*time.Millisecond, func(time.Time) tea.Msg { return devQuitMsg{} })
}

// devQuitMsg ends the program after the reloading flash.
type devQuitMsg struct{}

// viewKey is the stable machine name for a view, used for the --resume-view argv
// round-trip so a reloaded process reopens where the user was.
func viewKey(v viewState) string {
	switch v {
	case viewMenu:
		return "menu"
	case viewDetail:
		return "detail"
	case viewAction:
		return "action"
	case viewCompare:
		return "compare"
	case viewRating:
		return "rating"
	case viewSettings:
		return "settings"
	case viewMessages:
		return "messages"
	case viewThread:
		return "thread"
	default:
		return "dashboard"
	}
}

// viewFromKey maps a --resume-view value back to a view (unknown → dashboard).
// defaultLandingView is the screen the CLI opens on: the recommendations menu is
// the default window (VAL-MENU-NAV) so it is what the user sees first, with the
// dashboard one keypress away (esc/b/left/h). First-run users instead land on the
// dashboard so the quick-wins onboarding card shows once.
func defaultLandingView(showFirstRun bool) viewState {
	if showFirstRun {
		return viewDashboard
	}
	return viewMenu
}

func viewFromKey(s string) viewState {
	switch s {
	case "menu":
		return viewMenu
	case "detail":
		return viewDetail
	case "action":
		return viewAction
	case "compare":
		return viewCompare
	case "rating":
		return viewRating
	case "settings":
		return viewSettings
	case "messages":
		return viewMessages
	case "thread":
		// A re-exec can't restore WHICH thread was open (the id is model-local);
		// land on the notification center instead — never a dead view.
		return viewMessages
	default:
		return viewDashboard
	}
}
