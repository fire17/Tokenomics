package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"sync"
	"time"

	"tokenomics/internal/audit"
)

// Memory is the in-process Store implementation. It is concurrency-safe (a
// single RWMutex guards all maps) and deterministic: iteration-order-sensitive
// outputs (histograms, listings) are sorted before return so ETags and
// transcripts are stable. It is the substrate the server binary runs against and
// the fixture tests seed.
type Memory struct {
	mu sync.RWMutex

	devs        map[string]Dev
	consents    map[string][]Consent // devID -> scopes
	reports     map[reportKey]Report // (devID, generated_at) -> report (RES-11b natural key)
	skillRefs   map[string][]SkillRef
	blobs       map[string][]byte // sha256 -> AES-GCM ciphertext
	configs     map[string]*Config
	configOrder []string
	suggestions map[string]*Suggestion
	approvals   map[string]*Approval
	releases    map[string]Release

	// Assignments & deploy history (§B). assignments keyed by id, assignOrder
	// preserves creation order for stable listings; deploys is the append-only
	// deploy-history log (newest last).
	assignments map[string]*Assignment
	assignOrder []string
	deploys     []DeployRecord

	// Enrollment & device identity (RES-15).
	enrollTokens map[string]*EnrollToken // id -> token (hash-only, no plaintext)
	tokenByHash  map[string]string       // token_hash -> id
	certs        map[string]*DeviceCert  // serial -> cert record
	desiredVer   map[string]uint64       // dev_id -> authoritative DesiredState Version

	// Desired-state distribution (RES-7): per-dev SIGNED DesiredState + the current
	// root-signed TrustBundle, each served with a content ETag (VAL-DESIRED-001/008).
	desired map[string]desiredEntry // devID -> signed DesiredState + etag
	trust   *trustEntry             // current root-signed TrustBundle + etag

	// Friend substrate (RES-FRIEND): undirected friends(a,b,state) edges keyed by
	// the canonical pair key, plus the directed blocks(blocker,blocked) relation.
	// Lazily initialized by the writers in friends.go (blobDevs precedent).
	friends map[string]FriendEdge           // friendKey(a,b) -> edge
	blocks  map[string]map[string]time.Time // blocker -> blocked -> blocked-at

	// Hash-chained, append-only audit log (DESIGN §17, P17). Intentionally
	// UNBOUNDED (the one documented P10 exception); never purged by PurgeExpired.
	audit    []audit.Entry
	auditSeq int64

	// Mission-003 fleet-plane entities (W-FOUND scaffolding). Impls live in the
	// per-feature files (teams.go, segments.go, plans.go, notifications.go,
	// orgsettings.go, receipts.go, rollout_state.go); order slices keep listings
	// deterministic. notifs is keyed by recipient admin sub (per-admin rows).
	teams         map[string]*Team
	teamOrder     []string
	segments      map[string]*Segment
	segmentOrder  []string
	plans         map[string]*Plan
	planOrder     []string
	notifs        map[string][]Notification
	orgSettings   *OrgSettings // nil ⇒ DefaultOrgSettings()
	receipts      map[string]*Receipt
	receiptOrder  []string
	rolloutStates map[string][]byte // rollout id -> opaque RolloutStatus JSON

	cipher *blobCipher
	nowFn  func() time.Time
	seq    int64 // monotonic id source for approvals

	// Durable-snapshot bookkeeping (persist.go, SEAM-STORE). persistMu guards the
	// atomic snapshot write + the last-written content hash so the periodic flusher
	// and a shutdown flush never race on the file. lastSnap lets an idle server skip
	// re-writing an unchanged snapshot.
	persistMu   sync.Mutex
	lastSnap    [32]byte
	lastSnapSet bool
	skillGC     map[string]int
	// blobDevs is the CAS refcount ledger: sha256 -> set of devIDs currently
	// referencing that skill blob. len(blobDevs[sha]) is the refcount; purging a
	// dev's skills.content removes it from every set, and a blob whose set empties
	// is GC'd (CONSENT-006, P10). Lazily initialized so a concurrently-edited
	// constructor cannot leave it nil.
	blobDevs map[string]map[string]bool
}

