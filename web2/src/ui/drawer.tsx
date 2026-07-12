// Drawer — a modal side/bottom sheet (device detail, filters, plan editor). Focus-
// trapped, Escape + backdrop-click close, focus restored on close (ui/trap.ts).
// role="dialog" aria-modal, labelled by its title. CSS in the lazy 'overlay' chunk.
import type { ComponentChildren, VNode } from 'preact';
import { useFocusTrap } from './trap.js';
import { t } from '../i18n.js';

export interface DrawerProps {
  open: boolean;
  onClose: () => void;
  title: string;
  children: ComponentChildren;
  footer?: VNode;
  /** Which edge it slides from. Logical: 'end' = inline-end (RTL-correct). */
  side?: 'end' | 'start' | 'bottom';
  idBase?: string;
}

export function Drawer({ open, onClose, title, children, footer, side = 'end', idBase = 'drawer' }: DrawerProps) {
  const ref = useFocusTrap<HTMLDivElement>(open, onClose);
  if (!open) return null;
  return (
    <div class="kit-scrim" onClick={onClose}>
      <div
        ref={ref}
        class={`kit-drawer side-${side}`}
        role="dialog"
        aria-modal="true"
        aria-labelledby={`${idBase}-title`}
        onClick={(e) => e.stopPropagation()}
      >
        <header class="kit-drawer-head">
          <h2 id={`${idBase}-title`} class="kit-drawer-title">{title}</h2>
          <button type="button" class="kit-icon-btn" onClick={onClose} aria-label={t('kit.close')}>✕</button>
        </header>
        <div class="kit-drawer-body">{children}</div>
        {footer ? <footer class="kit-drawer-foot">{footer}</footer> : null}
      </div>
    </div>
  );
}
