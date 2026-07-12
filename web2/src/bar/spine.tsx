// The Platonic Bar spine — v2's signature element (FRONTEND-V2-DESIGN.md §3).
//
// A thin living sectioned bar that runs across the app chrome on every hub: you
// always see the economics you are operating on. Its sections + math come from the
// shared authoritative model (web/src/econ/model.ts + mock.ts) — this component
// only renders; it never invents numbers. On Pulse it renders `expanded` into the
// full instrument. Everything here is preview (mock) until the snapshot feed wires.
import { sections, evaluation, bands } from '../store.js';
import { t } from '../i18n.js';
import { PreviewPill } from '../wired.js';

// Section id → the data-hue token (stable order matches defaultSections).
const HUE: Record<string, string> = {
  grepfind: 'var(--sec-1)',
  filereads: 'var(--sec-2)',
  codegen: 'var(--sec-3)',
  reasoning: 'var(--sec-4)',
  toolcalls: 'var(--sec-5)',
  overhead: 'var(--sec-6)',
};
const hue = (id: string, i: number): string => HUE[id] ?? `var(--sec-${(i % 6) + 1})`;

/** The thin chrome spine — sized by each section's share of the bar. */
export function SpineBar() {
  const ev = evaluation.value;
  return (
    <div class="spine">
      <div class="spine-brand">
        <span>{t('brand')}</span>
        <span class="v2">V2</span>
      </div>
      <div
        class="spine-bar"
        role="img"
        aria-label={t('spine.label')}
      >
        {sections.map((s, i) => (
          <div
            key={s.id}
            class="spine-seg"
            style={{ flexBasis: `${(s.weight * 100).toFixed(2)}%`, background: hue(s.id, i) }}
            title={`${s.label} — ${(s.weight * 100).toFixed(0)}%`}
          />
        ))}
      </div>
      <span class="spine-cap readout">
        {t('spine.cap', { sections: sections.length, mult: ev.multiplier.toFixed(2) })}
      </span>
      <PreviewPill surface="pulse.spine" />
    </div>
  );
}

/** The expanded instrument shown on Pulse: labeled sections with the ACTIVE-claim
 *  remaining-fraction drawn as a filled sub-bar (the compression the applied
 *  posture buys, per section), plus a faint opt↔proven reach band behind it — the
 *  honesty is the spread, never a single fabricated point. */
export function ExpandedBar() {
  const active = evaluation.value; // active claim (store.claim)
  const bnd = bands.value;         // all three claim bands for the reach markers
  return (
    <figure class="xbar" aria-label={t('pulse.barLabel')} style={{ margin: 0 }}>
      <div class="xbar-track">
        {sections.map((s, i) => {
          const rem = active.perSection[s.id] ?? 1;
          const rProv = bnd.proven.perSection[s.id] ?? 1;
          const rOpt = bnd.optimistic.perSection[s.id] ?? 1;
          const lo = Math.min(rProv, rOpt);
          const hi = Math.max(rProv, rOpt);
          return (
            <div
              key={s.id}
              class="xbar-cell"
              style={{ flexBasis: `${(s.weight * 100).toFixed(2)}%` }}
            >
              <div
                class="xbar-reach"
                style={{ bottom: `${(lo * 100).toFixed(1)}%`, height: `${((hi - lo) * 100).toFixed(1)}%`, background: hue(s.id, i) }}
                title={t('pulse.bandReach')}
              />
              <div class="xbar-fill" style={{ height: `${(rem * 100).toFixed(1)}%`, background: hue(s.id, i) }} />
              <span class="xbar-label">{s.label}</span>
              <span class="xbar-pct readout mono">{Math.round((1 - rem) * 100)}%</span>
            </div>
          );
        })}
      </div>
      <figcaption class="xbar-cap">
        {t('spine.cap', { sections: sections.length, mult: active.multiplier.toFixed(2) })}
      </figcaption>
    </figure>
  );
}
