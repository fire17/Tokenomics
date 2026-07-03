import { h } from 'preact';
import { signal } from '@preact/signals';

const currentRoute = signal(typeof window !== 'undefined' ? window.location.pathname : '/');

// Simple History-API router
if (typeof window !== 'undefined') {
  window.addEventListener('popstate', () => {
    currentRoute.value = window.location.pathname;
  });
}

function navigate(path: string) {
  if (typeof window !== 'undefined') {
    window.history.pushState({}, '', path);
    currentRoute.value = path;
  }
}

function RouteLink({ href, children }: { href: string; children: any }) {
  return (
    <a href={href} onClick={(e) => {
      e.preventDefault();
      navigate(href);
    }}>
      {children}
    </a>
  );
}

export function Router() {
  const path = currentRoute.value;

  if (path === '/' || path === '/fleet') {
    return <FleetView />;
  }
  if (path === '/configs') {
    return <ConfigsView />;
  }
  if (path === '/assign') {
    return <AssignView />;
  }
  if (path === '/audit') {
    return <AuditView />;
  }

  return <div class="view-404">Page not found: {path}</div>;
}

function FleetView() {
  return <div class="view-fleet"><h2>Fleet</h2><p>Device list - TODO</p></div>;
}

function ConfigsView() {
  return <div class="view-configs"><h2>Configs</h2><p>Config list - TODO</p></div>;
}

function AssignView() {
  return <div class="view-assign"><h2>Assign</h2><p>Assignment wizard - TODO</p></div>;
}

function AuditView() {
  return <div class="view-audit"><h2>Audit</h2><p>Audit log - TODO</p></div>;
}
