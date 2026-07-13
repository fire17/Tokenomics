// The lever catalog — every method from the shared catalog (web/src/econ/mock.ts)
// as a card. The card IS the interaction surface: arm it (click) or drag it onto
// the bar in the SimulatorPanel. It shows which bar sections the method touches (a
// mini-bar glyph), its proven→optimistic multiplier band, plane, provenance, and a
// lifecycle status. Numbers come only from the shared model (evaluate); provenance
// is verbatim from the catalog — nothing here claims a measured fleet figure.
import { useState } from 'preact/hooks';
import type { Section, Method } from '../../../web/src/econ/model.js';
import { evaluate } from '../../../web/src/econ/model.js';
import { EmptyState } from '../ui/kit.js';
import { SECTION_HUES as HUES } from '../ui/hues.js';
import { t, fmtNumber } from '../i18n.js';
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
  const [q, setQ] = useState('');

  // Filter across everything a lever is findable by (name, id, plane, provenance) —
  // a catalog you cannot search is a catalog you cannot use once it grows.
  const needle = q.trim().toLowerCase();
  const hits = needle
    ? methods.filter((m) => `${m.label} ${m.id} ${m.plane} ${m.provenance}`.toLowerCase().includes(needle))
    : methods;

  // Group by PLANE (consumption / price / quality) — the three ways a lever can move
  // the economics. Order follows first appearance in the catalog, so it is stable.
  const planes: string[] = [];
  for (const m of hits) if (!planes.includes(m.plane)) planes.push(m.plane);

  return (
    <div class="lev-catalog">
      <div class="lev-cat-tools">
        <label class="lev-cat-search">
          <span class="lev-cat-search-label">{t('levers.catalog.filter')}</span>
          <input
            type="search"
            class="lev-cat-input"
            value={q}
            placeholder={t('levers.catalog.filterPlaceholder')}
            onInput={(e) => setQ((e.currentTarget as HTMLInputElement).value)}
          />
        </label>
        <span class="lev-cat-count readout" role="status">{t('rollouts.impact.levers', { n: hits.length })}</span>
      </div>

      {hits.length === 0 ? (
        <EmptyState
          live
          title={t('levers.catalog.noneTitle')}
          body={t('levers.catalog.noneBody')}
          action={<button type="button" class="lev-btn lev-btn-quiet" onClick={() => setQ('')}>{t('levers.catalog.clear')}</button>}
        />
      ) : (
        planes.map((plane) => {
          const inPlane = hits.filter((m) => m.plane === plane);
          return (
            <section key={plane} class="lev-group" data-plane={plane} aria-label={t('plane.' + plane)}>
              <h3 class="lev-group-head">
                <span class="lev-group-name">{t('plane.' + plane)}</span>
                <span class="lev-group-count readout">{t('rollouts.impact.levers', { n: inPlane.length })}</span>
              </h3>
              <ul class="lev-cards">
                {inPlane.map((m) => (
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
            </section>
          );
        })
      )}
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
