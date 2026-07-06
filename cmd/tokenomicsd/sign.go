package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"tokenomics/internal/store"
	"tokenomics/internal/wire"
)

// runSignCeremony implements `tokenomicsd sign <what>` — the AIR-GAPPED ROOT
// signing ceremony (ADR-S24 / ADR-S29, VAL-SIGN-003). It is a SEPARATE offline
// entry point: it never binds a socket, opens the store, or starts the control
// plane. It loads the ROOT ed25519 private key (which by two-tier custody NEVER
// lives on the running server host), produces a DETACHED signature, and exits.
//
// This is the counterpart to the server's online sub-key Signer: routine
// DesiredState is signed online by the sub-key, but release binaries and
// trust-list rotations chain to THIS offline root — so a compromised server
// holding only the sub-key cannot forge fleet code or mint a rogue signing key.
//
//	tokenomicsd sign keygen                 → mint a ROOT seed + pubkey (once, offline)
//	tokenomicsd sign release --root-key F --version V --sha SHA --ring R
//	tokenomicsd sign trust   --root-key F --bundle bundle.json
func runSignCeremony(args []string, stdout, stderr *os.File) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "tokenomicsd sign: a subject is required (keygen, release, trust)")
		return 2
	}
	switch args[0] {
	case "keygen":
		return signKeygen(args[1:], stdout, stderr)
	case "release":
		return signRelease(args[1:], stdout, stderr)
	case "trust":
		return signTrust(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "tokenomicsd sign: unknown subject %q (keygen, release, trust)\n", args[0])
		return 2
	}
}

// signKeygen mints a fresh ROOT keypair and prints the seed (KEEP OFFLINE) plus
// the public key operators pin into agents. The seed never touches the server.
func signKeygen(args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("tokenomicsd sign keygen", flag.ContinueOnError)
	fs.SetOutput(stderr)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	seed := make([]byte, ed25519.SeedSize)
	if _, err := rand.Read(seed); err != nil {
		fmt.Fprintf(stderr, "tokenomicsd sign keygen: %v\n", err)
		return 1
	}
	priv := ed25519.NewKeyFromSeed(seed)
	pub := priv.Public().(ed25519.PublicKey)
	fmt.Fprintf(stdout, "root_seed_hex=%s\n", hex.EncodeToString(seed))
	fmt.Fprintf(stdout, "root_pub_b64=%s\n", base64.StdEncoding.EncodeToString(pub))
	return 0
}

// signRelease produces a detached ROOT signature over the canonical release
// message (version|sha256|ring), matching store.ReleaseSigMessage so the agent's
// sign.VerifyRelease accepts it (VAL-SIGN-001).
func signRelease(args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("tokenomicsd sign release", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var rootKey, version, sha, ring string
	fs.StringVar(&rootKey, "root-key", "", "path to the ROOT private-key file (hex seed or hex private key) — OFFLINE")
	fs.StringVar(&version, "version", "", "release version")
	fs.StringVar(&sha, "sha", "", "release artifact sha256 (hex)")
	fs.StringVar(&ring, "ring", "stable", "release ring")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if rootKey == "" || version == "" || sha == "" {
		fmt.Fprintln(stderr, "tokenomicsd sign release: --root-key, --version and --sha are required")
		return 2
	}
	priv, err := loadRootPrivate(rootKey)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomicsd sign release: %v\n", err)
		return 1
	}
	sig := ed25519.Sign(priv, store.ReleaseSigMessage(version, sha, ring))
	fmt.Fprintf(stdout, "release_sig_b64=%s\n", base64.StdEncoding.EncodeToString(sig))
	return 0
}

// signTrust reads a TrustBundle JSON, ROOT-signs it (over Keys+RootKeyID), and
// prints the signed bundle — the offline sub-key-rotation ceremony (ADR-S24).
func signTrust(args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("tokenomicsd sign trust", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var rootKey, bundlePath string
	fs.StringVar(&rootKey, "root-key", "", "path to the ROOT private-key file (hex seed or hex private key) — OFFLINE")
	fs.StringVar(&bundlePath, "bundle", "", "path to the TrustBundle JSON to sign")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if rootKey == "" || bundlePath == "" {
		fmt.Fprintln(stderr, "tokenomicsd sign trust: --root-key and --bundle are required")
		return 2
	}
	priv, err := loadRootPrivate(rootKey)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomicsd sign trust: %v\n", err)
		return 1
	}
	raw, err := os.ReadFile(bundlePath)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomicsd sign trust: read bundle: %v\n", err)
		return 1
	}
	var tb wire.TrustBundle
	if err := json.Unmarshal(raw, &tb); err != nil {
		fmt.Fprintf(stderr, "tokenomicsd sign trust: parse bundle: %v\n", err)
		return 1
	}
	if err := tb.Sign(priv); err != nil {
		fmt.Fprintf(stderr, "tokenomicsd sign trust: %v\n", err)
		return 1
	}
	out, _ := json.MarshalIndent(tb, "", "  ")
	fmt.Fprintln(stdout, string(out))
	return 0
}

// loadRootPrivate reads a ROOT ed25519 private key from a file: a hex-encoded
// 32-byte seed or a hex-encoded 64-byte private key. Whitespace is trimmed.
func loadRootPrivate(path string) (ed25519.PrivateKey, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read root key: %w", err)
	}
	b, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		return nil, fmt.Errorf("root key is not hex: %w", err)
	}
	switch len(b) {
	case ed25519.SeedSize:
		return ed25519.NewKeyFromSeed(b), nil
	case ed25519.PrivateKeySize:
		return ed25519.PrivateKey(b), nil
	default:
		return nil, fmt.Errorf("root key must be a 32-byte seed or 64-byte private key (got %d bytes)", len(b))
	}
}
