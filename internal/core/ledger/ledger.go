// Package ledger is the rec STATUS LEDGER (endgame P2c): the honest per-rec answer
// to "is this recommendation actually working, merely installed, or still just an
// idea?".
//
// Three states, promoted only by EVIDENCE:
//
//	idea-only          — nothing on disk says this rec exists here
//	installed-untested — detection probe says present, or an install receipt says
//	                     the install engine (P2a) put it there — but nothing proved
//	                     it WORKS
//	active-tested      — installed AND a fresh, matching verification (a sandbox
//	                     test result from P2b, or a probe) says it works
//
// Detection truth is never destroyed (same discipline as recoverride): the ledger
// STORES evidence, and derives the state from evidence + the live detection probe
// at read time. So a state can silently degrade when the world changes (rec
// uninstalled → back to idea-only; rec upgraded → verification goes stale →
// back to installed-untested) without any write.
//
// stdlib-only leaf over safeio/snapshot: core never imports presentation.
package ledger

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"tokenomics/internal/core/safeio"
	"tokenomics/internal/core/snapshot"
)

// SchemaVersion identifies the ledger-store contract version.
const SchemaVersion = "1"

// FileName is the store's fixed name inside the tool config dir. DEDICATED file:
// evidence stays isolated from rec_order.json / rec_overrides.json / authored-recs.json
// so any of them can be replaced or hand-fed independently.
const FileName = "rec_ledger.json"

// The three ledger states. They are DERIVED (Classify), never persisted — so a newer
// tokenomics adding a fourth state cannot corrupt an older build's store: the older
// build simply re-derives from the same evidence. Forward tolerance therefore lives
// where data actually is stored: unknown Entry fields and an unknown schema_version
// are preserved verbatim on a load/save round-trip (see Entry.Extra, Load).
const (
	StateIdeaOnly          = "idea-only"
	StateInstalledUntested = "installed-untested"
	StateActiveTested      = "active-tested"
)

// Verification results.
const (
	ResultPass = "pass"
	ResultFail = "fail"
	ResultSkip = "skip"
)

// DefaultTTL is how long a passing verification stays trustworthy before the rec
// falls back to installed-untested and asks to be re-verified. 14 days: long enough
// that a normal user is never nagged, short enough that a stale "tested" claim can't
// outlive the thing it tested by a release cycle.
const DefaultTTL = 14 * 24 * time.Hour

// Receipt is a secret-free record of one install attempt, produced by the P2a
// install engine (or by anything else that installs a rec). It is the evidence that
// promotes a rec to installed-untested even before a detection probe catches up.
//
// PLACEHOLDER SEAM: P2a may land its own receipt type; this shape is the agreed
// contract (LANE-P2A message 2026-07-13) and ReceiptSource is the inversion point,
// so core/ledger never imports core/install.
type Receipt struct {
	RecID       string `json:"rec_id"`
	Method      string `json:"method"`            // "install-engine" | "manual" | "external"
	Version     string `json:"version,omitempty"` // artifact version installed, when known
	InstalledAt string `json:"installed_at"`      // RFC3339 UTC
	OK          bool   `json:"ok"`
	Detail      string `json:"detail,omitempty"` // short, human, SECRET-FREE
	// PlanHash is the install recipe this attempt ACTUALLY RAN — stamped by the executor
	// at install time, never re-derived by a reader (LANE-P2A design §6c).
	//
	// It is the staleness key's origin, and the reason the chain has to be stamped rather
	// than recomputed: recomputing derives from TODAY's spec, so a spec edited AFTER a
	// passing sandbox run would produce a hash that matches the stored verification and
	// silently RE-VALIDATE it. Stamped at install, the hash stops matching the instant the
	// spec changes, and the rec correctly falls back to installed-untested and asks to be
	// re-verified. A verification's Fingerprint is a verbatim copy of this field.
	PlanHash string `json:"plan_hash,omitempty"`
}

// ReceiptSource is how an installer feeds the ledger without the ledger importing it.
type ReceiptSource interface {
	Receipts() ([]Receipt, error)
}

// Verification is the evidence that a rec actually WORKS: one test/probe outcome.
// Fingerprint pins WHAT was verified — when the rec's catalog definition changes,
// the fingerprint stops matching and the verification is stale by construction (not
// by a clock alone).
type Verification struct {
	Result      string `json:"result"`                // pass|fail|skip
	Source      string `json:"source"`                // "sandbox" (P2b) | "probe" | "manual"
	At          string `json:"at"`                    // RFC3339 UTC
	Fingerprint string `json:"fingerprint,omitempty"` // Fingerprint(catalog entry) at verify time
	Detail      string `json:"detail,omitempty"`      // short, human, SECRET-FREE
}

