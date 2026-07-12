// Goal path — set a target multiplier by a date; show the gap and which UNAPPLIED
// levers close it. The solver is greedy on the realistic band (per the design): it
// repeatedly adds the single unapplied lever that most improves the projected
// multiplier, until the target is met or nothing improves further. Overlap
// suppression is honored (projectStack), so it never fabricates a stack that the
// engine's non-compounding rule would collapse. Honest about status: if the whole
// catalog falls short, it says so and shows the closest reachable set.
import { useMemo, useState } from 'preact/hooks';
import type { Section, Method } from '../../../web/src/econ/model.js';
import { apply as applyMethod, type Applied } from '../../../web/src/econ/sim.js';
import { goalPath, projectStack } from './logic.js';
import { t, fmtNumber } from '../i18n.js';

const fx = (n: number) => fmtNumber(n, { minimumFractionDigits: 2, maximumFractionDigits: 2 });

export { goalPath, type GoalResult } from './logic.js';

export interface GoalProps {
  applied: Applied[];
  setApplied: (fn: (p: Applied[]) => Applied[]) => void;
  sections: Section[];
  methods: Method[];
}

export function GoalPanel({ applied, setApplied, sections, methods }: GoalProps) {
  const current = useMemo(() => projectStack(applied, sections, methods, 'realistic').multiplier, [applied, sections, methods]);
  const [target, setTarget] = useState<number>(() => Math.round((current + 1) * 10) / 10);
  const [byDate, setByDate] = useState('');

  const res = useMemo(() => goalPath(target, applied, methods, sections), [target, applied, methods, sections]);

  function applyPath() {
    setApplied((prev) => res.picks.reduce((acc, m) => applyMethod(acc, m.id, 'bar', methods), prev));
  }

  const gap = Math.max(0, target - res.current);
  const by = byDate || '—';

  return (
    <div class="lev-goal">
      <div class="lev-goal-controls">
        <label class="lev-field">
          <span class="lev-field-label">{t('levers.goal.targetLabel')}</span>
          <input
            class="lev-input lev-input-num readout"
            type="number"
            min={1}
            step={0.1}
            value={target}
            onInput={(e) => setTarget(Math.max(1, Number((e.target as HTMLInputElement).value) || 1))}
          />
        </label>
        <label class="lev-field">
          <span class="lev-field-label">{t('levers.goal.byDateLabel')}</span>
          <input
            class="lev-input"
            type="date"
            value={byDate}
            onInput={(e) => setByDate((e.target as HTMLInputElement).value)}
          />
        </label>
        <div class="lev-goal-now">
          <span class="lev-field-label">{t('levers.goal.current')}</span>
          <span class="readout lev-goal-now-val">×{fx(res.current)}</span>
        </div>
      </div>

      {res.reached ? (
        <p class="lev-goal-msg lev-goal-ok" role="status">{t('levers.goal.reached')}</p>
      ) : (
        <div class="lev-goal-path" role="status">
          <p class="lev-goal-msg">{t('levers.goal.gap', { gap: fx(gap), by })}</p>
          {res.picks.length > 0 ? (
            <>
              {!res.reachable && <p class="lev-goal-warn">{t('levers.goal.unreachable', { max: fx(res.projected) })}</p>}
              <p class="lev-goal-lead">{t('levers.goal.closeWith')}</p>
              <ul class="lev-goal-picks">
                {res.picks.map((m) => (
                  <li key={m.id} class="lev-goal-pick">
                    <span class="lev-goal-pick-name">{m.label}</span>
                    <span class="lev-tag lev-tag-plane">{t('plane.' + m.plane)}</span>
                  </li>
                ))}
              </ul>
              <button class="lev-btn" aria-label={t('levers.goal.applyAria', { n: res.picks.length })} onClick={applyPath}>
                {t('levers.goal.applyPath')}
              </button>
            </>
          ) : (
            <p class="lev-goal-msg">{t('levers.goal.none')}</p>
          )}
        </div>
      )}
      <p class="lev-note">{t('levers.goal.note')}</p>
    </div>
  );
}
