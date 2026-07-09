package server

import (
	"context"
	"encoding/base64"
	"net/http"

	"tokenomics/internal/sign"
	"tokenomics/internal/store"
	"tokenomics/internal/wire"
)

// Release-pointer publication (revamp B3 — close the server-driven update loop).
// The agent run loop converges on DesiredState.Release (a ROOT-signed ReleasePtr)
// and refuses any unsigned pointer (release_sig_invalid), but NOTHING on the
// server ever wrote that field — the whole self-update pipeline silently no-oped.
// This route is the missing writer.
//
// The ROOT key is air-gapped by design (the offline sign ceremony produces the
// signed pointer blob); the server NEVER signs a release. It ACCEPTS an
// already-ROOT-signed ReleasePtr, VERIFIES the signature against the pinned ROOT
// trust anchor (sign.VerifyRelease — the same check the agent runs), and only then
// attaches it to each targeted device's DesiredState, re-signing the unit envelope
// with the ONLINE sub-key (routine desired-state signing, exactly like rollback).
// A fleet-wide ("*") publish is four-eyes-gated (VAL-RBAC-003/004): it is queued
// behind a distinct-approver approval and does not touch desired state until the
// co-sign (handleApprove → OpRelease).

// publishReleaseReq is the POST /v1/releases body: an already-ROOT-signed release
// pointer plus the deploy target. Sig unmarshals from base64 (the wire.ReleasePtr
// shape). Target defaults to "*" (fleet-wide, four-eyes).
type publishReleaseReq struct {
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
	Ring    string `json:"ring"`
	Sig     []byte `json:"sig"` // ROOT ed25519 signature (base64 in JSON)
	Target  string `json:"target,omitempty"`
}

// handlePublishRelease answers POST /v1/releases. It requires CapDeploy. It
// verifies the pointer's ROOT signature and REJECTS an invalid/unsigned one with
// 400 (nothing is stored). A scoped (team/dev) target is authorized in-scope via
// CanTarget and applied immediately; a fleet-wide ("*") target is queued behind a
// distinct-approver four-eyes approval and applied only on co-sign.
func (s *Server) handlePublishRelease(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapDeploy)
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
	target := body.Target
	if target == "" {
		target = "*"
	}
	if !validSelector(target) {
		writeError(w, r, http.StatusBadRequest, "target must be \"*\", \"team:<id>\" or \"dev:<id>\"")
		return
	}

	// Attaching a pointer re-signs each desired unit with the online sub-key; fail
	// closed if the server has no signing identity rather than emit an unsigned unit
	// the agent would (correctly) reject (VAL-SIGN-003).
	if s.signer == nil || !s.signer.Configured() {
		writeError(w, r, http.StatusServiceUnavailable, "no signing identity configured (cannot re-sign desired units)")
		return
	}

	ptr := wire.ReleasePtr{Version: body.Version, SHA256: body.SHA256, Ring: body.Ring, Sig: body.Sig}

	// Verify the ROOT signature against the pinned trust anchor BEFORE anything is
	// stored. An unsigned/forged/sub-key-only pointer is refused here (the same
	// sign.VerifyRelease the agent runs) — a compromised control plane cannot inject
	// an unsigned release.
	ts := s.rootTrustStore()
	if len(ts.Keys) == 0 {
		writeError(w, r, http.StatusServiceUnavailable, "no ROOT trust anchor configured; cannot verify release")
		return
	}
	if err := sign.VerifyRelease(ptr, "", ts, s.now()); err != nil {
		writeError(w, r, http.StatusBadRequest, "release signature invalid: "+err.Error())
		return
	}

	// Fleet-wide four-eyes gate: queue a distinct-approver approval carrying the
	// (already-verified) pointer; desired state does not move until the co-sign.
	if target == "*" {
		appr, err := s.store.CreateApproval(r.Context(), store.Approval{
			Kind:       store.OpRelease,
			Target:     "*",
			ApprovedBy: p.Sub,
			Payload:    releasePtrToPayload(ptr),
		})
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "approval create failed")
			return
		}
		writeJSON(w, r, http.StatusAccepted, map[string]any{
			"pending": true, "approval_id": appr.ID, "op": appr.Kind, "target": "*",
			"note": "fleet-wide release requires a distinct second approver (four-eyes)",
		})
		return
	}

	// Scoped release: authorize within the principal's team scope, then apply.
	if !p.CanTarget(CapDeploy, target) {
		writeError(w, r, http.StatusForbidden, "release target outside your team scope")
		return
	}
	reissued, err := s.applyReleasePointer(r.Context(), p.Sub, target, ptr)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "release publish failed")
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{
		"published": true, "version": ptr.Version, "ring": ptr.Ring, "target": target, "reissued": reissued,
	})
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
	// One publish: durable audit (release.publish) + admin SSE rail + a
	// desired-changed nudge to each affected device (re-pull GET /v1/desired). The
	// pointer's SHA256/version are non-secret; the ROOT sig is never placed in an
	// event payload (VAL-SAFETY-001).
	s.bus.publish(ctx, Event{
		Kind:   "release.publish",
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

// releasePtrToPayload / releasePtrFromPayload marshal a ReleasePtr across a
// four-eyes approval (Payload is map[string]string), base64-encoding the ROOT sig.
func releasePtrToPayload(ptr wire.ReleasePtr) map[string]string {
	return map[string]string{
		"version": ptr.Version,
		"sha256":  ptr.SHA256,
		"ring":    ptr.Ring,
		"sig":     base64.StdEncoding.EncodeToString(ptr.Sig),
	}
}

func releasePtrFromPayload(pl map[string]string) (wire.ReleasePtr, error) {
	sig, err := base64.StdEncoding.DecodeString(pl["sig"])
	if err != nil {
		return wire.ReleasePtr{}, err
	}
	return wire.ReleasePtr{Version: pl["version"], SHA256: pl["sha256"], Ring: pl["ring"], Sig: sig}, nil
}
