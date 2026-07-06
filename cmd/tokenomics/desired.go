// `tokenomics desired` — admin-side DesiredState authoring, diffing, and dry-run.
// These verbs let an operator compose the canonical DesiredState an org signs and
// deploys, compare two units, and preview what an agent's reconcile would DO
// against a machine's detected state — all WITHOUT signing (signing is the online
// sub-key seam) and WITHOUT applying (apply is the headless reconcile loop). They
// are non-interactive and safe under a pipe.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"tokenomics/internal/core/applyplan"
	"tokenomics/internal/core/config"
	"tokenomics/internal/core/engine"
	"tokenomics/internal/core/policy"
	"tokenomics/internal/core/snapshot"
	"tokenomics/internal/wire"
)

const desiredSchemaVersion = "ds1"

// dispatchDesired routes `tokenomics desired <verb>`.
func dispatchDesired(args []string, stdout, stderr *os.File) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "tokenomics desired: a verb is required (author, diff, dry-run)")
		return 2
	}
	switch args[0] {
	case "author":
		return runDesiredAuthor(args[1:], stdout, stderr)
	case "diff":
		return runDesiredDiff(args[1:], stdout, stderr)
	case "dry-run":
		return runDesiredDryRun(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "tokenomics desired: unknown verb %q (try: author, diff, dry-run)\n", args[0])
		return 2
	}
}

// runDesiredAuthor builds the canonical (UNSIGNED) DesiredState from a
// tokenomic_choices.yml policy and prints it as JSON. The output is the exact
// unit an org signer then stamps with the online sub-key — SignedBy/Sig are left
// empty here (authoring never signs).
func runDesiredAuthor(args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("tokenomics desired author", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		policyPath string
		configID   string
		rev        string
		version    uint64
	)
	fs.StringVar(&policyPath, "policy", "", "path to the desired-tool policy ("+policy.PolicyFileName+")")
	fs.StringVar(&configID, "config-id", "cfg-local", "config id to stamp into the unit")
	fs.StringVar(&rev, "rev", "", "config rev to stamp (default: content hash of the policy)")
	fs.Uint64Var(&version, "version", 1, "monotonic DesiredState Version")
	fs.Usage = func() {
		fmt.Fprintf(stderr, `tokenomics desired author — compose the canonical (unsigned) DesiredState

Usage:
  tokenomics desired author --policy PATH [--config-id ID] [--rev REV] [--version N]

Reads a %s policy and emits the canonical DesiredState JSON an org signer stamps
with the online sub-key. SignedBy/Sig are empty (authoring never signs).
`, policy.PolicyFileName)
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	resolved, err := policy.Resolve(policyPath)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics: %v\n", err)
		return 1
	}
	pol, err := policy.Load(resolved)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics: %v\n", err)
		return 1
	}
	wp := policyToWire(pol)
	if rev == "" {
		rev = policyRev(wp)
	}
	d := wire.DesiredState{
		SchemaVersion: desiredSchemaVersion,
		ConfigID:      configID,
		Rev:           rev,
		Version:       version,
		Policy:        wp,
		Sensitivity:   sensitivityToWire(pol.Sensitivity),
		Window: wire.DeployWindow{
			Days: []int{1, 2, 3, 4, 5}, Start: "22:00", End: "06:00", TZ: "device-local",
		},
	}
	return printJSON(stdout, stderr, d)
}

// desiredDiff is the structured diff of two DesiredStates (deterministic JSON).
type desiredDiff struct {
	SchemaVersion *fromTo    `json:"schema_version,omitempty"`
	ConfigID      *fromTo    `json:"config_id,omitempty"`
	Rev           *fromTo    `json:"rev,omitempty"`
	Version       *fromToU64 `json:"version,omitempty"`
	Tools         []toolDiff `json:"tools"`
	Sensitivity   *sensDiff  `json:"sensitivity,omitempty"`
	Changed       bool       `json:"changed"`
}

