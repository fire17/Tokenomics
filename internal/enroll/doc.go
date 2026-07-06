// Package enroll holds the device-enrollment wire contract (the enroll/renew
// request+response JSON) and the AGENT-side client that drives it: it mints the
// device's ed25519 key, builds a CSR, pins the server SPKI out-of-band BEFORE
// transmitting the single-use token (no TOFU — ADR-S30), and persists the issued
// identity (cert/key/dev_id/version_floor) 0600 under the tool's config dir.
//
// The server side (route handlers + CA + devs table) lives in internal/server,
// internal/ca, and internal/store; this package is the small shared seam between
// the two binaries plus the CLI `agent enroll` verb's implementation.
package enroll
