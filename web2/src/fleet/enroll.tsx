// The enrollment funnel — LIVE against GET /v1/enroll/funnel (internal/server/measured.go
// handleEnrollFunnel, commit 09f5f3b). Self-contained panel: the view mounts
// <EnrollFunnelPanel /> and nothing else. The DTO here is READ OFF THE HANDLER.
//
// THERE IS NO "MINTED" STAGE, AND THIS PANEL DOES NOT INVENT ONE.
//
// The funnel used to be built on the client as minted → enrolled → reporting →
// converged, where "minted" was the number of OUTSTANDING enrollment tokens (GET
// /v1/enroll/tokens). That is a different number wearing the word "minted": tokens are
// single-use and stored by HASH, so they disappear on redemption. The "minted" bar
// therefore SHRANK every time somebody actually enrolled — the funnel ran backwards as
// the fleet grew, and the one stage that should dominate the others quietly became the
// smallest. The server refuses to serve a stage it cannot measure and says so in
// minted_note; this panel renders the stages EXACTLY as sent, shows tokens_outstanding
// under its own name (a fact, not a stage), and surfaces that note as the honest account
// of the gap.
import { useEffect, useState } from 'preact/hooks';
import { PanelBody } from '../ui/panelstate.js';
import { apiGetPanel, type PanelState } from '../api.js';
import { PreviewPill } from '../wired.js';
import { t, fmtNumber } from '../i18n.js';

export const ENROLL_FUNNEL_ROUTE = 'GET /v1/enroll/funnel';

/** One stage, verbatim from the handler (measured.go:344-348). */
export interface FunnelStage {
  stage: string;
  count: number;
}

export interface EnrollFunnelDTO {
  stages?: FunnelStage[];
  /** Enrollment tokens still outstanding. NOT "minted" — see the note above. */
  tokens_outstanding?: number;
  /** The server's own explanation for the absent minted stage. Rendered verbatim. */
  minted_note?: string;
}

/** The stages this build has copy for. A stage from a newer server renders under the
 *  SERVER's name rather than being dropped or renamed (forward-tolerance). */
const KNOWN_STAGES = new Set(['enrolled', 'reporting', 'converged']);

export function fetchEnrollFunnel(signal?: AbortSignal): Promise<PanelState<EnrollFunnelDTO>> {
  return apiGetPanel<EnrollFunnelDTO>('/v1/enroll/funnel', signal);
}

export function EnrollFunnelPanel() {
  const [state, setState] = useState<PanelState<EnrollFunnelDTO>>({ kind: 'loading' });
  const [nonce, setNonce] = useState(0);
  useEffect(() => {
    const ac = new AbortController();
    setState({ kind: 'loading' });
    fetchEnrollFunnel(ac.signal).then(setState).catch(() => {});
    return () => ac.abort();
  }, [nonce]);

  return (
    <section class="panel" aria-label={t('fleet.funnel')}>
      <div class="panel-head">
        <h2>{t('fleet.funnel')}</h2>
        <PreviewPill surface="fleet.enroll" />
      </div>
      <PanelBody state={state} route={ENROLL_FUNNEL_ROUTE} onRetry={() => setNonce((n) => n + 1)}>
        {(data) => {
          const stages = data.stages ?? [];
          return (
            <>
              {stages.length === 0 ? (
                <p class="muted" role="status">{t('fleet.funnel.none')}</p>
              ) : (
                <ol class="funnel">
                  {stages.map((s) => (
                    <li key={s.stage} class="funnel-stage">
                      <span class="funnel-count readout">{fmtNumber(s.count)}</span>
                      <span class="funnel-label">
                        {KNOWN_STAGES.has(s.stage) ? t(`fleet.funnel.${s.stage}`) : s.stage}
                      </span>
                    </li>
                  ))}
                </ol>
              )}
              {/* Outstanding tokens sit OUTSIDE the funnel. Style them like a stage and
                  "outstanding" quietly becomes "minted" again. */}
              {data.tokens_outstanding != null ? (
                <p class="funnel-outstanding">
                  <span class="funnel-outstanding-n readout">{fmtNumber(data.tokens_outstanding)}</span>
                  <span class="muted">{t('fleet.funnel.outstanding')}</span>
                </p>
              ) : null}
              {data.minted_note ? <p class="muted">{data.minted_note}</p> : null}
              <p class="muted">{t('fleet.funnelNote')}</p>
            </>
          );
        }}
      </PanelBody>
    </section>
  );
}
