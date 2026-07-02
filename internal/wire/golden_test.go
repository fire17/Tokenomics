package wire

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"testing"
	"time"

	"tokenomics/internal/core/registry"
)

var update = flag.Bool("update", false, "update golden files")

// fixedTime is the deterministic timestamp all golden fixtures use.
var fixedTime = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

func intp(i int) *int    { return &i }
func boolp(b bool) *bool { return &b }

// goldenFixtures returns, per type name, a marshalled canonical-JSON fixture.
// TestWireGolden diffs each against testdata/golden/<name>.json. VAL-WIRE-004
// enumerates exactly these types: Envelope, DesiredState, TrustBundle, KeyRef,
// ReleasePtr, Wave, DeployWindow, FreezeRef, Message.
func goldenFixtures() map[string]any {
	rec := &registry.Recommendation{
		ID:                  "codex-utilization",
		Title:               "Codex Utilization",
		Category:            "harness",
		Rank:                1,
		EffectiveMultiplier: 1.4,
	}
	return map[string]any{
		"Envelope": Envelope{
			SchemaVersion: SchemaVersion,
			Kind:          KindChat,
			ID:            "01JABCDEF0123456789ABCDEFG",
			DevID:         "dev_7f3a",
			SentAt:        fixedTime,
			Body:          json.RawMessage(`{"text":"hi"}`),
		},
		"Message": Message{
			SchemaVersion: SchemaVersion,
			Seq:           7,
			ThreadID:      "peer:alice+bob",
			From:          "dev_7f3a",
			At:            fixedTime,
			Kind:          KindShare,
			EnvelopeV:     "1",
			Body:          []byte(`{"text":"look at this rec"}`),
			Rec:           rec,
			Rating:        intp(5),
			ClientUUID:    "01JABCDEF0123456789ABCDEFG",
		},
		"DesiredState": DesiredState{
			SchemaVersion: SchemaVersion,
			ConfigID:      "cfg_main",
			Rev:           "rev_0009",
			Version:       9,
			Policy: Policy{
				Version:      1,
				Organization: "Acme",
				Tools: []ToolPolicy{
					{ID: "codex-utilization", Desired: boolp(true)},
					{ID: "auto-compaction", Note: "recommended"},
				},
			},
			Sensitivity: SensitivityPolicy{
				DefaultSensitive:         true,
				NonSensitiveRepos:        []string{"github.com/acme/*"},
				RequiredAuthForSensitive: []string{"api", "enterprise"},
			},
			Release: &ReleasePtr{Version: "0.2.0", SHA256: "abc123", Sig: []byte("release-sig"), Ring: "stable"},
			Waves: []Wave{
				{Pct: 10, BakeHours: 24, HaltOnFailPct: 2, Ring: "canary"},
				{Pct: 100, BakeHours: 0, HaltOnFailPct: 5, Ring: "stable"},
			},
			Window: DeployWindow{Days: []int{1, 2, 3, 4, 5}, Start: "22:00", End: "06:00", TZ: "device-local"},
			Freeze: &FreezeRef{ID: "frz_1", TTLExpiresAt: fixedTime, Sig: []byte("freeze-sig")},
			Trust: &TrustBundle{
				Keys:      []KeyRef{{ID: "sub_1", Pub: []byte("pubkey-bytes"), NotAfter: fixedTime, Role: "subkey"}},
				RootKeyID: "root_1",
				Sig:       []byte("trust-sig"),
			},
			SignedBy: "sub_1",
			Sig:      []byte("desired-sig"),
		},
		"TrustBundle": TrustBundle{
			Keys: []KeyRef{
				{ID: "root_1", Pub: []byte("root-pub"), NotAfter: fixedTime, Role: "root"},
				{ID: "sub_1", Pub: []byte("sub-pub"), NotAfter: fixedTime, Role: "subkey"},
			},
			RootKeyID: "root_1",
			Sig:       []byte("trust-sig"),
		},
		"KeyRef":       KeyRef{ID: "sub_1", Pub: []byte("pubkey-bytes"), NotAfter: fixedTime, Role: "subkey"},
		"ReleasePtr":   ReleasePtr{Version: "0.2.0", SHA256: "abc123", Sig: []byte("release-sig"), Ring: "stable"},
		"Wave":         Wave{Pct: 10, BakeHours: 24, HaltOnFailPct: 2, Ring: "canary"},
		"DeployWindow": DeployWindow{Days: []int{1, 2, 3, 4, 5}, Start: "22:00", End: "06:00", TZ: "device-local"},
		"FreezeRef":    FreezeRef{ID: "frz_1", TTLExpiresAt: fixedTime, Sig: []byte("freeze-sig")},
	}
}

func marshalIndent(t *testing.T, v any) []byte {
	t.Helper()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return bytes.TrimRight(buf.Bytes(), "\n")
}

// TestWireGolden diffs each wire type's marshalled fixture against a committed
// canonical-JSON golden (VAL-WIRE-004). Run with -update to regenerate after an
// intentional shape change (which also requires a version bump).
func TestWireGolden(t *testing.T) {
	dir := filepath.Join("testdata", "golden")
	if *update {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, fixture := range goldenFixtures() {
		t.Run(name, func(t *testing.T) {
			got := marshalIndent(t, fixture)
			path := filepath.Join(dir, name+".json")
			if *update {
				if err := os.WriteFile(path, append(got, '\n'), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read golden %s: %v (run: go test ./internal/wire -run TestWireGolden -update)", path, err)
			}
			want = bytes.TrimRight(want, "\n")
			if !bytes.Equal(got, want) {
				t.Errorf("%s golden mismatch:\n--- got ---\n%s\n--- want ---\n%s", name, got, want)
			}

			// Every golden must round-trip: decode the committed bytes back into
			// the same type and re-marshal to identical output.
			roundTrip(t, name, want)
		})
	}
}

// roundTrip decodes committed golden bytes into the matching type and asserts a
// re-marshal is byte-identical — proving the golden is a real, decodable record.
func roundTrip(t *testing.T, name string, data []byte) {
	t.Helper()
	var v any
	switch name {
	case "Envelope":
		var x Envelope
		decode(t, data, &x)
		v = x
	case "Message":
		var x Message
		decode(t, data, &x)
		v = x
	case "DesiredState":
		var x DesiredState
		decode(t, data, &x)
		v = x
	case "TrustBundle":
		var x TrustBundle
		decode(t, data, &x)
		v = x
	case "KeyRef":
		var x KeyRef
		decode(t, data, &x)
		v = x
	case "ReleasePtr":
		var x ReleasePtr
		decode(t, data, &x)
		v = x
	case "Wave":
		var x Wave
		decode(t, data, &x)
		v = x
	case "DeployWindow":
		var x DeployWindow
		decode(t, data, &x)
		v = x
	case "FreezeRef":
		var x FreezeRef
		decode(t, data, &x)
		v = x
	default:
		t.Fatalf("no round-trip case for %s", name)
	}
	if got := marshalIndent(t, v); !bytes.Equal(got, data) {
		t.Errorf("%s round-trip mismatch:\n--- got ---\n%s\n--- want ---\n%s", name, got, data)
	}
}

func decode(t *testing.T, data []byte, v any) {
	t.Helper()
	if err := json.Unmarshal(data, v); err != nil {
		t.Fatalf("decode: %v", err)
	}
}
