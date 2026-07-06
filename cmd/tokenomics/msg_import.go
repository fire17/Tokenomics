// The recipient-side import half of the headless `tokenomics msg` verb (T5,
// VAL-IMPORT-006/007/008/011): review an inbound rec/config share and, on an
// explicit selection, import it into the local authored catalog. Default (no
// selection flag) is a SIDE-EFFECT-FREE REVIEW — honest attribution ("Peer X
// claims ×2.3", never silent) plus a preview of the projected downstream
// compounding multiplier (×A→×B) BEFORE any accept. A selection flag
// (--all | --only | --skip, with optional --rename) is the consent that performs
// the import: exactly one usercatalog.Save, then the imports.json provenance
// side-table is appended (RES-19b). Like every headless command: JSON on stdout,
// exit 0 on success / 1 on a store or apply error / 2 on a usage error, never a
// prompt, never a TUI launch, never a secret value.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"time"

	"tokenomics/internal/core/msg"
	"tokenomics/internal/core/profile"
	"tokenomics/internal/core/safeio"
	"tokenomics/internal/core/social"
	"tokenomics/internal/core/usercatalog"
)

// importsFileName is the imports.json provenance side-table under the tool config
// dir. The DI layer (this file) owns the path — social never writes outside the
// config dir (provenance.go). It is the provenance source of truth because
// imported recs stay Source="authored" in the catalog (VAL-IMPORT-011).
const importsFileName = "imports.json"

// msgImportItem is one reviewed item in the `msg import` JSON: the classification
// plus the attribution-as-CLAIM line and the ×A→×B projection preview
// (VAL-IMPORT-001..005, assignment review/preview).
type msgImportItem struct {
	RecID         string             `json:"rec_id"`
	Class         string             `json:"class"`
	Attribution   string             `json:"attribution"`
	ClaimedFactor float64            `json:"claimed_factor"`
	CurrentMult   float64            `json:"current_multiplier"`   // ×A
	ProjectedMult float64            `json:"projected_multiplier"` // ×B
	DefaultAction string             `json:"default_action"`
	Warnings      []string           `json:"warnings,omitempty"`
	Diff          []social.FieldDiff `json:"diff,omitempty"`
	Error         string             `json:"error,omitempty"`
}

// msgImportPayload is the `msg import` JSON shape: the share header, the reviewed
// items, and (in apply mode) the applied outcome.
type msgImportPayload struct {
	SchemaVersion string          `json:"schema_version"`
	ShareID       string          `json:"share_id"`
	From          string          `json:"from"`
	Mode          string          `json:"mode"` // "review" | "apply"
	Items         []msgImportItem `json:"items"`
	Imported      []string        `json:"imported,omitempty"`
	Skipped       []string        `json:"skipped,omitempty"`
	Invalid       []string        `json:"invalid,omitempty"`
	// ProfileApplied reports whether --with-profile applied the bundle's
	// whitelisted profile Choices onto the local profile (VAL-IMPORT-019). It is
	// false in review mode and whenever the flag is absent.
	ProfileApplied bool `json:"profile_applied"`
}

