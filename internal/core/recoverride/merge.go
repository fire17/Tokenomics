package recoverride

import "tokenomics/internal/core/snapshot"

// Origin records where a rec's EFFECTIVE status came from.
const (
	OriginDetected = "detected"
	OriginUser     = "user"
)

// Effective is the provenance-preserving resolution of one rec's status: BOTH the
// status detection found and the status that is effective after any user override,
// plus which of the two won (Origin) and the override itself when present. It never
// discards detection — Detected is always the honest detected state, so clearing an
// override reverts Effective to Detected exactly.
type Effective struct {
	ID        string    `json:"id"`
	Detected  string    `json:"detected"`           // StatusNotInstalled|StatusAvailable|StatusActive
	Effective string    `json:"effective"`          // detected, or the override's status
	Origin    string    `json:"origin"`             // OriginDetected|OriginUser
	Override  *Override `json:"override,omitempty"` // set iff the user overrode this rec

	// Unprobeable/UnprobedReason carry the snapshot's detection-honesty flags through
	// this surface: NO probe ran for this rec, so Detected="not-installed" means
	// "nothing looked", not "proven absent" (today: the placeholder method rec
	// 0shot-distilation). The status VOCABULARY is deliberately unchanged — Detected
	// still drives the active set and the economics exactly as before — but a consumer
	// can now tell an unproven absence from a proven one instead of rendering both as
	// a flat "not-installed". Both omitempty: a probed rec is byte-identical to before.
	Unprobeable    bool   `json:"unprobeable,omitempty"`
	UnprobedReason string `json:"unprobed_reason,omitempty"`
}

// Active reports whether the rec's EFFECTIVE status puts it in the active set —
// the single fact the compounding engine consumes (feed the true entries to
// engine.EffectiveMultiplier).
func (e Effective) Active() bool { return e.Effective == StatusActive }

// DetectedStatus maps a catalog entry's detection to a three-state status. Detection
// in this product is two-valued — a rec is Present (installed) or not — and a
// detected-present rec is treated as ACTIVE (the same basis currentOnSet uses for
// the CURRENT column). There is no detected "available-but-inactive": that state is
// only ever a user choice, which is exactly what the override store adds.
func DetectedStatus(e snapshot.CatalogEntry) string {
	if e.Present {
		return StatusActive
	}
	return StatusNotInstalled
}

// Resolve computes the effective status for a single detected status + optional
// override. The override, when present, WINS for the effective status and stamps
// Origin=user; detection is preserved in Detected regardless. A nil override yields
// Origin=detected with Effective==Detected.
func Resolve(id, detected string, ov *Override) Effective {
	eff := Effective{ID: id, Detected: detected, Effective: detected, Origin: OriginDetected}
	if ov != nil {
		eff.Effective = ov.Status
		eff.Origin = OriginUser
		o := *ov
		eff.Override = &o
	}
	return eff
}

// Merge resolves every catalog entry against the store, preserving catalog order.
// It is the one seam both frontends use so the TUI dot, the headless `recs status`,
// and the effective active set all agree on provenance.
func Merge(catalog []snapshot.CatalogEntry, s Store) []Effective {
	out := make([]Effective, 0, len(catalog))
	for _, e := range catalog {
		var ov *Override
		if o, ok := s.Get(e.ID); ok {
			o := o
			ov = &o
		}
		eff := Resolve(e.ID, DetectedStatus(e), ov)
		// Carry detection honesty through untouched: an unprobed rec's "not-installed"
		// is an UNPROVEN absence, and this surface now says so.
		eff.Unprobeable, eff.UnprobedReason = e.Unprobeable, e.UnprobedReason
		out = append(out, eff)
	}
	return out
}

// ActiveSet is the effective active recommendation set from a merge result — the
// map engine.EffectiveMultiplier consumes to recompute the headline × once user
// overrides are folded in, the persistent analog of the TUI's live SPACE toggle.
func ActiveSet(merged []Effective) map[string]bool {
	on := map[string]bool{}
	for _, m := range merged {
		if m.Active() {
			on[m.ID] = true
		}
	}
	return on
}
