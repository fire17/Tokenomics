// Levers — the deciding hub (FRONTEND-V2-DESIGN.md §2.3). The v1 what-if simulator
// hero MIGRATES IN as this hub's engine; the rec catalog is reimagined as lever
// cards that arm/drag onto the bar; a stack can be saved as a Plan and handed to
// Rollouts; and a Goal path shows which unapplied levers reach a target multiplier.
//
// One state lives HERE — the sectioned bar, the applied lever stack, and the claim
// band — and every panel (simulator, catalog, plans, goal) reads and writes it, so
// what you drag on the bar is exactly what you save as a plan and what the goal
// solver reasons over. All economics come only from the shared authoritative model
// (web/src/econ/*); this hub renders. HONESTY: every figure is a projection — the
// opt/real/proven bands are the honesty, and the header wears the preview pill.
import { useEffect, useMemo, useState } from 'preact/hooks';
import type { Section, Claim } from '../../../web/src/econ/model.js';
import { evaluateBands } from '../../../web/src/econ/model.js';
import {
  MOCK_SECTIONS, MOCK_METHODS, apply as applyMethod, canApply,
  effectiveMethods, activeApplications, type Applied,
} from '../../../web/src/econ/sim.js';
import { PreviewPill } from '../wired.js';
import { spineMix } from '../store.js';
import { registerCommands } from '../ui/palette.js';
import { t } from '../i18n.js';
import { SimulatorPanel } from '../levers/simulator.js';
import { Catalog } from '../levers/catalog.js';
import { PlansPanel, type Plan } from '../levers/plans.js';
import { GoalPanel } from '../levers/goal.js';

export default function Levers() {
  const methods = MOCK_METHODS;
  const [sections, setSections] = useState<Section[]>(MOCK_SECTIONS);
  const [applied, setApplied] = useState<Applied[]>([]);
  const [claim, setClaim] = useState<Claim>('realistic');
  const [armed, setArmed] = useState<string | null>(null);
  const [dragId, setDragId] = useState<string | null>(null);

  // Non-compounding routing overlaps are suppressed before evaluation so the
  // projection never multiplies two routing levers into a fabricated figure.
  const { active, suppressed } = useMemo(() => activeApplications(applied, methods, sections), [applied, methods, sections]);
  const suppressedIds = useMemo(() => new Set(suppressed.map((s) => s.methodId)), [suppressed]);
  const eff = useMemo(() => effectiveMethods(active, methods, sections), [active, methods, sections]);
  const bands = useMemo(() => evaluateBands(sections, eff), [sections, eff]);

  // THE SPINE FOLLOWS THE STACK (FRONTEND-V2-DESIGN.md §3). Publish the projected
  // section mix — each section's weight times what the applied levers leave of it,
  // renormalized — so the chrome bar above visibly compresses as levers land. It is
  // the SAME shared model that draws the simulator bar: no second economics.
  // Cleared on unmount, so every other hub shows the default population bar.
  useEffect(() => {
    const ev = bands[claim];
    const parts = sections.map((s) => s.weight * (ev.perSection[s.id] ?? 1));
    const total = parts.reduce((a, b) => a + b, 0);
    const mix: Record<string, number> = {};
    // A degenerate total (a stack that compresses every section to nothing) publishes
    // an all-zero mix — an emptied spine — NOT null: falling back to the default
    // population bar there would show "your stack changed nothing", the exact lie.
    sections.forEach((s, i) => { mix[s.id] = total > 0 ? parts[i] / total : 0; });
    spineMix.value = { src: 'levers', mix };
  }, [sections, bands, claim]);
  useEffect(() => () => { spineMix.value = null; }, []);

  const pending = () => dragId ?? armed;
  function targetCanApply(scope: string): boolean {
    const id = pending();
    if (!id) return false;
    const m = methods.find((x) => x.id === id);
    return !!m && canApply(m, scope);
  }
  function drop(scope: string) {
    const id = pending();
    if (!id) return;
    setApplied((a) => applyMethod(a, id, scope, methods));
    setArmed(null);
  }

  // Esc cancels an armed lever (keyboard/click apply path).
  useEffect(() => {
    if (!armed) return;
    const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape') setArmed(null); };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, [armed]);

  // Register the hub's levers into the ⌘K palette (W1-UIKIT's registry) — arm any
  // lever by name, or clear the stack — and dispose them when leaving the hub.
  useEffect(() => registerCommands([
    ...methods.map((m) => ({
      id: `lever.arm.${m.id}`,
      label: t('levers.palette.arm', { label: m.label }),
      kind: t('levers.title'),
      keywords: `${m.id} ${m.plane}`,
      action: () => setArmed(m.id),
    })),
    { id: 'lever.clear', label: t('levers.palette.clear'), kind: t('levers.title'), action: () => setApplied([]) },
  ]), []);

  function onLoadPlan(plan: Plan) {
    setApplied(plan.applied);
    setSections(plan.sections);
    setArmed(null);
  }

  const armedMethod = armed ? methods.find((m) => m.id === armed) : null;

  return (
    <main class="hub view-levers reveal">
      <header class="hub-head">
        <div>
          <h1>{t('levers.title')}</h1>
          <p>{t('levers.sub')}</p>
        </div>
        <PreviewPill surface="levers" />
      </header>

      <section class="panel lev-sim-panel" aria-label={t('sim.vitalsLabel')}>
        <SimulatorPanel
          sections={sections}
          setSections={setSections}
          applied={applied}
          setApplied={setApplied}
          claim={claim}
          setClaim={setClaim}
          methods={methods}
          bands={bands}
          suppressed={suppressed}
          suppressedIds={suppressedIds}
          pending={pending}
          targetCanApply={targetCanApply}
          drop={drop}
        />
      </section>

      <section class="panel lev-catalog-panel">
        <div class="lev-panel-head">
          <div>
            <h2>{t('levers.catalog.heading')}</h2>
            <p>{t('levers.catalog.sub', { n: methods.length })}</p>
          </div>
          {armedMethod && (
            <span class="sim-arm-hint" role="status">
              <b>{armedMethod.label}</b>{t('sim.armHintRest')}
            </span>
          )}
        </div>
        <Catalog
          methods={methods}
          sections={sections}
          armed={armed}
          setArmed={setArmed}
          setDragId={setDragId}
        />
      </section>

      <div class="lev-cols">
        <section class="panel lev-plans-panel">
          <div class="lev-panel-head">
            <div>
              <h2>{t('levers.plans.heading')}</h2>
              <p>{t('levers.plans.sub')}</p>
            </div>
          </div>
          <PlansPanel
            applied={applied}
            sections={sections}
            claim={claim}
            methods={methods}
            onLoad={onLoadPlan}
          />
        </section>

        <section class="panel lev-goal-panel">
          <div class="lev-panel-head">
            <div>
              <h2>{t('levers.goal.heading')}</h2>
              <p>{t('levers.goal.sub')}</p>
            </div>
          </div>
          <GoalPanel
            applied={applied}
            setApplied={setApplied}
            sections={sections}
            methods={methods}
          />
        </section>
      </div>
    </main>
  );
}
