package tui

// var alligator2TGlyphs is the alligator2 font's t-prefix glyph art, indexed PARALLEL
// to bannerPrefixes (index 0 = none). Drawn in alligator2's own palette/weight — bold
// diagonal BRICK strokes built from ':' '+' '#' (':+:' '+#+' '#+#' '###'), matching the
// alligator2 FIGlet wordmark so a cycled glyph reads as cut from the same font. (#49)
var alligator2TGlyphs = []bannerPrefix{
	{"", nil},

	// ◬ — up-triangle with a bar through it.
	{"◬", art(
		"     :+:",
		"    :+ +:",
		"   +:+ +:+",
		"  +#+#+#+#+",
		" +#+     +#+",
		"#+#       #+#",
		"#############",
	)},

	// ▲ — filled up-triangle.
	{"▲", art(
		"     :+:",
		"    :+:+:",
		"   +:+:+:+",
		"  +#+#+#+#+",
		" +#+#+#+#+#+",
		"#+#+#+#+#+#+#",
		"#############",
	)},

	// ▴ — small up-triangle (centred).
	{"▴", art(
		"",
		"",
		"    :+:",
		"   :+:+:",
		"  +#+#+#+",
		" #+#+#+#+#",
		"",
	)},

	// △ — hollow up-triangle.
	{"△", art(
		"     :+:",
		"    :+ +:",
		"   +:+ +:+",
		"  +#+   +#+",
		" +#+     +#+",
		"#+#       #+#",
		"#############",
	)},

	// ⛬ — ornate diamond within a frame.
	{"⛬", art(
		" :+:+:+:+:",
		":+:     :+:",
		"+:+ :+: +:+",
		"+#+ #+# +#+",
		"#+# +#+ #+#",
		" #+#   #+#",
		"  #+#+#+#",
	)},

	// ⸫ — one dot over two (dotted triangular colon).
	{"⸫", art(
		"",
		"    :+:",
		"    #+#",
		"",
		" :+:   :+:",
		" #+#   #+#",
		"",
	)},

	// ⁘ — four dots (two over two).
	{"⁘", art(
		"",
		" :+:   :+:",
		" #+#   #+#",
		"",
		" :+:   :+:",
		" #+#   #+#",
		"",
	)},

	// ✜ — heavy open-centre cross.
	{"✜", art(
		"     :+:",
		"     :+:",
		" :+:+   +:+:",
		" +#+     +#+",
		" #+#+   +#+#",
		"     #+#",
		"     #+#",
	)},

	// ❖ — diamond with an inset X.
	{"❖", art(
		"     :+:",
		"    :+:+:",
		"   +: X :+",
		"  +:+ X +:+",
		"   +: X :+",
		"    #+:+#",
		"     #+#",
	)},

	// ◆ — filled diamond.
	{"◆", art(
		"     :+:",
		"    :+:+:",
		"   +:+:+:+",
		"  +#+#+#+#+",
		"   #+#+#+#",
		"    #+#+#",
		"     #+#",
	)},

	// ⬢ — hexagon (outline).
	{"⬢", art(
		"   :+:+:",
		"  :+   +:",
		" +:+   +:+",
		" +#+   +#+",
		" #+#   #+#",
		"  #+   +#",
		"   #+#+#",
	)},

	// ✦ — four-pointed star.
	{"✦", art(
		"     :+:",
		"     +:+",
		"  :+:+#+:+:",
		" +#+#+ +#+#+",
		"  #+#+#+#+#",
		"     +#+",
		"     #+#",
	)},

	// ❂ — eight-pointed star in a circle.
	{"❂", art(
		"     :+:",
		" :+: :+: :+:",
		"   :+:+:+:",
		" +#+#+#+#+#+",
		"   +#+#+#+",
		" #+# #+# #+#",
		"     #+#",
	)},

	// ⧫ — black lozenge (narrow diamond).
	{"⧫", art(
		"    :+:",
		"   :+:+:",
		"   +:+:+",
		"   +#+#+",
		"   #+#+#",
		"    #+#",
		"    #+#",
	)},

	// ⚡ — lightning bolt.
	{"⚡", art(
		"      :+:+",
		"     :+:+",
		"    :+:+",
		"   +#+#+#+",
		"      +#+",
		"     +#+",
		"    #+#",
	)},

	// ◉ — fisheye (ring with a filled centre).
	{"◉", art(
		"   :+:+:+:",
		"  :+     +:",
		" +:+ +#+ +:+",
		" +#+ #+# +#+",
		" #+# +#+ #+#",
		"  #+     +#",
		"   #+#+#+#",
	)},

	// ⌬ — benzene ring (hexagon with an inner ring).
	{"⌬", art(
		"   :+:+:",
		"  :+   +:",
		" +: +:+ :+",
		" +# #+# +#",
		" #+ +#+ #+",
		"  #+   +#",
		"   #+#+#",
	)},
}

func init() { registerFontGlyphs("alligator2", alligator2TGlyphs) }
