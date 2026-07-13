// Chart primitives — hand-rolled SVG, zero libraries, CSP-clean (no external
// anything). Every chart is role="img" with a one-line aria summary PLUS a
// visually-hidden data table (the text alternative — SR users get the numbers, not
// just "chart"). Colors come only from tokens (the section ramp for data, hairline
// for structure). CSS in the lazy 'chart' chunk. (FRONTEND-V2-DESIGN.md §3/§5-W1.)
import type { ComponentChildren } from 'preact';
import { useRef, useState } from 'preact/hooks';
import { useKitCss } from './kitcss.js';
import { t } from '../i18n.js';

// ---- scale + tick helpers --------------------------------------------------

/** Linear map from [d0,d1] (data) onto [r0,r1] (pixels). */
const scale = (v: number, d0: number, d1: number, r0: number, r1: number): number =>
  d1 === d0 ? r0 : r0 + ((v - d0) / (d1 - d0)) * (r1 - r0);

/** "Nice" round tick values spanning [min,max] with ~count steps. */
export function niceTicks(min: number, max: number, count = 4): number[] {
  if (min === max) return [min];
  const span = max - min;
  const rawStep = span / count;
  const mag = Math.pow(10, Math.floor(Math.log10(rawStep)));
  const norm = rawStep / mag;
  const step = (norm >= 5 ? 5 : norm >= 2 ? 2 : 1) * mag;
  const start = Math.ceil(min / step) * step;
  const out: number[] = [];
  for (let v = start; v <= max + step * 1e-9; v += step) out.push(Math.round(v / step) * step);
  return out;
}

const sec = (i: number): string => `var(--sec-${(i % 6) + 1})`;

// ---- shared frame ----------------------------------------------------------

interface FrameProps {
  ariaLabel: string;
  /** The visually-hidden data table rows: [rowHeader, ...cells]. */
  tableHead?: string[];
  tableRows?: string[][];
  children: ComponentChildren;
  class?: string;
}

/** role="img" figure + its text-alternative table, and a relative box for HTML
 *  tooltips to sit over the SVG. */
function ChartFrame({ ariaLabel, tableHead, tableRows, children, class: cls }: FrameProps) {
  return (
    <figure class={`kit-chart ${cls ?? ''}`} role="img" aria-label={ariaLabel} style={{ margin: 0 }}>
      {children}
      {tableRows && tableRows.length ? (
        <table class="kit-sr-only">
          {tableHead ? (
            <thead><tr>{tableHead.map((h, i) => <th key={i}>{h}</th>)}</tr></thead>
          ) : null}
          <tbody>{tableRows.map((r, i) => <tr key={i}>{r.map((c, j) => (j === 0 ? <th key={j} scope="row">{c}</th> : <td key={j}>{c}</td>))}</tr>)}</tbody>
        </table>
      ) : null}
    </figure>
  );
}

// ---- Sparkline -------------------------------------------------------------

export interface SparklineProps {
  data: number[];
  width?: number;
  height?: number;
  /** A token color; defaults to the accent. */
  color?: string;
  /** Fill the area under the line. */
  area?: boolean;
  ariaLabel: string;
}

/** A tiny inline trend line — no axes, no ticks. Scales to its box; the stroke
 *  stays 1.5px at any width (non-scaling-stroke). */
export function Sparkline({ data, width = 96, height = 28, color = 'var(--accent)', area, ariaLabel }: SparklineProps) {
  useKitCss('chart');
  if (!data.length) return <span class="kit-spark-empty" role="img" aria-label={ariaLabel} />;
  const min = Math.min(...data), max = Math.max(...data);
  const pad = 2;
  const x = (i: number) => scale(i, 0, data.length - 1, pad, width - pad);
  const y = (v: number) => scale(v, min, max, height - pad, pad);
  const line = data.map((v, i) => `${i ? 'L' : 'M'}${x(i).toFixed(1)} ${y(v).toFixed(1)}`).join(' ');
  const fill = area ? `${line} L${x(data.length - 1).toFixed(1)} ${height - pad} L${x(0).toFixed(1)} ${height - pad} Z` : '';
  // One sample is a POINT, not a line: a single-vertex path renders as nothing at all.
  if (data.length === 1) {
    return (
      <svg class="kit-spark" width={width} height={height} viewBox={`0 0 ${width} ${height}`}
        role="img" aria-label={ariaLabel}>
        <circle cx={width / 2} cy={height / 2} r="3" fill={color} />
      </svg>
    );
  }
  return (
    <svg class="kit-spark" width={width} height={height} viewBox={`0 0 ${width} ${height}`}
      preserveAspectRatio="none" role="img" aria-label={ariaLabel}>
      {area ? <path d={fill} fill={color} opacity={0.14} /> : null}
      <path d={line} fill="none" stroke={color} stroke-width="1.5" vector-effect="non-scaling-stroke"
        stroke-linejoin="round" stroke-linecap="round" />
    </svg>
  );
}