// runMsgImport implements `tokenomics msg import <share-id>`:
//
//	tokenomics msg import <share-id>                     — REVIEW (no mutation)
//	tokenomics msg import <share-id> --all               — import every non-invalid item
//	tokenomics msg import <share-id> --only id1,id2       — import exactly this subset
//	tokenomics msg import <share-id> --skip id3           — import all but this subset
//	tokenomics msg import <share-id> --all --rename old=new  — resolve a collision by re-slugging
//
// <share-id> is the inbound share's ClientUUID (the per-share BundleID,
// VAL-SHARE-003), matched across the local store's threads. Confidence is clamped
// to "low" at ingest regardless of the sender (VAL-IMPORT-013), an over-ceiling
// multiplier is a review WARNING not a reject (VAL-IMPORT-015), and provenance is
// recorded in imports.json (VAL-IMPORT-011).
func runMsgImport(args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("tokenomics msg import", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		all         bool
		only        string
		skip        string
		rename      string
		withProfile bool
		asJSON      bool
		storeName   string
	)
	fs.BoolVar(&all, "all", false, "import every non-invalid item (the ALL path)")
	fs.StringVar(&only, "only", "", "comma-separated rec ids to import (the SOME path)")
	fs.StringVar(&skip, "skip", "", "comma-separated rec ids to exclude (the SOME path)")
	fs.StringVar(&rename, "rename", "", "comma-separated old=new pairs resolving an id collision via Slugify")
	fs.BoolVar(&withProfile, "with-profile", false, "also apply the bundle's whitelisted profile choices onto the local profile (opt-in; apply mode only)")
	fs.BoolVar(&asJSON, "json", true, "emit the review/apply result as JSON (default; the only format)")
	fs.StringVar(&storeName, "store", msg.StoreName, "config-relative NDJSON store name (tests/tooling)")
	fs.Usage = func() {
		fmt.Fprintf(stderr, `tokenomics msg import — review and import an inbound rec/config share (headless)

usage:
  tokenomics msg import <share-id>                    review only (no mutation)
  tokenomics msg import <share-id> --all              import every non-invalid item
  tokenomics msg import <share-id> --only id1,id2      import exactly this subset
  tokenomics msg import <share-id> --skip id3          import all but this subset
  tokenomics msg import <share-id> --all --rename old=new  resolve a collision

<share-id> is the inbound share's client_uuid. With no selection flag this is a
SIDE-EFFECT-FREE review: it prints each item's classification, the sender's
CLAIMED multiplier as an explicit claim, and the projected downstream multiplier
(current ×A → ×B) before any accept. A selection flag is the consent that
imports: confidence is clamped to "low", an over-ceiling multiplier is a warning
(never a reject), invalid items are skipped per-item, and provenance is recorded
in %s. Exit 0 on success, 1 on a store or apply error, 2 on a usage error.
`, importsFileName)
	}
	// Parse tolerating a leading <share-id> positional interleaved with flags.
	var rest []string
	rem := args
	for len(rem) > 0 {
		if err := fs.Parse(rem); err != nil {
			return 2
		}
		rem = fs.Args()
		if len(rem) == 0 {
			break
		}
		rest = append(rest, rem[0])
		rem = rem[1:]
	}
	_ = asJSON // import is inherently headless; JSON is the only format.

	if len(rest) != 1 {
		fs.Usage()
		fmt.Fprintf(stderr, "\ntokenomics msg import: give exactly one <share-id>\n")
		return 2
	}
	shareID := rest[0]

	// Locate the inbound share by its client_uuid across the local store.
	store, err := msg.OpenStore(storeName)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics msg: %v\n", err)
		return 1
	}
	found, ok, ferr := findShare(store, shareID)
	if ferr != nil {
		fmt.Fprintf(stderr, "tokenomics msg: %v\n", ferr)
		return 1
	}
	if !ok {
		fmt.Fprintf(stderr, "tokenomics msg import: no inbound share %q in the local store\n", shareID)
		return 1
	}

	set, err := social.UnpackShare(found)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics msg import: %v\n", err)
		return 1
	}

	// The recipient's CURRENT authored catalog is the review baseline (×A) and the
	// import target. usercatalog.Reserved (the shipped-catalog guard, wired by
	// providers) is reused verbatim — no parallel store (VAL-IMPORT-010).
	uc, err := usercatalog.Load()
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics msg: %v\n", err)
		return 1
	}
	cfg := social.DefaultConfig()
	plan := social.BuildPlan(set, usercatalog.Reserved, uc, cfg)

	// Apply the requested renames onto the plan's resolutions (VAL-IMPORT-008).
	renames, rerr := parseRenames(rename)
	if rerr != nil {
		fs.Usage()
		fmt.Fprintf(stderr, "\ntokenomics msg import: %v\n", rerr)
		return 2
	}
	for i := range plan.Items {
		if newID, has := renames[plan.Items[i].Rec.ID]; has {
			plan.Items[i].Resolution = social.Resolution{Action: "rename", NewID: newID}
		}
	}

	payload := msgImportPayload{
		SchemaVersion: msg.CurrentSchemaVersion,
		ShareID:       shareID,
		From:          set.Provenance.FromDevID,
		Mode:          "review",
		Items:         reviewItems(plan, uc, set.Provenance.FromDevID),
	}

	selecting := all || only != "" || skip != ""
	if selecting {
		payload.Mode = "apply"
		sel := social.Selection{All: all, Only: csvSet(only), Skip: csvSet(skip)}
		res, aerr := social.Apply(plan, uc, sel, set.Provenance, nil)
		if aerr != nil {
			fmt.Fprintf(stderr, "tokenomics msg import: %v\n", aerr)
			return 1
		}
		payload.Imported = idsOf(res.Imported)
		payload.Skipped = res.Skipped
		payload.Invalid = res.Invalid
		// Record provenance AFTER the single catalog Save succeeded (VAL-IMPORT-011).
		if werr := appendImports(res.Imported, cfg); werr != nil {
			fmt.Fprintf(stderr, "tokenomics msg import: %v\n", werr)
			return 1
		}
		// --with-profile (VAL-IMPORT-019): apply the whitelisted profile Choices
		// the bundle carries onto the LOCAL profile — opt-in, apply mode only. It
		// is IGNORED without the flag (review stays side-effect-free and a plain
		// apply leaves the local profile untouched). Only whitelisted fields are
		// ever touched (social.ApplyChoices consumes SealedBody.Choices, RES-20).
		if withProfile {
			applied, perr := applyBundleChoices(found)
			if perr != nil {
				fmt.Fprintf(stderr, "tokenomics msg import: apply profile choices: %v\n", perr)
				return 1
			}
			payload.ProfileApplied = applied
		}
	}

	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics msg: %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, string(data))
	return 0
}

