// Shared a11y helpers (VAL-UI-006 focus management). useFocusTrap keeps Tab/
// Shift+Tab cycling within a modal container, closes on Esc, and returns focus
// to the control that invoked the modal — the WCAG focus-management pattern for
// the config editor, wizards, and approval dialogs.
import { useEffect } from 'preact/hooks';
import type { RefObject } from 'preact';

const FOCUSABLE =
  'a[href],button:not([disabled]),textarea:not([disabled]),input:not([disabled]),select:not([disabled]),[tabindex]:not([tabindex="-1"])';

/** useFocusTrap traps focus inside `ref` while mounted. Tab from the last
 * focusable wraps to the first (and Shift+Tab the reverse); Esc calls onClose;
 * on unmount focus returns to whatever was focused when the modal opened. */
export function useFocusTrap(ref: RefObject<HTMLElement>, onClose: () => void): void {
  useEffect(() => {
    const el = ref.current;
    if (!el || typeof document === 'undefined') return;
    const previouslyFocused = document.activeElement as HTMLElement | null;

    function focusables(): HTMLElement[] {
      return Array.from(el!.querySelectorAll<HTMLElement>(FOCUSABLE)).filter(
        (n) => n.offsetParent !== null || n === document.activeElement,
      );
    }

    // Move focus into the modal on open (first focusable, else the container).
    const initial = focusables();
    (initial[0] ?? el).focus();

    function onKey(e: KeyboardEvent): void {
      if (e.key === 'Escape') {
        e.preventDefault();
        onClose();
        return;
      }
      if (e.key !== 'Tab') return;
      const nodes = focusables();
      if (nodes.length === 0) {
        e.preventDefault();
        el!.focus();
        return;
      }
      const first = nodes[0];
      const last = nodes[nodes.length - 1];
      const active = document.activeElement as HTMLElement | null;
      if (e.shiftKey && (active === first || active === el)) {
        e.preventDefault();
        last.focus();
      } else if (!e.shiftKey && active === last) {
        e.preventDefault();
        first.focus();
      }
    }

    el.addEventListener('keydown', onKey);
    return () => {
      el.removeEventListener('keydown', onKey);
      // Return focus to the invoking control (WCAG focus management).
      if (previouslyFocused && typeof previouslyFocused.focus === 'function') {
        previouslyFocused.focus();
      }
    };
  }, [ref, onClose]);
}
