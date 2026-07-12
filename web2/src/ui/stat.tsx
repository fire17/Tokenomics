// StatInstrument — the readout treatment (FRONTEND-V2-DESIGN.md §3: "the numbers
// ARE the personality"). A big tabular-numeric value with a label, an optional
// signed delta (colored by whether the move is good), an optional sparkline slot,
// and an optional explain slot (drop a <ProvenancePopover/> here for any figure
// that claims a number). NOT a boxed KPI tile — a hairline instrument. Value is
// pre-formatted by the caller (through the reused Intl.* seam). CSS: 'chart' chunk.
import type { VNode } from 'preact';
import { useKitCss } from './kitcss.js';
import { Sparkline } from './chart.js';

export interface StatDelta { label: string; dir: 'up' | 'down' | 'flat'; good?: boolean; }
export interface StatInstrumentProps {
  label: string;
  value: string;
  caption?: string;
  delta?: StatDelta;
  spark?: number[];
  sparkColor?: string;
  sparkLabel?: string;
  /** Drop a ProvenancePopover trigger here — the explain-this-number surface. */
  explain?: VNode;
}

export function StatInstrument({ label, value, caption, delta, spark, sparkColor, sparkLabel, explain }: StatInstrumentProps) {
  useKitCss('chart');
  const arrow = delta ? (delta.dir === 'up' ? '▲' : delta.dir === 'down' ? '▼' : '→') : '';
  const tone = delta ? (delta.good === undefined ? 'neutral' : delta.good ? 'good' : 'bad') : '';
  return (
    <div class="kit-stat">
      <div class="kit-stat-head">
        <span class="kit-stat-label">{label}</span>
        {explain ?? null}
      </div>
      <div class="kit-stat-row">
        <span class="kit-stat-value readout">{value}</span>
        {delta ? (
          <span class={`kit-stat-delta tone-${tone}`}>
            <span aria-hidden="true">{arrow}</span> {delta.label}
          </span>
        ) : null}
      </div>
      {spark ? <div class="kit-stat-spark"><Sparkline data={spark} width={120} height={30} color={sparkColor ?? 'var(--accent)'} area ariaLabel={sparkLabel ?? label} /></div> : null}
      {caption ? <span class="kit-stat-cap">{caption}</span> : null}
    </div>
  );
}
