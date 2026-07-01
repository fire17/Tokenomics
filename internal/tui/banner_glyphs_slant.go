package tui

// var slantTGlyphs is the slant font's t-prefix glyph art, indexed PARALLEL
// to bannerPrefixes (index 0 = none). Drawn in slant's own palette/weight: the
// italic, right-leaning FIGlet "slant" idiom built from '/' '_' '\' '|' so a
// cycled glyph reads as if cut from the same slanted "Tokenomics" wordmark. (#49)
var slantTGlyphs = []bannerPrefix{
	{"", nil},

	// ◬ — up-triangle with a bar through it, in slant strokes.
	{"◬", art(
		`     /\`,
		`    /  \`,
		`   /-==-\`,
		`  /      \`,
		` /________\`,
	)},

	// ▲ — filled up-triangle (vertical hatch fill).
	{"▲", art(
		`     /\`,
		`    /||\`,
		`   /||||\`,
		`  /||||||\`,
		` /||||||||\`,
	)},

	// ▴ — small up-triangle (centred, blank pad rows).
	{"▴", art(
		``,
		`   /\`,
		`  /  \`,
		` /____\`,
		``,
	)},

	// △ — hollow up-triangle.
	{"△", art(
		`     /\`,
		`    /  \`,
		`   /    \`,
		`  /      \`,
		` /________\`,
	)},

	// ⛬ — diamond within a frame.
	{"⛬", art(
		` ______`,
		`|  /\  |`,
		`| /  \ |`,
		`| \  / |`,
		`|__\/__|`,
	)},

	// ⸫ — one dot over two (slant \/-diamond dots).
	{"⸫", art(
		`    /\`,
		`    \/`,
		``,
		`/\    /\`,
		`\/    \/`,
	)},

	// ⁘ — four dots (two over two).
	{"⁘", art(
		`/\  /\`,
		`\/  \/`,
		``,
		`/\  /\`,
		`\/  \/`,
	)},

	// ✜ — heavy open-centre cross.
	{"✜", art(
		`   ||`,
		` __||__`,
		`|_    _|`,
		`   ||`,
		`   ||`,
	)},

	// ❖ — diamond with an inset X (crossing strokes).
	{"❖", art(
		``,
		`  /\`,
		` /\/\`,
		` \/\/`,
		`  \/`,
	)},

	// ◆ — filled diamond.
	{"◆", art(
		`  /\`,
		` /||\`,
		`/||||\`,
		` \||/`,
		`  \/`,
	)},

	// ⬢ — hexagon (outline, slant sides).
	{"⬢", art(
		`  ____`,
		` /    \`,
		`/      \`,
		`\      /`,
		` \____/`,
	)},

	// ✦ — four-pointed star (bowtie sparkle with X core).
	{"✦", art(
		` \   /`,
		`  \ /`,
		`   X`,
		`  / \`,
		` /   \`,
	)},

	// ❂ — eight-ray starburst.
	{"❂", art(
		` \ | /`,
		`  \|/`,
		`---*---`,
		`  /|\`,
		` / | \`,
	)},

	// ⧫ — black lozenge (narrow filled diamond).
	{"⧫", art(
		``,
		`  /\`,
		` /||\`,
		` \||/`,
		`  \/`,
	)},

	// ⚡ — lightning bolt (leans right, native to slant).
	{"⚡", art(
		`    /`,
		`   /`,
		`  /_`,
		` _/`,
		`/`,
	)},

	// ◉ — fisheye (ring with a filled centre).
	{"◉", art(
		` ____`,
		`/    \`,
		`| /\ |`,
		`\ \/ /`,
		` \__/`,
	)},

	// ⌬ — benzene ring (hexagon with an inner ring).
	{"⌬", art(
		`  ____`,
		` / __ \`,
		`| |  | |`,
		` \ __ /`,
		`  \__/`,
	)},
}

func init() { registerFontGlyphs("slant", slantTGlyphs) }
