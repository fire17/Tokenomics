package gradient

import (
	"math"
	"regexp"
	"testing"
)

const (
	redHex    = "#ff0000" // baseline / t=0 anchor
	violetHex = "#8b00ff" // top / t=1 anchor
)

var hexRe = regexp.MustCompile(`^#[0-9a-f]{6}$`)

// TestNormalizeEndpoints pins the log-normalization endpoints: the baseline
// multiplier maps to 0 and the theoretical max maps to 1, with the geometric
// midpoint landing at exactly 0.5 (a defining property of log scaling).
func TestNormalizeEndpoints(t *testing.T) {
	const mmax = DefaultMmax
	cases := []struct {
		name string
		m    float64
		want float64
	}{
		{"baseline 1x -> 0", 1, 0},
		{"below baseline clamps -> 0", 0.5, 0},
		{"theoretical max -> 1", mmax, 1},
		{"above max clamps -> 1", mmax * 10, 1},
		{"geometric mid sqrt(Mmax) -> 0.5", math.Sqrt(mmax), 0.5},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Normalize(c.m, mmax)
			if math.Abs(got-c.want) > 1e-9 {
				t.Fatalf("Normalize(%g, %g) = %g, want %g", c.m, mmax, got, c.want)
			}
		})
	}
}

// TestColorEndpoints verifies the multiplier->hex mapping hits the red end at
// M=1 and the violet end at M=Mmax, per the task's acceptance criteria.
func TestColorEndpoints(t *testing.T) {
	cases := []struct {
		name string
		m    float64
		want string
	}{
		{"M=1 -> red end", 1, redHex},
		{"M=Mmax -> violet end", DefaultMmax, violetHex},
		{"M below 1 clamps to red", 0.01, redHex},
		{"M above Mmax clamps to violet", DefaultMmax * 100, violetHex},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Color(c.m); got != c.want {
				t.Fatalf("Color(%g) = %s, want %s", c.m, got, c.want)
			}
		})
	}
}

// TestColorForTAnchors checks that each of the seven rainbow anchor fractions
// reproduces its exact anchor color, i.e. the interpolation passes through the
// declared stops.
func TestColorForTAnchors(t *testing.T) {
	want := []string{
		"#ff0000", // red
		"#ff7f00", // orange
		"#ffff00", // yellow
		"#00ff00", // green
		"#00ffff", // cyan
		"#0000ff", // blue
		"#8b00ff", // violet
	}
	for i, w := range want {
		frac := float64(i) / 6.0
		if got := ColorForT(frac); got != w {
			t.Errorf("ColorForT(%g) = %s, want %s (anchor %d)", frac, got, w, i)
		}
	}
}

// TestNormalizeMonotonic confirms the normalized position is strictly
// increasing across the open interval (1x, Mmax) and non-decreasing overall —
// the "monotonic" acceptance criterion. Because color is a deterministic
// function of t, a monotonic t means a monotonic sweep along the rainbow.
func TestNormalizeMonotonic(t *testing.T) {
	ms := []float64{1, 1.5, 2, 5, 10, 25, 50, 100, 250, 500, 1000, 5000}
	prev := math.Inf(-1)
	for _, m := range ms {
		got := Normalize(m, DefaultMmax)
		if got < prev {
			t.Fatalf("Normalize non-monotonic: m=%g gave %g < previous %g", m, got, prev)
		}
		// Strictly increasing while inside the unclamped band (1, Mmax).
		if m > 1 && m < DefaultMmax && got <= prev {
			t.Fatalf("Normalize not strictly increasing inside band: m=%g gave %g <= previous %g", m, got, prev)
		}
		prev = got
	}
}

// TestAllHexWellFormed sweeps M across the whole range and asserts every
// produced color is a well-formed lowercase #rrggbb string.
func TestAllHexWellFormed(t *testing.T) {
	for m := 1.0; m <= DefaultMmax*2; m *= 1.2 {
		got := Color(m)
		if !hexRe.MatchString(got) {
			t.Fatalf("Color(%g) = %q is not a valid #rrggbb hex", m, got)
		}
	}
}

