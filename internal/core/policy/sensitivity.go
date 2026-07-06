package policy

import (
	"path"
	"strings"
)

// SensitivityPolicy is the v2 desired-state classifier that decides whether the
// working repository is "sensitive" (RES-4, ADR-16 — single owner). It is
// declared under the top-level `sensitivity:` key of tokenomic_choices.yml.
//
// The wire keys are canonical across tracks (RES-4): `default_sensitive`,
// `non_sensitive_repos`, and `required_auth_for_sensitive`. The last field is
// added because spine's DESIGN §9 classifier requires it — sensitive work MUST
// run on an auth mode ∈ RequiredAuthForSensitive (e.g. api / enterprise), never
// a personal/Max account. This package OWNS the classification; the router
// gating that consumes RequiredAuthForSensitive lives in the §F track.
//
// The whole struct is opt-in: a nil *SensitivityPolicy on a Policy means the
// classifier is disabled and no sensitivity check runs. Once present, it is
// fail-closed (see Classify).
type SensitivityPolicy struct {
	// DefaultSensitive is the verdict when no non_sensitive_repos glob matches
	// (or there are no remotes to test). Setting it true means "treat every repo
	// as sensitive unless explicitly whitelisted" — the fail-closed default.
	DefaultSensitive bool `yaml:"default_sensitive" json:"default_sensitive"`
	// NonSensitiveRepos is a whitelist of git-remote globs. A repo whose remote
	// matches any of these is classified non-sensitive.
	NonSensitiveRepos []string `yaml:"non_sensitive_repos" json:"non_sensitive_repos"`
	// RequiredAuthForSensitive is the set of auth modes on which sensitive work
	// is permitted (RES-4). Recorded + echoed here; the gate that enforces
	// "sensitive work MUST run on auth ∈ this set" is the router (§F) / apply
	// (W-HL-RECONCILE) surface — this package only classifies.
	RequiredAuthForSensitive []string `yaml:"required_auth_for_sensitive" json:"required_auth_for_sensitive"`
}

// Classify returns whether the repository identified by the given git remote
// URLs is sensitive. It is FAIL-CLOSED (RES-4): if any remote matches a
// non_sensitive_repos whitelist glob the repo is classified non-sensitive
// (false); otherwise — no match, or empty/nil remotes — it returns
// DefaultSensitive. A malformed glob never matches (so a broken whitelist entry
// can only make the verdict MORE sensitive, never less), keeping the failure
// mode safe.
func (s SensitivityPolicy) Classify(remotes []string) bool {
	for _, remote := range remotes {
		if s.remoteWhitelisted(remote) {
			return false
		}
	}
	return s.DefaultSensitive
}

// remoteWhitelisted reports whether a single remote URL matches any
// non_sensitive_repos glob. It tests both the raw remote and a normalized
// host/path form so an admin may write the whitelist as `github.com/acme/oss-*`
// regardless of whether the remote is an https:// URL or an scp-style
// `git@host:path` address.
func (s SensitivityPolicy) remoteWhitelisted(remote string) bool {
	candidates := remoteMatchForms(remote)
	for _, glob := range s.NonSensitiveRepos {
		g := strings.TrimSpace(glob)
		if g == "" {
			continue
		}
		for _, cand := range candidates {
			// path.Match returns an error only for a malformed pattern; treat
			// that as no-match (fail-closed) rather than surfacing it.
			if ok, err := path.Match(g, cand); err == nil && ok {
				return true
			}
		}
	}
	return false
}

// remoteMatchForms returns the strings a whitelist glob is tested against for a
// git remote: the raw remote as given, plus a normalized `host/path` form with
// the scheme, any `user@` credentials, and a trailing `.git` stripped, and an
// scp-style `git@host:owner/repo` colon rewritten to a slash. Normalization is
// best-effort and never fails — an unrecognized shape simply yields itself.
func remoteMatchForms(remote string) []string {
	raw := strings.TrimSpace(remote)
	forms := []string{raw}

	norm := raw
	if i := strings.Index(norm, "://"); i >= 0 { // scheme:// URL
		norm = norm[i+len("://"):]
		if at := strings.LastIndex(norm, "@"); at >= 0 { // strip user[:pass]@
			norm = norm[at+1:]
		}
	} else if at := strings.Index(norm, "@"); at >= 0 && strings.Contains(norm, ":") {
		// scp-style git@host:owner/repo → host/owner/repo
		norm = norm[at+1:]
		norm = strings.Replace(norm, ":", "/", 1)
	}
	norm = strings.TrimSuffix(norm, ".git")

	if norm != raw {
		forms = append(forms, norm)
	}
	return forms
}
