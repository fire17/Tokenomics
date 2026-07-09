package server

import (
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"tokenomics/internal/ca"
)

// RateConfig is a token-bucket rate limit: PerMinute tokens refill steadily and
// Burst is the bucket capacity (the number of requests allowed instantaneously).
type RateConfig struct {
	PerMinute int
	Burst     int
}

// Enabled reports whether the limit is active (a zero config disables it).
func (c RateConfig) Enabled() bool { return c.PerMinute > 0 && c.Burst > 0 }

// DefaultAgentRate is the per-certificate agent budget (DESIGN §11): 60 req/min,
// burst 20 (VAL-SEC-017).
var DefaultAgentRate = RateConfig{PerMinute: 60, Burst: 20}

// DefaultEnrollRate is the pre-cert enrollment budget (DESIGN §11): 5/min per
// source IP (VAL-SEC-018).
var DefaultEnrollRate = RateConfig{PerMinute: 5, Burst: 5}

// DefaultAdminRate is the per-session admin-plane budget (VAL-RATELIMIT-001: the
// admin plane is not unlimited). Generous so a real operator's UI never trips it,
// but it caps a runaway/compromised cookie session. Keyed per session cookie.
var DefaultAdminRate = RateConfig{PerMinute: 120, Burst: 40}

// maxRateKeys bounds the per-key bucket map so a flood of distinct keys (e.g.
// spoofed source IPs) cannot grow it without limit (P10/P16). At capacity the
// limiter fails CLOSED (VAL-RATELIMIT-001): only an IDLE (fully-refilled) key is
// reclaimed to admit a newcomer; if none is idle the request is DENIED rather
// than evicting an active key — so a distinct-key flood cannot earn a fresh full
// bucket by pushing out honest traffic.
const maxRateKeys = 8192

// rateLimiter is a keyed token-bucket limiter safe for concurrent use.
type rateLimiter struct {
	cfg   RateConfig
	now   func() time.Time
	mu    sync.Mutex
	seq   uint64
	items map[string]*rateBucket
}

type rateBucket struct {
	tokens   float64
	last     time.Time
	touchSeq uint64
}

func newRateLimiter(cfg RateConfig, now func() time.Time) *rateLimiter {
	if now == nil {
		now = time.Now
	}
	return &rateLimiter{cfg: cfg, now: now, items: make(map[string]*rateBucket)}
}

// allow consumes one token for key, returning ok, the remaining whole tokens in
// the bucket (X-RateLimit-Remaining), — when denied — the duration until the next
// token becomes available (the Retry-After hint), and the unix time at which the
// bucket refills to full (X-RateLimit-Reset). It fails CLOSED when the key map is
// saturated (see maxRateKeys); a DISABLED limiter still passes — an operator
// turning it off is intent, not a fault.
func (l *rateLimiter) allow(key string) (ok bool, remaining int, retryAfter time.Duration, reset int64) {
	if !l.cfg.Enabled() {
		return true, 0, 0, 0
	}
	ratePerSec := float64(l.cfg.PerMinute) / 60.0
	burst := float64(l.cfg.Burst)
	now := l.now()

	l.mu.Lock()
	defer l.mu.Unlock()

	b := l.items[key]
	if b == nil {
		if len(l.items) >= maxRateKeys && !l.evictIdleLocked(now, ratePerSec, burst) {
			// Fail CLOSED: saturated and no idle key to reclaim → deny the newcomer
			// rather than evict an active bucket (VAL-RATELIMIT-001).
			return false, 0, time.Second, now.Add(time.Second).Unix()
		}
		b = &rateBucket{tokens: burst, last: now}
		l.items[key] = b
	} else if elapsed := now.Sub(b.last).Seconds(); elapsed > 0 {
		b.tokens += elapsed * ratePerSec
		if b.tokens > burst {
			b.tokens = burst
		}
		b.last = now
	}
	l.seq++
	b.touchSeq = l.seq

	resetAt := func() int64 {
		full := (burst - b.tokens) / ratePerSec // seconds until the bucket refills
		return now.Add(time.Duration(full * float64(time.Second))).Unix()
	}
	if b.tokens >= 1 {
		b.tokens--
		return true, int(b.tokens), 0, resetAt()
	}
	// Deny: time until the bucket accrues one whole token.
	need := (1 - b.tokens) / ratePerSec
	ra := time.Duration(need * float64(time.Second))
	if ra < time.Second {
		ra = time.Second // Retry-After is whole seconds; never advertise 0
	}
	return false, 0, ra, resetAt()
}

// evictIdleLocked reclaims one IDLE bucket — one that, given the time elapsed
// since its last touch, has refilled to full capacity (so it is no longer being
// actively rate-limited). It NEVER evicts a bucket that is still drained, which is
// what keeps saturation fail-closed under an active flood rather than fail-open,
// while still letting the map self-heal as honest keys go quiet.
func (l *rateLimiter) evictIdleLocked(now time.Time, ratePerSec, burst float64) bool {
	for k, b := range l.items {
		if b.tokens+now.Sub(b.last).Seconds()*ratePerSec >= burst {
			delete(l.items, k)
			return true
		}
	}
	return false
}

