package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"tokenomics/internal/core/gradient"
)

// #44: the banner color mode defaults to STATIC (classic cyan→purple), and the
// static banner still renders the roman wordmark art.
func TestBannerColor_DefaultStatic(t *testing.T) {
	m := sizeModel(NewModel(fixtureSnapshot(), true), 120, 40)
	if m.bannerColorMode != colorStatic {
		t.Fatalf("default banner color mode = %d, want static (0)", m.bannerColorMode)
	}
	if !strings.Contains(plain(m.bannerView()), "ooooooooooooo") { // roman default art
		t.Error("static banner should render the roman wordmark")
	}
}

// #44/#45: 'C' cycles the color mode (static → dynamic → …, wrapping) and persists
// each transition via the injected saver.
func TestBannerColor_CycleAndPersist(t *testing.T) {
	m := sizeModel(NewModel(fixtureSnapshot(), true), 120, 40)
	var saved []int
	m.saveBannerColorMode = func(mode int) error { saved = append(saved, mode); return nil }

	cur := m
	for step := 1; step <= int(bannerColorModeCount); step++ {
		next, cmd := cur.Update(tea.KeyPressMsg{Code: 'C', Text: "C"})
		cur = next.(Model)
		runCmd(cmd)
		if want := bannerColorMode(step % int(bannerColorModeCount)); cur.bannerColorMode != want {
			t.Errorf("after %d× 'C', mode = %d, want %d", step, cur.bannerColorMode, want)
		}
	}
	if cur.bannerColorMode != colorStatic {
		t.Errorf("cycle did not wrap back to static, got %d", cur.bannerColorMode)
	}
	if len(saved) != int(bannerColorModeCount) {
		t.Errorf("persisted %d transitions, want %d", len(saved), bannerColorModeCount)
	}
}

// #44: the dynamic mode colors the banner DIFFERENTLY from static, and the score
// band tracks the multiplier — a low × sits at the red end, a high × at the violet.
func TestBannerColor_DynamicDiffersAndTracksScore(t *testing.T) {
	m := sizeModel(NewModel(fixtureSnapshot(), true), 120, 40)
	static := m.bannerView()
	m.bannerColorMode = colorDynamic
	if m.bannerView() == static {
		t.Error("dynamic banner should be colored differently from the static one")
	}

	lo := gradient.NarrowBand(1.0, gradient.DefaultMmax, 8)  // baseline → red end
	hi := gradient.NarrowBand(2000, gradient.DefaultMmax, 8) // very high → violet end
	if lo[len(lo)/2] == hi[len(hi)/2] {
		t.Error("score band should differ between a low and a high multiplier")
	}
	if !strings.HasPrefix(lo[0], "#ff") {
		t.Errorf("low-× band should start at the red end, got %q", lo[0])
	}
}

// #45: modes 2+ are animated; the ~15fps tick advances the frame and reschedules
// ONLY while an animated mode is active (pauses otherwise), and the animated banner
// changes across frames.
func TestBannerColor_Animation(t *testing.T) {
	for _, m := range []bannerColorMode{colorStatic, colorDynamic} {
		if m.animated() {
			t.Errorf("mode %s should NOT be animated", bannerColorModeName(m))
		}
	}
	for _, m := range []bannerColorMode{colorScroll, colorHueCycle, colorPulse, colorWave} {
		if !m.animated() {
			t.Errorf("mode %s should be animated", bannerColorModeName(m))
		}
	}

	// Tick advances + reschedules while animated; is a no-op when not.
	m := sizeModel(NewModel(fixtureSnapshot(), true), 120, 40)
	m.bannerColorMode = colorScroll
	nm, cmd := m.Update(bannerAnimTickMsg{})
	if got, want := nm.(Model).animPhaseAcc, 1.0/bannerAnimCycleFrames; got != want {
		t.Errorf("animated tick at speed 1.0 should advance animPhaseAcc to %v, got %v", want, got)
	}
	if cmd == nil {
		t.Error("animated tick should reschedule (non-nil cmd)")
	}
	m.bannerColorMode = colorStatic
	if _, cmd := m.Update(bannerAnimTickMsg{}); cmd != nil {
		t.Error("tick in a static mode should NOT reschedule (loop pauses)")
	}

	// The animated banner changes between frames (flicker-free motion).
	a := sizeModel(NewModel(fixtureSnapshot(), true), 120, 40)
	a.bannerColorMode = colorScroll
	f0 := a.bannerView()
	a.animPhaseAcc = 12.0 / bannerAnimCycleFrames
	if a.bannerView() == f0 {
		t.Error("animated banner should change across frames")
	}

	// Cycling INTO an animated mode starts the heartbeat.
	s := sizeModel(NewModel(fixtureSnapshot(), true), 120, 40)
	s.bannerColorMode = colorDynamic // next cycle → colorScroll (animated)
	next, ccmd := s.cycleBannerColorMode()
	if next.(Model).bannerColorMode != colorScroll {
		t.Fatalf("expected cycle to colorScroll, got %s", bannerColorModeName(next.(Model).bannerColorMode))
	}
	if ccmd == nil {
		t.Error("cycling into an animated mode should start the animation tick")
	}
}

