// CommandPalette (⌘K) — fuzzy search over a pluggable provider registry. Hubs
// register their commands on mount (registerCommands returns a disposer); the
// palette is a single app-wide surface that opens on ⌘K / Ctrl-K. Combobox a11y:
// role=combobox input + role=listbox + aria-activedescendant, arrow-nav, Enter runs,
// Esc closes (focus-trapped, focus restored). CSS in the lazy 'overlay' chunk.
import { signal } from '@preact/signals';
import { useState, useEffect, useMemo } from 'preact/hooks';
import { useFocusTrap } from './trap.js';
import { useKitCss } from './kitcss.js';
import { t } from '../i18n.js';

export interface Command {
  id: string;
  label: string;
  /** A short group label (e.g. "Devices", "Actions", "Docs"). */
  kind: string;
  action: () => void;
  /** Extra searchable text not shown (aliases, ids). */
  keywords?: string;
  /** A trailing hint (shortcut, context). */
  hint?: string;
}

// The registry: providers push/remove their commands here. A signal so the open
// palette re-renders as hubs mount and unmount.
const registry = signal<Command[]>([]);
export const paletteOpen = signal(false);

/** Register a batch of commands; returns a disposer to remove them (call from a
 *  hub's useEffect cleanup so a hub's commands vanish when you leave it). */
export function registerCommands(cmds: Command[]): () => void {
  registry.value = [...registry.value, ...cmds];
  return () => {
    const ids = new Set(cmds.map((c) => c.id));
    registry.value = registry.value.filter((c) => !ids.has(c.id));
  };
}

export const openPalette = () => { paletteOpen.value = true; };

/** Subsequence fuzzy score: every query char must appear in order; contiguous and
 *  word-start matches score higher. Returns -1 for no match. */
function fuzzyScore(query: string, text: string): number {
  if (!query) return 0;
  const q = query.toLowerCase(), s = text.toLowerCase();
  let qi = 0, score = 0, prev = -2;
  for (let i = 0; i < s.length && qi < q.length; i++) {
    if (s[i] === q[qi]) {
      score += (i === prev + 1 ? 3 : 1) + (i === 0 || /\W|_/.test(s[i - 1]) ? 2 : 0);
      prev = i; qi++;
    }
  }
  return qi === q.length ? score : -1;
}

export function CommandPalette() {
  useKitCss('overlay');
  const [q, setQ] = useState('');
  const [active, setActive] = useState(0);
  const open = paletteOpen.value;
  const cmds = registry.value;

  // Global ⌘K / Ctrl-K toggles the palette.
  useEffect(() => {
    function onKey(e: KeyboardEvent) {
      if ((e.metaKey || e.ctrlKey) && (e.key === 'k' || e.key === 'K')) {
        e.preventDefault();
        paletteOpen.value = !paletteOpen.value;
      }
    }
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);

  useEffect(() => { if (open) { setQ(''); setActive(0); } }, [open]);

  const results = useMemo(() => {
    const scored = cmds
      .map((c) => ({ c, s: fuzzyScore(q, `${c.label} ${c.kind} ${c.keywords ?? ''}`) }))
      .filter((r) => r.s >= 0)
      .sort((a, b) => b.s - a.s)
      .map((r) => r.c);
    return q ? scored : cmds;
  }, [cmds, q]);

  const close = () => { paletteOpen.value = false; };
  const trap = useFocusTrap<HTMLDivElement>(open, close);
  if (!open) return null;

  const run = (c?: Command) => { if (c) { close(); c.action(); } };

  function onKey(e: KeyboardEvent) {
    if (e.key === 'ArrowDown') { e.preventDefault(); setActive((i) => Math.min(results.length - 1, i + 1)); }
    else if (e.key === 'ArrowUp') { e.preventDefault(); setActive((i) => Math.max(0, i - 1)); }
    else if (e.key === 'Home') { e.preventDefault(); setActive(0); }
    else if (e.key === 'End') { e.preventDefault(); setActive(results.length - 1); }
    else if (e.key === 'Enter') { e.preventDefault(); run(results[active]); }
  }

  return (
    <div class="kit-scrim kit-scrim-top" onClick={close}>
      <div ref={trap} class="kit-palette" role="dialog" aria-modal="true" aria-label={t('kit.palette.title')} onClick={(e) => e.stopPropagation()}>
        <input
          type="text"
          class="kit-palette-input"
          role="combobox"
          aria-expanded="true"
          aria-controls="kit-palette-list"
          aria-activedescendant={results[active] ? `kit-cmd-${results[active].id}` : undefined}
          placeholder={t('kit.palette.placeholder')}
          aria-label={t('kit.palette.title')}
          value={q}
          onInput={(e) => { setQ((e.target as HTMLInputElement).value); setActive(0); }}
          onKeyDown={onKey}
        />
        <ul id="kit-palette-list" class="kit-palette-list" role="listbox" aria-label={t('kit.palette.results')}>
          {results.length === 0 ? (
            <li class="kit-palette-empty" role="status">{t('kit.palette.none')}</li>
          ) : results.map((c, i) => (
            <li
              key={c.id}
              id={`kit-cmd-${c.id}`}
              role="option"
              aria-selected={i === active}
              class={`kit-palette-item ${i === active ? 'is-active' : ''}`}
              onPointerMove={() => setActive(i)}
              onClick={() => run(c)}
            >
              <span class="kit-palette-kind">{c.kind}</span>
              <span class="kit-palette-label">{c.label}</span>
              {c.hint ? <span class="kit-palette-hint mono">{c.hint}</span> : null}
            </li>
          ))}
        </ul>
      </div>
    </div>
  );
}
