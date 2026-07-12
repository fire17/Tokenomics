// Pulse — the command deck (FRONTEND-V2-DESIGN.md §2.1). W0 ships the expanded
// Platonic Bar plus a minimal vitals cluster with the readout numeric treatment.
// Every figure is a PROJECTION over the mock demo posture (store.ts) — preview-
// pilled, never a measured fleet number. Later waves add the anomaly rail,
// Next-Best-Action, and live activity.
import { evaluation, claim } from '../store.js';
import { ExpandedBar } from '../bar/spine.js';
import { PreviewPill } from '../wired.js';
import { t, fmtPercent } from '../i18n.js';

function Vital({ label, value, cap }: { label: string; value: string; cap?: string }) {
  return (
    <div class="vital">
      <span class="vital-label">{label}</span>
      <span class="vital-value readout">{value}</span>
      {cap ? <span class="vital-cap">{cap}</span> : null}
    </div>
  );
}

export default function Pulse() {
  const ev = evaluation.value;
  // Useful-horizon is a quality/time KPI (ORACLE §1); a simple honest proxy here:
  // the quality yield scales the demo posture's useful turns off a 40-turn base.
  const horizon = Math.round(40 * ev.quality);
  return (
    <main class="hub view-pulse">
      <header class="hub-head">
        <div>
          <h1>{t('pulse.title')}</h1>
          <p>{t('pulse.sub')}</p>
        </div>
        <PreviewPill surface="pulse" />
      </header>

      <section class="panel pulse-bar-panel" aria-label={t('pulse.barLabel')}>
        <ExpandedBar />
      </section>

      <section class="panel vitals" aria-label={t('pulse.vitals')}>
        <div class="vitals-head">
          <h2>{t('pulse.vitals')}</h2>
          <label class="claim-select">
            {t('claim.realistic')}
            <select
              value={claim.value}
              onChange={(e) => {
                claim.value = (e.target as HTMLSelectElement).value as typeof claim.value;
              }}
              aria-label={t('claim.realistic')}
            >
              <option value="proven">{t('claim.proven')}</option>
              <option value="realistic">{t('claim.realistic')}</option>
              <option value="optimistic">{t('claim.optimistic')}</option>
            </select>
          </label>
        </div>
        <div class="vitals-grid">
          <Vital label={t('pulse.mult')} value={`×${ev.multiplier.toFixed(2)}`} cap={t('pulse.multCap')} />
          <Vital label={t('pulse.savings')} value={fmtPercent(Math.round(ev.savingsPct * 100))} />
          <Vital label={t('pulse.effEff')} value={`×${ev.effectiveEfficiency.toFixed(2)}`} />
          <Vital label={t('pulse.horizon')} value={t('pulse.horizonValue', { n: horizon })} />
        </div>
        <p class="vitals-note">{t('pulse.demoNote')}</p>
      </section>
    </main>
  );
}
