// The Levers hub engine: the what-if simulator, migrated from the v1 hero
// (web/src/views/simulator.tsx) into v2. The interaction is unchanged — arm a
// lever (Catalog), then apply it to a bar section or the whole bar and the
// projection re-flows client-side (<16ms, no round-trip). The economics come
// ONLY from the shared model (web/src/econ/model.ts + sim.ts); this file renders.
//
// It renders over state OWNED by the hub view (levers.tsx) — sections, the applied
// stack, the claim band — so the Catalog, Plans, and Goal panels all read/write the
// same one stack. HONESTY: every figure is a projection; the opt/real/proven bands
// ARE the honesty, and the preview pill lives on the hub header.
import type { VNode } from 'preact';
import { useRef } from 'preact/hooks';
import type { Section } from '../../../web/src/econ/model.js';
import { MOCK_SECTIONS, reweight, remove as removeMethod, type Applied } from '../../../web/src/econ/sim.js';
import type { Method, Evaluation } from '../../../web/src/econ/model.js';
import { SegmentedControl, ProvenancePopover } from '../ui/kit.js';
import { SECTION_HUES } from '../ui/hues.js';
import { useRoll } from '../ui/tween.js';
import { PreviewPill } from '../wired.js';
import { t, fmtNumber, fmtPercent } from '../i18n.js';

type Claim = 'proven' | 'realistic' | 'optimistic';
// Section hues + the number tween come from the ONE shared module each (ui/hues,
// ui/tween) — the simulator, the spine, and the cards colour the same sections.
const HUES = SECTION_HUES;
const BASELINE_DAYS = 7;
const clamp01 = (n: number) => Math.max(0, Math.min(1, n));

export interface SimulatorProps {
  sections: Section[];
  setSections: (s: Section[] | ((p: Section[]) => Section[])) => void;
  applied: Applied[];
  setApplied: (a: Applied[] | ((p: Applied[]) => Applied[])) => void;
  claim: Claim;
  setClaim: (c: Claim) => void;
  methods: Method[];
  bands: { optimistic: Evaluation; realistic: Evaluation; proven: Evaluation };
  suppressed: Applied[];
  suppressedIds: Set<string>;
  pending: () => string | null;
  targetCanApply: (scope: string) => boolean;
  drop: (scope: string) => void;
}

