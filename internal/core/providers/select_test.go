package providers

import (
	"context"
	"testing"

	"tokenomics/internal/core/data"
	"tokenomics/internal/core/registry"
)

// VAL-DATA-PROVIDER-001: provider selection is configurable — SelectData picks
// the requested provider when available and falls back to native otherwise.
func TestSelectData_Configurable(t *testing.T) {
	ctx := context.Background()
	reg := registry.NewDataRegistry()
	if err := reg.Register(data.NewNativeProvider()); err != nil {
		t.Fatal(err)
	}
	// An available ccusage provider (injected affirmative probe).
	avail := &data.CcusageProvider{
		Probe:  func(ctx context.Context) bool { return true },
		Runner: func(ctx context.Context, args ...string) ([]byte, error) { return []byte("{}"), nil },
	}
	if err := reg.Register(avail); err != nil {
		t.Fatal(err)
	}

	if p, id := SelectData(ctx, reg, ""); id != "native" || p.ID() != "native" {
		t.Errorf("default selection = %q, want native", id)
	}
	if p, id := SelectData(ctx, reg, "native"); id != "native" || p.ID() != "native" {
		t.Errorf("explicit native = %q, want native", id)
	}
	if p, id := SelectData(ctx, reg, "ccusage"); id != "ccusage" || p.ID() != "ccusage" {
		t.Errorf("available ccusage selection = %q, want ccusage", id)
	}
	if _, id := SelectData(ctx, reg, "does-not-exist"); id != "native" {
		t.Errorf("unknown provider = %q, want native fallback", id)
	}
}

// VAL-DATA-PROVIDER-001 / CCUSAGE-001: in the default registry, ccusage is a
// graceful no-op when no direct binary is installed, so selecting it falls back
// to native — native works with ccusage absent.
func TestSelectData_UnavailableCcusageFallsBackToNative(t *testing.T) {
	reg := DefaultData()
	if _, ok := reg.Get("native"); !ok {
		t.Fatal("native not registered")
	}
	if _, ok := reg.Get("ccusage"); !ok {
		t.Fatal("ccusage not registered")
	}
	if _, id := SelectData(context.Background(), reg, "ccusage"); id != "native" {
		t.Errorf("unavailable ccusage should fall back to native, got %q", id)
	}
}
