// Table — sortable, filterable, selectable, virtualized. One primitive that carries
// its own empty / loading / error states so no hub re-invents them. Virtualization
// is the proven v1 technique (content-visibility:auto + contain-intrinsic-size,
// VAL-FLEET-019) applied per row above a threshold — CSP-clean, no observers, no
// scroll math. Sorting sets aria-sort; the filter and selection are keyboard-first.
// Generic over the row type. CSS in the lazy 'table' chunk.
import type { ComponentChildren, VNode } from 'preact';
import { useMemo, useRef, useState, useEffect } from 'preact/hooks';
import { useKitCss } from './kitcss.js';
import { t } from '../i18n.js';

export interface Column<R> {
  id: string;
  header: string;
  cell: (row: R) => ComponentChildren;
  /** Provide to make the column sortable (returns the comparable key). */
  sortValue?: (row: R) => string | number;
  align?: 'start' | 'end';
  /** A CSS width for the column (e.g. '120px', '2fr'); optional. */
  width?: string;
}

export type TableState = 'ready' | 'loading' | 'error';
type SortDir = 'asc' | 'desc';

export interface TableProps<R> {
  columns: Column<R>[];
  rows: R[];
  rowKey: (row: R) => string;
  /** Accessible caption/name for the table (already through t()). */
  caption: string;
  state?: TableState;
  errorText?: string;
  /** Shown when there are zero rows after filtering (a teaching EmptyState). */
  empty?: VNode;
  /** Provide to enable the filter input: returns the searchable text for a row. */
  searchText?: (row: R) => string;
  filterPlaceholder?: string;
  selectable?: boolean;
  selected?: Set<string>;
  onSelectionChange?: (sel: Set<string>) => void;
  /** Rendered in the bulk bar (with a count + clear) when a selection exists. */
  bulkActions?: VNode;
  initialSort?: { col: string; dir: SortDir };
  /** Rows above this count virtualize (content-visibility). Default 60. */
  virtualizeAbove?: number;
}