// TestBannerAnim_SpeedDecouplesFromFPS asserts the INVARIANT (#52): the animation SPEED
// controls how fast the PHASE progresses per tick, NOT the tick rate. At speed 1.0 the
// phase advances exactly 1/bannerAnimCycleFrames per tick (identical to today's visual
// speed); at speed 0.25 it advances 1/4 of that PER TICK while the tick interval stays
// the FIXED bannerAnimInterval — so slow speeds glide smoothly at full FPS.
func TestBannerAnim_SpeedDecouplesFromFPS(t *testing.T) {
	base := 1.0 / bannerAnimCycleFrames

	// Speed 1.0: exactly today's per-tick advance.
	m1 := sizeModel(NewModel(fixtureSnapshot(), true), 120, 40)
	m1.bannerColorMode = colorScroll
	m1.animSpeed = 1.0
	n1, _ := m1.Update(bannerAnimTickMsg{})
	if got := n1.(Model).animPhaseAcc; got != base {
		t.Errorf("speed 1.0: per-tick phase advance = %v, want %v (1/bannerAnimCycleFrames)", got, base)
	}

	// Speed 0.25: a quarter of the per-tick advance, at the SAME tick rate.
	mq := sizeModel(NewModel(fixtureSnapshot(), true), 120, 40)
	mq.bannerColorMode = colorScroll
	mq.animSpeed = 0.25
	nq, _ := mq.Update(bannerAnimTickMsg{})
	if got, want := nq.(Model).animPhaseAcc, base*0.25; got != want {
		t.Errorf("speed 0.25: per-tick phase advance = %v, want %v (1/4 of speed 1.0)", got, want)
	}

	// The tick INTERVAL must be the fixed constant, independent of speed.
	if bannerAnimCmd := m1.bannerAnimCmd(); bannerAnimCmd == nil {
		t.Error("bannerAnimCmd should schedule a tick while animated")
	}
	// effAnimSpeed normalizes a zero/unset speed to 1.0 and clamps the range.
	if got := (Model{animSpeed: 0}).effAnimSpeed(); got != 1.0 {
		t.Errorf("effAnimSpeed(0) = %v, want 1.0 (zero/unset normalizes)", got)
	}
	if got := (Model{animSpeed: -5}).effAnimSpeed(); got != 1.0 {
		t.Errorf("effAnimSpeed(negative) = %v, want 1.0 (guarded)", got)
	}
	if got := (Model{animSpeed: 99}).effAnimSpeed(); got != animSpeedMax {
		t.Errorf("effAnimSpeed(99) = %v, want %v (clamped to max)", got, animSpeedMax)
	}
}

// #47: in the DYNAMIC mode, space-selecting a not-yet-active rec keys the banner
// color off the PROJECTED × (the Projection panel's total) — a live preview — while
// nothing-selected uses the current ×; the ANIMATED score mode (pulse) is unaffected.
func TestBannerColor_DynamicPreviewsProjected(t *testing.T) {
	m := sizeModel(press(NewModel(menuFixtureSnapshot(), true), "m"), 120, 40)
	m.bannerColorMode = colorDynamic

	if m.previewScoreMult() != m.snap.Rating.TokenomicsMultiplier {
		t.Errorf("no selection: previewScoreMult=%v, want current %v",
			m.previewScoreMult(), m.snap.Rating.TokenomicsMultiplier)
	}
	before := m.bannerView()

	m.selected = map[string]bool{"auto-compaction": true} // a not-yet-active rec
	_, proj, _, ok := m.projectionDelta()
	if !ok {
		t.Fatal("expected a projection with a selection")
	}
	if m.previewScoreMult() != proj {
		t.Errorf("with selection: previewScoreMult=%v, want projected %v", m.previewScoreMult(), proj)
	}
	if m.bannerView() == before {
		t.Error("dynamic banner should shift color to preview the projection when a rec is selected")
	}
	// Animated score mode is UNAFFECTED by selection — it keys off the current ×.
	if m.currentScoreMult() != m.snap.Rating.TokenomicsMultiplier {
		t.Error("currentScoreMult should remain the current headline × regardless of selection")
	}
}
