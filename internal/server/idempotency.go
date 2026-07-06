package server

import (
	"bytes"
	"net/http"
	"sync"
)

// Idempotency-Key handling for admin (OIDC-session) mutation routes (RES-11a).
// This is the SPA-mutation idempotency surface — distinct from the agent report
// natural key (dev_id, generated_at) and the message client_uuid, one mechanism
// per surface. A mutation replayed with the same `Idempotency-Key: <ULID>` header
// returns the ORIGINAL response and performs the side effect exactly once.
//
// The cache is a route-local value captured by the wrapper closures (created once
// in routes()); it needs no server field. It is BOUNDED (P10/P16): a client
// supplies an arbitrary ULID per mutation, so without a cap the map would grow for
// the whole process lifetime. It keeps the most recent maxIdemEntries keys and
// evicts the oldest first — that horizon is the effective idempotency retention
// window. ULIDs are time-ordered and a replay follows its original within seconds,
// so the recent-key window always covers a live retry; a replay of an evicted
// (long-past) key simply re-runs the mutation, which is the honest at-least-once
// fallback outside the window.

// idemHeader is the replay key header (a client-supplied ULID).
const idemHeader = "Idempotency-Key"

// maxIdemEntries bounds the captured-response cache. Admin mutations (org-default,
// suggestion accept/reject, approval approve/reject) are low-volume, so this many
// distinct keys is a generous retry horizon while keeping the map O(1)-bounded.
const maxIdemEntries = 4096

// idemEntry is a captured mutation response replayed verbatim on a same-key retry.
type idemEntry struct {
	status int
	ctype  string
	body   []byte
}

// idemCache is a concurrency-safe, bounded store of captured mutation responses
// keyed by (method, path, Idempotency-Key). Keying by route as well as the ULID
// keeps the same key on two different routes independent while still deduping a
// replay of the same request. Entries are evicted oldest-first once cap is reached
// (order tracks first-insert; a replay only reads, so it never reorders).
type idemCache struct {
	mu    sync.Mutex
	m     map[string]idemEntry
	order []string // first-insert order, for FIFO eviction; len == len(m)
	cap   int
}

func newIdemCache() *idemCache {
	return &idemCache{m: map[string]idemEntry{}, cap: maxIdemEntries}
}

func (c *idemCache) get(k string) (idemEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[k]
	return e, ok
}

func (c *idemCache) put(k string, e idemEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.m[k]; !ok {
		// New key: enforce the cap by dropping the oldest entry first so the map
		// (and its captured response bodies) never grow past cap.
		if c.cap > 0 && len(c.order) >= c.cap {
			oldest := c.order[0]
			c.order = c.order[1:]
			delete(c.m, oldest)
		}
		c.order = append(c.order, k)
	}
	c.m[k] = e
}

// withIdempotency wraps an admin mutation handler so a replay with the same
// Idempotency-Key returns the original response without re-running the side
// effect. The header is OPTIONAL — a request without it runs normally (uncached).
// Only a successful (2xx) mutation is cached, so a failed attempt can be retried.
func (s *Server) withIdempotency(ic *idemCache, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get(idemHeader)
		if key == "" {
			next(w, r)
			return
		}
		ck := r.Method + " " + r.URL.Path + "\x00" + key
		if e, ok := ic.get(ck); ok {
			// Replay the original result — NO side effect the second time.
			if e.ctype != "" {
				w.Header().Set("Content-Type", e.ctype)
			}
			w.Header().Set("Idempotency-Replayed", "true")
			w.WriteHeader(e.status)
			_, _ = w.Write(e.body)
			return
		}
		rec := &captureRecorder{ResponseWriter: w, status: http.StatusOK}
		next(rec, r)
		if rec.status >= 200 && rec.status < 300 {
			ic.put(ck, idemEntry{status: rec.status, ctype: rec.Header().Get("Content-Type"), body: rec.buf.Bytes()})
		}
	}
}

// captureRecorder tees the handler's response into a buffer (for caching) while
// still writing it through to the real client on the first call.
type captureRecorder struct {
	http.ResponseWriter
	status int
	wrote  bool
	buf    bytes.Buffer
}

func (c *captureRecorder) WriteHeader(code int) {
	if !c.wrote {
		c.status = code
		c.wrote = true
	}
	c.ResponseWriter.WriteHeader(code)
}

func (c *captureRecorder) Write(b []byte) (int, error) {
	if !c.wrote {
		c.status = http.StatusOK
		c.wrote = true
	}
	c.buf.Write(b)
	return c.ResponseWriter.Write(b)
}