// withRateLimit is the rate-limit middleware (DESIGN §11 chain: after request-id,
// before body-cap). Agent DATA routes are limited per certificate (VAL-SEC-017);
// the pre-cert enroll route is limited per source IP (VAL-SEC-018). Admin routes
// are untouched here (their token bucket rides the SEAM-AUTH admin plane).
func (s *Server) withRateLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case s.enrollLimit.cfg.Enabled() && isEnrollRoute(r):
			ok, remaining, ra, reset := s.enrollLimit.allow(sourceIP(r))
			setRateHeaders(w, s.enrollLimit.cfg.Burst, remaining, reset)
			if !ok {
				rejectRateLimited(w, r, ra)
				return
			}
		case s.agentLimit.cfg.Enabled() && isAgentRoute(r):
			ok, remaining, ra, reset := s.agentLimit.allow(agentRateKey(r))
			setRateHeaders(w, s.agentLimit.cfg.Burst, remaining, reset)
			if !ok {
				rejectRateLimited(w, r, ra)
				return
			}
		case s.adminLimit.cfg.Enabled() && isAdminMutation(r):
			// The cookie-session admin plane (VAL-RATELIMIT-001). Keyed per session
			// cookie (1:1 with a session/sub) — reads (all GET) and the mTLS agent +
			// header-auth dev seams carry no cookie and are untouched here.
			ok, remaining, ra, reset := s.adminLimit.allow(adminRateKey(r))
			setRateHeaders(w, s.adminLimit.cfg.Burst, remaining, reset)
			if !ok {
				rejectRateLimited(w, r, ra)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// setRateHeaders advertises the per-key budget so a client can self-throttle
// instead of discovering the limit only via a 429 (A1 gap#8: the limit was
// invisible). Limit is the bucket capacity (Burst); Remaining is the whole tokens
// left after this request; Reset is the unix second the bucket refills to full.
// None leaks another principal's state.
func setRateHeaders(w http.ResponseWriter, limit, remaining int, reset int64) {
	w.Header().Set("X-RateLimit-Limit", strconv.Itoa(limit))
	w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(remaining))
	if reset > 0 {
		w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(reset, 10))
	}
}

// isAdminMutation matches a state-changing (POST/PUT/DELETE/PATCH) request that
// carries a session cookie — i.e. a cookie-authed admin mutation. GET surfaces
// (the SSE streams /v1/fleet/events + /v1/nudge, static SPA assets, admin reads)
// are excluded by construction, so the rate limit never throttles a held stream
// or a page load. The mTLS agent + header-auth dev seams carry no cookie.
func isAdminMutation(r *http.Request) bool {
	switch r.Method {
	case http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch:
	default:
		return false
	}
	c, err := r.Cookie(sessionCookie)
	return err == nil && c.Value != ""
}

// adminRateKey isolates the admin token bucket per session cookie. isAdminMutation
// guarantees the cookie is present and non-empty.
func adminRateKey(r *http.Request) string {
	c, _ := r.Cookie(sessionCookie)
	return "sess:" + c.Value
}

func rejectRateLimited(w http.ResponseWriter, r *http.Request, retryAfter time.Duration) {
	secs := int(retryAfter.Seconds())
	if secs < 1 {
		secs = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	writeError(w, r, http.StatusTooManyRequests, "rate limit exceeded; retry after "+strconv.Itoa(secs)+"s")
}

// isEnrollRoute matches the pre-cert enrollment route (POST /v1/enroll only, NOT
// /v1/enroll/token which is an admin route).
func isEnrollRoute(r *http.Request) bool {
	return r.Method == http.MethodPost && r.URL.Path == "/v1/enroll"
}

// isAgentRoute matches the UNARY mTLS dev-agent routes carrying a per-cert
// request budget. The long-lived SSE stream /v1/nudge is deliberately EXCLUDED:
// it is one persistent connection, governed by the per-cert connection soft-cap
// (§11 conn caps), not the request-rate token bucket — rate-limiting it would
// wrongly throttle a device holding a single stream open.
func isAgentRoute(r *http.Request) bool {
	switch r.URL.Path {
	case "/v1/inbox", "/v1/outbox", "/v1/friends", "/v1/report", "/v1/desired", "/v1/trust", "/v1/renew":
		return true
	}
	return len(r.URL.Path) > len("/v1/skills/") && r.URL.Path[:len("/v1/skills/")] == "/v1/skills/"
}

// agentRateKey isolates the token bucket per certificate: the client-cert serial
// (mTLS), else the X-Dev-ID header (dev-auth seam), else the source IP. Per-cert
// keying is what makes one cert's overuse leave a second cert unaffected.
func agentRateKey(r *http.Request) string {
	if r.TLS != nil && len(r.TLS.PeerCertificates) > 0 {
		return "serial:" + ca.SerialHex(r.TLS.PeerCertificates[0])
	}
	if id := r.Header.Get("X-Dev-ID"); id != "" {
		return "dev:" + id
	}
	return "ip:" + sourceIP(r)
}

// sourceIP returns the request's source IP (host part of RemoteAddr).
func sourceIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
