package encryption

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
)

// KeySize is the length of a key: AES-256.
const KeySize = 32

var ErrInvalidKey = errors.New("encryption key must be 32 bytes")

type Cipher struct {
	aead cipher.AEAD
}

// NewCipher constructs an AES-GCM cipher from a 32-byte raw, base64, or hex key.
func NewCipher(rawKey string) (*Cipher, error) {
	key, err := DecodeKey(rawKey)
	if err != nil {
		return nil, err
	}
	return NewCipherFromKey(key)
}

// NewCipherFromKey constructs an AES-GCM cipher from the 32 key bytes
// themselves.
func NewCipherFromKey(key []byte) (*Cipher, error) {
	if len(key) != KeySize {
		return nil, ErrInvalidKey
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("create cipher: %w", err)
	}
	// Random-nonce GCM puts a fresh 12-byte nonce in front of what it seals and
	// reads it back from there: the format every stored value and sealed plan
	// was written in, so they still open.
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, fmt.Errorf("create AEAD: %w", err)
	}
	return &Cipher{aead: aead}, nil
}

// Seal encrypts plaintext and returns it nonce-prefixed. additionalData is
// authenticated but not stored, so the result opens only when Open is given
// the same.
func (cipher *Cipher) Seal(plaintext, additionalData []byte) []byte {
	return cipher.aead.Seal(nil, nil, plaintext, additionalData) //nolint:gosec // no nonce is how random-nonce GCM is called: it draws its own
}

// Open authenticates and decrypts what Seal returned, failing, with nothing
// returned, if it was altered, sealed under another key or sealed with other
// additional data.
func (cipher *Cipher) Open(sealed, additionalData []byte) ([]byte, error) {
	// Shorter than a nonce and a tag (random-nonce GCM counts both in its
	// Overhead) was never sealed: a truncated or empty upload, which an
	// authentication failure would misreport as tampering or the wrong key.
	if minimum := cipher.aead.Overhead(); len(sealed) < minimum {
		return nil, fmt.Errorf("decrypt: sealed value is too short: %d bytes, want at least %d", len(sealed), minimum)
	}
	plaintext, err := cipher.aead.Open(nil, nil, sealed, additionalData)
	if err != nil {
		return nil, fmt.Errorf("decrypt: %w", err)
	}
	return plaintext, nil
}

// Encrypt seals a value and returns nonce-prefixed, base64 ciphertext. It
// cannot fail; the error stays so its callers need not change.
func (cipher *Cipher) Encrypt(plaintext string) (string, error) {
	return base64.RawURLEncoding.EncodeToString(cipher.Seal([]byte(plaintext), nil)), nil
}

// Decrypt authenticates and opens nonce-prefixed, base64 ciphertext.
func (cipher *Cipher) Decrypt(encoded string) (string, error) {
	sealed, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return "", fmt.Errorf("decode ciphertext: %w", err)
	}
	plaintext, err := cipher.Open(sealed, nil)
	if err != nil {
		return "", err
	}
	return string(plaintext), nil
}

// DecodeKey accepts the supported key encodings and requires exactly 32 bytes.
// It is exported so a caller can compare keys as bytes, whatever encoding each
// one is written in.
func DecodeKey(raw string) ([]byte, error) {
	// Padded as `openssl rand -base64 32` prints it, or with the "=" dropped.
	// Neither form can be mistaken for the other encodings' 64 or 32 characters.
	for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding} {
		if decoded, err := encoding.DecodeString(raw); err == nil && len(decoded) == KeySize {
			return decoded, nil
		}
	}
	if decoded, err := hex.DecodeString(raw); err == nil && len(decoded) == KeySize {
		return decoded, nil
	}
	if len(raw) == KeySize {
		return []byte(raw), nil
	}
	return nil, ErrInvalidKey
}
