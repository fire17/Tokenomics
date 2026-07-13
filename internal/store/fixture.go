package store

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strconv"
	"time"

	"tokenomics/internal/core/registry"
	"tokenomics/internal/wire"
)

// ReleaseSigMessage is the canonical byte string a ROOT key signs for a release
// pointer: version|sha256|ring. The server verifies the same message against the
// pinned ROOT public key (VAL-SRV-013). Keeping it here means signer and verifier
// share one definition.
func ReleaseSigMessage(version, sha256hex, ring string) []byte {
	return []byte(version + "|" + sha256hex + "|" + ring)
}

// Fixture is a seeded store plus the material a server needs to pin against it:
// the ROOT ed25519 public key that verifies release pointers. Everything is
// deterministic (derived from a fixed seed) so transcripts and ETags are stable.
type Fixture struct {
	Store      *Memory
	RootPub    ed25519.PublicKey
	rootPriv   ed25519.PrivateKey
	SkillSHA   string // sha256 of the seeded consented skill blob
	SkillPlain []byte

	// Desired-state signing material (RES-7 / ADR-S29). The online SUB-KEY signs
	// each per-dev DesiredState; the ROOT (rootPriv/RootPub) signs the TrustBundle
	// that certifies the sub-key. SubKeyID/RootKeyID are the key-ids stamped into
	// SignedBy / the trust list. Trust is the root-signed bundle served at
	// GET /v1/trust and pinned by agents. DesiredVersion is the Version stamped
	// into every seeded per-dev unit (≥ the seeded version floor).
	RootKeyID      string
	SubKeyID       string
	subKeyPriv     ed25519.PrivateKey
	SubKeyPub      ed25519.PublicKey
	Trust          wire.TrustBundle
	DesiredVersion uint64
}

