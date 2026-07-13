// Staged-rollout / version view (W-SPA-ROLLOUT; VAL-ROLLOUT-001..005 + the UX
// polish layer). Renders the spine's rollout state:
//
//  - VersionHistogram: hand-rolled SVG bars from the PRE-AGGREGATED
//    GET /v1/fleet/versions response (VAL-ROLLOUT-001) — never a per-dev
//    fan-out; a "pending" overlay + fleet drift_count surface out-of-date
//    devices (VAL-ROLLOUT-005). No charting library (VAL-UI-012).
//  - ProgressionView: reads whatever progression field the spine ships
//    (waves | rings) via .kind — never a hardcoded label (VAL-ROLLOUT-002).
//  - RolloutRail: fills live from `rollout{assignment_id,pct}` SSE events
//    (VAL-ROLLOUT-003); a `halted:true` event turns it red with the reason and
//    a freeze prompt (VAL-ROLLOUT-004).
//
// All copy via t() (VAL-UI-007); all numbers via Intl.* (VAL-UI-008); every
// color cue carries a redundant icon/label (VAL-UI-004); the delta arc + fills
// freeze under prefers-reduced-motion (VAL-UI-005, CSS). Loading shows skeletons
// (VAL-UI-011).
import { useEffect, useState } from 'preact/hooks';
import { getFleetVersions, postFreeze, type FleetVersions } from '../api.js';
import { fleetSummary, offline, progression, rollouts } from '../store.jsx';
import { acquire, release } from '../sse.js';
import { can } from '../session.jsx';
import { LoadError } from '../components/loaderror.jsx';
import { ConfirmDialog } from '../components/confirmdialog.jsx';
import { t, fmtNumber } from '../i18n.js';
import { histogramRows, maxCount, type HistogramRow } from '../rolloutmodel.js';
import { addCatalog } from '../i18n.js';
import { rolloutCatalog } from '../i18n/rollout.js';

// This view's strings ride THIS chunk, not the first-paint catalog (board #15).
// Merged at module eval — before any component below renders.
addCatalog(rolloutCatalog);

export function RolloutView() {
  const [versions, setVersions] = useState<FleetVersions | null>(null);
  const [loaded, setLoaded] = useState(false);
  const [loadErr, setLoadErr] = useState(false);

  function loadVersions() {
    setLoadErr(false);
    void getFleetVersions()
      .then((v) => setVersions(v))
      .catch(() => {
        // A fetch failure is a DISTINCT state from an empty histogram (A4 R0-2):
        // surface a retry rather than a silently-empty version panel.
        setLoadErr(true);
      })
      .finally(() => setLoaded(true));
  }

  useEffect(() => {
    // Live consumer: the rails fill from the single SSE stream (SPA-021).
    acquire();
    loadVersions();
    return () => release();
  }, []);

  return (
    <div class="view-rollout" data-offline={offline.value ? '1' : '0'}>
      <h1>{t('rollout.title')}</h1>
      <RolloutRails />
      <ProgressionView />
      <section class="rollout-versions" aria-label={t('rollout.versions')}>
        <h2>{t('rollout.versions')}</h2>
        {!loaded ? (
          <HistogramSkeleton />
        ) : loadErr && versions === null ? (
          <LoadError onRetry={loadVersions} />
        ) : (
          <VersionHistogram versions={versions} />
        )}
      </section>
    </div>
  );
}

// ---- live rollout rails (VAL-ROLLOUT-003/004) -------------------------------

function RolloutRails() {
  const map = rollouts.value;
  const ids = Object.keys(map);
  if (ids.length === 0) {
    return (
      <p class="muted" data-rollout-empty="1">
        {t('rollout.no_rollout')}
      </p>
    );
  }
  return (
    <div class="rollout-rails">
      {ids.map((id) => (
        <RolloutRail key={id} assignmentId={id} />
      ))}
    </div>
  );
}

function RolloutRail({ assignmentId }: { assignmentId: string }) {
  const st = rollouts.value[assignmentId];
  const [confirmFreeze, setConfirmFreeze] = useState(false);
  if (!st) return null;
  const halted = st.halted;
  return (
    <div
      class={'rollout-rail' + (halted ? ' rollout-rail-halted' : '')}
      data-assignment={assignmentId}
      data-halted={halted ? '1' : '0'}
      data-pct={String(st.pct)}
    >
      <div class="rail-head">
        <span class="rail-id" title={assignmentId}>
          {assignmentId}
        </span>
        {/* Non-color cue: the percentage NUMBER always accompanies the fill so
            meaning survives colorblindness (VAL-UI-004). */}
        <span class="rail-pct" data-rail-pct={String(st.pct)}>
          {t('rollout.pct', { pct: fmtNumber(st.pct) + '%' })}
        </span>
      </div>
      <div
        class="rail-track"
        role="progressbar"
        aria-label={t('rollout.rail_label')}
        aria-valuenow={st.pct}
        aria-valuemin={0}
        aria-valuemax={100}
      >
        <div class="rail-fill" style={{ inlineSize: st.pct + '%' }} data-rail-fill={String(st.pct)} />
      </div>
      {halted && (
        <div class="rail-halt" data-rail-halt="1" role="alert">
          {/* Redundant non-color cues: an icon + the literal "HALTED" word, not
              just the red rail (VAL-UI-004). */}
          <span class="halt-icon" aria-hidden="true">
            ⛔
          </span>
          <strong class="halt-label">{t('rollout.halted')}</strong>
          {st.reason && (
            <span class="halt-reason" data-halt-reason={st.reason}>
              {t('rollout.halt_reason', { reason: st.reason })}
            </span>
          )}
          <div class="halt-freeze" data-freeze-prompt="1">
            <span>{t('rollout.freeze_prompt')}</span>
            {can('freeze') && (
              <button
                class="btn btn-danger"
                data-action="rollout-freeze"
                onClick={() => setConfirmFreeze(true)}
              >
                {t('rollout.freeze_action')}
              </button>
            )}
          </div>
        </div>
      )}
      {/* A fleet-wide freeze halts every device — too consequential for a bare
          one-click (P1-4 SAFETY). Route it through the danger confirm. */}
      {confirmFreeze && (
        <ConfirmDialog
          title={t('rollout.freeze_confirm_title')}
          message={t('rollout.freeze_confirm_body')}
          confirmLabel={t('rollout.freeze_action')}
          danger
          onConfirm={() => {
            setConfirmFreeze(false);
            void postFreeze('rollout-halt:' + assignmentId, 3600);
          }}
          onCancel={() => setConfirmFreeze(false)}
        />
      )}
    </div>
  );
}

