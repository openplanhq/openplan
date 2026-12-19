// Package encryption owns symmetric encryption of values at rest: the AES-GCM
// Cipher, its key decoding, and nothing else. Callers that need a value sealed
// at rest, in the database or the artifact store, go through Cipher rather than
// reaching for crypto/aes themselves.
//
// It deliberately does not own "security helpers" generally -- scrubbing a
// secret out of a run's log is the activities package's redactingWriter, and
// minting an unguessable token is authentication.NewRandomToken.
package encryption
