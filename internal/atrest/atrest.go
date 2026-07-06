package atrest

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// KeyBytes is the AES-256 key length: at-rest encryption uses a 32-byte key.
const KeyBytes = 32

// EnvKeyVar is the environment variable the default provider reads the at-rest
// key from (hex or base64, 32 bytes decoded). It is one honest SEAM-KMS backend;
// production swaps a real KMS/keyring provider for it.
const EnvKeyVar = "TOKENOMICS_ATREST_KEY"

// ErrNoKey is returned by a provider that has no key material to offer, so the
// caller can fall through to the next provider or fail closed.
var ErrNoKey = errors.New("atrest: key provider has no key")

// KeyProvider resolves the 32-byte at-rest encryption key. It is the SEAM-KMS
// injection point (ADR-S19): the default binds the OS keyring / env, production
// binds a KMS/HSM. Key must return exactly KeyBytes bytes or an error; it must
// never fabricate or truncate a key silently.
type KeyProvider interface {
	// Key returns the 32-byte at-rest key, or an error (ErrNoKey when this
	// provider simply has none to offer).
	Key(ctx context.Context) ([]byte, error)
}

// KeyProviderFunc adapts a function to KeyProvider.
type KeyProviderFunc func(ctx context.Context) ([]byte, error)

// Key implements KeyProvider.
func (f KeyProviderFunc) Key(ctx context.Context) ([]byte, error) { return f(ctx) }

// StaticProvider serves a fixed key. It is the test/injection provider (a fake
// KMS) — the ONLY place a literal key lives is a caller's test, never product
// code (VAL-SEC-008 source scan).
type StaticProvider struct{ K []byte }

// Key implements KeyProvider.
func (p StaticProvider) Key(context.Context) ([]byte, error) {
	if len(p.K) != KeyBytes {
		return nil, fmt.Errorf("atrest: static key must be %d bytes, got %d", KeyBytes, len(p.K))
	}
	out := make([]byte, KeyBytes)
	copy(out, p.K)
	return out, nil
}

// EnvProvider reads the key from an environment variable (hex or base64). An
// unset variable yields ErrNoKey so the resolver can fall through; a set but
// malformed value is a hard error (fail closed, never a silent wrong key).
type EnvProvider struct{ Var string }

// Key implements KeyProvider.
func (p EnvProvider) Key(context.Context) ([]byte, error) {
	name := p.Var
	if name == "" {
		name = EnvKeyVar
	}
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return nil, ErrNoKey
	}
	key, err := decodeKey(raw)
	if err != nil {
		return nil, fmt.Errorf("atrest: %s: %w", name, err)
	}
	return key, nil
}

// EphemeralProvider generates one random key on first use and caches it for the
// process lifetime. It is the dev/self-signed fallback when no keyring or env key
// is configured: at-rest encryption is still real (a local-box attacker never
// reads plaintext), but the key does not survive a restart. Its use is logged by
// the resolver so it is never a silent security downgrade. It holds NO literal.
type EphemeralProvider struct {
	key []byte
}

// Key implements KeyProvider.
func (p *EphemeralProvider) Key(context.Context) ([]byte, error) {
	if p.key == nil {
		k := make([]byte, KeyBytes)
		if _, err := io.ReadFull(rand.Reader, k); err != nil {
			return nil, err
		}
		p.key = k
	}
	out := make([]byte, KeyBytes)
	copy(out, p.key)
	return out, nil
}

// Chain tries each provider in order, returning the first key (or hard error)
// and skipping providers that report ErrNoKey. It is how the default resolution
// order (env → keyring → ephemeral) is composed without any provider knowing
// about the others.
type Chain []KeyProvider

// Key implements KeyProvider.
func (c Chain) Key(ctx context.Context) ([]byte, error) {
	for _, p := range c {
		key, err := p.Key(ctx)
		if errors.Is(err, ErrNoKey) {
			continue
		}
		if err != nil {
			return nil, err
		}
		return key, nil
	}
	return nil, ErrNoKey
}

// Resolve returns the 32-byte key from provider, validating its length. A
// provider that returns a wrong-length key is an error, never a truncated key.
func Resolve(ctx context.Context, provider KeyProvider) ([]byte, error) {
	if provider == nil {
		return nil, errors.New("atrest: nil key provider")
	}
	key, err := provider.Key(ctx)
	if err != nil {
		return nil, err
	}
	if len(key) != KeyBytes {
		return nil, fmt.Errorf("atrest: key must be %d bytes, got %d", KeyBytes, len(key))
	}
	return key, nil
}

// Cipher is the AES-256-GCM at-rest AEAD. It seals plaintext with a fresh random
// nonce prefixed to the ciphertext (standard GCM layout, nonce never reused).
type Cipher struct{ aead cipher.AEAD }

// NewCipher builds a Cipher from an already-resolved 32-byte key.
func NewCipher(key []byte) (*Cipher, error) {
	if len(key) != KeyBytes {
		return nil, fmt.Errorf("atrest: key must be %d bytes, got %d", KeyBytes, len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Cipher{aead: aead}, nil
}

// NewCipherFrom resolves the key from provider and builds a Cipher — the seam a
// caller uses so the key never appears in its own code.
func NewCipherFrom(ctx context.Context, provider KeyProvider) (*Cipher, error) {
	key, err := Resolve(ctx, provider)
	if err != nil {
		return nil, err
	}
	return NewCipher(key)
}

// Seal encrypts plaintext, returning nonce||ciphertext.
func (c *Cipher) Seal(plaintext []byte) ([]byte, error) {
	nonce := make([]byte, c.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	return c.aead.Seal(nonce, nonce, plaintext, nil), nil
}

// Open reverses Seal.
func (c *Cipher) Open(ciphertext []byte) ([]byte, error) {
	ns := c.aead.NonceSize()
	if len(ciphertext) < ns {
		return nil, errors.New("atrest: ciphertext too short")
	}
	nonce, ct := ciphertext[:ns], ciphertext[ns:]
	return c.aead.Open(nil, nonce, ct, nil)
}

// NewRandomKey returns a fresh 32-byte cryptographically-random key (used to mint
// a persistent keyring key on first run, or an ephemeral dev key).
func NewRandomKey() ([]byte, error) {
	k := make([]byte, KeyBytes)
	if _, err := io.ReadFull(rand.Reader, k); err != nil {
		return nil, err
	}
	return k, nil
}

// KeyToText encodes a key as hex for storage in a keyring/text backend.
func KeyToText(key []byte) string { return hex.EncodeToString(key) }

// KeyFromText decodes a key previously produced by KeyToText (hex or base64),
// validating the 32-byte length.
func KeyFromText(s string) ([]byte, error) { return decodeKey(strings.TrimSpace(s)) }

// decodeKey parses a 32-byte key from hex or base64 text.
func decodeKey(s string) ([]byte, error) {
	if b, err := hex.DecodeString(s); err == nil && len(b) == KeyBytes {
		return b, nil
	}
	if b, err := base64.StdEncoding.DecodeString(s); err == nil && len(b) == KeyBytes {
		return b, nil
	}
	if b, err := base64.RawStdEncoding.DecodeString(s); err == nil && len(b) == KeyBytes {
		return b, nil
	}
	return nil, fmt.Errorf("key must decode (hex or base64) to %d bytes", KeyBytes)
}
