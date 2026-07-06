// Package atrest is the at-rest field-encryption layer for the control plane
// (DESIGN §2 internal/atrest, §8 data-at-rest). Chat message bodies and skill
// blobs are AES-256-GCM encrypted before they touch disk; the 32-byte key is
// resolved through a swappable KeyProvider seam (SEAM-KMS, ADR-S19) — the OS
// keyring/env by default, an HSM/KMS in production — and is NEVER a compiled-in
// literal (VAL-SEC-008).
//
// The package is stdlib-only. The only thing an operator swaps to change the key
// is the KeyProvider; no code path holds key material.
package atrest
