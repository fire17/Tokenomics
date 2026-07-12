// The fleet heatboard (FRONTEND-V2-DESIGN.md §2.5 — "kept, it's earned"): one
// tile per live device, toned by status (semantic triad) with its effective
// multiplier. Every tile is a button — click opens the device drawer; the grid is
// keyboard-navigable by tab order.
import type { DevState } from './data.js';
import { statusTone } from './data.js';
import { t } from '../i18n.js';

export function Heatboard({ devs, onSelect }: { devs: DevState[]; onSelect: (d: DevState) => void }) {
  return (
    <div class="heatboard" role="list" aria-label={t('fleet.heatboard')}>
      {devs.map((d) => {
        const tone = statusTone(d);
        const label = d.name || d.dev_id;
        const mult = d.multiplier_effective;
        return (
          <button
            key={d.dev_id}
            type="button"
            role="listitem"
            class={`htile tone-${tone}`}
            title={`${label} — ${d.status || 'active'}${mult ? ` · ×${mult.toFixed(2)}` : ''}`}
            aria-label={t('fleet.tile.aria', { name: label, status: d.status || 'active' })}
            onClick={() => onSelect(d)}
          >
            <span class="htile-id">{label.slice(0, 12)}</span>
            {mult ? <span class="htile-mult readout">×{mult.toFixed(2)}</span> : null}
          </button>
        );
      })}
    </div>
  );
}
