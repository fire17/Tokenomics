package tui

import (
	"time"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"tokenomics/internal/core/snapshot"
)

// viewState is which screen the single model is showing. The same model backs
// the whole navigation stack (dashboard → menu → recommendation detail →
// action text) so navigation is identical in both presentation modes; only the
// View's AltScreen flag differs (VAL-UI-MODE-001 / VAL-MENU-NAV-001).
type viewState int

const (
	viewDashboard viewState = iota // the stats dashboard (scrollable)
	viewMenu                       // the recommendations menu (catalog list)
	viewDetail                     // one recommendation's action-options list
	viewAction                     // a chosen action's placeholder/mock markdown
	viewCompare                    // the side-by-side comparison view (VAL-COMPARE-001)
	viewRating                     // the rating rubric drill-down (VAL-RATING-DRILL-001)
)

// Model is the single bubbletea root model that backs BOTH presentation modes
// (VAL-UI-MODE-001: "one model"). The only behavioral difference between the
// fullscreen and inline modes is the View's AltScreen flag — everything else
// (layout, scrolling, navigation, key handling) is shared. It consumes a
// pre-computed core snapshot and computes no economics.
type Model struct {
	snap       snapshot.Snapshot
	fullscreen bool

	// bannerFont is the FIGlet font the header banner renders in. It is switchable
	// live with the 'f' key (cycling CuratedFonts) and seeded from the profile /
	// --font flag; saveFont persists a change back to the profile (nil = no-op, e.g.
	// in tests). Rendering always routes through ResolveFont, so an invalid value
	// degrades to DefaultBannerFont rather than crashing.
	bannerFont string
	saveFont   func(string) error

	// dottedI toggles the banner WORDMARK (not the font) between "Tokenomics" and
	// "Tokenomïcs" (ï = U+00EF), flipped live with the 'i' key. The dotted variant
	// is composed best-effort (go-figure log.Fatals on non-ASCII, so the ï is never
	// handed to it — a diaeresis is overlaid on the ASCII "i" instead).
	dottedI bool

	// prefixIdx selects a decorative glyph (bannerPrefixes) placed to the LEFT of
	// the banner, cycled live with the 't' key (index 0 = none). The glyph is a raw
	// unicode accent rendered beside the FIGlet art, never fed through go-figure.
	prefixIdx int

	width  int
	height int
	ready  bool
	vp     viewport.Model

	// Navigation state (VAL-MENU-NAV-001). view selects the screen; menuIdx is
	// the highlighted catalog entry; actionIdx is the highlighted action option
	// within the detail view.
	view      viewState
	menuIdx   int
	actionIdx int

	// Selection state (menu Projection). selected marks recommendations the user
	// has toggled with space as "selected to add" — SEPARATE from detection
	// (present/active). When ≥1 selected rec is not yet active the Projection panel
	// renders the compounding what-if. submitNotice holds the mock-submit
	// placeholder text (submit/apply is a later scope; nothing installs now).
	selected     map[string]bool
	submitNotice string

	// Comparison-view state (VAL-COMPARE-001/002/003). columns are the side-by-side
	// scenarios (0 / current / mock…); compareCol is the focused column; compareRow
	// is the selected recommendation, shared across columns. Built lazily on first
	// entry so they reflect the current snapshot.
	columns    []compareColumn
	compareCol int
	compareRow int

	// showHelp toggles the '?' help overlay: a modal keybindings panel for the
	// current view. It is a global modal handled before per-view key dispatch, so
	// '?' opens it from anywhere and esc/'?' closes it.
	showHelp bool

	// Watch-mode state (VAL-WATCH-001). watch is the on/off toggle ('w' key or
	// --watch); watchInterval is how often a refresh tick fires; reloading guards
	// against overlapping (slow) reloads; reload is the injected, core-agnostic
	// snapshot re-loader run OFF the render path in a tea.Cmd; lastRefresh stamps
	// the most recent successful reload for the subtle indicator.
	watch         bool
	reloading     bool
	watchInterval time.Duration
	reload        func() (snapshot.Snapshot, error)
	lastRefresh   time.Time

	quitting bool
}