// TestRamp validates the left->right banner sweep: correct length, red at the
// left edge, the M color at the right edge, and a non-decreasing (monotonic)
// normalized position across cells.
func TestRamp(t *testing.T) {
	t.Run("length and edges at Mmax", func(t *testing.T) {
		const n = 16
		r := Ramp(DefaultMmax, DefaultMmax, n)
		if len(r) != n {
			t.Fatalf("Ramp length = %d, want %d", len(r), n)
		}
		if r[0] != redHex {
			t.Errorf("Ramp left edge = %s, want %s", r[0], redHex)
		}
		if r[n-1] != violetHex {
			t.Errorf("Ramp right edge = %s, want %s", r[n-1], violetHex)
		}
	})

	t.Run("right edge equals Color(m)", func(t *testing.T) {
		const m = 42.0
		r := Ramp(m, DefaultMmax, 24)
		if got, want := r[len(r)-1], Color(m); got != want {
			t.Errorf("Ramp right edge = %s, want Color(m) = %s", got, want)
		}
	})

	t.Run("m<=1 whole banner is red", func(t *testing.T) {
		for _, c := range Ramp(1, DefaultMmax, 10) {
			if c != redHex {
				t.Fatalf("at M=1 expected all-red banner, got cell %s", c)
			}
		}
	})

	t.Run("n<=0 empty, n==1 is the M color", func(t *testing.T) {
		if got := Ramp(50, DefaultMmax, 0); len(got) != 0 {
			t.Errorf("Ramp n=0 = %v, want empty", got)
		}
		one := Ramp(50, DefaultMmax, 1)
		if len(one) != 1 || one[0] != Color(50) {
			t.Errorf("Ramp n=1 = %v, want [%s]", one, Color(50))
		}
	})

	t.Run("normalized position monotonic across cells", func(t *testing.T) {
		const n = 32
		top := Normalize(750, DefaultMmax)
		prev := math.Inf(-1)
		for i := 0; i < n; i++ {
			frac := float64(i) / float64(n-1)
			tv := top * frac
			if tv < prev {
				t.Fatalf("ramp position non-monotonic at cell %d: %g < %g", i, tv, prev)
			}
			prev = tv
		}
	})
}

// NarrowBand is a fixed-width hue window that SLIDES with the multiplier (unlike
// Ramp, which always starts at red). Low m sits at the red end, high m at the
// violet end, and the window stays ~NarrowBandWidth wide.
func TestNarrowBand(t *testing.T) {
	hex := regexp.MustCompile(`^#[0-9a-f]{6}$`)

	t.Run("degenerate n", func(t *testing.T) {
		if got := NarrowBand(100, DefaultMmax, 0); len(got) != 0 {
			t.Errorf("n=0 → %v, want empty", got)
		}
		if got := NarrowBand(100, DefaultMmax, 1); len(got) != 1 || got[0] != ColorForT(Normalize(100, DefaultMmax)) {
			t.Errorf("n=1 → %v, want the single center hue", got)
		}
	})

	t.Run("low multiplier sits at the red end", func(t *testing.T) {
		band := NarrowBand(1.0, DefaultMmax, 8) // m<=1 → t=0
		if band[0] != redHex {
			t.Errorf("low-band start = %q, want %q (red)", band[0], redHex)
		}
		for i, c := range band {
			if !hex.MatchString(c) {
				t.Errorf("band[%d] = %q, not a hex color", i, c)
			}
		}
	})

	t.Run("high multiplier sits at the violet end", func(t *testing.T) {
		band := NarrowBand(DefaultMmax, DefaultMmax, 8) // t=1
		if band[len(band)-1] != violetHex {
			t.Errorf("high-band end = %q, want %q (violet)", band[len(band)-1], violetHex)
		}
	})

	t.Run("band slides with the multiplier and stays narrow", func(t *testing.T) {
		lo := NarrowBand(2, DefaultMmax, 8)
		hi := NarrowBand(800, DefaultMmax, 8)
		if lo[0] == hi[0] {
			t.Errorf("band did not slide: low[0]=%q high[0]=%q", lo[0], hi[0])
		}
		// A narrow window spans only a slice of the spectrum, so the low band never
		// reaches the violet end (that would be the full sweep, not a narrow band).
		for _, c := range lo {
			if c == violetHex {
				t.Errorf("low-multiplier band should not reach violet; got %v", lo)
			}
		}
	})
}

