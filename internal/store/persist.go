package store

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"sort"
	"time"

	"tokenomics/internal/audit"
	"tokenomics/internal/wire"
)

// Durable persistence for the in-process Memory store (SEAM-STORE, revamp B3).
//
// go.mod is FROZEN, so there is no embedded SQL engine for the central fleet
// store; instead Memory snapshots its whole state to a single JSON file the same
// way internal/server/adminstore.go does (atomic temp-file + rename). The messages
// DB (internal/store/messages.go) stays its own SQLite file — its fleet-global
// pull_seq cursor already survives a restart monotonically (VAL-MSG-CURSOR-001) —
// and is deliberately NOT duplicated here.
//
// Flush strategy: DEBOUNCED periodic snapshot, not write-through. Memory has hot
// mutators (TouchDev on every mTLS request, UpsertReport on every report) whose
// write-through-to-disk would put a file write on the request path. StartPersistence
// instead runs one background flusher on a fixed interval; each tick copies state
// under the read lock, and a content hash skips the disk write when nothing changed
// so an idle server does no IO. The worst-case loss on a hard crash is one interval
// of mutations — acceptable because the durable sources (agents re-report, the
// pull_seq cursor lives in SQLite) re-converge, and a clean shutdown always takes a
// final synchronous flush. Approval.ExpiresAt, Teams-scoped rows, DeployRecords and
// every other field round-trip because the whole struct is marshalled; unknown
// fields on load are ignored by encoding/json (forward-tolerant, never rejected).

// persistedState is the serializable projection of Memory. Maps whose key or value
// is not directly JSON-encodable (reportKey struct keys, *Config pointers, the
// unexported desiredEntry/trustEntry) are flattened to encodable forms here and
// rebuilt on import. Fields absent from the file decode to their zero value; extra
// fields in the file are ignored — both by-design forward-tolerance.
type persistedState struct {
	Devs         map[string]Dev                  `json:"devs,omitempty"`
	Consents     map[string][]Consent            `json:"consents,omitempty"`
	Reports      []persistedReport               `json:"reports,omitempty"`
	SkillRefs    map[string][]SkillRef           `json:"skill_refs,omitempty"`
	Blobs        map[string][]byte               `json:"blobs,omitempty"` // AES-GCM ciphertext (never plaintext)
	Configs      map[string]Config               `json:"configs,omitempty"`
	ConfigOrder  []string                        `json:"config_order,omitempty"`
	Suggestions  map[string]Suggestion           `json:"suggestions,omitempty"`
	Approvals    map[string]Approval             `json:"approvals,omitempty"`
	Releases     map[string]Release              `json:"releases,omitempty"`
	Assignments  map[string]Assignment           `json:"assignments,omitempty"`
	AssignOrder  []string                        `json:"assign_order,omitempty"`
	Deploys      []DeployRecord                  `json:"deploys,omitempty"`
	EnrollTokens map[string]EnrollToken          `json:"enroll_tokens,omitempty"`
	TokenByHash  map[string]string               `json:"token_by_hash,omitempty"`
	Certs        map[string]DeviceCert           `json:"certs,omitempty"`
	DesiredVer   map[string]uint64               `json:"desired_ver,omitempty"`
	Desired      map[string]wire.DesiredState    `json:"desired,omitempty"` // etag recomputed on import
	Trust        *wire.TrustBundle               `json:"trust,omitempty"`   // etag recomputed on import
	Friends      map[string]FriendEdge           `json:"friends,omitempty"`
	Blocks       map[string]map[string]time.Time `json:"blocks,omitempty"`
	Audit        []audit.Entry                   `json:"audit,omitempty"`
	AuditSeq     int64                           `json:"audit_seq,omitempty"`
	Seq          int64                           `json:"seq,omitempty"`
	SkillGC      map[string]int                  `json:"skill_gc,omitempty"`
	BlobDevs     map[string]map[string]bool      `json:"blob_devs,omitempty"`

	// Mission-003 fleet-plane entities (W-FOUND): teams, tags ride Devs above;
	// segments, plans, per-admin notifications, the org-settings singleton,
	// issued receipts, and the previously RAM-only rollout engine state
	// (VAL-ROLL-007) all round-trip here.
	Teams         map[string]Team            `json:"teams,omitempty"`
	TeamOrder     []string                   `json:"team_order,omitempty"`
	Segments      map[string]Segment         `json:"segments,omitempty"`
	SegmentOrder  []string                   `json:"segment_order,omitempty"`
	Plans         map[string]Plan            `json:"plans,omitempty"`
	PlanOrder     []string                   `json:"plan_order,omitempty"`
	Notifs        map[string][]Notification  `json:"notifications,omitempty"`
	OrgSettings   *OrgSettings               `json:"org_settings,omitempty"`
	Receipts      map[string]Receipt         `json:"receipts,omitempty"`
	ReceiptOrder  []string                   `json:"receipt_order,omitempty"`
	RolloutStates map[string]json.RawMessage `json:"rollout_states,omitempty"`
}

