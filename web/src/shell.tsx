// App shell: SSO login screen, capability-gated navigation and admin actions
// (what the viewer role cannot do is hidden — and independently enforced
// server-side), plus the app-level status banners: amber offline/staleness,
// "live paused, retrying" chip, and the coalescing chip.
import type { ComponentChildren } from 'preact';
import { signal } from '@preact/signals';
import { useEffect, useRef, useState } from 'preact/hooks';
import { authError, authLoading, can, login, logout, sessionState } from './session.jsx';
import { coalescing, freeze, offline, retryDelayMs, rollouts, sseStatus, stalenessLabel } from './store.jsx';
import { postFreeze } from './api.js';
import { RouteLink } from './router.jsx';
import { BreakGlassPanel } from './components/breakglass.jsx';
import { ConfirmDialog } from './components/confirmdialog.jsx';
import { t } from './i18n.js';
import { makeAnnouncer, type Announcement } from './live.js';

// uiDir is the app-wide writing direction (VAL-UI-009). Flipping it to 'rtl'
// exercises the logical-property layout: every margin/padding/inset in
// styles.css is logical (inline-start/end), so the shell, heatboard, rails,
// drawers, and histogram mirror coherently with no physical left/right
// assumption. The dir is plumbed onto <html> (for the SPA-wide floor) and onto
// the app-shell root here.
export const uiDir = signal<'ltr' | 'rtl'>('ltr');

/** toggleDir flips the app between LTR and RTL — the RTL evidence toggle. */
export function toggleDir(): void {
  uiDir.value = uiDir.value === 'rtl' ? 'ltr' : 'rtl';
}

