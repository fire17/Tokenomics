// Package policy implements the enterprise tool-policy surface (VAL-HEADLESS-002).
//
// An admin declares a DESIRED tool policy — which recommendations developers
// should have — in a YAML file named tokenomic_choices.yml. The headless
// service reads it, compares each declared tool against what the machine
// actually has (the snapshot's detection-driven catalog presence), and emits a
// structured "central report" payload suitable for a central collector.
//
// SCOPE (AGENTS.md hard rule #3, VAL-HEADLESS-002): this is REPORTING ONLY.
// No install, no enforcement, and no real upload happen here. The central
// report carries an Upload stub whose status is "deferred" and documents that
// enforcement/install and real upload are a later phase. Keeping the interfaces
// clean for that phase is the point of this package.
//
// This is a core engine package (VAL-ARCH-001): it imports only the standard
// library, the leaf snapshot contract, and the YAML parser — never a
// presentation/TUI package. It prints no secret values (AGENTS.md hard rule #6):
// only tool ids, presence booleans, host facts already in the snapshot, and
// headline economics — never a credential, key, token, or account identifier.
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
const CentralReportSchemaVersion = "cr1"

// supportedPolicyVersion is the tokenomic_choices.yml schema version this build
// understands. Version 0 (omitted) is treated as the current version.
const supportedPolicyVersion = 1

// PolicyFileName is the canonical desired-tool policy file name.
const PolicyFileName = "tokenomic_choices.yml"

// ToolPolicy declares one tool's desired state in the admin policy. Desired is
// a pointer so an omitted `desired:` (the common case — listing a tool means
// you want it) defaults to true, while an explicit `desired: false` marks a
// tool the org has deliberately opted out of (not required this phase; never
// forbidden — there is no enforcement).
type ToolPolicy struct {
	ID      string `yaml:"id" json:"id"`
	Desired *bool  `yaml:"desired,omitempty" json:"desired"`
	Note    string `yaml:"note,omitempty" json:"note,omitempty"`
}

// Wanted reports whether this tool is desired by the policy (default true when
// `desired:` is omitted).
func (t ToolPolicy) Wanted() bool { return t.Desired == nil || *t.Desired }

// Policy is the parsed desired-tool policy (tokenomic_choices.yml). Organization
// is a free-text label for the central collector; it MUST NOT contain secrets
// (it is echoed verbatim into the report) — that is the admin's responsibility
// and is documented in the sample file.
type Policy struct {
	Version      int          `yaml:"version" json:"version"`
	Organization string       `yaml:"organization,omitempty" json:"organization,omitempty"`
	Tools        []ToolPolicy `yaml:"tools" json:"tools"`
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
	if p.Version != 0 && p.Version != supportedPolicyVersion {
		return fmt.Errorf("policy: unsupported version %d (supported: %d)", p.Version, supportedPolicyVersion)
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

// PolicyMeta echoes the policy's identifying metadata (never any secret).
type PolicyMeta struct {
	Version      int    `json:"version"`
	Organization string `json:"organization,omitempty"`
	Source       string `json:"source"`
	ToolCount    int    `json:"tool_count"`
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

// UploadStatus is the STUB for the deferred central-upload phase. No network
// call is made this phase; Enabled is always false and Status is "deferred".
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
}

// deferredUploadNote is the single source of the enforcement/upload deferral
// statement (VAL-HEADLESS-002 scope). It is surfaced in every central report.
const deferredUploadNote = "reporting only — tool install/enforcement and real central upload are deferred to a later phase"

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
		desired := tp.Wanted()
		entry, known := present[tp.ID]
		isPresent := known && entry.Present
		compliant := !desired || isPresent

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
			Status:  "deferred",
			Note:    deferredUploadNote,
		},
	}
}

// normalizeVersion maps an omitted (0) version to the current schema version so
// the report always names a concrete version.
func normalizeVersion(v int) int {
	if v == 0 {
		return supportedPolicyVersion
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