// persistedReport carries a stored Report plus its Raw cr2 bytes. Report.Raw is
// json:"-" (excluded from the /v1 wire form) but is the VERBATIM byte-faithful
// report body (RES-6) and MUST survive a restart, so it is persisted explicitly
// here alongside the report.
type persistedReport struct {
	Report
	Raw []byte `json:"raw,omitempty"`
}

// exportLocked builds the serializable projection. Caller holds at least RLock.
func (m *Memory) exportLocked() persistedState {
	ps := persistedState{
		Devs:        m.devs,
		Consents:    m.consents,
		SkillRefs:   m.skillRefs,
		Blobs:       m.blobs,
		ConfigOrder: m.configOrder,
		Releases:    m.releases,
		AssignOrder: m.assignOrder,
		Deploys:     m.deploys,
		TokenByHash: m.tokenByHash,
		DesiredVer:  m.desiredVer,
		Friends:     m.friends,
		Blocks:      m.blocks,
		Audit:       m.audit,
		AuditSeq:    m.auditSeq,
		Seq:         m.seq,
		SkillGC:     m.skillGC,
		BlobDevs:    m.blobDevs,
	}
	ps.Reports = make([]persistedReport, 0, len(m.reports))
	for _, r := range m.reports {
		ps.Reports = append(ps.Reports, persistedReport{Report: r, Raw: r.Raw})
	}
	// Deterministic order (map iteration is random) so the snapshot is byte-stable
	// across flushes — the skip-if-unchanged hash and any golden diff depend on it.
	sort.Slice(ps.Reports, func(i, j int) bool {
		if ps.Reports[i].DevID != ps.Reports[j].DevID {
			return ps.Reports[i].DevID < ps.Reports[j].DevID
		}
		return ps.Reports[i].GeneratedAt.Before(ps.Reports[j].GeneratedAt)
	})
	ps.Configs = make(map[string]Config, len(m.configs))
	for id, c := range m.configs {
		ps.Configs[id] = *c
	}
	ps.Suggestions = make(map[string]Suggestion, len(m.suggestions))
	for id, s := range m.suggestions {
		ps.Suggestions[id] = *s
	}
	ps.Approvals = make(map[string]Approval, len(m.approvals))
	for id, a := range m.approvals {
		ps.Approvals[id] = *a
	}
	ps.Assignments = make(map[string]Assignment, len(m.assignments))
	for id, a := range m.assignments {
		ps.Assignments[id] = *a
	}
	ps.EnrollTokens = make(map[string]EnrollToken, len(m.enrollTokens))
	for id, t := range m.enrollTokens {
		ps.EnrollTokens[id] = *t
	}
	ps.Certs = make(map[string]DeviceCert, len(m.certs))
	for s, c := range m.certs {
		ps.Certs[s] = *c
	}
	ps.Desired = make(map[string]wire.DesiredState, len(m.desired))
	for id, e := range m.desired {
		ps.Desired[id] = e.state
	}
	if m.trust != nil {
		tb := m.trust.bundle
		ps.Trust = &tb
	}

	// Mission-003 entities.
	ps.TeamOrder = m.teamOrder
	ps.Teams = make(map[string]Team, len(m.teams))
	for id, t := range m.teams {
		ps.Teams[id] = *t
	}
	ps.SegmentOrder = m.segmentOrder
	ps.Segments = make(map[string]Segment, len(m.segments))
	for id, s := range m.segments {
		ps.Segments[id] = *s
	}
	ps.PlanOrder = m.planOrder
	ps.Plans = make(map[string]Plan, len(m.plans))
	for id, p := range m.plans {
		ps.Plans[id] = *p
	}
	ps.Notifs = m.notifs
	if m.orgSettings != nil {
		os := *m.orgSettings
		ps.OrgSettings = &os
	}
	ps.ReceiptOrder = m.receiptOrder
	ps.Receipts = make(map[string]Receipt, len(m.receipts))
	for id, r := range m.receipts {
		ps.Receipts[id] = *r
	}
	ps.RolloutStates = make(map[string]json.RawMessage, len(m.rolloutStates))
	for id, b := range m.rolloutStates {
		ps.RolloutStates[id] = json.RawMessage(b)
	}
	return ps
}

