package policy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"tokenomics/internal/core/snapshot"
)

// maxPolicyBytes bounds how many bytes Parse will read from a policy document
// (RES-14, P16). A desired-tool policy is a small list; anything larger is a
// mistake or a hostile oversized document, refused with an explicit error rather
// than read unbounded into memory. The 1-byte-over trick (see ParseReader) lets
// us distinguish "at the cap, valid" from "over the cap, rejected".
const maxPolicyBytes = 1 << 20 // 1 MiB

// maxAliasExpansion caps the number of nodes a document's YAML anchors/aliases
// may expand to (billion-laughs / alias-bomb guard, RES-14). yaml.v3 keeps
// aliases as references when a document is decoded into a *yaml.Node, so the
// bomb only detonates when that tree is resolved into a Go value. We compute the
// would-be expansion size on the compact node tree FIRST and refuse the document
// if it exceeds this hard cap — a deterministic gate, not a heuristic. Real
// policies expand to a few hundred nodes at most.
const maxAliasExpansion = 1 << 20 // 1,048,576 nodes

// CentralReportSchemaVersion identifies the central-report JSON contract. Bump
// it when the payload shape changes in a way a central collector must notice.
//
// cr2 (RES-5) is additive over cr1: it introduces the optional embedded
// `reconcile` brief (nil on the report-only `policy` path, set on `apply`) plus
// the optional `policy.rev`/`policy.locks` echoes. Every other field is
// byte-stable, so a v1 policy's `policy` output is identical to the cr1 golden
// except the `schema_version` value (VAL-POLICY-017). Spine's version-tolerant
// ingest (unknown schema_version ⇒ log+ack) accepts cr2 unchanged (RES-6).
const CentralReportSchemaVersion = "cr2"

// defaultPolicyVersion fixes the schema discriminator's zero value: an omitted
// top-level `version:` is read as v1 (P20, ADR-T1-3), preserving the shipped
// desired-based behavior. Normalize() and normalizeVersion() map 0 → this.
const defaultPolicyVersion = 1

// isSupportedPolicyVersion reports whether v is a tokenomic_choices.yml schema
// version this build understands. v1 shipped (single `tools:` array + per-entry
// `desired:`); v2 enriches each entry with `state`/`pin` and adds top-level
// `rev`/`locks`/`sensitivity` (DESIGN §3.1). Validate() rejects anything else
// (P20 — an unknown future version fails closed rather than being mis-read).
func isSupportedPolicyVersion(v int) bool { return v == 1 || v == 2 }

// PolicyFileName is the canonical desired-tool policy file name.
const PolicyFileName = "tokenomic_choices.yml"

// State is a v2 tool's declared desired state (DESIGN §3.1). It supersedes the
// v1 boolean `desired:`; `state:` wins when both appear. `forbidden` is v2-only
// and enforcement-deferred in Phase-1 (ADR-T1-11): a forbidden-present tool is
// reported non-compliant for dashboard honesty, but no removal is performed.
type State string

const (
	// StateRequired means the tool must be present (and, once applied, active AND working).
	StateRequired State = "required"
	// StateForbidden means the tool must NOT be present (present ⇒ non-compliant; no removal Phase-1).
	StateForbidden State = "forbidden"
	// StateOptional means the tool is never enforced — always compliant.
	StateOptional State = "optional"
)

// isValidState reports whether s is one of the three known v2 states. An empty
// state is valid at the type level (it means "unset — migrate from `desired:`");
// callers that require a resolved state use Resolved().
func isValidState(s State) bool {
	return s == StateRequired || s == StateForbidden || s == StateOptional
}

// Verdict is the SOLE compliance primitive (RES-5, VAL-POLICY-016): every
// desired-vs-detected decision in this package — the `policy` report, the
// `apply` reconcile brief, and any SPA projection — routes through it, so the
// truth table cannot drift between surfaces. Given a resolved State and the
// detected facts (present on the machine; pendingRestart = present-but-not-yet-
// effective, e.g. installed this run and awaiting a harness restart), it returns
// the pair (desired, compliant):
//
//	required:  desired=true,  compliant = present && !pendingRestart
//	optional:  desired=false, compliant = true                       (never enforced)
//	forbidden: desired=false, compliant = !present                   (present ⇒ non-compliant)
//
// An unrecognized state is treated as required (the Resolved() default; callers
// always pass a Resolved() value, never empty). On the report-only `policy` path
// pendingRestart is always false — restart detection is an apply-phase concern.
func Verdict(state State, present, pendingRestart bool) (desired, compliant bool) {
	switch state {
	case StateForbidden:
		return false, !present
	case StateOptional:
		return false, true
	default: // StateRequired and the safe fallback
		return true, present && !pendingRestart
	}
}

