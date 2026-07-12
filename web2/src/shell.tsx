// The app chrome (FRONTEND-V2-DESIGN.md §1/§3): the Platonic Bar spine across the
// top, the loop-ordered nav rail, and the hub outlet. Present on every hub.
import { SpineBar } from './bar/spine.js';
import { Outlet, route, navigate, HUB_ORDER } from './router.js';
import { t } from './i18n.js';

function NavLink({ hub }: { hub: string }) {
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
      }}
    >
      <span class="nav-glyph" style={{ background: `var(--sec-${(HUB_ORDER.indexOf(hub as never) % 6) + 1})` }} />
      {t(`nav.${hub}`)}
    </a>
  );
}

export function Shell() {
  return (
    <div class="app-frame">
      <div class="spine-region">
        <SpineBar />
      </div>
      <nav class="nav-rail" aria-label={t('brand')}>
        {HUB_ORDER.map((h) => (
          <NavLink key={h} hub={h} />
        ))}
        <p class="nav-sub">{t('nav.loopHint')}</p>
      </nav>
      <Outlet />
    </div>
  );
}
