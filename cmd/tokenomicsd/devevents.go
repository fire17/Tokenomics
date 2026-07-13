package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"tokenomics/internal/core/policy"
	"tokenomics/internal/server"
	"tokenomics/internal/store"
)

// devEventsReq drives the admin fleet-events hub from a test harness: publish
// `count` copies of `event` (with `data`), or — for fleet-tile floods — spread
// `count` patches round-robin over `devs` synthetic dev ids so the SPA's
// coalescing queue and keep-latest-per-dev semantics are exercised through the
// REAL server + SSE path (SPA-020/021/025/026 evidence).
type devEventsReq struct {
	Event string          `json:"event"`
	Data  json.RawMessage `json:"data,omitempty"`
	Count int             `json:"count,omitempty"`
	Devs  int             `json:"devs,omitempty"`
	// PaceEveryN sleeps ~1ms every N publishes so a large flood is not dropped
	// wholesale by the hub's slow-consumer policy before reaching the client.
	PaceEveryN int `json:"pace_every_n,omitempty"`
	// SeedSkill adds a skill blob to a device's roster (markdown-sanitization
	// evidence needs a hostile blob served by the REAL CAS route).
	SeedSkill *struct {
		DevID   string `json:"dev_id"`
		Name    string `json:"name"`
		Harness string `json:"harness"`
		Content string `json:"content"`
	} `json:"seed_skill,omitempty"`
	// SeedReport upserts a per-dev report through the store (the same table
	// POST /v1/report ingests into) and fires the production fleet-tile +
	// fleet-summary emitters — so heatboard evidence (VAL-FLEET-005/010) can
	// change a REAL server value without an mTLS agent identity.
	SeedReport *struct {
		DevID       string  `json:"dev_id"`
		GeneratedAt string  `json:"generated_at,omitempty"` // RFC3339; default now
		Rev         string  `json:"rev,omitempty"`
		EffCurrent  float64 `json:"eff_current"`
		EffDesired  float64 `json:"eff_desired,omitempty"`
		Tokens      int64   `json:"tokens,omitempty"` // usage weight (one synthetic row)
		// Model names the synthetic usage row's model (default "seed-model", which is
		// unpriced → the per-dev cost is honestly OMITTED, exercising the "—" path,
		// VAL-FLEET-029). Set a priced model (e.g. "opus") to exercise a present cost.
		Model string `json:"model,omitempty"`
		// Grant grants the listed consent scopes on the dev before the upsert so the
		// seeded usage/compliance actually surfaces on the inventory read (there is no
		// admin grant-on-behalf route; this is a dev-only test seam).
		Grant  []string `json:"grant,omitempty"`
		PerRec []struct {
			ID       string `json:"id"`
			Detected bool   `json:"detected"`
			Err      string `json:"err,omitempty"`
		} `json:"per_rec,omitempty"`
	} `json:"seed_report,omitempty"`
	// DropSSE force-closes all live fleet-events streams (server-side reset)
	// so client reconnect/backoff/resume behavior can be driven for real.
	DropSSE bool `json:"drop_sse,omitempty"`
}

// devEvents mounts the --dev-events test seam (like --dev-sso / --dev-auth: a
// dev-only stand-in, NOT for production). POST /dev-events/emit publishes into
// the same eventHub the SSE handler streams from.
func devEvents(srv *server.Server, mem *store.Memory) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var req devEventsReq
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
			http.Error(w, "bad body: "+err.Error(), http.StatusBadRequest)
			return
		}
		if req.DropSSE {
			n := srv.DropFleetStreams()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"dropped": n})
			return
		}
		if req.SeedSkill != nil {
			sha, err := mem.AddSkill(req.SeedSkill.DevID, req.SeedSkill.Name,
				req.SeedSkill.Harness, []byte(req.SeedSkill.Content))
			if err != nil {
				http.Error(w, "seed skill: "+err.Error(), http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"sha256": sha})
			return
		}
		if req.SeedReport != nil {
			sr := req.SeedReport
			genAt := time.Now().UTC()
			if sr.GeneratedAt != "" {
				t, err := time.Parse(time.RFC3339, sr.GeneratedAt)
				if err != nil {
					http.Error(w, "seed report: bad generated_at: "+err.Error(), http.StatusBadRequest)
					return
				}
				genAt = t.UTC()
			}
			rep := store.Report{
				DevID:       sr.DevID,
				Rev:         sr.Rev,
				GeneratedAt: genAt,
				EffCurrent:  sr.EffCurrent,
				EffDesired:  sr.EffDesired,
				ReceivedAt:  time.Now().UTC(),
				// TAINTED AT WRITE (VAL-RCPT-008, D-002): this report was typed into a dev
				// seam, not measured on a device. The taint is PERSISTED with the row (a
				// boot flag would be laundered away by the next restart), so every money /
				// savings / anomaly reader can exclude it and say that it did.
				Synthetic: true,
			}
			if sr.EffCurrent > 0 && sr.EffDesired > 0 {
				rep.DeltaRatio = sr.EffDesired / sr.EffCurrent
			}
			if sr.Tokens > 0 {
				model := sr.Model
				if model == "" {
					model = "seed-model" // unpriced by default → honest "—" cost path
				}
				rep.Usage = []store.UsageRow{{Model: model, InputTokens: sr.Tokens}}
			}
			for _, scope := range sr.Grant {
				if err := mem.GrantConsent(r.Context(), sr.DevID, scope); err != nil {
					http.Error(w, "seed report: grant "+scope+": "+err.Error(), http.StatusBadRequest)
					return
				}
			}
			if len(sr.PerRec) > 0 {
				brief := &policy.ReconcileBrief{
					PolicyRev: sr.Rev, AppliedRev: sr.Rev,
					EffCurrent: sr.EffCurrent, EffDesired: sr.EffDesired,
				}
				for _, pr := range sr.PerRec {
					brief.PerRec = append(brief.PerRec, policy.RecOutcome{
						ID: pr.ID, Detected: pr.Detected, Err: pr.Err,
					})
				}
				rep.Reconcile = brief
			}
			if _, err := mem.UpsertReport(r.Context(), rep); err != nil {
				http.Error(w, "seed report: "+err.Error(), http.StatusBadRequest)
				return
			}
			// Fire the PRODUCTION emitters — the same path real ingest takes.
			srv.PublishDevPatch(r.Context(), sr.DevID)
			srv.PublishFleetSummaryEvent(r.Context())
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"seeded": sr.DevID})
			return
		}
		if req.Event == "" {
			http.Error(w, "event required", http.StatusBadRequest)
			return
		}
		count := req.Count
		if count <= 0 {
			count = 1
		}
		var lastID int64
		for i := 0; i < count; i++ {
			var payload any
			switch {
			case req.Devs > 0:
				// Synthetic per-dev patch: dev id round-robins, n increases — the
				// LATEST n per dev is what a coalescing client must show.
				payload = map[string]any{
					"dev_id": fmt.Sprintf("flood-dev-%03d", i%req.Devs),
					"n":      i,
				}
			case len(req.Data) > 0:
				payload = json.RawMessage(req.Data)
			default:
				payload = map[string]any{"i": i}
			}
			lastID = srv.PublishFleetEvent(r.Context(), req.Event, payload)
			if req.PaceEveryN > 0 && i%req.PaceEveryN == req.PaceEveryN-1 {
				time.Sleep(time.Millisecond)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"published": count, "last_id": lastID})
	}
}
