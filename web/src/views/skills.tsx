// Skill views: per-device roster (names + content hashes) and the CAS content
// viewer. Content is fetched from GET /v1/skills/{sha256} — content-addressed,
// so both the in-memory map and the browser HTTP cache hold it forever
// (cache-forever-by-hash); a cached open renders with zero network. The blob is
// rendered as SANITIZED markdown (VDOM-only, no innerHTML) so embedded HTML/
// script can never execute.
import { useEffect, useState } from 'preact/hooks';
import { getDevSkills, getSkillContent } from '../api.js';
import { skillContent } from '../store.jsx';
import { t, fmtDate } from '../i18n.js';
import { renderMarkdown } from '../markdown.jsx';
import { RouteLink } from '../router.jsx';
import type { SkillRosterEntry } from '../api.gen.js';
import { addCatalog } from '../i18n.js';
import { skillsCatalog } from '../i18n/skills.js';

// This view's strings ride THIS chunk, not the first-paint catalog (board #15).
// Merged at module eval — before any component below renders.
addCatalog(skillsCatalog);

export function DevSkillsView({ devId }: { devId: string }) {
  const [skills, setSkills] = useState<SkillRosterEntry[] | null>(null);
  const [err, setErr] = useState(false);
  const [forbidden, setForbidden] = useState(false);

  useEffect(() => {
    getDevSkills(devId)
      .then(setSkills)
      .catch((e) => (String(e).includes('403') ? setForbidden(true) : setErr(true)));
  }, [devId]);

  return (
    <div class="view-skills">
      <h2>
        {t('skills.title')} <span class="muted">{t('skills.dev', { devId })}</span>
      </h2>
      {forbidden && (
        <p class="muted" data-skills-forbidden="1" role="status">
          {t('skills.forbidden')}
        </p>
      )}
      {err && (
        <p class="warn" role="alert">
          {t('common.load_error')}
        </p>
      )}
      {skills === null && !err && !forbidden && (
        <p class="muted" role="status" aria-live="polite">
          {t('skills.loading')}
        </p>
      )}
      {skills !== null && skills.length === 0 && (
        <div class="empty-state" data-skills-empty="1">
          <p class="empty-state-title">{t('skills.none_visible')}</p>
        </div>
      )}
      {skills !== null && skills.length > 0 && (
        <div class="table-scroll">
        <table class="skills-table">
          <thead>
            <tr>
              <th>{t('skills.col_name')}</th>
              <th>{t('skills.col_harness')}</th>
              <th>{t('skills.col_seen')}</th>
              <th>{t('skills.col_hash')}</th>
            </tr>
          </thead>
          <tbody>
            {skills.map((s) => (
              <tr key={s.sha256} data-skill-sha={s.sha256}>
                <td>
                  <RouteLink href={'/skills/' + s.sha256 + '?name=' + encodeURIComponent(s.name)}>
                    {s.name}
                  </RouteLink>
                </td>
                <td>{s.harness}</td>
                <td>{fmtDate(s.seen_at)}</td>
                <td class="mono muted" title={s.sha256}>{s.sha256.slice(0, 12)}…</td>
              </tr>
            ))}
          </tbody>
        </table>
        </div>
      )}
    </div>
  );
}

export function SkillView({ sha }: { sha: string }) {
  const [content, setContent] = useState<string | null>(() => skillContent.get(sha) ?? null);
  const [err, setErr] = useState(false);
  const [timing, setTiming] = useState<{ ms: number; source: 'cached' | 'cold' } | null>(null);
  const [raw, setRaw] = useState(false);

  const name = new URLSearchParams(window.location.search).get('name') || sha.slice(0, 12);

  useEffect(() => {
    const t0 = performance.now();
    const hit = skillContent.get(sha);
    if (hit !== undefined) {
      setContent(hit);
      const ms = performance.now() - t0;
      setTiming({ ms, source: 'cached' });
      return;
    }
    getSkillContent(sha)
      .then((text) => {
        skillContent.set(sha, text);
        setContent(text);
        const ms = performance.now() - t0;
        setTiming({ ms, source: 'cold' });
      })
      .catch(() => setErr(true));
  }, [sha]);

  return (
    <div class="view-skill">
      <h2>{name}</h2>
      <p class="muted mono">{t('skills.sha256', { sha })}</p>
      {timing && (
        <p
          class="muted"
          data-skill-timing-ms={timing.ms.toFixed(1)}
          data-skill-timing-source={timing.source}
        >
          {t('skills.opened_in', { ms: timing.ms.toFixed(1), source: timing.source })}
        </p>
      )}
      {err && (
        <p class="warn" role="alert">
          {t('common.load_error')}
        </p>
      )}
      {content === null && !err && (
        <p class="muted" role="status" aria-live="polite">
          {t('skills.loading')}
        </p>
      )}
      {content !== null && (
        <div>
          <button class="btn" aria-pressed={raw} onClick={() => setRaw(!raw)}>
            {raw ? t('skills.toggle_rendered') : t('skills.toggle_raw')}
          </button>
          {raw ? (
            <pre class="md-code" data-skill-raw="">
              {content}
            </pre>
          ) : (
            <div data-skill-rendered="">{renderMarkdown(content)}</div>
          )}
        </div>
      )}
    </div>
  );
}
