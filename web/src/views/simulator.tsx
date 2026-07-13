// The signature hero: the living Platonic Context Bar + what-if simulator
// (route /simulator). It visualizes the proven economic model (econ/model.ts) so
// it teaches itself wordlessly — drag a recommendation onto a section (or the
// whole bar) and the bar RE-FLOWS while the instrument vitals roll to the new
// value, all client-side (<16ms recompute, no server round-trip).
//
// HONESTY: this view is a PROJECTION, not measured fleet data. Every number wears
// the "projection" pill; the opt/real/proven bands ARE the honesty (the reach you
// might get vs. the floor you can bank). It never presents a fabricated fleet
// figure as measured — nothing here is read from the server.
//
// Copy is intentionally kept as inline English rather than i18n keys: this view is
// code-split (own chunk, off the initial-bundle gz budget), whereas the `en`
// catalog ships in the initial bundle — routing a whole view's copy through t()
// would grow the budgeted surface. A later i18n lane can lift these if wanted.
import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import { evaluateBands, type Section } from '../econ/model.js';
import {
  MOCK_SECTIONS, MOCK_METHODS, apply as applyMethod, remove as removeMethod,
  canApply, effectiveMethods, activeApplications, reweight, type Applied,
} from '../econ/sim.js';
import { t, fmtNumber, fmtPercent } from '../i18n.js';
import { addCatalog } from '../i18n.js';
import { simulatorCatalog } from '../i18n/simulator.js';

// This view's strings ride THIS chunk, not the first-paint catalog (board #15).
// Merged at module eval — before any component below renders.
addCatalog(simulatorCatalog);

type Claim = 'proven' | 'realistic' | 'optimistic';
// Stable section hues — an analogous, luminance-stepped ramp through the viz-teal
// family (legitimate data-viz color under the Teal-Is-Data rule), NOT a rainbow.
const HUES = ['var(--sim-1)', 'var(--sim-2)', 'var(--sim-3)', 'var(--sim-4)', 'var(--sim-5)', 'var(--sim-6)'];
const BASELINE_DAYS = 7; // a nominal budget horizon the runway readout projects against
const clamp01 = (n: number) => Math.max(0, Math.min(1, n));
const reducedMotion = () =>
  typeof matchMedia !== 'undefined' && matchMedia('(prefers-reduced-motion: reduce)').matches;

/** useRoll tweens a displayed number toward `target` on mount/change (easeOutCubic).
 *  Under prefers-reduced-motion it snaps instantly — the reduced-motion final state. */
function useRoll(target: number, ms = 420): number {
  const [val, setVal] = useState(target);
  const from = useRef(target);
  useEffect(() => {
    if (reducedMotion()) { setVal(target); from.current = target; return; }
    const a = from.current;
    const start = (typeof performance !== 'undefined' ? performance.now() : Date.now());
    let raf = 0;
    const tick = (now: number) => {
      const p = Math.min(1, (now - start) / ms);
      const e = 1 - Math.pow(1 - p, 3);
      setVal(a + (target - a) * e);
      if (p < 1) raf = requestAnimationFrame(tick);
      else from.current = target;
    };
    raf = requestAnimationFrame(tick);
    return () => cancelAnimationFrame(raf);
  }, [target]);
  return val;
}

