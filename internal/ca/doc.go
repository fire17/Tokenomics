// Package ca is the device certificate authority seam for the control plane: it
// mints short-lived mTLS client certs for enrolled devices, verifies a presented
// client cert chains to the CA (the renew path), and reads the server-authoritative
// dev_id back out of a cert. It is stdlib-only and holds an ed25519 CA key.
//
// The device identity model (RES-15 / ADR-S7 / ADR-S30):
//   - enroll issues a 30d leaf cert binding the opaque server-generated dev_id
//     (carried in the Subject CommonName and a URI SAN) to the device's ed25519
//     public key (supplied via CSR),
//   - renew re-certs on the CURRENT cert — the CA verifies the presented leaf,
//     reads its dev_id + serial, and issues a fresh cert on the SAME dev_id,
//   - a serial on the store's denylist is the authoritative revocation signal;
//     the denylist check itself lives in the server handler (it needs the store).
//
// A real deployment swaps this for an org PKI / ACME behind the same small
// surface (SEAM-KMS holds the CA key); nothing above depends on the impl.
package ca