// ToolPolicy declares one tool's desired state in the admin policy. Desired is
// the v1 field: a pointer so an omitted `desired:` (the common case — listing a
// tool means you want it) defaults to true, while an explicit `desired: false`
// marks a tool the org opted out of. State is the v2 successor (see Resolved);
// Pin is the v2 approved-Setup revision consumed only by the Phase-2 executor
// (recorded + lint-checked here, never acted on this phase).
type ToolPolicy struct {
	ID      string `yaml:"id" json:"id"`
	Desired *bool  `yaml:"desired,omitempty" json:"desired"`
	State   State  `yaml:"state,omitempty" json:"state,omitempty"` // v2, supersedes Desired
	Pin     string `yaml:"pin,omitempty" json:"pin,omitempty"`     // v2 Phase-2 hash-pin (recorded, not acted on)
	Note    string `yaml:"note,omitempty" json:"note,omitempty"`
}

// Wanted reports whether this tool is desired by the policy (default true when
// `desired:` is omitted). It is the shipped v1 predicate; v2 code uses Resolved.
func (t ToolPolicy) Wanted() bool { return t.Desired == nil || *t.Desired }

// Resolved returns the migrated v2 State for this tool (DESIGN §3.1 migration
// table): an explicit State wins; else the v1 Desired maps `true → required`
// and `false → optional` (NOT forbidden — v1 had no enforcement, so `false`
// only meant "always compliant"); else (both absent) the tool is `required`
// (listing a tool means you want it — the v1 Wanted() default).
func (t ToolPolicy) Resolved() State {
	if t.State != "" {
		return t.State
	}
	if t.Desired != nil {
		if *t.Desired {
			return StateRequired
		}
		return StateOptional
	}
	return StateRequired
}

// Policy is the parsed desired-tool policy (tokenomic_choices.yml). Organization
// is a free-text label for the central collector; it MUST NOT contain secrets
// (it is echoed verbatim into the report) — that is the admin's responsibility
// and is documented in the sample file.
type Policy struct {
	Version      int          `yaml:"version" json:"version"`
	Organization string       `yaml:"organization,omitempty" json:"organization,omitempty"`
	Rev          string       `yaml:"rev,omitempty" json:"rev,omitempty"` // v2: admin-set monotonic revision, echoed to the report
	Tools        []ToolPolicy `yaml:"tools" json:"tools"`
	// Locks are rec ids the dev may NOT locally override. v2: recorded +
	// lint-checked + echoed to the spine as org intent; the org⊕dev-local MERGE
	// that consumes it is a named Phase-2 seam (SEAM-POLICY-MERGE), NOT built here.
	Locks []string `yaml:"locks,omitempty" json:"locks,omitempty"`
	// Sensitivity is the v2 single-owner sensitivity classifier (ADR-16). nil ⇒
	// the classifier is disabled (opt-in via policy, P3); once present it is
	// fail-closed (see SensitivityPolicy.Classify).
	Sensitivity *SensitivityPolicy `yaml:"sensitivity,omitempty" json:"sensitivity,omitempty"`
}

// Normalize returns a canonical v2 form of the policy (DESIGN §3.1): the
// discriminator is resolved to a concrete version (an omitted `version:`
// becomes defaultPolicyVersion, i.e. v1), and every tool's State is set to its
// Resolved() value while the v1 Desired field is cleared to nil. It is a pure
// function — the receiver is not mutated (Tools is deep-copied) — so a v1 file
// migrates to explicit v2 states without disturbing the parsed original.
func (p Policy) Normalize() Policy {
	out := p
	out.Version = normalizeVersion(p.Version)
	out.Tools = make([]ToolPolicy, len(p.Tools))
	for i, t := range p.Tools {
		t.State = t.Resolved()
		t.Desired = nil
		out.Tools[i] = t
	}
	return out
}

