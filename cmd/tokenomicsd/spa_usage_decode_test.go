package main

import "testing"

// TestSPAUsageDecode proves VAL-FLEET-031 on the real SPA decode target: it
// compiles web/test/usage_decode_check.ts (importing the production
// web/src/detail.types.ts) and runs it under node. The check asserts the usage
// decode target exposes ONLY the enumerated usage-scope fields + the derived
// cost (no free-form catch-all bag), drops out-of-allowlist keys, and renders an
// absent cost as "—" rather than a fabricated $0.
func TestSPAUsageDecode(t *testing.T) {
	runSPADecodeCheck(t, "../../web/test/usage_decode_check.ts", "usage_decode_check.mjs")
}
