// Rollouts — the acting hub (FRONTEND-V2-DESIGN.md §2.4). Turns a Levers Plan into
// a staged ring/wave rollout: consume the ?plan hand-off, preview blast radius,
// schedule, then operate live rollouts (real ring state) with an install console
// and halt/rollback. Prepare (stage.tsx) is projection/preview; operate (live.tsx)
// binds LIVE to GET /v1/rollouts. HONESTY: the header pill marks the mock-fed parts;
// live server data renders pill-free. All copy through t(); economics from the shared
// model via the Levers decision layer.
import { useState } from 'preact/hooks';
import type { Claim } from '../../../web/src/econ/model.js';
import { MOCK_METHODS } from '../../../web/src/econ/sim.js';
import { PreviewPill } from '../wired.js';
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
        <PreviewPill surface="rollouts" />
      </header>

      <section class="panel ro-stage-panel" aria-label={t('rollouts.stage.planHeading')}>
        <div class="ro-panel-top">
          <h2>{t('rollouts.stage.heading')}</h2>
          <div class="ro-claimseg" role="radiogroup" aria-label={t('sim.claimLevel')}>
            {CLAIMS.map((c) => (
              <button key={c} type="button" class="ro-claim" role="radio" aria-checked={claim === c}
                data-on={claim === c ? '1' : undefined} onClick={() => setClaim(c)}>
                {t('claim.' + c)}
              </button>
            ))}
          </div>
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