export function Shell({ children }: { children: ComponentChildren }) {
  const session = sessionState.value;
  const dir = uiDir.value;
  // Mobile nav disclosure: under ~620px the 9-link primary nav can't share the
  // header row, so it collapses behind a toggle and drops as a stacked panel.
  // Desktop is unaffected (the toggle is display:none there).
  const [navOpen, setNavOpen] = useState(false);

  // Reflect the chosen direction on the document root so the whole SPA (incl.
  // the below-floor upgrade notice) mirrors, not just the app-shell subtree.
  useEffect(() => {
    if (typeof document !== 'undefined') document.documentElement.dir = dir;
  }, [dir]);

  // Mobile nav dismissal: Escape and an outside click close the open panel
  // (P2-27). Only wired while it is open, and torn down on close/unmount.
  useEffect(() => {
    if (!navOpen) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setNavOpen(false);
    };
    const onClick = (e: MouseEvent) => {
      const el = e.target as HTMLElement;
      if (!el.closest('#primary-nav') && !el.closest('.nav-toggle')) setNavOpen(false);
    };
    document.addEventListener('keydown', onKey);
    document.addEventListener('click', onClick);
    return () => {
      document.removeEventListener('keydown', onKey);
      document.removeEventListener('click', onClick);
    };
  }, [navOpen]);

  if (authLoading.value) {
    return <div class="app-loading">Loading…</div>;
  }

  if (!session) {
    return <LoginView />;
  }

  const isOffline = offline.value;
  const offlineTip = t('shell.offline_tip');

  return (
    <div class="app-shell" dir={dir}>
      <header class="app-header">
        <div class="brand">
          <span class="brand-mark" aria-hidden="true">
            <svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round">
              <path d="M4 15 L9 9 L13 12 L20 5" />
              <path d="M15 5 H20 V10" />
            </svg>
          </span>
          <span class="brand-name">
            <b>Tokenomics</b>
            <span class="brand-tag">Admin</span>
          </span>
        </div>
        {/* IA regroup (A4 R1-1): 9 flat links → 4 capability-aware clusters —
            Overview · Fleet · Control · Admin — divided by a thin rule (not
            per-group eyebrows, which the design bans). Routes are unchanged;
            this is grouping only. A cluster whose links are all capability-
            hidden is not rendered, so a divider never dangles. */}
        <button
          class="btn btn-quiet icon-btn nav-toggle"
          data-action="toggle-nav"
          aria-expanded={navOpen}
          aria-controls="primary-nav"
          aria-label={t('shell.menu')}
          onClick={() => setNavOpen((v) => !v)}
        >
          <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round">
            {navOpen ? <path d="M6 6l12 12M18 6L6 18" /> : <><path d="M3 6h18" /><path d="M3 12h18" /><path d="M3 18h18" /></>}
          </svg>
        </button>
        <nav
          id="primary-nav"
          class={'app-nav' + (navOpen ? ' app-nav-open' : '')}
          aria-label="Primary"
          onClick={() => setNavOpen(false)}
        >
          <span class="nav-cluster">
            <RouteLink href="/">{t('nav.home')}</RouteLink>
            <RouteLink href="/simulator">{t('nav.simulator')}</RouteLink>
          </span>
          {/* Fleet: the read-side fleet surfaces. /fleet is ungated; usage +
              rollout need read_fleet (the spine enforces it too). */}
          <span class="nav-cluster">
            <RouteLink href="/fleet">{t('nav.fleet')}</RouteLink>
            {can('read_fleet') && <RouteLink href="/usage">{t('nav.usage')}</RouteLink>}
            {can('read_fleet') && <RouteLink href="/rollout">{t('nav.rollout')}</RouteLink>}
          </span>
          {/* Control: the change-the-fleet surfaces (config_write / deploy;
              the spine enforces both, VAL-DEPLOY-*). */}
          {(can('config_write') || can('deploy')) && (
            <span class="nav-cluster">
              {can('config_write') && <RouteLink href="/configs">{t('nav.configs')}</RouteLink>}
              {can('deploy') && <RouteLink href="/deploy">{t('nav.deploy')}</RouteLink>}
              {can('config_write') && <RouteLink href="/suggestions">{t('nav.suggestions')}</RouteLink>}
            </span>
          )}
          {/* Admin: enrollment (manage_admins) + audit (read_audit). */}
          {(can('manage_admins') || can('read_audit')) && (
            <span class="nav-cluster">
              {can('manage_admins') && <RouteLink href="/enroll">{t('nav.enroll')}</RouteLink>}
              {can('manage_admins') && <RouteLink href="/teams">{t('nav.teams')}</RouteLink>}
              {can('read_audit') && <RouteLink href="/audit">{t('nav.audit')}</RouteLink>}
            </span>
          )}
        </nav>
        <div class="app-actions">
          <button
            class="btn btn-quiet icon-btn"
            data-action="toggle-dir"
            title={t('shell.toggle_dir')}
            aria-label={t('shell.toggle_dir')}
            aria-pressed={dir === 'rtl'}
            onClick={toggleDir}
          >
            {dir === 'rtl' ? 'RTL' : 'LTR'}
          </button>
          {can('freeze') && <FreezeButton disabled={isOffline} tip={offlineTip} />}
          <span class="user-info user" data-role={session.role} title={`${session.sub} (${session.role})`}>
            <span class="user-who">
              <b>{session.sub}</b>
              {session.email && <span class="user-org">{orgLabel(session.email)}</span>}
            </span>
            <span class="role-pill">{session.role}</span>
            <span class="avatar" aria-hidden="true">{initials(session.sub)}</span>
          </span>
          <button
            class="btn btn-quiet icon-btn"
            data-action="logout"
            disabled={isOffline}
            title={isOffline ? offlineTip : t('shell.sign_out')}
            aria-label={t('shell.sign_out')}
            onClick={() => void logout()}
          >
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round">
              <path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4" />
              <path d="M16 17l5-5-5-5M21 12H9" />
            </svg>
          </button>
        </div>
      </header>

      {freeze.value.active && (
        <div class="banner banner-freeze" data-banner="freeze">
          {t('shell.banner_freeze')}
        </div>
      )}
      {isOffline && (
        <div class="banner banner-stale" data-banner="stale">
          {t('shell.banner_stale', { label: stalenessLabel() })}
        </div>
      )}
      {sseStatus.value === 'retrying' && (
        <span class="chip chip-retry" data-chip="retry">
          {t('shell.chip_retry', { secs: Math.round(retryDelayMs.value / 100) / 10 })}
        </span>
      )}
      {coalescing.value && (
        <span class="chip chip-coalescing" data-chip="coalescing">
          {t('shell.chip_coalescing')}
        </span>
      )}

      <LiveRegion />

      <main class="app-main">{children}</main>
    </div>
  );
}