// Parse decodes a Policy from tokenomic_choices.yml bytes, then validates it.
// A malformed document or an invalid policy returns an error (never a partial
// policy) so the headless command can exit non-zero (VAL-HEADLESS-003). Parse
// is byte- and alias-bounded (see ParseReader): a hostile oversized or
// alias-bomb document is refused, never read/expanded unbounded.
func Parse(data []byte) (Policy, error) {
	return ParseReader(bytes.NewReader(data))
}

// ParseReader is Parse over a stream. It wraps r in an io.LimitReader capped at
// maxPolicyBytes so an arbitrarily long input can never be read unbounded
// (RES-14, P16): input beyond the cap is refused with an explicit "too large"
// error rather than silently truncated to a valid-looking prefix. It then decodes
// into a compact yaml.Node, enforces the alias-expansion cap (billion-laughs
// guard, VAL-CORE-002) BEFORE resolving the tree into the Policy, and finally
// validates. Peak allocation is bounded by the byte cap and the alias cap,
// independent of how long the underlying stream is.
func ParseReader(r io.Reader) (Policy, error) {
	// Read at most maxPolicyBytes+1: if we get the extra byte, the document
	// exceeds the cap. LimitReader guarantees we never buffer more than that,
	// regardless of the stream's true length.
	raw, err := io.ReadAll(io.LimitReader(r, maxPolicyBytes+1))
	if err != nil {
		return Policy{}, fmt.Errorf("policy: read: %w", err)
	}
	if int64(len(raw)) > maxPolicyBytes {
		return Policy{}, fmt.Errorf("policy: document too large (exceeds %d bytes)", maxPolicyBytes)
	}

	// Decode into a node tree first: this preserves anchors/aliases as references
	// (no expansion), so it is bounded by the document size even for an alias bomb.
	var root yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&root); err != nil {
		if err == io.EOF {
			return Policy{}, fmt.Errorf("policy: parse: empty document")
		}
		return Policy{}, fmt.Errorf("policy: parse: %w", err)
	}

	// Gate the alias bomb on the compact tree BEFORE resolving into a Go value —
	// that resolve step is where an unguarded bomb would exhaust time/memory.
	if err := checkAliasExpansion(&root); err != nil {
		return Policy{}, err
	}

	var p Policy
	if err := root.Decode(&p); err != nil { // Decode tolerates extra keys by default
		return Policy{}, fmt.Errorf("policy: parse: %w", err)
	}
	if err := p.Validate(); err != nil {
		return Policy{}, err
	}
	return p, nil
}

// checkAliasExpansion returns an error if resolving root's anchors/aliases would
// produce more than maxAliasExpansion nodes (a billion-laughs / alias bomb), or
// if it contains a recursive (self-referential) anchor. It walks the COMPACT node
// graph once, memoizing each node's expanded size, with saturating arithmetic and
// an early abort — so the check itself is O(document size) in time and memory and
// never triggers the very expansion it guards against.
func checkAliasExpansion(root *yaml.Node) error {
	memo := map[*yaml.Node]int64{}
	onPath := map[*yaml.Node]bool{}
	var size func(n *yaml.Node) (int64, error)
	size = func(n *yaml.Node) (int64, error) {
		if n == nil {
			return 0, nil
		}
		if v, ok := memo[n]; ok {
			return v, nil
		}
		if onPath[n] {
			return 0, fmt.Errorf("policy: recursive yaml anchor (alias cycle)")
		}
		onPath[n] = true
		var total int64 = 1
		if n.Kind == yaml.AliasNode {
			// An alias expands to exactly its target's expansion.
			s, err := size(n.Alias)
			if err != nil {
				return 0, err
			}
			total = s
		} else {
			for _, c := range n.Content {
				s, err := size(c)
				if err != nil {
					return 0, err
				}
				total += s
				if total > maxAliasExpansion {
					return 0, errAliasBomb
				}
			}
		}
		delete(onPath, n)
		if total > maxAliasExpansion {
			return 0, errAliasBomb
		}
		memo[n] = total
		return total, nil
	}
	_, err := size(root)
	return err
}

