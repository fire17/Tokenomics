package server

import (
	"context"
	"net/http"

	"tokenomics/internal/sign"
	"tokenomics/internal/store"
	"tokenomics/internal/wire"
)

// Release publication + deployment (revamp B3 — close the server-driven update
// loop). The agent run loop converges on DesiredState.Release (a ROOT-signed
// ReleasePtr) and refuses any unsigned pointer (release_sig_invalid), but nothing
// on the server ever wrote that field. These two routes are the missing writers,
// deliberately SPLIT into two capabilities/steps:
//
//	(a) POST /v1/releases            — PUBLISH a signed release row (CapReleasePublish)
//	(b) POST /v1/releases/{v}/deploy — ATTACH it to desired state  (CapDeploy)
//
// The ROOT key is air-gapped by design: the offline sign ceremony produces the
// signed pointer blob; the server NEVER signs a release. Publish verifies the ROOT
// signature (sign.VerifyRelease) and stores the row; deploy pass-through-attaches
// the stored pointer to each targeted device's DesiredState, re-signing the unit
// envelope with the ONLINE sub-key (routine desired signing, like rollback).

// ---- (a) publish -----------------------------------------------------------

// publishReleaseReq is the POST /v1/releases body: an already-ROOT-signed release
// pointer. Sig unmarshals from base64 (the wire.ReleasePtr shape).
type publishReleaseReq struct {
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
	Ring    string `json:"ring"`
	Sig     []byte `json:"sig"` // ROOT ed25519 signature (base64 in JSON)
}

// handlePublishRelease answers POST /v1/releases. It requires CapReleasePublish.
// It VERIFIES the pointer's ROOT signature against the pinned trust anchor and
// REJECTS an invalid/unsigned one 400 (nothing stored); a valid pointer is stored
// as a durable release row (store.PutRelease) and audited via the bus. Publishing
// a release does NOT deploy it — a separate POST /v1/releases/{v}/deploy attaches
// it to desired state (distinct capability/step).
func (s *Server) handlePublishRelease(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapReleasePublish)
	if !ok {
		return
	}
	var body publishReleaseReq
	if err := decodeJSON(r, &body); err != nil {
		writeBodyError(w, r, err)
		return
	}
	if body.Version == "" || body.SHA256 == "" {
		writeError(w, r, http.StatusBadRequest, "version and sha256 are required")
		return
	}
	ptr := wire.ReleasePtr{Version: body.Version, SHA256: body.SHA256, Ring: body.Ring, Sig: body.Sig}

	// Verify the ROOT signature BEFORE storing — an unsigned/forged/sub-key-only
	// pointer is refused here (the same sign.VerifyRelease the agent runs), so a
	// compromised control plane cannot stage an unsigned release.
	ts := s.rootTrustStore()
	if len(ts.Keys) == 0 {
		writeError(w, r, http.StatusServiceUnavailable, "no ROOT trust anchor configured; cannot verify release")
		return
	}
	if err := sign.VerifyRelease(ptr, "", ts, s.now()); err != nil {
		writeError(w, r, http.StatusBadRequest, "release signature invalid: "+err.Error())
		return
	}

	if err := s.store.PutRelease(r.Context(), store.Release{
		Version: ptr.Version, SHA256: ptr.SHA256, Sig: ptr.Sig, Ring: ptr.Ring,
	}); err != nil {
		writeError(w, r, http.StatusInternalServerError, "release store failed")
		return
	}
	// Audit + admin SSE rail (no device is affected yet — no nudge). The ROOT sig is
	// never placed in an event payload (VAL-SAFETY-001).
	s.bus.publish(r.Context(), Event{
		Kind:   "release.publish",
		Actor:  p.Sub,
		Role:   string(p.Role),
		Target: ptr.Version,
		Detail: map[string]string{"version": ptr.Version, "ring": ptr.Ring, "sha256": ptr.SHA256},
		Audit:  true,
		Fleet:  true, FleetName: EventRelease,
		Payload: map[string]any{"version": ptr.Version, "ring": ptr.Ring, "published": true},
	})
	writeJSON(w, r, http.StatusOK, map[string]any{"published": true, "version": ptr.Version, "ring": ptr.Ring})
}