// Seed builds a deterministic fixture: a small fleet with mixed agent/cli
// versions, per-dev consents, named configs + immutable revs, a seeded skill
// roster + AES-GCM-encrypted content, a pending suggestion, a ROOT-signed
// release pointer, and latest reports for the inventory surface.
func Seed() (*Fixture, error) {
	m, err := NewWithKey(mustKey())
	if err != nil {
		return nil, err
	}
	base := time.Date(2026, 7, 2, 12, 0, 0, 0, time.UTC)
	m.SetNow(func() time.Time { return base })

	// ---- ROOT signing key (deterministic seed) -----------------------------
	rootPriv := ed25519.NewKeyFromSeed(rootSeed())
	rootPub := rootPriv.Public().(ed25519.PublicKey)

	// ---- Devices with mixed versions (VAL-SRV-011 histogram) ---------------
	devs := []Dev{
		{
			DevID: "dev-alice", Name: "alice", OS: "darwin", Arch: "arm64", Hostname: "alice-mbp", AgentVer: "1.4.0", CLIVer: "0.1.13", Status: "active",
			Harnesses: []HarnessInfo{{Name: "claude", Present: true, Version: "1.0.0", AuthMode: "oauth", Plan: "max", Path: "/Users/alice/.claude"}},
		},
		{
			DevID: "dev-bob", Name: "bob", OS: "linux", Arch: "amd64", Hostname: "bob-box", AgentVer: "1.4.0", CLIVer: "0.1.13", Status: "active",
			Harnesses: []HarnessInfo{{Name: "codex", Present: true, Version: "2.1.0", AuthMode: "api", Plan: "pro", Path: "/home/bob/.codex"}},
		},
		{
			DevID: "dev-carol", Name: "carol", OS: "darwin", Arch: "arm64", Hostname: "carol-mbp", AgentVer: "1.3.0", CLIVer: "0.1.12", Status: "active",
			Harnesses: []HarnessInfo{{Name: "claude", Present: true, Version: "0.9.0", AuthMode: "oauth", Plan: "max", Path: "/Users/carol/.claude"}},
		},
		{DevID: "dev-dave", Name: "dave", OS: "linux", Arch: "amd64", Hostname: "dave-box", AgentVer: "1.3.0", CLIVer: "0.1.12", Status: "active"},
		{DevID: "dev-erin", Name: "erin", OS: "windows", Arch: "amd64", Hostname: "erin-pc", AgentVer: "1.2.0", CLIVer: "0.1.10", Status: "stale"},
	}
	for _, d := range devs {
		d.EnrolledAt = base.Add(-72 * time.Hour)
		d.LastSeen = base.Add(-1 * time.Hour)
		m.devs[d.DevID] = d
	}

	// ---- Consents ----------------------------------------------------------
	// alice: full consent (inventory+economics+usage+skills.list+skills.content).
	m.consents["dev-alice"] = grants(base, ScopeInventory, ScopeEconomics, ScopeUsage, ScopeSkillsList, ScopeSkillsContent)
	// bob: inventory+economics only (no skills, partial — VAL-SRV-012).
	m.consents["dev-bob"] = grants(base, ScopeInventory, ScopeEconomics)
	// carol: inventory + skills.list but NOT skills.content (VAL-SRV-004/005 negative).
	m.consents["dev-carol"] = grants(base, ScopeInventory, ScopeSkillsList)
	// dave/erin: no consents.

	// ---- Skills (roster + content) -----------------------------------------
	// alice: fully consented → roster AND content readable.
	skillPlain := []byte("# skill: token-budget\nUse fewer tokens.\n")
	aliceSHA, err := m.AddSkill("dev-alice", "token-budget", "claude", skillPlain)
	if err != nil {
		return nil, err
	}
	if _, err := m.AddSkill("dev-alice", "fast-review", "claude", []byte("# skill: fast-review\n")); err != nil {
		return nil, err
	}
	// carol: skills.list consented (roster shows) but content blob present and
	// gated by skills.content which carol did NOT grant.
	if _, err := m.AddSkill("dev-carol", "compaction", "claude", []byte("# skill: compaction\n")); err != nil {
		return nil, err
	}

	// ---- Configs & revs ----------------------------------------------------
	pol := []byte(`{"version":2,"organization":"acme","tools":[{"id":"plan-arbitrage","desired":true}]}`)
	revA := revHash(pol)
	m.addConfigRev("cfg-baseline", "Baseline", ConfigRev{ConfigID: "cfg-baseline", Rev: revA, PolicyJSON: pol, CreatedBy: "owner", CreatedAt: base})
	pol2 := []byte(`{"version":2,"organization":"acme","tools":[{"id":"plan-arbitrage","desired":true},{"id":"codex-utilization","desired":true}]}`)
	revB := revHash(pol2)
	m.addConfigRev("cfg-baseline", "Baseline", ConfigRev{ConfigID: "cfg-baseline", Rev: revB, PolicyJSON: pol2, CreatedBy: "owner", CreatedAt: base.Add(time.Hour)})

	// ---- Suggestion (pending; accept writes an org-config-draft) -----------
	m.registerSuggestion(Suggestion{
		ID:       "sug-1",
		ThreadID: "suggestion:" + registry.Slugify("Enable auto compaction"),
		State:    "pending",
		Rec: registry.Recommendation{
			ID: "auto-compaction", Title: "Enable auto compaction", Category: "compaction",
			Description:         "Turn on early auto-compaction to cut context cost.",
			EffectiveMultiplier: 1.4, TokenMultiplier: 1.4, CostMultiplier: 1.0,
		},
	})
	m.registerSuggestion(Suggestion{
		ID:       "sug-2",
		ThreadID: "suggestion:" + registry.Slugify("Adopt codex for bulk"),
		State:    "pending",
		Rec: registry.Recommendation{
			ID: "codex-bulk", Title: "Adopt codex for bulk", Category: "routing",
			Description:         "Route bulk work to Codex for cheaper tokens.",
			EffectiveMultiplier: 1.25, TokenMultiplier: 1.25, CostMultiplier: 1.0,
		},
	})

	// ---- Release pointer (ROOT-signed) -------------------------------------
	relSHA := hex.EncodeToString(func() []byte { s := sha256.Sum256([]byte("tokenomicsd-1.5.0")); return s[:] }())
	rel := Release{Version: "1.5.0", SHA256: relSHA, Ring: "stable"}
	rel.Sig = ed25519.Sign(rootPriv, ReleaseSigMessage(rel.Version, rel.SHA256, rel.Ring))
	m.putRelease(rel)

	// ---- Reports (inventory surface, ReportFields-bounded keys) -------------
	// TAINTED AT WRITE (VAL-RCPT-008, D-002). Seed() runs unconditionally, so these
	// rows sit in EVERY live server — and their data is perfectly well-formed, so
	// nothing about their SHAPE betrays them. Only this marker does. A money or
	// savings figure that silently included them would be a fabricated figure on a
	// document a customer takes to their finance team; readers of money/anomaly/trend
	// surfaces exclude them and disclose the exclusion.
	m.reports[repKey("dev-bob", base)] = Report{
		DevID: "dev-bob", Rev: revA, GeneratedAt: base, EffCurrent: 2.1, EffDesired: 3.4, DeltaRatio: 1.62,
		ReceivedAt: base, Synthetic: true,
		Fields: map[string]any{
			// inventory scope (bob consented)
			"inventory.system.os":         "linux",
			"inventory.system.arch":       "amd64",
			"inventory.agent_ver":         "1.4.0",
			"inventory.cli_ver":           "0.1.13",
			"inventory.harnesses.name":    "codex",
			"inventory.harnesses.present": true,
			// economics scope (bob consented)
			"economics.rating.score":       72.0,
			"economics.rating.grade":       "B",
			"economics.report.eff_current": 2.1,
			"economics.report.eff_desired": 3.4,
			"economics.report.delta_ratio": 1.62,
			// usage scope (bob did NOT consent — must be filtered out)
			"usage.records.total": 123456,
			"usage.daily_series":  []int{1, 2, 3},
			// a NEVER-tier fabricated key that must never appear
			"secret.api_key": "sk-should-never-leak",
		},
	}
	m.reports[repKey("dev-alice", base)] = Report{
		DevID: "dev-alice", Rev: revB, GeneratedAt: base, EffCurrent: 3.0, EffDesired: 3.0, DeltaRatio: 1.0,
		ReceivedAt: base, Synthetic: true, // fixture row — tainted at write (VAL-RCPT-008)
		Fields: map[string]any{
			"inventory.system.os":    "darwin",
			"inventory.agent_ver":    "1.4.0",
			"economics.rating.score": 91.0,
			"usage.records.total":    98765,
		},
	}

	f := &Fixture{
		Store: m, RootPub: rootPub, rootPriv: rootPriv,
		SkillSHA: aliceSHA, SkillPlain: skillPlain,
		RootKeyID: seedRootKeyID, SubKeyID: seedSubKeyID,
		DesiredVersion: seedDesiredVersion,
	}
	// Sign + deploy a per-dev DesiredState to every seeded device and publish the
	// root-signed TrustBundle so GET /v1/desired and GET /v1/trust serve out of the
	// box (VAL-DESIRED-001/005/008). Uses cfg-baseline's second rev as the fleet
	// org default.
	if err := f.seedDesired(base, "cfg-baseline", revB, pol2); err != nil {
		return nil, err
	}
	return f, nil
}

