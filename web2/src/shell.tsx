// The app chrome (FRONTEND-V2-DESIGN.md §1/§3): the Platonic Bar spine across the
// top, the control cluster (theme/density/⌘K/bell), the loop-ordered nav rail, the
// hub outlet, and the single app-wide overlay mount (palette + toasts + notification
// center). The nav rail collapses behind a disclosure ≤700px (Esc / outside click
// dismiss). Present on every hub.
import { useState, useEffect } from 'preact/hooks';
import { sessionExpired } from './api.js';
import { SpineBar } from './bar/spine.js';
import { Outlet, route, navigate, HUB_ORDER } from './router.js';
import { t } from './i18n.js';
import { ChromeControls } from './chrome/toggles.js';
import { ChromeOverlays } from './chrome/overlays.js';

function NavLink({ hub, onNavigate }: { hub: string; onNavigate: () => void }) {
  const current = route.value === hub;
  return (
    <a
      class="nav-link"
      href={hub === 'pulse' ? '/v2/' : `/v2/${hub}`}
      aria-current={current ? 'page' : undefined}
      onClick={(e) => {
        if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return; // let the browser handle new-tab
        e.preventDefault();
        navigate(hub);
        onNavigate();
      }}
    >
      <span class="nav-glyph" style={{ background: `var(--sec-${(HUB_ORDER.indexOf(hub as never) % 6) + 1})` }} />
      {t(`nav.${hub}`)}
    </a>
  );
}

export function Shell() {
  const [navOpen, setNavOpen] = useState(false);

  // Mobile disclosure: Escape or an outside click closes the open nav.
  useEffect(() => {
    if (!navOpen) return;
    function onKey(e: KeyboardEvent) { if (e.key === 'Escape') setNavOpen(false); }
    function onDown(e: MouseEvent) {
      if (!(e.target as Element).closest('.nav-rail, .nav-toggle')) setNavOpen(false);
    }
    document.addEventListener('keydown', onKey);
    document.addEventListener('mousedown', onDown);
    return () => { document.removeEventListener('keydown', onKey); document.removeEventListener('mousedown', onDown); };
  }, [navOpen]);

  return (
    <div class={`app-frame${navOpen ? ' nav-open' : ''}`}>
      {/* Skip-link: focuses whatever <main class="hub"> the router mounted — no hub
          has to carry an id, and it keeps working as hubs come and go. */}
      <button
        type="button"
        class="skip-link"
        onClick={() => {
          const m = document.querySelector('main.hub') as HTMLElement | null;
          if (!m) return;
          m.tabIndex = -1;
          m.focus();
        }}
      >{t('chrome.skip')}</button>
      {/* A dead session used to leave every panel saying "sign in as an admin" with
          no way to do it. One banner, one action. */}
      {sessionExpired.value ? (
        <div class="reauth-bar" role="alert">
          <span>{t('auth.expired')}</span>
          <a class="btn-accent" href="/v1/auth/login">{t('auth.signin')}</a>
        </div>
      ) : null}
      <div class="spine-region">
        <button
          type="button"
          class="nav-toggle"
          aria-expanded={navOpen}
          aria-controls="nav-rail"
          aria-label={t('chrome.nav.toggle')}
          onClick={() => setNavOpen((o) => !o)}
        >
          <span aria-hidden="true">☰</span>
        </button>
        <SpineBar />
        <ChromeControls />
      </div>
      <nav id="nav-rail" class="nav-rail" aria-label={t('brand')}>
        {HUB_ORDER.map((h) => (
          <NavLink key={h} hub={h} onNavigate={() => setNavOpen(false)} />
        ))}
        <p class="nav-sub">{t('nav.loopHint')}</p>
      </nav>
      <Outlet />
      <ChromeOverlays />
    </div>
  );
}
