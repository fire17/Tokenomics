// DatePicker / RangePicker — real day/time/tz selection, never a raw text field
// (FRONTEND-V2-DESIGN.md §6 "real day/time/tz — no raw text"). A hand-rolled month
// grid (role=grid, arrow/PageUp/PageDown/Home/End keyboard nav, Enter/Space select),
// with optional time (hour/minute selects) and timezone select. Weekday + month
// names come from Intl (CSP-clean, locale-correct). CSS in the lazy 'controls' chunk.
import { useState, useRef, useEffect } from 'preact/hooks';
import { useKitCss } from './kitcss.js';
import { t, fmtDate } from '../i18n.js';

export interface DateTimeValue { date: string; time?: string; tz?: string; }

// ---- date math (ISO 'YYYY-MM-DD', no Date-parse ambiguity) -----------------

const pad = (n: number) => String(n).padStart(2, '0');
const toISO = (y: number, m: number, d: number) => `${y}-${pad(m + 1)}-${pad(d)}`;
function parse(iso?: string | null): { y: number; m: number; d: number } | null {
  if (!iso) return null;
  const m = /^(\d{4})-(\d{2})-(\d{2})/.exec(iso);
  return m ? { y: +m[1], m: +m[2] - 1, d: +m[3] } : null;
}
const daysIn = (y: number, m: number) => new Date(y, m + 1, 0).getDate();
const firstDow = (y: number, m: number) => new Date(y, m, 1).getDay();
const cmp = (a: string, b: string) => (a < b ? -1 : a > b ? 1 : 0);
const inBounds = (iso: string, min?: string, max?: string) => (!min || iso >= min) && (!max || iso <= max);

const wdFmt = new Intl.DateTimeFormat(undefined, { weekday: 'narrow' });
const moFmt = new Intl.DateTimeFormat(undefined, { month: 'long', year: 'numeric' });
const WEEKDAYS = Array.from({ length: 7 }, (_, i) => wdFmt.format(new Date(2023, 0, 1 + i))); // Sun..Sat

// ---- the shared month grid -------------------------------------------------

interface CalendarProps {
  view: { y: number; m: number };
  onView: (v: { y: number; m: number }) => void;
  isSelected: (iso: string) => boolean;
  inRange?: (iso: string) => boolean;
  onPick: (iso: string) => void;
  min?: string; max?: string;
}

function Calendar({ view, onView, isSelected, inRange, onPick, min, max }: CalendarProps) {
  const [focus, setFocus] = useState(() => toISO(view.y, view.m, 1));
  const gridRef = useRef<HTMLDivElement>(null);

  // Keep the roving focus target in DOM sync after arrow moves / month flips.
  useEffect(() => {
    gridRef.current?.querySelector<HTMLButtonElement>(`[data-iso="${focus}"]`)?.focus();
  }, [focus]);

  function shift(days: number) {
    const p = parse(focus)!;
    const d = new Date(p.y, p.m, p.d + days);
    const y = d.getFullYear(), m = d.getMonth();
    setFocus(toISO(y, m, d.getDate()));
    if (y !== view.y || m !== view.m) onView({ y, m });
  }
  function onKey(e: KeyboardEvent) {
    switch (e.key) {
      case 'ArrowRight': e.preventDefault(); shift(1); break;
      case 'ArrowLeft': e.preventDefault(); shift(-1); break;
      case 'ArrowDown': e.preventDefault(); shift(7); break;
      case 'ArrowUp': e.preventDefault(); shift(-7); break;
      case 'PageDown': e.preventDefault(); shift(daysIn(view.y, view.m)); break;
      case 'PageUp': e.preventDefault(); shift(-daysIn(view.y, view.m)); break;
      case 'Home': { e.preventDefault(); const p = parse(focus)!; setFocus(toISO(p.y, p.m, 1)); break; }
      case 'End': { e.preventDefault(); const p = parse(focus)!; setFocus(toISO(p.y, p.m, daysIn(p.y, p.m))); break; }
      case 'Enter': case ' ': { e.preventDefault(); if (inBounds(focus, min, max)) onPick(focus); break; }
    }
  }

  const lead = firstDow(view.y, view.m);
  const total = daysIn(view.y, view.m);
  const step = (delta: number) => {
    const d = new Date(view.y, view.m + delta, 1);
    onView({ y: d.getFullYear(), m: d.getMonth() });
  };

  return (
    <div class="kit-cal">
      <div class="kit-cal-head">
        <button type="button" class="kit-icon-btn" aria-label={t('kit.date.prevMonth')} onClick={() => step(-1)}>‹</button>
        <span class="kit-cal-title" aria-live="polite">{moFmt.format(new Date(view.y, view.m, 1))}</span>
        <button type="button" class="kit-icon-btn" aria-label={t('kit.date.nextMonth')} onClick={() => step(1)}>›</button>
      </div>
      <div class="kit-cal-grid" role="grid" aria-label={moFmt.format(new Date(view.y, view.m, 1))} ref={gridRef} onKeyDown={onKey}>
        <div class="kit-cal-row kit-cal-dow" role="row">
          {WEEKDAYS.map((w, i) => <span key={i} role="columnheader" class="kit-cal-dowc" aria-hidden="true">{w}</span>)}
        </div>
        {Array.from({ length: Math.ceil((lead + total) / 7) }).map((_, wi) => (
          <div key={wi} class="kit-cal-row" role="row">
            {Array.from({ length: 7 }).map((__, di) => {
              const dayNum = wi * 7 + di - lead + 1;
              if (dayNum < 1 || dayNum > total) return <span key={di} class="kit-cal-cell is-empty" role="gridcell" aria-hidden="true" />;
              const iso = toISO(view.y, view.m, dayNum);
              const disabled = !inBounds(iso, min, max);
              const sel = isSelected(iso);
              return (
                <span key={di} role="gridcell" class="kit-cal-cell">
                  <button
                    type="button"
                    data-iso={iso}
                    class={`kit-cal-day ${sel ? 'is-selected' : ''} ${inRange?.(iso) ? 'in-range' : ''}`}
                    aria-pressed={sel}
                    aria-label={fmtDate(iso)}
                    disabled={disabled}
                    tabIndex={iso === focus ? 0 : -1}
                    onClick={() => onPick(iso)}
                    onFocus={() => setFocus(iso)}
                  >{dayNum}</button>
                </span>
              );
            })}
          </div>
        ))}
      </div>
    </div>
  );
}

