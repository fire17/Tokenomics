// The chrome control cluster (top-right of the spine): ⌘K palette opener, the
// theme toggle (dark → light → auto), the density toggle (comfortable ↔ compact),
// and the notification bell. Reads the theme/density signals so the icon + label
// reflect the live state. All keyboard-reachable, all labelled.
import { theme, density } from '../store.js';
import { cycleTheme, cycleDensity } from './commands.js';
import { NotificationBell, openPalette } from '../ui/kit.js';
import { t } from '../i18n.js';

export function ChromeControls() {
  const th = theme.value;
  const dz = density.value;
  const themeMode = th ?? 'auto';
  const themeIcon = th === 'dark' ? '☾' : th === 'light' ? '☀' : '◐';
  return (
    <div class="chrome-controls">
      <button type="button" class="chrome-btn" onClick={openPalette} aria-label={t('chrome.palette.open')} title="⌘K">
        <span aria-hidden="true" class="mono">⌘K</span>
      </button>
      <button type="button" class="chrome-btn" onClick={cycleTheme}
        aria-label={t('chrome.theme.toggle', { mode: t(`chrome.theme.${themeMode}`) })} title={t(`chrome.theme.${themeMode}`)}>
        <span aria-hidden="true">{themeIcon}</span>
      </button>
      <button type="button" class="chrome-btn" onClick={cycleDensity}
        aria-label={t('chrome.density.toggle', { mode: t(`chrome.density.${dz}`) })} title={t(`chrome.density.${dz}`)}>
        <span aria-hidden="true">{dz === 'compact' ? '▤' : '▦'}</span>
      </button>
      <NotificationBell />
    </div>
  );
}