export function SimulatorView() {
  const [sections, setSections] = useState<Section[]>(MOCK_SECTIONS);
  const [applied, setApplied] = useState<Applied[]>([]);
  const [armed, setArmed] = useState<string | null>(null); // click-to-apply target (a11y path)
  const [dragId, setDragId] = useState<string | null>(null); // native-DnD in flight
  const [claim, setClaim] = useState<Claim>('realistic');
  const methods = MOCK_METHODS;

  // Non-compounding routing overlaps are suppressed before evaluation so the
  // projection never multiplies two routing levers into a fabricated figure.
  const { active, suppressed } = useMemo(() => activeApplications(applied, methods, sections), [applied, methods, sections]);
  const suppressedIds = useMemo(() => new Set(suppressed.map((s) => s.methodId)), [suppressed]);
  const eff = useMemo(() => effectiveMethods(active, methods, sections), [active, methods, sections]);
  const bands = useMemo(() => evaluateBands(sections, eff), [sections, eff]);
  const cur = bands[claim];

  const mult = useRoll(cur.multiplier);
  const savePct = useRoll(cur.savingsPct * 100);
  const eeff = useRoll(cur.effectiveEfficiency);
  const runway = useRoll(BASELINE_DAYS * cur.multiplier);

  // Esc cancels an armed chip (keyboard/click apply path).
  useEffect(() => {
    if (!armed) return;
    const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape') setArmed(null); };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, [armed]);

  const pending = () => dragId ?? armed;
  function targetCanApply(scope: string): boolean {
    const id = pending();
    if (!id) return false;
    const m = methods.find((x) => x.id === id);
    return !!m && canApply(m, scope);
  }
  function drop(scope: string) {
    const id = pending();
    if (!id) return;
    setApplied((a) => applyMethod(a, id, scope, methods));
    setArmed(null);
  }

  // ---- draggable divider re-weighting (pointer + keyboard) -------------------
  const barRef = useRef<HTMLDivElement>(null);
  const dragBoundary = useRef<{ i: number; startX: number; base: Section[] } | null>(null);
  function onDividerDown(i: number, e: PointerEvent) {
    (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
    dragBoundary.current = { i, startX: e.clientX, base: sections };
  }
  function onDividerMove(e: PointerEvent) {
    const d = dragBoundary.current;
    if (!d || !barRef.current) return;
    const w = barRef.current.getBoundingClientRect().width || 1;
    const rtl = typeof document !== 'undefined' && document.documentElement.dir === 'rtl';
    const frac = ((e.clientX - d.startX) / w) * (rtl ? -1 : 1);
    setSections(reweight(d.base, d.i, frac));
  }
  function onDividerUp(e: PointerEvent) {
    dragBoundary.current = null;
    try { (e.currentTarget as HTMLElement).releasePointerCapture(e.pointerId); } catch { /* noop */ }
  }
  function onDividerKey(i: number, e: KeyboardEvent) {
    const step = e.shiftKey ? 0.05 : 0.01;
    if (e.key === 'ArrowRight' || e.key === 'ArrowUp') { e.preventDefault(); setSections((s) => reweight(s, i, step)); }
    else if (e.key === 'ArrowLeft' || e.key === 'ArrowDown') { e.preventDefault(); setSections((s) => reweight(s, i, -step)); }
  }

  const weightsEdited = sections !== MOCK_SECTIONS;
  const armedMethod = armed ? methods.find((m) => m.id === armed) : null;

  return (
    <div class="view-sim" data-view="simulator">
      <header class="sim-head">
        <div class="sim-title">
          <h2>{t('sim.title')}</h2>
          <span class="sim-preview" data-sim-preview="1" title={t('sim.previewTip')}>
            {t('sim.preview')}
          </span>
        </div>
        <p class="muted sim-sub">{t('sim.sub')}</p>
      </header>

      <SimVitals mult={mult} savePct={savePct} eeff={eeff} runway={runway} claim={claim} onClaim={setClaim} />

      {/* ---- the bar ---- */}
      <div
        class={'sim-bar' + (pending() ? ' sim-arming' : '')}
        ref={barRef}
        role="group"
        aria-label={t('sim.barLabel')}
      >
        {sections.flatMap((s, i) => {
          const ro = clamp01(bands.optimistic.perSection[s.id]);
          const rp = clamp01(bands.proven.perSection[s.id]);
          const rr = clamp01(bands.realistic.perSection[s.id]);
          const solidW = ro;                       // always-consumed (best case)
          const reachW = Math.max(0, rp - ro);     // opt↔proven uncertainty
          const savedW = Math.max(0, 1 - rp);      // guaranteed saved
          const over = bands.proven.perSection[s.id] > 1.0001; // deepthink etc. spend more
          const hue = HUES[i % HUES.length];
          const here = applied.filter((a) => a.scope === s.id);
          const nodes = [
            <div
              key={s.id}
              class="sim-cell"
              data-section={s.id}
              data-droppable={targetCanApply(s.id) ? '1' : undefined}
              data-over={over ? '1' : undefined}
              style={{ inlineSize: s.weight * 100 + '%' }}
              role="button"
              tabIndex={0}
              aria-label={t('sim.cellLabel', { label: s.label, weight: fmtPercent(s.weight * 100, 0), saved: fmtPercent((1 - rr) * 100, 0) }) + (armed ? t('sim.cellArm') : '')}
              onClick={() => { if (pending()) drop(s.id); }}
              onKeyDown={(e) => { if ((e.key === 'Enter' || e.key === ' ') && pending()) { e.preventDefault(); drop(s.id); } }}
              onDragOver={(e) => { if (targetCanApply(s.id)) e.preventDefault(); }}
              onDrop={(e) => { e.preventDefault(); drop(s.id); }}
            >
              <div class="sim-track">
                <div class="sim-seg sim-seg-solid" style={{ inlineSize: solidW * 100 + '%', background: hue }} />
                <div class="sim-seg sim-seg-reach" style={{ inlineSize: reachW * 100 + '%', background: hue }} />
                <div class="sim-seg sim-seg-saved" style={{ inlineSize: savedW * 100 + '%' }} />
                <span class="sim-realistic-tick" style={{ insetInlineStart: rr * 100 + '%' }} aria-hidden="true" />
              </div>
              <div class="sim-cell-cap">
                <span class="sim-cell-dot" style={{ background: hue }} aria-hidden="true" />
                <span class="sim-cell-name">{s.label}</span>
                <span class="tnum sim-cell-pct">{fmtPercent(s.weight * 100, 0)}</span>
              </div>
              {over && <span class="sim-over" title={t('sim.overTip')}>{t('sim.over')}</span>}
              {here.length > 0 && (
                <div class="sim-cell-applied">
                  {here.map((a) => (
                    <button
                      key={a.methodId}
                      class="sim-applied-pill"
                      data-plane={methods.find((m) => m.id === a.methodId)?.plane}
                      data-suppressed={suppressedIds.has(a.methodId) ? '1' : undefined}
                      title={suppressedIds.has(a.methodId) ? t('sim.supersededTip') : t('sim.remove')}
                      aria-label={t('sim.removeFromSection', { method: methods.find((m) => m.id === a.methodId)?.label ?? a.methodId, section: s.label })}
                      onClick={(e) => { e.stopPropagation(); setApplied((cur2) => removeMethod(cur2, a.methodId, s.id)); }}
                    >
                      {methods.find((m) => m.id === a.methodId)?.label} <span aria-hidden="true">×</span>
                    </button>
                  ))}
                </div>
              )}
            </div>,
          ];
          if (i < sections.length - 1) {
            nodes.push(
              <div
                key={'div-' + i}
                class="sim-divider"
                role="separator"
                aria-orientation="vertical"
                aria-label={t('sim.dividerLabel', { a: s.label, b: sections[i + 1].label })}
                aria-valuemin={2}
                aria-valuemax={98}
                aria-valuenow={Math.round(s.weight * 100)}
                tabIndex={0}
                onPointerDown={(e) => onDividerDown(i, e)}
                onPointerMove={onDividerMove}
                onPointerUp={onDividerUp}
                onKeyDown={(e) => onDividerKey(i, e)}
              >
                <span class="sim-divider-grip" aria-hidden="true" />
              </div>,
            );
          }
          return nodes;
        })}
      </div>

      {/* whole-bar drop zone */}
      <div
        class="sim-bardrop"
        data-droppable={targetCanApply('bar') ? '1' : undefined}
        role="button"
        tabIndex={0}
        aria-label={armed ? t('sim.barDropApply') : t('sim.barDropLabel')}
        onClick={() => { if (pending()) drop('bar'); }}
        onKeyDown={(e) => { if ((e.key === 'Enter' || e.key === ' ') && pending()) { e.preventDefault(); drop('bar'); } }}
        onDragOver={(e) => { if (targetCanApply('bar')) e.preventDefault(); }}
        onDrop={(e) => { e.preventDefault(); drop('bar'); }}
      >
        {armed ? t('sim.barDropArmed') : t('sim.barDropIdle')}
      </div>

      {/* bar-scoped applied pills */}
      {applied.some((a) => a.scope === 'bar') && (
        <div class="sim-barapplied">
          <span class="sim-legend-label">{t('sim.wholeBar')}</span>
          {applied.filter((a) => a.scope === 'bar').map((a) => (
            <button
              key={a.methodId}
              class="sim-applied-pill"
              data-plane={methods.find((m) => m.id === a.methodId)?.plane}
              data-suppressed={suppressedIds.has(a.methodId) ? '1' : undefined}
              title={suppressedIds.has(a.methodId) ? t('sim.supersededTip') : t('sim.remove')}
              aria-label={t('sim.removeFromBar', { method: methods.find((m) => m.id === a.methodId)?.label ?? a.methodId })}
              onClick={() => setApplied((cur2) => removeMethod(cur2, a.methodId, 'bar'))}
            >
              {methods.find((m) => m.id === a.methodId)?.label} <span aria-hidden="true">×</span>
            </button>
          ))}
        </div>
      )}

      {suppressed.length > 0 && (
        <p class="sim-suppressed" role="status" data-sim-suppressed="1">
          <b>{t('sim.notCompounded')}</b>{' '}
          {suppressed.map((s) => methods.find((m) => m.id === s.methodId)?.label).join(', ')}
          {' '}{t('sim.suppressedNote')}
        </p>
      )}

      {/* legend + honesty note */}
      <div class="sim-legend" aria-hidden="false">
        <span class="sim-legend-item"><span class="sim-key sim-key-solid" />{t('sim.legendConsumed')}</span>
        <span class="sim-legend-item"><span class="sim-key sim-key-reach" />{t('sim.legendReach')}</span>
        <span class="sim-legend-item"><span class="sim-key sim-key-saved" />{t('sim.legendSaved')}</span>
        <span class="sim-legend-item"><span class="sim-realistic-tick sim-key-tick" aria-hidden="true" />{t('sim.legendRealistic')}</span>
      </div>

      {/* recommendation tray */}
      <section class="sim-tray" aria-label={t('sim.trayLabel')}>
        <div class="sim-tray-head">
          <h3>{t('sim.trayHeading')}</h3>
          {armedMethod && (
            <span class="sim-arm-hint" role="status">
              <b>{armedMethod.label}</b>{t('sim.armHintRest')}
            </span>
          )}
        </div>
        <ul class="sim-chips">
          {methods.map((m) => (
            <li key={m.id}>
              <button
                class="sim-chip"
                data-plane={m.plane}
                data-prov={m.provenance}
                aria-pressed={armed === m.id}
                draggable
                onDragStart={(e) => { e.dataTransfer?.setData('text/plain', m.id); setDragId(m.id); }}
                onDragEnd={() => setDragId(null)}
                onClick={() => setArmed((a) => (a === m.id ? null : m.id))}
              >
                <span class="sim-chip-name">{m.label}</span>
                <span class="sim-chip-meta">
                  <span class="sim-chip-plane">{m.plane}</span>
                  <span class="sim-chip-prov" title={t('sim.provTip', { prov: m.provenance })}>{m.provenance}</span>
                </span>
              </button>
            </li>
          ))}
        </ul>
        <div class="sim-actions">
          <button class="btn btn-quiet" data-action="sim-clear" disabled={applied.length === 0} onClick={() => setApplied([])}>
            {t('sim.clearApplied')}
          </button>
          <button class="btn btn-quiet" data-action="sim-reset-weights" disabled={!weightsEdited} onClick={() => setSections(MOCK_SECTIONS)}>
            {t('sim.resetWeights')}{weightsEdited ? t('sim.adjustedSuffix') : ''}
          </button>
        </div>
        <p class="muted sim-foot">
          {t('sim.footPre')}<b>{t('sim.footBold')}</b>{t('sim.footPost')}
        </p>
      </section>
    </div>
  );
}

// SimVitals — the instrument cluster (a car dash, not boxed KPI tiles): the big
// rolled multiplier is the hero readout, three supporting instruments beside it,
// and a proven/realistic/optimistic claim selector that drives which band the
// numbers read (the bar always shows all three).
function SimVitals({
  mult, savePct, eeff, runway, claim, onClaim,
}: {
  mult: number; savePct: number; eeff: number; runway: number; claim: Claim; onClaim: (c: Claim) => void;
}) {
  const claims: Claim[] = ['proven', 'realistic', 'optimistic'];
  return (
    <div class="sim-vitals" role="group" aria-label={t('sim.vitalsLabel')}>
      <div class="sim-hero">
        <div class="sim-hero-num tnum" aria-label={t('sim.heroAria', { mult: fmtNumber(mult, { minimumFractionDigits: 2, maximumFractionDigits: 2 }) })}>
          <span class="sim-hero-x">×</span>{fmtNumber(mult, { minimumFractionDigits: 2, maximumFractionDigits: 2 })}
        </div>
        <div class="sim-hero-cap">{t('sim.heroCap')}</div>
      </div>
      <div class="sim-instruments">
        <Instrument label={t('sim.savings')} value={fmtPercent(savePct, 1)} />
        <Instrument label={t('sim.effEff')} value={fmtNumber(eeff, { minimumFractionDigits: 2, maximumFractionDigits: 2 })} />
        <Instrument label={t('sim.runway')} value={t('sim.runwayValue', { n: fmtNumber(runway, { maximumFractionDigits: 0 }) })} sub={t('sim.runwaySub', { n: BASELINE_DAYS })} />
      </div>
      <div class="sim-claimseg" role="radiogroup" aria-label={t('sim.claimLevel')}>
        {claims.map((c) => (
          <button
            key={c}
            class="sim-claim"
            role="radio"
            aria-checked={claim === c}
            data-claim={c}
            data-on={claim === c ? '1' : undefined}
            onClick={() => onClaim(c)}
          >
            {t('sim.claim.' + c)}
          </button>
        ))}
      </div>
    </div>
  );
}

function Instrument({ label, value, sub }: { label: string; value: string; sub?: string }) {
  return (
    <div class="sim-instrument">
      <div class="sim-instrument-val tnum">{value}</div>
      <div class="sim-instrument-label">{label}</div>
      {sub && <div class="sim-instrument-sub">{sub}</div>}
    </div>
  );
}
