// The four honest panel states (board #20), rendered once so six panels cannot each
// invent their own dialect of "we don't have this yet".
//
// The rule these encode: a panel bound to a route whose handler has not landed shows
// the TRUTH about that — which route, which lane — and NOTHING ELSE. It does not fill
// the space with plausible values, and it does not dress a 501 up as a crash. The
// PreviewPill stays until the handler lands and wired.tsx flips.
import type { ComponentChildren } from 'preact';
import type { PanelState } from '../api.js';
import { EmptyState } from './kit.js';
import { t } from '../i18n.js';

export interface PanelBodyProps<T> {
  state: PanelState<T>;
  /** The route this panel is bound to — shown verbatim in the pending state, so the
   *  reader can see the panel IS wired, and to what. */
  route: string;
  onRetry?: () => void;
  children: (data: T) => ComponentChildren;
}

/** Render the ready state through `children`; render every other state honestly. */
export function PanelBody<T>({ state, route, onRetry, children }: PanelBodyProps<T>) {
  if (state.kind === 'loading') {
    return <p class="muted" role="status">{t('panel.loading')}</p>;
  }
  if (state.kind === 'pending') {
    // The route exists and this panel calls it. The handler is still landing, so there
    // is nothing to show — and inventing something to show is the one thing we may not do.
    return (
      <div class="panel-pending" role="status">
        <p class="panel-pending-lead">{t('panel.pending.lead', { lane: state.lane || t('panel.pending.lane') })}</p>
        <p class="panel-pending-route mono">{route}</p>
        <p class="muted">{t('panel.pending.body')}</p>
      </div>
    );
  }
  if (state.kind === 'error') {
    return (
      <EmptyState
        variant="error"
        icon="⚠"
        title={t('panel.error.title')}
        body={t('panel.error.body', { status: state.status || '—' })}
        action={onRetry ? <button type="button" class="btn-quiet" onClick={onRetry}>{t('panel.error.retry')}</button> : undefined}
      />
    );
  }
  return <>{children(state.data)}</>;
}
