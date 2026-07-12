// The time-machine scrubber (FRONTEND-V2-DESIGN.md §2.2 — the hub's signature).
// A dual-handle range over the timeline: drag a handle (pointer) or arrow-key a
// focused handle (keyboard) to set the [start,end] window; every Spend panel and
// the chrome bar-spine replay that window. Two role="slider" handles with full
// aria value semantics — keyboard-complete, screen-reader legible.
import { useRef } from 'preact/hooks';
import { t } from '../i18n.js';

export function TimeMachine({
  i0,
  i1,
  labels,
  onChange,
}: {
  i0: number;
  i1: number;
  labels: string[];
  onChange: (a: number, b: number) => void;
}) {
  const n = labels.length;
  const trackRef = useRef<HTMLDivElement>(null);
  const dragging = useRef<null | 'start' | 'end'>(null);
  const pct = (i: number) => (n <= 1 ? 0 : (i / (n - 1)) * 100);

  const idxFromX = (clientX: number): number => {
    const el = trackRef.current;
    if (!el) return 0;
    const r = el.getBoundingClientRect();
    const f = (clientX - r.left) / r.width;
    return Math.max(0, Math.min(n - 1, Math.round(f * (n - 1))));
  };

  const down = (which: 'start' | 'end') => (e: PointerEvent) => {
    (e.target as Element).setPointerCapture?.(e.pointerId);
    dragging.current = which;
  };
  const move = (e: PointerEvent) => {
    if (!dragging.current) return;
    const idx = idxFromX(e.clientX);
    if (dragging.current === 'start') onChange(Math.min(idx, i1), i1);
    else onChange(i0, Math.max(idx, i0));
  };
  const up = (e: PointerEvent) => {
    dragging.current = null;
    (e.target as Element).releasePointerCapture?.(e.pointerId);
  };

  const key = (which: 'start' | 'end') => (e: KeyboardEvent) => {
    const step = e.shiftKey ? 7 : 1;
    if (e.key === 'Home') {
      e.preventDefault();
      which === 'start' ? onChange(0, i1) : onChange(i0, i0);
      return;
    }
    if (e.key === 'End') {
      e.preventDefault();
      which === 'start' ? onChange(i1, i1) : onChange(i0, n - 1);
      return;
    }
    const d = e.key === 'ArrowLeft' ? -step : e.key === 'ArrowRight' ? step : 0;
    if (d === 0) return;
    e.preventDefault();
    if (which === 'start') onChange(Math.max(0, Math.min(i0 + d, i1)), i1);
    else onChange(i0, Math.min(n - 1, Math.max(i1 + d, i0)));
  };

  const handle = (which: 'start' | 'end', at: number) => (
    <button
      type="button"
      class="tm-handle"
      style={{ insetInlineStart: `${pct(at)}%` }}
      role="slider"
      aria-label={which === 'start' ? t('spend.tm.start') : t('spend.tm.end')}
      aria-valuemin={0}
      aria-valuemax={n - 1}
      aria-valuenow={at}
      aria-valuetext={labels[at]}
      onPointerDown={down(which)}
      onPointerMove={move}
      onPointerUp={up}
      onKeyDown={key(which)}
    />
  );

  return (
    <div class="tm">
      <div class="tm-track" ref={trackRef}>
        <div class="tm-rail" />
        <div class="tm-fill" style={{ insetInlineStart: `${pct(i0)}%`, inlineSize: `${pct(i1) - pct(i0)}%` }} />
        {handle('start', i0)}
        {handle('end', i1)}
      </div>
      <div class="tm-labels">
        <span>{labels[0]}</span>
        <span>{labels[n - 1]}</span>
      </div>
    </div>
  );
}
