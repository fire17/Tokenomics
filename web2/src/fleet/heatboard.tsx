// The fleet heatboard (FRONTEND-V2-DESIGN.md §2.5 — "kept, it's earned"): one
// tile per live device. The tile FILL is the colorblind-safe viridis multiplier
// heat (web/src/fleetmodel.ts — perceptually uniform, contrast-picked in-tile text,
// the × always printed so meaning never rides color alone); the status triad rides
// a secondary left border. A real <ul>/<li> keeps each tile an actionable <button>
// (a role="listitem" override would strip the button role from the a11y tree).
import type { DevState } from './data.js';
import { statusTone } from './data.js';
import { tileColors } from '../../../web/src/fleetmodel.js';
import { t } from '../i18n.js';

export function Heatboard({ devs, onSelect }: { devs: DevState[]; onSelect: (d: DevState) => void }) {
  return (
    <ul class="heatboard" aria-label={t('fleet.heatboard')}>
      {devs.map((d) => {
        const tone = statusTone(d);
        const label = d.name || d.dev_id;
        const mult = d.multiplier_effective;
        const heat = typeof mult === 'number' && mult > 0 ? tileColors(mult) : null;
        return (
          <li key={d.dev_id}>
            <button
              type="button"
              class={`htile tone-${tone}`}
              data-heat={heat ? '1' : undefined}
              style={heat ? { background: heat.bg, color: heat.fg } : undefined}
              title={`${label} — ${d.status || 'active'}${mult ? ` · ×${mult.toFixed(2)}` : ''}`}
              aria-label={t('fleet.tile.aria', { name: label, status: d.status || 'active' })}
              onClick={() => onSelect(d)}
            >
              <span class="htile-id">{label.slice(0, 12)}</span>
              {mult
                ? <span class="htile-mult readout">×{mult.toFixed(2)}</span>
                : <span class="htile-mult htile-nomult" aria-hidden="true">—</span>}
            </button>
          </li>
        );
      })}
    </ul>
  );
}
