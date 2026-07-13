package server

import (
	"math"
	"net/http"
	"strconv"
	"strings"

	"tokenomics/internal/store"
)

// Org-settings routes (mission-003, VAL-ORG-001..006). One value, two write
// paths split by BLAST RADIUS:
//
//   GET  /v1/org/settings   CapReadFleet — the whole singleton (sso, branding,
//                           retention, defaults). Documented fresh-server defaults,
//                           never an empty object; audit_days is not served (FORK-6).
//   PUT  /v1/org/settings   CapSetOrgDefault — branding applies DIRECTLY; the
//                           SENSITIVE set (sso/retention/defaults) parks 202-pending
//                           behind a DISTINCT second approver (four-eyes), mirroring
//                           handleSetOrgDefault. A mixed PUT is rejected 4xx with no
//                           partial apply.
//
// READ CAPABILITY (VAL-CROSS-003): the settings — INCLUDING the sso block — require
// only CapReadFleet, so a Viewer or Auditor MAY read the sso block. That is safe by
// construction: the sso block is provider/issuer/client_id ONLY, with NO client
// secret on the type or the wire (FORK-7, VAL-ORG-006). SSO discovery metadata is
// not a credential; the real SSO-secret custody is a future mission (VAL-ORG-006
// scope note). Every served field is enforced by something — retention drives the
// live sweeper windows (VAL-ORG-005A/B), defaults bite at provision/enroll
// (VAL-ORG-004) — so nothing here governs nothing (VAL-ORG-001).

// putOrgSettingsReq is the PUT body. Every section is a POINTER so the handler can
// tell a section that was TOUCHED (non-nil) from one merely absent, which is how
// the sensitivity split and the mixed-PUT rejection are decided. decodeJSON
// DisallowUnknownFields, so an attempt to set an sso `client_secret` (or any
// unknown key) is REJECTED 400 — never silently stored (VAL-ORG-006).
type putOrgSettingsReq struct {
	SSO       *store.OrgSSO       `json:"sso,omitempty"`
	Branding  *store.OrgBranding  `json:"branding,omitempty"`
	Retention *store.OrgRetention `json:"retention,omitempty"`
	Defaults  *store.OrgDefaults  `json:"defaults,omitempty"`
}

// handleGetOrgSettings answers GET /v1/org/settings. Requires CapReadFleet (see the
// read-capability note above). A fresh server returns store.DefaultOrgSettings()
// (90/90-day retention, viewer provision default, usage-sharing OFF) — the four
// top-level sections are always present, never an empty object (VAL-ORG-001).
func (s *Server) handleGetOrgSettings(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}
	settings, err := s.store.OrgSettings(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "org settings read failed")
		return
	}
	writeJSON(w, r, http.StatusOK, settings)
}

// handlePutOrgSettings answers PUT /v1/org/settings. Requires CapSetOrgDefault.
// Branding is non-sensitive and applies directly (persisted, 200). The sensitive
// set (sso/retention/defaults) is fleet-affecting and parks 202 {pending,
// approval_id} behind a DISTINCT approver (VAL-ORG-002/003). A PUT that touches
// BOTH halves is rejected 4xx with NO partial apply — the sensitivity split is a
// server rule, not the caller's to straddle.
func (s *Server) handlePutOrgSettings(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapSetOrgDefault)
	if !ok {
		return
	}
	var body putOrgSettingsReq
	if err := decodeJSON(r, &body); err != nil {
		writeBodyError(w, r, err)
		return
	}

	sensitive := body.SSO != nil || body.Retention != nil || body.Defaults != nil
	branding := body.Branding != nil
	switch {
	case !sensitive && !branding:
		writeError(w, r, http.StatusBadRequest, "no settings fields provided")
		return
	case sensitive && branding:
		// The split is enforced, not negotiated: a mixed PUT would either apply the
		// branding half while the sensitive half is still pending (a partial apply) or
		// silently drop it. Both are dishonest, so the whole request is refused.
		writeError(w, r, http.StatusBadRequest,
			"mixed update: branding applies directly but sso/retention/defaults require four-eyes; send them in separate PUTs")
		return
	case branding:
		s.putBrandingDirect(w, r, p, *body.Branding)
		return
	default:
		s.putSensitivePending(w, r, p, body)
	}
}