// ---- time + tz sub-controls ------------------------------------------------

function TimeTz({ time, tz, timezones, onTime, onTz }: { time?: string; tz?: string; timezones?: string[]; onTime: (v: string) => void; onTz: (v: string) => void; }) {
  const [hh, mm] = (time ?? '00:00').split(':');
  const zones = timezones ?? [Intl.DateTimeFormat().resolvedOptions().timeZone, 'UTC'];
  return (
    <div class="kit-date-timetz">
      {time !== undefined ? (
        <span class="kit-date-time">
          <label class="kit-sr-only" for="kit-hh">{t('kit.date.hour')}</label>
          <select id="kit-hh" class="kit-select" value={hh} onChange={(e) => onTime(`${(e.target as HTMLSelectElement).value}:${mm}`)}>
            {Array.from({ length: 24 }, (_, i) => pad(i)).map((h) => <option key={h} value={h}>{h}</option>)}
          </select>
          <span aria-hidden="true">:</span>
          <label class="kit-sr-only" for="kit-mm">{t('kit.date.minute')}</label>
          <select id="kit-mm" class="kit-select" value={mm} onChange={(e) => onTime(`${hh}:${(e.target as HTMLSelectElement).value}`)}>
            {Array.from({ length: 12 }, (_, i) => pad(i * 5)).map((m) => <option key={m} value={m}>{m}</option>)}
          </select>
        </span>
      ) : null}
      {tz !== undefined ? (
        <span class="kit-date-tz">
          <label class="kit-sr-only" for="kit-tz">{t('kit.date.tz')}</label>
          <select id="kit-tz" class="kit-select" value={tz} onChange={(e) => onTz((e.target as HTMLSelectElement).value)}>
            {zones.map((z) => <option key={z} value={z}>{z}</option>)}
          </select>
        </span>
      ) : null}
    </div>
  );
}

// ---- DatePicker (single, optional time + tz) -------------------------------

export interface DatePickerProps {
  value: DateTimeValue | null;
  onChange: (v: DateTimeValue) => void;
  label: string;
  min?: string; max?: string;
  withTime?: boolean;
  withTz?: boolean;
  timezones?: string[];
}

