// SegmentedControl — an accessible single-select button group (the keyboard-correct
// replacement for the hand-rolled role=radiogroup clusters that had no arrow nav).
// WAI-ARIA radiogroup: roving tabindex, Arrow (Left/Right/Up/Down, RTL-aware),
// Home/End, immediate selection. Controlled. CSS in the lazy 'controls' chunk.
import { useKitCss } from './kitcss.js';

export interface SegmentedOption { value: string; label: string; disabled?: boolean; }
export interface SegmentedControlProps {
  options: SegmentedOption[];
  value: string;
  onChange: (value: string) => void;
  /** Accessible name for the group (already through t()). */
  label: string;
  idBase?: string;
}

export function SegmentedControl({ options, value, onChange, label, idBase = 'seg' }: SegmentedControlProps) {
  useKitCss('controls');
  const enabled = options.filter((o) => !o.disabled);

  function move(dir: 1 | -1, e: KeyboardEvent) {
    const rtl = getComputedStyle(e.currentTarget as Element).direction === 'rtl';
    const step = rtl ? (-dir as 1 | -1) : dir;
    const i = enabled.findIndex((o) => o.value === value);
    if (i < 0) { if (enabled[0]) onChange(enabled[0].value); return; }
    const next = enabled[(i + step + enabled.length) % enabled.length];
    onChange(next.value);
  }
  function onKey(e: KeyboardEvent) {
    switch (e.key) {
      case 'ArrowRight': case 'ArrowDown': e.preventDefault(); move(1, e); break;
      case 'ArrowLeft': case 'ArrowUp': e.preventDefault(); move(-1, e); break;
      case 'Home': e.preventDefault(); if (enabled[0]) onChange(enabled[0].value); break;
      case 'End': e.preventDefault(); if (enabled.length) onChange(enabled[enabled.length - 1].value); break;
    }
  }

  return (
    <div class="kit-seg" role="radiogroup" aria-label={label} onKeyDown={onKey}>
      {options.map((o) => {
        const checked = o.value === value;
        return (
          <button
            key={o.value}
            type="button"
            role="radio"
            id={`${idBase}-${o.value}`}
            class="kit-seg-opt"
            aria-checked={checked}
            aria-disabled={o.disabled || undefined}
            tabIndex={checked ? 0 : -1}
            disabled={o.disabled}
            onClick={() => !o.disabled && onChange(o.value)}
          >
            {o.label}
          </button>
        );
      })}
    </div>
  );
}
