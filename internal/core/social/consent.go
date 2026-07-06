package social

import "time"

// ReceiveConsent decides whether an inbound share is ACCEPTED at ingest. It
// defaults to accepting shares from ACCEPTED FRIENDS ONLY; a share from a
// stranger or a per-peer-MUTED peer is REFUSED (VAL-SOC-011, ADR-T5-10, P18
// minimal consent).
func ReceiveConsent(from FriendState, muted bool) bool {
	return from == Accepted && !muted
}

// Handle is the ONLY identity surface exposed across the friend-visible privacy
// boundary (VAL-SOC-013): the dev id + display name — NEVER the profile, usage/
// snapshot, spend, other friends, or unshared authored recs. Identity.Resolve
// returns exactly this and nothing more.
type Handle struct {
	DevID string `json:"dev_id"`
	Name  string `json:"name"`
}

// Identity resolves a dev id to its friend-visible Handle. It is deliberately
// minimal: a friend has NO read path to any unshared surface through it
// (VAL-SOC-013). Names is the (DI-supplied) directory of display names; an
// unknown dev resolves to a Handle with an empty Name (dev-id only).
type Identity struct {
	Names map[string]string
}

// Resolve returns the friend-visible Handle for devID — dev id plus display name
// only.
func (id Identity) Resolve(devID string) Handle {
	return Handle{DevID: devID, Name: id.Names[devID]}
}

// CooldownGate silences a POST-DECLINE re-request issued within the config TTL
// (VAL-SOC-015): no oracle — the re-request is a silent client-side no-op INSIDE
// the window and PROCEEDS after it. now is injected for deterministic tests.
type CooldownGate struct {
	declinedAt map[string]time.Time
	ttl        time.Duration
}

// NewCooldownGate builds a gate with the given TTL (<=0 uses the 24h default).
func NewCooldownGate(ttl time.Duration) *CooldownGate {
	if ttl <= 0 {
		ttl = DefaultConfig().ReRequestCooldown
	}
	return &CooldownGate{declinedAt: make(map[string]time.Time), ttl: ttl}
}

// RecordDecline stamps the moment a decline happened for peer.
func (c *CooldownGate) RecordDecline(peer string, now time.Time) { c.declinedAt[peer] = now }

// AllowReRequest reports whether a re-request to peer is permitted now: true once
// the TTL has elapsed since the last decline (or if none was recorded). A
// disallowed re-request is a silent no-op at the call site — no oracle.
func (c *CooldownGate) AllowReRequest(peer string, now time.Time) bool {
	at, ok := c.declinedAt[peer]
	if !ok {
		return true
	}
	return now.Sub(at) >= c.ttl
}
