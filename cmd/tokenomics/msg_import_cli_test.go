package main

import (
	"encoding/json"
	"testing"

	"tokenomics/internal/core/msg"
	"tokenomics/internal/core/profile"
	"tokenomics/internal/core/providers"
	"tokenomics/internal/core/registry"
	"tokenomics/internal/core/safeio"
	"tokenomics/internal/core/social"
	"tokenomics/internal/core/usercatalog"
)

// ingestShare packs an inbound peer share (sender→me) and lands it in the local
// message store with a server seq, so `tokenomics msg import <uuid>` can find and
// import it. withProfile populates the whitelisted SealedBody.Choices carrier
// (VAL-IMPORT-019); the core packer is NOT gated (only the `msg share` CLI is —
// VAL-SHARE-008), so this is the legitimate way to fabricate a choices-carrying
// bundle for the recipient-side test.
func ingestShare(t *testing.T, sender, self, uuid string, seq int64, recs []registry.Recommendation, note string, withProfile bool, prof *profile.Profile) {
	t.Helper()
	m, err := social.PackShareFor(sender, self, recs, note, withProfile, prof)
	if err != nil {
		t.Fatalf("pack inbound share: %v", err)
	}
	m.From = sender // the server stamps From; UnpackShare reads it as FromDevID
	m.ClientUUID = uuid
	m.Seq = seq
	store, err := msg.OpenStore(msg.StoreName)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	applied, err := store.Ingest([]msg.Message{m})
	if err != nil {
		t.Fatalf("ingest inbound share: %v", err)
	}
	if applied != 1 {
		t.Fatalf("ingest applied %d messages, want 1", applied)
	}
}

// capturedImport decodes a `msg import --json` stdout payload.
func capturedImport(t *testing.T, out string) msgImportPayload {
	t.Helper()
	var p msgImportPayload
	if err := json.Unmarshal([]byte(out), &p); err != nil {
		t.Fatalf("stdout not valid import JSON: %v\n%s", err, out)
	}
	return p
}

func has(ss []string, want string) bool {
	for _, s := range ss {
		if s == want {
			return true
		}
	}
	return false
}

// VAL-IMPORT-006/012/013: `msg import <id> --all` imports every non-invalid rec
// into the authored catalog; the imported recs then surface through
// providers.LoadCatalog with zero engine change and carry the ingest-clamped
// Confidence="low".
func TestMsgImport_All(t *testing.T) {
	hermeticHome(t)
	recs := []registry.Recommendation{validAuthored("peer-alpha"), validAuthored("peer-beta")}
	ingestShare(t, "dev_peer", "dev_me", "bundle-all", 1, recs, "here you go", false, nil)

	code, out, errOut := captureRun(t, "msg", "import", "bundle-all", "--all")
	if code != 0 {
		t.Fatalf("exit %d, stderr=%s", code, errOut)
	}
	p := capturedImport(t, out)
	if p.Mode != "apply" {
		t.Errorf("mode = %q, want apply", p.Mode)
	}
	if !has(p.Imported, "peer-alpha") || !has(p.Imported, "peer-beta") {
		t.Fatalf("imported = %v, want both peer-alpha + peer-beta", p.Imported)
	}

	// VAL-IMPORT-012: imported recs surface through the SAME LoadCatalog merge
	// seam catalog.json uses — no engine change.
	cat, err := providers.LoadCatalog(providers.CatalogPath())
	if err != nil {
		t.Fatalf("LoadCatalog: %v", err)
	}
	for _, id := range []string{"peer-alpha", "peer-beta"} {
		rec, ok := cat.Get(id)
		if !ok {
			t.Fatalf("imported rec %q not present in merged catalog (VAL-IMPORT-012)", id)
		}
		if rec.Source != "authored" {
			t.Errorf("%q Source = %q, want authored (identical-merge seam)", id, rec.Source)
		}
	}

	// VAL-IMPORT-013: ingest clamps Confidence to low in the persisted store.
	uc, err := usercatalog.Load()
	if err != nil {
		t.Fatalf("usercatalog.Load: %v", err)
	}
	if len(uc.Recommendations) != 2 {
		t.Fatalf("authored store has %d recs, want 2", len(uc.Recommendations))
	}
	for _, r := range uc.Recommendations {
		if r.Confidence != "low" {
			t.Errorf("%q Confidence = %q, want low (VAL-IMPORT-013)", r.ID, r.Confidence)
		}
	}

	// VAL-IMPORT-011: provenance is recorded in the imports.json audit side-table
	// (the source of truth, since imported recs stay Source="authored").
	ipath, err := safeio.ConfigPath("imports.json")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := safeio.ReadFile(ipath)
	if err != nil {
		t.Fatalf("imports.json not written: %v", err)
	}
	tbl, err := social.ParseImportsTable(raw)
	if err != nil {
		t.Fatalf("parse imports.json: %v", err)
	}
	if len(tbl.Rows) != 2 {
		t.Fatalf("imports.json has %d provenance rows, want 2", len(tbl.Rows))
	}
	for _, row := range tbl.Rows {
		if row.FromDevID != "dev_peer" {
			t.Errorf("provenance row FromDevID = %q, want dev_peer", row.FromDevID)
		}
	}
}