type fromTo struct {
	From string `json:"from"`
	To   string `json:"to"`
}
type fromToU64 struct {
	From uint64 `json:"from"`
	To   uint64 `json:"to"`
}

// toolDiff is one tool's delta between the two units. Change ∈ added|removed|changed.
type toolDiff struct {
	ID     string `json:"id"`
	Change string `json:"change"`
	From   *bool  `json:"from,omitempty"`
	To     *bool  `json:"to,omitempty"`
}

type sensDiff struct {
	DefaultSensitive         *fromToBool `json:"default_sensitive,omitempty"`
	NonSensitiveReposAdded   []string    `json:"non_sensitive_repos_added,omitempty"`
	NonSensitiveReposRemoved []string    `json:"non_sensitive_repos_removed,omitempty"`
	RequiredAuthAdded        []string    `json:"required_auth_added,omitempty"`
	RequiredAuthRemoved      []string    `json:"required_auth_removed,omitempty"`
}
type fromToBool struct {
	From bool `json:"from"`
	To   bool `json:"to"`
}

// runDesiredDiff compares two DesiredState JSON files and prints a structured,
// deterministic diff (the review artifact before a deploy). Pure — no detection,
// no network.
func runDesiredDiff(args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("tokenomics desired diff", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var fromPath, toPath string
	fs.StringVar(&fromPath, "from", "", "path to the baseline DesiredState JSON (required)")
	fs.StringVar(&toPath, "to", "", "path to the candidate DesiredState JSON (required)")
	fs.Usage = func() {
		fmt.Fprintln(stderr, `tokenomics desired diff — structured diff of two DesiredState units

Usage:
  tokenomics desired diff --from A.json --to B.json`)
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fromPath == "" || toPath == "" {
		fmt.Fprintln(stderr, "tokenomics desired diff: --from and --to are required")
		return 2
	}
	a, err := loadDesiredFile(fromPath)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics: %v\n", err)
		return 1
	}
	b, err := loadDesiredFile(toPath)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics: %v\n", err)
		return 1
	}
	return printJSON(stdout, stderr, diffDesired(a, b))
}

// runDesiredDryRun previews the reconcile plan a desired unit would produce
// against a machine's detected state — the ensure/forbid/noop steps an agent's
// apply WOULD run — without applying anything. Detection comes from a captured
// snapshot (--snapshot, deterministic) or the live machine (default).
func runDesiredDryRun(args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("tokenomics desired dry-run", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var desiredPath, snapPath, provider string
	fs.StringVar(&desiredPath, "desired", "", "path to the DesiredState JSON to preview (required)")
	fs.StringVar(&snapPath, "snapshot", "", "path to a captured snapshot JSON (default: assemble live detection)")
	fs.StringVar(&provider, "provider", "native", "usage data provider when assembling live: native or ccusage")
	fs.Usage = func() {
		fmt.Fprintln(stderr, `tokenomics desired dry-run — preview the reconcile plan (no apply)

Usage:
  tokenomics desired dry-run --desired D.json [--snapshot S.json] [--provider native]`)
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if desiredPath == "" {
		fmt.Fprintln(stderr, "tokenomics desired dry-run: --desired is required")
		return 2
	}
	d, err := loadDesiredFile(desiredPath)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics: %v\n", err)
		return 1
	}
	snap, code, ok := dryRunSnapshot(snapPath, provider, stderr)
	if !ok {
		return code
	}
	pol := wireToPolicy(d.Policy)
	plan := applyplan.Plan(pol, snap, time.Time{})
	return printJSON(stdout, stderr, map[string]any{
		"config_id":  d.ConfigID,
		"rev":        d.Rev,
		"version":    d.Version,
		"actionable": plan.Actionable,
		"steps":      plan.Steps,
	})
}

// dryRunSnapshot loads a captured snapshot from path, or assembles a live one.
func dryRunSnapshot(path, provider string, stderr *os.File) (snapshot.Snapshot, int, bool) {
	if path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			fmt.Fprintf(stderr, "tokenomics: read snapshot: %v\n", err)
			return snapshot.Snapshot{}, 1, false
		}
		var snap snapshot.Snapshot
		if err := json.Unmarshal(b, &snap); err != nil {
			fmt.Fprintf(stderr, "tokenomics: parse snapshot: %v\n", err)
			return snapshot.Snapshot{}, 1, false
		}
		return snap, 0, true
	}
	cfg, _, err := config.LoadOrDefault(config.UserConfigPath())
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics: config error: %v\n", err)
		return snapshot.Snapshot{}, 1, false
	}
	snap, err := engine.Assemble(context.Background(), engine.Options{
		ToolVersion: version, Config: cfg, DataProviderID: provider,
	})
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics: %v\n", err)
		return snapshot.Snapshot{}, 1, false
	}
	return snap, 0, true
}

