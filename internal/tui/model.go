package tui

import (
	"strings"
	"time"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"tokenomics/internal/core/msg"
	"tokenomics/internal/core/recoverride"
	"tokenomics/internal/core/snapshot"
	"tokenomics/internal/core/social"
	"tokenomics/internal/core/usercatalog"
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
	viewSettings                   // the in-CLI Settings screen (#52) — SETTINGS ADDITIVE
	viewAuthoring                  // the local recommendation-authoring form (LOCAL RECOMMENDATION AUTHORING)
	viewMessages                   // the messaging notification center: thread list + unread (W-MSG-NOTIFY, ADR-M8)
	viewThread                     // one message thread (minimal here; the chat surface lands with W-MSG-CHAT)
	viewFriends                    // the friends list: friend edges + actor-relative state + last-synced marker (FRIENDSM-013, W-SOC-VIEWFRIENDS)
	viewImport                     // the interactive import picker for an inbound rec-share (#40 share/import flow, GAP-002)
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

	// bannerColorMode is the banner's color mode (0 static cyan→purple [default],
	// 1 dynamic score-band, 2+ animated), cycled live with the 'C' key and seeded from
	// the profile; saveBannerColorMode persists a change (nil = no-op in tests). See
	// banner_color.go.
	bannerColorMode     bannerColorMode
	saveBannerColorMode func(int) error
	// animPhaseAcc is the banner animation phase accumulator (#45/#52), a continuous
	// float advanced by effAnimSpeed()/bannerAnimCycleFrames each fixed-rate tick that
	// runs ONLY while an animated color mode is active. The speed setting changes how
	// fast the phase PROGRESSES (not the tick rate), so slow speeds glide smoothly.
	// animPhase() exposes it; the color math wraps it (HueColor) for a seamless loop.
	animPhaseAcc float64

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

	// ---- RECS REORDER (drag a rec up/down across ALL categories) --------------
	// reordering is true while the user drags the menuIdx-selected rec into a new
	// GLOBAL position (entered with 'r' in the recs view). While it is set the menu
	// keeps its FULL grouped layout (headers + details pane, unchanged) and up/down
	// MOVE the held rec instead of the cursor; 'r'/enter commit the new order
	// (persisted via saveRecOrder), esc cancels and restores reorderBackup. recOrder
	// is the persisted rec-ID order, re-applied to snap.Catalog on load and after
	// every watch refresh. When the held rec crosses a section boundary it ADOPTS
	// that section (its display category switches), recorded in recCategory and
	// persisted via saveRecCategory. Both are purely presentational display
	// overrides — they never affect detection or the effective-set tokenomics (the
	// engine used the real category at assembly time). See reorder_recs.go.
	reordering        bool
	mouseReorder      bool // true while a MOUSE drag-reorder is in progress (release commits)
	reorderBackup     []snapshot.CatalogEntry
	recOrder          []string
	saveRecOrder      func(order []string)
	recCategory       map[string]string // rec ID → overridden display section (presentational)
	recCategoryBackup map[string]string // snapshot for esc-cancel
	saveRecCategory   func(overrides map[string]string)

	// ---- EFFECTIVE ACTIVE SET (recstate #11 R2/R3) — ADDITIVE ----------------
	// effActivated / effDeactivated are the live overrides the menu SPACE key writes
	// on top of detection. The EFFECTIVE ACTIVE SET that drives EVERY tokenomics
	// figure (top-bar ×, banner SCORE color, the effective-× summary panel, and the
	// compare CURRENT baseline) is
	//     (detected-present MINUS effDeactivated) UNION effActivated
	// (see effectiveOnSet). SPACE on a GREEN(active) rec deactivates it (→WHITE,
	// dropping its multiplier from the set); SPACE on a WHITE(available-inactive) rec
	// re-activates it (→GREEN); SPACE on ○(not-present) is a no-op (toggleNote shows a
	// brief "not installed" hint). Both maps start nil, so a fresh Model's effective
	// set == the detected set and every figure renders exactly as before. See
	// projection.go (effectiveOnSet / effectiveMult / toggleActive).
	effActivated   map[string]bool
	effDeactivated map[string]bool
	// recstate #59: PERSISTED manual status overrides (recoverride.Store), driven by
	// the 'm' cycle key and mirrored by `tokenomics recs set`. Distinct from the
	// ephemeral effActivated/effDeactivated what-if set: these survive restarts and
	// carry provenance (rendered as a different-but-close shade). Loaded in NewModel.
	recOverrides recoverride.Store
	// toggleNote is the transient hint shown after a SPACE on a not-available rec.
	toggleNote string
	// submitNotice holds the transient authoring "saved" placeholder text, surfaced in
	// the menu's effective-set summary panel until the next key.
	submitNotice string
	// ---- end EFFECTIVE ACTIVE SET ----

	// Comparison-view state (VAL-COMPARE-001/002/003). columns are the side-by-side
	// scenarios (0 / current / mock…); compareCol is the focused column; compareRow
	// is the selected recommendation, shared across columns. Built lazily on first
	// entry so they reflect the current snapshot.
	columns    []compareColumn
	compareCol int
	compareRow int

	// showHelp toggles the '?' help overlay: a modal keybindings panel for the
	// current view. It is a global modal handled before per-view key dispatch, so
	// '?' opens it from anywhere and esc/'?' closes it. helpScroll is the scroll
	// offset within the overlay (grouped keys + full release notes are scrollable
	// with j/k, #48); it resets to 0 each time the overlay opens.
	showHelp   bool
	helpScroll int

	// tipIdx selects the rotating tip shown in the bottom cluster's TIPS line. It is
	// seeded from the profile (Profile.TipIndex) so the tip is stable per session and
	// rotation CONTINUES deterministically across launches, rather than flickering
	// between frames or being random per run. The 'T' key advances it live and persists
	// the new cursor via saveTipIndex. tipsDisabled hides the line entirely (the 'H'
	// key toggles + persists it via saveTipsDisabled); both persisters are nil in tests.
	tipIdx           int
	tipsDisabled     bool
	saveTipIndex     func(int) error
	saveTipsDisabled func(bool) error

	// statusMode is the current bottom-status-line mode (cycled with '.'); it is
	// seeded from the profile and persisted back via saveStatusMode so the user's
	// pick becomes the default. In statusContext mode a clock tick keeps HH:MM live.
	statusMode     statusMode
	saveStatusMode func(int) error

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

	// Dev-mode auto-reload state (#37). dev is the on/off toggle (--dev or ctrl+r);
	// devStamp is the running binary's baseline file stamp; reloadReq records that a
	// clean re-exec was requested (read by cmd/main.go after Run returns) once the
	// binary is rebuilt. Distinct from watch mode (which re-parses data in-process).
	dev       bool
	devStamp  string
	reloadReq bool

	// showReloadBanner raises the dev-mode reload banner (#37) at the top for the
	// first ~20s of a reloaded process (--reloaded): version + build id + what
	// changed. It auto-dismisses on a reloadBannerDoneMsg tick, or early on any
	// keypress. See reloadbanner.go.
	showReloadBanner bool

	// PowerShell shame line (#33). shamePowerShell is set in Run when the process is
	// launched under PowerShell; shameSeed is seeded once per session so the teasing
	// line + its color stay stable across frames and rotate across launches. POSIX
	// shells leave shamePowerShell false and show nothing. See shame.go.
	shamePowerShell bool
	shameSeed       int64

	// detailsVis controls the menu's right DETAILS SECTION (the descriptions panel,
	// #43 → R3). detailsAuto follows the terminal width (side-split when wide enough,
	// hidden entirely when narrow — no bottom fallback); detailsForceOpen / details
	// ForceClosed are the manual overrides driven by the 'd' toggle and esc-close.
	// See menu_descpanel.go (detailsShown / wideEnoughForSplit).
	detailsVis detailsVis

	// menuScroll is the vertical scroll offset (in rendered list lines) applied to
	// the menu's rec list when it OVERFLOWS the visible body rows (R1). It is 0 while
	// the list fits (mouse wheel then moves the selection instead of scrolling); it is
	// clamped to [0, menuMaxScroll()] and reset on menu entry / resize. See the
	// menuWheel / menuBodyRows helpers in menu_descpanel.go.
	menuScroll int

	// ---- SETTINGS SCREEN (#52) — ADDITIVE. See settings.go. ----
	// Navigation state for the in-CLI Settings screen: settingsIdx is the focused
	// row; prevView is the screen to return to when Settings closes (esc/S). A brief
	// settingsNotice ("saved ✓" / "reset ✓") surfaces the persistence indicator.
	settingsIdx    int
	prevView       viewState
	settingsNotice string
	// settingsDragRow is the row whose slider is being dragged with the mouse (#4),
	// or -1 when no drag is in progress. Set on a left-click of a numeric row, updated
	// on motion, cleared on release — so a drag is locked to the row it started on.
	settingsDragRow int
	// #12 — ADDITIVE. settingsRelnotes is true while the scrollable RELEASE-NOTES
	// sub-pane inside Settings is open (drilled in from the "Release notes" row);
	// relnotesScroll is its scroll offset (j/k + wheel). See settings.go relnotesView.
	settingsRelnotes bool
	relnotesScroll   int
	// animSpeed scales how fast the banner animation PROGRESSES (1.0 = default speed),
	// advancing the phase per fixed-rate tick — NOT the frame rate, so it stays smooth;
	// bandOffset is the SIGNED, CENTERED gradient band-width offset (#8, source of truth):
	// 0 = center/default (+0%), negative pulls the score-band colors closer, positive
	// spreads them farther, over the full [-3,+3] (±300%) range. Both are seeded from the
	// profile and persisted live. Zero/unset normalizes to the default (see effAnimSpeed /
	// bandOffset / effectiveBandWidth).
	animSpeed float64
	bandOff   float64
	// hueShift is the SIGNED, CENTERED banner HUE-SHIFT in DEGREES (#9, source of truth):
	// 0 = center/default (+0°, a HARD IDENTITY — today's exact colors), negative rotates
	// every banner color counter-clockwise around the wheel, positive clockwise, over the
	// full [-180,+180] range. It applies GLOBALLY to every color mode (static, dynamic,
	// animated) via rotateHue/rotateRamp. Seeded from the profile and persisted live; the
	// zero value is the identity default.
	hueShift float64
	// Persisters for the settings-only knobs that previously lived only in memory
	// (dottedI, prefixIdx) plus the new controls and the watch interval. Each is
	// nil in tests / when no writable profile exists (best-effort, off the render path).
	saveBannerDottedI   func(bool) error
	saveBannerPrefixIdx func(int) error
	saveAnimSpeed       func(float64) error
	saveBandOffset      func(float64) error
	saveHueShift        func(float64) error
	saveWatchInterval   func(int) error
	// ---- end SETTINGS SCREEN ----
	// LOCAL RECOMMENDATION AUTHORING (additive): authoring holds the in-TUI rec
	// authoring form while viewAuthoring is active (nil otherwise); authorSave is
	// the injected safeio/usercatalog-guarded persister. The 'a' key in the menu
	// opens the form; it is nil in tests / non-writable runs, where 'a' is a no-op.
	authoring  *RecAuthor
	authorSave AuthorSaveFunc
	// #1 Jump-to-Next-Actionable. jumpTargets is the ranked target list rebuilt from
	// the snapshot (NewModel + every refresh); jumpCursor is the ephemeral cycling
	// cursor (n/N). Focus is moved to the landed target on each cycle.
	jumpTargets []JumpTarget
	jumpCursor  int

	// #2 First-Run Quick-Wins triage card. showFirstRun raises the onboarding card on
	// the first dashboard (seeded from the profile); any key dismisses it and
	// saveFirstRunCardSeen persists the "seen" flag (nil = no-op in tests).
	showFirstRun         bool
	saveFirstRunCardSeen func(bool) error

	// #3 Efficiency Streak Flame: the launch-computed daily-return streak state,
	// rendered as a flame fragment beside the banner. Computed once in Run.
	streak StreakState

	// #7/#8 Freshness stamp + unit-economics inputs threaded from the parse layer:
	// the parsed session count and the newest source-file mtime (0 = degrade).
	sessions    int
	newestMTime time.Time

	// #9 Yank/Export shareable summary: transient "copied" toast, set on 'y' and
	// cleared on the next key (mirrors submitNotice's lifecycle).
	shareNotice string

	// #10 Type-Ahead Model Spotlight: the usage per-model filter (zero value =
	// inactive). '/' opens it; while open it captures typing.
	spot Spotlight

	// #11/#15/#16/#17/#20 Insights panels: 'x' toggles a set of read-only insight
	// panels (avoidable-spend Pareto, cache composition, ranked-for-you, peer bands,
	// budget runway) appended to the scrollable dashboard body — off by default so
	// the dashboard stays readable.
	showInsights bool

	// #13 Odometer count-up + milestone confetti. Both zero values are inert: the
	// odometer sweeps the savings headline on load; the confetti bursts when a
	// savings milestone is crossed on a watch refresh.
	odometer Odometer
	confetti Confetti

	// ---- MESSAGING NOTIFICATION SURFACE (W-MSG-NOTIFY, additive) ----
	// All state is SEEDED off the render path (Init/refresh tea.Cmds + injected
	// closures); View() only formats what is already here and never touches the
	// store (VAL-NOTIFY-007/012). Unread itself lives in the msg store — it
	// survives a dev re-exec because only --resume-view needs to round-trip
	// (ADR-M2/VAL-NOTIFY-011). nil closures ⇒ the messaging surfaces are inert
	// (tests / store unavailable), exactly like authorSave==nil.
	loadBadge   func() (msg.Badge, error)
	loadThreads func() ([]msg.ThreadMeta, error)
	loadThread  func(threadID string, since int64) ([]msg.Message, error)
	markRead    func(threadID string, upto int64) error
	syncInbox   func() error // transport pull+ingest (wired by the sync slice; nil ⇒ local-only refresh)
	msgBadge    msg.Badge
	// msgBadgeStr is the PRE-RENDERED status-bar badge fragment ("msg ● 3"),
	// rebuilt only when the badge changes (setMsgBadge) so the View() hot path
	// appends a ready string — allocation-free badge overhead (VAL-NOTIFY-007).
	msgBadgeStr   string
	msgThreads    []msg.ThreadMeta
	msgCursor     int
	msgToast      string // transient "message sent"/"new reply" toast; cleared on next key (submitNotice idiom, VAL-NOTIFY-010)
	msgSyncing    bool   // single-flight refresh guard (reloading idiom, VAL-NOTIFY-015)
	msgLastSync   time.Time
	msgPrevView   viewState // view to return to on esc (the Settings prevView idiom)
	msgThreadID   string
	msgThreadMsgs []msg.Message
	// ---- W-MSG-CHAT: the compose surface + consent lifecycle (DESIGN 7/10) ----
	// sendMessage stamps From = the dev's own dev_id in the DI layer and rides
	// Store.Send (the consent-gated path); chatConsent/grantChatConsent read and
	// grant the ONE enumerated chat scope; selfThread is the DI-computed
	// "admin:<dev>" (core and the TUI never derive identity, CHAT-005/006).
	sendMessage      func(threadID, kind string, body msg.SealedBody) error
	chatConsent      func() (granted, set bool)
	grantChatConsent func() error
	selfThread       func() string
	socialCounts     func() social.SocialSummary // T5 badge split (VAL-SOC-007); nil ⇒ zero
	socialSummary    social.SocialSummary        // cached counts, refreshed OFF the render path
	msgCompose       *msgCompose                 // open compose form; owns the keyboard while non-nil
	msgDisabled      bool                        // consent revoked: sends blocked, honest empty state (CHAT-020)
	// FRIENDSM-013 view-friends surface (W-SOC-VIEWFRIENDS): the frame state, the
	// off-render authoritative-mirror read closure (nil ⇒ inert, the AuthorSave
	// idiom), and the view to return to on esc (the msgPrevView idiom).
	friends         friendsFrame
	loadFriends     func() ([]social.FriendView, error)
	friendsPrevView viewState
	// GAP-002 / #40 interactive import: the picker overlay (viewImport) opened with
	// 'I' on a thread carrying a rec-share, its bound apply closure, and the view to
	// return to on accept/cancel. importFromShare is the injected DI seam (nil ⇒
	// inert in tests, the AuthorSave idiom); it reuses the SAME
	// UnpackShare→BuildPlan→Apply machinery as the headless `msg import`.
	importPicker    *importPickerModel
	importApply     func(ids []string) (string, error)
	importPrevView  viewState
	importFromShare func(share msg.Message) (plan social.ImportPlan, current usercatalog.Store, from string, apply func(ids []string) (string, error), ok bool)

	quitting bool
}