// ScaleDevs grows the seeded fleet to at least n devices by adding synthetic
// inventory rows with a spread of agent/cli versions. It is used for RSS/scale
// checks (idle server RSS @500 devs < 300MB — VAL-SRV-001) and to exercise the
// version histogram at fleet scale (VAL-SRV-011). Existing seeded devs are kept.
func (f *Fixture) ScaleDevs(n int) {
	m := f.Store
	m.mu.Lock()
	defer m.mu.Unlock()
	agentVers := []string{"1.4.0", "1.3.0", "1.2.0", "1.5.0"}
	cliVers := []string{"0.1.13", "0.1.12", "0.1.10", "0.1.14"}
	i := 0
	for len(m.devs) < n {
		id := "dev-synth-" + strconv.Itoa(i)
		i++
		if _, exists := m.devs[id]; exists {
			continue
		}
		m.devs[id] = Dev{
			DevID:    id,
			Name:     id,
			OS:       "linux",
			Arch:     "amd64",
			AgentVer: agentVers[i%len(agentVers)],
			CLIVer:   cliVers[i%len(cliVers)],
			Status:   "active",
		}
	}
}

// SeedPreviewSpend attaches consented 30-day usage to every ACTIVE device so the
// config-editor preview (POST /v1/configs/{id}/preview) has a real, spend-weighted
// fleet delta to render (per-dev DeltaPills + a non-neutral aggregate ratio +
// affected count + has_spend=true, VAL-CONFIG-012..016). It is ADDITIVE and opt-in
// (called from the --seed-preview-spend flag and the preview tests only), so the
// default seed and every existing golden are untouched. Each device gets a DISTINCT
// token volume (so no two DevInputs collapse to one content-addressed DevDelta row)
// and a usage+economics consent grant so the weight is consent-honest, never
// fabricated (P13/P18).
func (f *Fixture) SeedPreviewSpend() {
	m := f.Store
	m.mu.Lock()
	// Snapshot the active dev ids + base time under the lock, then release before
	// calling the exported mutators (which take the lock themselves).
	base := m.nowFn()
	ids := make([]string, 0, len(m.devs))
	for id, d := range m.devs {
		if d.Status == "active" {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	sort.Strings(ids) // deterministic per-dev token assignment

	ctx := context.Background()
	for i, id := range ids {
		_ = m.GrantConsent(ctx, id, ScopeUsage)
		_ = m.GrantConsent(ctx, id, ScopeEconomics)
		// Distinct positive per-dev volume: 100k, 200k, 300k, … so weights differ.
		tokens := int64(100000 * (i + 1))
		_, _ = m.UpsertReport(ctx, Report{
			DevID:       id,
			Rev:         "preview-spend",
			GeneratedAt: base,
			ReceivedAt:  base,
			EffCurrent:  1.0,
			// Tainted at write (VAL-RCPT-008): this spend is SEEDED, not reported. It is
			// legitimate weight for a config-preview delta (a what-if over a shape), and
			// fabricated input for anything that states dollars as measured fact.
			Synthetic: true,
			Usage: []UsageRow{{
				Model:       "claude",
				InputTokens: tokens,
			}},
		})
	}
}

// SignRelease signs a release pointer with the fixture ROOT key (test helper for
// adding further releases).
func (f *Fixture) SignRelease(version, sha256hex, ring string) []byte {
	return ed25519.Sign(f.rootPriv, ReleaseSigMessage(version, sha256hex, ring))
}

func grants(base time.Time, scopes ...string) []Consent {
	out := make([]Consent, 0, len(scopes))
	for _, s := range scopes {
		out = append(out, Consent{Scope: s, GrantedAt: base})
	}
	return out
}

func revHash(policyJSON []byte) string {
	s := sha256.Sum256(policyJSON)
	return hex.EncodeToString(s[:])[:16]
}

func mustKey() []byte {
	k := make([]byte, 32)
	for i := range k {
		k[i] = byte(0x5a ^ (i * 3))
	}
	return k
}

func rootSeed() []byte {
	s := make([]byte, ed25519.SeedSize)
	for i := range s {
		s[i] = byte(0xa5 ^ (i * 5))
	}
	return s
}