// Entry is the persisted evidence for ONE rec. It holds no derived state: State is
// computed at read time by Classify from (live detection, receipt, verification).
//
// Extra preserves any field written by a newer tokenomics so a round-trip through an
// older build never destroys data (forward tolerance).
type Entry struct {
	Receipt      *Receipt      `json:"receipt,omitempty"`
	Verification *Verification `json:"verification,omitempty"`
	UpdatedAt    string        `json:"updated_at,omitempty"`

	Extra map[string]json.RawMessage `json:"-"`
}

// entryFields is the closed shape; the Extra-preserving codec below diffs against it.
type entryFields struct {
	Receipt      *Receipt      `json:"receipt,omitempty"`
	Verification *Verification `json:"verification,omitempty"`
	UpdatedAt    string        `json:"updated_at,omitempty"`
}

// UnmarshalJSON decodes the known fields and KEEPS every unknown one in Extra.
func (e *Entry) UnmarshalJSON(b []byte) error {
	var known entryFields
	if err := json.Unmarshal(b, &known); err != nil {
		return err
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(b, &all); err != nil {
		return err
	}
	delete(all, "receipt")
	delete(all, "verification")
	delete(all, "updated_at")
	e.Receipt, e.Verification, e.UpdatedAt = known.Receipt, known.Verification, known.UpdatedAt
	if len(all) > 0 {
		e.Extra = all
	}
	return nil
}

// MarshalJSON writes the known fields plus every preserved unknown one.
func (e Entry) MarshalJSON() ([]byte, error) {
	b, err := json.Marshal(entryFields{Receipt: e.Receipt, Verification: e.Verification, UpdatedAt: e.UpdatedAt})
	if err != nil {
		return nil, err
	}
	if len(e.Extra) == 0 {
		return b, nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	for k, v := range e.Extra {
		if _, clash := m[k]; !clash {
			m[k] = v
		}
	}
	return json.Marshal(m)
}

// Store is the versioned envelope on disk: schema version + per-rec evidence keyed
// by rec ID (map keys sort deterministically in encoding/json, so the file is
// byte-stable across saves).
type Store struct {
	SchemaVersion string           `json:"schema_version"`
	Entries       map[string]Entry `json:"entries"`
}

// Path returns the store's absolute path inside the tool config dir
// (~/.config/tokenomics/rec_ledger.json, honoring $XDG_CONFIG_HOME).
func Path() (string, error) { return safeio.ConfigPath(FileName) }

func empty() Store { return Store{SchemaVersion: SchemaVersion, Entries: map[string]Entry{}} }

// Load reads the ledger. A missing file is an empty ledger, never an error (same
// first-run tolerance as recoverride/usercatalog). A store written by a NEWER schema
// version loads as-is — the version is kept, not clamped, so a save round-trip does
// not silently downgrade it.
func Load() (Store, error) {
	path, err := Path()
	if err != nil {
		return empty(), err
	}
	data, err := safeio.ReadFile(path)
	if err != nil {
		return empty(), nil
	}
	var s Store
	if err := json.Unmarshal(data, &s); err != nil {
		return empty(), fmt.Errorf("ledger: parse %s: %w", path, err)
	}
	if s.SchemaVersion == "" {
		s.SchemaVersion = SchemaVersion
	}
	if s.Entries == nil {
		s.Entries = map[string]Entry{}
	}
	return s, nil
}

// Save writes the ledger durably (atomic temp+rename), 0600, confined to the config
// dir by safeio — evidence can never land in ~/.claude or ~/.codex.
func Save(s Store) (string, error) {
	if s.SchemaVersion == "" {
		s.SchemaVersion = SchemaVersion
	}
	if s.Entries == nil {
		s.Entries = map[string]Entry{}
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return "", fmt.Errorf("ledger: encode: %w", err)
	}
	return safeio.WriteConfigFileAtomic(FileName, data, 0o600)
}

// Get returns the entry for id and whether one exists.
func (s Store) Get(id string) (Entry, bool) {
	if s.Entries == nil {
		return Entry{}, false
	}
	e, ok := s.Entries[id]
	return e, ok
}

// IDs returns the recorded rec IDs in sorted order (stable iteration).
func (s Store) IDs() []string {
	ids := make([]string, 0, len(s.Entries))
	for id := range s.Entries {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// RecordInstall files an install receipt for r.RecID, replacing any prior receipt
// (only the latest install matters). A receipt whose Version differs from the one the
// current verification was taken against does NOT clear that verification — Classify
// derives staleness instead, so evidence is never destroyed.
func (s *Store) RecordInstall(r Receipt, now time.Time) error {
	if r.RecID == "" {
		return fmt.Errorf("ledger: empty rec id")
	}
	if r.InstalledAt == "" {
		r.InstalledAt = now.UTC().Format(time.RFC3339)
	}
	e, _ := s.Get(r.RecID)
	rc := r
	e.Receipt = &rc
	e.UpdatedAt = now.UTC().Format(time.RFC3339)
	s.set(r.RecID, e)
	return nil
}

// RecordVerification files a test/probe outcome for id, replacing any prior one.
func (s *Store) RecordVerification(id string, v Verification, now time.Time) error {
	if id == "" {
		return fmt.Errorf("ledger: empty rec id")
	}
	switch v.Result {
	case ResultPass, ResultFail, ResultSkip:
	default:
		return fmt.Errorf("ledger: invalid verification result %q (want %s|%s|%s)", v.Result, ResultPass, ResultFail, ResultSkip)
	}
	if v.At == "" {
		v.At = now.UTC().Format(time.RFC3339)
	}
	e, _ := s.Get(id)
	vv := v
	e.Verification = &vv
	e.UpdatedAt = now.UTC().Format(time.RFC3339)
	s.set(id, e)
	return nil
}

func (s *Store) set(id string, e Entry) {
	if s.Entries == nil {
		s.Entries = map[string]Entry{}
	}
	s.Entries[id] = e
}

// Fingerprint pins the rec DEFINITION a verification was taken against: id, title and
// the action options (the part of a rec that says what installing/activating it
// actually does). When any of those change, a stored verification no longer describes
// what is on disk today, and Classify marks it stale.
func Fingerprint(e snapshot.CatalogEntry) string {
	sum := sha256.Sum256([]byte(e.ID + "\x00" + e.Title + "\x00" + strings.Join(e.ActionOptions, "\x1f")))
	return hex.EncodeToString(sum[:6])
}

// Input is the live, detected truth about one rec at classification time — the
// half of the evidence the ledger does NOT store, because it is re-derived every
// run from the detection probes that already exist (they ARE the active-check).
type Input struct {
	ID      string
	Present bool // snapshot.CatalogEntry.Present — the probe found it
	// Probed reports whether a detection probe actually RAN for this rec. It is false
	// for a rec the catalog defines but detect has no probe for (today: the method rec
	// `0shot-distilation`, which detect.Methods never returns → Present is false
	// because nothing looked, not because nothing is there). Present=false + Probed=false
	// is "unknown", NOT "absent", and the ledger says so instead of quietly counting it
	// as idea-only-by-evidence.
	Probed      bool
	Fingerprint string // Fingerprint of the rec as it is defined TODAY
}

// InputOf derives the live half of the evidence from a catalog entry.
//
// Probed reads the snapshot's TYPED honesty flag (CatalogEntry.Unprobeable, set by
// the engine from detect: false exactly when no rule/signature covered the rec).
// It deliberately does NOT read Confidence: that field is the CATALOG's static
// estimate-confidence (low/medium/high, authored per rec), not a detection fact —
// it is set on every shipped rec, including the unprobed `0shot-distilation`, so
// keying Probed off it made this honest-unknown path dead code and reported an
// unproven absence as a proven one.
func InputOf(c snapshot.CatalogEntry) Input {
	return Input{ID: c.ID, Present: c.Present, Probed: !c.Unprobeable, Fingerprint: Fingerprint(c)}
}

// Row is the read model: one rec's derived ledger state with the evidence that
// produced it. It is what `tokenomics recs status --ledger --json` emits.
type Row struct {
	ID    string `json:"id"`
	State string `json:"state"` // idea-only|installed-untested|active-tested
	// Reason is the one-line, honest "why this state" (never a claim beyond evidence).
	Reason string `json:"reason"`
	// Installed is the live truth: the detection probe found it, or an OK receipt says
	// it was installed.
	Installed bool `json:"installed"`
	// Probed is false when NO detection probe exists for this rec — its idea-only
	// state is then unproven, not measured.
	Probed bool `json:"probed"`
	// Stale is true when a PASSING verification exists but no longer counts (expired
	// past the TTL, or taken against a different rec fingerprint).
	Stale        bool          `json:"stale,omitempty"`
	Receipt      *Receipt      `json:"receipt,omitempty"`
	Verification *Verification `json:"verification,omitempty"`
}

// Classify derives one rec's ledger state from EVIDENCE ONLY.
//
// The ladder: a passing, fresh, fingerprint-matching verification on an installed rec
// is active-tested; anything installed (probe OR OK receipt) is installed-untested;
// everything else is idea-only. A failing verification never promotes.
func Classify(in Input, e Entry, now time.Time, ttl time.Duration) Row {
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	r := Row{ID: in.ID, Probed: in.Probed, Receipt: e.Receipt, Verification: e.Verification}
	receiptOK := e.Receipt != nil && e.Receipt.OK
	r.Installed = in.Present || receiptOK

	if !r.Installed {
		r.State = StateIdeaOnly
		switch {
		case e.Receipt != nil && !e.Receipt.OK:
			r.Reason = "install attempt failed; not present"
		case !in.Probed:
			r.Reason = "no detection probe for this rec (absence unproven)"
		default:
			r.Reason = "no detection, no install receipt"
		}
		return r
	}

	r.State = StateInstalledUntested
	switch {
	case in.Present && receiptOK:
		r.Reason = "detected present (installed by " + e.Receipt.Method + "); not verified"
	case in.Present:
		r.Reason = "detected present; not verified"
	default:
		r.Reason = "install receipt OK; detection has not confirmed it"
	}

	v := e.Verification
	if v == nil {
		return r
	}
	if v.Result != ResultPass {
		r.Reason = "installed; last verification " + v.Result
		return r
	}
	// A pass only counts while it still describes today's rec, and while it is fresh.
	if in.Fingerprint != "" && v.Fingerprint != "" && v.Fingerprint != in.Fingerprint {
		r.Stale = true
		r.Reason = "installed; verification is stale (rec changed since it was tested)"
		return r
	}
	if at, err := time.Parse(time.RFC3339, v.At); err == nil {
		if now.Sub(at) > ttl {
			r.Stale = true
			r.Reason = "installed; verification expired (older than " + ttl.String() + ")"
			return r
		}
	} else {
		// Unparseable timestamp: keep the evidence, refuse to trust it (fail closed).
		r.Stale = true
		r.Reason = "installed; verification timestamp unreadable"
		return r
	}
	r.State = StateActiveTested
	r.Reason = "installed and verified by " + v.Source + " at " + v.At
	return r
}

// Fingerprinter answers "what, exactly, would we be verifying for this rec today?" —
// the value a stored verification is checked against. It is INJECTED rather than
// hard-coded so the ledger can use the sharpest available answer without importing the
// install engine (the same inversion as ReceiptSource):
//
//	P2a's install.Plan.PlanHash is the sharp answer where a rec has an authored spec —
//	it hashes the actual step commands, declared effects and activation signatures, and
//	deliberately EXCLUDES prose, so rewording a description does not invalidate a real
//	test result but changing what the install DOES always does.
//
//	Fingerprint (below) is the fallback for the recs with no spec — it can only see the
//	catalog definition, which is strictly less than the install recipe.
//
// A nil Fingerprinter means "use the catalog fallback".
type Fingerprinter func(snapshot.CatalogEntry) string

// Rows classifies a whole catalog against the ledger using the catalog fallback
// fingerprint. It is the one seam any frontend (headless `recs status --ledger`, TUI,
// future SPA) reads, so they can never disagree about what is proven.
func Rows(catalog []snapshot.CatalogEntry, s Store, now time.Time, ttl time.Duration) []Row {
	return RowsWith(catalog, s, now, ttl, nil)
}

// RowsWith is Rows with an injected Fingerprinter — the seam the CLI uses to prefer
// P2a's PlanHash over the catalog fallback. Catalog order is preserved.
func RowsWith(catalog []snapshot.CatalogEntry, s Store, now time.Time, ttl time.Duration, fp Fingerprinter) []Row {
	out := make([]Row, 0, len(catalog))
	for _, c := range catalog {
		e, _ := s.Get(c.ID)
		in := InputOf(c)
		if fp != nil {
			if got := fp(c); got != "" {
				in.Fingerprint = got
			}
		}
		out = append(out, Classify(in, e, now, ttl))
	}
	return out
}

// Counts summarizes rows by state — the P2c "ledger complete?" headline.
func Counts(rows []Row) map[string]int {
	m := map[string]int{}
	for _, r := range rows {
		m[r.State]++
	}
	return m
}