// NewModel builds the dashboard model. fullscreen selects the alt-screen
// (fullscreen) presentation; false selects inline (scrolling) presentation. The
// banner font defaults to DefaultBannerFont; callers (Run) override it from the
// profile/--font and can attach a saveFont persister.
func NewModel(s snapshot.Snapshot, fullscreen bool) Model {
	return Model{snap: s, fullscreen: fullscreen, bannerFont: DefaultBannerFont, selected: map[string]bool{}}
}

// Init performs no I/O; bubbletea sends an initial WindowSizeMsg that triggers
// the first layout. When watch mode starts on (via --watch), it also kicks off the
// refresh heartbeat off the render path.
func (m Model) Init() tea.Cmd {
	if m.watch {
		return tickCmd(m.effectiveInterval())
	}
	return nil
}

// Update dispatches by the current view. Quit keys are global; every other key
// is interpreted per screen so the same keys mean "move/select/back" in the
// menu and "scroll" on the dashboard.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.relayout()
		return m, nil

	case tickMsg:
		// Watch heartbeat: reschedule + (maybe) kick off an async reload. Runs off
		// the render path so the UI is never blocked during a refresh.
		return m.onTick()

	case snapshotMsg:
		// A finished async reload: swap in the new snapshot flicker-free, preserving
		// scroll/selection/focus.
		return m.onSnapshot(msg), nil

	case tea.KeyPressMsg:
		switch msg.String() {
		case "q", "ctrl+c":
			m.quitting = true
			return m, tea.Quit
		case "f":
			// Cycle the banner font live (VAL-FONT-TUI), re-laying-out because the
			// new font may be a different height, and persisting the choice.
			m.bannerFont = nextFont(m.bannerFont)
			if m.ready {
				m.relayout()
			}
			return m, m.persistFontCmd()
		case "w":
			// Toggle watch mode (live refresh) — a global toggle handled before any
			// per-view dispatch (VAL-WATCH-001).
			return m.toggleWatch()
		case "i":
			// Toggle the banner WORDMARK between "Tokenomics" and "Tokenomïcs"
			// (VAL-BANNER-TEXT-001) — a global toggle, distinct from the 'f' font
			// cycle. Re-layout because the dotted variant is a different height/width.
			m.dottedI = !m.dottedI
			if m.ready {
				m.relayout()
			}
			return m, nil
		case "t":
			// Cycle the decorative banner PREFIX glyph (VAL-BANNER-PREFIX-001) — a
			// global cycle, distinct from the 'f' font and 'i' wordmark toggles. The
			// glyph is a raw unicode accent (never fed to go-figure), so it is
			// crash-proof; re-layout because the accent widens the header.
			m.prefixIdx = (m.prefixIdx + 1) % len(bannerPrefixes)
			if m.ready {
				m.relayout()
			}
			return m, nil
		}
		// Help overlay is a global modal handled before any per-view dispatch: '?'
		// toggles it from anywhere; while it is open esc/'?' close it and every
		// other key is swallowed so the overlay stays put (VAL-HELP-001).
		if msg.String() == "?" {
			m.showHelp = !m.showHelp
			return m, nil
		}
		if m.showHelp {
			if msg.String() == "esc" {
				m.showHelp = false
			}
			return m, nil
		}
		switch m.view {
		case viewMenu:
			return m.updateMenu(msg)
		case viewDetail:
			return m.updateDetail(msg)
		case viewAction:
			return m.updateAction(msg)
		case viewCompare:
			return m.updateCompare(msg)
		case viewRating:
			nm, _ := m.updateRating(msg)
			return nm, nil
		default:
			return m.updateDashboard(msg)
		}
	}

	// Non-key messages only matter to the dashboard's scrolling viewport.
	if m.view == viewDashboard && m.ready {
		var cmd tea.Cmd
		m.vp, cmd = m.vp.Update(msg)
		return m, cmd
	}
	return m, nil
}

