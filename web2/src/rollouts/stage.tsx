// Stage a rollout — the prepare flow (FRONTEND-V2-DESIGN.md §2.4). Consumes the
// Plan handed from Levers (?plan=id), shows its projected impact, previews the
// ring-aware blast radius (which devices, dry-run), and offers real day/time/tz
// scheduling. Execute is PREVIEW: POST /v1/rollouts is a W4 flip, so it stages the
// exact request it WOULD send (preview-pilled) rather than faking a live create.
import { useState } from 'preact/hooks';
import type { Method, Claim } from '../../../web/src/econ/model.js';
import { navigate } from '../router.js';
import { StatInstrument, DatePicker } from '../ui/kit.js';
import type { DateTimeValue } from '../ui/kit.js';
import { PreviewPill } from '../wired.js';
import { t, fmtNumber, fmtPercent } from '../i18n.js';
import {
  type Plan, loadPlans, planProjection,
  RING_PRESETS, blastRadius, MOCK_FLEET_SIZE, type RingPreset,
} from './logic.js';

const fx = (n: number) => fmtNumber(n, { minimumFractionDigits: 2, maximumFractionDigits: 2 });

export interface StageProps {
  plan: Plan | null;
  onPlan: (p: Plan) => void;
  methods: Method[];
  claim: Claim;
}

export function StagePanel({ plan, onPlan, methods, claim }: StageProps) {
  if (!plan) return <PlanPicker onPlan={onPlan} />;
  return <StageForPlan plan={plan} methods={methods} claim={claim} />;
}

/** No plan handed in — offer the saved plans (localStorage) or a trip to Levers.
 *  Picking one updates the URL (deep-link/refresh survives) and the hub state. */
function PlanPicker({ onPlan }: { onPlan: (p: Plan) => void }) {
  const plans = loadPlans();
  const pick = (p: Plan) => {
    history.pushState(null, '', `/v2/rollouts?plan=${encodeURIComponent(p.id)}`);
    onPlan(p);
  };
  return (
    <div class="ro-planpick">
      <p class="ro-empty">{t('rollouts.stage.noPlanBody')}</p>
      {plans.length > 0 && (
        <ul class="ro-planpick-list">
          {plans.map((p) => (
            <li key={p.id}>
              <a class="ro-btn ro-btn-quiet" href={`/v2/rollouts?plan=${encodeURIComponent(p.id)}`}
                onClick={(e) => { e.preventDefault(); pick(p); }}>
                {p.name}
              </a>
            </li>
          ))}
        </ul>
      )}
      <a class="ro-btn" href="/v2/levers" onClick={(e) => { e.preventDefault(); navigate('levers'); }}>
        {t('rollouts.stage.openLevers')}
      </a>
    </div>
  );
}

function StageForPlan({ plan, methods, claim }: { plan: Plan; methods: Method[]; claim: Claim }) {
  const [preset, setPreset] = useState<RingPreset>(RING_PRESETS[0]);
  const [when, setWhen] = useState<DateTimeValue | null>(null);
  const [staged, setStaged] = useState(false);

  const ev = planProjection(plan, methods, claim);
  const rings = blastRadius(preset, MOCK_FLEET_SIZE);
  const target = '*'; // whole-fleet by default; a team/dev scope selector is future work
  const fourEyes = target === '*';

  return (
    <div class="ro-stage">
      {/* plan + projected impact */}
      <div class="ro-plan-head">
        <div>
          <span class="ro-plan-label">{t('rollouts.stage.planHeading')}</span>
          <span class="ro-plan-name">{plan.name}</span>
        </div>
        <span class="ro-plan-count readout">{t('rollouts.impact.levers', { n: plan.applied.length })}</span>
      </div>
      <div class="ro-impact">
        <StatInstrument label={t('rollouts.impact.mult')} value={`×${fx(ev.multiplier)}`} />
        <StatInstrument label={t('rollouts.impact.savings')} value={fmtPercent(ev.savingsPct * 100, 1)} />
        <StatInstrument label={t('rollouts.impact.eff')} value={`×${fx(ev.effectiveEfficiency)}`} />
        <span class="ro-impact-pill"><PreviewPill /></span>
      </div>

      {/* ring-aware blast radius (dry-run) */}
      <section class="ro-block" aria-label={t('rollouts.blast.heading')}>
        <div class="ro-block-head">
          <h3>{t('rollouts.blast.heading')}</h3>
          <p>{t('rollouts.blast.sub')}</p>
        </div>
        <div class="ro-preset" role="radiogroup" aria-label={t('rollouts.blast.heading')}>
          {RING_PRESETS.map((p) => (
            <button key={p.id} type="button" class="ro-preset-btn" role="radio" aria-checked={preset.id === p.id}
              data-on={preset.id === p.id ? '1' : undefined} onClick={() => setPreset(p)}>
              {t('rollouts.preset.' + p.id)}
            </button>
          ))}
        </div>
        <ol class="ro-rings">
          {rings.map((r) => (
            <li key={r.index} class="ro-ring">
              <span class="ro-ring-num">{t('rollouts.blast.ring', { n: r.index + 1 })}</span>
              <span class="ro-ring-bar"><span class="ro-ring-fill" style={{ inlineSize: (r.cumPct * 100).toFixed(1) + '%' }} /></span>
              <span class="ro-ring-reach readout">{t('rollouts.blast.reach', { pct: fmtPercent(r.cumPct * 100, 0), n: r.cumCount })}</span>
              <span class="ro-ring-add readout">{t('rollouts.blast.adds', { n: r.addCount })}</span>
            </li>
          ))}
        </ol>
        <p class="ro-note">{t('rollouts.blast.fleetNote', { n: MOCK_FLEET_SIZE })}</p>
      </section>

      {/* schedule + execute (preview) */}
      <section class="ro-block" aria-label={t('rollouts.schedule.heading')}>
        <div class="ro-block-head"><h3>{t('rollouts.schedule.heading')}</h3></div>
        <div class="ro-schedule">
          <DatePicker value={when} onChange={(v) => setWhen(v)} label={t('rollouts.schedule.when')} withTime withTz />
          <button class="ro-btn" onClick={() => setStaged(true)}>{t('rollouts.execute')}</button>
        </div>
        {fourEyes && <p class="ro-fourEyes">{t('rollouts.execute.fourEyes')}</p>}
        {staged && (
          <div class="ro-staged" role="status">
            <div class="ro-staged-head">
              <strong>{t('rollouts.execute.staged')}</strong>
              <PreviewPill />
            </div>
            <dl class="ro-staged-body">
              <div><dt>POST</dt><dd class="mono">/v1/rollouts</dd></div>
              <div><dt>config_id</dt><dd class="mono">{plan.id}</dd></div>
              <div><dt>target</dt><dd class="mono">{target}</dd></div>
              <div><dt>rings</dt><dd class="mono">{rings.map((r) => `${(r.cumPct * 100).toFixed(0)}%`).join(' → ')}</dd></div>
              <div><dt>{t('rollouts.schedule.when')}</dt><dd class="mono">{when ? `${when.date}${when.time ? ' ' + when.time : ''}${when.tz ? ' ' + when.tz : ''}` : t('rollouts.schedule.now')}</dd></div>
            </dl>
          </div>
        )}
      </section>
    </div>
  );
}
