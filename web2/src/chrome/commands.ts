// Global ⌘K command providers (chrome). Always-available commands the shell
// registers once: jump to any hub, cycle theme, cycle density, sign out. Hubs
// register their own contextual commands on mount (their view files) — this is the
// baseline set so the palette is useful on every hub.
import { HUB_ORDER, navigate } from '../router.js';
import { theme, setTheme, density, setDensity } from '../store.js';
import { apiMutate } from '../api.js';
import { t } from '../i18n.js';
import type { Command } from '../ui/palette.js';

/** dark → light → auto (follow OS) → dark. */
export function cycleTheme(): void {
  const cur = theme.value;
  setTheme(cur === 'dark' ? 'light' : cur === 'light' ? null : 'dark');
}
export function cycleDensity(): void {
  setDensity(density.value === 'compact' ? 'comfortable' : 'compact');
}
export async function signOut(): Promise<void> {
  try {
    await apiMutate('POST', '/v1/auth/logout');
  } catch {
    /* even if the call fails, drop the client to the shell root */
  }
  location.assign('/v2/');
}

export function buildGlobalCommands(): Command[] {
  const nav: Command[] = HUB_ORDER.map((h) => ({
    id: `chrome.go.${h}`,
    label: t('chrome.cmd.goto', { hub: t(`nav.${h}`) }),
    kind: t('chrome.cmd.navigate'),
    action: () => navigate(h),
  }));
  return [
    ...nav,
    { id: 'chrome.theme', label: t('chrome.cmd.theme'), kind: t('chrome.cmd.view'), action: cycleTheme },
    { id: 'chrome.density', label: t('chrome.cmd.density'), kind: t('chrome.cmd.view'), action: cycleDensity },
    { id: 'chrome.signout', label: t('chrome.cmd.signout'), kind: t('chrome.cmd.session'), action: () => void signOut() },
  ];
}