// ---- axes (used by LineSeries / StackedBars / Pareto) ----------------------

interface Geom { w: number; h: number; pl: number; pr: number; pt: number; pb: number; }
const plot = (g: Geom) => ({ x0: g.pl, x1: g.w - g.pr, y0: g.h - g.pb, y1: g.pt });

function YAxis({ g, min, max, fmt, ticks }: { g: Geom; min: number; max: number; fmt: (v: number) => string; ticks?: number[] }) {
  const p = plot(g);
  const vals = ticks ?? niceTicks(min, max, 4);
  return (
    <g class="kit-axis" aria-hidden="true">
      {vals.map((v) => {
        const y = scale(v, min, max, p.y0, p.y1);
        return (
          <g key={v}>
            <line x1={p.x0} x2={p.x1} y1={y} y2={y} class="kit-grid" />
            <text x={p.x0 - 6} y={y} class="kit-tick" text-anchor="end" dominant-baseline="middle">{fmt(v)}</text>
          </g>
        );
      })}
    </g>
  );
}

/** Thin an axis to at most ~8 ticks so labels never collide, and NEVER force the
 *  last tick when the stride already put one right next to it (that collision was
 *  the unreadable overlap at the right edge of every windowed chart).
 *
 *  Shared by BOTH axis renderers on purpose: StackedBars used to label every
 *  group, so a 30-day window printed 30 dates into an unreadable smear while the
 *  LineChart beside it strided correctly. One rule, one place — the two axes
 *  cannot drift apart again. */
export function tickVisible(n: number): (i: number) => boolean {
  const stepN = Math.max(1, Math.ceil(n / 8));
  const last = n - 1;
  const lastStrided = last - (last % stepN);
  const showLast = last - lastStrided >= Math.ceil(stepN / 2);
  return (i: number) => i % stepN === 0 || (i === last && showLast);
}

function XLabels({ g, labels }: { g: Geom; labels: string[] }) {
  const p = plot(g);
  const visible = tickVisible(labels.length);
  return (
    <g class="kit-axis" aria-hidden="true">
      {labels.map((lab, i) => {
        if (!visible(i)) return null;
        const x = scale(i, 0, Math.max(1, labels.length - 1), p.x0, p.x1);
        return <text key={i} x={x} y={p.y0 + 16} class="kit-tick" text-anchor="middle">{lab}</text>;
      })}
    </g>
  );
}

// ---- shared HTML tooltip ---------------------------------------------------

interface Tip { x: number; y: number; node: ComponentChildren; }

function useTip() {
  const [tip, setTip] = useState<Tip | null>(null);
  return { tip, setTip };
}

function TipLayer({ tip }: { tip: Tip | null }) {
  if (!tip) return null;
  return (
    <div class="kit-tip" role="status" style={{ insetInlineStart: `${tip.x}px`, insetBlockStart: `${tip.y}px` }}>
      {tip.node}
    </div>
  );
}

// ---- LineSeries (with confidence band) -------------------------------------

