// Tabs — WAI-ARIA tabs with roving-tabindex keyboard nav (Left/Right, Home/End),
// RTL-aware arrow direction, and automatic activation. Controlled: the caller owns
// `value` and reacts to onChange. If an item carries a `panel`, the matching
// tabpanel is rendered and wired (aria-controls/labelledby); otherwise the caller
// renders its own panel keyed off `value`. CSS in the lazy 'controls' chunk.
import type { VNode } from 'preact';
import { useKitCss } from './kitcss.js';

export interface TabItem {
  id: string;
  label: string;
  disabled?: boolean;
  panel?: VNode;
}

export interface TabsProps {
  items: TabItem[];
  value: string;
  onChange: (id: string) => void;
  /** Accessible name for the tablist (already through t()). */
  label: string;
  idBase?: string;
}

export function Tabs({ items, value, onChange, label, idBase = 'tabs' }: TabsProps) {
  useKitCss('controls');
  const enabled = items.filter((t) => !t.disabled);

  function move(dir: 1 | -1, e: KeyboardEvent) {
    const rtl = getComputedStyle(e.currentTarget as Element).direction === 'rtl';
    const step = rtl ? (-dir as 1 | -1) : dir;
    const i = enabled.findIndex((t) => t.id === value);
    if (i < 0) return;
    const next = enabled[(i + step + enabled.length) % enabled.length];
    onChange(next.id);
  }

  function onKey(e: KeyboardEvent) {
    switch (e.key) {
      case 'ArrowRight': e.preventDefault(); move(1, e); break;
      case 'ArrowLeft': e.preventDefault(); move(-1, e); break;
      case 'Home': e.preventDefault(); if (enabled[0]) onChange(enabled[0].id); break;
      case 'End': e.preventDefault(); if (enabled.length) onChange(enabled[enabled.length - 1].id); break;
    }
  }

  const active = items.find((t) => t.id === value);
  return (
    <div class="kit-tabs">
      <div class="kit-tablist" role="tablist" aria-label={label} onKeyDown={onKey}>
        {items.map((t) => {
          const selected = t.id === value;
          return (
            <button
              key={t.id}
              type="button"
              role="tab"
              id={`${idBase}-tab-${t.id}`}
              class="kit-tab"
              aria-selected={selected}
              aria-controls={t.panel ? `${idBase}-panel-${t.id}` : undefined}
              aria-disabled={t.disabled || undefined}
              tabIndex={selected ? 0 : -1}
              disabled={t.disabled}
              onClick={() => !t.disabled && onChange(t.id)}
            >
              {t.label}
            </button>
          );
        })}
      </div>
      {active?.panel ? (
        <div
          role="tabpanel"
          id={`${idBase}-panel-${active.id}`}
          aria-labelledby={`${idBase}-tab-${active.id}`}
          class="kit-tabpanel"
          tabIndex={0}
        >
          {active.panel}
        </div>
      ) : null}
    </div>
  );
}
