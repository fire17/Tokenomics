package tui

// var standardTGlyphs is the standard font's t-prefix glyph art, indexed PARALLEL
// to bannerPrefixes (index 0 = none). Drawn in standard's own palette/weight
// (upright strokes of _ | / \ ( ) < >, parentheses for curves) so each glyph reads
// as cut from the same FIGlet "standard" wordmark. Authored at ~5 rows. (#49)
var standardTGlyphs = []bannerPrefix{
	{"", nil},

	// ◬ — up-triangle crossed by a horizontal bar.
	{"◬", art(
		`    /\    `,
		`   /  \   `,
		`  /____\  `,
		` /      \ `,
		`/________\`,
	)},

	// ▲ — filled up-triangle (interior packed with uprights).
	{"▲", art(
		`    /\    `,
		`   /||\   `,
		`  /||||\  `,
		` /||||||\ `,
		`/________\`,
	)},

	// ▴ — small up-triangle, centred with blank margins.
	{"▴", art(
		`        `,
		`   /\   `,
		`  /  \  `,
		` /____\ `,
		`        `,
	)},

	// △ — hollow up-triangle.
	{"△", art(
		`    /\    `,
		`   /  \   `,
		`  /    \  `,
		` /      \ `,
		`/________\`,
	)},

	// ⛬ — diamond set inside a square frame.
	{"⛬", art(
		` ____ `,
		`| /\ |`,
		`|<  >|`,
		`| \/ |`,
		`|____|`,
	)},

	// ⸫ — one dot over two (dotted triangular colon).
	{"⸫", art(
		`      `,
		`  ()  `,
		`      `,
		`() () `,
		`      `,
	)},

	// ⁘ — four dots (two over two).
	{"⁘", art(
		`      `,
		`() () `,
		`      `,
		`() () `,
		`      `,
	)},

	// ✜ — open-centre cross.
	{"✜", art(
		`  ||  `,
		` _||_ `,
		`|_  _|`,
		` _||_ `,
		`  ||  `,
	)},

	// ❖ — diamond with an inset diamond.
	{"❖", art(
		`  /\  `,
		` //\\ `,
		`<<  >>`,
		` \\// `,
		`  \/  `,
	)},

	// ◆ — filled diamond.
	{"◆", art(
		`  /\  `,
		` /||\ `,
		`<||||>`,
		` \||/ `,
		`  \/  `,
	)},

	// ⬢ — flat-topped hexagon (outline).
	{"⬢", art(
		`  ____  `,
		` /    \ `,
		`|      |`,
		` \    / `,
		`  \__/  `,
	)},

	// ✦ — four-pointed star.
	{"✦", art(
		`  /\  `,
		` /||\ `,
		`<    >`,
		` \||/ `,
		`  \/  `,
	)},

	// ❂ — starburst: eight rays around a ringed centre.
	{"❂", art(
		`\ | /`,
		` \|/ `,
		`<( )>`,
		` /|\ `,
		`/ | \`,
	)},

	// ⧫ — narrow lozenge.
	{"⧫", art(
		` /\ `,
		`/  \`,
		`\  /`,
		` \/ `,
		`    `,
	)},

	// ⚡ — lightning bolt (zig-zag).
	{"⚡", art(
		`    /`,
		`   /`,
		`  /_`,
		` __/`,
		`  /`,
	)},

	// ◉ — fisheye: ring with a filled centre.
	{"◉", art(
		` ___ `,
		`/   \`,
		`|(_)|`,
		`\   /`,
		` \_/ `,
	)},

	// ⌬ — benzene ring: hexagon with an inner ring.
	{"⌬", art(
		`  ____  `,
		` /    \ `,
		`| (  ) |`,
		` \    / `,
		`  \__/  `,
	)},
}

func init() { registerFontGlyphs("standard", standardTGlyphs) }
