// Reusable confirm dialog for destructive actions (A4 R0-3). ONE focus-trapped
// modal (reuses a11y.ts useFocusTrap: Tab cycles inside, Esc cancels, focus
// returns to the invoking control) with a Cancel + a Confirm button. `danger`
// styles Confirm as the destructive variant. Callers render it conditionally on
// a "pending confirm" state and run the real action in onConfirm.
import { useRef } from 'preact/hooks';
import { useFocusTrap } from '../a11y.js';
import { t } from '../i18n.js';

export function ConfirmDialog({
  title,
  message,
  confirmLabel,
  danger,
  onConfirm,
  onCancel,
}: {
  title: string;
  message?: string;
  confirmLabel?: string;
  danger?: boolean;
  onConfirm: () => void;
  onCancel: () => void;
}) {
  const ref = useRef<HTMLElement>(null);
  useFocusTrap(ref, onCancel);
  return (
    <div class="confirm-overlay" data-confirm-overlay="1" onClick={onCancel}>
      <div
        ref={ref}
        class="confirm-dialog card"
        role="dialog"
        aria-modal="true"
        aria-label={title}
        tabIndex={-1}
        data-confirm-dialog="1"
        onClick={(e) => e.stopPropagation()}
      >
        <h3>{title}</h3>
        {message && <p class="muted">{message}</p>}
        <div class="confirm-actions">
          <button class="btn btn-quiet" data-confirm-cancel="1" onClick={onCancel}>
            {t('common.cancel')}
          </button>
          <button
            class={'btn ' + (danger ? 'btn-danger' : 'btn-primary')}
            data-confirm-ok="1"
            onClick={onConfirm}
          >
            {confirmLabel || t('common.confirm')}
          </button>
        </div>
      </div>
    </div>
  );
}
