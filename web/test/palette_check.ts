// Palette validator (VAL-UI-003) — build-time contrast gate over BOTH themes.
// Runs on the REAL production module web/src/theme.ts (the single source that
// mirrors styles.css). Every text pair must hold ≥ 4.5:1 and every graphic pair
// ≥ 3:1 in dark AND light; ANY violation exits non-zero (build fails).
import { validateThemes, contrastRatio, TEXT_FLOOR, GRAPHIC_FLOOR, textPairs, graphicPairs, themes } from '../src/theme.js';

function assert(cond: boolean, msg: string): void {
  if (!cond) {
    console.error('FAIL: ' + msg);
    process.exit(1);
  }
}

// Sanity: the WCAG math is right (black vs white = 21:1).
assert(Math.round(contrastRatio('#000000', '#ffffff')) === 21, 'black/white = 21:1 (WCAG math sane)');

const violations = validateThemes();
if (violations.length > 0) {
  for (const v of violations) {
    console.error(
      `FAIL: [${v.theme}] ${v.kind} "${v.desc}" ratio ${v.ratio.toFixed(2)} < floor ${v.floor}`,
    );
  }
  process.exit(1);
}

// Report the tightest pair per theme so the evidence shows real headroom.
for (const th of themes) {
  let minText = Infinity;
  let minGraphic = Infinity;
  for (const p of textPairs) minText = Math.min(minText, contrastRatio(th[p.fg] as string, th[p.bg] as string));
  for (const p of graphicPairs) minGraphic = Math.min(minGraphic, contrastRatio(th[p.fg] as string, th[p.bg] as string));
  console.log(
    `[${th.name}] tightest text ${minText.toFixed(2)}:1 (floor ${TEXT_FLOOR}), tightest graphic ${minGraphic.toFixed(2)}:1 (floor ${GRAPHIC_FLOOR})`,
  );
}

console.log('palette OK: every text pair ≥ 4.5:1 and graphic pair ≥ 3:1 in both themes (VAL-UI-003)');