export interface LineSeries {
  label: string;
  color?: string;
  values: number[];
  /** optional [lo,hi] band per index */
  band?: [number, number][];
  /** Per-index NOT-MEASURED mark. A true at i means index i is a placeholder the
   *  producer padded in (e.g. the engine zero-fills a daily series to keep the
   *  window stable) — NOT a measured zero. The line BREAKS there and the slot gets
   *  a hollow ring on the baseline, because drawing a padded day as a point on the
   *  curve asserts a measurement nobody took. Absent ⇒ every value is measured. */
  gaps?: boolean[];
}
export interface LineChartProps {
  series: LineSeries[];
  xLabels: string[];
  height?: number;
  fmtY?: (v: number) => string;
  fmtTipX?: (i: number) => string;
  ariaLabel: string;
}

export function LineChart({ series, xLabels, height = 220, fmtY = (v) => String(Math.round(v)), fmtTipX, ariaLabel }: LineChartProps) {
  useKitCss('chart');
  // A line needs two points to BE a line. With one bucket the old render drew axes
  // around an empty plot — which reads as "broken", not as "we only have one sample".
  // Draw the sample as a dot and say so (honesty creed: never imply data we lack).
  const sparse = xLabels.length < 2;
  const svgRef = useRef<SVGSVGElement>(null);
  const { tip, setTip } = useTip();
  const W = 640;
  const g: Geom = { w: W, h: height, pl: 48, pr: 12, pt: 12, pb: 24 };
  const p = plot(g);
  const n = Math.max(1, xLabels.length - 1);
  const allVals = series.flatMap((s) => [...s.values, ...(s.band ? s.band.flatMap(([lo, hi]) => [lo, hi]) : [])]);
  const min = Math.min(0, ...allVals), max = Math.max(...allVals, 1);
  const X = (i: number) => scale(i, 0, n, p.x0, p.x1);
  const Y = (v: number) => scale(v, min, max, p.y0, p.y1);

  function onMove(e: PointerEvent) {
    const svg = svgRef.current; if (!svg) return;
    const r = svg.getBoundingClientRect();
    const rel = (e.clientX - r.left) / r.width * W; // into viewBox units
    const i = Math.round(scale(rel, p.x0, p.x1, 0, n));
    const idx = Math.max(0, Math.min(xLabels.length - 1, i));
    const px = (X(idx) / W) * r.width;
    setTip({
      x: px, y: 8,
      node: (
        <>
          <div class="kit-tip-head">{fmtTipX ? fmtTipX(idx) : xLabels[idx]}</div>
          {series.map((s, si) => (
            <div key={si} class="kit-tip-row">
              <span class="kit-swatch" style={{ background: s.color ?? sec(si) }} />
              <span class="kit-tip-label">{s.label}</span>
              <span class="kit-tip-val readout">{s.gaps?.[idx] ? t('kit.chart.padded') : fmtY(s.values[idx])}</span>
            </div>
          ))}
        </>
      ),
    });
  }

  return (
    <ChartFrame
      ariaLabel={ariaLabel}
      tableHead={['', ...series.map((s) => s.label)]}
      tableRows={xLabels.map((lab, i) => [lab, ...series.map((s) => (s.gaps?.[i] ? t('kit.chart.padded') : fmtY(s.values[i])))])}
    >
      <div class="kit-chart-box" onPointerLeave={() => setTip(null)}>
        <svg ref={svgRef} class="kit-svg" viewBox={`0 0 ${W} ${height}`} width="100%" height={height}
          preserveAspectRatio="none" onPointerMove={onMove} aria-hidden="true">
          <YAxis g={g} min={min} max={max} fmt={fmtY} />
          <XLabels g={g} labels={xLabels} />
          {series.map((s, si) => {
            const c = s.color ?? sec(si);
            const band = s.band && s.band.length === s.values.length
              ? `${s.band.map(([lo], i) => `${i ? 'L' : 'M'}${X(i).toFixed(1)} ${Y(lo).toFixed(1)}`).join(' ')} ` +
                `${s.band.map(([, hi], i) => `L${X(s.band!.length - 1 - i).toFixed(1)} ${Y(s.band![s.band!.length - 1 - i][1]).toFixed(1)}`).join(' ')} Z`
              : '';
            // A padded index BREAKS the path (pen up) instead of contributing a point:
            // an unmeasured day joined into the curve reads as a measured trough.
            const gaps = s.gaps ?? [];
            let pen = false;
            const line = s.values
              .map((v, i) => {
                if (gaps[i]) { pen = false; return ''; }
                const cmd = pen ? 'L' : 'M';
                pen = true;
                return `${cmd}${X(i).toFixed(1)} ${Y(v).toFixed(1)}`;
              })
              .filter(Boolean)
              .join(' ');
            return (
              <g key={si}>
                {band ? <path d={band} fill={c} opacity={0.12} /> : null}
                {sparse ? (
                  s.values.map((v, i) => (gaps[i] ? null : <circle key={i} cx={X(i)} cy={Y(v)} r="4" fill={c} />))
                ) : (
                  <path d={line} fill="none" stroke={c} stroke-width="2" vector-effect="non-scaling-stroke"
                    stroke-linejoin="round" stroke-linecap="round" />
                )}
                {/* the padded slots: a hollow, dashed ring ON the baseline — present in
                    the window, visibly not part of the measured series */}
                {gaps.map((g, i) => (g ? (
                  <circle key={`gap-${i}`} cx={X(i)} cy={Y(0)} r="3.5" fill="none" stroke={c}
                    stroke-width="1.5" stroke-dasharray="2 2" vector-effect="non-scaling-stroke" opacity={0.75} />
                ) : null))}
              </g>
            );
          })}
          {tip ? <line class="kit-cursor" x1={(tip.x / (svgRef.current?.getBoundingClientRect().width ?? W)) * W} x2={(tip.x / (svgRef.current?.getBoundingClientRect().width ?? W)) * W} y1={p.y1} y2={p.y0} /> : null}
        </svg>
        {sparse ? <p class="kit-chart-note" role="status">{t('kit.chart.sparse', { n: xLabels.length })}</p> : null}
        <TipLayer tip={tip} />
      </div>
    </ChartFrame>
  );
}

