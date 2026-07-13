package server

import "net/http"

// routes builds the /v1 mux. Go 1.22+ method+wildcard patterns give correct
// 404 (unknown path) and 405 (known path, wrong method) for free, and named
// wildcards ({id},{sha256},{v},{dev}) are read via r.PathValue. Routes are
// append-only (P20). Auth transport is the SEAM-AUTH non-goal; capability checks
// live in the handlers.
//
// Non-goal routes (enroll/desired/report, PUT skill upload, the SPA) are owned by
// their own slices and are intentionally absent here.
func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()

	// Idempotency-Key cache for admin (OIDC-session) mutations (RES-11a). Created
	// once here and captured by the mutation wrappers below; a replay with the same
	// key returns the original result and runs the side effect exactly once.
	ic := newIdemCache()

	// Health/readiness — unauthenticated, leaks nothing (VAL-SRV-002).
	mux.HandleFunc("GET /v1/healthz", s.handleHealthz)

	// ---- SSO / RBAC (this track) -------------------------------------------
	// OIDC Auth-Code+PKCE login flow (VAL-RBAC-009): login begins the flow, the
	// callback exchanges the code and mints a cookie session, logout destroys it.
	mux.HandleFunc("GET /v1/auth/login", s.handleAuthLogin)
	mux.HandleFunc("GET /v1/auth/callback", s.handleAuthCallback)
	mux.HandleFunc("POST /v1/auth/logout", s.handleAuthLogout)
	// Single-use argon2id break-glass emergency access (VAL-RBAC-006).
	mux.HandleFunc("POST /v1/auth/break-glass", s.handleBreakGlass)
	// Authenticated principal identity + role + CSRF token (VAL-RBAC-002).
	mux.HandleFunc("GET /v1/me", s.handleMe)
	// Hash-chained, tamper-evident audit log of privileged actions (VAL-AUDIT-001/002).
	// The audit MIDDLEWARE (buildChain) appends one entry per successful admin
	// mutation; this route reads the chain (Auditor-capability gated) and, with
	// ?verify=1, runs the tamper-detection pass. This is the sole audit-read route:
	// the DESIGN §17 log IS the hash-chain; the earlier AdminStore-backed reader was
	// never routed and has been removed. The RBAC-grant audit remains directly
	// available via the AdminStore.
	mux.HandleFunc("GET /v1/audit", s.handleAudit)
	// Downloadable NDJSON export of the single unified chain, in chain order
	// (VAL-AUDIT-EXPORT-001).
	mux.HandleFunc("GET /v1/audit/export", s.handleAuditExport)

	// Admin lifecycle (revamp B2, closes A1 cap-gap#1): the org-principal roster
	// read + role-grant/team-assign mutations over the AdminStore, so a bootstrapped
	// org can promote a Viewer and bind delegated team scope post-bootstrap. All
	// CapManageAdmins-gated in-handler; the mutations are CSRF- + Idempotency-wrapped
	// like every cookie-session admin write.
	mux.HandleFunc("GET /v1/admins", s.handleListAdmins)
	mux.HandleFunc("POST /v1/admins/{sub}/role", s.withCSRF(s.withIdempotency(ic, s.handleSetAdminRole)))
	mux.HandleFunc("PUT /v1/admins/{sub}/teams", s.withCSRF(s.withIdempotency(ic, s.handleSetAdminTeams)))
	// Fleet-wide deploy (four-eyes for target="*", VAL-RBAC-003) and the emergency
	// freeze kill-switch (four-eyes, VAL-RBAC-004). Cookie-session mutations are
	// CSRF-guarded (VAL-RBAC-008) and Idempotency-Key-deduped.
	mux.HandleFunc("POST /v1/deploy", s.withCSRF(s.withIdempotency(ic, s.handleDeploy)))
	mux.HandleFunc("POST /v1/freeze", s.withCSRF(s.withIdempotency(ic, s.handleFreeze)))

	// Assignments (§B assign a config to one/all devs) + deploy history. A
	// single-dev assignment activates immediately; a fleet-wide ("*") assignment
	// is created pending behind a four-eyes approval and does not execute until a
	// distinct approver co-signs (VAL-DEPLOY-001/002/003). Manual deploy is
	// POST /v1/deploy {assignment_id} above; periodic runs fire server-side.
	mux.HandleFunc("POST /v1/assignments", s.withCSRF(s.withIdempotency(ic, s.handleCreateAssignment)))
	mux.HandleFunc("GET /v1/assignments", s.handleListAssignments)
	mux.HandleFunc("DELETE /v1/assignments/{id}", s.withCSRF(s.withIdempotency(ic, s.handleDeleteAssignment)))
	mux.HandleFunc("GET /v1/deploys", s.handleDeployHistory)

	// Staged rollout ring/wave engine (revamp B3): create a ring-by-ring
	// progression over a config rev (pending→ring0→…→complete) with per-ring
	// dwell + success/failure thresholds and auto-rollback. A fleet-wide ("*")
	// rollout is queued behind a distinct-approver four-eyes approval and does not
	// enter ring0 until co-signed (VAL-RBAC-003); a scoped rollout is CanTarget-
	// gated. GET surfaces ring-by-ring progress for the SPA; abort halts + rolls
	// back. Mutations are CSRF- + Idempotency-guarded like every admin write.
	mux.HandleFunc("POST /v1/rollouts", s.withCSRF(s.withIdempotency(ic, s.handleCreateRollout)))
	mux.HandleFunc("GET /v1/rollouts", s.handleListRollouts)
	mux.HandleFunc("GET /v1/rollouts/{id}", s.handleRolloutStatus)
	mux.HandleFunc("POST /v1/rollouts/{id}/abort", s.withCSRF(s.withIdempotency(ic, s.handleAbortRollout)))

	// OpenAPI document over all /v1 admin routes, embedding the policy.Policy
	// JSON-schema (RES-22, VAL-OPENAPI-001).
	mux.HandleFunc("GET /v1/openapi.json", s.handleOpenAPI)

	// Admin SSE stream (VAL-SRV-003).
	mux.HandleFunc("GET /v1/fleet/events", s.handleFleetEvents)

	// Paged fleet feed — the SPA store's snapshot source (VAL-FLEET-001
	// substrate; VAL-SPA-018/025 refetch target).
	mux.HandleFunc("GET /v1/fleet", s.handleFleetList)

	// Dev-agent TRANSPORT (mTLS): authoritative inbox pull, at-least-once outbox
	// with client-UUID dedupe, and the agent nudge SSE stream (VAL-PROTO-001/002/003).
	mux.HandleFunc("GET /v1/inbox", s.handleInbox)
	mux.HandleFunc("POST /v1/outbox", s.handleOutbox)
	mux.HandleFunc("GET /v1/nudge", s.handleNudge)

	// Authoritative friend-edge read (RES-FRIEND item 4, VAL-FRIEND-010/014):
	// backs Substrate.Friends + friends-only presence. mTLS, per-cert
	// rate-limited like the other agent data routes.
	mux.HandleFunc("GET /v1/friends", s.handleFriendsRead)

	// Agent central-report ingest (mTLS): gzip cr2 CentralReport + consented subset
	// stored verbatim, natural-key idempotent, missing-sha reconcile
	// (VAL-REPORT-001..005, VAL-IDEM-002).
	mux.HandleFunc("POST /v1/report", s.handleReport)

	// Signed desired-state pull (RES-7) + the root-signed trust-bundle fallback:
	// ETag/304-gated agent fast paths (VAL-DESIRED-001/008).
	mux.HandleFunc("GET /v1/desired", s.handleDesired)
	mux.HandleFunc("GET /v1/trust", s.handleTrust)

	// Version inventory + per-dev inventory (VAL-SRV-011/012).
	mux.HandleFunc("GET /v1/fleet/versions", s.handleFleetVersions)
	mux.HandleFunc("GET /v1/inventory/{dev}", s.handleInventory)

	// Fleet usage/cost — cost is server-DERIVED from consented usage tokens via
	// config.CostUSD, never a consented ReportField (PRIV-001, RES-8).
	mux.HandleFunc("GET /v1/fleet/usage", s.handleFleetUsage)
	// Fleet usage TIME SERIES — per-bucket roll-up derived from retained report
	// history (DevReports), with honest coverage metadata + ETag/304. Aggregate-only
	// (no per-dev rows), so auditor-safe; cost stays server-DERIVED (PRIV-001).
	mux.HandleFunc("GET /v1/fleet/usage/timeseries", s.handleFleetUsageTimeseries)

	// Consent lifecycle (RES-8 §9, ADR-S10, P18): admin plane may ONLY revoke
	// (forced opt-out, never grant-on-behalf); the dev-agent plane self-services its
	// own grant/revoke. A revoke runs the two-phase purge + records the proof
	// (CONSENT-004..007). withCSRF is SESSION-GATED (oidcauth.go): it enforces the
	// token only when a browser session cookie is present, so the admin revoke path
	// is CSRF-guarded (fixes the cross-site forced-offboard gap) while the mTLS
	// agent plane — which carries no cookie and no Idempotency-Key — passes through
	// both wrappers untouched (VAL-RBAC-008).
	mux.HandleFunc("POST /v1/consent", s.withCSRF(s.withIdempotency(ic, s.handleConsent)))

	// Skills roster + content (VAL-SRV-004/005/006) + streamed CAS blob upload
	// (VAL-REPORT-006; exempt from the 256KB envelope cap, own ≤5MB cap).
	mux.HandleFunc("GET /v1/devs/{id}/skills", s.handleDevSkills)
	mux.HandleFunc("GET /v1/skills/{sha256}", s.handleSkillContent)
	mux.HandleFunc("PUT /v1/skills/{sha256}", s.handleSkillUpload)

	// Suggestions accept/reject — spine owns the write (VAL-SRV-007). Mutations are
	// Idempotency-Key-deduped (VAL-IDEM-001). GET lists the SuggestionReviewQueue
	// (VAL-DEPLOY-014).
	mux.HandleFunc("GET /v1/suggestions", s.handleListSuggestions)
	mux.HandleFunc("POST /v1/suggestions/{id}/accept", s.withCSRF(s.withIdempotency(ic, s.handleSuggestionAccept)))
	mux.HandleFunc("POST /v1/suggestions/{id}/reject", s.withCSRF(s.withIdempotency(ic, s.handleSuggestionReject)))

	// Org default (singleton) + four-eyes queue (VAL-SRV-008/009/010). Mutations are
	// Idempotency-Key-deduped (VAL-IDEM-001).
	mux.HandleFunc("PUT /v1/configs/{id}/default", s.withCSRF(s.withIdempotency(ic, s.handleSetOrgDefault)))
	mux.HandleFunc("DELETE /v1/configs/default", s.withCSRF(s.withIdempotency(ic, s.handleClearOrgDefault)))
	// The rev-scoped clear shape is NOT canonical — there is one org default, so
	// clearing uses the singleton path above. This explicit stub returns 404 to
	// steer callers to it (VAL-SRV-009: the rev-scoped DELETE is not routed).
	mux.HandleFunc("DELETE /v1/configs/{id}/default", s.handleRevScopedClearRejected)
	mux.HandleFunc("GET /v1/approvals", s.handleListApprovals)
	mux.HandleFunc("POST /v1/approvals/{id}/approve", s.withCSRF(s.withIdempotency(ic, s.handleApprove)))
	mux.HandleFunc("POST /v1/approvals/{id}/reject", s.withCSRF(s.withIdempotency(ic, s.handleRejectApproval)))

	// Verified rollback: re-assign a prior immutable rev, bump DesiredState.Version,
	// re-sign with the online sub-key, and audit the action (VAL-SIGN-004). CSRF- +
	// Idempotency-guarded like the other admin mutations.
	mux.HandleFunc("POST /v1/configs/{id}/rollback", s.withCSRF(s.withIdempotency(ic, s.handleRollback)))

	// Config read surface (readable drafts/org-default — supports SRV-007/008/009 evidence)
	// + the SPA config editor's save/delete/preview surface (VAL-CONFIG-001/002/003;
	// preview VAL-CONFIG-009..016). Save/delete are CSRF- + Idempotency-guarded admin
	// mutations; preview is a compute-only read of the edited candidate policy.
	mux.HandleFunc("GET /v1/configs", s.handleListConfigs)
	mux.HandleFunc("POST /v1/configs", s.withCSRF(s.withIdempotency(ic, s.handleCreateConfig)))
	mux.HandleFunc("POST /v1/configs/{id}/preview", s.handlePreviewConfig)
	// DELETE the content-addressed rev {id}. The literal singleton path
	// DELETE /v1/configs/default is a MORE-SPECIFIC pattern (registered above) and
	// wins for "default", so this never shadows the org-default clear (VAL-CONFIG-005).
	mux.HandleFunc("DELETE /v1/configs/{id}", s.withCSRF(s.withIdempotency(ic, s.handleDeleteConfig)))

	// Admin thread read — metadata + (for non-auditors) chat body. The read-only
	// Auditor principal is served metadata ONLY: chat bodies are filtered out
	// server-side (the auditor PII carve-out, VAL-AUDIT-003).
	mux.HandleFunc("GET /v1/threads/{id}", s.handleThread)
	// Admin→dev SEND (§D bidirectional chat, GAP-001): CSRF + Idempotency-wrapped
	// like every cookie-authed admin mutation; CapMessageDev-gated in the handler.
	mux.HandleFunc("POST /v1/threads/{id}", s.withCSRF(s.withIdempotency(ic, s.handleThreadPost)))

	// Release pointer (signed; self-update apply is an adjacent seam, VAL-SRV-013).
	mux.HandleFunc("GET /v1/releases/{v}", s.handleRelease)
	// Publish a ROOT-signed release row (revamp B3): the server VERIFIES the
	// offline-signed pointer and stores it (CapReleasePublish). Deploy is a
	// separate step/cap that attaches a published release to desired state;
	// fleet-wide ("*") deploy is four-eyes-gated.
	mux.HandleFunc("POST /v1/releases", s.withCSRF(s.withIdempotency(ic, s.handlePublishRelease)))
	mux.HandleFunc("POST /v1/releases/{v}/deploy", s.withCSRF(s.withIdempotency(ic, s.handleDeployRelease)))

	// Device enrollment + identity (RES-15, VAL-ENROLL-001..006). enroll is
	// token-authed, renew is mTLS-current-cert-authed (both handled in-handler, not
	// via the admin auth seam); the enrollment-token admin slice is capability-gated.
	mux.HandleFunc("POST /v1/enroll", s.handleEnroll)
	mux.HandleFunc("POST /v1/renew", s.handleRenew)
	mux.HandleFunc("POST /v1/enroll/token", s.withCSRF(s.withIdempotency(ic, s.handleMintEnrollToken)))
	mux.HandleFunc("GET /v1/enroll/tokens", s.handleListEnrollTokens)
	// Pending (unused/unrevoked/unexpired) tokens for the onboarding surface —
	// the revocable list (VAL-FLEET-017/018).
	mux.HandleFunc("GET /v1/enroll/pending", s.handlePendingEnrollTokens)
	mux.HandleFunc("DELETE /v1/enroll/token/{id}", s.withCSRF(s.withIdempotency(ic, s.handleRevokeEnrollToken)))

	// Device offboarding (RES-FRIEND item 5, VAL-FRIEND-015/016): denylist every
	// cert serial issued to the dev + centrally purge its friend edges and
	// blocks rows. Admin-only (CapManageAdmins) cookie-session mutation — CSRF- +
	// Idempotency-guarded like every other browser mutation (VAL-RBAC-008).
	mux.HandleFunc("POST /v1/devs/{id}/revoke", s.withCSRF(s.withIdempotency(ic, s.handleRevokeDev)))

	// ---- Mission-003 v2-backend routes (W-FOUND scaffolding) -----------------
	// Registered up front — routes.go is single-owner — pointing at per-feature
	// stub handlers (501) each lane fills in its OWN file. Every mutation is
	// s.withCSRF(s.withIdempotency(ic, ...)); the two deliberate exemptions
	// (rollout preview, receipt verify) are compute-only reads-in-POST-clothing
	// per the configs-preview precedent.

	// Levers plans + the plan→config compile bridge (VAL-PLAN-*; plans.go, W-PLAN).
	mux.HandleFunc("GET /v1/plans", s.handleListPlans)
	mux.HandleFunc("POST /v1/plans", s.withCSRF(s.withIdempotency(ic, s.handleCreatePlan)))
	mux.HandleFunc("GET /v1/plans/{id}", s.handleGetPlan)
	mux.HandleFunc("PUT /v1/plans/{id}", s.withCSRF(s.withIdempotency(ic, s.handleUpdatePlan)))
	mux.HandleFunc("DELETE /v1/plans/{id}", s.withCSRF(s.withIdempotency(ic, s.handleDeletePlan)))
	mux.HandleFunc("POST /v1/plans/{id}/compile", s.withCSRF(s.withIdempotency(ic, s.handleCompilePlan)))

	// Teams as real entities + the Dev.TeamID writer (VAL-TEAM-*; teams.go,
	// W-FLEET-SCOPE).
	mux.HandleFunc("GET /v1/teams", s.handleListTeams)
	mux.HandleFunc("POST /v1/teams", s.withCSRF(s.withIdempotency(ic, s.handleCreateTeam)))
	mux.HandleFunc("GET /v1/teams/{id}", s.handleGetTeam)
	mux.HandleFunc("PUT /v1/teams/{id}", s.withCSRF(s.withIdempotency(ic, s.handleRenameTeam)))
	mux.HandleFunc("DELETE /v1/teams/{id}", s.withCSRF(s.withIdempotency(ic, s.handleDeleteTeam)))
	mux.HandleFunc("PUT /v1/devs/{id}/team", s.withCSRF(s.withIdempotency(ic, s.handleSetDevTeam)))

	// Device tags, dynamic segments, bulk fleet actions (VAL-SEG-*; segments.go,
	// W-FLEET-SCOPE). Bulk sets route through the single fleetWideEffect gate.
	mux.HandleFunc("PUT /v1/devs/{id}/tags", s.withCSRF(s.withIdempotency(ic, s.handleSetDevTags)))
	mux.HandleFunc("GET /v1/segments", s.handleListSegments)
	mux.HandleFunc("POST /v1/segments", s.withCSRF(s.withIdempotency(ic, s.handleCreateSegment)))
	mux.HandleFunc("GET /v1/segments/{id}", s.handleGetSegment)
	mux.HandleFunc("PUT /v1/segments/{id}", s.withCSRF(s.withIdempotency(ic, s.handleUpdateSegment)))
	mux.HandleFunc("DELETE /v1/segments/{id}", s.withCSRF(s.withIdempotency(ic, s.handleDeleteSegment)))
	mux.HandleFunc("POST /v1/fleet/bulk/deploy", s.withCSRF(s.withIdempotency(ic, s.handleBulkDeploy)))
	mux.HandleFunc("POST /v1/fleet/bulk/revoke", s.withCSRF(s.withIdempotency(ic, s.handleBulkRevoke)))

	// Per-admin notification feed + read-state (VAL-NOTIF-*; notifications.go,
	// W-NOTIF) and the activity backfill (VAL-ACT-001; activity.go, W-NOTIF).
	mux.HandleFunc("GET /v1/notifications", s.handleListNotifications)
	mux.HandleFunc("POST /v1/notifications/{id}/read", s.withCSRF(s.withIdempotency(ic, s.handleMarkNotificationRead)))
	mux.HandleFunc("POST /v1/notifications/read-all", s.withCSRF(s.withIdempotency(ic, s.handleMarkAllNotificationsRead)))
	mux.HandleFunc("GET /v1/activity", s.handleActivityBackfill)

	// Org settings + requester-cancel (VAL-ORG-* / VAL-CANCEL-001; orgsettings.go,
	// W-ORG). Sensitive-set PUTs park 202-pending behind four-eyes in-handler.
	mux.HandleFunc("GET /v1/org/settings", s.handleGetOrgSettings)
	mux.HandleFunc("PUT /v1/org/settings", s.withCSRF(s.withIdempotency(ic, s.handlePutOrgSettings)))
	mux.HandleFunc("POST /v1/approvals/{id}/cancel", s.withCSRF(s.withIdempotency(ic, s.handleCancelApproval)))

	// Measured-only savings receipts, audit-chain anchored (VAL-RCPT-*;
	// receipts.go, W-RCPT). verify is compute-only over a SUPPLIED artifact —
	// deliberately unwrapped (writes nothing; configs-preview precedent).
	mux.HandleFunc("GET /v1/reports/receipt", s.handleReceipt)
	mux.HandleFunc("POST /v1/reports/receipt/verify", s.handleVerifyReceipt)

	// Anomaly rail (VAL-ANOM-*; anomaly.go, W-ANOM) — daily_series-fed, never
	// bucket-diffed.
	mux.HandleFunc("GET /v1/fleet/anomalies", s.handleFleetAnomalies)

	// Measured-usage surfaces (VAL-DAILY-*/GAP-001/COMPLY-001/ENROLL-001;
	// measured.go, W-MEASURED).
	mux.HandleFunc("GET /v1/fleet/usage/daily", s.handleFleetUsageDaily)
	mux.HandleFunc("GET /v1/devs/{id}/usage/daily", s.handleDevUsageDaily)
	mux.HandleFunc("GET /v1/fleet/usage/unit", s.handleFleetUsageUnit)
	mux.HandleFunc("GET /v1/fleet/compliance", s.handleFleetCompliance)
	mux.HandleFunc("GET /v1/enroll/funnel", s.handleEnrollFunnel)

	// Econ catalog + provenance ledger + fleet NBA (VAL-CAT/LEDGER/NBA;
	// econcatalog.go, W-ECON).
	mux.HandleFunc("GET /v1/econ/catalog", s.handleEconCatalog)
	mux.HandleFunc("GET /v1/econ/ledger", s.handleEconLedger)
	mux.HandleFunc("GET /v1/fleet/nba", s.handleFleetNBA)

	// New rollout surfaces (VAL-ROLL-005/009; rollout_stubs.go → rollout.go,
	// W-ROLL). preview writes nothing → deliberately unwrapped (stated exemption).
	mux.HandleFunc("POST /v1/rollouts/preview", s.handleRolloutPreview)
	mux.HandleFunc("POST /v1/rollouts/{id}/rollback", s.withCSRF(s.withIdempotency(ic, s.handleRolloutRollback)))

	return mux
}
