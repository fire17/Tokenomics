// History-API router. Routes:
//   /                    home / fleet overview (HomeView)
//   /fleet               full fleet heatboard (W-SPA-FLEET)
//   /configs             config editor / assignment
//   /audit               audit log view
//   /devs/{id}/skills    device skill roster
//   /skills/{sha256}     skill content viewer
import type { ComponentChildren } from 'preact';
import { signal } from '@preact/signals';
import { t } from './i18n.js';
// Initial / light views load eagerly (home + fleet are landing surfaces).
import { HomeView } from './views/home.jsx';
import { FleetView } from './views/fleet.jsx';
import { UsageView } from './views/usage.jsx';
import { EnrollView } from './views/enroll.jsx';
import { SuggestionsView } from './views/suggestions.jsx';
import { RolloutView } from './views/rollout.jsx';
import { ApprovalsView } from './views/approvals.jsx';
import { TeamsView } from './views/teams.jsx';
// Heavy, non-initial-route views are code-split (VAL-SPA-004): loaded on first
// navigation via dynamic import(). Same names + prop shapes as the real views,
// so the routing below is unchanged. See lazyviews.tsx.
import {
  AuditView,
  ConfigsView,
  DeployView,
  DevDetailView,
  DevSkillsView,
  SimulatorView,
  SkillView,
} from './lazyviews.jsx';

export const currentRoute = signal(typeof window !== 'undefined' ? window.location.pathname : '/');

if (typeof window !== 'undefined') {
  window.addEventListener('popstate', () => {
    currentRoute.value = window.location.pathname;
  });
}

// Per-route document.title (A11y + tab history): a section name in front of the
// app name so a11y tools announce the location and browser history/tabs are
// distinguishable, instead of every route reading a stuck "Tokenomics Admin".
const BASE_TITLE = 'Tokenomics Admin';
function routeTitle(path: string): string {
  const label = (() => {
    switch (path) {
      case '/': return t('nav.home');
      case '/simulator': return t('nav.simulator');
      case '/fleet': return t('nav.fleet');
      case '/usage': return t('nav.usage');
      case '/configs': return t('nav.configs');
      case '/deploy': return t('nav.deploy');
      case '/rollout': return t('nav.rollout');
      case '/suggestions': return t('nav.suggestions');
      case '/approvals': return t('nav.approvals');
      case '/teams': return t('nav.teams');
      case '/audit': return t('nav.audit');
      case '/enroll': return t('nav.enroll');
    }
    if (/^\/devs\/[^/]+\/skills$/.test(path)) return t('fleet.drawer.skillsLink');
    if (/^\/devs\/[^/]+$/.test(path)) return t('fleet.drawer.detailsLink');
    if (/^\/skills\/[0-9a-fA-F]{64}$/.test(path)) return t('fleet.drawer.skillsLink');
    return '';
  })();
  return label ? `${label} · ${BASE_TITLE}` : BASE_TITLE;
}
if (typeof document !== 'undefined') {
  currentRoute.subscribe((path) => {
    document.title = routeTitle(path);
  });
}

// A view may install a guard that runs before any in-app navigation; returning
// false aborts the nav (the config editor uses this to warn on unsaved edits,
// VAL-CONFIG-LINTGUARD-001). ponytail: guards RouteLink/navigate — the primary
// in-app nav path; browser reload/close is covered separately by beforeunload.
export const navGuard = signal<(() => boolean) | null>(null);

export function navigate(path: string): void {
  if (navGuard.value && !navGuard.value()) return;
  window.history.pushState({}, '', path);
  currentRoute.value = path.split('?')[0];
}

export function RouteLink({ href, children }: { href: string; children: ComponentChildren }) {
  const path = currentRoute.value;
  // Active when the path matches exactly, or (for non-root links) is nested
  // under the link — so the shell nav can mark the current section.
  const active = path === href || (href !== '/' && path.startsWith(href));
  return (
    <a
      href={href}
      aria-current={active ? 'page' : undefined}
      onClick={(e) => {
        e.preventDefault();
        navigate(href);
      }}
    >
      {children}
    </a>
  );
}

export function Router() {
  const path = currentRoute.value;

  if (path === '/') {
    return <HomeView />;
  }
  if (path === '/simulator') {
    return <SimulatorView />;
  }
  if (path === '/fleet') {
    return <FleetView />;
  }
  if (path === '/configs') {
    return <ConfigsView />;
  }
  if (path === '/deploy') {
    return <DeployView />;
  }
  if (path === '/rollout') {
    return <RolloutView />;
  }
  if (path === '/suggestions') {
    return <SuggestionsView />;
  }
  if (path === '/approvals') {
    return <ApprovalsView />;
  }
  if (path === '/teams') {
    return <TeamsView />;
  }
  if (path === '/audit') {
    return <AuditView />;
  }
  if (path === '/usage') {
    return <UsageView />;
  }
  if (path === '/enroll') {
    return <EnrollView />;
  }
  const devSkills = /^\/devs\/([^/]+)\/skills$/.exec(path);
  if (devSkills) {
    return <DevSkillsView devId={decodeURIComponent(devSkills[1])} />;
  }
  // Per-dev detail drill (VAL-FLEET-020/021/022/027/029/032). Checked AFTER the
  // more-specific /devs/{id}/skills route so that never shadows the roster page.
  const devDetail = /^\/devs\/([^/]+)$/.exec(path);
  if (devDetail) {
    return <DevDetailView devId={decodeURIComponent(devDetail[1])} />;
  }
  const skill = /^\/skills\/([0-9a-fA-F]{64})$/.exec(path);
  if (skill) {
    return <SkillView sha={skill[1].toLowerCase()} />;
  }

  return <div class="view-404">Page not found: {path}</div>;
}