// LiveRegion is the app's coalesced/throttled screen-reader channel
// (VAL-UI-002): rollout + staleness updates announce POLITELY, summarized and
// rate-limited (never one message per SSE event); a freeze announces ASSERTIVELY
// and immediately. Two DOM regions back the two politeness levels.
function LiveRegion() {
  const [polite, setPolite] = useState('');
  const [assertive, setAssertive] = useState('');
  const announcer = useRef(
    makeAnnouncer((a: Announcement) => {
      if (a.politeness === 'assertive') setAssertive(a.text);
      else setPolite(a.text);
    }),
  );

  // Announce rollout progress — coalesced across a flood of `rollout` events to
  // a single throttled summary rather than per-event spam.
  const rollMap = rollouts.value;
  useEffect(() => {
    const ids = Object.keys(rollMap);
    if (ids.length === 0) return;
    const halted = ids.filter((id) => rollMap[id].halted).length;
    const top = Math.max(...ids.map((id) => rollMap[id].pct));
    announcer.current.announce(
      'rollout',
      halted > 0
        ? t('rollout.halted') + ' · ' + t('live.rollout', { pct: top + '%' })
        : t('live.rollout', { pct: top + '%' }),
    );
  }, [rollMap]);

  // Connection state changes announce politely (coalesced with rollout).
  const status = sseStatus.value;
  useEffect(() => {
    announcer.current.announce('staleness', t('live.staleness', { state: status }));
  }, [status]);

  // A freeze is an emergency — assertive + immediate (bypasses the throttle).
  const frozen = freeze.value.active;
  useEffect(() => {
    if (frozen) announcer.current.announce('freeze', t('live.freeze'));
  }, [frozen]);

  useEffect(() => () => announcer.current.dispose(), []);

  return (
    <>
      <div class="sr-only" aria-live="polite" aria-atomic="true" data-live="polite">
        {polite}
      </div>
      <div class="sr-only" role="alert" aria-live="assertive" aria-atomic="true" data-live="assertive">
        {assertive}
      </div>
    </>
  );
}

// initials derives a compact 1–2 char avatar label from the principal's
// subject (e.g. "k.rivera" → "KR", "auditor" → "AU").
function initials(sub: string): string {
  const parts = sub.split(/[.@_\-\s]+/).filter(Boolean);
  if (parts.length >= 2) return (parts[0][0] + parts[1][0]).toUpperCase();
  return sub.slice(0, 2).toUpperCase();
}

// orgLabel shows the identity-provider domain under the username, when present.
function orgLabel(email: string): string {
  const at = email.indexOf('@');
  return at >= 0 ? email.slice(at + 1) : email;
}

function LoginView() {
  return (
    <div class="app-auth">
      <div class="auth-box">
        <span class="auth-mark" aria-hidden="true">
          <svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round">
            <path d="M4 15 L9 9 L13 12 L20 5" />
            <path d="M15 5 H20 V10" />
          </svg>
        </span>
        <h1>{t('login.title')}</h1>
        <p class="muted auth-sub">{t('login.subtitle')}</p>
        {authError.value && <p class="warn">{authError.value}</p>}
        <button class="btn btn-primary auth-primary" data-action="sso-login" onClick={login}>
          {t('login.sso')}
        </button>
        {/* Break-glass emergency access (free-win G4): consumes a single-use
            credential to mint an emergency admin session when SSO is down.
            Collapsed behind a disclosure so it never competes with SSO. */}
        <BreakGlassPanel />
      </div>
    </div>
  );
}

// FreezeButton is an ADMIN action (CapFreeze): viewers never see it. The POST
// initiates the four-eyes freeze (queued until a distinct approver co-signs).
function FreezeButton({ disabled, tip }: { disabled: boolean; tip: string }) {
  const [note, setNote] = useState('');
  // Fleet-wide freeze is destructive fleet state — confirm first, same
  // ConfirmDialog danger pattern as the other destructive actions (livepass P1).
  const [confirm, setConfirm] = useState(false);

  async function doFreeze() {
    try {
      // Fleet-wide freeze carries a TTL (VAL-DEPLOY-011 {ttl}); default 1h.
      const resp = await postFreeze('spa-initiated', 3600);
      setNote(
        resp.ok || resp.status === 202
          ? t('shell.freeze_queued')
          : t('shell.freeze_status', { status: resp.status }),
      );
    } catch {
      setNote(t('shell.freeze_failed'));
    }
  }

  return (
    <span>
      <button
        class="btn btn-danger"
        data-action="freeze"
        disabled={disabled}
        title={disabled ? tip : t('shell.freeze_tip')}
        onClick={() => setConfirm(true)}
      >
        {t('shell.freeze')}
      </button>
      {note && <span class="muted"> {note}</span>}
      {confirm && (
        <ConfirmDialog
          title={t('shell.freeze_confirm_title')}
          message={t('shell.freeze_confirm_body')}
          confirmLabel={t('shell.freeze')}
          danger
          onConfirm={() => {
            setConfirm(false);
            void doFreeze();
          }}
          onCancel={() => setConfirm(false)}
        />
      )}
    </span>
  );
}