// ---- (b) deploy ------------------------------------------------------------

// deployReleaseReq is the POST /v1/releases/{v}/deploy body: the deploy target.
// Target defaults to "*" (fleet-wide, four-eyes).
type deployReleaseReq struct {
	Target string `json:"target,omitempty"`
}

// handleDeployRelease answers POST /v1/releases/{v}/deploy. It requires CapDeploy.
// It reads the PUBLISHED release row (404 if unpublished), builds a pass-through
// ReleasePtr, and attaches it to the targeted devices' DesiredState. A scoped
// (team/dev) target is authorized in-scope via CanTarget and applied immediately;
// a fleet-wide ("*") target is queued behind a distinct-approver four-eyes
// approval and applied only on co-sign (handleApprove → OpRelease).
func (s *Server) handleDeployRelease(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapDeploy)
	if !ok {
		return
	}
	version := r.PathValue("v")
	rel, err := s.store.Release(r.Context(), version)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "release not published")
		return
	}
	var body deployReleaseReq
	if r.ContentLength != 0 {
		if err := decodeJSON(r, &body); err != nil {
			writeBodyError(w, r, err)
			return
		}
	}
	target := body.Target
	if target == "" {
		target = "*"
	}
	if !validSelector(target) {
		writeError(w, r, http.StatusBadRequest, "target must be \"*\", \"team:<id>\" or \"dev:<id>\"")
		return
	}

	// Attaching a pointer re-signs each desired unit with the online sub-key; fail
	// closed if the server has no signing identity (VAL-SIGN-003).
	if s.signer == nil || !s.signer.Configured() {
		writeError(w, r, http.StatusServiceUnavailable, "no signing identity configured (cannot re-sign desired units)")
		return
	}

	// Fleet-wide four-eyes gate: queue a distinct-approver approval naming the
	// release + target; desired state does not move until the co-sign.
	if target == "*" {
		appr, err := s.store.CreateApproval(r.Context(), store.Approval{
			Kind:       store.OpRelease,
			Target:     "*",
			ApprovedBy: p.Sub,
			Payload:    map[string]string{"version": version, "target": target},
		})
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "approval create failed")
			return
		}
		writeJSON(w, r, http.StatusAccepted, map[string]any{
			"pending": true, "approval_id": appr.ID, "op": appr.Kind, "target": "*", "version": version,
			"note": "fleet-wide release deploy requires a distinct second approver (four-eyes)",
		})
		return
	}

	// Scoped deploy: authorize within the principal's team scope, then apply.
	if !p.CanTarget(CapDeploy, target) {
		writeError(w, r, http.StatusForbidden, "release target outside your team scope")
		return
	}
	// Fleet-wide-EFFECT gate (VAL-ROLL-010, the single chokepoint in
	// fleetwide.go): a scoped target (team:/dev:) whose RESOLVED member set
	// covers the whole addressable fleet is the same blast-radius op as "*" and
	// parks pending behind a DISTINCT second approver. The existing OpRelease
	// co-sign branch (handleApprove) reads Payload["target"] and applies to this
	// exact target.
	if s.fleetWideEffect(r.Context(), s.resolveMembers(r.Context(), target)) {
		appr, err := s.store.CreateApproval(r.Context(), store.Approval{
			Kind:       store.OpRelease,
			Target:     target,
			ApprovedBy: p.Sub,
			Payload:    map[string]string{"version": version, "target": target},
		})
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "approval create failed")
			return
		}
		writeJSON(w, r, http.StatusAccepted, map[string]any{
			"pending": true, "approval_id": appr.ID, "op": appr.Kind,
			"target": target, "version": version,
			"note": fleetWideNote,
		})
		return
	}
	reissued, err := s.applyReleasePointer(r.Context(), p.Sub, target, releasePtrOf(rel))
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "release deploy failed")
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{
		"deployed": true, "version": version, "ring": rel.Ring, "target": target, "reissued": reissued,
	})
}

// releasePtrOf builds the wire ReleasePtr pass-through from a stored release row.
func releasePtrOf(rel store.Release) wire.ReleasePtr {
	return wire.ReleasePtr{Version: rel.Version, SHA256: rel.SHA256, Ring: rel.Ring, Sig: rel.Sig}
}

