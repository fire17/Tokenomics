package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"tokenomics/internal/core/snapshot"
)

// defaultWatchInterval is the refresh cadence used when watch mode is on and no
// interval was configured. It is a ceiling on staleness, not a hard beat: a
// reload that is still in flight when the next tick fires is skipped (the
// reloading guard), so a slow (~parse-bound) refresh never queues up behind
// itself.
const defaultWatchInterval = 5 * time.Second

// tickMsg is the periodic watch heartbeat; snapshotMsg carries the result of an
// asynchronous snapshot reload back onto the bubbletea update loop.
type (
	tickMsg     time.Time
	snapshotMsg struct {
		snap snapshot.Snapshot
		err  error
	}
)

// effectiveInterval is the configured watch interval, or the default.
func (m Model) effectiveInterval() time.Duration {
	if m.watchInterval > 0 {
		return m.watchInterval
	}
	return defaultWatchInterval
}

// tickCmd schedules the next watch heartbeat via tea.Tick — a timer that runs
// OFF the render path, so scheduling a refresh never blocks or repaints the UI.
func tickCmd(d time.Duration) tea.Cmd {
	return tea.Tick(d, func(t time.Time) tea.Msg { return tickMsg(t) })
}

// reloadCmd re-assembles the snapshot in a background command goroutine (bubbletea
// runs Cmds concurrently, off the render path), so the ~parse-bound reload never
// freezes the UI. The result comes back as a snapshotMsg. It is a no-op guard when
// no reloader is attached (tests without a reload seam).
func (m Model) reloadCmd() tea.Cmd {
	reload := m.reload
	if reload == nil {
		return nil
	}
	return func() tea.Msg {
		s, err := reload()
		return snapshotMsg{snap: s, err: err}
	}
}

// toggleWatch flips watch mode. Turning it on starts the heartbeat loop; turning
// it off lets the loop die on its next tick (tickMsg returns nil when watch is
// off). It is a global toggle ('w') handled before per-view dispatch.
func (m Model) toggleWatch() (Model, tea.Cmd) {
	m.watch = !m.watch
	if m.watch {
		return m, tickCmd(m.effectiveInterval())
	}
	return m, nil
}

// onTick handles a watch heartbeat: reschedule the next tick (keeping the loop
// alive) and, unless a reload is already in flight, kick off an asynchronous
// refresh. When watch has been turned off the loop stops (returns no command).
func (m Model) onTick() (Model, tea.Cmd) {
	if !m.watch {
		return m, nil // loop stops
	}
	cmds := []tea.Cmd{tickCmd(m.effectiveInterval())}
	if !m.reloading && m.reload != nil {
		m.reloading = true
		cmds = append(cmds, m.reloadCmd())
	}
	// Inbox refresh piggybacks the existing watch tick (DESIGN 6: never a new
	// daemon) with its own single-flight guard, so all messaging sync I/O also
	// runs off the render path (VAL-NOTIFY-012/015).
	if c := m.msgRefreshCmd(); c != nil {
		cmds = append(cmds, c)
		m.msgSyncing = true
		m.msgLastSync = time.Now()
	}
	return m, tea.Batch(cmds...)
}

// onSnapshot applies a freshly-reloaded snapshot flicker-free: it swaps in the new
// data and re-sets the scrollable body WITHOUT resetting the scroll offset, and
// leaves every selection/focus field (menuIdx, actionIdx, compareCol/Row, the
// selected set, the current view) untouched — so scroll position, selection, and
// focus all persist across a refresh. bubbletea's frame diffing then repaints only
// the cells that actually changed, so the update is unnoticeable. A failed reload
// is ignored (the previous snapshot stays on screen).
func (m Model) onSnapshot(msg snapshotMsg) Model {
	m.reloading = false
	if msg.err != nil {
		return m
	}
	m.snap = msg.snap
	m.lastRefresh = time.Now()
	m.clampToSnapshot()
	// #1 rebuild the jump target list from the fresh snapshot and clamp the cursor,
	// since the list length can change on a refresh.
	m.jumpTargets = BuildJumpTargets(m.snap)
	if m.jumpCursor >= len(m.jumpTargets) {
		m.jumpCursor = 0
	}
	if m.ready {
		off := m.vp.YOffset()
		m.vp.SetContent(m.dashboardBody())
		m.vp.SetYOffset(off) // preserve scroll position across the refresh
	}
	return m
}

// clampToSnapshot keeps the selection/focus indices in range after a refresh in
// case the catalog or column count changed, so a live reload can never point the
// cursor past the end of a list.
func (m *Model) clampToSnapshot() {
	n := len(m.snap.Catalog)
	clamp := func(i int) int {
		if i < 0 {
			return 0
		}
		if n > 0 && i >= n {
			return n - 1
		}
		return i
	}
	// menuIdx may be -1 (the hidden "nothing selected" sentinel); preserve it and
	// clamp only real selections into range.
	if m.menuIdx >= 0 {
		m.menuIdx = clamp(m.menuIdx)
	}
	m.compareRow = clamp(m.compareRow)
	if m.actionIdx < 0 {
		m.actionIdx = 0
	}
	if len(m.columns) > 0 && m.compareCol >= len(m.columns) {
		m.compareCol = len(m.columns) - 1
	}
}
