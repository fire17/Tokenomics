package tui

// var smallTGlyphs is the small font's t-prefix glyph art, indexed PARALLEL
// to bannerPrefixes (index 0 = none). Drawn in small's own palette/weight —
// thin single-stroke, ~4 rows, built from '_' '|' '/' '\' to match the small
// FIGlet wordmark (e.g. "Tok"). Same order + same unicode labels as roman. (#49)
var smallTGlyphs = []bannerPrefix{
	{"", nil},

	// ◬ — up-triangle with a bar through it (small idiom).
	{"◬", art(
		`   _`,
		`  /_\`,
		` /   \`,
		`/_____\`,
	)},

	// ▲ — filled up-triangle (interior packed with strokes).
	{"▲", art(
		`   _`,
		`  /|\`,
		` /|||\`,
		`/|||||\`,
	)},

	// ▴ — small up-triangle (centred, shorter).
	{"▴", art(
		``,
		`   _`,
		`  / \`,
		` /___\`,
	)},

	// △ — hollow up-triangle.
	{"△", art(
		`   _`,
		`  / \`,
		` /   \`,
		`/_____\`,
	)},

	// ⛬ — diamond within a frame.
	{"⛬", art(
		` _____`,
		`| /\  |`,
		`| \/  |`,
		`|_____|`,
	)},

	// ⸫ — three dots in a triangle (one over two).
	{"⸫", art(
		``,
		`  o`,
		` o o`,
		``,
	)},

	// ⁘ — four dots (two over two).
	{"⁘", art(
		``,
		` o o`,
		` o o`,
		``,
	)},

	// ✜ — open-centre cross (hollow middle channel).
	{"✜", art(
		`   | |`,
		` __| |__`,
		` __| |__`,
		`   | |`,
	)},

	// ❖ — diamond with an inset X.
	{"❖", art(
		`  /\`,
		` /><\`,
		` \></`,
		`  \/`,
	)},

	// ◆ — filled diamond.
	{"◆", art(
		`  /\`,
		` /||\`,
		` \||/`,
		`  \/`,
	)},

	// ⬢ — hexagon (flat top/bottom, angled sides).
	{"⬢", art(
		` ____`,
		`/    \`,
		`\    /`,
		` \__/`,
	)},

	// ✦ — four-pointed star (points at the diagonals, pinched centre).
	{"✦", art(
		` \  /`,
		`  ><`,
		`  ><`,
		` /  \`,
	)},

	// ❂ — starburst (eight rays around a centre).
	{"❂", art(
		` \|/`,
		`-(*)-`,
		` /|\`,
		``,
	)},

	// ⧫ — lozenge (narrow tall diamond).
	{"⧫", art(
		`  /\`,
		`  ||`,
		`  ||`,
		`  \/`,
	)},

	// ⚡ — lightning bolt (zigzag).
	{"⚡", art(
		`   /`,
		`  /_`,
		`  _/`,
		` /`,
	)},

	// ◉ — fisheye (ring with a filled centre dot).
	{"◉", art(
		` ___`,
		`/   \`,
		`| o |`,
		` \_/`,
	)},

	// ⌬ — benzene ring (hexagon with an inner ring).
	{"⌬", art(
		` ____`,
		`/ () \`,
		`\ () /`,
		` \__/`,
	)},
}

func init() { registerFontGlyphs("small", smallTGlyphs) }
