package social

import (
	"encoding/json"

	"tokenomics/internal/core/profile"
)

// SharedChoices is the EXACT whitelist of profile fields that may travel behind
// --with-profile (VAL-SHARE-006). It structurally EXCLUDES profile.HarnessAuth
// (auth mode/plan) and every cosmetic knob (banner/hue/tip/band/status/anim/
// watch/*seen) — no auth/secret or cosmetic field can EVER ride a share
// (VAL-SHARE-007, ADR-T5-10). The json keys match the profile field keys so an
// importer applies them by the same names.
type SharedChoices struct {
	BaselineModel  string   `json:"baseline_model,omitempty"`
	BaselineEffort string   `json:"baseline_effort,omitempty"`
	PreferredStack []string `json:"preferred_stack,omitempty"`
	PrimaryDriver  string   `json:"primary_driver,omitempty"`
	CrossHarness   string   `json:"cross_harness,omitempty"`
	CrossFrequency string   `json:"cross_frequency,omitempty"`
}

// SharedChoicesFrom projects EXACTLY the whitelisted fields out of a full
// profile — nothing outside the whitelist (VAL-SHARE-006/007).
func SharedChoicesFrom(p profile.Profile) SharedChoices {
	return SharedChoices{
		BaselineModel:  p.BaselineModel,
		BaselineEffort: p.BaselineEffort,
		PreferredStack: p.PreferredStack,
		PrimaryDriver:  p.PrimaryDriver,
		CrossHarness:   p.CrossHarness,
		CrossFrequency: p.CrossFrequency,
	}
}

// MarshalSharedChoices marshals exactly the whitelist to json.RawMessage for
// SealedBody.Choices (the carrier msg forwards verbatim without decoding).
func MarshalSharedChoices(p profile.Profile) (json.RawMessage, error) {
	return json.Marshal(SharedChoicesFrom(p))
}

// ApplyChoices applies whitelisted choices carried in a bundle onto a LOCAL
// profile (VAL-IMPORT-019 --with-profile, opt-in). Only whitelist fields are
// ever touched; empty incoming fields leave the local value as-is. The caller
// persists the profile — social makes no profile write itself.
func ApplyChoices(p *profile.Profile, raw json.RawMessage) error {
	if len(raw) == 0 {
		return nil
	}
	var sc SharedChoices
	if err := json.Unmarshal(raw, &sc); err != nil {
		return err
	}
	if sc.BaselineModel != "" {
		p.BaselineModel = sc.BaselineModel
	}
	if sc.BaselineEffort != "" {
		p.BaselineEffort = sc.BaselineEffort
	}
	if len(sc.PreferredStack) > 0 {
		p.PreferredStack = sc.PreferredStack
	}
	if sc.PrimaryDriver != "" {
		p.PrimaryDriver = sc.PrimaryDriver
	}
	if sc.CrossHarness != "" {
		p.CrossHarness = sc.CrossHarness
	}
	if sc.CrossFrequency != "" {
		p.CrossFrequency = sc.CrossFrequency
	}
	return nil
}
