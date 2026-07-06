// Package version carries the tool's release version and a content-addressed
// build id for the RUNNING binary. The build id lets the dev-mode reload banner
// prove which build is live (two rebuilds with different code get different ids,
// even when Version is unchanged), computed offline from the executable's own
// bytes — no VCS, no ldflags, no build tooling required.
package version