// errAliasBomb is the single "expansion too large" verdict (VAL-CORE-002).
var errAliasBomb = fmt.Errorf("policy: yaml alias expansion exceeds %d nodes (billion-laughs guard)", maxAliasExpansion)

// Validate checks the policy is well-formed enough to report against: a known
// schema version, at least one tool, and every tool a non-empty, unique id.
func (p Policy) Validate() error {
	if p.Version != 0 && !isSupportedPolicyVersion(p.Version) {
		return fmt.Errorf("policy: unsupported version %d (supported: 1, 2)", p.Version)
	}
	if len(p.Tools) == 0 {
		return fmt.Errorf("policy: no tools declared (add a `tools:` list)")
	}
	seen := map[string]bool{}
	for i, t := range p.Tools {
		id := strings.TrimSpace(t.ID)
		if id == "" {
			return fmt.Errorf("policy: tool #%d has an empty id", i+1)
		}
		if seen[id] {
			return fmt.Errorf("policy: duplicate tool id %q", id)
		}
		seen[id] = true
	}
	return nil
}

// Load reads and parses a policy file from disk. A missing or unreadable file is
// a real error (VAL-HEADLESS-003 error case). It streams the file through the
// byte-capped ParseReader, so an oversized policy file is never slurped whole
// into memory (RES-14).
func Load(path string) (Policy, error) {
	f, err := os.Open(path)
	if err != nil {
		return Policy{}, fmt.Errorf("policy: load %s: %w", path, err)
	}
	defer f.Close()
	p, err := ParseReader(f)
	if err != nil {
		return Policy{}, err
	}
	return p, nil
}

// DefaultPaths lists where the policy file is looked up when --policy is not
// given, most-specific first: the current directory, then the tool config dir.
func DefaultPaths() []string {
	paths := []string{PolicyFileName}
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		if home, err := os.UserHomeDir(); err == nil {
			base = filepath.Join(home, ".config")
		}
	}
	if base != "" {
		paths = append(paths, filepath.Join(base, "tokenomics", PolicyFileName))
	}
	return paths
}

// Resolve picks the policy file path. An explicit flagPath is returned as-is
// (Load reports it unreadable if it does not exist, so a bad --policy exits
// non-zero). With no flag, the first existing DefaultPaths entry wins; if none
// exist it returns an error naming where it looked.
func Resolve(flagPath string) (string, error) {
	if strings.TrimSpace(flagPath) != "" {
		return flagPath, nil
	}
	cands := DefaultPaths()
	for _, c := range cands {
		if fi, err := os.Stat(c); err == nil && !fi.IsDir() {
			return c, nil
		}
	}
	return "", fmt.Errorf("policy: no %s found (looked in: %s); pass --policy <path>", PolicyFileName, strings.Join(cands, ", "))
}

// ---------------------------------------------------------------------------
// Central report
// ---------------------------------------------------------------------------

// ToolCompliance is one tool's desired-vs-detected verdict.
//
// Compliant is the phase-1 semantics: a desired tool must be present; a
// not-desired tool is always compliant (nothing is enforced/forbidden this
// phase). Known is false when the policy names a tool id the product catalog
// does not recognize — surfaced so a typo'd id is visible rather than silently
// counted as absent.
type ToolCompliance struct {
	ID        string `json:"id"`
	Title     string `json:"title,omitempty"`
	Category  string `json:"category,omitempty"`
	Desired   bool   `json:"desired"`
	Present   bool   `json:"present"`
	Compliant bool   `json:"compliant"`
	Known     bool   `json:"known"`
	Note      string `json:"note,omitempty"`
}

// ComplianceSummary rolls up the per-tool verdicts for a collector's dashboard.
type ComplianceSummary struct {
	Total          int      `json:"total"`
	DesiredCount   int      `json:"desired_count"`
	PresentCount   int      `json:"present_count"`
	CompliantCount int      `json:"compliant_count"`
	NonCompliant   int      `json:"noncompliant_count"`
	FullyCompliant bool     `json:"fully_compliant"`
	Missing        []string `json:"missing"`          // desired but not present, sorted
	UnknownToolIDs []string `json:"unknown_tool_ids"` // policy ids not in the catalog, sorted
}

// ReportHost carries the non-secret host facts a collector keys reports by.
type ReportHost struct {
	Hostname    string `json:"hostname"`
	OS          string `json:"os"`
	Arch        string `json:"arch"`
	ToolVersion string `json:"tool_version"`
}

