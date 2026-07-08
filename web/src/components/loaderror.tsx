// Shared load-error surface (A4 R0-2). A fetch FAILURE is a distinct state from a
// genuinely-empty result: it renders an error message + a Retry button, never a
// silent empty read. Views pass their own onRetry (the reload closure) and,
// optionally, a specific message; the default copy is i18n'd.
import { t } from '../i18n.js';

export function LoadError({ message, onRetry }: { message?: string; onRetry: () => void }) {
  return (
    <div class="load-error" role="alert" data-load-error="1">
      <p class="warn">{message || t('common.load_error')}</p>
      <button class="btn btn-quiet" data-action="retry" onClick={onRetry}>
        {t('common.retry')}
      </button>
    </div>
  );
}
