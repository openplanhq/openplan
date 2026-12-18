package encryption_test

import (
	"encoding/base64"
	"testing"
	"testing/cryptotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/encryption"
)

// The same 32 key bytes, 0x00 through 0x1f, in each encoding DecodeKey
// accepts. hexKey is the bytes written out; paddedBase64Key is
// `printf '\x00...\x1f' | base64`, the form `openssl rand -base64 32` prints,
// and base64Key is it with its trailing "=" dropped.
const (
	hexKey          = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"
	base64Key       = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8"
	paddedBase64Key = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="
	// 32 characters that are neither hex nor 32-byte base64.
	rawKey = "openplan-test-key-32-bytes-long!"
	// A valid key that is not hexKey.
	otherHexKey = "1f1e1d1c1b1a191817161514131211100f0e0d0c0b0a09080706050403020100"
)

var keyBytes = []byte{
	0x00, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0a, 0x0b, 0x0c, 0x0d, 0x0e, 0x0f,
	0x10, 0x11, 0x12, 0x13, 0x14, 0x15, 0x16, 0x17, 0x18, 0x19, 0x1a, 0x1b, 0x1c, 0x1d, 0x1e, 0x1f,
}

// sealedSecret is "s3cret" sealed under keyBytes in the stored format, worked
// out independently of this package with Python's cryptography library:
// AESGCM(keyBytes).encrypt(nonce=bytes(range(12)), b"s3cret", None), prefixed
// with that nonce and base64url-encoded without padding. 12 nonce + 6 value +
// 16 tag = 34 bytes.
const sealedSecret = "AAECAwQFBgcICQoLNDG1aaCRJTlhXg9nWTj__3-d-scRQw"

// encryptedBeforeTheByteAPI is "s3cret" as Encrypt wrote it under hexKey
// before it wrapped Seal, with cryptotest.SetGlobalRandom(t, 1) fixing its
// nonce. Python's cryptography agrees, worked out as for sealedSecret with the
// nonce read from its first 12 bytes.
const encryptedBeforeTheByteAPI = "auZ4P0-96RtuuItzFQvEyFnFi8crIbp6_BZILgtoh8DiIg"

func newCipher(t *testing.T, key string) *encryption.Cipher {
	t.Helper()
	cipher, err := encryption.NewCipher(key)
	require.NoError(t, err)
	return cipher
}

// withByteFlipped returns sealed with the low bit of its decoded byte at index
// flipped. Tampering is done on the bytes, not the base64 text, because the
// last base64 character carries bits the decoder ignores.
func withByteFlipped(t *testing.T, sealed string, index int) string {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(sealed)
	require.NoError(t, err)
	raw[index] ^= 0x01
	return base64.RawURLEncoding.EncodeToString(raw)
}

// withLastBytesCut returns sealed with its last n decoded bytes removed.
func withLastBytesCut(t *testing.T, sealed string, n int) string {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(sealed)
	require.NoError(t, err)
	return base64.RawURLEncoding.EncodeToString(raw[:len(raw)-n])
}

// Values already stored in the database were sealed in this format; a change
// to the nonce placement, the encoding or the AEAD would strand every one.
func TestDecrypt_OpensAValueSealedInTheStoredFormat(t *testing.T) {
	cipher := newCipher(t, hexKey)

	plaintext, err := cipher.Decrypt(sealedSecret)

	require.NoError(t, err)
	assert.Equal(t, "s3cret", plaintext)
}

// And what is sealed now is read by every release after: under the nonce the
// fixture was sealed with, Encrypt writes it byte for byte. Go does not promise
// a seed's stream across releases, so after a Go upgrade, check the nonce
// before the format.
func TestEncrypt_WritesTheStoredFormat(t *testing.T) {
	cipher := newCipher(t, hexKey)
	cryptotest.SetGlobalRandom(t, 1)

	sealed, err := cipher.Encrypt("s3cret")

	require.NoError(t, err)
	assert.Equal(t, encryptedBeforeTheByteAPI, sealed)
}