// updateDashboard handles the stats dashboard: scrolling, jump-to-top/bottom,
// quit, and entering the recommendations menu.
func (m Model) updateDashboard(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.quitting = true
		return m, tea.Quit
	case "enter", "m", "right", "l":
		if len(m.snap.Catalog) > 0 {
			m.view = viewMenu
			if m.menuIdx >= len(m.snap.Catalog) {
				m.menuIdx = 0
			}
		}
		return m, nil
	case "c":
		// Open the side-by-side comparison view (VAL-COMPARE-001).
		return m.enterCompare()
	case "r":
		// Open the rating rubric drill-down (VAL-RATING-DRILL-001).
		nm, _ := m.enterRating()
		return nm, nil
	case "g", "home":
		if m.ready {
			m.vp.GotoTop()
		}
		return m, nil
	case "G", "end":
		if m.ready {
			m.vp.GotoBottom()
		}
		return m, nil
	}
	if m.ready {
		var cmd tea.Cmd
		m.vp, cmd = m.vp.Update(msg)
		return m, cmd
	}
	return m, nil
}

// updateMenu handles the recommendations list: move the selection, open a
// recommendation's action-options (enter), or go back to the dashboard.
func (m Model) updateMenu(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	n := len(m.snap.Catalog)
	switch msg.String() {
	case "esc", "b", "left", "h":
		m.view = viewDashboard
		return m, nil
	case "up", "k":
		if m.menuIdx > 0 {
			m.menuIdx--
		}
		return m, nil
	case "down", "j":
		if m.menuIdx < n-1 {
			m.menuIdx++
		}
		return m, nil
	case "g", "home":
		m.menuIdx = 0
		return m, nil
	case "G", "end":
		if n > 0 {
			m.menuIdx = n - 1
		}
		return m, nil
	case " ", "space":
		// Toggle this rec's "selected to add" state → drives the Projection panel.
		return m.toggleMenuSelection(), nil
	case "s":
		// Mock submit/apply of the selected set (placeholder — nothing installs).
		return m.submitMock(), nil
	case "enter", "right", "l":
		if n > 0 {
			m.view = viewDetail
			m.actionIdx = 0
		}
		return m, nil
	}
	return m, nil
}

// updateDetail handles the per-recommendation action-options list: move the
// selection, open a chosen action's placeholder text (enter), or go back to the
// menu.
func (m Model) updateDetail(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	actions := m.currentActions()
	switch msg.String() {
	case "esc", "b", "left", "h":
		m.view = viewMenu
		return m, nil
	case "up", "k":
		if m.actionIdx > 0 {
			m.actionIdx--
		}
		return m, nil
	case "down", "j":
		if m.actionIdx < len(actions)-1 {
			m.actionIdx++
		}
		return m, nil
	case "enter", "right", "l":
		if len(actions) > 0 {
			m.view = viewAction
		}
		return m, nil
	}
	return m, nil
}

// updateAction handles the placeholder/mock text screen: any back/confirm key
// returns to the action-options list. It performs NO install or system change
// (VAL-MENU-DETAIL-001) — it only shows text.
func (m Model) updateAction(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc", "b", "left", "h", "enter":
		m.view = viewDetail
		return m, nil
	}
	return m, nil
}

// currentActions returns the action-options for the currently-selected catalog
// entry (empty when the catalog is empty).
func (m Model) currentActions() []string {
	if m.menuIdx < 0 || m.menuIdx >= len(m.snap.Catalog) {
		return nil
	}
	return m.snap.Catalog[m.menuIdx].ActionOptions
}

// relayout (re)sizes the scrollable dashboard body to the current terminal,
// reserving space for the fixed banner header and the help footer.
func (m *Model) relayout() {
	header := m.headerView()
	footer := m.footerView()
	status := m.statusBarView()
	bodyH := m.height - lipgloss.Height(header) - lipgloss.Height(footer) - lipgloss.Height(status)
	if bodyH < 1 {
		bodyH = 1
	}
	width := m.width
	if width < 1 {
		width = 1
	}
	if !m.ready {
		m.vp = viewport.New(viewport.WithWidth(width), viewport.WithHeight(bodyH))
		m.ready = true
	} else {
		m.vp.SetWidth(width)
		m.vp.SetHeight(bodyH)
	}
	m.vp.SetContent(panelsView(m.snap))
}

