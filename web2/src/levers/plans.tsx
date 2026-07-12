// Plans — name and save a lever stack, compare saved plans side by side, and hand
// one to Rollouts. Persistence is localStorage only (preview: a server-backed plan
// store is a later wave). Every projection reuses the SAME honest pipeline as the
// simulator (overlap suppression + the shared evaluate), so a saved plan's numbers
// match what the bar showed when it was saved.
import { useState } from 'preact/hooks';
import type { Section, Method, Claim, Evaluation } from '../../../web/src/econ/model.js';
import type { Applied } from '../../../web/src/econ/sim.js';
import { type Plan, loadPlans, savePlans, projectStack, weightEdits } from './logic.js';
import { navigate } from '../router.js';
import { t, fmtNumber, fmtPercent, fmtDate } from '../i18n.js';

const fx = (n: number) => fmtNumber(n, { minimumFractionDigits: 2, maximumFractionDigits: 2 });

export type { Plan } from './logic.js';

export interface PlansProps {
  applied: Applied[];
  sections: Section[];
  claim: Claim;
  methods: Method[];
  onLoad: (plan: Plan) => void;
}

export function PlansPanel({ applied, sections, claim, methods, onLoad }: PlansProps) {
  const [plans, setPlans] = useState<Plan[]>(loadPlans());
  const [name, setName] = useState('');

  function save() {
    const nm = name.trim();
    if (!nm || applied.length === 0) return;
    const plan: Plan = {
      id: 'p' + Date.now().toString(36),
      name: nm,
      applied,
      sections,
      createdAt: Date.now(),
    };
    const next = [plan, ...plans];
    setPlans(next);
    savePlans(next);
    setName('');
  }
  function del(id: string) {
    const next = plans.filter((p) => p.id !== id);
    setPlans(next);
    savePlans(next);
  }
  function hand(plan: Plan, e: Event) {
    e.preventDefault();
    // Carry the plan id to Rollouts in the URL (it consumes ?plan= in a later wave).
    history.pushState(null, '', `/v2/rollouts?plan=${encodeURIComponent(plan.id)}`);
    navigate('rollouts');
  }

  const wEdits = weightEdits(sections);
  const canSave = name.trim().length > 0 && applied.length > 0;

  // The working stack sits at the top of the compare table as "current".
  const rows: Array<{ id: string; name: string; count: number; ev: Evaluation; plan?: Plan }> = [
    { id: '__current', name: t('levers.goal.current'), count: applied.length, ev: projectStack(applied, sections, methods, claim) },
    ...plans.map((p) => ({ id: p.id, name: p.name, count: p.applied.length, ev: projectStack(p.applied, p.sections, methods, claim), plan: p })),
  ];

  return (
    <div class="lev-plans">
      <div class="lev-plans-save">
        <label class="lev-field">
          <span class="lev-field-label">{t('levers.plans.nameLabel')}</span>
          <input
            class="lev-input"
            type="text"
            value={name}
            placeholder={t('levers.plans.namePlaceholder')}
            onInput={(e) => setName((e.target as HTMLInputElement).value)}
            onKeyDown={(e) => { if (e.key === 'Enter') save(); }}
          />
        </label>
        <button class="lev-btn" disabled={!canSave} onClick={save}>
          {applied.length === 0 ? t('levers.plans.saveEmpty') : t('levers.plans.save')}
        </button>
        <span class="lev-plans-stack readout">{t('levers.plans.stackSize', { n: applied.length, w: wEdits })}</span>
      </div>

      {plans.length === 0 ? (
        <p class="lev-empty">{t('levers.plans.empty')}</p>
      ) : (
        <div class="lev-table-wrap">
          <table class="lev-table">
            <thead>
              <tr>
                <th>{t('levers.plans.colPlan')}</th>
                <th class="num">{t('levers.plans.colLevers')}</th>
                <th class="num">{t('levers.plans.colMult', { claim: t('claim.' + claim) })}</th>
                <th class="num">{t('levers.plans.colSave')}</th>
                <th class="num">{t('levers.plans.colE')}</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {rows.map((r) => (
                <tr key={r.id} data-current={r.id === '__current' ? '1' : undefined}>
                  <td>
                    <span class="lev-plan-name">{r.name}</span>
                    {r.plan && <span class="lev-plan-when">{t('levers.plans.savedAt', { when: fmtDate(new Date(r.plan.createdAt)) })}</span>}
                  </td>
                  <td class="num readout">{r.count}</td>
                  <td class="num readout">×{fx(r.ev.multiplier)}</td>
                  <td class="num readout">{fmtPercent(r.ev.savingsPct * 100, 1)}</td>
                  <td class="num readout">×{fx(r.ev.effectiveEfficiency)}</td>
                  <td class="lev-plan-actions">
                    {r.plan && (
                      <>
                        <button class="lev-btn lev-btn-quiet" aria-label={t('levers.plans.loadAria', { name: r.plan.name })} onClick={() => onLoad(r.plan!)}>
                          {t('levers.plans.load')}
                        </button>
                        <a
                          class="lev-btn lev-btn-quiet"
                          href={`/v2/rollouts?plan=${encodeURIComponent(r.plan.id)}`}
                          title={t('levers.plans.handTip')}
                          aria-label={t('levers.plans.handAria', { name: r.plan.name })}
                          onClick={(e) => hand(r.plan!, e)}
                        >
                          {t('levers.plans.hand')}
                        </a>
                        <button class="lev-btn lev-btn-danger" aria-label={t('levers.plans.deleteAria', { name: r.plan.name })} onClick={() => del(r.plan!.id)}>
                          {t('levers.plans.delete')}
                        </button>
                      </>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <p class="lev-note">{t('levers.plans.note')}</p>
    </div>
  );
}
