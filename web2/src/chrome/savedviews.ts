// Saved-views seam (chrome, PREVIEW). A generic per-hub view serializer: a hub
// hands its serializable view state (filters / sort / active tab / scrub window)
// and can save, list, apply, and delete named views. ponytail: localStorage-backed
// only — a server-backed saved-views store (shared across devices) is a later wave.
import { useState, useCallback } from 'preact/hooks';

export interface SavedView<T> { name: string; state: T; }

const key = (hub: string) => `tok2.views.${hub}`;

export function listViews<T>(hub: string): SavedView<T>[] {
  try {
    const raw = localStorage.getItem(key(hub));
    return raw ? (JSON.parse(raw) as SavedView<T>[]) : [];
  } catch {
    return [];
  }
}
function writeViews<T>(hub: string, views: SavedView<T>[]): void {
  try {
    localStorage.setItem(key(hub), JSON.stringify(views));
  } catch {
    /* storage unavailable — views are session-only */
  }
}

/** Reactive saved-views for a hub. save(name, state) upserts; apply returns the
 *  stored state for the caller to restore; remove drops one. */
export function useSavedViews<T>(hub: string) {
  const [views, setViews] = useState<SavedView<T>[]>(() => listViews<T>(hub));
  const save = useCallback((name: string, state: T) => {
    const next = [...listViews<T>(hub).filter((v) => v.name !== name), { name, state }];
    writeViews(hub, next);
    setViews(next);
  }, [hub]);
  const remove = useCallback((name: string) => {
    const next = listViews<T>(hub).filter((v) => v.name !== name);
    writeViews(hub, next);
    setViews(next);
  }, [hub]);
  const apply = useCallback((name: string): T | undefined => listViews<T>(hub).find((v) => v.name === name)?.state, [hub]);
  return { views, save, remove, apply };
}
