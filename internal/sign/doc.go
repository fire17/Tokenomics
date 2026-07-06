// Package sign is the two-tier signing seam (ADR-S29) for the control plane. It
// owns two halves that never share private material:
//
//   - Server side: the ONLINE SUB-KEY Signer that stamps each target device's
//     wire.DesiredState at deploy (SignDesired sets SignedBy + Sig). This is the
//     short-lived, root-certified key that lives on the host; the air-gapped ROOT
//     key never touches this package.
//   - Agent side: the verify-before-cache ORDER (VerifyBeforeCache) — process a
//     root-signed TrustBundle FIRST, then verify the sub-key signature chains to a
//     trusted, unexpired key-id, then enforce a monotonic Version ≥ the anti-replay
//     floor — BEFORE a unit is ever cached (RES-7 / ADR-7).
//
// The ed25519 primitives themselves (Sign/Verify over canonical JSON) live in
// internal/wire; this package orchestrates them and owns the trust list + the
// anti-replay floor. It imports only the standard library and internal/wire, so
// it stays a leaf both the server and the agent CLI can depend on.
//
// The signing-key CRYPTO internals (KMS/HSM custody, the air-gapped root ceremony,
// sub-key issuance) are the adjacent spine-security track (W-SEC-AUDIT / SIGN) and
// an explicit non-goal here: this package takes key material as given and refuses,
// loud and closed, to fabricate a signature when none is configured.
package sign
