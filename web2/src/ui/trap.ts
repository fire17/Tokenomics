// Focus trap for modal surfaces (Drawer, CommandPalette). While active: Tab/Shift+Tab
// cycle within the container, Escape calls onClose, and focus is restored to the
// element that had it when the surface opened. No dependencies — the a11y contract
// every overlay in the kit shares (one implementation, reused).
import { useEffect, useRef } from 'preact/hooks';

const FOCUSABLE = 'a[href],button:not([disabled]),input:not([disabled]),select:not([disabled]),textarea:not([disabled]),[tabindex]:not([tabindex="-1"])';

/** Attach the returned ref to the modal container. When `active` flips true the
 *  trap arms (and moves focus inside); when false it releases (and restores focus). */
export function useFocusTrap<T extends HTMLElement>(active: boolean, onClose: () => void) {
  const ref = useRef<T>(null);
  useEffect(() => {
    if (!active) return;
    const node = ref.current;
    if (!node) return;
    const prev = document.activeElement as HTMLElement | null;

    const focusables = () => Array.from(node.querySelectorAll<HTMLElement>(FOCUSABLE)).filter((el) => el.offsetParent !== null || el === document.activeElement);
    // Move focus in (first focusable, else the container itself).
    const first = focusables()[0];
    (first ?? node).focus();

    function onKey(e: KeyboardEvent) {
      if (e.key === 'Escape') { e.stopPropagation(); onClose(); return; }
      if (e.key !== 'Tab') return;
      const items = focusables();
      if (!items.length) { e.preventDefault(); return; }
      const firstEl = items[0], lastEl = items[items.length - 1];
      const cur = document.activeElement;
      if (e.shiftKey && cur === firstEl) { e.preventDefault(); lastEl.focus(); }
      else if (!e.shiftKey && cur === lastEl) { e.preventDefault(); firstEl.focus(); }
    }
    node.addEventListener('keydown', onKey);
    return () => {
      node.removeEventListener('keydown', onKey);
      prev?.focus?.();
    };
  }, [active, onClose]);
  return ref;
}