export function SimulatorPanel(p: SimulatorProps) {
  const { sections, setSections, applied, setApplied, claim, setClaim, methods, bands, suppressed, suppressedIds } = p;
  const cur = bands[claim];
  const label = (id: string) => methods.find((m) => m.id === id)?.label ?? id;
  const planeOf = (id: string) => methods.find((m) => m.id === id)?.plane;

  const mult = useRoll(cur.multiplier);
  const savePct = useRoll(cur.savingsPct * 100);
  const eeff = useRoll(cur.effectiveEfficiency);
  const runway = useRoll(BASELINE_DAYS * cur.multiplier);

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

  return (
    <div class="sim">
      <SimVitals
        mult={mult} savePct={savePct} eeff={eeff} runway={runway}
        claim={claim} onClaim={setClaim} bands={bands} stack={applied.length}
      />

      {/* ---- the bar ---- */}
      <div
        class={'sim-bar' + (p.pending() ? ' sim-arming' : '')}
        ref={barRef}
        role="group"
        aria-label={t('sim.barLabel')}
      >
        {sections.flatMap((s, i) => {
          const ro = clamp01(bands.optimistic.perSection[s.id]);
          const rp = clamp01(bands.proven.perSection[s.id]);
          const rr = clamp01(bands.realistic.perSection[s.id]);
          const solidW = ro;
          const reachW = Math.max(0, rp - ro);
          const savedW = Math.max(0, 1 - rp);
          const over = bands.proven.perSection[s.id] > 1.0001;
          const hue = HUES[i % HUES.length];
          const here = applied.filter((a) => a.scope === s.id);
          const nodes = [
            <div
              key={s.id}
              class="sim-cell"
              data-section={s.id}
              data-droppable={p.targetCanApply(s.id) ? '1' : undefined}
              data-over={over ? '1' : undefined}
              style={{ inlineSize: s.weight * 100 + '%' }}
              role="button"
              tabIndex={0}
              aria-label={t('sim.cellLabel', { label: s.label, weight: fmtPercent(s.weight * 100, 0), saved: fmtPercent((1 - rr) * 100, 0) }) + (p.pending() ? t('sim.cellArm') : '')}
              onClick={() => { if (p.pending()) p.drop(s.id); }}
              onKeyDown={(e) => { if ((e.key === 'Enter' || e.key === ' ') && p.pending()) { e.preventDefault(); p.drop(s.id); } }}
              onDragOver={(e) => { if (p.targetCanApply(s.id)) e.preventDefault(); }}
              onDrop={(e) => { e.preventDefault(); p.drop(s.id); }}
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
                <span class="readout sim-cell-pct">{fmtPercent(s.weight * 100, 0)}</span>
              </div>
              {over && <span class="sim-over" title={t('sim.overTip')}>{t('sim.over')}</span>}
              {here.length > 0 && (
                <div class="sim-cell-applied">
                  {here.map((a) => (
                    <button
                      key={a.methodId}
                      class="sim-applied-pill"
                      data-plane={planeOf(a.methodId)}
                      data-suppressed={suppressedIds.has(a.methodId) ? '1' : undefined}
                      title={suppressedIds.has(a.methodId) ? t('sim.supersededTip') : t('sim.remove')}
                      aria-label={t('sim.removeFromSection', { method: label(a.methodId), section: s.label })}
                      onClick={(e) => { e.stopPropagation(); setApplied((cur2) => removeMethod(cur2, a.methodId, s.id)); }}
                    >
                      {label(a.methodId)} <span aria-hidden="true">×</span>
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
        data-droppable={p.targetCanApply('bar') ? '1' : undefined}
        role="button"
        tabIndex={0}
        aria-label={p.pending() ? t('sim.barDropApply') : t('sim.barDropLabel')}
        onClick={() => { if (p.pending()) p.drop('bar'); }}
        onKeyDown={(e) => { if ((e.key === 'Enter' || e.key === ' ') && p.pending()) { e.preventDefault(); p.drop('bar'); } }}
        onDragOver={(e) => { if (p.targetCanApply('bar')) e.preventDefault(); }}
        onDrop={(e) => { e.preventDefault(); p.drop('bar'); }}
      >
        {p.pending() ? t('sim.barDropArmed') : t('sim.barDropIdle')}
      </div>

      {/* bar-scoped applied pills */}
      {applied.some((a) => a.scope === 'bar') && (
        <div class="sim-barapplied">
          <span class="sim-legend-label">{t('sim.wholeBar')}</span>
          {applied.filter((a) => a.scope === 'bar').map((a) => (
            <button
              key={a.methodId}
              class="sim-applied-pill"
              data-plane={planeOf(a.methodId)}
              data-suppressed={suppressedIds.has(a.methodId) ? '1' : undefined}
              title={suppressedIds.has(a.methodId) ? t('sim.supersededTip') : t('sim.remove')}
              aria-label={t('sim.removeFromBar', { method: label(a.methodId) })}
              onClick={() => setApplied((cur2) => removeMethod(cur2, a.methodId, 'bar'))}
            >
              {label(a.methodId)} <span aria-hidden="true">×</span>
            </button>
          ))}
        </div>
      )}

      {suppressed.length > 0 && (
        <p class="sim-suppressed" role="status">
          <b>{t('sim.notCompounded')}</b>{' '}
          {suppressed.map((s) => label(s.methodId)).join(', ')}
          {' '}{t('sim.suppressedNote')}
        </p>
      )}

      {/* legend + actions */}
      <div class="sim-legend">
        <span class="sim-legend-item"><span class="sim-key sim-key-solid" />{t('sim.legendConsumed')}</span>
        <span class="sim-legend-item"><span class="sim-key sim-key-reach" />{t('sim.legendReach')}</span>
        <span class="sim-legend-item"><span class="sim-key sim-key-saved" />{t('sim.legendSaved')}</span>
        <span class="sim-legend-item"><span class="sim-realistic-tick sim-key-tick" aria-hidden="true" />{t('sim.legendRealistic')}</span>
      </div>
      <div class="sim-actions">
        <button class="lev-btn lev-btn-quiet" disabled={applied.length === 0} onClick={() => setApplied([])}>
          {t('sim.clearApplied')}
        </button>
        <button class="lev-btn lev-btn-quiet" disabled={!weightsEdited} onClick={() => setSections(MOCK_SECTIONS)}>
          {t('sim.resetWeights')}{weightsEdited ? t('sim.adjustedSuffix') : ''}
        </button>
      </div>
      <p class="sim-foot">
        {t('sim.footPre')}<b>{t('sim.footBold')}</b>{t('sim.footPost')}
      </p>
    </div>
  );
}

// SimVitals — the instrument cluster (a dash, not boxed KPI tiles). Every claimed
// figure carries an explain-this-number popover: the formula, its inputs, the
// proven/realistic/optimistic band, and the honest 'assumed' provenance mark.
function SimVitals({
  mult, savePct, eeff, runway, claim, onClaim, bands, stack,
}: {
  mult: number; savePct: number; eeff: number; runway: number;
  claim: Claim; onClaim: (c: Claim) => void;
  bands: { optimistic: Evaluation; realistic: Evaluation; proven: Evaluation };
  stack: number;
}) {
  const claims: Claim[] = ['proven', 'realistic', 'optimistic'];
  const f2 = (n: number) => fmtNumber(n, { minimumFractionDigits: 2, maximumFractionDigits: 2 });
  // The inputs every projected figure is derived from (same for all three).
  const inputs = [
    { label: t('sim.explain.stack'), value: String(stack) },
    { label: t('sim.explain.claimInput'), value: t('claim.' + claim) },
  ];
  const multBand = { proven: `×${f2(bands.proven.multiplier)}`, realistic: `×${f2(bands.realistic.multiplier)}`, optimistic: `×${f2(bands.optimistic.multiplier)}` };
  const saveBand = { proven: fmtPercent(bands.proven.savingsPct * 100, 1), realistic: fmtPercent(bands.realistic.savingsPct * 100, 1), optimistic: fmtPercent(bands.optimistic.savingsPct * 100, 1) };
  const effBand = { proven: f2(bands.proven.effectiveEfficiency), realistic: f2(bands.realistic.effectiveEfficiency), optimistic: f2(bands.optimistic.effectiveEfficiency) };
  return (
    <div class="sim-vitals" role="group" aria-label={t('sim.vitalsLabel')}>
      <div class="sim-hero">
        <div class="sim-hero-num readout" aria-label={t('sim.heroAria', { mult: fmtNumber(mult, { minimumFractionDigits: 2, maximumFractionDigits: 2 }) })}>
          <span class="sim-hero-x">×</span>{fmtNumber(mult, { minimumFractionDigits: 2, maximumFractionDigits: 2 })}
        </div>
        {/* Inline pill + explain: the hero × carries its own honesty even when the
            hub header has scrolled off. */}
        <div class="sim-hero-cap">
          {t('sim.heroCap')}
          <ProvenancePopover
            label={t('sim.explain.multLabel')} value={`×${f2(mult)}`} provenance="assumed"
            formula={t('sim.explain.formula')} inputs={inputs} band={multBand} idBase="sim-prov"
          />
          <PreviewPill surface="levers" />
        </div>
      </div>
      <div class="sim-instruments">
        <Instrument
          label={t('sim.savings')} value={fmtPercent(savePct, 1)}
          explain={<ProvenancePopover label={t('sim.savings')} value={fmtPercent(savePct, 1)} provenance="assumed"
            formula={t('sim.explain.savingsFormula')} inputs={inputs} band={saveBand} idBase="sim-prov" />}
        />
        <Instrument
          label={t('sim.effEff')} value={f2(eeff)}
          explain={<ProvenancePopover label={t('sim.effEff')} value={f2(eeff)} provenance="assumed"
            formula={t('sim.explain.effFormula')} inputs={inputs} band={effBand} idBase="sim-prov" />}
        />
        <Instrument label={t('sim.runway')} value={t('sim.runwayValue', { n: fmtNumber(runway, { maximumFractionDigits: 0 }) })} sub={t('sim.runwaySub', { n: BASELINE_DAYS })} />
      </div>
      <SegmentedControl
        options={claims.map((c) => ({ value: c, label: t('claim.' + c) }))}
        value={claim}
        onChange={(v) => onClaim(v as Claim)}
        label={t('sim.claimLevel')}
        idBase="sim-claim"
      />
    </div>
  );
}

// The levers instrument keeps its own (smaller) scale than the kit StatInstrument's
// 40px readout, but carries the same explain slot — drop a ProvenancePopover in it.
function Instrument({ label, value, sub, explain }: { label: string; value: string; sub?: string; explain?: VNode }) {
  return (
    <div class="sim-instrument">
      <div class="sim-instrument-val readout">{value}</div>
      <div class="sim-instrument-label">{label}{explain ?? null}</div>
      {sub && <div class="sim-instrument-sub">{sub}</div>}
    </div>
  );
}