// PolicyMeta echoes the policy's identifying metadata (never any secret). Rev
// and Locks are v2 echoes (RES-5): Rev carries the admin's monotonic revision on
// BOTH the `policy` and `apply` reports (VAL-POLICY-019 — apply does not rely on
// ReconcileBrief.PolicyRev, which is nil on the report-only path); Locks echoes
// the org's non-overridable rec ids verbatim as intent (VAL-POLICY-024 — recorded
// and echoed, no org⊕dev merge runs this phase; SEAM-POLICY-MERGE is deferred).
// Both are omitempty, so a v1 policy that sets neither stays byte-identical to the
// cr1 golden (VAL-POLICY-017).
type PolicyMeta struct {
	Version      int      `json:"version"`
	Organization string   `json:"organization,omitempty"`
	Source       string   `json:"source"`
	ToolCount    int      `json:"tool_count"`
	Rev          string   `json:"rev,omitempty"`
	Locks        []string `json:"locks,omitempty"`
}

// TokenomicsBrief is the headline economics a central collector wants alongside
// compliance. All figures are computed live in the snapshot (never hardcoded)
// and contain no secrets.
type TokenomicsBrief struct {
	RatingScore           int     `json:"rating_score"`
	RatingGrade           string  `json:"rating_grade"`
	TokenomicsMultiplier  float64 `json:"tokenomics_multiplier"`
	TotalTokens           int64   `json:"total_tokens"`
	TotalSavingsUSD       float64 `json:"total_savings_usd"`
	PlanSubsidyMultiplier float64 `json:"plan_subsidy_multiplier"`
}

// UploadStatus describes central upload for THIS report payload. The report
// BUILDER never transmits — device-initiated central upload is the separate
// `tokenomics agent push` verb (a real mTLS POST to /v1/report, not a stub).
// Enabled=false here means "this builder does not itself upload"; Status
// "reporting-only" names that, and Note points at the verb that does upload.
// (B7: the old "deferred" wording predated `agent push` and was misleading.)
type UploadStatus struct {
	Enabled bool   `json:"enabled"`
	Status  string `json:"status"`
	Note    string `json:"note"`
}

// CentralReport is the structured payload the headless policy command emits for
// a central collector: host identity, the policy it evaluated, per-tool
// compliance, a summary, headline economics, and the upload stub.
type CentralReport struct {
	SchemaVersion string            `json:"schema_version"`
	GeneratedAt   time.Time         `json:"generated_at"`
	Host          ReportHost        `json:"host"`
	Policy        PolicyMeta        `json:"policy"`
	Tools         []ToolCompliance  `json:"tools"`
	Summary       ComplianceSummary `json:"summary"`
	Tokenomics    TokenomicsBrief   `json:"tokenomics"`
	Upload        UploadStatus      `json:"upload"`
	// Reconcile is the embedded apply-phase brief (RES-5, cr2). It is nil on the
	// report-only `policy` path — the `reconcile` key is then omitted entirely
	// (VAL-POLICY-018) — and set by applyplan.BuildReconcileReport on `apply`.
	// The builder lives in applyplan (which imports policy one-way, breaking the
	// cycle); the TYPES live here so policy stays a leaf (VAL-POLICY-025).
	Reconcile *ReconcileBrief `json:"reconcile,omitempty"`
}

// uploadStatusNote is the single source of the upload-status statement
// (VAL-HEADLESS-002 scope), surfaced in every central report. The report builder
// itself does not transmit; device-initiated central upload is real via `agent
// push`. Tool install/enforcement remains deferred.
const uploadStatusNote = "reporting only — this payload is not auto-uploaded; run `tokenomics agent push` to send it to the control plane over mTLS. Tool install/enforcement remains deferred."