// applyReleasePointer attaches ptr to every targeted device's DesiredState with a
// monotonically-bumped Version, re-signed by the online sub-key, and re-caches it
// (SetDesired recomputes the ETag so an agent's next GET /v1/desired sees the new
// pointer). It then emits ONE bus event: the durable audit row, the admin SSE
// rail, and a desired-changed nudge to each affected device so it re-pulls. It is
// shared by the scoped HTTP path and the fleet four-eyes co-sign. Returns the
// number of devices re-issued.
func (s *Server) applyReleasePointer(ctx context.Context, actor, target string, ptr wire.ReleasePtr) (int, error) {
	members := s.resolveMembers(ctx, target)
	reissued := 0
	for _, devID := range members {
		cur, _, err := s.store.Desired(ctx, devID)
		if err != nil {
			continue // no unit deployed to this device → nothing to attach to
		}
		next := cur
		p := ptr
		next.Release = &p
		next.Version = cur.Version + 1 // monotonic forward
		if err := s.signer.SignDesired(&next); err != nil {
			return reissued, err
		}
		if err := s.store.SetDesired(devID, next); err != nil {
			return reissued, err
		}
		if err := s.store.SetDesiredVersion(ctx, devID, next.Version); err != nil {
			return reissued, err
		}
		reissued++
	}
	// One publish: durable audit (release.deploy) + admin SSE rail + a
	// desired-changed nudge to each affected device (re-pull GET /v1/desired).
	s.bus.publish(ctx, Event{
		Kind:   "release.deploy",
		Actor:  actor,
		Role:   "system",
		Target: target,
		Detail: map[string]string{"version": ptr.Version, "ring": ptr.Ring, "sha256": ptr.SHA256},
		Audit:  true,
		Fleet:  true, FleetName: EventRelease,
		Payload:      map[string]any{"version": ptr.Version, "ring": ptr.Ring, "target": target, "reissued": reissued},
		NudgeDevs:    members,
		NudgeName:    wire.EventDesiredChanged,
		NudgePayload: map[string]string{"op": "release", "version": ptr.Version},
	})
	return reissued, nil
}

// applyFreezeRef attaches ref to EVERY device's DesiredState.Freeze with a
// monotonically-bumped Version, re-signed by the online sub-key, and re-caches it
// so the next GET /v1/desired carries the freeze. This is the durable agent-facing
// half of the kill-switch: the freeze SSE broadcast wakes connected agents, but
// the signed desired unit is what a reconnecting or polling `agent run` reads to go
// read-only. The FreezeRef TTL bounds the honor window (fail-safe resume), so no
// explicit unfreeze/clear is required — the field lingers harmlessly once expired.
//
// Additive + best-effort: a per-device re-sign/cache failure is skipped (the freeze
// still broadcasts and the four-eyes audit row is already written), and OLD agents
// simply ignore the new field. Returns the number of devices re-issued.
func (s *Server) applyFreezeRef(ctx context.Context, ref wire.FreezeRef) int {
	members := s.resolveMembers(ctx, "*")
	reissued := 0
	for _, devID := range members {
		cur, _, err := s.store.Desired(ctx, devID)
		if err != nil {
			continue // no unit deployed to this device → nothing to attach to
		}
		next := cur
		f := ref
		next.Freeze = &f
		next.Version = cur.Version + 1 // monotonic forward → agents re-pull
		if err := s.signer.SignDesired(&next); err != nil {
			continue
		}
		if err := s.store.SetDesired(devID, next); err != nil {
			continue
		}
		_ = s.store.SetDesiredVersion(ctx, devID, next.Version)
		reissued++
	}
	return reissued
}

// rootTrustStore builds a sign.TrustStore holding the pinned ROOT verify keys the
// server was configured with (Config.RootPub). VerifyRelease treats a zero
// NotAfter as non-expiring — the pinned anchor, matching the enroll-time handout.
func (s *Server) rootTrustStore() sign.TrustStore {
	keys := make([]wire.KeyRef, 0, len(s.rootPub))
	for _, k := range s.rootPub {
		keys = append(keys, wire.KeyRef{Pub: []byte(k), Role: sign.RoleRoot})
	}
	return sign.TrustStore{Keys: keys}
}
