// Content-addressed skill-blob cache (VAL-FLEET-025/026).
//
// Skill content is immutable-by-hash, so an entry can never go stale — the cache
// is safe to hold forever (cache-forever-by-hash / dedup, VAL-FLEET-025) and safe
// to evict at any time (a miss is re-fetchable by the same sha, VAL-FLEET-026).
//
// It is bounded at 64 entries OR 8 MB of content bytes, whichever binds first,
// and evicts least-recently-USED. Recency updates on every get() and set(). A
// single blob larger than the byte cap is still storable (it becomes the sole
// resident) so the "open any skill" capability never breaks.
//
// Map iteration order in JS is insertion order; we exploit that for O(1)-amortized
// LRU: on access we delete+re-insert the key so the Map's first entry is always
// the least-recently-used eviction candidate.

const MAX_ENTRIES = 64;
const MAX_BYTES = 8 * 1024 * 1024; // 8 MB

// byteLen counts UTF-8 bytes so the 8MB bound tracks real content size, not UTF-16
// code units.
const byteLen =
  typeof TextEncoder !== 'undefined'
    ? (s: string) => new TextEncoder().encode(s).length
    : (s: string) => {
        // Fallback (non-DOM test env): approximate via encodeURIComponent.
        let n = 0;
        for (const ch of s) n += encodeURIComponent(ch).replace(/%[0-9A-F]{2}/g, '_').length === ch.length ? 1 : 3;
        return n;
      };

export class SkillBlobCache {
  private map = new Map<string, string>();
  private bytes = 0;
  readonly maxEntries: number;
  readonly maxBytes: number;

  constructor(maxEntries = MAX_ENTRIES, maxBytes = MAX_BYTES) {
    this.maxEntries = maxEntries;
    this.maxBytes = maxBytes;
  }

  /** get returns the cached content and marks it most-recently-used, or undefined
   * on a miss. A hit issues ZERO network (dedup, VAL-FLEET-025). */
  get(sha: string): string | undefined {
    const v = this.map.get(sha);
    if (v === undefined) return undefined;
    // Re-insert to mark most-recently-used.
    this.map.delete(sha);
    this.map.set(sha, v);
    return v;
  }

  has(sha: string): boolean {
    return this.map.has(sha);
  }

  /** set stores content by hash and evicts LRU entries until BOTH bounds hold. */
  set(sha: string, content: string): void {
    if (this.map.has(sha)) {
      // Refresh recency + adjust byte accounting for a re-set of the same hash.
      const prev = this.map.get(sha)!;
      this.bytes -= byteLen(prev);
      this.map.delete(sha);
    }
    this.map.set(sha, content);
    this.bytes += byteLen(content);
    this.evict();
  }

  private evict(): void {
    // Evict the oldest (first-inserted) entries until under BOTH caps. Never evict
    // the just-inserted entry (a single over-cap blob becomes the sole resident).
    while (
      (this.map.size > this.maxEntries || this.bytes > this.maxBytes) &&
      this.map.size > 1
    ) {
      const oldest = this.map.keys().next().value as string | undefined;
      if (oldest === undefined) break;
      const v = this.map.get(oldest)!;
      this.bytes -= byteLen(v);
      this.map.delete(oldest);
    }
  }

  get size(): number {
    return this.map.size;
  }

  get byteSize(): number {
    return this.bytes;
  }

  keys(): string[] {
    return Array.from(this.map.keys());
  }
}

// skillContent is the app's single skill-blob cache instance. The store re-exports
// it (so existing `import { skillContent } from './store'` keeps working) and the
// detail views use it directly.
export const skillContent = new SkillBlobCache();

// Diagnostics for browser-driven evidence (VAL-FLEET-025/026): the LRU cap,
// current occupancy, byte size, residency check, plus get/set passthroughs so a
// probe can drive the PRODUCTION cache instance directly (proving the real bound,
// not a copy). Content is CAS-immutable and re-fetchable, so a test writing the
// cache is harmless.
(globalThis as unknown as Record<string, unknown>).__tokSkillCache = {
  maxEntries: skillContent.maxEntries,
  maxBytes: skillContent.maxBytes,
  size: () => skillContent.size,
  bytes: () => skillContent.byteSize,
  has: (sha: string) => skillContent.has(sha),
  keys: () => skillContent.keys(),
  get: (sha: string) => skillContent.get(sha),
  set: (sha: string, content: string) => skillContent.set(sha, content),
};
