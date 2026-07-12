// EmptyState — the teaching empty (FRONTEND-V2-DESIGN.md §4 "empty states teach").
// Not a dead end: a mark, a headline, a sentence of guidance, and (optionally) the
// one action that fills the void. All copy is caller-supplied (already through t()),
// so this primitive stays locale-clean. CSS in the lazy 'controls' chunk.
import type { ComponentChildren, VNode } from 'preact';
import { useKitCss } from './kitcss.js';

export interface EmptyStateProps {
  /** A single glyph mark (decorative — aria-hidden). Defaults to a dashed frame. */
  icon?: string;
  /** The headline: what is (not) here. */
  title: string;
  /** One sentence teaching what to do about it. */
  body?: ComponentChildren;
  /** The action that fills the void, if there is exactly one. */
  action?: VNode;
  /** 'positive' for a first-run / success-shaped empty; 'neutral' (default) else. */
  tone?: 'neutral' | 'positive';
  /** Announce to assistive tech when this appears as a live result (e.g. a search
   *  that returned nothing). Default false: a static section is not a status. */
  live?: boolean;
  /** 'error' turns the empty into an assertive error region (role="alert") and
   *  tints it — for a failed load, not just a genuine-empty result. */
  variant?: 'default' | 'error';
}

export function EmptyState({ icon, title, body, action, tone = 'neutral', live = false, variant = 'default' }: EmptyStateProps) {
  useKitCss('controls');
  const role = variant === 'error' ? 'alert' : live ? 'status' : undefined;
  return (
    <div class={`kit-empty tone-${tone}${variant === 'error' ? ' is-error' : ''}`} role={role}>
      <span class="kit-empty-mark" aria-hidden="true">{icon ?? '◫'}</span>
      <h3 class="kit-empty-title">{title}</h3>
      {body ? <p class="kit-empty-body">{body}</p> : null}
      {action ? <div class="kit-empty-action">{action}</div> : null}
    </div>
  );
}