export function DatePicker({ value, onChange, label, min, max, withTime, withTz, timezones }: DatePickerProps) {
  useKitCss('controls');
  const [open, setOpen] = useState(false);
  const wrap = useRef<HTMLDivElement>(null);
  const sel = value?.date ?? null;
  const p = parse(sel) ?? (() => { const n = new Date(); return { y: n.getFullYear(), m: n.getMonth(), d: n.getDate() }; })();
  const [view, setView] = useState({ y: p.y, m: p.m });

  useEffect(() => {
    if (!open) return;
    function onDoc(e: MouseEvent) { if (wrap.current && !wrap.current.contains(e.target as Node)) setOpen(false); }
    function onKey(e: KeyboardEvent) { if (e.key === 'Escape') setOpen(false); }
    document.addEventListener('mousedown', onDoc); document.addEventListener('keydown', onKey);
    return () => { document.removeEventListener('mousedown', onDoc); document.removeEventListener('keydown', onKey); };
  }, [open]);

  const summary = sel
    ? `${fmtDate(sel)}${value?.time ? ` · ${value.time}` : ''}${value?.tz ? ` · ${value.tz}` : ''}`
    : t('kit.date.pick');

  const patch = (d: Partial<DateTimeValue>) => onChange({
    date: d.date ?? value?.date ?? '',
    time: withTime ? (d.time ?? value?.time ?? '00:00') : undefined,
    tz: withTz ? (d.tz ?? value?.tz ?? (timezones?.[0] ?? Intl.DateTimeFormat().resolvedOptions().timeZone)) : undefined,
  });

  return (
    <div class="kit-date" ref={wrap}>
      <button type="button" class="kit-date-trigger" aria-haspopup="dialog" aria-expanded={open} onClick={() => setOpen((o) => !o)}>
        <span class="kit-sr-only">{label}</span>
        <span aria-hidden="true">🗓</span> <span class="kit-date-summary">{summary}</span>
      </button>
      {open ? (
        <div class="kit-date-pop" role="dialog" aria-label={label}>
          <Calendar view={view} onView={setView} min={min} max={max}
            isSelected={(iso) => iso === sel}
            onPick={(iso) => { patch({ date: iso }); if (!withTime && !withTz) setOpen(false); }} />
          {(withTime || withTz) ? (
            <TimeTz time={withTime ? (value?.time ?? '00:00') : undefined} tz={withTz ? (value?.tz ?? (timezones?.[0] ?? Intl.DateTimeFormat().resolvedOptions().timeZone)) : undefined}
              timezones={timezones} onTime={(tm) => patch({ time: tm })} onTz={(z) => patch({ tz: z })} />
          ) : null}
        </div>
      ) : null}
    </div>
  );
}

// ---- RangePicker (start → end on one calendar) -----------------------------

export interface DateRange { start: string | null; end: string | null; }
export interface RangePickerProps {
  value: DateRange;
  onChange: (v: DateRange) => void;
  label: string;
  min?: string; max?: string;
}

export function RangePicker({ value, onChange, label, min, max }: RangePickerProps) {
  useKitCss('controls');
  const [open, setOpen] = useState(false);
  const wrap = useRef<HTMLDivElement>(null);
  const anchor = parse(value.start) ?? (() => { const n = new Date(); return { y: n.getFullYear(), m: n.getMonth() }; })();
  const [view, setView] = useState({ y: anchor.y, m: anchor.m });

  useEffect(() => {
    if (!open) return;
    function onDoc(e: MouseEvent) { if (wrap.current && !wrap.current.contains(e.target as Node)) setOpen(false); }
    function onKey(e: KeyboardEvent) { if (e.key === 'Escape') setOpen(false); }
    document.addEventListener('mousedown', onDoc); document.addEventListener('keydown', onKey);
    return () => { document.removeEventListener('mousedown', onDoc); document.removeEventListener('keydown', onKey); };
  }, [open]);

  function pick(iso: string) {
    const { start, end } = value;
    if (!start || (start && end)) { onChange({ start: iso, end: null }); return; }
    if (cmp(iso, start) < 0) { onChange({ start: iso, end: start }); } else { onChange({ start, end: iso }); }
  }
  const inRange = (iso: string) => !!value.start && !!value.end && iso > value.start && iso < value.end;
  const isSel = (iso: string) => iso === value.start || iso === value.end;

  const summary = value.start
    ? `${fmtDate(value.start)} → ${value.end ? fmtDate(value.end) : '…'}`
    : t('kit.date.pickRange');

  return (
    <div class="kit-date" ref={wrap}>
      <button type="button" class="kit-date-trigger" aria-haspopup="dialog" aria-expanded={open} onClick={() => setOpen((o) => !o)}>
        <span class="kit-sr-only">{label}</span>
        <span aria-hidden="true">🗓</span> <span class="kit-date-summary">{summary}</span>
      </button>
      {open ? (
        <div class="kit-date-pop" role="dialog" aria-label={label}>
          <Calendar view={view} onView={setView} min={min} max={max} isSelected={isSel} inRange={inRange} onPick={pick} />
        </div>
      ) : null}
    </div>
  );
}
