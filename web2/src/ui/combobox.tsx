// Combobox — an accessible, filterable single-select (segment pickers, model
// pickers, tag pickers). WAI-ARIA combobox+listbox: type to filter, Arrow/Home/End
// nav, Enter selects, Esc closes, aria-activedescendant tracks the highlighted
// option. Closes on outside-click; focus stays on the input. CSS: 'controls' chunk.
import { useState, useRef, useEffect, useMemo } from 'preact/hooks';
import { useKitCss } from './kitcss.js';
import { t } from '../i18n.js';

export interface Option { value: string; label: string; }
export interface ComboboxProps {
  options: Option[];
  value: string | null;
  onChange: (value: string) => void;
  label: string;
  placeholder?: string;
  idBase?: string;
}

export function Combobox({ options, value, onChange, label, placeholder, idBase = 'combo' }: ComboboxProps) {
  useKitCss('controls');
  const selected = options.find((o) => o.value === value) ?? null;
  const [open, setOpen] = useState(false);
  const [q, setQ] = useState('');
  const [active, setActive] = useState(0);
  const wrap = useRef<HTMLDivElement>(null);

  const results = useMemo(() => {
    if (!q.trim()) return options;
    const s = q.toLowerCase();
    return options.filter((o) => o.label.toLowerCase().includes(s));
  }, [options, q]);

  useEffect(() => {
    if (!open) return;
    function onDoc(e: MouseEvent) { if (wrap.current && !wrap.current.contains(e.target as Node)) setOpen(false); }
    document.addEventListener('mousedown', onDoc);
    return () => document.removeEventListener('mousedown', onDoc);
  }, [open]);

  const pick = (o?: Option) => { if (o) { onChange(o.value); setQ(''); setOpen(false); } };

  function onKey(e: KeyboardEvent) {
    if (e.key === 'ArrowDown') { e.preventDefault(); if (!open) setOpen(true); else setActive((i) => Math.min(results.length - 1, i + 1)); }
    else if (e.key === 'ArrowUp') { e.preventDefault(); setActive((i) => Math.max(0, i - 1)); }
    else if (e.key === 'Home') { if (open) { e.preventDefault(); setActive(0); } }
    else if (e.key === 'End') { if (open) { e.preventDefault(); setActive(results.length - 1); } }
    else if (e.key === 'Enter') { if (open) { e.preventDefault(); pick(results[active]); } }
    else if (e.key === 'Escape') { if (open) { e.preventDefault(); setOpen(false); } }
  }

  const listId = `${idBase}-list`;
  return (
    <div class="kit-combo" ref={wrap}>
      <label class="kit-sr-only" for={`${idBase}-input`}>{label}</label>
      <div class="kit-combo-field">
        <input
          id={`${idBase}-input`}
          type="text"
          class="kit-input"
          role="combobox"
          aria-expanded={open}
          aria-controls={listId}
          aria-autocomplete="list"
          aria-activedescendant={open && results[active] ? `${idBase}-opt-${results[active].value}` : undefined}
          placeholder={selected ? selected.label : (placeholder ?? t('kit.combo.placeholder'))}
          value={open ? q : (selected?.label ?? '')}
          onFocus={() => setOpen(true)}
          onInput={(e) => { setQ((e.target as HTMLInputElement).value); setActive(0); setOpen(true); }}
          onKeyDown={onKey}
        />
        <button type="button" class="kit-combo-toggle" tabIndex={-1} aria-hidden="true" onClick={() => setOpen((o) => !o)}>▾</button>
      </div>
      {open ? (
        <ul id={listId} class="kit-combo-list" role="listbox" aria-label={label}>
          {results.length === 0 ? (
            <li class="kit-combo-empty" role="status">{t('kit.combo.none')}</li>
          ) : results.map((o, i) => (
            <li
              key={o.value}
              id={`${idBase}-opt-${o.value}`}
              role="option"
              aria-selected={o.value === value}
              class={`kit-combo-item ${i === active ? 'is-active' : ''}`}
              onPointerMove={() => setActive(i)}
              onClick={() => pick(o)}
            >
              {o.label}
            </li>
          ))}
        </ul>
      ) : null}
    </div>
  );
}