// putBrandingDirect applies the non-sensitive branding change immediately. The
// accent/ink pair is validated against the WCAG AA 4.5:1 contrast floor before it
// persists — an unreadable chip never ships (VAL-ORG-002). Branding merges onto
// the current singleton so it does not disturb sso/retention/defaults.
func (s *Server) putBrandingDirect(w http.ResponseWriter, r *http.Request, p Principal, b store.OrgBranding) {
	if b.Accent != "" && b.Ink != "" {
		ratio, err := contrastRatio(b.Accent, b.Ink)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "branding_invalid_color: "+err.Error())
			return
		}
		if ratio < wcagAAContrast {
			writeError(w, r, http.StatusBadRequest,
				"branding_low_contrast: accent/ink pair is "+strconv.FormatFloat(ratio, 'f', 2, 64)+":1, below the 4.5:1 floor")
			return
		}
	}
	cur, err := s.store.OrgSettings(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "org settings read failed")
		return
	}
	cur.Branding = b
	cur.UpdatedBy = p.Sub
	if err := s.store.SetOrgSettings(r.Context(), cur); err != nil {
		writeError(w, r, http.StatusInternalServerError, "org settings write failed")
		return
	}
	s.audit(r, p.Sub, p.Role, "org.settings.branding", b.ID, "name="+b.Name)
	writeJSON(w, r, http.StatusOK, map[string]any{"applied": true, "branding": cur.Branding})
}

// putSensitivePending parks a sensitive org-settings change (sso/retention/
// defaults) behind four-eyes: it validates the delta, creates a PENDING approval
// carrying ONLY the touched sections, and returns 202 — the change does NOT reach
// GET /v1/org/settings until a DISTINCT approver co-signs (VAL-ORG-003, the effect
// applies in store.applyOpLocked on co-sign). Self-approval and expired approvals
// are refused by the shared approve path (handleApprove/ResolveApproval).
func (s *Server) putSensitivePending(w http.ResponseWriter, r *http.Request, p Principal, body putOrgSettingsReq) {
	if body.Retention != nil {
		if body.Retention.UsageDays < 0 || body.Retention.MessagesDays < 0 {
			writeError(w, r, http.StatusBadRequest, "retention_invalid: usage_days and messages_days must be ≥ 0")
			return
		}
	}
	payload, err := store.MarshalPendingOrgSettings(body.SSO, body.Retention, body.Defaults)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "settings encode failed")
		return
	}
	appr, err := s.store.CreateApproval(r.Context(), store.Approval{
		Kind:       store.OpOrgSettingsSet,
		Target:     "*",
		ApprovedBy: p.Sub,
		Payload:    map[string]string{"settings": payload},
	})
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "approval create failed")
		return
	}
	// No apply here: the sensitive change is queued only. The retention sweeper (and
	// GET) pick up the new values only after the distinct co-sign lands the change in
	// the store; the message/report windows then move on the next sweep tick.
	writeJSON(w, r, http.StatusAccepted, map[string]any{
		"pending": true, "approval_id": appr.ID, "op": appr.Kind,
	})
}

// ---- WCAG AA contrast (branding validation) --------------------------------

// wcagAAContrast is the WCAG 2.1 AA contrast floor for normal text — a branding
// accent/ink pair below it renders an unreadable chip and is rejected.
const wcagAAContrast = 4.5

// contrastRatio returns the WCAG contrast ratio between two "#rrggbb" colors,
// (Llight+0.05)/(Ldark+0.05) over relative luminance. It errors on a malformed
// hex so a bad color is a clean 400, not a silent pass.
func contrastRatio(a, b string) (float64, error) {
	la, err := relLuminance(a)
	if err != nil {
		return 0, err
	}
	lb, err := relLuminance(b)
	if err != nil {
		return 0, err
	}
	hi, lo := la, lb
	if lo > hi {
		hi, lo = lo, hi
	}
	return (hi + 0.05) / (lo + 0.05), nil
}

// relLuminance computes the WCAG relative luminance of a "#rrggbb" color.
func relLuminance(hex string) (float64, error) {
	h := strings.TrimPrefix(strings.TrimSpace(hex), "#")
	if len(h) != 6 {
		return 0, errNotHexColor(hex)
	}
	v, err := strconv.ParseUint(h, 16, 32)
	if err != nil {
		return 0, errNotHexColor(hex)
	}
	r := linearize(float64((v>>16)&0xff) / 255)
	g := linearize(float64((v>>8)&0xff) / 255)
	b := linearize(float64(v&0xff) / 255)
	return 0.2126*r + 0.7152*g + 0.0722*b, nil
}

// linearize converts one sRGB channel (0..1) to linear light for luminance.
func linearize(c float64) float64 {
	if c <= 0.03928 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

func errNotHexColor(s string) error { return &colorError{s} }

type colorError struct{ v string }

func (e *colorError) Error() string { return "not a #rrggbb color: " + e.v }
