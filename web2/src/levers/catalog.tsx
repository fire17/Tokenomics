// The lever catalog — every method from the shared catalog (web/src/econ/mock.ts)
// as a card. The card IS the interaction surface: arm it (click) or drag it onto
// the bar in the SimulatorPanel. It shows which bar sections the method touches (a
// mini-bar glyph), its proven→optimistic multiplier band, plane, provenance, and a
// lifecycle status. Numbers come only from the shared model (evaluate); provenance
// is verbatim from the catalog — nothing here claims a measured fleet figure.
import type { Section, Method } from '../../../web/src/econ/model.js';
import { evaluate } from '../../../web/src/econ/model.js';
import { t, fmtNumber } from '../i18n.js';

const HUES = ['var(--sec-1)', 'var(--sec-2)', 'var(--sec-3)', 'var(--sec-4)', 'var(--sec-5)', 'var(--sec-6)'];
const fx = (n: number) => fmtNumber(n, { minimumFractionDigits: 2, maximumFractionDigits: 2 });

// Lifecycle: idea → installable → installed → measured. Every catalog method is
// honestly 'installable' today (available to apply; not installed, not measured —
// mock.ts marks none 'measured'). Install + measurement populate when the engine
// wires per-user state; the whole catalog wears the hub's preview pill.
const LIFECYCLE = ['idea', 'installable', 'installed', 'measured'] as const;
const currentStage = (_m: Method): (typeof LIFECYCLE)[number] => 'installable';

/** Section ids a method touches (excluding the fallback 'all' key). */
function touched(m: Method): string[] {
  return Object.keys(m.bySection).filter((k) => k !== 'all');
}

export interface CatalogProps {
  methods: Method[];
  sections: Section[];
  armed: string | null;
  setArmed: (fn: (a: string | null) => string | null) => void;
  setDragId: (id: string | null) => void;
}

export function Catalog({ methods, sections, armed, setArmed, setDragId }: CatalogProps) {
  return (
    <div class="lev-catalog">
      <ul class="lev-cards" aria-label={t('levers.catalog.heading')}>
        {methods.map((m) => (
          <li key={m.id}>
            <LeverCard
              m={m}
              sections={sections}
              armed={armed === m.id}
              onArm={() => setArmed((a) => (a === m.id ? null : m.id))}
              onDragStart={(e) => { e.dataTransfer?.setData('text/plain', m.id); setDragId(m.id); }}
              onDragEnd={() => setDragId(null)}
            />
          </li>
        ))}
      </ul>
    </div>
  );
}

function LeverCard({
  m, sections, armed, onArm, onDragStart, onDragEnd,
}: {
  m: Method; sections: Section[]; armed: boolean;
  onArm: () => void; onDragStart: (e: DragEvent) => void; onDragEnd: () => void;
}) {
  const hit = new Set(touched(m));
  const whole = hit.size >= sections.length && sections.every((s) => hit.has(s.id));
  const band = {
    proven: evaluate(sections, [m], 'proven').multiplier,
    realistic: evaluate(sections, [m], 'realistic').multiplier,
    optimistic: evaluate(sections, [m], 'optimistic').multiplier,
  };
  const stage = currentStage(m);
  return (
    <button
      type="button"
      class="lev-card"
      data-plane={m.plane}
      data-prov={m.provenance}
      aria-pressed={armed}
      draggable
      onDragStart={onDragStart}
      onDragEnd={onDragEnd}
      onClick={onArm}
      aria-label={t('levers.card.aria', { label: m.label, plane: t('plane.' + m.plane), prov: t('prov.' + m.provenance), mult: fx(band.realistic) })}
    >
      <span class="lev-card-top">
        <span class="lev-card-name">{m.label}</span>
        <span class="lev-card-arm" data-on={armed ? '1' : undefined}>{armed ? t('levers.card.armed') : t('levers.card.arm')}</span>
      </span>

      {/* mini-bar glyph: which sections this lever touches */}
      <span class="lev-mini" role="img" aria-label={whole ? t('levers.card.wholeBar') : sections.filter((s) => hit.has(s.id)).map((s) => s.label).join(', ')}>
        {sections.map((s, i) => (
          <span
            key={s.id}
            class="lev-mini-seg"
            data-hit={hit.has(s.id) ? '1' : undefined}
            style={{ flexBasis: (s.weight * 100).toFixed(2) + '%', background: hit.has(s.id) ? HUES[i % HUES.length] : undefined }}
          />
        ))}
      </span>

      <span class="lev-card-band readout" title={t('levers.card.band', { proven: fx(band.proven), real: fx(band.realistic), opt: fx(band.optimistic) })}>
        <span class="lev-band-lo">×{fx(band.proven)}</span>
        <span class="lev-band-mid">×{fx(band.realistic)}</span>
        <span class="lev-band-hi">×{fx(band.optimistic)}</span>
      </span>

      <span class="lev-card-meta">
        <span class="lev-tag lev-tag-plane">{t('plane.' + m.plane)}</span>
        <span class="lev-tag lev-tag-prov mono">{t('prov.' + m.provenance)}</span>
      </span>

      {/* lifecycle: idea → installable → installed → measured (mock; preview) */}
      <span class="lev-life" role="img" aria-label={t('levers.card.lifecycleAria', { stage: t('levers.status.' + stage) })}>
        {LIFECYCLE.map((st) => (
          <span key={st} class="lev-life-dot" data-on={st === stage ? '1' : undefined} title={t('levers.status.' + st)} />
        ))}
      </span>
    </button>
  );
}