// ---- StackedBars -----------------------------------------------------------

export interface StackGroup { label: string; segments: { label: string; value: number; color?: string }[]; }
export interface StackedBarsProps { groups: StackGroup[]; height?: number; fmtY?: (v: number) => string; ariaLabel: string; }

export function StackedBars({ groups, height = 220, fmtY = (v) => String(Math.round(v)), ariaLabel }: StackedBarsProps) {
  useKitCss('chart');
  const { tip, setTip } = useTip();
  const W = 640;
  const g: Geom = { w: W, h: height, pl: 48, pr: 12, pt: 12, pb: 24 };
  const p = plot(g);
  const totals = groups.map((gr) => gr.segments.reduce((a, s) => a + s.value, 0));
  const max = Math.max(...totals, 1);
  const bw = (p.x1 - p.x0) / Math.max(1, groups.length);
  const Y = (v: number) => scale(v, 0, max, p.y0, p.y1);
  const segColors = (gr: StackGroup) => gr.segments.map((s, i) => s.color ?? sec(i));
  // Every group used to print its label; a 30-day window smeared 30 dates into an
  // illegible band. Stride them exactly like the LineChart axis. The bars, the
  // tooltip and the sr-only table still carry EVERY group — only the drawn ticks
  // thin out, so no data goes missing (VAL-UI-CHART-TICKS).
  const tickShown = tickVisible(groups.length);

  return (
    <ChartFrame
      ariaLabel={ariaLabel}
      tableHead={['', ...(groups[0]?.segments.map((s) => s.label) ?? [])]}
      tableRows={groups.map((gr) => [gr.label, ...gr.segments.map((s) => fmtY(s.value))])}
    >
      <div class="kit-chart-box" onPointerLeave={() => setTip(null)}>
        <svg class="kit-svg" viewBox={`0 0 ${W} ${height}`} width="100%" height={height} preserveAspectRatio="none" aria-hidden="true">
          <YAxis g={g} min={0} max={max} fmt={fmtY} />
          {groups.map((gr, gi) => {
            const cx = p.x0 + bw * gi + bw * 0.5;
            const w = bw * 0.62;
            const cols = segColors(gr);
            let acc = 0;
            return (
              <g key={gi}>
                {gr.segments.map((s, si) => {
                  const y0 = Y(acc); acc += s.value; const y1 = Y(acc);
                  return (
                    <rect key={si} x={cx - w / 2} y={y1} width={w} height={Math.max(0, y0 - y1)} fill={cols[si]}
                      class="kit-bar-seg"
                      onPointerEnter={() => setTip({ x: ((cx) / W) * (p.x1 - p.x0 + p.pl), y: 8, node: (
                        <><div class="kit-tip-head">{gr.label}</div><div class="kit-tip-row"><span class="kit-swatch" style={{ background: cols[si] }} /><span class="kit-tip-label">{s.label}</span><span class="kit-tip-val readout">{fmtY(s.value)}</span></div></>
                      ) })} />
                  );
                })}
                {tickShown(gi) && (
                  <text x={cx} y={p.y0 + 16} class="kit-tick" text-anchor="middle" aria-hidden="true">{gr.label}</text>
                )}
              </g>
            );
          })}
        </svg>
        <TipLayer tip={tip} />
      </div>
    </ChartFrame>
  );
}