// streakBaselineScore is the fixed "held the bar" rating target used by the
// Efficiency Streak Flame (#3) when no profile-derived baseline is available.
const streakBaselineScore = 70

// NewModel builds the dashboard model. fullscreen selects the alt-screen
// (fullscreen) presentation; false selects inline (scrolling) presentation. The
// banner font defaults to DefaultBannerFont; callers (Run) override it from the
// profile/--font and can attach a saveFont persister.
func NewModel(s snapshot.Snapshot, fullscreen bool) Model {
	return Model{
		snap: s, fullscreen: fullscreen, bannerFont: DefaultBannerFont,
		// recstate #11: effective-set overrides start empty (effective set == detected).
		effActivated: map[string]bool{}, effDeactivated: map[string]bool{},
		recOverrides: loadRecOverrides(),
		// #52 settings defaults (bandOffset zero-value = center/+0% default)
		animSpeed:       1.0,
		settingsDragRow: -1, // #4 no slider drag in progress
		// #1 seed the jump target list from the snapshot; #13 seed the odometer sweep.
		jumpTargets: BuildJumpTargets(s),
		odometer:    NewOdometer(s.Savings.TotalUSD, s.Savings.TokensSaved),
	}
}

// Init performs no I/O; bubbletea sends an initial WindowSizeMsg that triggers
// the first layout. When watch mode starts on (via --watch), it also kicks off the
// refresh heartbeat off the render path.
func (m Model) Init() tea.Cmd {
	var cmds []tea.Cmd
	if m.watch {
		cmds = append(cmds, tickCmd(m.effectiveInterval()))
	}
	if m.dev {
		cmds = append(cmds, devPollCmd(m.devStamp))
	}
	if m.statusMode == statusContext {
		cmds = append(cmds, clockTickCmd())
	}
	if m.showReloadBanner {
		cmds = append(cmds, reloadBannerCmd())
	}
	if m.bannerColorMode.animated() {
		cmds = append(cmds, m.bannerAnimCmd())
	}
	if m.loadBadge != nil {
		// Seed the unread badge from the store OFF the render path (a tea.Cmd runs
		// in its own goroutine): View() only ever formats the pre-seeded value and
		// never computes the badge itself (VAL-NOTIFY-007).
		cmds = append(cmds, m.loadBadgeCmd())
	}
	if m.view == viewMessages {
		// A dev re-exec resumed straight into the inbox (--resume-view=messages):
		// seed the thread list too, so the reopened center is populated from the
		// store, not empty (VAL-NOTIFY-011).
		if c := m.loadThreadsCmd(); c != nil {
			cmds = append(cmds, c)
		}
	}
	return tea.Batch(cmds...)
}