func TestEncrypt_ThenDecrypt_ReturnsTheOriginalValue(t *testing.T) {
	cipher := newCipher(t, hexKey)
	sealed, err := cipher.Encrypt("AKIAEXAMPLE/secret+key=")
	require.NoError(t, err)

	plaintext, err := cipher.Decrypt(sealed)

	require.NoError(t, err)
	assert.Equal(t, "AKIAEXAMPLE/secret+key=", plaintext)
}

func TestEncrypt_ThenDecrypt_ReturnsAnEmptyValue(t *testing.T) {
	cipher := newCipher(t, hexKey)
	sealed, err := cipher.Encrypt("")
	require.NoError(t, err)

	plaintext, err := cipher.Decrypt(sealed)

	require.NoError(t, err)
	assert.Equal(t, "", plaintext)
}

// A fresh nonce per seal means equal credentials are not visibly equal at rest.
func TestEncrypt_SameValueTwice_GivesDifferentCiphertexts(t *testing.T) {
	cipher := newCipher(t, hexKey)

	first, err := cipher.Encrypt("same-secret")
	require.NoError(t, err)
	second, err := cipher.Encrypt("same-secret")
	require.NoError(t, err)

	assert.NotEqual(t, first, second)
}

// Checked on the decoded bytes: the base64 text could never contain the
// plaintext anyway, so asserting on it would prove nothing.
func TestEncrypt_StoredBytesDoNotContainThePlaintext(t *testing.T) {
	cipher := newCipher(t, hexKey)

	sealed, err := cipher.Encrypt("a-long-enough-credential-value")
	require.NoError(t, err)

	raw, err := base64.RawURLEncoding.DecodeString(sealed)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "a-long-enough-credential-value")
}

// An operator may re-encode the same key between deployments; data sealed
// before must still open.
func TestCiphers_FromHexAndBase64OfTheSameKey_AreInterchangeable(t *testing.T) {
	sealed, err := newCipher(t, base64Key).Encrypt("s3cret")
	require.NoError(t, err)

	plaintext, err := newCipher(t, hexKey).Decrypt(sealed)

	require.NoError(t, err)
	assert.Equal(t, "s3cret", plaintext)
}

// Every tampered, truncated or foreign input must fail with an error and
// never hand back garbage as if it were the credential.
func TestDecrypt_RejectsInputItCannotAuthenticate(t *testing.T) {
	// sealedSecret's 34 bytes: nonce 0-11, value 12-17, tag 18-33.
	cases := []struct {
		name   string
		key    string
		sealed string
	}{
		{"sealed under another key", otherHexKey, sealedSecret},
		{"a nonce byte flipped", hexKey, withByteFlipped(t, sealedSecret, 0)},
		{"a value byte flipped", hexKey, withByteFlipped(t, sealedSecret, 14)},
		{"a tag byte flipped", hexKey, withByteFlipped(t, sealedSecret, 33)},
		{"the last byte cut off", hexKey, withLastBytesCut(t, sealedSecret, 1)},
		{"the whole tag cut off", hexKey, withLastBytesCut(t, sealedSecret, 16)},
		// 4 bytes: shorter than the 12-byte nonce.
		{"shorter than a nonce", hexKey, "AAECAw"},
		{"empty", hexKey, ""},
		{"not base64url", hexKey, "not base64!"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cipher := newCipher(t, tc.key)

			plaintext, err := cipher.Decrypt(tc.sealed)

			require.Error(t, err)
			assert.Empty(t, plaintext)
		})
	}
}

func TestSeal_ThenOpen_WithTheSameAdditionalData_ReturnsThePlaintext(t *testing.T) {
	cipher, err := encryption.NewCipherFromKey(keyBytes)
	require.NoError(t, err)
	sealed := cipher.Seal([]byte("plan bytes"), []byte("tenant-a/run-1"))

	plaintext, err := cipher.Open(sealed, []byte("tenant-a/run-1"))

	require.NoError(t, err)
	assert.Equal(t, []byte("plan bytes"), plaintext)
}

