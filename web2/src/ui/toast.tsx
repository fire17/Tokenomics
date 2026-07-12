// Toast + NotificationCenter — one signal-backed queue for transient toasts and one
// for persistent notifications (approvals due, rollout halted, anomaly). Toasts
// auto-dismiss and announce via an aria-live region; the center is a drawer listing
// notifications with read/unread and a bell carrying the unread count. Any module
// can pushToast/pushNotification without prop-drilling. CSS: lazy 'overlay' chunk.
import { signal, computed } from '@preact/signals';
import { useEffect } from 'preact/hooks';
import type { ComponentChildren, VNode } from 'preact';
import { useKitCss } from './kitcss.js';
import { Drawer } from './drawer.js';
import { t } from '../i18n.js';

export type Tone = 'info' | 'success' | 'warn' | 'error';

// ---- transient toasts ------------------------------------------------------

export interface Toast { id: string; title: string; body?: string; tone?: Tone; action?: VNode; timeout?: number; }
const toasts = signal<Toast[]>([]);
let seq = 0;
const uid = (p: string) => `${p}-${Date.now().toString(36)}-${seq++}`;

/** Queue a toast. Default auto-dismiss 5s; pass timeout:0 to make it sticky
 *  (dismiss via its close button). Returns the id (dismissToast to remove early). */
export function pushToast(toast: Omit<Toast, 'id'>): string {
  const id = uid('toast');
  toasts.value = [...toasts.value, { ...toast, id }];
  const ms = toast.timeout ?? 5000;
  if (ms > 0) setTimeout(() => dismissToast(id), ms);
  return id;
}
export function dismissToast(id: string): void {
  toasts.value = toasts.value.filter((x) => x.id !== id);
}

/** Mount once, app-wide. The visual + live-region host for toasts. */
export function ToastHost() {
  useKitCss('overlay');
  return (
    <div class="kit-toasts" role="status" aria-live="polite" aria-relevant="additions">
      {toasts.value.map((x) => (
        <div key={x.id} class={`kit-toast tone-${x.tone ?? 'info'}`}>
          <div class="kit-toast-main">
            <strong class="kit-toast-title">{x.title}</strong>
            {x.body ? <span class="kit-toast-body">{x.body}</span> : null}
          </div>
          {x.action ? <div class="kit-toast-action">{x.action}</div> : null}
          <button type="button" class="kit-icon-btn" aria-label={t('kit.close')} onClick={() => dismissToast(x.id)}>✕</button>
        </div>
      ))}
    </div>
  );
}

// ---- persistent notifications ----------------------------------------------

export type NotifKind = 'approval' | 'rollout' | 'anomaly' | 'system';
export interface Notification { id: string; kind: NotifKind; title: string; body?: string; when: string; read?: boolean; onOpen?: () => void; }

const notifications = signal<Notification[]>([]);
const centerOpen = signal(false);
export const unreadCount = computed(() => notifications.value.filter((n) => !n.read).length);

export function pushNotification(n: Omit<Notification, 'id' | 'read'>): string {
  const id = uid('notif');
  notifications.value = [{ ...n, id, read: false }, ...notifications.value];
  return id;
}
export function markRead(id: string): void {
  notifications.value = notifications.value.map((n) => n.id === id ? { ...n, read: true } : n);
}
export function markAllRead(): void {
  notifications.value = notifications.value.map((n) => ({ ...n, read: true }));
}
export const openNotifications = () => { centerOpen.value = true; };

const KIND_GLYPH: Record<NotifKind, string> = { approval: '✔', rollout: '◆', anomaly: '⚠', system: '●' };
const KIND_TONE: Record<NotifKind, Tone> = { approval: 'info', rollout: 'success', anomaly: 'warn', system: 'info' };

/** The bell toggle — shows the unread count; opens the center. */
export function NotificationBell({ children }: { children?: ComponentChildren }) {
  useKitCss('overlay');
  const n = unreadCount.value;
  return (
    <button type="button" class="kit-bell" aria-label={t('kit.notif.open', { n })} onClick={() => { centerOpen.value = true; }}>
      {children ?? <span aria-hidden="true">✦</span>}
      {n > 0 ? <span class="kit-bell-badge readout" aria-hidden="true">{n > 99 ? '99+' : n}</span> : null}
    </button>
  );
}

/** The center drawer. Mount once alongside <ToastHost/>. */
export function NotificationCenter() {
  useKitCss('overlay');
  const items = notifications.value;
  return (
    <Drawer open={centerOpen.value} onClose={() => { centerOpen.value = false; }} title={t('kit.notif.title')} side="end" idBase="notif"
      footer={items.length ? <button type="button" class="kit-btn-ghost" onClick={markAllRead}>{t('kit.notif.markAll')}</button> : undefined}>
      {items.length === 0 ? (
        <p class="kit-notif-empty" role="status">{t('kit.notif.empty')}</p>
      ) : (
        <ul class="kit-notif-list">
          {items.map((n) => (
            <li key={n.id} class={`kit-notif tone-${KIND_TONE[n.kind]} ${n.read ? 'is-read' : 'is-unread'}`}>
              <button type="button" class="kit-notif-btn" onClick={() => { markRead(n.id); n.onOpen?.(); }}>
                <span class="kit-notif-glyph" aria-hidden="true">{KIND_GLYPH[n.kind]}</span>
                <span class="kit-notif-main">
                  <span class="kit-notif-title">{n.title}{n.read ? null : <span class="kit-notif-dot" aria-label={t('kit.notif.unread')} />}</span>
                  {n.body ? <span class="kit-notif-body">{n.body}</span> : null}
                  <span class="kit-notif-when mono">{n.when}</span>
                </span>
              </button>
            </li>
          ))}
        </ul>
      )}
    </Drawer>
  );
}
