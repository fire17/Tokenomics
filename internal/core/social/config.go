package social

import "time"

// Config carries T5's anti-abuse + retention knobs as CONFIG KEYS with
// quantified defaults (VAL-SOC-014, VAL-IMPORT-015, VAL-IMPORT-022) — never
// hardcoded literals at the enforcement sites. The friend-request / share rate
// limits are enforced by spine's per-cert token bucket; social reads the same
// keys so the client fast-path and the server agree.
type Config struct {
	// Friend-request limits (per cert): <= 20/day, burst 5.
	FriendRequestsPerDay int
	FriendRequestBurst   int
	// Share limits (per cert): <= 60/day, burst 10; per-peer <= 10/hour.
	SharesPerDay        int
	ShareBurst          int
	PerPeerSharePerHour int
	// ReRequestCooldown silences a re-request issued within this window after a
	// decline (VAL-SOC-015).
	ReRequestCooldown time.Duration
	// PlausibilityCeiling emits a review WARNING (not a reject) when an imported
	// rec's EffectiveMultiplier exceeds it (VAL-IMPORT-015).
	PlausibilityCeiling float64
	// Import audit retention: prune imports.json to the NEWER of these bounds —
	// whichever prunes first (VAL-IMPORT-022).
	ImportRetentionEntries int
	ImportRetentionDays    int
}

// DefaultConfig returns the quantified defaults the contract pins (VAL-SOC-014,
// VAL-IMPORT-015/022). These are the single source of the numeric floors; every
// enforcement site reads them (or a config override), never a literal.
func DefaultConfig() Config {
	return Config{
		FriendRequestsPerDay:   20,
		FriendRequestBurst:     5,
		SharesPerDay:           60,
		ShareBurst:             10,
		PerPeerSharePerHour:    10,
		ReRequestCooldown:      24 * time.Hour,
		PlausibilityCeiling:    5.0,
		ImportRetentionEntries: 1000,
		ImportRetentionDays:    180,
	}
}
