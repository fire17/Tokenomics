package server

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"math"
	"net/http"
	"sort"
	"strconv"
	"time"

	"tokenomics/internal/store"
)

// fleetDevRow is one row of the paged fleet feed (VAL-FLEET-001; the heatboard
// projection). hostname is inventory-consent-gated and stripped for the
// Auditor principal (the PII carve-out), like the per-dev inventory read.
// The consent block, effective multiplier, rev drift, apply errors, and token
// weight back the tiles, DevDrawer, and off-states (VAL-FLEET-004/012/013);
// multiplier/tokens are OMITTED — never zero-filled — when the dev does not
// consent or has no report (honest-empty, P13/P18).
type fleetDevRow struct {
	DevID        string       `json:"dev_id"`
	Name         string       `json:"name,omitempty"`
	Status       string       `json:"status,omitempty"`
	OS           string       `json:"os,omitempty"`
	Arch         string       `json:"arch,omitempty"`
	Hostname     string       `json:"hostname,omitempty"`
	AgentVer     string       `json:"agent_ver,omitempty"`
	CLIVer       string       `json:"cli_ver,omitempty"`
	TeamID       string       `json:"team_id,omitempty"`
	EnrolledAt   string       `json:"enrolled_at,omitempty"`
	LastSeen     string       `json:"last_seen,omitempty"`
	Consents     consentInfo  `json:"consents"`
	Multiplier   *float64     `json:"multiplier_effective,omitempty"`
	Tokens30d    int64        `json:"tokens_30d,omitempty"`
	ActiveRecs   []string     `json:"active_recs,omitempty"`
	AppliedRev   string       `json:"applied_rev,omitempty"`
	DesiredRev   string       `json:"desired_rev,omitempty"`
	Drift        bool         `json:"drift"`
	ApplyErrors  []applyError `json:"apply_errors,omitempty"`
	LastReportAt string       `json:"last_report_at,omitempty"`
}

// handleFleetList answers GET /v1/fleet?cursor&limit — the paged DevState feed
// the SPA store hydrates from and refetches after an oversized SSE gap
// (VAL-SPA-018/025). Ordering is dev_id-ascending; `cursor` is the last dev_id
// of the previous page; the ETag covers the whole fleet content so a warm load
// can 304 (VAL-FLEET-002). The FIRST page (no cursor) additionally carries the
// cold-load `summary` block (RES-3b) so first paint never fetches all devs.
func (s *Server) handleFleetList(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapReadFleet)
	if !ok {
		return
	}
	devs, err := s.store.Devs(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "fleet read failed")
		return
	}
	sort.Slice(devs, func(i, j int) bool { return devs[i].DevID < devs[j].DevID })

	q := r.URL.Query()
	limit := 100
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 1000 {
			writeError(w, r, http.StatusBadRequest, "limit must be 1..1000")
			return
		}
		limit = n
	}
	cursor := q.Get("cursor")

	// One derivation pass over the whole fleet: rows project from it, the
	// summary aggregates it, and the ETag hashes it (so a multiplier/consent/
	// drift change is never masked behind a stale 304).
	derived := make(map[string]devDerived, len(devs))
	for _, d := range devs {
		derived[d.DevID] = s.deriveDev(r.Context(), d)
	}
	var summary *fleetSummary
	if cursor == "" {
		sm := s.buildFleetSummary(r.Context(), devs, derived)
		summary = &sm
	}

	h := sha256.New()
	for _, d := range devs {
		dd := derived[d.DevID]
		h.Write([]byte(d.DevID))
		h.Write([]byte{0})
		h.Write([]byte(d.Status))
		h.Write([]byte{0})
		h.Write([]byte(d.AgentVer))
		h.Write([]byte{0})
		h.Write([]byte(d.LastSeen.UTC().Format(time.RFC3339)))
		h.Write([]byte{0})
		h.Write([]byte(dd.Consents.Status))
		h.Write([]byte{0})
		var mbits [8]byte
		binary.LittleEndian.PutUint64(mbits[:], math.Float64bits(dd.Multiplier))
		h.Write(mbits[:])
		h.Write([]byte(dd.AppliedRev + "|" + dd.DesiredRev + "|" + dd.LastReportAt))
		h.Write([]byte{byte(len(dd.ApplyErrors))})
	}
	if summary != nil && summary.Freeze {
		h.Write([]byte("frozen"))
	}
	h.Write([]byte(cursor + "|" + strconv.Itoa(limit)))
	etag := `"fleet-` + hex.EncodeToString(h.Sum(nil))[:32] + `"`
	if match := r.Header.Get("If-None-Match"); match != "" && match == etag {
		w.Header().Set("ETag", etag)
		w.WriteHeader(http.StatusNotModified)
		return
	}

	start := 0
	if cursor != "" {
		for i, d := range devs {
			if d.DevID > cursor {
				start = i
				break
			}
			start = i + 1
		}
	}
	end := start + limit
	if end > len(devs) {
		end = len(devs)
	}

	rows := make([]fleetDevRow, 0, end-start)
	for _, d := range devs[start:end] {
		rows = append(rows, s.fleetRow(r, p, d, derived[d.DevID]))
	}
	next := ""
	if end < len(devs) && len(rows) > 0 {
		next = rows[len(rows)-1].DevID
	}

	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "no-cache")
	body := map[string]any{
		"devs":         rows,
		"etag":         etag,
		"generated_at": time.Now().UTC().Format(time.RFC3339),
	}
	if next != "" {
		body["next"] = next
	}
	if summary != nil {
		body["summary"] = summary
	}
	writeJSON(w, r, http.StatusOK, body)
}

// fleetRow projects one store.Dev (plus its shared derivation) onto the feed
// row, applying the hostname consent gate and the auditor PII carve-out.
func (s *Server) fleetRow(r *http.Request, p Principal, d store.Dev, dd devDerived) fleetDevRow {
	row := fleetDevRow{
		DevID:        d.DevID,
		Name:         d.Name,
		Status:       d.Status,
		OS:           d.OS,
		Arch:         d.Arch,
		AgentVer:     d.AgentVer,
		CLIVer:       d.CLIVer,
		TeamID:       d.TeamID,
		EnrolledAt:   d.EnrolledAt.UTC().Format(time.RFC3339),
		LastSeen:     d.LastSeen.UTC().Format(time.RFC3339),
		Consents:     dd.Consents,
		Tokens30d:    dd.Tokens,
		ActiveRecs:   dd.ActiveRecs,
		AppliedRev:   dd.AppliedRev,
		DesiredRev:   dd.DesiredRev,
		Drift:        dd.Drift,
		ApplyErrors:  dd.ApplyErrors,
		LastReportAt: dd.LastReportAt,
	}
	if dd.Multiplier > 0 {
		row.Multiplier = &dd.Multiplier
	}
	if d.Hostname != "" && !isAuditor(p) {
		if ok, err := s.store.HasConsent(r.Context(), d.DevID, store.ScopeInventory); err == nil && ok {
			row.Hostname = d.Hostname
		}
	}
	return row
}