// ---- pure helpers ----------------------------------------------------------

// diffDesired computes the structured diff a→b.
func diffDesired(a, b wire.DesiredState) desiredDiff {
	out := desiredDiff{Tools: []toolDiff{}}
	if a.SchemaVersion != b.SchemaVersion {
		out.SchemaVersion = &fromTo{a.SchemaVersion, b.SchemaVersion}
	}
	if a.ConfigID != b.ConfigID {
		out.ConfigID = &fromTo{a.ConfigID, b.ConfigID}
	}
	if a.Rev != b.Rev {
		out.Rev = &fromTo{a.Rev, b.Rev}
	}
	if a.Version != b.Version {
		out.Version = &fromToU64{a.Version, b.Version}
	}
	out.Tools = diffTools(a.Policy.Tools, b.Policy.Tools)
	out.Sensitivity = diffSensitivity(a.Sensitivity, b.Sensitivity)
	out.Changed = out.SchemaVersion != nil || out.ConfigID != nil || out.Rev != nil ||
		out.Version != nil || len(out.Tools) > 0 || out.Sensitivity != nil
	return out
}

// diffTools returns the RecID-sorted per-tool deltas between two tool lists.
func diffTools(a, b []wire.ToolPolicy) []toolDiff {
	am := map[string]*bool{}
	order := []string{}
	seen := map[string]bool{}
	for _, t := range a {
		am[t.ID] = t.Desired
		if !seen[t.ID] {
			order = append(order, t.ID)
			seen[t.ID] = true
		}
	}
	bm := map[string]*bool{}
	for _, t := range b {
		bm[t.ID] = t.Desired
		if !seen[t.ID] {
			order = append(order, t.ID)
			seen[t.ID] = true
		}
	}
	sortStrings(order)
	out := []toolDiff{}
	for _, id := range order {
		av, inA := am[id]
		bv, inB := bm[id]
		switch {
		case inA && !inB:
			out = append(out, toolDiff{ID: id, Change: "removed", From: av})
		case !inA && inB:
			out = append(out, toolDiff{ID: id, Change: "added", To: bv})
		case boolPtrNe(av, bv):
			out = append(out, toolDiff{ID: id, Change: "changed", From: av, To: bv})
		}
	}
	return out
}

// diffSensitivity returns the sensitivity delta, or nil when unchanged.
func diffSensitivity(a, b wire.SensitivityPolicy) *sensDiff {
	d := &sensDiff{}
	changed := false
	if a.DefaultSensitive != b.DefaultSensitive {
		d.DefaultSensitive = &fromToBool{a.DefaultSensitive, b.DefaultSensitive}
		changed = true
	}
	if add, rem := stringSetDelta(a.NonSensitiveRepos, b.NonSensitiveRepos); len(add) > 0 || len(rem) > 0 {
		d.NonSensitiveReposAdded, d.NonSensitiveReposRemoved = add, rem
		changed = true
	}
	if add, rem := stringSetDelta(a.RequiredAuthForSensitive, b.RequiredAuthForSensitive); len(add) > 0 || len(rem) > 0 {
		d.RequiredAuthAdded, d.RequiredAuthRemoved = add, rem
		changed = true
	}
	if !changed {
		return nil
	}
	return d
}