// findShare scans the local store's threads for the inbound message whose
// client_uuid matches shareID (the per-share BundleID, VAL-SHARE-003), returning
// the first match.
func findShare(store *msg.Store, shareID string) (msg.Message, bool, error) {
	threads, err := store.Threads()
	if err != nil {
		return msg.Message{}, false, err
	}
	for _, t := range threads {
		for _, m := range store.Inbox(t.ID) {
			if m.ClientUUID == shareID {
				return *m, true, nil
			}
		}
	}
	return msg.Message{}, false, nil
}

// reviewItems renders the per-item review: the classification, the
// attribution-as-CLAIM line, and the ×A→×B projection preview.
func reviewItems(plan social.ImportPlan, current usercatalog.Store, from string) []msgImportItem {
	items := make([]msgImportItem, 0, len(plan.Items))
	for _, it := range plan.Items {
		proj := social.ProjectImport(it.Rec, current)
		row := msgImportItem{
			RecID:         it.Rec.ID,
			Class:         string(it.Class),
			Attribution:   social.ReviewLine(it.Rec, from),
			ClaimedFactor: proj.Factor,
			CurrentMult:   proj.Current,
			ProjectedMult: proj.Projected,
			DefaultAction: it.Resolution.Action,
			Warnings:      it.Warnings,
			Diff:          it.Diff,
		}
		if it.Err != nil {
			row.Error = it.Err.Error()
		}
		items = append(items, row)
	}
	return items
}

// appendImports appends the provenance rows to imports.json under the config dir,
// pruning to the retention bound on every write (VAL-IMPORT-011/022). A missing
// file starts a fresh table; the write is atomic + 0600.
func appendImports(rows []social.ProvenanceRow, cfg social.Config) error {
	if len(rows) == 0 {
		return nil
	}
	path, err := safeio.ConfigPath(importsFileName)
	if err != nil {
		return err
	}
	var data []byte
	if b, rerr := safeio.ReadFile(path); rerr == nil {
		data = b
	}
	tbl, err := social.ParseImportsTable(data)
	if err != nil {
		return err
	}
	tbl.Append(rows, cfg, time.Now())
	out, err := tbl.Marshal()
	if err != nil {
		return err
	}
	_, err = safeio.WriteConfigFileAtomic(importsFileName, out, 0o600)
	return err
}

// applyBundleChoices decodes the share bundle's SealedBody.Choices and applies
// the whitelisted profile fields onto the LOCAL profile, persisting it. It
// returns whether any choices were present to apply — an empty/absent Choices is
// a no-op (not an error), matching the "rec-only" default share (VAL-IMPORT-019,
// VAL-SHARE-006). Only the whitelist is ever touched (social.ApplyChoices); no
// auth/cosmetic field can ride a share (VAL-SHARE-007).
func applyBundleChoices(m msg.Message) (bool, error) {
	var sb msg.SealedBody
	if len(m.Body) > 0 {
		if err := json.Unmarshal(m.Body, &sb); err != nil {
			return false, err
		}
	}
	if len(sb.Choices) == 0 {
		return false, nil // rec-only bundle: nothing to apply, local profile untouched
	}
	// A missing profile is the first-run case: start from an empty profile rather
	// than failing the import (profile.Load wraps fs.ErrNotExist for that branch).
	p, err := profile.Load()
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
		p = profile.Profile{}
	}
	if err := social.ApplyChoices(&p, sb.Choices); err != nil {
		return false, err
	}
	if _, err := profile.Save(p, headlessNow()); err != nil {
		return false, err
	}
	return true, nil
}

// parseRenames parses "old1=new1,old2=new2" into a map. An empty spec yields an
// empty map; a malformed pair errors.
func parseRenames(spec string) (map[string]string, error) {
	out := map[string]string{}
	if strings.TrimSpace(spec) == "" {
		return out, nil
	}
	for _, pair := range strings.Split(spec, ",") {
		pair = strings.TrimSpace(pair)
		if pair == "" {
			continue
		}
		kv := strings.SplitN(pair, "=", 2)
		if len(kv) != 2 || strings.TrimSpace(kv[0]) == "" || strings.TrimSpace(kv[1]) == "" {
			return nil, fmt.Errorf("bad --rename pair %q (want old=new)", pair)
		}
		out[strings.TrimSpace(kv[0])] = strings.TrimSpace(kv[1])
	}
	return out, nil
}

// csvSet parses a comma-separated id list into a set; empty yields nil.
func csvSet(spec string) map[string]bool {
	if strings.TrimSpace(spec) == "" {
		return nil
	}
	out := map[string]bool{}
	for _, id := range strings.Split(spec, ",") {
		if id = strings.TrimSpace(id); id != "" {
			out[id] = true
		}
	}
	return out
}

// idsOf projects provenance rows to their rec ids for the transcript.
func idsOf(rows []social.ProvenanceRow) []string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.RecID)
	}
	return out
}