// Update dispatches by the current view. Quit keys are global; every other key
// is interpreted per screen so the same keys mean "move/select/back" in the
// menu and "scroll" on the dashboard.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		firstSize := !m.ready
		m.relayout()
		// #13 kick the savings odometer count-up once, on the first layout. It runs
		// off Init (which must stay nil without watch/dev/banner); tests' sizeModel
		// discards this cmd. Inert once the odometer has settled.
		if firstSize && !m.odometer.Done() {
			return m, OdometerTickCmd()
		}
		return m, nil

	case msgBadgeMsg:
		// Messaging (W-MSG-NOTIFY): badge/thread/sync results arrive as typed
		// messages from command goroutines — the store is never read in View().
		return m.onMsgBadge(msg)
	case msgThreadsMsg:
		return m.onMsgThreads(msg)
	case msgSyncDoneMsg:
		return m.onMsgSyncDone(msg)
	case msgThreadMsgsMsg:
		return m.onMsgThreadMsgs(msg)
	case msgSocialMsg:
		return m.onMsgSocial(msg)
	case msgSentMsg:
		return m.onMsgSent()
	case friendsLoadedMsg:
		// FRIENDSM-013: a fresh authoritative friend-edge read from loadFriendsCmd's
		// command goroutine — the local mirror is never read on the render path.
		return m.onFriendsLoaded(msg)

	case tickMsg:
		// Watch heartbeat: reschedule + (maybe) kick off an async reload. Runs off
		// the render path so the UI is never blocked during a refresh.
		return m.onTick()

	case snapshotMsg:
		// A finished async reload: swap in the new snapshot flicker-free, preserving
		// scroll/selection/focus.
		prev := m.snap.Savings.TotalUSD // #13 capture pre-refresh savings for milestone check
		nm := m.onSnapshot(msg)
		nm.snap.Catalog = applyRecOrder(nm.snap.Catalog, nm.recOrder)       // keep the user's custom order across refreshes
		nm.snap.Catalog = applyRecCategory(nm.snap.Catalog, nm.recCategory) // keep switched display sections across refreshes
		// #13 fire a confetti burst when a savings milestone is crossed this refresh.
		if ms := CrossedMilestone(prev, nm.snap.Savings.TotalUSD); ms > 0 {
			nm.confetti = NewConfetti(ms)
			return nm, ConfettiTickCmd()
		}
		return nm, nil

	case OdometerTickMsg:
		// #13 advance the savings count-up; stop rescheduling once settled.
		m.odometer = m.odometer.Advance()
		if m.ready {
			m.vp.SetContent(m.dashboardBody())
		}
		if !m.odometer.Done() {
			return m, OdometerTickCmd()
		}
		return m, nil

	case ConfettiTickMsg:
		// #13 advance the milestone burst; self-clears when the animation ends.
		m.confetti = m.confetti.Advance()
		if m.confetti.Active() {
			return m, ConfettiTickCmd()
		}
		return m, nil

	case clockTickMsg:
		// Keeps the status-line clock (mode 3) live; the tick only re-schedules while
		// that mode is active, so it costs nothing otherwise and adds no flicker (the
		// diff renderer repaints only the HH:MM cells).
		if m.statusMode == statusContext {
			return m, clockTickCmd()
		}
		return m, nil

	case reloadBannerDoneMsg:
		// Auto-dismiss the reload banner after ~20s. If a keypress already dismissed
		// it, this is a no-op (and skips the clear so nothing flickers).
		if m.showReloadBanner {
			m.showReloadBanner = false
			return m, tea.ClearScreen
		}
		return m, nil

	case bannerAnimTickMsg:
		// Banner animation heartbeat (#45): advance one frame while an animated color
		// mode is active; self-cancels otherwise. No relayout/clear — only banner cells
		// change, so the diff repaint is flicker-free.
		return m.onBannerAnimTick()

	case tea.MouseWheelMsg:
		// Mouse support (#16 / R1). On the dashboard the wheel scrolls the scrollable
		// viewport. In the RECS menu the wheel is context-sensitive (menuWheel): it moves
		// the SELECTION when the whole list fits, and SCROLLS the list when it overflows.
		// Every other view ignores the wheel so it can't move a cursor. Mouse events only
		// arrive in fullscreen (View sets MouseMode only when m.fullscreen), mirroring #16.
		if m.view == viewDashboard && m.ready {
			var cmd tea.Cmd
			m.vp, cmd = m.vp.Update(msg)
			return m, cmd
		}
		if m.view == viewMenu && m.ready {
			return m.menuWheel(msg), nil
		}
		// #12 — ADDITIVE: the Settings release-notes sub-pane scrolls with the wheel.
		if m.view == viewSettings && m.settingsRelnotes {
			switch msg.Mouse().Button {
			case tea.MouseWheelDown:
				if m.relnotesScroll < m.relnotesMaxScroll() {
					m.relnotesScroll++
				}
			case tea.MouseWheelUp:
				if m.relnotesScroll > 0 {
					m.relnotesScroll--
				}
			}
			return m, nil
		}
		return m, nil

	// ---- #4 SETTINGS SLIDERS + MOUSE — ADDITIVE (guarded to viewSettings). ----
	// Mouse events only ever arrive in fullscreen (View sets MouseMode only then). For
	// every non-settings view these three cases fall through to (m, nil), so the
	// wheel-only behavior elsewhere is unchanged.
	case tea.MouseClickMsg:
		e := msg.Mouse()
		if e.Button != tea.MouseLeft {
			return m, nil
		}
		if m.view == viewMenu && m.ready {
			// Mouse-drag reorder: grab the rec under the cursor and enter reorder mode
			// (motion moves it, release commits) — the mouse twin of the 'r' keyboard flow.
			if idx, ok := m.menuRowAt(e.Y); ok {
				m.menuIdx = idx
				m = m.enterReorder()
				if m.reordering {
					m.mouseReorder = true
				}
			}
			return m, nil
		}
		if m.view != viewSettings || m.settingsRelnotes {
			// #12 — ADDITIVE: the release-notes sub-pane has no clickable rows.
			return m, nil
		}
		if row, ok := m.settingsRowAt(e.Y); ok {
			m.settingsIdx = row
			kind := settingsRows()[row].kind
			if numericSetting(kind) {
				// A numeric row: set the value from the click's X on the track and start a
				// drag locked to this row (motion updates it, release ends it).
				m.settingsDragRow = row
				nm, cmd := m.settingsApplySliderX(kind, e.X)
				return nm, cmd
			}
			// A bool/enum/reset row: reuse the keyboard activation (toggle / cycle / reset).
			return m.activateSetting(kind)
		}
		return m, nil

	case tea.MouseMotionMsg:
		e := msg.Mouse()
		if e.Button != tea.MouseLeft {
			return m, nil
		}
		if m.view == viewMenu && m.mouseReorder {
			// Drag: move the held rec toward the row now under the cursor (step by step,
			// so the held rec follows the pointer). Bounds are guarded in reorderMove.
			if idx, ok := m.menuRowAt(e.Y); ok {
				for m.menuIdx < idx {
					m = m.reorderMove(1)
				}
				for m.menuIdx > idx {
					m = m.reorderMove(-1)
				}
			}
			return m, nil
		}
		if m.view != viewSettings || m.settingsDragRow < 0 {
			return m, nil
		}
		kind := settingsRows()[m.settingsDragRow].kind
		if !numericSetting(kind) {
			return m, nil
		}
		// Ignore e.Y so the grab stays locked to the row the drag started on; recompute
		// the rung from e.X (debounced to rung crossings inside settingsApplySliderX).
		nm, cmd := m.settingsApplySliderX(kind, e.X)
		return nm, cmd

	case tea.MouseReleaseMsg:
		if m.view == viewMenu && m.mouseReorder {
			// End the mouse drag-reorder: commit the new global order (persisted).
			m.mouseReorder = false
			m = m.commitReorder()
			return m, nil
		}
		m.settingsDragRow = -1
		return m, nil
	// ---- end #4 SETTINGS MOUSE ----

	case devTickMsg:
		// Dev-mode heartbeat: keep polling the binary's file stamp while dev is on.
		return m.onDevTick()

	case devReloadMsg:
		// The binary was rebuilt: request a clean re-exec (flag + quit; main re-execs).
		return m.onDevReload()

	case devQuitMsg:
		m.quitting = true
		return m, tea.Quit

	case tea.KeyPressMsg:
		// The dev-mode reload banner is dismissed by ANY key (quit keys still quit);
		// the dismissing key is swallowed so it doesn't also navigate. Geometry shrinks
		// when it disappears, so clear once to avoid ghost rows.
		if m.showReloadBanner {
			if s := msg.String(); s == "q" || s == "ctrl+c" {
				m.quitting = true
				return m, tea.Quit
			}
			m.showReloadBanner = false
			return m, tea.ClearScreen
		}
		// LOCAL RECOMMENDATION AUTHORING (additive): while the authoring form is open
		// every key is routed to it FIRST, so typed text (including 'q', 'f', space, …)
		// edits the form instead of firing a global shortcut. updateAuthoring owns esc
		// (cancel) / ctrl+s (save) / ctrl+c (quit).
		if m.view == viewAuthoring {
			return m.updateAuthoring(msg)
		}
		// GAP-002 interactive import: while the picker is open it OWNS every key
		// (space/arrows/enter/esc/q) — the same early-route guarantee as authoring, so
		// a global shortcut ('i' wordmark, 'q' quit, …) can never fire mid-review.
		if m.view == viewImport {
			return m.updateImport(msg)
		}
		// W-MSG-CHAT: while a message compose form (or its one-time consent
		// prompt) is open, every key routes to it FIRST — the same guarantee as
		// authoring: typed text can never fire a global shortcut, and an
		// inbound message never steals the buffer (VAL-NOTIFY-008, CHAT-013).
		if m.msgCompose != nil {
			return m.updateMsgCompose(msg)
		}
		// #2 First-run Quick-Wins card: ANY key dismisses it (and only that — the key
		// doesn't also navigate), persisting the "seen" flag so it shows once. Quit
		// keys still quit (handled below only after this returns on non-quit keys).
		if m.showFirstRun && m.view == viewDashboard && HasQuickWins(m.snap) {
			if s := msg.String(); s == "q" || s == "ctrl+c" {
				m.quitting = true
				return m, tea.Quit
			}
			m.showFirstRun = false
			return m, tea.Batch(m.persistFirstRunSeenCmd(), tea.ClearScreen)
		}
		// #9 clear the transient "copied" toast on the next keypress (mirrors submitNotice).
		m.shareNotice = ""
		// Messaging toast shares the same lifecycle: any key clears it (VAL-NOTIFY-010).
		m.msgToast = ""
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
			// The new font may be a different height, shifting everything below the
			// banner; clear once so the diff renderer can't leave stale rows behind.
			return m, tea.Batch(m.persistFontCmd(), tea.ClearScreen)
		case "w":
			// Toggle watch mode (live refresh) — a global toggle handled before any
			// per-view dispatch (VAL-WATCH-001).
			return m.toggleWatch()
		case "ctrl+r":
			// Toggle dev-mode auto-reload (#37) — a global toggle, distinct from watch
			// ('w' re-parses data; ctrl+r re-execs the rebuilt binary).
			return m.toggleDev()
		case ".":
			// Cycle the bottom status-line mode (action → value → context) and persist
			// the choice as the default. No geometry change (single-line band), so no
			// clear needed; the context mode starts its clock tick.
			return m.cycleStatusMode()
		case "i":
			// Toggle the banner WORDMARK between "Tokenomics" and "Tokenomïcs"
			// (VAL-BANNER-TEXT-001) — a global toggle, distinct from the 'f' font
			// cycle. The dotted variant is taller, so clear once (see below).
			m.dottedI = !m.dottedI
			if m.ready {
				m.relayout()
			}
			return m, tea.ClearScreen
		case "t":
			// Cycle the decorative banner PREFIX glyph (VAL-BANNER-PREFIX-001) — a
			// global cycle, distinct from the 'f' font and 'i' wordmark toggles. The
			// glyph is big block art (never fed to go-figure), so it is crash-proof.
			m.prefixIdx = (m.prefixIdx + 1) % len(bannerPrefixes)
			if m.ready {
				m.relayout()
			}
			return m, tea.ClearScreen
		case "C":
			// Cycle the banner COLOR mode (static → dynamic score-band → …) and persist
			// it (#44/#45). Color-only change (no geometry), so no relayout/clear needed.
			return m.cycleBannerColorMode()
		case "T":
			// Advance the rotating tips line to the NEXT tip on demand and PERSIST the
			// cursor, so rotation continues deterministically across launches (#35).
			// Single line, so no relayout/clear. A no-op when tips are hidden/empty.
			return m.nextTip()
		case "H":
			// Hide/show the tips line, PERSISTED as the default (#35 disable config).
			return m.toggleTipsDisabled()
		case "S", ",":
			// Open/close the in-CLI Settings screen (#52) — a global toggle handled
			// before per-view dispatch, like the '?' help modal. Opening remembers the
			// current view so esc/S returns to it; the live banner preview above the list
			// re-renders through composeScreen. Clear once (geometry differs).
			return m.toggleSettings()
		case "M":
			// Open the messaging notification center (ADR-M8: 'M' shift+m — 'm' stays
			// the recs menu). A global key following the Settings idiom: remember the
			// current view for esc-return, clear once (geometry differs). While the
			// authoring form owns input this line is never reached (the compose
			// short-circuit above routes every key to the form first).
			return m.openMessages()
		case "P":
			// Open the friends list (FRIENDSM-013, W-SOC-VIEWFRIENDS): the social
			// twin of the messaging center. 'P' for peers (the domain term is
			// FriendView.Peer) — 'F'/'f' are taken (feedback / banner font). A
			// global key following the same 'M'/Settings idiom: remember the current
			// view for esc-return, clear once (geometry differs), and seed a fresh
			// authoritative-mirror read off the render path.
			return m.openFriends()
		}
		// A banner-geometry change ('f'/'i'/'t') shifts the rows below it. bubbletea's
		// diff renderer can leave stale content when the layout height changes, so
		// those handlers issue a one-shot tea.ClearScreen (only on the explicit
		// keypress — the automatic watch refresh never changes geometry and stays
		// flicker-free).
		// Help overlay is a global modal handled before any per-view dispatch: '?'
		// toggles it from anywhere; while it is open esc/'?' close it and every
		// other key is swallowed so the overlay stays put (VAL-HELP-001).
		if msg.String() == "?" {
			m.showHelp = !m.showHelp
			m.helpScroll = 0 // always open at the top
			return m, nil
		}
		if m.showHelp {
			// While the overlay is open esc/'?' close it; j/k/g/G scroll the grouped
			// keys + full release notes (#48); every other key is swallowed so the
			// modal stays put (VAL-HELP-001).
			switch msg.String() {
			case "esc":
				m.showHelp = false
			case "down", "j":
				if m.helpScroll < m.helpMaxScroll() {
					m.helpScroll++
				}
			case "up", "k":
				if m.helpScroll > 0 {
					m.helpScroll--
				}
			case "g", "home":
				m.helpScroll = 0
			case "G", "end":
				m.helpScroll = m.helpMaxScroll()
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
		case viewSettings:
			return m.updateSettings(msg) // #52 — ADDITIVE
		case viewMessages:
			return m.updateMessages(msg) // W-MSG-NOTIFY — ADDITIVE
		case viewThread:
			return m.updateThread(msg) // W-MSG-NOTIFY (minimal; chat lands with W-MSG-CHAT)
		case viewFriends:
			return m.updateFriendsView(msg) // FRIENDSM-013 — ADDITIVE (W-SOC-VIEWFRIENDS)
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
	// #10 Type-Ahead Model Spotlight: while the filter is open it captures ALL
	// keystrokes (typing/backspace/enter/esc) before normal nav dispatch. Re-render
	// the scroll body so matching rows highlight and others dim as the user types.
	if m.spot.HandleKey(msg) {
		if m.ready {
			m.vp.SetContent(m.dashboardBody())
		}
		return m, nil
	}
	switch msg.String() {
	case "esc":
		m.quitting = true
		return m, tea.Quit
	case "/":
		// #10 open the spotlight filter over the usage per-model table.
		m.spot.Activate()
		if m.ready {
			m.vp.SetContent(m.dashboardBody())
		}
		return m, nil
	case "n":
		// #1 jump to the NEXT actionable target (highest-$ rec / cost anomaly) and
		// move real focus to it. Guarded so it is inert when there is nothing to jump to.
		return m.jumpTo(true)
	case "N":
		// #1 jump to the PREVIOUS actionable target.
		return m.jumpTo(false)
	case "y":
		// #9 Yank: copy the shareable summary (grade/×/$/top rec) to the clipboard via
		// OSC 52 and flash a transient "copied" toast.
		m.shareNotice = ShareConfirmation()
		return m, CopySummaryCmd(m.snap)
	// NOTE: the dashboard 'S' sparkline-cycle case was removed — the global 'S' opens
	// Settings (handled before per-view dispatch in Update), so this case was dead. The
	// dashboard trend table has no sparkline-cycle key. (#5 keybindings audit.)
	case "x":
		// #11/#15/#16/#17/#20 toggle the extra read-only insight panels in the
		// scrollable dashboard body. Height changes, so clear once.
		m.showInsights = !m.showInsights
		if m.ready {
			m.vp.SetContent(m.dashboardBody())
		}
		return m, tea.ClearScreen
	case "enter", "m", "right", "l":
		if len(m.snap.Catalog) > 0 {
			m.view = viewMenu
			if m.menuIdx >= len(m.snap.Catalog) {
				m.menuIdx = 0
			}
			m.menuScroll = 0 // R1: start the list unscrolled on every menu entry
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
	if m.reordering {
		// Reorder (drag) mode: up/down MOVE the held rec across the whole flat list;
		// o/enter commit the new order, esc cancels. All other keys are swallowed so
		// the drag can't be interrupted mid-move. ('o' — not 'r' — enters and commits
		// reorder now that 'r' is the global-style rating drill-down from the menu.)
		switch msg.String() {
		case "up", "k":
			return m.reorderMove(-1), nil
		case "down", "j":
			return m.reorderMove(1), nil
		case "o", "enter":
			return m.commitReorder(), tea.ClearScreen
		case "esc":
			return m.cancelReorder(), tea.ClearScreen
		}
		return m, nil
	}
	switch msg.String() {
	case "esc":
		// R3: esc CLOSES the details section first when it is open, and only backs out to
		// the dashboard once it is already closed. b/h/← are the direct back-to-dashboard
		// keys (they never touch the details section).
		if m.detailsShown() {
			m.detailsVis = detailsForceClosed
			return m, tea.ClearScreen
		}
		m.view = viewDashboard
		return m, nil
	case "b", "left", "h":
		m.view = viewDashboard
		return m, nil
	case "up", "k":
		// Wrap-around nav through ONE hidden "nothing selected" sentinel slot
		// (menuIdx == -1) between the bottom and the top: from the top, up →
		// sentinel; from the sentinel, up → the bottom rec (VAL-MENU-NAV).
		switch {
		case n == 0:
			m.menuIdx = -1
		case m.menuIdx < 0:
			m.menuIdx = n - 1 // sentinel → bottom
		case m.menuIdx == 0:
			m.menuIdx = -1 // top → sentinel
		default:
			m.menuIdx--
		}
		m.nudgeMenuScroll() // R1: keep the selected row visible while overflowing
		return m, nil
	case "down", "j":
		switch {
		case n == 0:
			m.menuIdx = -1
		case m.menuIdx < 0:
			m.menuIdx = 0 // sentinel → top
		case m.menuIdx == n-1:
			m.menuIdx = -1 // bottom → sentinel
		default:
			m.menuIdx++
		}
		m.nudgeMenuScroll()
		return m, nil
	case "g", "home":
		m.menuIdx = 0
		m.nudgeMenuScroll()
		return m, nil
	case "G", "end":
		if n > 0 {
			m.menuIdx = n - 1
		}
		m.nudgeMenuScroll()
		return m, nil
	case " ", "space":
		// recstate #11 R2: SPACE toggles the focused rec's EFFECTIVE ACTIVE state
		// (green↔white); a not-available rec is a no-op. This moves the LIVE effective
		// set, so all tokenomics numbers recompute. The summary panel appearing/
		// disappearing is a multi-row geometry jump in the pinned bottom cluster, so
		// clear once (like f/i/t) to avoid stale rows ghosting.
		return m.toggleActive(), tea.ClearScreen
	case "m":
		// recstate #59: cycle the focused rec's PERSISTED status override
		// (not-installed → available → active → auto). Geometry can shift (note
		// line), so clear once like space.
		return m.cycleOverride(), tea.ClearScreen
	case "d":
		// R3: toggle the DETAILS SECTION. 'd' force-OPENS it (even on a narrow terminal,
		// where it renders as a full-width panel below the list since there is no room for
		// a side-split) and force-CLOSES it when it is currently shown. Show/hide is a
		// horizontal/vertical geometry change, so clear once to avoid stale cells ghosting.
		if m.detailsShown() {
			m.detailsVis = detailsForceClosed
		} else {
			m.detailsVis = detailsForceOpen
		}
		return m, tea.ClearScreen
	case "a":
		// LOCAL RECOMMENDATION AUTHORING (additive): open the in-TUI authoring form so
		// the user can draft a new recommendation. No-op when no persister is attached
		// (tests / non-writable run). The full-screen form replaces the body, so clear.
		if m.authorSave != nil {
			a := NewRecAuthor(m.authorSave)
			m.authoring = &a
			m.view = viewAuthoring
			return m, tea.ClearScreen
		}
		return m, nil
	case "o":
		// Enter REORDER (drag) mode on the selected rec: up/down then move it up or
		// down across the whole flat list (all categories); o/enter set, esc cancel.
		// (Moved off 'r' — that key is now the rating drill-down, reachable from the
		// recs menu landing just like the dashboard. Reorder is also available via
		// mouse-drag and the headless `recs order/move` CLI.)
		if n > 0 {
			return m.enterReorder(), tea.ClearScreen
		}
		return m, nil
	case "c":
		// Open the side-by-side comparison view (VAL-COMPARE-001) directly from the
		// recs menu — the default landing view (dev.go). Compare has no menu-local
		// meaning, so it mirrors the dashboard's 'c' from here too.
		return m.enterCompare()
	case "r":
		// Open the rating rubric drill-down (VAL-RATING-DRILL-001) from the menu
		// landing, matching the dashboard's 'r'. Reorder moved to 'o' to free this key.
		nm, _ := m.enterRating()
		return nm, nil
	case "enter", "right", "l":
		if n > 0 && m.menuIdx >= 0 { // no rec is selected on the sentinel slot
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

// updateAuthoring handles the in-TUI recommendation-authoring form (LOCAL
// RECOMMENDATION AUTHORING). ctrl+c quits the whole app; every other key is
// delegated to the form (which owns esc-cancel / ctrl+s-save and free text
// entry). When the form finishes it returns to the menu — showing the saved
// path as the submit notice on success, nothing on cancel. The authored rec
// lands in the store immediately; it appears in the menu on the next reload
// ('w' watch, --dev re-exec, or relaunch), since the current snapshot is fixed.
func (m Model) updateAuthoring(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.authoring == nil {
		m.view = viewMenu
		return m, nil
	}
	if msg.String() == "ctrl+c" {
		m.quitting = true
		return m, tea.Quit
	}
	if m.authoring.handleKey(msg) {
		if !m.authoring.aborted && m.authoring.savedPath != "" {
			m.submitNotice = "✓ recommendation saved " + m.authoring.savedPath + " — reload (w) to see it"
		}
		m.authoring = nil
		m.view = viewMenu
		return m, tea.ClearScreen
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
	m.vp.SetContent(m.dashboardBody())
	// R1: a resize changes how many list rows are visible, so re-clamp the menu scroll
	// (this also snaps it back to 0 whenever the list now fits). Gate it to the menu
	// view: clampMenuScroll renders the whole menu (menuView + header + bottom cluster)
	// to measure fit, which is wasted work — and, on this shared per-resize path, enough
	// added latency to perturb the frame renderer — in every non-menu view. The offset
	// is reset to 0 on menu entry anyway, so nothing needs clamping until we're in it.
	if m.view == viewMenu {
		m.clampMenuScroll()
	}
}

// View returns the composed frame for the current screen. Setting AltScreen
// selects fullscreen vs inline; the renderer emits the alt-screen enter/exit
// sequences accordingly (VAL-UI-MODE-001 evidence: ESC[?1049h / ESC[?1049l).
func (m Model) View() tea.View {
	var content string
	switch {
	case m.showFirstRun && m.view == viewDashboard && HasQuickWins(m.snap):
		// #2 First-Run Quick-Wins triage card replaces the dashboard body on the very
		// first launch; any key dismisses it (handled in Update). It self-hides for an
		// already-optimized user (HasQuickWins false → normal dashboard).
		content = m.composeScreen(m.FirstRunCardView())
	case m.showHelp:
		// The help overlay is a modal: it replaces the main body but keeps the
		// header (banner + KPI strip), footer, and status bar so context is intact.
		content = m.composeScreen(m.helpView())
	case m.view == viewMenu:
		// The rec list, with the color-tinted descriptions panel split to its right
		// when the terminal is wide enough (#43). The Projection panel is NOT part of
		// the body — composeScreen pins it full-width above the status bar.
		content = m.composeScreen(m.menuBodyView())
	case m.view == viewDetail:
		content = m.composeScreen(m.detailView())
	case m.view == viewAction:
		content = m.composeScreen(m.actionView())
	case m.view == viewCompare:
		content = m.composeScreen(m.compareView())
	case m.view == viewRating:
		content = m.composeScreen(m.ratingDrillView())
	case m.view == viewSettings && m.settingsRelnotes:
		// #12 — ADDITIVE. The scrollable release-notes sub-pane, drawn through
		// composeScreen like the settings list so the real banner stays on top.
		content = m.composeScreen(m.relnotesView())
	case m.view == viewSettings:
		// #52 — ADDITIVE. Goes through composeScreen so the REAL header banner draws
		// on top: adjusting a setting re-renders the live banner preview instantly.
		content = m.composeScreen(m.settingsView())
	case m.view == viewAuthoring && m.authoring != nil:
		// LOCAL RECOMMENDATION AUTHORING (additive): the authoring form body, framed
		// like every other view.
		content = m.composeScreen(m.authoring.bodyView())
	case (m.view == viewMessages || m.view == viewThread) && m.msgCompose != nil:
		// W-MSG-CHAT: an open compose form (or its one-time consent prompt)
		// replaces the messaging view content while it owns the keyboard.
		content = m.composeScreen(m.msgComposeView())
	case m.view == viewMessages:
		// Messaging notification center (W-MSG-NOTIFY): thread list + unread counts
		// + last-synced line. Pure formatting of pre-seeded state — no store call
		// ever happens on this path (VAL-NOTIFY-007/012).
		content = m.composeScreen(m.messagesView())
	case m.view == viewThread:
		// One message thread with its chat history (W-MSG-CHAT).
		content = m.composeScreen(m.threadView())
	case m.view == viewFriends:
		// Friends list (FRIENDSM-013): friend edges + actor-relative state + the
		// last-synced marker. Pure formatting of the pre-seeded frame — the local
		// mirror is never read on this path (VAL-SOC-007 / VAL-NOTIFY-012).
		content = m.composeScreen(m.friends.friendsView())
	case m.view == viewImport && m.importPicker != nil:
		// GAP-002 interactive import picker (#40): review-before-accept for an
		// inbound rec-share, framed like every other overlay view.
		content = m.composeScreen(m.importPicker.render())
	default:
		if !m.ready {
			content = m.headerView()
		} else {
			content = m.composeScreen(m.vp.View())
		}
	}
	// #13 milestone confetti: overlay one burst line above everything while active;
	// it self-clears to "" when the ~1s animation ends.
	if burst := m.confetti.Render(m.width); burst != "" {
		content = lipgloss.JoinVertical(lipgloss.Left, burst, content)
	}
	v := tea.NewView(content)
	v.AltScreen = m.fullscreen
	// Mouse support (#16): enable wheel/cell-motion tracking ONLY in fullscreen, where
	// wheel-scrolling the dashboard body is natural; inline mode leaves the mouse to
	// the terminal so the user keeps native click-drag text selection in scrollback.
	if m.fullscreen {
		v.MouseMode = tea.MouseModeCellMotion
	}
	return v
}

// composeScreen lays out a full frame: the header, the given body parts, then a
// filled gap, then the pinned bottom cluster (footer, the optional full-width
// Projection panel, and the status bar) anchored to the terminal's bottom rows
// (VAL-STATUSBAR-PIN-001 / VAL-PROJECTION-PIN-001). Reserving the last rows and
// filling the vertical gap keeps the status bar on the last row for every view and
// after every resize — never floating right after short content. When the content
// already exceeds the height (nothing to fill), it degrades to a plain stack.
// bottomClusterView builds the pinned bottom cluster (top→bottom): the full-width
// word-wrapped selected-item NOTES + a blank separator, the rotating TIPS line, the
// dashboard jump-nav indicator, the transient yank toast, the full-width Projection
// panel (menu only, when ≥1 rec is selected), the footer/keybinding line, and the
// status bar as the very last row (VAL-STATUSBAR-PIN-001 / VAL-PROJECTION-PIN-001 /
// VAL-BOTTOM-STACK-001). The help overlay hides notes/tips/projection so the modal
// stays clean. It is factored out of composeScreen so menuBodyRows() measures the
// SAME cluster composeScreen pins, keeping the fits-vs-overflows math in agreement (R1).
//
// R3: the menu view NEVER shows the bottom notes — the DETAILS SECTION (right split /
// full-width panel, or nothing when narrow-and-closed) is the only place a rec's
// description appears in the menu, so the narrow→bottom-notes fallback is gone.
func (m Model) bottomClusterView() string {
	var bottomParts []string
	if !m.showHelp {
		if notes := m.notesView(); notes != "" && m.view != viewMenu {
			bottomParts = append(bottomParts, notes, "") // notes + blank separator
		}
		if tip := m.tipView(); tip != "" {
			bottomParts = append(bottomParts, tip)
		}
		// #1 jump-to-next-actionable indicator: the current target on the dashboard.
		if m.view == viewDashboard && len(m.jumpTargets) > 0 {
			if jn := RenderJumpNav(m.jumpTargets, m.jumpCursor, m.width); jn != "" {
				bottomParts = append(bottomParts, jn)
			}
		}
		// #9 transient "copied" toast after a yank.
		if m.shareNotice != "" {
			bottomParts = append(bottomParts, m.shareNotice)
		}
		// Messaging toast ("message sent" / "new reply") — same transient slot,
		// cleared on the next keypress (VAL-NOTIFY-010).
		if m.msgToast != "" {
			bottomParts = append(bottomParts, m.msgToast)
		}
		if m.view == viewMenu {
			if proj := m.projectionView(); proj != "" {
				bottomParts = append(bottomParts, proj)
			}
		}
	}
	bottomParts = append(bottomParts, m.footerView(), m.statusBarView())
	return lipgloss.JoinVertical(lipgloss.Left, bottomParts...)
}

func (m Model) composeScreen(bodyParts ...string) string {
	// The reload banner (#37) sits ABOVE the header. It joins the clipped top region,
	// so it eats body rows for its ~20s life but never the pinned bottom cluster.
	topParts := make([]string, 0, len(bodyParts)+2)
	if m.showReloadBanner {
		topParts = append(topParts, m.reloadBannerView())
	}
	topParts = append(topParts, m.headerView())
	topParts = append(topParts, bodyParts...)
	top := lipgloss.JoinVertical(lipgloss.Left, topParts...)

	bottom := m.bottomClusterView()

	// The bottom cluster is reserved first; the header+body get whatever rows remain
	// and are CLIPPED if they overflow, so the pinned footer/projection/status stay
	// on screen (status bar always the last row) even when the body is too tall.
	availTop := m.height - lipgloss.Height(bottom)
	if availTop < 0 {
		availTop = 0
	}
	topLines := strings.Split(top, "\n")
	if len(topLines) > availTop {
		topLines = topLines[:availTop]
	}
	gap := availTop - len(topLines)
	parts := []string{strings.Join(topLines, "\n")}
	if gap > 0 {
		parts = append(parts, lipgloss.NewStyle().Height(gap).Render(""))
	}
	parts = append(parts, bottom)
	frame := lipgloss.JoinVertical(lipgloss.Left, parts...)
	// Pad every row to EXACTLY the terminal width so each render fully overwrites the
	// previous frame — otherwise switching from a wide view (dashboard) to a narrower
	// one (rating/menu) leaves stale characters ghosting in the line tails. Padding is
	// ANSI-aware and never wraps (long lines are truncated, short ones space-padded).
	return padFrameToWidth(frame, m.width)
}

// padFrameToWidth makes every line of frame exactly w visible cells wide: short
// lines are space-padded (so they overwrite any stale cells to their right on the
// next repaint) and over-long lines are truncated (never wrapped, which would push
// the pinned footer/status off the bottom). Width is measured ANSI-aware so the
// gradient/color escapes don't distort it. w <= 0 (pre-size) returns frame as-is.
func padFrameToWidth(frame string, w int) string {
	if w <= 0 {
		return frame
	}
	lines := strings.Split(frame, "\n")
	for i, ln := range lines {
		switch vw := ansi.StringWidth(ln); {
		case vw > w:
			lines[i] = ansi.Truncate(ln, w, "")
		case vw < w:
			lines[i] = ln + strings.Repeat(" ", w-vw)
		}
	}
	return strings.Join(lines, "\n")
}

func (m Model) headerView() string {
	// #3 Efficiency Streak Flame: sits beside the subtitle/banner line once earned
	// (StreakFragment returns "" for a brand-new/unearned streak, so no guard needed).
	subtitle := subtitleStyle.Render("diagnose and optimize your AI-harness token economics")
	if flame := StreakFragment(m.streak); flame != "" {
		subtitle += "  " + flame
	}
	// recstate #11 R3: the top-bar tokenomics × recomputes LIVE from the EFFECTIVE
	// ACTIVE SET. effectiveSnap swaps in the recomputed × only when the user has
	// toggled the set (else it is the detected snapshot, byte-identical to before), so
	// a SPACE toggle in the menu moves the headline × in place.
	strip := kpiStripPreview(m.snap, m.width, 0)
	if m.effToggled() {
		strip = kpiStripPreview(m.effectiveSnap(), m.width, 0)
	}
	parts := []string{
		m.bannerView(),
		subtitle,
		strip,
	}
	// PowerShell shame line (#33): a cosmetic, good-natured nudge shown ONLY under
	// PowerShell (POSIX shells add nothing).
	if shame := m.shameView(); shame != "" {
		parts = append(parts, shame)
	}
	return lipgloss.JoinVertical(lipgloss.Left, parts...)
}

// clockTickInterval is how often the status-line clock (mode 3) re-renders so the
// HH:MM stays current; short enough to update within the minute, cheap because it
// only runs while the context mode is active.
const clockTickInterval = 15 * time.Second

// clockTickMsg drives the status-line clock in mode 3.
type clockTickMsg struct{}

// clockTickCmd schedules the next clock re-render.
func clockTickCmd() tea.Cmd {
	return tea.Tick(clockTickInterval, func(time.Time) tea.Msg { return clockTickMsg{} })
}

// cycleStatusMode advances the bottom status-line mode, persists the choice as the
// new default, and — when entering the context mode — starts its clock tick.
func (m Model) cycleStatusMode() (tea.Model, tea.Cmd) {
	m.statusMode = (m.statusMode + 1) % statusModeCount
	cmds := []tea.Cmd{m.persistStatusModeCmd()}
	if m.statusMode == statusContext {
		cmds = append(cmds, clockTickCmd())
	}
	return m, tea.Batch(cmds...)
}

// persistStatusModeCmd saves the current status-line mode to the profile off the
// render path. No-op when no persister is attached (tests / no writable profile).
func (m Model) persistStatusModeCmd() tea.Cmd {
	save := m.saveStatusMode
	if save == nil {
		return nil
	}
	mode := int(m.statusMode)
	return func() tea.Msg {
		_ = save(mode) // best-effort; a failed profile write must never disrupt the UI
		return nil
	}
}

// cycleBannerColorMode advances the banner color mode (static → dynamic → …,
// wrapping) and persists the choice as the new default (#44/#45). Color-only, so no
// relayout is needed.
func (m Model) cycleBannerColorMode() (tea.Model, tea.Cmd) {
	m.bannerColorMode = (m.bannerColorMode + 1) % bannerColorModeCount
	m.animPhaseAcc = 0.0 // restart the animation cleanly on each entry
	cmds := []tea.Cmd{m.persistBannerColorModeCmd()}
	// Entering an animated mode starts the ~15fps heartbeat; a static mode leaves it
	// stopped (the tick self-cancels — see onBannerAnimTick), so it costs nothing.
	if m.bannerColorMode.animated() {
		cmds = append(cmds, m.bannerAnimCmd())
	}
	return m, tea.Batch(cmds...)
}

// onBannerAnimTick advances the banner animation one frame and reschedules — but
// ONLY while an animated mode is active, so switching to a static mode stops the
// heartbeat on its next tick (flicker-free, zero idle cost).
func (m Model) onBannerAnimTick() (Model, tea.Cmd) {
	if !m.bannerColorMode.animated() {
		return m, nil // pause: loop dies
	}
	// Advance the FLOAT phase by the effective speed (not the tick rate): at speed 1.0
	// the phase gains 1/bannerAnimCycleFrames per fixed-rate tick — exactly today's
	// visual speed; slower speeds advance proportionally less per tick at the SAME FPS,
	// so the animation stays smooth instead of stepping.
	m.animPhaseAcc += m.effAnimSpeed() / bannerAnimCycleFrames
	return m, m.bannerAnimCmd()
}

// persistBannerColorModeCmd saves the current banner color mode to the profile off
// the render path. No-op when no persister is attached (tests / no writable profile).
func (m Model) persistBannerColorModeCmd() tea.Cmd {
	save := m.saveBannerColorMode
	if save == nil {
		return nil
	}
	mode := int(m.bannerColorMode)
	return func() tea.Msg {
		_ = save(mode) // best-effort; a failed profile write must never disrupt the UI
		return nil
	}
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

// nextTip advances the rotating tips line to the next tip and persists the new
// cursor so rotation continues deterministically across launches (#35). It is a
// no-op (nothing persisted) when tips are hidden or the catalog is empty, so a
// spurious 'T' can't churn the profile. No geometry change (single line).
func (m Model) nextTip() (tea.Model, tea.Cmd) {
	if m.tipsDisabled || currentTip(m.tipIdx) == "" {
		return m, nil
	}
	m.tipIdx++
	return m, m.persistTipIndexCmd()
}

// toggleTipsDisabled flips the tips line hidden/shown and persists the choice as
// the default (#35). Hiding/showing changes the bottom cluster's height, so it
// clears once to avoid ghost rows from bubbletea's diff renderer.
func (m Model) toggleTipsDisabled() (tea.Model, tea.Cmd) {
	m.tipsDisabled = !m.tipsDisabled
	return m, tea.Batch(m.persistTipsDisabledCmd(), tea.ClearScreen)
}

// persistTipIndexCmd saves the current tip cursor to the profile off the render
// path. No-op when no persister is attached (tests / no writable profile).
func (m Model) persistTipIndexCmd() tea.Cmd {
	save := m.saveTipIndex
	if save == nil {
		return nil
	}
	idx := m.tipIdx
	return func() tea.Msg {
		_ = save(idx) // best-effort; a failed profile write must never disrupt the UI
		return nil
	}
}

// persistTipsDisabledCmd saves the tips-hidden flag to the profile off the render
// path. No-op when no persister is attached (tests / no writable profile).
func (m Model) persistTipsDisabledCmd() tea.Cmd {
	save := m.saveTipsDisabled
	if save == nil {
		return nil
	}
	disabled := m.tipsDisabled
	return func() tea.Msg {
		_ = save(disabled) // best-effort; a failed profile write must never disrupt the UI
		return nil
	}
}

// jumpTo cycles the jump cursor and moves REAL focus to the landed target (#1): a
// recommendation opens the menu at that catalog row; a cost anomaly keeps focus on
// the dashboard where the sparkline lives. Inert when there is nothing to jump to.
func (m Model) jumpTo(forward bool) (tea.Model, tea.Cmd) {
	if len(m.jumpTargets) == 0 {
		return m, nil
	}
	m.jumpCursor = NextJumpCursor(m.jumpCursor, len(m.jumpTargets), forward)
	t := m.jumpTargets[m.jumpCursor]
	if t.Kind == JumpRec && t.RecIndex >= 0 && t.RecIndex < len(m.snap.Catalog) {
		m.view = viewMenu
		m.menuIdx = t.RecIndex
		return m, tea.ClearScreen
	}
	// Anomaly: stay on the dashboard; the jump indicator surfaces the landed target.
	m.view = viewDashboard
	return m, nil
}

// persistFirstRunSeenCmd saves the "first-run card seen" flag to the profile off the
// render path (#2). No-op when no persister is attached (tests / no writable profile).
func (m Model) persistFirstRunSeenCmd() tea.Cmd {
	save := m.saveFirstRunCardSeen
	if save == nil {
		return nil
	}
	return func() tea.Msg {
		_ = save(true) // best-effort; a failed profile write must never disrupt the UI
		return nil
	}
}

// dashboardBody builds the scrollable dashboard content: the responsive panel grid
// (with the #10 spotlight filter applied to the usage table) plus compact always-on
// widgets (#12 mascot, #6 goal bullets, #8 unit economics, #7 freshness stamp) and,
// when toggled with 'x', the extra read-only insight panels (#11/#15/#16/#17/#20). It
// is the interactive body only; the static Dashboard keeps its plain panelsView.
func (m Model) dashboardBody() string {
	parts := []string{panelsView(m.snap, m.width, m.spot)} // #10 spot threaded in
	// #13 while the savings odometer is still sweeping, show the animated headline on top.
	if !m.odometer.Done() {
		parts = append([]string{m.odometer.RenderUSD() + "  " + m.odometer.RenderTokens(), ""}, parts...)
	}
	// #12 reactive rating mascot as a standalone block (kept out of panelsView so the
	// responsive 2-column grid math is unaffected).
	if mv := MascotView(m.snap, 40); mv != "" {
		parts = append(parts, "", mv)
	}
	// #6 honest goal bullets + #8 unit-economics strip (both self-hide on no usage).
	if b := kpiBullets(m.snap, m.width); b != "" {
		parts = append(parts, "", b)
	}
	if u := unitEconStrip(m.snap, m.sessions, m.width); u != "" {
		parts = append(parts, "", u)
	}
	// #7 data-freshness & coverage stamp (one dim line).
	if fr := NewFreshness(m.snap, time.Now(), m.sessions, m.newestMTime, FreshnessOptions{}).Render(); fr != "" {
		parts = append(parts, "", fr)
	}
	// #11/#15/#16/#17/#20 extra insight panels (toggled with 'x').
	if m.showInsights {
		for _, p := range []string{
			ParetoViewWidth(m.snap, m.width),                      // #15 avoidable-spend Pareto
			CacheCompositionPanel(m.snap, m.width),                // #17 cache-composition bar
			RenderRankedForYou(m.snap, m.width),                   // #16 ranked-for-you recs
			m.PeerBandsView(),                                     // #11 peer percentile bands
			RenderRunwayPanel(ForecastRunway(m.snap, 0), m.width), // #20 budget runway
		} {
			if p != "" {
				parts = append(parts, "", p)
			}
		}
	} else {
		parts = append(parts, "", dimStyle.Render("press x for insights · avoidable spend · cache mix · ranked recs · peer bands · runway"))
	}
	return lipgloss.JoinVertical(lipgloss.Left, parts...)
}

func (m Model) footerView() string {
	mode := "inline"
	if m.fullscreen {
		mode = "fullscreen"
	}
	var help string
	switch m.view {
	case viewMenu:
		help = "↑/↓ move · space active · c compare · r rating · d details · esc/b back · ? help · q quit"
	case viewAuthoring:
		help = "author a recommendation · tab move · ctrl+s save · esc cancel · q quit"
	case viewDetail:
		help = "↑/↓ move · enter run (mock) · esc/b back · ? help · q quit"
	case viewAction:
		help = "esc/b/enter back · ? help · q quit"
	case viewCompare:
		help = "←/→ column · ↑/↓ item · space toggle · a add · A all-on · d remove · esc/b back · ? help · q quit"
	case viewRating:
		help = "rating rubric drill-down · esc/b back · ? help · q quit"
	case viewSettings:
		help = "↑/↓ move · ←/→ / -/+ / mouse adjust · enter toggle · R reset · esc/S close · ? help · q quit"
	case viewMessages:
		help = "↑/↓ move · enter open · r refresh · esc/M back · ? help · q quit"
	case viewThread:
		help = "esc/b back · ? help · q quit"
	case viewFriends:
		help = "friends — ↑/↓ move · r refresh · esc/P back · ? help · q quit"
	default:
		// Trimmed to fit a ~120-col footer without truncating "quit": drops the "enter/"
		// prefix (enter also opens) and the "S settings" hint (S is a documented global
		// in the '?' overlay). All the audit's newer keys stay (n/N · x · y · /).
		help = "↑/↓ scroll · m recs · c compare · r rating · n/N jump · x insights · y yank · / spotlight · w watch · ? help · q quit"
	}
	// The font stays in the trailing metadata so the keybindings keep priority on a
	// narrow terminal. The active glyph reads out by NAME (#50) — "glyph: ❖ diamond"
	// — as a left-edge indicator (like watch/ï), so it is never clipped and the user
	// can identify and pick a default glyph by name.
	line := footerStyle.Render(help + "   ·   mode: " + mode + " · font: " + ResolveFont(m.bannerFont))
	var ind []string
	if m.msgBadgeStr != "" {
		// Unread-messages badge (W-MSG-NOTIFY): a subtle pre-rendered "✉ ● N"
		// fragment following the statusIndicator idiom. The string was built off
		// the render path when the badge last changed (setMsgBadge), so this is
		// an allocation-free append — View() never computes the badge
		// (VAL-NOTIFY-007).
		ind = append(ind, m.msgBadgeStr)
	}
	if m.reloadReq {
		// Brief flash while the rebuilt binary is re-exec'd (dev-mode).
		ind = append(ind, accentStyle.Render("↻ reloading…"))
	} else if m.dev {
		ind = append(ind, okStyle.Render("dev ●"))
	}
	if m.watch {
		ind = append(ind, okStyle.Render("watch ●"))
	}
	if m.dottedI {
		ind = append(ind, accentStyle.Render("ï"))
	}
	if name := bannerPrefixName(m.prefixIdx); name != "" {
		ind = append(ind, accentStyle.Render("glyph: "+bannerPrefixLabel(m.prefixIdx)+" "+name))
	}
	if len(ind) > 0 {
		return strings.Join(ind, " ") + " " + line
	}
	return line
}