// VAL-IMPORT-007: `--only` imports exactly the named subset (the SOME path);
// unnamed recs are skipped.
func TestMsgImport_Some_Only(t *testing.T) {
	hermeticHome(t)
	recs := []registry.Recommendation{validAuthored("peer-a"), validAuthored("peer-b"), validAuthored("peer-c")}
	ingestShare(t, "dev_peer", "dev_me", "bundle-only", 1, recs, "", false, nil)

	code, out, errOut := captureRun(t, "msg", "import", "bundle-only", "--only", "peer-a,peer-c")
	if code != 0 {
		t.Fatalf("exit %d, stderr=%s", code, errOut)
	}
	p := capturedImport(t, out)
	if !has(p.Imported, "peer-a") || !has(p.Imported, "peer-c") {
		t.Fatalf("imported = %v, want peer-a + peer-c", p.Imported)
	}
	if has(p.Imported, "peer-b") {
		t.Fatalf("peer-b must NOT be imported under --only, got %v", p.Imported)
	}
	uc, _ := usercatalog.Load()
	if len(uc.Recommendations) != 2 {
		t.Fatalf("authored store has %d recs, want 2 (only subset)", len(uc.Recommendations))
	}
}

// VAL-IMPORT-007: `--skip` imports everything BUT the named subset.
func TestMsgImport_Some_Skip(t *testing.T) {
	hermeticHome(t)
	recs := []registry.Recommendation{validAuthored("peer-a"), validAuthored("peer-b"), validAuthored("peer-c")}
	ingestShare(t, "dev_peer", "dev_me", "bundle-skip", 1, recs, "", false, nil)

	code, out, errOut := captureRun(t, "msg", "import", "bundle-skip", "--skip", "peer-b")
	if code != 0 {
		t.Fatalf("exit %d, stderr=%s", code, errOut)
	}
	p := capturedImport(t, out)
	if !has(p.Imported, "peer-a") || !has(p.Imported, "peer-c") {
		t.Fatalf("imported = %v, want peer-a + peer-c", p.Imported)
	}
	if has(p.Imported, "peer-b") {
		t.Fatalf("peer-b was --skip'd, must not import, got %v", p.Imported)
	}
}

// VAL-IMPORT-004/009: re-importing an identical bundle is a converging no-op —
// the second run imports nothing and the store carries no duplicate.
func TestMsgImport_IdempotentReimport(t *testing.T) {
	hermeticHome(t)
	recs := []registry.Recommendation{validAuthored("peer-x"), validAuthored("peer-y")}
	ingestShare(t, "dev_peer", "dev_me", "bundle-idem", 1, recs, "", false, nil)

	if code, _, errOut := captureRun(t, "msg", "import", "bundle-idem", "--all"); code != 0 {
		t.Fatalf("first import exit %d: %s", code, errOut)
	}
	code, out, errOut := captureRun(t, "msg", "import", "bundle-idem", "--all")
	if code != 0 {
		t.Fatalf("second import exit %d: %s", code, errOut)
	}
	p := capturedImport(t, out)
	if len(p.Imported) != 0 {
		t.Fatalf("re-import must import nothing (identical no-op), got %v", p.Imported)
	}
	if !has(p.Skipped, "peer-x") || !has(p.Skipped, "peer-y") {
		t.Fatalf("re-imported identical recs should be skipped, got skipped=%v", p.Skipped)
	}
	uc, _ := usercatalog.Load()
	if len(uc.Recommendations) != 2 {
		t.Fatalf("re-import created a duplicate: store has %d recs, want 2", len(uc.Recommendations))
	}
}