export function Table<R>(props: TableProps<R>) {
  useKitCss('table');
  const {
    columns, rows, rowKey, caption, state = 'ready', errorText, empty,
    searchText, filterPlaceholder, selectable, selected, onSelectionChange,
    bulkActions, initialSort, virtualizeAbove = 60,
  } = props;

  const [sort, setSort] = useState<{ col: string; dir: SortDir } | null>(initialSort ?? null);
  const [query, setQuery] = useState('');
  const selAll = useRef<HTMLInputElement>(null);

  const filtered = useMemo(() => {
    if (!searchText || !query.trim()) return rows;
    const q = query.trim().toLowerCase();
    return rows.filter((r) => searchText(r).toLowerCase().includes(q));
  }, [rows, query, searchText]);

  const sorted = useMemo(() => {
    if (!sort) return filtered;
    const col = columns.find((c) => c.id === sort.col);
    if (!col?.sortValue) return filtered;
    const dir = sort.dir === 'asc' ? 1 : -1;
    return [...filtered].sort((a, b) => {
      const av = col.sortValue!(a), bv = col.sortValue!(b);
      return (av < bv ? -1 : av > bv ? 1 : 0) * dir;
    });
  }, [filtered, sort, columns]);

  const sel = selected ?? new Set<string>();
  const keys = sorted.map(rowKey);
  const allOn = keys.length > 0 && keys.every((k) => sel.has(k));
  const someOn = keys.some((k) => sel.has(k));

  useEffect(() => {
    if (selAll.current) selAll.current.indeterminate = someOn && !allOn;
  }, [someOn, allOn]);

  function toggleAll() {
    if (!onSelectionChange) return;
    onSelectionChange(allOn ? new Set() : new Set(keys));
  }
  function toggleRow(k: string) {
    if (!onSelectionChange) return;
    const next = new Set(sel);
    next.has(k) ? next.delete(k) : next.add(k);
    onSelectionChange(next);
  }
  function onSort(col: Column<R>) {
    if (!col.sortValue) return;
    setSort((s) => s?.col === col.id ? { col: col.id, dir: s.dir === 'asc' ? 'desc' : 'asc' } : { col: col.id, dir: 'asc' });
  }

  const virt = sorted.length > virtualizeAbove;
  const colCount = columns.length + (selectable ? 1 : 0);

  return (
    <div class="kit-table-wrap">
      {selectable && sel.size > 0 ? (
        <div class="kit-bulkbar" role="region" aria-label={t('kit.table.bulk')}>
          <span class="kit-bulk-count readout">{t('kit.table.selected', { n: sel.size })}</span>
          <div class="kit-bulk-actions">{bulkActions}</div>
          <button type="button" class="kit-btn-ghost" onClick={() => onSelectionChange?.(new Set())}>{t('kit.table.clear')}</button>
        </div>
      ) : null}

      {searchText ? (
        <div class="kit-table-filter">
          <input
            type="search"
            class="kit-input"
            value={query}
            placeholder={filterPlaceholder ?? t('kit.table.filter')}
            aria-label={filterPlaceholder ?? t('kit.table.filter')}
            onInput={(e) => setQuery((e.target as HTMLInputElement).value)}
          />
        </div>
      ) : null}

      <div class="kit-table-scroll" role="region" aria-label={caption} tabIndex={0}>
        <table class="kit-table" aria-busy={state === 'loading' || undefined}>
          <caption class="kit-sr-only">{caption}</caption>
          <thead>
            <tr>
              {selectable ? (
                <th class="kit-th-check" scope="col">
                  <input ref={selAll} type="checkbox" checked={allOn} onChange={toggleAll} aria-label={t('kit.table.selectAll')} />
                </th>
              ) : null}
              {columns.map((c) => {
                const active = sort?.col === c.id;
                const ariaSort = !c.sortValue ? undefined : active ? (sort!.dir === 'asc' ? 'ascending' : 'descending') : 'none';
                return (
                  <th key={c.id} scope="col" style={{ width: c.width, textAlign: c.align ?? 'start' }} aria-sort={ariaSort as never}>
                    {c.sortValue ? (
                      <button type="button" class="kit-th-sort" onClick={() => onSort(c)}>
                        {c.header}
                        <span class="kit-sort-caret" aria-hidden="true">{active ? (sort!.dir === 'asc' ? '▲' : '▼') : '↕'}</span>
                      </button>
                    ) : c.header}
                  </th>
                );
              })}
            </tr>
          </thead>
          <tbody>
            {state === 'error' ? (
              <tr><td colSpan={colCount}><div class="kit-table-msg tone-bad" role="alert">{errorText ?? t('kit.table.error')}</div></td></tr>
            ) : state === 'loading' ? (
              Array.from({ length: 6 }).map((_, i) => (
                <tr key={i} class="kit-tr-skel" aria-hidden="true">
                  {selectable ? <td /> : null}
                  {columns.map((c) => <td key={c.id}><span class="kit-skel" /></td>)}
                </tr>
              ))
            ) : sorted.length === 0 ? (
              <tr><td colSpan={colCount}><div class="kit-table-msg">{empty ?? <span role="status">{t('kit.table.empty')}</span>}</div></td></tr>
            ) : (
              sorted.map((row) => {
                const k = rowKey(row);
                const on = sel.has(k);
                return (
                  <tr key={k} class={`${virt ? 'kit-tr-virt' : ''} ${on ? 'is-selected' : ''}`} aria-selected={selectable ? on : undefined}>
                    {selectable ? (
                      <td class="kit-td-check">
                        <input type="checkbox" checked={on} onChange={() => toggleRow(k)} aria-label={t('kit.table.selectRow')} />
                      </td>
                    ) : null}
                    {columns.map((c) => (
                      <td key={c.id} style={{ textAlign: c.align ?? 'start' }}>{c.cell(row)}</td>
                    ))}
                  </tr>
                );
              })
            )}
          </tbody>
        </table>
      </div>
    </div>
  );
}
