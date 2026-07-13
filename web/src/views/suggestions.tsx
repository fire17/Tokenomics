// SuggestionReviewQueue (VAL-DEPLOY-014/015): renders each suggestion's authored
// registry.Recommendation VERBATIM (name, url, multiplier, description — the same
// object shape, no third schema) for org review, and accepts/rejects it via an
// audited server write (POST /v1/suggestions/{id}/accept|reject).
import { useEffect, useState } from 'preact/hooks';
import { acceptSuggestion, listSuggestions, rejectSuggestion } from '../api.js';
import { recFields } from '../deploy/model.js';
import { ConfirmDialog } from '../components/confirmdialog.jsx';
import { LoadError } from '../components/loaderror.jsx';
import { t } from '../i18n.js';
import type { SuggestionView } from '../api.gen.js';
import { addCatalog } from '../i18n.js';
import { suggestionsCatalog } from '../i18n/suggestions.js';

// This view's strings ride THIS chunk, not the first-paint catalog (board #15).
// Merged at module eval — before any component below renders.
addCatalog(suggestionsCatalog);

export function SuggestionsView() {
  const [items, setItems] = useState<SuggestionView[]>([]);
  const [state, setState] = useState<'loading' | 'ok' | 'forbidden' | 'error'>('loading');
  const [note, setNote] = useState('');
  const [confirmAccept, setConfirmAccept] = useState<string | null>(null);

  async function reload() {
    try {
      setItems(await listSuggestions('pending'));
      setState('ok');
    } catch (e) {
      if (String(e).includes('403')) setState('forbidden');
      else setState('error');
    }
  }

  useEffect(() => {
    void reload();
  }, []);

  async function act(id: string, action: 'accept' | 'reject') {
    setNote('');
    try {
      const resp = action === 'accept' ? await acceptSuggestion(id) : await rejectSuggestion(id);
      if (!resp.ok && resp.status !== 201) setNote(t('suggestions.action_failed', { action, status: resp.status }));
      else setNote(action === 'accept' ? t('suggestions.accepted') : t('suggestions.rejected'));
      await reload();
    } catch {
      setNote(t('suggestions.action_failed_offline', { action }));
    }
  }

  if (state === 'forbidden') {
    return (
      <div class="view-suggestions">
        <h2>{t('suggestions.title')}</h2>
        <p class="warn" data-suggestions-forbidden="1">
          {t('suggestions.forbidden')}
        </p>
      </div>
    );
  }

  return (
    <div class="view-suggestions" data-view="suggestions">
      <h2>
        {t('suggestions.review')} <span class="muted">{t('suggestions.pending_count', { count: items.length })}</span>
      </h2>
      {state === 'loading' && <p class="muted" data-suggestions-loading="1">{t('suggestions.loading')}</p>}
      {state === 'error' && <LoadError onRetry={reload} />}
      {state === 'ok' && items.length === 0 && (
        <div class="empty-state" data-suggestions-empty="1">
          <p class="empty-state-title">{t('suggestions.none_pending')}</p>
          <p class="empty-state-hint">{t('suggestions.empty_hint')}</p>
        </div>
      )}
      <ul class="suggestion-list">
        {items.map((s) => {
          const r = recFields(s.rec);
          return (
            <li key={s.id} class="suggestion-row card" data-suggestion-id={s.id}>
              <div class="suggestion-head">
                <b data-rec-name="1">{r.name}</b>{' '}
                {r.multiplier !== null && (
                  <span class="badge" data-rec-multiplier={r.multiplier}>
                    ×{r.multiplier}
                  </span>
                )}
              </div>
              {r.url && (
                <div class="suggestion-url">
                  <a href={r.url} target="_blank" rel="noopener noreferrer" data-rec-url={r.url}>
                    {r.url}
                  </a>
                </div>
              )}
              <p class="suggestion-desc" data-rec-description="1">
                {r.description}
              </p>
              <div class="suggestion-actions">
                <button class="btn btn-primary" data-accept-btn={s.id} onClick={() => setConfirmAccept(s.id)}>
                  {t('suggestions.accept')}
                </button>{' '}
                <button class="btn btn-quiet" data-reject-btn={s.id} onClick={() => void act(s.id, 'reject')}>
                  {t('suggestions.reject')}
                </button>
              </div>
            </li>
          );
        })}
      </ul>
      {note && (
        <p class="muted" data-suggestion-note="1" role="status" aria-live="polite">
          {note}
        </p>
      )}
      {confirmAccept && (
        <ConfirmDialog
          title={t('suggestions.accept_confirm_title')}
          message={t('suggestions.accept_confirm_body')}
          confirmLabel={t('suggestions.accept')}
          onConfirm={() => {
            const id = confirmAccept;
            setConfirmAccept(null);
            void act(id, 'accept');
          }}
          onCancel={() => setConfirmAccept(null)}
        />
      )}
    </div>
  );
}
