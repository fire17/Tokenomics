package main

import (
	"encoding/json"
	"io/fs"
	"path"
	"regexp"
	"strings"
	"testing"
)

// TestSPACodeSplit is the VAL-SPA-004 gate: esbuild Splitting must produce MORE
// than one JS output (the entry + lazy view chunks), and the served index.html
// must reference ONLY the entry chunk — the lazy chunks are fetched on demand via
// the entry's dynamic import()s, never eagerly linked in the HTML.
func TestSPACodeSplit(t *testing.T) {
	// ---- (1) more than one JS output chunk exists --------------------------
	var jsOutputs []string
	err := fs.WalkDir(spaFS, "spa/dist", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if strings.HasSuffix(p, ".js") { // real code, not .js.map
			jsOutputs = append(jsOutputs, p)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk dist: %v", err)
	}
	if len(jsOutputs) <= 1 {
		t.Fatalf("code splitting produced %d JS outputs, want >1 (entry + lazy chunks): %v", len(jsOutputs), jsOutputs)
	}

	// There must be at least one lazy VIEW chunk under chunks/ named for a view
	// (configs/deploy/detail/skills/audit) — proving those views left the entry.
	var lazyViewChunks []string
	for _, p := range jsOutputs {
		base := path.Base(p)
		if strings.Contains(p, "/chunks/") {
			for _, v := range []string{"configs-", "deploy-", "detail-", "skills-", "audit-"} {
				if strings.HasPrefix(base, v) {
					lazyViewChunks = append(lazyViewChunks, base)
				}
			}
		}
	}
	if len(lazyViewChunks) == 0 {
		t.Errorf("no lazy view chunks (configs/deploy/detail/skills/audit) found in %v — views did not split out", jsOutputs)
	}
	t.Logf("%d JS outputs; lazy view chunks: %v", len(jsOutputs), lazyViewChunks)

	// ---- (2) index.html references ONLY the entry chunk --------------------
	index, err := fs.ReadFile(spaFS, "spa/index.html")
	if err != nil {
		t.Fatalf("read index.html: %v", err)
	}
	rawManifest, err := fs.ReadFile(spaFS, "spa/dist/initial-manifest.json")
	if err != nil {
		t.Fatalf("read initial-manifest.json: %v", err)
	}
	var manifest struct {
		Entry string `json:"entry"`
	}
	if err := json.Unmarshal(rawManifest, &manifest); err != nil {
		t.Fatalf("parse manifest: %v", err)
	}

	scriptSrc := regexp.MustCompile(`<script[^>]+src="([^"]+)"`)
	srcs := scriptSrc.FindAllStringSubmatch(string(index), -1)
	if len(srcs) != 1 {
		t.Fatalf("index.html has %d <script src>, want exactly 1 (the entry): %v", len(srcs), srcs)
	}
	got := srcs[0][1]
	want := "/dist/" + manifest.Entry
	if got != want {
		t.Errorf("index.html script src = %q, want the entry %q", got, want)
	}
	// It must NOT eagerly reference any lazy view chunk.
	for _, v := range []string{"configs-", "deploy-", "detail-", "skills-", "audit-", "/chunks/"} {
		if strings.Contains(string(index), v) {
			t.Errorf("index.html eagerly references %q — lazy chunks must load on demand, not from the HTML", v)
		}
	}
}
