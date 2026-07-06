package msg

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// W-MSG-QUEUE seam discipline (VAL-QUEUE-009): the DEFAULT ndjsonStore ships
// on safeio.ConfigPath + O_APPEND alone — no dependency on the
// safeio.AppendConfigFile primitive (that primitive exists in safeio as
// sealed shared-core machinery, VAL-SAFEIO-001, but it is the ALTERNATE
// segmentStore candidate's seam, RES-21) — and segmentStore / SEAM-NOTIFY /
// SEAM-TRANSPORT stay documented named seams with NO built machinery (P26).

// msgSources returns the package's non-test Go sources, split into raw text
// and comment-stripped code.
func msgSources(t *testing.T) map[string]struct{ raw, code string } {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate source tree")
	}
	dir := filepath.Dir(thisFile)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := make(map[string]struct{ raw, code string })
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		var code strings.Builder
		for _, line := range strings.Split(string(src), "\n") {
			if i := strings.Index(line, "//"); i >= 0 {
				line = line[:i]
			}
			code.WriteString(line)
			code.WriteString("\n")
		}
		out[name] = struct{ raw, code string }{raw: string(src), code: code.String()}
	}
	if len(out) == 0 {
		t.Fatal("no sources found")
	}
	return out
}

// VAL-QUEUE-009 (arch half): no non-test source in the default store depends
// on safeio.AppendConfigFile — appends go through safeio.ConfigPath +
// os.OpenFile(O_APPEND|O_CREATE|O_WRONLY, 0600) in-package, preserving the
// escape guard.
func TestSeams_DefaultStoreNeedsNoAppendConfigFile(t *testing.T) {
	srcs := msgSources(t)
	for name, s := range srcs {
		if strings.Contains(s.code, "AppendConfigFile") {
			t.Errorf("%s calls safeio.AppendConfigFile — the DEFAULT ndjsonStore must ship on ConfigPath+O_APPEND alone (VAL-QUEUE-009)", name)
		}
	}
	// The shipping append shape is present: the escape-guarded path resolve
	// plus the O_APPEND open.
	store := srcs["store.go"]
	if !strings.Contains(store.code, "safeio.ConfigPath") {
		t.Error("store.go no longer resolves paths through safeio.ConfigPath (escape guard)")
	}
	if !strings.Contains(store.code, "os.O_APPEND|os.O_CREATE|os.O_WRONLY") {
		t.Error("store.go no longer appends via os.OpenFile(O_APPEND|O_CREATE|O_WRONLY)")
	}
}

// VAL-QUEUE-009 (seams half): segmentStore, SEAM-NOTIFY, and SEAM-TRANSPORT
// are DOCUMENTED as named seams (the docs/code check) and have NO
// implementation in this package (no type, no websocket/email/push
// machinery).
func TestSeams_NamedNotBuilt(t *testing.T) {
	srcs := msgSources(t)

	// Documented: each seam name appears in the package prose.
	var allRaw strings.Builder
	var allCode strings.Builder
	for _, s := range srcs {
		allRaw.WriteString(s.raw)
		allCode.WriteString(s.code)
	}
	for _, seam := range []string{"segmentStore", "SEAM-NOTIFY", "SEAM-TRANSPORT"} {
		if !strings.Contains(allRaw.String(), seam) {
			t.Errorf("seam %q is no longer documented in the package sources (VAL-QUEUE-009 names it a documented seam)", seam)
		}
		// Named, not built: the name never appears in CODE (only prose).
		if strings.Contains(allCode.String(), seam) {
			t.Errorf("seam %q appears in code — it must stay a documented name with no machinery", seam)
		}
	}

	// No transport/notify machinery hides in core: websocket, SMTP/email,
	// push, or Slack implementations are banned here (the import graph test
	// separately bans net/* entirely).
	lower := strings.ToLower(allCode.String())
	for _, impl := range []string{"websocket", "smtp", "slack", "webpush", "apns"} {
		if strings.Contains(lower, impl) {
			t.Errorf("core/msg code contains %q — SEAM-NOTIFY/SEAM-TRANSPORT machinery must not be built here", impl)
		}
	}
}