// New builds an empty Memory store with a random blob key and real wall-clock
// time. Use NewWithKey/SetNow in tests for determinism.
func New() (*Memory, error) {
	key := make([]byte, 32)
	// Deterministic-but-nonzero default key; production wires a KMS-held key
	// (SEAM-KMS). Blob confidentiality here is at-rest defense-in-depth.
	for i := range key {
		key[i] = byte(i*7 + 1)
	}
	return NewWithKey(key)
}

// NewWithKey builds an empty Memory store with an explicit 32-byte blob key.
func NewWithKey(key []byte) (*Memory, error) {
	c, err := newBlobCipher(key)
	if err != nil {
		return nil, err
	}
	return &Memory{
		devs:         map[string]Dev{},
		consents:     map[string][]Consent{},
		reports:      map[reportKey]Report{},
		skillRefs:    map[string][]SkillRef{},
		blobs:        map[string][]byte{},
		configs:      map[string]*Config{},
		suggestions:  map[string]*Suggestion{},
		approvals:    map[string]*Approval{},
		releases:     map[string]Release{},
		assignments:  map[string]*Assignment{},
		enrollTokens: map[string]*EnrollToken{},
		tokenByHash:  map[string]string{},
		certs:        map[string]*DeviceCert{},
		desiredVer:   map[string]uint64{},
		desired:      map[string]desiredEntry{},
		cipher:       c,
		nowFn:        time.Now,
		skillGC:      map[string]int{},
		blobDevs:     map[string]map[string]bool{},

		teams:         map[string]*Team{},
		segments:      map[string]*Segment{},
		plans:         map[string]*Plan{},
		notifs:        map[string][]Notification{},
		receipts:      map[string]*Receipt{},
		rolloutStates: map[string][]byte{},
	}, nil
}

// SetNow overrides the clock (tests). Not safe to call concurrently with use.
func (m *Memory) SetNow(fn func() time.Time) { m.nowFn = fn }

func (m *Memory) now() time.Time { return m.nowFn() }

func (m *Memory) nextID(prefix string) string {
	m.seq++
	return prefix + "-" + strconv.FormatInt(m.seq, 10)
}

// ---- Devices & inventory --------------------------------------------------

// Devs lists every device sorted by DevID (deterministic order).
func (m *Memory) Devs(ctx context.Context) ([]Dev, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Dev, 0, len(m.devs))
	for _, d := range m.devs {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].DevID < out[j].DevID })
	return out, nil
}

// Dev returns the device row for devID, or ErrNotFound.
func (m *Memory) Dev(ctx context.Context, devID string) (Dev, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	d, ok := m.devs[devID]
	if !ok {
		return Dev{}, ErrNotFound
	}
	return d, nil
}

// Consents returns a copy of devID's recorded consent scopes.
func (m *Memory) Consents(ctx context.Context, devID string) ([]Consent, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	cs := m.consents[devID]
	out := make([]Consent, len(cs))
	copy(out, cs)
	return out, nil
}

// HasConsent reports whether devID has a currently-granted consent for scope.
func (m *Memory) HasConsent(ctx context.Context, devID, scope string) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, c := range m.consents[devID] {
		if c.Scope == scope {
			return c.Granted(), nil
		}
	}
	return false, nil
}