// importLocked replaces Memory's state with the loaded projection. Caller holds
// the write lock. The cipher, clock and persistence fields are untouched — they
// belong to the live process, not the snapshot. Derived ETags are recomputed.
func (m *Memory) importLocked(ps persistedState) {
	m.devs = orEmpty(ps.Devs, map[string]Dev{})
	m.consents = orEmpty(ps.Consents, map[string][]Consent{})
	m.skillRefs = orEmpty(ps.SkillRefs, map[string][]SkillRef{})
	m.blobs = orEmpty(ps.Blobs, map[string][]byte{})
	m.configOrder = ps.ConfigOrder
	m.releases = orEmpty(ps.Releases, map[string]Release{})
	m.assignOrder = ps.AssignOrder
	m.deploys = ps.Deploys
	m.tokenByHash = orEmpty(ps.TokenByHash, map[string]string{})
	m.desiredVer = orEmpty(ps.DesiredVer, map[string]uint64{})
	m.friends = orEmpty(ps.Friends, map[string]FriendEdge{})
	m.blocks = orEmpty(ps.Blocks, map[string]map[string]time.Time{})
	m.audit = ps.Audit
	m.auditSeq = ps.AuditSeq
	m.seq = ps.Seq
	m.skillGC = orEmpty(ps.SkillGC, map[string]int{})
	m.blobDevs = orEmpty(ps.BlobDevs, map[string]map[string]bool{})

	m.reports = make(map[reportKey]Report, len(ps.Reports))
	for _, pr := range ps.Reports {
		r := pr.Report
		r.Raw = pr.Raw
		m.reports[repKey(r.DevID, r.GeneratedAt)] = r
	}
	m.configs = make(map[string]*Config, len(ps.Configs))
	for id, c := range ps.Configs {
		cp := c
		m.configs[id] = &cp
	}
	m.suggestions = make(map[string]*Suggestion, len(ps.Suggestions))
	for id, s := range ps.Suggestions {
		cp := s
		m.suggestions[id] = &cp
	}
	m.approvals = make(map[string]*Approval, len(ps.Approvals))
	for id, a := range ps.Approvals {
		cp := a
		m.approvals[id] = &cp
	}
	m.assignments = make(map[string]*Assignment, len(ps.Assignments))
	for id, a := range ps.Assignments {
		cp := a
		m.assignments[id] = &cp
	}
	m.enrollTokens = make(map[string]*EnrollToken, len(ps.EnrollTokens))
	for id, t := range ps.EnrollTokens {
		cp := t
		m.enrollTokens[id] = &cp
	}
	m.certs = make(map[string]*DeviceCert, len(ps.Certs))
	for s, c := range ps.Certs {
		cp := c
		m.certs[s] = &cp
	}
	m.desired = make(map[string]desiredEntry, len(ps.Desired))
	for id, st := range ps.Desired {
		etag, _ := contentETag(st) // recompute; a signed unit's fields are byte-stable
		m.desired[id] = desiredEntry{state: st, etag: etag}
	}
	if ps.Trust != nil {
		etag, _ := contentETag(*ps.Trust)
		m.trust = &trustEntry{bundle: *ps.Trust, etag: etag}
	}

	// Mission-003 entities (forward-tolerant: absent fields decode to empty).
	m.teamOrder = ps.TeamOrder
	m.teams = make(map[string]*Team, len(ps.Teams))
	for id, t := range ps.Teams {
		cp := t
		m.teams[id] = &cp
	}
	m.segmentOrder = ps.SegmentOrder
	m.segments = make(map[string]*Segment, len(ps.Segments))
	for id, s := range ps.Segments {
		cp := s
		m.segments[id] = &cp
	}
	m.planOrder = ps.PlanOrder
	m.plans = make(map[string]*Plan, len(ps.Plans))
	for id, p := range ps.Plans {
		cp := p
		m.plans[id] = &cp
	}
	m.notifs = orEmpty(ps.Notifs, map[string][]Notification{})
	m.orgSettings = nil
	if ps.OrgSettings != nil {
		os := *ps.OrgSettings
		m.orgSettings = &os
	}
	m.receiptOrder = ps.ReceiptOrder
	m.receipts = make(map[string]*Receipt, len(ps.Receipts))
	for id, r := range ps.Receipts {
		cp := r
		m.receipts[id] = &cp
	}
	m.rolloutStates = make(map[string][]byte, len(ps.RolloutStates))
	for id, b := range ps.RolloutStates {
		m.rolloutStates[id] = append([]byte(nil), b...)
	}
}