// VAL-IMPORT-019: `--with-profile` applies the bundle's whitelisted Choices onto
// the local profile; without the flag the same bundle imports recs only and
// leaves the local profile untouched.
func TestMsgImport_WithProfile(t *testing.T) {
	// With the flag: choices are applied.
	t.Run("applied", func(t *testing.T) {
		hermeticHome(t)
		recs := []registry.Recommendation{validAuthored("peer-p")}
		prof := &profile.Profile{BaselineModel: "opus-shared-xyz", PrimaryDriver: "claude"}
		ingestShare(t, "dev_peer", "dev_me", "bundle-prof", 1, recs, "", true, prof)

		code, out, errOut := captureRun(t, "msg", "import", "bundle-prof", "--all", "--with-profile")
		if code != 0 {
			t.Fatalf("exit %d, stderr=%s", code, errOut)
		}
		p := capturedImport(t, out)
		if !p.ProfileApplied {
			t.Fatal("profile_applied must be true with --with-profile and a choices-carrying bundle")
		}
		got, err := profile.Load()
		if err != nil {
			t.Fatalf("profile.Load: %v", err)
		}
		if got.BaselineModel != "opus-shared-xyz" {
			t.Fatalf("BaselineModel = %q, want opus-shared-xyz (whitelisted choice applied)", got.BaselineModel)
		}
	})

	// Without the flag: identical bundle, recs import, profile untouched.
	t.Run("ignored-without-flag", func(t *testing.T) {
		hermeticHome(t)
		recs := []registry.Recommendation{validAuthored("peer-q")}
		prof := &profile.Profile{BaselineModel: "opus-shared-xyz"}
		ingestShare(t, "dev_peer", "dev_me", "bundle-prof2", 1, recs, "", true, prof)

		code, out, errOut := captureRun(t, "msg", "import", "bundle-prof2", "--all")
		if code != 0 {
			t.Fatalf("exit %d, stderr=%s", code, errOut)
		}
		p := capturedImport(t, out)
		if p.ProfileApplied {
			t.Fatal("profile_applied must be false without --with-profile")
		}
		got, _ := profile.Load()
		if got.BaselineModel == "opus-shared-xyz" {
			t.Fatal("local profile was mutated without --with-profile (VAL-IMPORT-019)")
		}
	})
}

// VAL-IMPORT-018: `msg import` never prompts (pipe-safe) and returns exit 0 on
// success, 1 on a runtime error (missing share), 2 on a usage error (bad flag /
// no share-id). captureRun never wires a stdin, so a closed stdin is implicit.
func TestMsgImport_ExitCodes(t *testing.T) {
	hermeticHome(t)
	recs := []registry.Recommendation{validAuthored("peer-e")}
	ingestShare(t, "dev_peer", "dev_me", "bundle-e", 1, recs, "", false, nil)

	// Success (exit 0), closed stdin.
	if code, _, errOut := captureRun(t, "msg", "import", "bundle-e", "--all"); code != 0 {
		t.Fatalf("valid import exit %d (want 0): %s", code, errOut)
	}
	// Runtime error: unknown share id (exit 1).
	if code, _, _ := captureRun(t, "msg", "import", "no-such-bundle", "--all"); code != 1 {
		t.Fatalf("missing share exit %d, want 1", code)
	}
	// Usage error: no share-id positional (exit 2).
	if code, _, _ := captureRun(t, "msg", "import"); code != 2 {
		t.Fatalf("no share-id exit %d, want 2", code)
	}
	// Usage error: unknown flag (exit 2).
	if code, _, _ := captureRun(t, "msg", "import", "bundle-e", "--bogus-flag"); code != 2 {
		t.Fatalf("bad flag exit %d, want 2", code)
	}
}

// VAL-IMPORT (review is side-effect-free): a plain `msg import <id>` with no
// selection flag classifies + attributes but mutates nothing.
func TestMsgImport_ReviewNoMutation(t *testing.T) {
	hermeticHome(t)
	recs := []registry.Recommendation{validAuthored("peer-r")}
	ingestShare(t, "dev_peer", "dev_me", "bundle-r", 1, recs, "", false, nil)

	code, out, errOut := captureRun(t, "msg", "import", "bundle-r")
	if code != 0 {
		t.Fatalf("review exit %d: %s", code, errOut)
	}
	p := capturedImport(t, out)
	if p.Mode != "review" {
		t.Errorf("mode = %q, want review", p.Mode)
	}
	if len(p.Imported) != 0 {
		t.Errorf("review must import nothing, got %v", p.Imported)
	}
	uc, _ := usercatalog.Load()
	if len(uc.Recommendations) != 0 {
		t.Fatalf("review mutated the catalog: %d recs", len(uc.Recommendations))
	}
}
