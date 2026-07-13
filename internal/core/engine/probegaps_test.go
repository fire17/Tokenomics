package engine

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tokenomics/internal/core/detect"
	"tokenomics/internal/core/snapshot"
)

// emptySources is a machine where nothing is installed and nothing is readable.
func emptySources() detect.Sources {
	return detect.Sources{
		Home:         "/home/tester",
		LookPath:     func(string) (string, bool) { return "", false },
		Run:          func(context.Context, string, ...string) (string, error) { return "", errors.New("x") },
		FileExists:   func(string) bool { return false },
		ReadFile:     func(string) ([]byte, error) { return nil, errors.New("x") },
		Getenv:       func(string) string { return "" },
		Keychain:     func(string) (bool, error) { return false, errors.New("blocked") },
		Account:      func() (detect.Account, bool) { return detect.Account{}, false },
		CodexRollout: func() (detect.CodexRollout, bool) { return detect.CodexRollout{}, false },
	}
}

func assembleEmpty(t *testing.T) snapshot.Snapshot {
	t.Helper()
	// Hermetic config: Assemble merges the USER catalog (~/.config/tokenomics/
	// authored-recs.json) on top of the shipped one, so without this the assertions
	// below would read whatever recs this machine's owner authored.
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	srcs := emptySources()
	snap, err := Assemble(context.Background(), Options{
		Now:           time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC),
		DetectSources: &srcs,
	})
	if err != nil {
		t.Fatalf("Assemble: %v", err)
	}
	return snap
}

func entry(t *testing.T, snap snapshot.Snapshot, id string) snapshot.CatalogEntry {
	t.Helper()
	for _, c := range snap.Catalog {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("catalog entry %q not found", id)
	return snapshot.CatalogEntry{}
}

// Three-valued detection reaches the snapshot: a rec NO probe covered is marked
// Unprobeable with detect's reason, so Present=false means "nothing looked", not
// "proven absent". Today that is the placeholder method rec 0shot-distilation —
// detect.Methods only evaluates the three real method rules.
func TestAssemble_UnprobedRecIsMarkedUnknownNotAbsent(t *testing.T) {
	snap := assembleEmpty(t)

	zero := entry(t, snap, "0shot-distilation")
	if zero.Present {
		t.Fatal("0shot-distilation cannot be present — nothing probes it")
	}
	if !zero.Unprobeable {
		t.Fatal("0shot-distilation reports a PROVEN absence, but no probe ever ran for it (the gap this fixes)")
	}
	if zero.UnprobedReason == "" {
		t.Error("unprobeable rec carries no reason — the honesty is untyped")
	}

	// Every OTHER rec in the SHIPPED catalog is a probed, PROVEN absence: a real
	// signature or method rule ran and found nothing. If a new shipped rec ever lands
	// with no probe, this fails and forces an explicit decision (write a probe, or
	// declare it unprobeable) instead of a silent false "absent".
	//
	// NOTE this holds for the shipped catalog only. A USER-authored rec in the
	// "method" category has no rule by construction (detect.Methods evaluates a fixed
	// three), so it is correctly marked Unprobeable rather than falsely absent — which
	// is the whole point of the flag.
	// Every other rec is either PROBED (a real signature or method rule ran) or an
	// EXPLICITLY DECLARED unprobeable — an admission, in detect.unprobeableTable, that no
	// honest probe exists (the practice recs have no artifact; zenith registers
	// project-scoped where no safe global probe can reach). What must never happen is an
	// ACCIDENTAL gap: a rec silently unprobed, which every consumer would render as a
	// proven "you don't have this". That is what this loop still fails on.
	for _, c := range snap.Catalog {
		if !c.Unprobeable {
			continue
		}
		reason, declared := detect.UnprobeableReason(c.ID)
		if !declared {
			t.Errorf("rec %q has no detection probe and no declaration: write a signature, or declare it in detect.unprobeableTable — never let an unproven absence render as a proven one", c.ID)
			continue
		}
		if c.UnprobedReason != reason || reason == "" {
			t.Errorf("rec %q: snapshot reason %q does not carry the declared reason %q", c.ID, c.UnprobedReason, reason)
		}
	}
}

// An authored rec in the "method" category cannot be probed (the method rules are a
// fixed set of three), so it must come out UNKNOWN — never a proven absence. This is
// not hypothetical: this machine's owner has five such authored method recs today.
func TestAssemble_AuthoredMethodRecIsUnknownNotAbsent(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	authored := `{"recommendations":[{"id":"my-method","title":"My method","category":"method",` +
		`"description":"a user-authored behavioural method","effective_multiplier":2,"confidence":"low"}]}`
	if err := os.MkdirAll(filepath.Join(dir, "tokenomics"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tokenomics", "authored-recs.json"), []byte(authored), 0o600); err != nil {
		t.Fatal(err)
	}

	srcs := emptySources()
	snap, err := Assemble(context.Background(), Options{
		Now:           time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC),
		DetectSources: &srcs,
	})
	if err != nil {
		t.Fatalf("Assemble: %v", err)
	}
	mine := entry(t, snap, "my-method")
	if mine.Present {
		t.Fatal("an authored method rec cannot be present — no rule evaluates it")
	}
	if !mine.Unprobeable || mine.UnprobedReason == "" {
		t.Fatal("an authored method rec reported a PROVEN absence, but nothing probes it")
	}
}

// The honesty fields are additive and omitempty: a normally-probed rec adds zero
// bytes to the JSON contract, so SchemaVersion "1" consumers are unaffected.
func TestUnprobeableFieldsAreAdditiveOmitempty(t *testing.T) {
	if snapshot.SchemaVersion != "1" {
		t.Fatalf("SchemaVersion = %q — this change is additive and must not bump it", snapshot.SchemaVersion)
	}
	probed, err := json.Marshal(snapshot.CatalogEntry{ID: "x", Present: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := string(probed); strings.Contains(got, "unprobeable") || strings.Contains(got, "unprobed_reason") {
		t.Errorf("a probed rec emitted the honesty fields: %s", got)
	}
	unprobed, err := json.Marshal(snapshot.CatalogEntry{ID: "x", Unprobeable: true, UnprobedReason: "why"})
	if err != nil {
		t.Fatal(err)
	}
	if got := string(unprobed); !strings.Contains(got, `"unprobeable":true`) || !strings.Contains(got, `"unprobed_reason":"why"`) {
		t.Errorf("an unprobed rec did not emit the honesty fields: %s", got)
	}
}
