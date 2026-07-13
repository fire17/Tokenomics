// Operate rollouts — the live cluster (FRONTEND-V2-DESIGN.md §2.4). Active rollouts
// and history come LIVE from GET /v1/rollouts (rendered verbatim, no preview pill —
// real server ring/wave state); a selected rollout opens the install console with
// its REAL ring-by-ring progress (RingState). The console's phase checkpoints, event
// timeline, and live-terminal monitor are P2/P3b backend surfaces — designed now and
// preview-pilled. Halt/rollback are confirm-gated; POST is a W4 flip, so the action
// stages the request it WOULD send (preview) — the control is real, the wire is not.
import { useEffect, useState } from 'preact/hooks';
import { apiGet } from '../api.js';
import { Table } from '../ui/kit.js';
import type { Column } from '../ui/kit.js';
import { PreviewPill } from '../wired.js';
import { t, fmtNumber } from '../i18n.js';
import {
  type RolloutStatus, type RingState,
  splitActiveHistory, ringProgress, INSTALL_PHASES, phasesDone,
} from './logic.js';

type LoadState = 'loading' | 'ready' | 'error';

export function LivePanel() {
  const [state, setState] = useState<LoadState>('loading');
  const [rollouts, setRollouts] = useState<RolloutStatus[]>([]);
  const [selId, setSelId] = useState<string | null>(null);

  function load() {
    setState('loading');
    apiGet<RolloutStatus[]>('/v1/rollouts')
      .then((r) => { setRollouts(Array.isArray(r) ? r : []); setState('ready'); })
      .catch(() => setState('error'));
  }
  useEffect(load, []);

  const { active, history } = splitActiveHistory(rollouts);
  const selected = rollouts.find((r) => r.id === selId) ?? null;

  const activeCols: Column<RolloutStatus>[] = [
    { id: 'id', header: t('rollouts.col.id'), cell: (r) => <button type="button" class="ro-linkbtn mono" onClick={() => setSelId(r.id)}>{r.id}</button>, sortValue: (r) => r.id },
    { id: 'target', header: t('rollouts.col.target'), cell: (r) => <span class="mono">{r.target}</span>, sortValue: (r) => r.target },
    { id: 'rev', header: t('rollouts.col.rev'), cell: (r) => <span class="mono">{r.rev}</span> },
    { id: 'state', header: t('rollouts.col.state'), cell: (r) => <StateBadge state={r.state} />, sortValue: (r) => r.state },
    { id: 'ring', header: t('rollouts.col.ring'), align: 'end', cell: (r) => <span class="readout">{r.rings.length ? `${Math.min(r.current_ring + 1, r.rings.length)}/${r.rings.length}` : '—'}</span> },
  ];
  const histCols: Column<RolloutStatus>[] = [
    { id: 'id', header: t('rollouts.col.id'), cell: (r) => <span class="mono">{r.id}</span>, sortValue: (r) => r.id },
    { id: 'target', header: t('rollouts.col.target'), cell: (r) => <span class="mono">{r.target}</span> },
    { id: 'state', header: t('rollouts.col.state'), cell: (r) => <StateBadge state={r.state} />, sortValue: (r) => r.state },
    { id: 'when', header: t('rollouts.col.updated'), align: 'end', cell: (r) => <span class="readout">{r.updated_at?.slice(0, 10)}</span>, sortValue: (r) => r.updated_at ?? '' },
  ];

  return (
    <div class="ro-live">
      <div class="ro-live-head">
        <h3>{t('rollouts.live.active')}</h3>
        <button class="ro-btn ro-btn-quiet" onClick={load} disabled={state === 'loading'}>{t('rollouts.live.refresh')}</button>
      </div>
      {state === 'error' ? (
        /* ONE honest failure region for BOTH tables: a load error is not an empty
           history — never render "no history" when we simply could not read it. */
        <div class="ro-loaderr" role="alert">
          <p>{t('rollouts.live.error')}</p>
          <button class="ro-btn ro-btn-quiet" onClick={load}>{t('rollouts.live.retry')}</button>
        </div>
      ) : (
        <>
          <Table
            columns={activeCols}
            rows={active}
            rowKey={(r) => r.id}
            caption={t('rollouts.live.active')}
            state={state === 'loading' ? 'loading' : 'ready'}
            empty={<span role="status">{t('rollouts.live.empty')}</span>}
          />

          {selected && <InstallConsole ro={selected} onClose={() => setSelId(null)} />}

          <div class="ro-live-head ro-live-head-2">
            <h3>{t('rollouts.history.heading')}</h3>
          </div>
          <Table
            columns={histCols}
            rows={history}
            rowKey={(r) => r.id}
            caption={t('rollouts.history.heading')}
            state={state === 'loading' ? 'loading' : 'ready'}
            empty={<span role="status">{t('rollouts.history.empty')}</span>}
          />
        </>
      )}
    </div>
  );
}

function StateBadge({ state }: { state: string }) {
  const tone = /complete|passed/i.test(state) ? 'ok' : /abort|fail|halt|rolled/i.test(state) ? 'bad' : /run|active/i.test(state) ? 'accent' : 'muted';
  return <span class={`ro-badge ro-badge-${tone}`} data-state={state}>{t('rollouts.state.' + state)}</span>;
}

// ---- install console: REAL rings + preview checkpoints/timeline/terminal ------

