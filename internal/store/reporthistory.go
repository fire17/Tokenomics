package store

import (
	"context"
	"time"
)

// LatestReportBefore returns the device's newest report whose GeneratedAt is
// at or before cutoff — the prior-period baseline the fleet summary's
// `aggregate_multiplier_prior` is computed from (RES-3b / VAL-FLEET-007).
// The (dev_id, generated_at) natural key retains report history, so "prior"
// is real recorded data, never an extrapolation. ErrNotFound when the device
// has no report that old.
func (m *Memory) LatestReportBefore(ctx context.Context, devID string, cutoff time.Time) (Report, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var best Report
	found := false
	for k, r := range m.reports {
		if k.dev != devID || r.GeneratedAt.After(cutoff) {
			continue
		}
		if !found || r.GeneratedAt.After(best.GeneratedAt) ||
			(r.GeneratedAt.Equal(best.GeneratedAt) && r.ReceivedAt.After(best.ReceivedAt)) {
			best = r
			found = true
		}
	}
	if !found {
		return Report{}, ErrNotFound
	}
	return best, nil
}

// ClearFleet empties the seeded device fleet (devs, consents, reports, desired
// units, skills) while keeping signing keys, configs, and admin state intact.
// It exists for the 0-devs onboarding empty-state evidence (VAL-FLEET-015) —
// a dev/test seam, not a production operation.
func (f *Fixture) ClearFleet() {
	m := f.Store
	m.mu.Lock()
	defer m.mu.Unlock()
	m.devs = map[string]Dev{}
	m.consents = map[string][]Consent{}
	m.reports = map[reportKey]Report{}
	m.desired = map[string]desiredEntry{}
	m.skillRefs = map[string][]SkillRef{}
}