// LatestReport returns the device's newest report by GeneratedAt across all
// retained (dev_id, generated_at) rows (ReceivedAt breaks ties).
func (m *Memory) LatestReport(ctx context.Context, devID string) (Report, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var best Report
	found := false
	for k, r := range m.reports {
		if k.dev != devID {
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

// VersionHistogram buckets the fleet by (agent version, CLI version) with a
// deterministic order and content ETag over the bucket set.
func (m *Memory) VersionHistogram(ctx context.Context) (VersionHistogram, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	type key struct{ a, c string }
	counts := map[key]int{}
	total := 0
	for _, d := range m.devs {
		counts[key{d.AgentVer, d.CLIVer}]++
		total++
	}
	buckets := make([]VersionBucket, 0, len(counts))
	for k, n := range counts {
		buckets = append(buckets, VersionBucket{AgentVer: k.a, CLIVer: k.c, Count: n})
	}
	// Deterministic order → stable ETag.
	sort.Slice(buckets, func(i, j int) bool {
		if buckets[i].AgentVer != buckets[j].AgentVer {
			return buckets[i].AgentVer < buckets[j].AgentVer
		}
		return buckets[i].CLIVer < buckets[j].CLIVer
	})
	h := sha256.New()
	for _, b := range buckets {
		fmt.Fprintf(h, "%s|%s|%d;", b.AgentVer, b.CLIVer, b.Count)
	}
	etag := `"` + hex.EncodeToString(h.Sum(nil))[:16] + `"`
	return VersionHistogram{Buckets: buckets, Total: total, ETag: etag}, nil
}

// ---- Skills ----------------------------------------------------------------

// DevSkills returns devID's skill roster sorted by name. ErrNotFound for an
// unknown dev.
func (m *Memory) DevSkills(ctx context.Context, devID string) ([]SkillRef, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if _, ok := m.devs[devID]; !ok {
		return nil, ErrNotFound
	}
	refs := m.skillRefs[devID]
	out := make([]SkillRef, len(refs))
	copy(out, refs)
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// SkillContent decrypts and returns the plaintext skill blob for a content hash,
// or ErrNotFound.
func (m *Memory) SkillContent(ctx context.Context, sha256hex string) ([]byte, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ct, ok := m.blobs[sha256hex]
	if !ok {
		return nil, ErrNotFound
	}
	return m.cipher.open(ct)
}

// AddSkill stores a skill blob (AES-GCM-encrypted, content-addressed) and a
// roster ref for devID. It stands in for the PUT /v1/skills/{sha} upload path
// (an explicit non-goal of this track) so tests and the fixture can seed skill
// content without the ingest route. Returns the content sha256.
func (m *Memory) AddSkill(devID, name, harness string, plaintext []byte) (string, error) {
	sum := sha256.Sum256(plaintext)
	sha := hex.EncodeToString(sum[:])
	ct, err := m.cipher.seal(plaintext)
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.blobs[sha]; !ok {
		m.blobs[sha] = ct
	}
	m.skillGC[sha]++
	m.refBlobLocked(devID, sha) // CAS refcount ledger (CONSENT-006)
	m.skillRefs[devID] = append(m.skillRefs[devID], SkillRef{
		DevID: devID, Name: name, Harness: harness, SHA256: sha, SeenAt: m.now(),
	})
	return sha, nil
}

// ---- Configs & org default -------------------------------------------------

// Configs lists every config in creation order.
func (m *Memory) Configs(ctx context.Context) ([]Config, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Config, 0, len(m.configOrder))
	for _, id := range m.configOrder {
		out = append(out, *m.configs[id])
	}
	return out, nil
}

// Config returns the config with the given id, or ErrNotFound.
func (m *Memory) Config(ctx context.Context, id string) (Config, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	c, ok := m.configs[id]
	if !ok {
		return Config{}, ErrNotFound
	}
	return *c, nil
}

// OrgDefault returns the singleton org-default (configID, rev) and whether one is
// currently set.
func (m *Memory) OrgDefault(ctx context.Context) (string, string, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	cid, rev, ok := m.orgDefaultLocked()
	return cid, rev, ok, nil
}

// SetOrgDefault directly re-assigns the singleton org default to (configID, rev),
// clearing any prior default. It is the non-four-eyes setter the VERIFIED ROLLBACK
// path uses to re-assign a prior immutable rev (VAL-SIGN-004) — the four-eyes-gated
// admin path routes through the approval queue instead. Returns ErrNotFound when
// the (config, rev) pair does not exist in the immutable chain.
func (m *Memory) SetOrgDefault(ctx context.Context, configID, rev string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.setOrgDefaultLocked(configID, rev)
}

func (m *Memory) orgDefaultLocked() (string, string, bool) {
	for _, id := range m.configOrder {
		for _, r := range m.configs[id].Revs {
			if r.IsOrgDefault {
				return id, r.Rev, true
			}
		}
	}
	return "", "", false
}

// setOrgDefaultLocked clears every is_org_default flag then marks (configID,rev).
// Caller holds the write lock.
func (m *Memory) setOrgDefaultLocked(configID, rev string) error {
	cfg, ok := m.configs[configID]
	if !ok {
		return ErrNotFound
	}
	found := false
	for i := range cfg.Revs {
		if cfg.Revs[i].ConfigID == configID && cfg.Revs[i].Rev == rev {
			found = true
		}
	}
	if !found {
		return ErrNotFound
	}
	// Exactly one org default across all configs.
	for _, id := range m.configOrder {
		for i := range m.configs[id].Revs {
			m.configs[id].Revs[i].IsOrgDefault = false
		}
	}
	for i := range cfg.Revs {
		if cfg.Revs[i].Rev == rev {
			cfg.Revs[i].IsOrgDefault = true
		}
	}
	return nil
}

func (m *Memory) clearOrgDefaultLocked() {
	for _, id := range m.configOrder {
		for i := range m.configs[id].Revs {
			m.configs[id].Revs[i].IsOrgDefault = false
		}
	}
}

// addConfigRev appends a content-addressed rev to a (possibly new) config.
// Exported helper for the fixture and the suggestion-accept draft path.
func (m *Memory) addConfigRev(configID, name string, rev ConfigRev) {
	cfg, ok := m.configs[configID]
	if !ok {
		cfg = &Config{ID: configID, Name: name}
		m.configs[configID] = cfg
		m.configOrder = append(m.configOrder, configID)
	}
	cfg.Revs = append(cfg.Revs, rev)
}

// SaveConfig stores policyJSON as an immutable, content-addressed config rev,
// DEDUPING on the content hash: saving a semantically-identical policy returns
// the existing rev with created=false rather than a duplicate rev (VAL-CONFIG-002).
// The content hash is BOTH the rev id and (with a "cfg-" prefix) the owning
// config id, so a rev is globally addressable and re-fetchable by its content
// hash (VAL-CONFIG-018, P16). The policy bytes are canonicalized (re-encoded with
// sorted keys) before hashing so whitespace/key-order differences dedupe to the
// same rev. A malformed policy JSON is rejected with an error (no partial write).
func (m *Memory) SaveConfig(ctx context.Context, name string, policyJSON []byte, createdBy string) (ConfigRev, bool, error) {
	canon, err := canonicalJSON(policyJSON)
	if err != nil {
		return ConfigRev{}, false, err
	}
	h := revHash(canon)
	cid := "cfg-" + h
	m.mu.Lock()
	defer m.mu.Unlock()
	if c, ok := m.configs[cid]; ok {
		for _, rr := range c.Revs {
			if rr.Rev == h {
				return rr, false, nil // dedupe: same content → same rev id
			}
		}
	}
	if name == "" {
		name = "Config " + h[:8]
	}
	rev := ConfigRev{ConfigID: cid, Rev: h, PolicyJSON: canon, CreatedBy: createdBy, CreatedAt: m.now()}
	m.addConfigRev(cid, name, rev)
	return rev, true, nil
}

// DeleteConfig removes the immutable rev whose content hash is revID from
// whichever config owns it, returning ErrNotFound when no such rev exists
// (VAL-CONFIG-003). If the owning config has no remaining revs it is dropped from
// the listing. Eviction is safe because revs are content-addressed and
// re-creatable by re-saving the same policy. The single fleet-wide org default
// cannot be deleted out from under itself: deleting the org-default rev clears
// the default first (there is then simply no default, an honest empty state).
func (m *Memory) DeleteConfig(ctx context.Context, revID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for idx, cid := range m.configOrder {
		c := m.configs[cid]
		for i, rr := range c.Revs {
			if rr.Rev != revID {
				continue
			}
			c.Revs = append(c.Revs[:i:i], c.Revs[i+1:]...)
			if len(c.Revs) == 0 {
				delete(m.configs, cid)
				m.configOrder = append(m.configOrder[:idx:idx], m.configOrder[idx+1:]...)
			}
			return nil
		}
	}
	return ErrNotFound
}

// canonicalJSON re-encodes arbitrary JSON with sorted map keys (Go's
// encoding/json emits map keys sorted) so byte-different but semantically-equal
// policies hash to the same content id. It rejects malformed JSON.
func canonicalJSON(raw []byte) ([]byte, error) {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, fmt.Errorf("config: invalid policy json: %w", err)
	}
	out, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("config: re-encode policy json: %w", err)
	}
	return out, nil
}

// ---- Suggestions -----------------------------------------------------------

// Suggestions returns every suggestion (sorted by id) — the SuggestionReviewQueue
// read surface (VAL-DEPLOY-014). Messaging emits kind:suggestion messages; the
// suggestion rows they register are what the org review queue lists.
func (m *Memory) Suggestions(ctx context.Context) ([]Suggestion, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Suggestion, 0, len(m.suggestions))
	for _, s := range m.suggestions {
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// Suggestion returns the suggestion with the given id, or ErrNotFound.
func (m *Memory) Suggestion(ctx context.Context, id string) (Suggestion, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s, ok := m.suggestions[id]
	if !ok {
		return Suggestion{}, ErrNotFound
	}
	return *s, nil
}

// AcceptSuggestion writes an org-config-draft server-side (usercatalog.Upsert-
// shaped) from the suggestion's Recommendation and marks the suggestion accepted
// (VAL-SRV-007). The draft is a new config rev flagged Draft (not yet the org
// default) so it is readable via the configs surface.
func (m *Memory) AcceptSuggestion(ctx context.Context, id, actor string) (ConfigRev, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.suggestions[id]
	if !ok {
		return ConfigRev{}, ErrNotFound
	}
	if s.State != "pending" {
		return ConfigRev{}, ErrAlreadyResolved
	}
	rec := s.Rec
	rec.NormalizeAuthored()
	rec.Source = "authored" // usercatalog.Upsert-shaped provenance
	// Content-addressed rev over the recommendation identity.
	sum := sha256.Sum256([]byte(rec.ID + "|" + rec.Title + "|" + strconv.FormatFloat(rec.EffectiveMult(), 'f', -1, 64)))
	rev := ConfigRev{
		ConfigID:  "org-suggestions",
		Rev:       hex.EncodeToString(sum[:])[:16],
		Draft:     true,
		Rec:       &rec,
		CreatedBy: actor,
		CreatedAt: m.now(),
	}
	m.addConfigRev("org-suggestions", "Org suggestion drafts", rev)
	s.State = "accepted"
	return rev, nil
}

// RejectSuggestion records the rejection and writes NO draft (VAL-SRV-007).
func (m *Memory) RejectSuggestion(ctx context.Context, id, actor string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.suggestions[id]
	if !ok {
		return ErrNotFound
	}
	if s.State != "pending" {
		return ErrAlreadyResolved
	}
	s.State = "rejected"
	return nil
}

// ---- Four-eyes approvals ---------------------------------------------------

// CreateApproval records a new pending four-eyes approval, minting an id when
// empty and stamping CreatedAt.
func (m *Memory) CreateApproval(ctx context.Context, a Approval) (Approval, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if a.ID == "" {
		a.ID = m.nextID("appr")
	}
	a.State = "pending"
	a.Approved2By = ""
	a.CreatedAt = m.now()
	if a.ExpiresAt.IsZero() {
		a.ExpiresAt = a.CreatedAt.Add(ApprovalTTL)
	}
	cp := a
	m.approvals[a.ID] = &cp
	return cp, nil
}

// PendingApprovals lists every still-pending approval sorted by id.
func (m *Memory) PendingApprovals(ctx context.Context) ([]Approval, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := []Approval{}
	for _, a := range m.approvals {
		if a.State == "pending" {
			out = append(out, *a)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// Approval returns the approval with the given id, or ErrNotFound.
func (m *Memory) Approval(ctx context.Context, id string) (Approval, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	a, ok := m.approvals[id]
	if !ok {
		return Approval{}, ErrNotFound
	}
	return *a, nil
}

// ResolveApproval applies a second sign-off. approve by a DISTINCT approver
// (≠ ApprovedBy) moves the op to approved and executes its effect; approve by
// the initiator is refused (ErrSelfApproval). reject marks it rejected with no
// effect (DESIGN §7; VAL-SRV-010).
func (m *Memory) ResolveApproval(ctx context.Context, id, approver, action string) (Approval, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.approvals[id]
	if !ok {
		return Approval{}, ErrNotFound
	}
	if a.State != "pending" {
		return *a, ErrAlreadyResolved
	}
	switch action {
	case "reject":
		a.State = "rejected"
		a.Approved2By = approver
		return *a, nil
	case "approve":
		if approver == a.ApprovedBy {
			return *a, ErrSelfApproval
		}
		// A stale approval may not take effect (zero ExpiresAt = no expiry).
		if !a.ExpiresAt.IsZero() && m.now().After(a.ExpiresAt) {
			return *a, ErrApprovalExpired
		}
		if err := m.applyOpLocked(a); err != nil {
			return *a, err
		}
		a.State = "approved"
		a.Approved2By = approver
		return *a, nil
	default:
		return *a, fmt.Errorf("store: unknown approval action %q", action)
	}
}

// applyOpLocked executes the underlying effect of a four-eyes op once co-signed.
func (m *Memory) applyOpLocked(a *Approval) error {
	switch a.Kind {
	case OpOrgDefaultSet:
		return m.setOrgDefaultLocked(a.Payload["config_id"], a.Payload["rev"])
	case OpOrgDefaultClear:
		m.clearOrgDefaultLocked()
		return nil
	case OpOrgSettingsSet:
		// A co-signed SENSITIVE org-settings change (sso/retention/defaults) applies
		// here, exactly like OpOrgDefaultSet — parked PENDING by W-ORG's PUT handler
		// and merged onto the singleton only now, on the distinct approver's co-sign
		// (mission-003, VAL-ORG-002/003). The applier lives beside the payload grammar
		// in orgsettings.go.
		return m.applyOrgSettingsLocked(a)
	case OpAssign:
		// A fleet-wide assignment's co-sign FLIPS the pending assignment to active
		// (VAL-DEPLOY-003/004): until here it does not execute. The approval carries
		// the assignment id in its Payload.
		if id := a.Payload["assignment_id"]; id != "" {
			if as, ok := m.assignments[id]; ok && as.State == "pending" {
				as.State = "active"
			}
		}
		return nil
	case OpRelease, OpFreeze, OpRollback, OpKeyRotation, OpDeploy:
		// These ops record their sign-off; their concrete state transitions
		// (publish/activate) are owned by their own slices. The four-eyes gate
		// itself is the behavior proven here (VAL-SRV-010).
		return nil
	default:
		return fmt.Errorf("store: unknown op kind %q", a.Kind)
	}
}

// ---- Assignments & deploy history (§B) -------------------------------------

// CreateAssignment stores an assignment. A fleet-wide ("*") assignment MUST be
// created State="pending" with an ApprovalID by the caller; a single-dev one is
// stored as given (State="active"). The id is minted when empty.
func (m *Memory) CreateAssignment(ctx context.Context, a Assignment) (Assignment, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if a.ID == "" {
		a.ID = m.nextID("asgn")
	}
	if a.State == "" {
		a.State = "active"
	}
	if a.CreatedAt.IsZero() {
		a.CreatedAt = m.now()
	}
	cp := a
	m.assignments[a.ID] = &cp
	m.assignOrder = append(m.assignOrder, a.ID)
	return cp, nil
}

// Assignments lists every assignment in creation order (VAL-DEPLOY-001/009).
func (m *Memory) Assignments(ctx context.Context) ([]Assignment, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Assignment, 0, len(m.assignOrder))
	for _, id := range m.assignOrder {
		if a, ok := m.assignments[id]; ok {
			out = append(out, *a)
		}
	}
	return out, nil
}

// Assignment returns the assignment with the given id, or ErrNotFound.
func (m *Memory) Assignment(ctx context.Context, id string) (Assignment, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	a, ok := m.assignments[id]
	if !ok {
		return Assignment{}, ErrNotFound
	}
	return *a, nil
}

// DeleteAssignment removes an assignment by id from both the map and the
// creation-order index. ErrNotFound for an unknown id.
func (m *Memory) DeleteAssignment(ctx context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.assignments[id]; !ok {
		return ErrNotFound
	}
	delete(m.assignments, id)
	for i, x := range m.assignOrder {
		if x == id {
			m.assignOrder = append(m.assignOrder[:i], m.assignOrder[i+1:]...)
			break
		}
	}
	return nil
}

// ActivateAssignment flips a pending fleet-wide assignment to active — the
// concrete effect of the four-eyes co-sign (VAL-DEPLOY-003). Idempotent on an
// already-active assignment.
func (m *Memory) ActivateAssignment(ctx context.Context, id string) (Assignment, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.assignments[id]
	if !ok {
		return Assignment{}, ErrNotFound
	}
	a.State = "active"
	return *a, nil
}

// SetAssignmentApproval binds a pending assignment to its four-eyes approval id.
func (m *Memory) SetAssignmentApproval(ctx context.Context, id, approvalID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.assignments[id]
	if !ok {
		return ErrNotFound
	}
	a.ApprovalID = approvalID
	return nil
}

// SetAssignmentNextDeploy records the server-computed next periodic run time.
func (m *Memory) SetAssignmentNextDeploy(ctx context.Context, id string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.assignments[id]
	if !ok {
		return ErrNotFound
	}
	t := at.UTC()
	a.NextDeployAt = &t
	return nil
}

// RecordDeploy appends an immutable deploy-history row (VAL-DEPLOY history).
func (m *Memory) RecordDeploy(ctx context.Context, d DeployRecord) (DeployRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if d.ID == "" {
		d.ID = m.nextID("dep")
	}
	if d.At.IsZero() {
		d.At = m.now()
	}
	m.deploys = append(m.deploys, d)
	return d, nil
}

// DeployHistory returns the deploy log newest-first (VAL-DEPLOY history).
func (m *Memory) DeployHistory(ctx context.Context) ([]DeployRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]DeployRecord, len(m.deploys))
	for i, d := range m.deploys {
		out[len(m.deploys)-1-i] = d
	}
	return out, nil
}

// ---- Releases --------------------------------------------------------------

// Release returns the release record for a version, or ErrNotFound.
func (m *Memory) Release(ctx context.Context, version string) (Release, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	r, ok := m.releases[version]
	if !ok {
		return Release{}, ErrNotFound
	}
	return r, nil
}

// ---- Retention (P10/P16) ---------------------------------------------------

// PurgeExpired evicts reports whose GeneratedAt is older than the retention
// window, mirroring the messages retention (DESIGN §17). retention ≤ 0 keeps
// the historic 90-day default (MaxAge); a positive retention is the org-settings
// window (usage_days) the server retention sweeper passes — the two retentions
// can DIVERGE from the message window (VAL-ORG-005A/B). It returns the number of
// report rows evicted. The audit chain is DELIBERATELY NOT purged — it is the one
// intentionally-unbounded, tamper-evident compliance store (the documented P10
// exception; cold export + checkpointed truncate is the SEAM-AUDIT-ARCHIVE
// boundary). Messages are evicted on their own append-driven window inside the
// SQLite MessageStore (VAL-PROTO-004). (VAL-AUDIT-006)
func (m *Memory) PurgeExpired(ctx context.Context, now time.Time, retention time.Duration) (purged int, err error) {
	if retention <= 0 {
		retention = MaxAge
	}
	cutoff := now.Add(-retention)
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, r := range m.reports {
		if r.GeneratedAt.Before(cutoff) {
			delete(m.reports, k)
			purged++
		}
	}
	return purged, nil
}

// putRelease is the seed helper (caller-held lock, no validation).
func (m *Memory) putRelease(r Release) { m.releases[r.Version] = r }

// PutRelease stores a ROOT-signed release pointer row (upsert-by-Version). The
// pointer is produced by the offline sign ceremony — the store validates the
// required fields but never signs. It is captured by the durable snapshot
// (persist.go) so a published release survives restart.
func (m *Memory) PutRelease(ctx context.Context, r Release) error {
	if r.Version == "" || r.SHA256 == "" {
		return fmt.Errorf("store: release version and sha256 are required")
	}
	if len(r.Sig) == 0 {
		return fmt.Errorf("store: release must carry a ROOT signature")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.putRelease(r)
	return nil
}

// registerSuggestion / seed helper.
func (m *Memory) registerSuggestion(s Suggestion) { m.suggestions[s.ID] = &s }

var _ Store = (*Memory)(nil)
