package main

import (
	"testing"
	"time"

	"tokenomics/internal/core/msg"
	"tokenomics/internal/core/registry"
	"tokenomics/internal/core/safeio"
	"tokenomics/internal/core/social"
	"tokenomics/internal/core/usercatalog"
)

// ingestShareAt packs an inbound peer share and lands it in the local store with
// a SERVER-STAMPED At (the shared ingestShare helper leaves At zero, which a real
// server never does — Message.At is server-authoritative). A recent At is
// required so the provenance row survives the imports.json retention prune
// (cutoff = now − ImportRetentionDays).
func ingestShareAt(t *testing.T, sender, self, uuid string, seq int64, recs []registry.Recommendation) {
	t.Helper()
	m, err := social.PackShareFor(sender, self, recs, "", false, nil)
	if err != nil {
		t.Fatalf("pack inbound share: %v", err)
	}
	m.From = sender
	m.ClientUUID = uuid
	m.Seq = seq
	m.At = time.Now() // server-authoritative stamp (recent → survives retention prune)
	store, err := msg.OpenStore(msg.StoreName)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if applied, err := store.Ingest([]msg.Message{m}); err != nil || applied != 1 {
		t.Fatalf("ingest inbound share: applied=%d err=%v", applied, err)
	}
}

// catalogByID loads the authored catalog from the hermetic config dir keyed by id.
func catalogByID(t *testing.T) map[string]registry.Recommendation {
	t.Helper()
	uc, err := usercatalog.Load()
	if err != nil {
		t.Fatalf("usercatalog.Load: %v", err)
	}
	out := map[string]registry.Recommendation{}
	for _, r := range uc.Recommendations {
		out[r.ID] = r
	}
	return out
}

// catalogKeys returns the sorted-ish id set for a diagnostic message.
func catalogKeys(cat map[string]registry.Recommendation) []string {
	out := make([]string, 0, len(cat))
	for id := range cat {
		out = append(out, id)
	}
	return out
}

// Recipient-import evidence for the two contract targets the ALL/SOME transcript
// does not by itself prove: VAL-IMPORT-011 (provenance lands in the imports.json
// side-table while the rec stays Source="authored") and VAL-IMPORT-008 (a CLI
// --rename resolves an id collision via Slugify). These reuse the shared
// ingestShare/capturedImport/validAuthored helpers (defined alongside the other
// msg_import CLI tests) and drive the real `tokenomics msg import` surface.

// readImportsTable reads + parses imports.json from the hermetic config dir.
func readImportsTable(t *testing.T) social.ImportsTable {
	t.Helper()
	path, err := safeio.ConfigPath(importsFileName)
	if err != nil {
		t.Fatalf("imports.json config path: %v", err)
	}
	data, rerr := safeio.ReadFile(path)
	if rerr != nil {
		// A missing file is a legitimate empty table; the test asserts rows exist.
		data = nil
	}
	tbl, perr := social.ParseImportsTable(data)
	if perr != nil {
		t.Fatalf("parse imports.json: %v", perr)
	}
	return tbl
}

// VAL-IMPORT-011: after a `msg import --all`, provenance for each imported rec is
// recorded in imports.json as {rec_id, from_dev_id, bundle_id, at, action}, while
// the stored rec keeps Source="authored".
func TestMsgImport_ImportsJSONProvenance(t *testing.T) {
	hermeticHome(t)
	recs := []registry.Recommendation{validAuthored("prov-a"), validAuthored("prov-b")}
	ingestShareAt(t, "dev_peer", "dev_me", "bundle-prov", 1, recs)

	code, out, errOut := captureRun(t, "msg", "import", "bundle-prov", "--all")
	if code != 0 {
		t.Fatalf("import --all: exit %d, stderr=%s", code, errOut)
	}
	p := capturedImport(t, out)
	if !has(p.Imported, "prov-a") || !has(p.Imported, "prov-b") {
		t.Fatalf("imported = %v, want prov-a + prov-b", p.Imported)
	}

	tbl := readImportsTable(t)
	byID := map[string]social.ProvenanceRow{}
	for _, r := range tbl.Rows {
		byID[r.RecID] = r
	}
	for _, id := range []string{"prov-a", "prov-b"} {
		row, ok := byID[id]
		if !ok {
			t.Errorf("imports.json missing provenance row for %q (rows=%+v)", id, tbl.Rows)
			continue
		}
		if row.FromDevID != "dev_peer" {
			t.Errorf("%q from_dev_id = %q, want dev_peer", id, row.FromDevID)
		}
		if row.BundleID != "bundle-prov" {
			t.Errorf("%q bundle_id = %q, want bundle-prov", id, row.BundleID)
		}
		if row.Action != "add" {
			t.Errorf("%q action = %q, want add", id, row.Action)
		}
		if row.At.IsZero() {
			t.Errorf("%q provenance row has zero timestamp", id)
		}
	}
}

// VAL-IMPORT-008: a CLI `--rename old=new` resolves an id collision by deriving a
// fresh slug via registry.Slugify, re-validating, and re-running the collision
// guard — the renamed rec is added and the original is never overwritten. The
// rename provenance is recorded with action "rename".
func TestMsgImport_RenameCollisionCLI(t *testing.T) {
	hermeticHome(t)

	// Seed the local catalog with "col-dup" via a first import.
	ingestShareAt(t, "dev_peer", "dev_me", "bundle-seed", 1,
		[]registry.Recommendation{validAuthored("col-dup")})
	if code, _, errOut := captureRun(t, "msg", "import", "bundle-seed", "--all"); code != 0 {
		t.Fatalf("seed import: exit %d, stderr=%s", code, errOut)
	}

	// A second bundle re-uses "col-dup" with DIFFERENT content → CollisionMine.
	dup2 := validAuthored("col-dup")
	dup2.EffectiveMultiplier = 4.0
	ingestShareAt(t, "dev_peer", "dev_me", "bundle-collide", 2,
		[]registry.Recommendation{dup2})

	code, out, errOut := captureRun(t, "msg", "import", "bundle-collide", "--all", "--rename", "col-dup=Renamed Copy")
	if code != 0 {
		t.Fatalf("import --rename: exit %d, stderr=%s", code, errOut)
	}
	p := capturedImport(t, out)
	wantID := registry.Slugify("Renamed Copy")
	if !has(p.Imported, wantID) {
		t.Fatalf("imported = %v, want the slugified rename target %q", p.Imported, wantID)
	}

	cat := catalogByID(t)
	if _, ok := cat["col-dup"]; !ok {
		t.Error("original col-dup must remain (rename never overwrote it)")
	}
	if _, ok := cat[wantID]; !ok {
		t.Errorf("renamed rec must be added under slug %q, catalog has %v", wantID, catalogKeys(cat))
	}
	// Slugify is idempotent — the property that makes rename loop-safe.
	if registry.Slugify(wantID) != wantID {
		t.Errorf("Slugify not idempotent: %q → %q", wantID, registry.Slugify(wantID))
	}

	// Provenance for the renamed rec records action "rename".
	var renamedRow *social.ProvenanceRow
	for i := range readImportsTable(t).Rows {
		r := readImportsTable(t).Rows[i]
		if r.RecID == wantID {
			renamedRow = &r
		}
	}
	if renamedRow == nil {
		t.Fatalf("imports.json missing a provenance row for the renamed rec %q", wantID)
	}
	if renamedRow.Action != "rename" {
		t.Errorf("renamed provenance action = %q, want rename", renamedRow.Action)
	}
}