// ---- Pareto (sorted bars + cumulative %) -----------------------------------

export interface ParetoItem { label: string; value: number; }
export interface ParetoProps { items: ParetoItem[]; height?: number; fmtY?: (v: number) => string; ariaLabel: string; }

export function Pareto({ items, height = 220, fmtY = (v) => String(Math.round(v)), ariaLabel }: ParetoProps) {
  useKitCss('chart');
  const { tip, setTip } = useTip();
  const sorted = [...items].sort((a, b) => b.value - a.value);
  const total = sorted.reduce((a, s) => a + s.value, 0) || 1;
  let run = 0;
  const cum = sorted.map((s) => (run += s.value) / total); // 0..1 cumulative share
  const W = 640;
  const g: Geom = { w: W, h: height, pl: 48, pr: 40, pt: 12, pb: 24 };
  const p = plot(g);
  const max = Math.max(...sorted.map((s) => s.value), 1);
  const bw = (p.x1 - p.x0) / Math.max(1, sorted.length);
  const Y = (v: number) => scale(v, 0, max, p.y0, p.y1);
  const Yc = (f: number) => scale(f, 0, 1, p.y0, p.y1);
  const cx = (i: number) => p.x0 + bw * i + bw * 0.5;
  const cumLine = cum.map((f, i) => `${i ? 'L' : 'M'}${cx(i).toFixed(1)} ${Yc(f).toFixed(1)}`).join(' ');

  return (
    <ChartFrame
      ariaLabel={ariaLabel}
      tableHead={['', 'value', 'cumulative %']}
      tableRows={sorted.map((s, i) => [s.label, fmtY(s.value), `${Math.round(cum[i] * 100)}%`])}
    >
      <div class="kit-chart-box" onPointerLeave={() => setTip(null)}>
        <svg class="kit-svg" viewBox={`0 0 ${W} ${height}`} width="100%" height={height} preserveAspectRatio="none" aria-hidden="true">
          <YAxis g={g} min={0} max={max} fmt={fmtY} />
          <line class="kit-ref" x1={p.x0} x2={p.x1} y1={Yc(0.8)} y2={Yc(0.8)} />
          {sorted.map((s, i) => {
            const w = bw * 0.62;
            return (
              <rect key={i} x={cx(i) - w / 2} y={Y(s.value)} width={w} height={Math.max(0, p.y0 - Y(s.value))} fill={sec(i)}
                class="kit-bar-seg"
                onPointerEnter={() => setTip({ x: (cx(i) / W) * (p.x1 - p.x0 + p.pl), y: 8, node: (
                  <><div class="kit-tip-head">{s.label}</div><div class="kit-tip-row"><span class="kit-tip-label">value</span><span class="kit-tip-val readout">{fmtY(s.value)}</span></div><div class="kit-tip-row"><span class="kit-tip-label">cumulative</span><span class="kit-tip-val readout">{Math.round(cum[i] * 100)}%</span></div></>
                ) })} />
            );
          })}
          <path d={cumLine} fill="none" class="kit-cum" vector-effect="non-scaling-stroke" />
          {cum.map((f, i) => <circle key={i} cx={cx(i)} cy={Yc(f)} r={2.5} class="kit-cum-dot" />)}
        </svg>
        <TipLayer tip={tip} />
      </div>
    </ChartFrame>
  );
}
