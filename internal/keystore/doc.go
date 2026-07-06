// Package keystore is the P21 cross-platform OS-secret seam (DESIGN §2
// internal/agent/platform, §8): it stores small secrets — the agent device
// private key (VAL-SEC-019) and the server at-rest key (VAL-SEC-008 keyring
// backend) — in the OS keychain where one is available (macOS Keychain via the
// `security` tool; Windows DPAPI / Linux Secret Service are drop-in behind this
// seam), and reports Available()=false where none is, so the caller falls back to
// a 0600 file with a visible warning. A secret is never written world-readable.
//
// The seam is deliberately tiny (Available/Get/Set/Delete) and shells out to the
// platform tool rather than linking a cgo keychain library, preserving the
// pure-Go deterministic build (P19, VAL-SEC-013).
package keystore
