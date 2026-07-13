package server

import "context"

// The fleet-wide-EFFECT four-eyes gate (mission-003, VAL-ROLL-010 — the
// security crux). Four-eyes historically fired on the LITERAL selector
// `target == "*"`, tested independently in five handlers. That literal test is
// the ONLY brake: Principal.CanTarget returns true for ANY target once the
// principal has fleet scope, so the moment `team:<org-default>` (VAL-TEAM-006),
// `tag:`/`seg:` selectors, pct:1.0 rings, or a full-roster bulk set can RESOLVE
// to every device, a single approver could reach the entire fleet without ever
// typing "*".
//
// THE RULE, implemented ONCE at the resolve layer and never re-derived per
// handler: a mutation whose RESOLVED member set covers the ENTIRE addressable
// fleet has fleet-wide effect and parks pending behind a DISTINCT second
// approver, exactly as the literal "*" does. The threshold is EQUALITY — the
// set must cover every enrolled device; one device short does NOT park (the
// rule is a rule, not a rounding). Callers state the rule in the 202 response
// via fleetWideNote.
//
// Call sites (every mutation route that can resolve to more than one device):
//   - POST /v1/deploy                  rbac_ops.go (scoped target path)
//   - POST /v1/assignments             assignments.go (single-dev path; "*" is
//     already the literal four-eyes branch)
//   - POST /v1/releases/{v}/deploy     release_publish.go (scoped target path)
//   - PUT /v1/configs/{id}/default ·
//     DELETE /v1/configs/default       configs.go — definitionally fleet-wide;
//     they queue four-eyes UNCONDITIONALLY (Target "*"), the gate's maximal case
//   - POST /v1/rollouts                rollout.go — W-ROLL wires this call site
//     when it lands pct/tag:/seg: rings (this function is the one it calls)
//   - POST /v1/fleet/bulk/*            segments.go stubs — W-FLEET-SCOPE wires
//     the resolved dev_id[] through this gate
//   - POST /v1/freeze                  unconditionally four-eyed already (safe)

// fleetWideNote is the client-visible statement of the rule, carried on every
// 202 the gate parks (VAL-ROLL-010: the rule is stated in code AND in the
// response).
const fleetWideNote = "target resolves to the entire addressable fleet; a distinct second approver is required (four-eyes)"

// fleetWideEffect reports whether resolved — a mutation's member set resolved
// against live fleet membership at gate-decision time — covers the whole
// addressable fleet (every enrolled device row). An empty fleet is never
// fleet-wide (there is nothing to protect). A store error FAILS CLOSED (treated
// as fleet-wide): when the blast radius cannot be proven scoped, park it behind
// the second approver rather than let it through.
func (s *Server) fleetWideEffect(ctx context.Context, resolved []string) bool {
	devs, err := s.store.Devs(ctx)
	if err != nil {
		return true // fail closed — unprovable scope is treated as fleet-wide
	}
	if len(devs) == 0 {
		return false
	}
	set := make(map[string]bool, len(resolved))
	for _, id := range resolved {
		set[id] = true
	}
	for _, d := range devs {
		if !set[d.DevID] {
			return false // one device short of the fleet does NOT park
		}
	}
	return true
}
