// Rollouts — the acting hub (FRONTEND-V2-DESIGN.md §2.4). Turns a Levers Plan into
// a staged ring/wave rollout: consume the ?plan hand-off, preview blast radius,
// schedule, then operate live rollouts (real ring state) with an install console
// and halt/rollback. Prepare (stage.tsx) is projection/preview; operate (live.tsx)
// binds LIVE to GET /v1/rollouts. HONESTY: the pills are PER PANEL ('rollouts.stage',
// 'rollouts.console') — a hub-level pill would stamp the LIVE operate cluster as
// preview, which is a lie in the other direction. Live server data renders pill-free.
// All copy through t(); economics from the shared model via the Levers decision layer.
import { useState } from 'preact/hooks';
import type { Claim } from '../../../web/src/econ/model.js';
import { MOCK_METHODS } from '../../../web/src/econ/sim.js';
import { SegmentedControl } from '../ui/kit.js';
import { t } from '../i18n.js';
import { type Plan, currentPlan } from '../rollouts/logic.js';
import { StagePanel } from '../rollouts/stage.js';
import { LivePanel } from '../rollouts/live.js';

const CLAIMS: Claim[] = ['proven', 'realistic', 'optimistic'];

export default function Rollouts() {
  const methods = MOCK_METHODS;
  const [plan, setPlan] = useState<Plan | null>(() => currentPlan());
  const [claim, setClaim] = useState<Claim>('realistic');

  return (
    <main class="hub view-rollouts reveal">
      <header class="hub-head">
        <div>
          <h1>{t('rollouts.title')}</h1>
          <p>{t('rollouts.sub')}</p>
        </div>
      </header>

      <section class="panel ro-stage-panel" aria-label={t('rollouts.stage.planHeading')}>
        <div class="ro-panel-top">
          <h2>{t('rollouts.stage.heading')}</h2>
          <SegmentedControl
            options={CLAIMS.map((c) => ({ value: c, label: t('claim.' + c) }))}
            value={claim}
            onChange={(v) => setClaim(v as Claim)}
            label={t('sim.claimLevel')}
            idBase="ro-claim"
          />
        </div>
        <StagePanel plan={plan} onPlan={setPlan} methods={methods} claim={claim} />
      </section>

      <section class="panel ro-live-panel" aria-label={t('rollouts.live.active')}>
        <div class="ro-panel-top"><h2>{t('rollouts.operate.heading')}</h2></div>
        <LivePanel />
      </section>
    </main>
  );
}