// orEmpty returns m when non-nil, else the supplied empty map, so a snapshot with
// an omitted (nil) map never leaves a Memory field nil (the constructor invariant).
func orEmpty[M ~map[K]V, K comparable, V any](m, empty M) M {
	if m == nil {
		return empty
	}
	return m
}

// MarshalSnapshot returns the JSON snapshot of the whole store. State is copied
// under the read lock and marshalled after releasing it so the encode never holds
// the lock against the hot mutators.
func (m *Memory) MarshalSnapshot() ([]byte, error) {
	m.mu.RLock()
	ps := m.exportLocked()
	m.mu.RUnlock()
	return json.Marshal(ps)
}

// LoadSnapshotBytes replaces the store's state from a JSON snapshot. Unknown
// fields are ignored (forward-tolerant). An empty input is a no-op.
func (m *Memory) LoadSnapshotBytes(b []byte) error {
	if len(b) == 0 {
		return nil
	}
	var ps persistedState
	if err := json.Unmarshal(b, &ps); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.importLocked(ps)
	return nil
}

// LoadSnapshotFile loads a snapshot from path into the store. A missing or empty
// file is not an error (fresh start). A corrupt file returns an error the caller
// logs and tolerates (the store stays on its current in-memory state). A path
// with a SQLite extension (IsSQLitePath) reads the fleet_snapshot row of the
// SEAM-STORE database instead of a raw JSON file.
func (m *Memory) LoadSnapshotFile(path string) error {
	if IsSQLitePath(path) {
		return m.loadSnapshotDB(path)
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return m.LoadSnapshotBytes(b)
}

// WriteSnapshotFile atomically writes the current snapshot to path (temp file +
// rename, 0600, mirroring the admin store's JSON file). A content hash skips the
// write when the snapshot is byte-identical to the last one written, so an idle
// server performs no disk IO. A path with a SQLite extension (IsSQLitePath)
// upserts the fleet_snapshot row of the SEAM-STORE database instead.
func (m *Memory) WriteSnapshotFile(path string) error {
	if IsSQLitePath(path) {
		return m.writeSnapshotDB(path)
	}
	b, err := m.MarshalSnapshot()
	if err != nil {
		return err
	}
	sum := sha256.Sum256(b)
	m.persistMu.Lock()
	defer m.persistMu.Unlock()
	if m.lastSnapSet && sum == m.lastSnap {
		return nil // unchanged since last flush — skip the write
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	m.lastSnap = sum
	m.lastSnapSet = true
	return nil
}

// StartPersistence runs the background flusher: it writes a snapshot to path every
// interval (skipping unchanged state) until ctx is cancelled, then takes one final
// synchronous flush so a clean shutdown never loses the last mutations. An empty
// path or non-positive interval disables persistence (pure in-memory, the prior
// behaviour). onError, if non-nil, is called with any flush error.
func (m *Memory) StartPersistence(ctx context.Context, path string, interval time.Duration, onError func(error)) {
	if path == "" || interval <= 0 {
		return
	}
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				if err := m.WriteSnapshotFile(path); err != nil && onError != nil {
					onError(err)
				}
				return
			case <-t.C:
				if err := m.WriteSnapshotFile(path); err != nil && onError != nil {
					onError(err)
				}
			}
		}
	}()
}
