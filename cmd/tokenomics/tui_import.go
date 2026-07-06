package main

import (
	"fmt"

	"tokenomics/internal/core/msg"
	"tokenomics/internal/core/social"
	"tokenomics/internal/core/usercatalog"
)

// tuiImportFromShare is the production wiring for the TUI interactive import
// picker (GAP-002 / #40, RunOptions.ImportFromShare). Given an inbound rec-share
// message it runs the SAME social.UnpackShare→usercatalog.Load→BuildPlan pipeline
// the headless `tokenomics msg import` verb uses, and returns the picker inputs
// (classified plan, the recipient's current authored catalog as the ×A baseline,
// the sender id) plus a bound apply closure that imports the chosen ids with
// EXACTLY ONE usercatalog.Save + imports.json provenance. The TUI and CLI import
// paths are therefore behavior-identical — no parallel logic (VAL-IMPORT-010).
// ok=false ⇒ the message is not an importable share (unpack/catalog-load failure).
func tuiImportFromShare(share msg.Message) (social.ImportPlan, usercatalog.Store, string, func(ids []string) (string, error), bool) {
	set, err := social.UnpackShare(share)
	if err != nil {
		return social.ImportPlan{}, usercatalog.Store{}, "", nil, false
	}
	uc, err := usercatalog.Load()
	if err != nil {
		return social.ImportPlan{}, usercatalog.Store{}, "", nil, false
	}
	cfg := social.DefaultConfig()
	plan := social.BuildPlan(set, usercatalog.Reserved, uc, cfg)
	prov := set.Provenance

	apply := func(ids []string) (string, error) {
		only := make(map[string]bool, len(ids))
		for _, id := range ids {
			only[id] = true
		}
		// social.Apply performs the single all-or-nothing usercatalog.Save (save==nil
		// ⇒ usercatalog.Save); it NEVER executes a rec's Setup script (VAL-IMPORT-016).
		res, err := social.Apply(plan, uc, social.Selection{Only: only}, prov, nil)
		if err != nil {
			return "", err
		}
		// Record provenance AFTER the Save succeeded (VAL-IMPORT-011), as the CLI does.
		if err := appendImports(res.Imported, cfg); err != nil {
			return "", err
		}
		return fmt.Sprintf("imported %d · skipped %d · invalid %d",
			len(res.Imported), len(res.Skipped), len(res.Invalid)), nil
	}
	return plan, uc, prov.FromDevID, apply, true
}