// ---- progression (waves | rings, read not assumed) --------------------------

function ProgressionView() {
  const prog = progression.value;
  if (!prog) {
    // Absent progression is a legible state, not a blank gap — say so rather than
    // rendering nothing (P2-25).
    return (
      <p class="muted" data-progression-empty="1">
        {t('rollout.no_progression')}
      </p>
    );
  }
  return (
    <section class="rollout-progression" aria-label={t('rollout.progression')} data-progression-kind={prog.kind}>
      <h2>
        {t('rollout.progression')} · <span class="prog-kind" data-prog-kind={prog.kind}>{prog.kind}</span>
      </h2>
      <ol class="prog-stages">
        {prog.stages.map((s, i) => (
          <li key={i} class="prog-stage" data-stage-idx={i}>
            <span class="stage-num">{t('rollout.stage', { n: fmtNumber(i + 1) })}</span>
            <span class="stage-label">{s.label}</span>
            {typeof s.pct === 'number' && (
              <span class="stage-pct">{fmtNumber(s.pct)}%</span>
            )}
            {typeof s.count === 'number' && (
              <span class="stage-count">{t('rollout.total', { count: fmtNumber(s.count) })}</span>
            )}
          </li>
        ))}
      </ol>
    </section>
  );
}

// ---- version histogram + drift/pending overlay ------------------------------

function VersionHistogram({ versions }: { versions: FleetVersions | null }) {
  const summary = fleetSummary.value;
  const rows = versions ? histogramRows(versions.buckets) : [];
  const total = versions?.total ?? 0;
  const max = maxCount(rows);
  const driftCount = summary?.drift ?? 0;
  const pendingCount = summary?.pending ?? 0;

  return (
    <div class="version-histogram" data-hist-total={total}>
      <div class="hist-summary">
        <span data-hist-count="total">{t('rollout.total', { count: fmtNumber(total) })}</span>
        {/* drift_count + pending overlay entry (VAL-ROLLOUT-005), each with a
            non-color label + numeric value. */}
        <span class="hist-drift" data-drift-count={driftCount}>
          <span class="drift-dot" aria-hidden="true">
            ▲
          </span>
          {t('rollout.drift_count', { count: fmtNumber(driftCount) })}
        </span>
        <span class="hist-pending" data-pending-count={pendingCount}>
          {t('rollout.pending_overlay', { count: fmtNumber(pendingCount) })}
        </span>
      </div>
      {rows.length === 0 ? (
        <p class="muted">{t('rollout.total', { count: fmtNumber(0) })}</p>
      ) : (
        <ul class="hist-bars" role="list">
          {rows.map((r) => (
            <HistBar key={r.version} row={r} max={max} />
          ))}
        </ul>
      )}
    </div>
  );
}

// A single hand-rolled SVG bar (VAL-UI-012 — no charting library). The version
// label + numeric count are always present, so the bar's LENGTH is a redundant
// cue over the number, never the sole one (VAL-UI-004).
function HistBar({ row, max }: { row: HistogramRow; max: number }) {
  const frac = max > 0 ? row.count / max : 0;
  const w = Math.round(frac * 100);
  return (
    <li class="hist-row" data-version={row.version} data-count={row.count}>
      <span class="hist-label">{row.version}</span>
      <svg class="hist-bar" viewBox="0 0 100 12" preserveAspectRatio="none" role="img" aria-label={`${row.version}: ${row.count}`}>
        <rect x="0" y="0" width={w} height="12" rx="2" class="hist-bar-fill" />
      </svg>
      <span class="hist-count">{fmtNumber(row.count)}</span>
    </li>
  );
}

// ---- skeleton loader (VAL-UI-011) -------------------------------------------

function HistogramSkeleton() {
  return (
    <div class="version-histogram skeleton-block" data-skeleton="histogram" aria-hidden="true">
      {[0, 1, 2, 3].map((i) => (
        <div key={i} class="skeleton-row">
          <span class="skeleton skeleton-label" />
          <span class="skeleton skeleton-bar" />
        </div>
      ))}
    </div>
  );
}
