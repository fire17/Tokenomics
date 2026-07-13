// The ONE section-hue table (FRONTEND-V2-DESIGN.md §3, "Teal-Is-Data"). The spine,
// the simulator bar, and the lever cards all colour the same six bar sections — so
// the mapping lives here once instead of being re-declared per view (it drifted
// three ways before). Values are the design tokens; the CSS owns the actual colour.
export const SECTION_HUES = [
  'var(--sec-1)', 'var(--sec-2)', 'var(--sec-3)',
  'var(--sec-4)', 'var(--sec-5)', 'var(--sec-6)',
] as const;

// Section id → its stable hue (the order matches econ/mock.ts defaultSections), so a
// section keeps its colour even where the render order differs.
const BY_ID: Record<string, string> = {
  grepfind: 'var(--sec-1)',
  filereads: 'var(--sec-2)',
  codegen: 'var(--sec-3)',
  reasoning: 'var(--sec-4)',
  toolcalls: 'var(--sec-5)',
  overhead: 'var(--sec-6)',
};

/** The hue for a section: by id when it is a known section, else by position. */
export const hueOf = (id: string, i: number): string =>
  BY_ID[id] ?? SECTION_HUES[i % SECTION_HUES.length];