// Additional data binds a value to what it was sealed for: under the right
// key it still opens nowhere else, and gives nothing back.
func TestOpen_WithOtherAdditionalData_Fails(t *testing.T) {
	cipher, err := encryption.NewCipherFromKey(keyBytes)
	require.NoError(t, err)
	sealed := cipher.Seal([]byte("plan bytes"), []byte("tenant-a/run-1"))

	plaintext, err := cipher.Open(sealed, []byte("tenant-a/run-2"))

	require.Error(t, err)
	assert.Nil(t, plaintext)
}

// Something shorter than a nonce and a tag was never sealed at all, such as a
// truncated or empty upload, so the error says that, not that it failed to
// authenticate, which reads as tampering or the wrong key. 28 bytes is GCM's
// 12-byte nonce plus its 16-byte tag.
func TestOpen_InputTooShortToHaveBeenSealed_SaysSo(t *testing.T) {
	cipher, err := encryption.NewCipherFromKey(keyBytes)
	require.NoError(t, err)

	for _, size := range []int{0, 27} {
		plaintext, err := cipher.Open(make([]byte, size), nil)

		require.ErrorContains(t, err, "too short")
		assert.Nil(t, plaintext)
	}
}

// A byte key is used as it is, with no encoding to fall back on, so only
// exactly 32 bytes will do.
func TestNewCipherFromKey_RejectsKeysThatAreNot32Bytes(t *testing.T) {
	cases := map[string][]byte{
		"empty": nil,
		// A valid AES-128 key, which must not slip through as a weaker cipher.
		"16 bytes": keyBytes[:16],
		"33 bytes": append(append([]byte{}, keyBytes...), 0x20),
	}
	for name, key := range cases {
		t.Run(name, func(t *testing.T) {
			cipher, err := encryption.NewCipherFromKey(key)

			require.ErrorIs(t, err, encryption.ErrInvalidKey)
			assert.Nil(t, cipher)
		})
	}
}

func TestDecodeKey_AcceptsEachSupportedEncoding(t *testing.T) {
	cases := []struct {
		name string
		key  string
		want []byte
	}{
		{"hex", hexKey, keyBytes},
		{"unpadded base64", base64Key, keyBytes},
		{"padded base64", paddedBase64Key, keyBytes},
		{"raw 32 characters", rawKey, []byte("openplan-test-key-32-bytes-long!")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := encryption.DecodeKey(tc.key)

			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

// 32 hex characters decode to only 16 bytes, so the string falls through to
// the raw form and its 32 characters are the key.
func TestDecodeKey_32HexCharacters_AreTakenAsARawKey(t *testing.T) {
	got, err := encryption.DecodeKey("000102030405060708090a0b0c0d0e0f")

	require.NoError(t, err)
	assert.Equal(t, []byte("000102030405060708090a0b0c0d0e0f"), got)
}

// AES-256 needs exactly 32 bytes; anything else must be refused rather than
// padded, truncated or silently used as a weaker AES key size.
func TestDecodeKey_RejectsKeysThatAreNot32Bytes(t *testing.T) {
	cases := []struct {
		name string
		key  string
	}{
		{"empty", ""},
		{"31 raw characters", "openplan-test-key-32-bytes-long"},
		{"33 raw characters", "openplan-test-key-32-bytes-long!!"},
		// hexKey without its last byte: 62 characters, 31 bytes.
		{"31 bytes of hex", "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e"},
		// hexKey plus 0x20: 66 characters, 33 bytes.
		{"33 bytes of hex", "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f20"},
		// Bytes 0x00-0x0f: a valid AES-128 key, which must not slip through
		// as a weaker cipher.
		{"16 bytes of base64", "AAECAwQFBgcICQoLDA0ODw"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := encryption.DecodeKey(tc.key)

			require.ErrorIs(t, err, encryption.ErrInvalidKey)
			assert.Nil(t, got)
		})
	}
}

func TestNewCipher_WithAnInvalidKey_ReturnsErrInvalidKey(t *testing.T) {
	cipher, err := encryption.NewCipher("too-short")

	require.ErrorIs(t, err, encryption.ErrInvalidKey)
	assert.Nil(t, cipher)
}
