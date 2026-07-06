package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
)

// blobCipher wraps an AES-256-GCM AEAD used to encrypt skill blobs at rest
// (DESIGN §5 skill_blobs = AES-GCM). Content is stored ciphertext-only and
// decrypted server-side on a capability-gated, consent-gated read (VAL-SRV-005).
type blobCipher struct {
	aead cipher.AEAD
}

// newBlobCipher builds an AEAD from a 32-byte key. A short/long key is an error
// rather than a silent truncation.
func newBlobCipher(key []byte) (*blobCipher, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("store: blob key must be 32 bytes, got %d", len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &blobCipher{aead: aead}, nil
}

// seal encrypts plaintext, prefixing a fresh random nonce. The nonce is stored
// alongside the ciphertext (standard GCM layout), never reused.
func (c *blobCipher) seal(plaintext []byte) ([]byte, error) {
	nonce := make([]byte, c.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	return c.aead.Seal(nonce, nonce, plaintext, nil), nil
}

// open reverses seal, returning the decrypted plaintext.
func (c *blobCipher) open(ciphertext []byte) ([]byte, error) {
	ns := c.aead.NonceSize()
	if len(ciphertext) < ns {
		return nil, errors.New("store: ciphertext too short")
	}
	nonce, ct := ciphertext[:ns], ciphertext[ns:]
	return c.aead.Open(nil, nonce, ct, nil)
}
