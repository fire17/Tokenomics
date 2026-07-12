// ProvenancePopover — the "explain this number" surface (FRONTEND-V2-DESIGN.md §4,
// the enterprise trust weapon). A small trigger next to any claimed figure opens a
// popover with the formula, its inputs, the proven/realistic/optimistic band, a
// verified-vs-assumed mark, and an evidence-link slot. Non-modal: toggles on click,
// closes on Esc or outside-click, focus returns to the trigger. CSS: 'overlay' chunk.
import type { VNode } from 'preact';
import { useState, useRef, useEffect } from 'preact/hooks';
import { useKitCss } from './kitcss.js';
import { t } from '../i18n.js';

// Mirrors econ/model.ts Provenance — the honesty mark on a figure.
export type Provenance = 'measured' | 'assumed' | 'vendor-claimed';

export interface ProvenancePopoverProps {
  /** What the number is (heading). */
  label: string;
  /** The number as shown (echoed in the popover header). */
  value?: string;
  formula?: string;
  inputs?: { label: string; value: string }[];
  /** Pre-formatted band strings (kit stays presentational). */
  band?: { proven: string; realistic: string; optimistic: string };
  provenance: Provenance;
  /** Evidence link/artifact slot (e.g. an <a> to an audit row). */
  evidence?: VNode;
  idBase?: string;
}

const PROV_TONE: Record<Provenance, string> = { measured: 'good', assumed: 'warn', 'vendor-claimed': 'info' };

export function ProvenancePopover({ label, value, formula, inputs, band, provenance, evidence, idBase = 'prov' }: ProvenancePopoverProps) {
  useKitCss('overlay');
  const [open, setOpen] = useState(false);
  const wrap = useRef<HTMLSpanElement>(null);
  const panelId = `${idBase}-${label.replace(/\W+/g, '-').toLowerCase()}`;

  useEffect(() => {
    if (!open) return;
    function onDoc(e: MouseEvent) { if (wrap.current && !wrap.current.contains(e.target as Node)) setOpen(false); }
    function onKey(e: KeyboardEvent) { if (e.key === 'Escape') { setOpen(false); (wrap.current?.querySelector('button') as HTMLButtonElement | null)?.focus(); } }
    document.addEventListener('mousedown', onDoc);
    document.addEventListener('keydown', onKey);
    return () => { document.removeEventListener('mousedown', onDoc); document.removeEventListener('keydown', onKey); };
  }, [open]);

  return (
    <span class="kit-prov" ref={wrap}>
      <button type="button" class="kit-prov-trigger" aria-expanded={open} aria-controls={panelId}
        aria-label={t('kit.prov.explain', { label })} onClick={() => setOpen((o) => !o)}>
        <span aria-hidden="true">ⓘ</span>
      </button>
      {open ? (
        <div id={panelId} class="kit-prov-panel" role="dialog" aria-label={t('kit.prov.explain', { label })}>
          <header class="kit-prov-head">
            <span class="kit-prov-label">{label}</span>
            {value ? <span class="kit-prov-value readout">{value}</span> : null}
            <span class={`kit-prov-mark tone-${PROV_TONE[provenance]}`}>{t(`kit.prov.${provenance}`)}</span>
          </header>
          {formula ? <div class="kit-prov-formula mono">{formula}</div> : null}
          {inputs?.length ? (
            <dl class="kit-prov-inputs">
              {inputs.map((r, i) => (<div key={i} class="kit-prov-input"><dt>{r.label}</dt><dd class="readout mono">{r.value}</dd></div>))}
            </dl>
          ) : null}
          {band ? (
            <div class="kit-prov-band" aria-label={t('kit.prov.band')}>
              <span class="kit-prov-band-cell"><span class="kit-prov-band-k">{t('claim.proven')}</span><span class="readout">{band.proven}</span></span>
              <span class="kit-prov-band-cell"><span class="kit-prov-band-k">{t('claim.realistic')}</span><span class="readout">{band.realistic}</span></span>
              <span class="kit-prov-band-cell"><span class="kit-prov-band-k">{t('claim.optimistic')}</span><span class="readout">{band.optimistic}</span></span>
            </div>
          ) : null}
          {evidence ? <div class="kit-prov-evidence">{evidence}</div> : null}
        </div>
      ) : null}
    </span>
  );
}
