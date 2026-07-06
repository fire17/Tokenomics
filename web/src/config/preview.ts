// The edit→preview controller: debounce 250ms → client JSON-Schema lint (the
// cheap gate) → single-flight POST /preview with AbortController cancellation.
//
// This is the VAL-CONFIG-008/009 core, kept framework-free and injectable so it
// is provable under node (web/test/config_check.ts) and driven by the Preact view
// (web/src/views/configs.tsx). Rapid edits never stack concurrent preview
// requests: a new run debounces the previous timer and aborts any in-flight
// request before starting its own.

import type { JSONSchema, LintError, PreviewResponse } from './model.js';
import { lintPolicy } from './model.js';

export const PREVIEW_DEBOUNCE_MS = 250;

export interface PreviewDeps {
  // schema is the openapi Policy JSON-schema the lint gate validates against.
  schema: () => JSONSchema | undefined;
  // fetchPreview issues POST /v1/configs/{id}/preview with the abort signal.
  fetchPreview: (policy: Record<string, unknown>, signal: AbortSignal) => Promise<PreviewResponse>;
  onPending?: () => void;
  onResult: (pv: PreviewResponse) => void;
  onLintError: (errs: LintError[]) => void;
  onError?: (err: unknown) => void;
  // debounceMs overrides the 250ms default (tests inject a small value).
  debounceMs?: number;
}

export class PreviewController {
  private timer: ReturnType<typeof setTimeout> | null = null;
  private inflight: AbortController | null = null;
  // Instrumentation for browser/node evidence (VAL-CONFIG-009): how many previews
  // actually fired, how many prior requests were aborted, how many lint-blocked.
  fired = 0;
  aborted = 0;
  lintBlocked = 0;

  constructor(private deps: PreviewDeps) {}

  private get debounceMs(): number {
    return this.deps.debounceMs ?? PREVIEW_DEBOUNCE_MS;
  }

  /** schedule debounces a preview for the edited policy. Repeated calls within
   * the debounce window collapse to a single eventual run (VAL-CONFIG-009). */
  schedule(policy: Record<string, unknown>): void {
    if (this.timer) clearTimeout(this.timer);
    this.timer = setTimeout(() => {
      this.timer = null;
      void this.run(policy);
    }, this.debounceMs);
  }

  /** run executes immediately (bypassing the debounce): lint-gate, then
   * single-flight the preview. Exposed for the view's explicit "preview now" and
   * for deterministic tests. */
  async run(policy: Record<string, unknown>): Promise<void> {
    // Cheap gate FIRST: a policy that fails the client lint BLOCKS the network
    // call and surfaces the lint error instead (VAL-CONFIG-008).
    const errs = lintPolicy(policy, this.deps.schema());
    if (errs.length > 0) {
      this.lintBlocked++;
      this.deps.onLintError(errs);
      return;
    }

    // Single-flight: cancel any in-flight preview before starting a new one, so
    // rapid edits never run concurrent preview requests (VAL-CONFIG-009).
    if (this.inflight) {
      this.inflight.abort();
      this.aborted++;
    }
    const ctrl = new AbortController();
    this.inflight = ctrl;
    this.fired++;
    this.deps.onPending?.();

    try {
      const pv = await this.deps.fetchPreview(policy, ctrl.signal);
      // A superseded request that resolves late must NOT clobber the current one.
      if (ctrl.signal.aborted || this.inflight !== ctrl) return;
      this.deps.onResult(pv);
    } catch (err) {
      if (isAbort(err) || ctrl.signal.aborted) return; // expected on supersede
      this.deps.onError?.(err);
    } finally {
      if (this.inflight === ctrl) this.inflight = null;
    }
  }

  /** cancel drops any pending debounce and aborts an in-flight request (view
   * unmount / editor close). */
  cancel(): void {
    if (this.timer) {
      clearTimeout(this.timer);
      this.timer = null;
    }
    if (this.inflight) {
      this.inflight.abort();
      this.inflight = null;
    }
  }

  /** inFlight reports whether a preview request is currently open — the
   * single-flight evidence probe. */
  inFlight(): boolean {
    return this.inflight !== null;
  }
}

function isAbort(err: unknown): boolean {
  return !!err && typeof err === 'object' && (err as { name?: string }).name === 'AbortError';
}