// policyToWire maps a parsed policy.Policy to the wire.Policy mirror. Each tool's
// desired bool is derived from its resolved v2 state (required/optional → true,
// forbidden → false) so an authored unit reflects the policy intent.
func policyToWire(p policy.Policy) wire.Policy {
	wp := wire.Policy{Version: p.Version, Organization: p.Organization, Tools: make([]wire.ToolPolicy, 0, len(p.Tools))}
	for _, t := range p.Tools {
		want := t.Resolved() != policy.StateForbidden
		wp.Tools = append(wp.Tools, wire.ToolPolicy{ID: t.ID, Desired: boolPtr(want), Note: ""})
	}
	return wp
}

// wireToPolicy maps a wire.Policy mirror back to a policy.Policy so applyplan can
// diff it. The Desired pointer carries the required/forbidden intent (Resolved
// reads it when State is empty).
func wireToPolicy(wp wire.Policy) policy.Policy {
	p := policy.Policy{Version: wp.Version, Organization: wp.Organization, Tools: make([]policy.ToolPolicy, 0, len(wp.Tools))}
	for _, t := range wp.Tools {
		p.Tools = append(p.Tools, policy.ToolPolicy{ID: t.ID, Desired: t.Desired})
	}
	return p
}

// sensitivityToWire maps policy.SensitivityPolicy (nil → an empty, fail-closed
// wire value) to the wire mirror carried inside the DesiredState.
func sensitivityToWire(s *policy.SensitivityPolicy) wire.SensitivityPolicy {
	if s == nil {
		return wire.SensitivityPolicy{DefaultSensitive: true}
	}
	return wire.SensitivityPolicy{
		DefaultSensitive:         s.DefaultSensitive,
		NonSensitiveRepos:        s.NonSensitiveRepos,
		RequiredAuthForSensitive: s.RequiredAuthForSensitive,
	}
}

// policyRev is a content-addressed rev over the wire policy (stable hash).
func policyRev(wp wire.Policy) string {
	b, _ := json.Marshal(wp)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])[:16]
}

func loadDesiredFile(path string) (wire.DesiredState, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return wire.DesiredState{}, fmt.Errorf("read %s: %w", path, err)
	}
	var d wire.DesiredState
	if err := json.Unmarshal(b, &d); err != nil {
		return wire.DesiredState{}, fmt.Errorf("parse %s: %w", path, err)
	}
	return d, nil
}

// printJSON writes v as 2-space-indented JSON + newline (stable for goldens).
func printJSON(stdout, stderr *os.File, v any) int {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics: encode: %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, string(b))
	return 0
}

func boolPtr(b bool) *bool { return &b }

func boolPtrNe(a, b *bool) bool {
	if (a == nil) != (b == nil) {
		return true
	}
	if a == nil {
		return false
	}
	return *a != *b
}

// stringSetDelta returns (added, removed) between two string slices as sets,
// sorted for determinism.
func stringSetDelta(a, b []string) (added, removed []string) {
	as, bs := map[string]bool{}, map[string]bool{}
	for _, s := range a {
		as[s] = true
	}
	for _, s := range b {
		bs[s] = true
	}
	for s := range bs {
		if !as[s] {
			added = append(added, s)
		}
	}
	for s := range as {
		if !bs[s] {
			removed = append(removed, s)
		}
	}
	sortStrings(added)
	sortStrings(removed)
	return added, removed
}

// sortStrings is a small insertion sort (lists here are tiny) to avoid pulling
// sort into this file's import set churn during concurrent edits.
func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}
