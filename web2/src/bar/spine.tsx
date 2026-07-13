// The Platonic Bar spine — v2's signature element (FRONTEND-V2-DESIGN.md §3).
//
// A thin living sectioned bar that runs across the app chrome on every hub: you
// always see the economics you are operating on. Its sections + math come from the
// shared authoritative model (web/src/econ/model.ts + mock.ts) — this component
// only renders; it never invents numbers. On Pulse it renders `expanded` into the
// full instrument. Everything here is preview (mock) until the snapshot feed wires.
import { sections, evaluation, bands, spineMix } from '../store.js';
import { hueOf as hue } from '../ui/hues.js';
import { t } from '../i18n.js';
import { PreviewPill } from '../wired.js';

/** The thin chrome spine — sized by each section's share of the bar. A hub can take
 *  it over by publishing a `spineMix`: Spend replays its scrubbed window, and Levers
 *  makes the spine FOLLOW THE APPLIED STACK — arm a lever on the bar and the section
 *  it compresses shrinks up here too, on every hub the chrome is visible. */
export function SpineBar() {
  const ev = evaluation.value;
  const pub = spineMix.value;
  const mix = pub?.mix ?? null;
  const weightOf = (id: string, def: number) => (mix ? (mix[id] ?? 0) : def);
  return (
    <div class={`spine${pub ? ' spine-scrub' : ''}`} data-spine-src={pub?.src}>
      <div class="spine-brand">
        <span>{t('brand')}</span>
        <span class="v2">V2</span>
      </div>
      <div
        class="spine-bar"
        role="img"
        aria-label={pub ? t(`spine.label.${pub.src}`) : t('spine.label')}
      >
        {sections.map((s, i) => {
          const w = weightOf(s.id, s.weight);
          return (
            <div
              key={s.id}
              class="spine-seg"
              style={{ flexBasis: `${(w * 100).toFixed(2)}%`, background: hue(s.id, i) }}
              title={`${s.label} — ${(w * 100).toFixed(0)}%`}
            />
          );
        })}
      </div>
      <span class="spine-cap readout">
        {pub ? t(`spine.cap.${pub.src}`) : t('spine.cap', { sections: sections.length, mult: ev.multiplier.toFixed(2) })}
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
