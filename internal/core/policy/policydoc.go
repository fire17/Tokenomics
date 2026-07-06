package policy

// PolicyDoc is the JSON projection of a Policy for the admin SPA editor (RES-4).
// It is the decode/schema target the SPA binds to when reading or editing
// tokenomic_choices.yml over the wire. The projection is CANONICAL v2: every
// tool carries an explicit `state` (the v1 `desired:` boolean is migrated away
// via Normalize), so the editor never has to interpret the legacy field, and the
// sensitivity block uses exactly the reconciled RES-4 keys default_sensitive /
// non_sensitive_repos / required_auth_for_sensitive (VAL-CONFIG-017) by reusing
// SensitivityPolicy verbatim — one source of truth for those keys.
type PolicyDoc struct {
	Version      int                `json:"version"`
	Organization string             `json:"organization,omitempty"`
	Rev          string             `json:"rev,omitempty"`
	Tools        []PolicyDocTool    `json:"tools"`
	Locks        []string           `json:"locks,omitempty"`
	Sensitivity  *SensitivityPolicy `json:"sensitivity,omitempty"`
}

// PolicyDocTool is one tool in a PolicyDoc: the canonical v2 shape with an
// explicit resolved state. Pin and Note are echoed when set (Pin is a Phase-2
// hash-pin, recorded not acted on).
type PolicyDocTool struct {
	ID    string `json:"id"`
	State State  `json:"state"`
	Pin   string `json:"pin,omitempty"`
	Note  string `json:"note,omitempty"`
}

// NewPolicyDoc projects a parsed Policy into its SPA editor form. It normalizes
// first (Normalize is pure — the argument is not mutated), so a v1 policy is
// migrated to explicit states and an omitted version is resolved to 1. Tools is
// always a non-nil slice so the JSON is `"tools": []` (never null) for a strict
// array-consuming decoder.
func NewPolicyDoc(p Policy) PolicyDoc {
	n := p.Normalize()
	tools := make([]PolicyDocTool, 0, len(n.Tools))
	for _, t := range n.Tools {
		tools = append(tools, PolicyDocTool{
			ID:    t.ID,
			State: t.State, // Normalize set this to Resolved()
			Pin:   t.Pin,
			Note:  t.Note,
		})
	}
	return PolicyDoc{
		Version:      n.Version,
		Organization: n.Organization,
		Rev:          n.Rev,
		Tools:        tools,
		Locks:        n.Locks,
		Sensitivity:  n.Sensitivity,
	}
}
