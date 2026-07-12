// Trust hub — PREVIEW data sources (honesty creed: everything here wears a pill).
// The provenance ledger is derived from the REAL method catalog (web/src/econ) —
// every claimed multiplier traced to its plane, the sections it touches, its
// proven/realistic/optimistic band, and its provenance mark (all 'assumed' /
// 'vendor-claimed' today — never 'measured', which is the honest point the ledger
// makes visible). Savings receipts are a mock proof-artifact shape until the
// server-signed receipt endpoint lands.
import { evaluateBands, type Provenance } from '../../../web/src/econ/model.js';
import { catalogMethods, defaultSections } from '../../../web/src/econ/mock.js';

const SECTION_LABEL: Record<string, string> = Object.fromEntries(defaultSections.map((s) => [s.id, s.label]));

export interface LedgerRow {
  id: string;
  label: string;
  plane: string;
  provenance: Provenance;
  /** Section labels this method touches (empty ⇒ whole-bar). */
  sections: string[];
  /** Realistic efficiency multiplier over the population-default bar. */
  mult: number;
  band: { proven: number; realistic: number; optimistic: number };
}

/** One ledger row per catalog method: its claim traced to its evidence. */
export function provenanceLedger(): LedgerRow[] {
  return catalogMethods.map((m) => {
    const b = evaluateBands(defaultSections, [m]);
    const secs = Object.keys(m.bySection).map((id) => SECTION_LABEL[id] ?? id);
    return {
      id: m.id, label: m.label, plane: m.plane, provenance: m.provenance,
      sections: secs.length === defaultSections.length ? [] : secs,
      mult: b.realistic.multiplier,
      band: { proven: b.proven.multiplier, realistic: b.realistic.multiplier, optimistic: b.optimistic.multiplier },
    };
  });
}

export interface Receipt {
  id: string;
  period: string;
  team: string;
  savingsPct: number;
  savingsUsd: number;
  methods: number;
}

/** Preview savings receipts — the exportable proof-artifact shape. Mock until the
 *  server-signed receipt endpoint exists; presented as preview, never as banked. */
export function savingsReceipts(): Receipt[] {
  return [
    { id: 'R-2026-06', period: '2026-06', team: 'core', savingsPct: 0.31, savingsUsd: 4120, methods: 5 },
    { id: 'R-2026-05', period: '2026-05', team: 'core', savingsPct: 0.28, savingsUsd: 3660, methods: 4 },
    { id: 'R-2026-06-platform', period: '2026-06', team: 'platform', savingsPct: 0.22, savingsUsd: 2480, methods: 3 },
    { id: 'R-2026-06-growth', period: '2026-06', team: 'growth', savingsPct: 0.19, savingsUsd: 1510, methods: 3 },
  ];
}
