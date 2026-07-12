// Chrome notification triggers. LIVE: polls the real approvals queue and raises an
// "approval expiring soon" notification once per approval (deduped) — clicking it
// jumps to Trust. PREVIEW: seeds one rollout-halted and one anomaly notification,
// each clearly marked preview, since v2 has no live rollout/anomaly channel yet
// (honesty creed — the trigger is wired, the data is mock). Mount once in the shell.
import { useEffect, useRef } from 'preact/hooks';
import { pushNotification } from '../ui/toast.js';
import { navigate } from '../router.js';
import { fetchApprovals } from '../trust/live.js';
import { t } from '../i18n.js';

const EXPIRY_SOON_MS = 10 * 60 * 1000; // flag approvals with < 10 min to co-sign
const POLL_MS = 30_000;

export function useChromeNotifications(): void {
  const seen = useRef<Set<string>>(new Set());
  useEffect(() => {
    // Preview triggers — wired but mock (no live rollout/anomaly channel in v2 yet).
    pushNotification({ kind: 'rollout', title: t('chrome.notif.rolloutHalted'), body: t('chrome.notif.preview'), when: t('chrome.notif.now') });
    pushNotification({ kind: 'anomaly', title: t('chrome.notif.anomaly'), body: t('chrome.notif.preview'), when: t('chrome.notif.now') });

    let live = true;
    async function poll() {
      const st = await fetchApprovals().catch(() => null);
      if (!live || !st || st.kind !== 'ok') return; // 403/error ⇒ silently skip
      const now = Date.now();
      for (const a of st.items) {
        if (a.state !== 'pending' || !a.expires_at) continue;
        const ms = Date.parse(a.expires_at) - now;
        if (ms > 0 && ms < EXPIRY_SOON_MS && !seen.current.has(a.id)) {
          seen.current.add(a.id);
          pushNotification({
            kind: 'approval',
            title: t('chrome.notif.approvalExpiring', { kind: a.kind }),
            body: t('chrome.notif.expiresMin', { n: Math.ceil(ms / 60_000) }),
            when: t('chrome.notif.now'),
            onOpen: () => navigate('trust'),
          });
        }
      }
    }
    void poll();
    const id = setInterval(() => void poll(), POLL_MS);
    return () => { live = false; clearInterval(id); };
  }, []);
}
