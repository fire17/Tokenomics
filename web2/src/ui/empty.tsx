// The honest empty state every not-yet-built hub renders (honesty creed): the
// scaffold + nav + spine are real; a hub says plainly it is being built rather
// than faking content. Hub lanes (W2) replace their stub with the real hub.
import { t } from '../i18n.js';
import { PreviewPill } from '../wired.js';

export function HubStub({ hub }: { hub: string }) {
  const name = t(`nav.${hub}`);
  return (
    <main class={`hub view-${hub}`}>
      <header class="hub-head">
        <h1>{name}</h1>
        <PreviewPill surface={hub} />
      </header>
      <section class="panel">
        <div class="empty-state" role="status">
          <span class="es-mark" aria-hidden="true">◫</span>
          <h2>{t('hub.building')}</h2>
          <p>{t('hub.buildingBody', { hub: name })}</p>
        </div>
      </section>
    </main>
  );
}
