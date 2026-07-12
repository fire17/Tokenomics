// Kit CSS loader (FRONTEND-V2-DESIGN.md §5-W1, board #6). Every ui-kit primitive
// keeps its styling in a lazy CSS chunk that loads only when a component from that
// group first mounts — so the whole kit stays OFF every hub's first paint, exactly
// like the per-route hub CSS (ui/cssloader.ts). This reuses that same generic
// injector (loadRouteCss(key) → dist/<key>.css); the kit only adds its chunk keys.
//
// Chunk groups (mirrored by the esbuild entries in cmd/tokenomicsd/web2.go):
//   'table'    — Table
//   'chart'    — LineSeries, Sparkline, StackedBars, Pareto, axes, StatInstrument
//   'overlay'  — CommandPalette, Drawer, Toast, NotificationCenter, ProvenancePopover
//   'controls' — Tabs, Combobox, DatePicker/RangePicker, EmptyState
import { useMemo } from 'preact/hooks';
import { loadRouteCss } from './cssloader.js';

export type KitCss = 'table' | 'chart' | 'overlay' | 'controls';

/** Ensure this primitive's CSS chunk is present (once, on first mount). The
 *  injector dedupes, so calling this from every instance is free after the first;
 *  useMemo keeps it to one call per mounted component. */
export function useKitCss(group: KitCss): void {
  useMemo(() => void loadRouteCss(group), [group]);
}