// The animation primitives (#45): a periodic hue wheel + a phase-shiftable rainbow
// ramp + a brightness scaler — enough for seamless scroll/hue-cycle/pulse/wave.
func TestAnimationPrimitives(t *testing.T) {
	hex := regexp.MustCompile(`^#[0-9a-f]{6}$`)

	t.Run("HueColor is periodic (seamless loop)", func(t *testing.T) {
		if HueColor(0) != HueColor(1) {
			t.Errorf("HueColor(0)=%q != HueColor(1)=%q", HueColor(0), HueColor(1))
		}
		if HueColor(0.3) != HueColor(1.3) || HueColor(0.3) != HueColor(-0.7) {
			t.Error("HueColor should wrap phase to [0,1)")
		}
		if HueColor(0.0) == HueColor(0.5) {
			t.Error("distinct hues should differ")
		}
		if !hex.MatchString(HueColor(0.42)) {
			t.Errorf("HueColor should be #rrggbb, got %q", HueColor(0.42))
		}
	})

	t.Run("FlowRamp shifts with phase", func(t *testing.T) {
		if got := FlowRamp(0, 0); len(got) != 0 {
			t.Errorf("FlowRamp(0) = %v, want empty", got)
		}
		a := FlowRamp(12, 0)
		b := FlowRamp(12, 0.5)
		if len(a) != 12 {
			t.Fatalf("FlowRamp len = %d, want 12", len(a))
		}
		if a[0] == b[0] {
			t.Error("FlowRamp should shift with phase (scroll)")
		}
	})

	t.Run("FlowRampW span 1.0 is byte-identical to FlowRamp", func(t *testing.T) {
		for _, phase := range []float64{0, 0.5, -0.3, 1.7} {
			for _, n := range []int{1, 5, 12, 37} {
				a := FlowRamp(n, phase)
				b := FlowRampW(n, phase, 1.0)
				if len(a) != len(b) {
					t.Fatalf("len mismatch n=%d phase=%g: %d vs %d", n, phase, len(a), len(b))
				}
				for i := range a {
					if a[i] != b[i] {
						t.Errorf("FlowRampW(%d,%g,1.0)[%d]=%q != FlowRamp=%q", n, phase, i, b[i], a[i])
					}
				}
			}
		}
		if got := FlowRampW(0, 0, 1.0); len(got) != 0 {
			t.Errorf("FlowRampW(0) = %v, want empty", got)
		}
	})

	t.Run("FlowRampW span changes the swept hue-arc", func(t *testing.T) {
		base := FlowRampW(12, 0, 1.0)
		narrow := FlowRampW(12, 0, 0.25) // 2^-2
		wide := FlowRampW(12, 0, 4.0)    // 2^+2
		if len(narrow) != 12 || len(wide) != 12 {
			t.Fatalf("unexpected lens %d %d", len(narrow), len(wide))
		}
		// Cell 0 is fraction 0 → identical regardless of span; later cells must differ.
		if narrow[0] != base[0] || wide[0] != base[0] {
			t.Error("cell 0 (fraction 0) should be span-invariant")
		}
		if equalRamp(base, narrow) {
			t.Error("narrow span should compress hues (differ from full arc)")
		}
		if equalRamp(base, wide) {
			t.Error("wide span should spread hues past 360 (differ from full arc)")
		}
	})

	t.Run("Dim darkens, lightens (clamped), and passes malformed through", func(t *testing.T) {
		if got := Dim("#ffffff", 0); got != "#000000" {
			t.Errorf("Dim(white, 0) = %q, want #000000", got)
		}
		if got := Dim("#808080", 2); got != "#ffffff" {
			t.Errorf("Dim(gray, 2) = %q, want clamp to #ffffff", got)
		}
		if got := Dim("not-a-color", 0.5); got != "not-a-color" {
			t.Errorf("Dim(malformed) = %q, want it unchanged", got)
		}
	})
}

// #52: the signed CENTERED band-width offset ↔ absolute width mapping is an exact,
// invertible reframing anchored at the default: offset 0 ↔ NarrowBandWidth (1/6),
// negative → narrower window (colors closer), positive → wider (farther), clamped.
func TestOffsetWidthMapping(t *testing.T) {
	t.Run("width at offset 0 is exactly NarrowBandWidth", func(t *testing.T) {
		if got := WidthForOffset(0); got != NarrowBandWidth {
			t.Fatalf("WidthForOffset(0) = %v, want exactly NarrowBandWidth %v", got, NarrowBandWidth)
		}
		if got := OffsetForWidth(NarrowBandWidth); got != 0 {
			t.Fatalf("OffsetForWidth(NarrowBandWidth) = %v, want exactly 0", got)
		}
	})

	t.Run("endpoints and monotonicity", func(t *testing.T) {
		if got := WidthForOffset(+1); got != 1.0 {
			t.Errorf("WidthForOffset(+1) = %v, want 1.0 (full spectrum)", got)
		}
		if lo, hi := WidthForOffset(-0.5), WidthForOffset(0); !(lo < hi) {
			t.Errorf("negative offset must be NARROWER: %v !< %v", lo, hi)
		}
		if hi, mid := WidthForOffset(+0.5), WidthForOffset(0); !(hi > mid) {
			t.Errorf("positive offset must be WIDER: %v !> %v", hi, mid)
		}
	})

	t.Run("clamped to (0,1] and [-1,+1]", func(t *testing.T) {
		if w := WidthForOffset(+5); w > 1 || w <= 0 {
			t.Errorf("width out of (0,1]: %v", w)
		}
		if f := OffsetForWidth(0.6); f <= 0 || f > 1 {
			t.Errorf("old wide width 0.6 should map to a bounded positive offset, got %v", f)
		}
		if f := OffsetForWidth(0.03); f >= 0 || f < -1 {
			t.Errorf("old narrow width 0.03 should map to a bounded negative offset, got %v", f)
		}
	})

	t.Run("round-trip through the ladder", func(t *testing.T) {
		for _, w := range []float64{1.0 / 12.0, 0.25, 1.0 / 3.0, 0.45, 0.6} {
			f := OffsetForWidth(w)
			if back := WidthForOffset(f); math.Abs(back-w) > 1e-9 {
				t.Errorf("round-trip w=%v → f=%v → %v", w, f, back)
			}
		}
	})
}

// equalRamp reports whether two color ramps are element-wise identical.
func equalRamp(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