// BuildCentralReport evaluates pol against the detection-driven catalog presence
// in snap and returns the central-report payload. source is the policy file path
// (echoed into PolicyMeta). now stamps GeneratedAt (UTC). It is a pure function
// of its inputs — deterministic given the same policy, snapshot, and time.
func BuildCentralReport(pol Policy, source string, snap snapshot.Snapshot, now time.Time) CentralReport {
	// Index catalog presence by id (detection-driven; never falsely green).
	present := map[string]snapshot.CatalogEntry{}
	for _, e := range snap.Catalog {
		present[e.ID] = e
	}

	tools := make([]ToolCompliance, 0, len(pol.Tools))
	// Initialize as empty (non-nil) slices so the emitted JSON is always an array
	// ("missing": [], "unknown_tool_ids": []) — matching the documented central-
	// report schema — rather than null, which a strict array-consuming collector
	// could choke on.
	missing, unknown := []string{}, []string{}
	var desiredCount, presentCount, compliantCount int
	for _, tp := range pol.Tools {
		entry, known := present[tp.ID]
		isPresent := known && entry.Present
		// Route every verdict through the single compliance primitive (RES-5),
		// keyed on the tool's resolved State. For a v1 policy this is byte-identical
		// to the shipped desired-boolean logic (required→desired, optional→!desired,
		// both compliant iff present); for a genuinely-v2 policy it additionally
		// makes a forbidden-and-present tool non-compliant (VAL-POLICY-023), which
		// the old `!desired || present` shortcut wrongly reported compliant. The
		// report path never pends a restart, so pendingRestart is false here.
		desired, compliant := Verdict(tp.Resolved(), isPresent, false)

		tc := ToolCompliance{
			ID:        tp.ID,
			Desired:   desired,
			Present:   isPresent,
			Compliant: compliant,
			Known:     known,
			Note:      tp.Note,
		}
		if known {
			tc.Title = entry.Title
			tc.Category = entry.Category
		}
		tools = append(tools, tc)

		if desired {
			desiredCount++
		}
		if isPresent {
			presentCount++
		}
		if compliant {
			compliantCount++
		}
		if desired && !isPresent {
			missing = append(missing, tp.ID)
		}
		if !known {
			unknown = append(unknown, tp.ID)
		}
	}
	sort.Strings(missing)
	sort.Strings(unknown)

	summary := ComplianceSummary{
		Total:          len(tools),
		DesiredCount:   desiredCount,
		PresentCount:   presentCount,
		CompliantCount: compliantCount,
		NonCompliant:   len(tools) - compliantCount,
		FullyCompliant: compliantCount == len(tools),
		Missing:        missing,
		UnknownToolIDs: unknown,
	}

	return CentralReport{
		SchemaVersion: CentralReportSchemaVersion,
		GeneratedAt:   now.UTC(),
		Host: ReportHost{
			Hostname:    snap.System.Hostname,
			OS:          snap.System.OS,
			Arch:        snap.System.Arch,
			ToolVersion: snap.System.ToolVersion,
		},
		Policy: PolicyMeta{
			Version:      normalizeVersion(pol.Version),
			Organization: pol.Organization,
			Source:       source,
			ToolCount:    len(pol.Tools),
			Rev:          pol.Rev,   // v2 echo, both paths (VAL-POLICY-019)
			Locks:        pol.Locks, // v2 echo, org intent (VAL-POLICY-024)
		},
		Tools:   tools,
		Summary: summary,
		Tokenomics: TokenomicsBrief{
			RatingScore:           snap.Rating.Score,
			RatingGrade:           snap.Rating.Grade,
			TokenomicsMultiplier:  snap.Rating.TokenomicsMultiplier,
			TotalTokens:           snap.Windows.Total.Tokens.TotalTokens,
			TotalSavingsUSD:       snap.Savings.TotalUSD,
			PlanSubsidyMultiplier: snap.Savings.PlanSubsidyMultiplier,
		},
		Upload: UploadStatus{
			Enabled: false,
			Status:  "reporting-only",
			Note:    uploadStatusNote,
		},
	}
}

// normalizeVersion maps an omitted (0) version to defaultPolicyVersion (v1) so
// the report and Normalize() always name a concrete version. A version-less
// file is therefore read as v1, preserving shipped desired-based behavior.
func normalizeVersion(v int) int {
	if v == 0 {
		return defaultPolicyVersion
	}
	return v
}

// JSON returns the deterministic, indented JSON encoding of the central report —
// the payload emitted to stdout for a central collector. It escapes no HTML and
// contains no map fields, so the byte output is stable for a given input.
func (r CentralReport) JSON() ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(r); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}