// View returns the composed frame for the current screen. Setting AltScreen
// selects fullscreen vs inline; the renderer emits the alt-screen enter/exit
// sequences accordingly (VAL-UI-MODE-001 evidence: ESC[?1049h / ESC[?1049l).
func (m Model) View() tea.View {
	var content string
	if m.showHelp {
		// The help overlay is a modal: it replaces the main body but keeps the
		// header (banner + KPI strip), footer, and status bar so context is intact.
		content = lipgloss.JoinVertical(lipgloss.Left, m.headerView(), m.helpView(), m.footerView(), m.statusBarView())
		v := tea.NewView(content)
		v.AltScreen = m.fullscreen
		return v
	}
	switch m.view {
	case viewMenu:
		// The Projection panel sits just above the status bar, and only when the
		// user has selected ≥1 not-yet-active rec (projectionView returns "").
		parts := []string{m.headerView(), m.menuView(), m.footerView()}
		if proj := m.projectionView(); proj != "" {
			parts = append(parts, proj)
		}
		parts = append(parts, m.statusBarView())
		content = lipgloss.JoinVertical(lipgloss.Left, parts...)
	case viewDetail:
		content = lipgloss.JoinVertical(lipgloss.Left, m.headerView(), m.detailView(), m.footerView(), m.statusBarView())
	case viewAction:
		content = lipgloss.JoinVertical(lipgloss.Left, m.headerView(), m.actionView(), m.footerView(), m.statusBarView())
	case viewCompare:
		content = lipgloss.JoinVertical(lipgloss.Left, m.headerView(), m.compareView(), m.footerView(), m.statusBarView())
	case viewRating:
		content = lipgloss.JoinVertical(lipgloss.Left, m.headerView(), m.ratingDrillView(), m.footerView(), m.statusBarView())
	default:
		if !m.ready {
			content = m.headerView()
		} else {
			content = lipgloss.JoinVertical(lipgloss.Left, m.headerView(), m.vp.View(), m.footerView(), m.statusBarView())
		}
	}
	v := tea.NewView(content)
	v.AltScreen = m.fullscreen
	return v
}

func (m Model) headerView() string {
	banner := BannerWithFont(m.bannerFont)
	if m.dottedI {
		banner = BannerWithFontDotted(m.bannerFont)
	}
	banner = withBannerPrefix(banner, bannerPrefixGlyph(m.prefixIdx))
	return lipgloss.JoinVertical(lipgloss.Left,
		banner,
		subtitleStyle.Render("diagnose and optimize your AI-harness token economics"),
		kpiStrip(m.snap, m.width),
	)
}

// persistFontCmd returns a command that saves the current banner font to the
// profile, off the render path. It is a no-op when no persister is attached
// (tests, or a run with no writable profile).
func (m Model) persistFontCmd() tea.Cmd {
	save := m.saveFont
	if save == nil {
		return nil
	}
	font := m.bannerFont
	return func() tea.Msg {
		_ = save(font) // best-effort; a failed profile write must never disrupt the UI
		return nil
	}
}

func (m Model) footerView() string {
	mode := "inline"
	if m.fullscreen {
		mode = "fullscreen"
	}
	var help string
	switch m.view {
	case viewMenu:
		help = "↑/↓ move · space select · s submit (mock) · enter open · esc/b back · ? help · q quit"
	case viewDetail:
		help = "↑/↓ move · enter run (mock) · esc/b back · ? help · q quit"
	case viewAction:
		help = "esc/b/enter back · ? help · q quit"
	case viewCompare:
		help = "←/→ column · ↑/↓ item · space toggle · a add · A all-on · d remove · esc/b back · ? help · q quit"
	case viewRating:
		help = "rating rubric drill-down · esc/b back · ? help · q quit"
	default:
		help = "↑/↓ scroll · enter/m recs · c compare · r rating · w watch · f font · i ï · t glyph · ? help · q quit"
	}
	line := footerStyle.Render(help + "   ·   mode: " + mode + " · font: " + ResolveFont(m.bannerFont))
	// The watch indicator goes at the LEFT edge (never clipped by a narrow terminal,
	// unlike a trailing suffix), styled apart from the dim footer so it reads.
	if m.watch {
		return okStyle.Render("watch ● ") + line
	}
	return line
}