function InstallConsole({ ro, onClose }: { ro: RolloutStatus; onClose: () => void }) {
  const fourEyes = ro.target === '*';
  const reached = phasesDone(ro); // walk the ring tallies once, not twice per phase
  return (
    <section class="ro-console" aria-label={t('rollouts.console.heading', { id: ro.id })}>
      <div class="ro-console-head">
        <div>
          <h3>{t('rollouts.console.heading', { id: ro.id })}</h3>
          <span class="ro-console-sub mono">{ro.target} · {ro.rev}</span>
        </div>
        <button class="ro-btn ro-btn-quiet" onClick={onClose} aria-label={t('rollouts.console.close')}>✕</button>
      </div>

      {/* REAL ring-by-ring progress (verbatim from the server) */}
      <ol class="ro-console-rings">
        {ro.rings.map((r, i) => <RingRow key={i} ring={r} current={i === ro.current_ring} />)}
      </ol>

      {/* phase checkpoints — DERIVED from the live ring tallies (logic.phasesDone);
          the per-phase checkpoint EVENTS remain a P2 backend surface (pilled). */}
      <div class="ro-console-block">
        <div class="ro-console-block-head"><h4>{t('rollouts.console.phases')}</h4><PreviewPill surface="rollouts.console" /></div>
        <ol class="ro-phases">
          {INSTALL_PHASES.map((ph, i) => {
            const done = i < reached;
            const current = i === reached;
            return (
              <li key={ph} class="ro-phase" data-done={done ? '1' : undefined} data-current={current ? '1' : undefined}>
                <span class="ro-phase-dot" aria-hidden="true" />
                <span>{t('rollouts.phase.' + ph)}</span>
              </li>
            );
          })}
        </ol>
      </div>

      {/* preview: event timeline */}
      <div class="ro-console-block">
        <div class="ro-console-block-head"><h4>{t('rollouts.console.timeline')}</h4><PreviewPill surface="rollouts.console" /></div>
        <ul class="ro-timeline">
          <li><span class="ro-tl-time mono">t+0s</span> {t('rollouts.tl.created')}</li>
          <li><span class="ro-tl-time mono">t+2s</span> {t('rollouts.tl.ring0')}</li>
          <li><span class="ro-tl-time mono">t+31s</span> {t('rollouts.tl.applied')}</li>
        </ul>
      </div>

      {/* preview: live terminal monitor seam (P3b) */}
      <div class="ro-console-block">
        <div class="ro-console-block-head"><h4>{t('rollouts.console.terminal')}</h4><PreviewPill surface="rollouts.console" /></div>
        <div class="ro-terminal mono" role="img" aria-label={t('rollouts.console.terminalAria')}>
          <span class="ro-terminal-line">$ {t('rollouts.console.terminalSeam')}</span>
        </div>
      </div>

      {/* halt / rollback — confirm-gated; POST is a W4 flip (preview) */}
      <div class="ro-console-actions">
        <ConfirmButton label={t('rollouts.halt.action')} confirm={t('rollouts.halt.confirm')} danger
          note={t('rollouts.halt.preview', { id: ro.id })} />
        <ConfirmButton label={t('rollouts.rollback.action')} confirm={t('rollouts.rollback.confirm')} danger
          note={t('rollouts.rollback.preview', { id: ro.id })} />
        {fourEyes && <span class="ro-fourEyes">{t('rollouts.halt.fourEyes')}</span>}
      </div>
    </section>
  );
}

function RingRow({ ring, current }: { ring: RingState; current: boolean }) {
  const pct = Math.round(ringProgress(ring) * 100);
  const failed = ring.failed.length > 0;
  return (
    <li class={'ro-ring2' + (current ? ' is-current' : '')} data-state={ring.state} data-failed={failed ? '1' : undefined}>
      <div class="ro-ring2-head">
        <span class="ro-ring2-name">{ring.name} <span class="mono ro-ring2-sel">{ring.selector}</span></span>
        <span class="readout ro-ring2-pct">{t('rollouts.ring.applied', { a: ring.applied.length, n: ring.members.length })}</span>
      </div>
      <div class="ro-ring2-track" role="progressbar" aria-valuenow={pct} aria-valuemin={0} aria-valuemax={100} aria-label={ring.name}>
        <div class="ro-ring2-fill" style={{ inlineSize: pct + '%' }} data-failed={failed ? '1' : undefined} />
      </div>
      {failed && <span class="ro-ring2-failed" role="alert">⛔ {t('rollouts.ring.failed', { n: ring.failed.length })}</span>}
    </li>
  );
}

/** Two-step confirm gate — arm, then confirm — for a consequential action. The
 *  action itself is preview (POST wires in W4): confirming reveals the staged call. */
function ConfirmButton({ label, confirm, danger, note }: { label: string; confirm: string; danger?: boolean; note: string }) {
  const [armed, setArmed] = useState(false);
  const [done, setDone] = useState(false);
  if (done) return <span class="ro-action-note" role="status"><PreviewPill surface="rollouts.console" /> {note}</span>;
  return armed ? (
    <span class="ro-confirm">
      <button class={'ro-btn' + (danger ? ' ro-btn-danger' : '')} onClick={() => { setDone(true); setArmed(false); }}>{confirm}</button>
      <button class="ro-btn ro-btn-quiet" onClick={() => setArmed(false)}>{t('rollouts.cancel')}</button>
    </span>
  ) : (
    <button class={'ro-btn' + (danger ? ' ro-btn-danger' : ' ro-btn-quiet')} onClick={() => setArmed(true)}>{label}</button>
  );
}
