package planbundle_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/hex"
	"testing"
	"testing/cryptotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/encryption"
	"github.com/vishu42/openplan/internal/planbundle"
)

// The names the bundle contract is about, spelled out rather than taken from
// the package, so a renamed constant shows up here as a failing test.
const (
	planFile = "tfplan"
	lockFile = ".terraform.lock.hcl"
)

// runContext is what the activities bind a sealed bundle to:
// domain.RunKeyID, "<tenant>/<run>".
const (
	runContext   = "tenant-a/run-1"
	otherContext = "tenant-a/run-2"
)

// oversize is one byte past the 512 MiB per-file bound (512 << 20 = 536870912).
const oversize = 512<<20 + 1

var (
	planContent = []byte("saved plan bytes")
	lockContent = []byte(`provider "registry.opentofu.org/hashicorp/null" {}`)
)

// sealedBeforeTheMove is planContent sealed for runContext under key(1) by the
// Seal that did its own AES-GCM, before it went through internal/encryption,
// with cryptotest.SetGlobalRandom(t, 1) fixing its nonce. Python's
// cryptography agrees: the first 12 bytes are the nonce, and the rest is
// AESGCM(key(1)).encrypt(nonce, planContent, runContext). 12 nonce + 16 plan
// + 16 tag = 44 bytes.
const sealedBeforeTheMove = "6ae6783f4fbde91b6eb88b73292fa87b479ae0e271227f6ceea1ce10015bbbdba2bc7baefbb52062ffb37655"

// key returns a fixed 32-byte AES-256 key filled with b, so two keys built
// from different bytes are different keys.
func key(b byte) []byte {
	return bytes.Repeat([]byte{b}, 32)
}

// flipped returns a copy of sealed with the low bit of its byte at index
// flipped.
func flipped(sealed []byte, index int) []byte {
	tampered := bytes.Clone(sealed)
	tampered[index] ^= 0x01
	return tampered
}

// entry is one tar entry a hand-built bundle carries.
type entry struct {
	name     string
	typeflag byte
	content  []byte
}

func file(name string, content []byte) entry {
	return entry{name: name, typeflag: tar.TypeReg, content: content}
}

// endOfArchive is tar's end marker: two zero 512-byte blocks.
var endOfArchive = make([]byte, 1024)

// gzipTar builds a bundle by hand, so Unpack can be fed archives Pack would
// never produce.
func gzipTar(t *testing.T, entries ...entry) []byte {
	t.Helper()
	return gzipped(t, append(tarEntries(t, entries...), endOfArchive...))
}

// tarEntries writes entries with no end marker, so a test can append raw
// blocks after them that the reader will still reach.
func tarEntries(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var buffer bytes.Buffer
	archive := tar.NewWriter(&buffer)
	for _, e := range entries {
		header := &tar.Header{Name: e.name, Typeflag: e.typeflag, Mode: 0o600, Size: int64(len(e.content))}
		if e.typeflag == tar.TypeSymlink {
			header.Linkname = "/etc/passwd"
		}
		require.NoError(t, archive.WriteHeader(header))
		_, err := archive.Write(e.content)
		require.NoError(t, err)
	}
	require.NoError(t, archive.Flush())
	return buffer.Bytes()
}

// gzipHeaderOnly builds a bundle whose single entry declares size bytes but
// carries none, the way a hostile bundle would claim a huge file without the
// test having to allocate it. tar.Writer writes the header block as soon as
// WriteHeader is called, so the buffer holds it without Close.
func gzipHeaderOnly(t *testing.T, name string, size int64) []byte {
	t.Helper()
	var tarball bytes.Buffer
	require.NoError(t, tar.NewWriter(&tarball).WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o600, Size: size}))
	return gzipped(t, tarball.Bytes())
}

func gzipped(t *testing.T, raw []byte) []byte {
	t.Helper()
	var buffer bytes.Buffer
	gz := gzip.NewWriter(&buffer)
	_, err := gz.Write(raw)
	require.NoError(t, err)
	require.NoError(t, gz.Close())
	return buffer.Bytes()
}

// Order is not part of the contract: sandbox.ReadFiles, the one caller,
// reads each name on its own.
func TestFilesAreThePlanAndTheLockFile(t *testing.T) {
	assert.ElementsMatch(t, []string{planFile, lockFile}, planbundle.Files)
}

func TestNewKeyIsAnAES256Key(t *testing.T) {
	k, err := planbundle.NewKey()

	require.NoError(t, err)
	assert.Len(t, k, 32) // AES-256: 256 bits / 8
}

func TestNewKeyIsFreshEachCall(t *testing.T) {
	first, err := planbundle.NewKey()
	require.NoError(t, err)

	second, err := planbundle.NewKey()

	require.NoError(t, err)
	assert.NotEqual(t, first, second)
}

func TestPackThenUnpackReturnsThePlanAndLockFileUnchanged(t *testing.T) {
	files := map[string][]byte{planFile: planContent, lockFile: lockContent}
	bundle, err := planbundle.Pack(files)
	require.NoError(t, err)

	got, err := planbundle.Unpack(bundle)

	require.NoError(t, err)
	assert.Equal(t, map[string][]byte{planFile: planContent, lockFile: lockContent}, got)
}

// A module with no providers has no lock file; its plan still travels.
func TestPackThenUnpackWithoutLockFileReturnsOnlyThePlan(t *testing.T) {
	bundle, err := planbundle.Pack(map[string][]byte{planFile: planContent})
	require.NoError(t, err)

	got, err := planbundle.Unpack(bundle)

	require.NoError(t, err)
	assert.Equal(t, map[string][]byte{planFile: planContent}, got)
}

func TestPackThenUnpackKeepsAnEmptyPlanFile(t *testing.T) {
	bundle, err := planbundle.Pack(map[string][]byte{planFile: {}})
	require.NoError(t, err)

	got, err := planbundle.Unpack(bundle)

	require.NoError(t, err)
	assert.Equal(t, map[string][]byte{planFile: {}}, got)
}

func TestPackRefusesFilesWithoutAPlan(t *testing.T) {
	_, err := planbundle.Pack(map[string][]byte{lockFile: lockContent})

	require.ErrorContains(t, err, "no saved plan")
}

// The bundle carries only the plan and the lock file; state, sources and
// anything else in the module directory must never ride along.
func TestPackRefusesAFileThatIsNotPartOfABundle(t *testing.T) {
	cases := map[string]string{
		"state file":           "terraform.tfstate",
		"module source":        "main.tf",
		"path to the plan":     "./tfplan",
		"plan outside the dir": "../tfplan",
	}
	for name, foreign := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := planbundle.Pack(map[string][]byte{planFile: planContent, foreign: []byte("x")})

			require.ErrorContains(t, err, "does not belong in a plan bundle")
		})
	}
}

// A plan that packed but could not unpack would be approved and then fail
// its apply, so Pack enforces Unpack's bound up front. The slice is never
// written to, so the OS backs it with zero pages and the test stays cheap.
func TestPackRefusesAFileLargerThanTheBound(t *testing.T) {
	_, err := planbundle.Pack(map[string][]byte{planFile: make([]byte, oversize)})

	require.ErrorContains(t, err, "larger than a plan bundle carries")
}

func TestUnpackRejectsBytesThatAreNotGzip(t *testing.T) {
	_, err := planbundle.Unpack([]byte("not a bundle"))

	require.ErrorContains(t, err, "open plan bundle")
}

func TestUnpackRejectsATruncatedBundle(t *testing.T) {
	bundle, err := planbundle.Pack(map[string][]byte{planFile: planContent, lockFile: lockContent})
	require.NoError(t, err)

	_, err = planbundle.Unpack(bundle[:len(bundle)/2])

	require.Error(t, err)
}

// Every hostile entry sits beside a valid plan, so the rejection can only
// come from the entry itself and not from a missing plan.
func TestUnpackRejectsAnEntryThatIsNotPartOfABundle(t *testing.T) {
	cases := map[string]entry{
		"state file":                file("terraform.tfstate", []byte("{}")),
		"parent directory escape":   file("../../etc/cron.d/evil", []byte("x")),
		"absolute path":             file("/etc/passwd", []byte("x")),
		"plan behind a dot segment": file("./tfplan", planContent),
		"plan in a subdirectory":    file("sub/tfplan", planContent),
		"symlink named as the lock": {name: lockFile, typeflag: tar.TypeSymlink},
		"directory named as lock":   {name: lockFile, typeflag: tar.TypeDir},
	}
	for name, hostile := range cases {
		t.Run(name, func(t *testing.T) {
			bundle := gzipTar(t, file(planFile, planContent), hostile)

			_, err := planbundle.Unpack(bundle)

			require.ErrorContains(t, err, "unexpected entry")
		})
	}
}

// A corrupt header after a valid plan must fail the whole bundle: stopping
// there would hand the apply its plan without the lock file it was made with.
// The block is non-zero, so it is neither an end marker nor a valid header
// (its checksum field is garbage).
func TestUnpackRejectsACorruptHeaderAfterAValidPlan(t *testing.T) {
	corrupt := bytes.Repeat([]byte{'x'}, 512)
	bundle := gzipped(t, append(tarEntries(t, file(planFile, planContent)), corrupt...))

	_, err := planbundle.Unpack(bundle)

	require.ErrorContains(t, err, "read plan bundle")
}

func TestUnpackRejectsAnEntryDeclaredLargerThanTheBound(t *testing.T) {
	bundle := gzipHeaderOnly(t, planFile, oversize)

	_, err := planbundle.Unpack(bundle)

	require.ErrorContains(t, err, "too large")
}

// An entry that declares more bytes than the archive holds is a truncated
// file, not a short plan.
func TestUnpackRejectsAnEntryShorterThanItsHeader(t *testing.T) {
	bundle := gzipHeaderOnly(t, planFile, 1024)

	_, err := planbundle.Unpack(bundle)

	require.ErrorContains(t, err, "from plan bundle")
}

func TestUnpackRejectsABundleWithoutAPlan(t *testing.T) {
	bundle := gzipTar(t, file(lockFile, lockContent))

	_, err := planbundle.Unpack(bundle)

	require.ErrorContains(t, err, "no plan file")
}

func TestUnpackRejectsAnEmptyArchive(t *testing.T) {
	bundle := gzipTar(t)

	_, err := planbundle.Unpack(bundle)

	require.ErrorContains(t, err, "no plan file")
}

func TestSealThenOpenWithTheSameKeyAndContextReturnsTheBundle(t *testing.T) {
	sealed, err := planbundle.Seal(key(1), planContent, runContext)
	require.NoError(t, err)

	got, err := planbundle.Open(key(1), sealed, runContext)

	require.NoError(t, err)
	assert.Equal(t, planContent, got)
}

// A plan approved before an upgrade is applied after it, by the new release.
func TestOpenOpensABundleSealedBeforeTheMove(t *testing.T) {
	sealed, err := hex.DecodeString(sealedBeforeTheMove)
	require.NoError(t, err)

	got, err := planbundle.Open(key(1), sealed, runContext)

	require.NoError(t, err)
	assert.Equal(t, planContent, got)
}

// The format did not move: under the nonce the fixture was sealed with, Seal
// writes it byte for byte. Go does not promise a seed's stream across
// releases, so after a Go upgrade, check the nonce before the format.
func TestSealWritesTheBytesItWroteBeforeTheMove(t *testing.T) {
	cryptotest.SetGlobalRandom(t, 1)

	sealed, err := planbundle.Seal(key(1), planContent, runContext)

	require.NoError(t, err)
	assert.Equal(t, sealedBeforeTheMove, hex.EncodeToString(sealed))
}

// A plan holds variable values in plaintext; none of it may survive sealing.
func TestSealedBundleDoesNotContainThePlaintext(t *testing.T) {
	sealed, err := planbundle.Seal(key(1), planContent, runContext)

	require.NoError(t, err)
	assert.NotContains(t, string(sealed), string(planContent))
}

// The nonce is random, so sealing the same bundle twice never repeats a
// ciphertext (a repeated GCM nonce under one key would leak the plaintext).
func TestSealingTwiceGivesDifferentCiphertexts(t *testing.T) {
	first, err := planbundle.Seal(key(1), planContent, runContext)
	require.NoError(t, err)

	second, err := planbundle.Seal(key(1), planContent, runContext)

	require.NoError(t, err)
	assert.NotEqual(t, first, second)
}

// Whatever Open cannot authenticate it refuses whole, with an error and no
// bytes: an apply must never act on part of a plan, or on another run's.
func TestOpenRejectsABundleItCannotAuthenticate(t *testing.T) {
	sealed, err := hex.DecodeString(sealedBeforeTheMove)
	require.NoError(t, err)
	// sealed's 44 bytes: nonce 0-11, plan 12-27, tag 28-43.
	cases := []struct {
		name    string
		key     []byte
		sealed  []byte
		context string
	}{
		// The run binding: under the right key, a bundle sealed for one run
		// does not open for another.
		{"sealed for another run", key(1), sealed, otherContext},
		{"sealed under another key", key(2), sealed, runContext},
		{"a nonce byte flipped", key(1), flipped(sealed, 0), runContext},
		{"a plan byte flipped", key(1), flipped(sealed, 14), runContext},
		{"a tag byte flipped", key(1), flipped(sealed, 43), runContext},
		{"the tag cut off", key(1), sealed[:28], runContext},
		{"only the nonce left", key(1), sealed[:12], runContext},
		{"shorter than a nonce", key(1), sealed[:11], runContext},
		{"empty", key(1), nil, runContext},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := planbundle.Open(tc.key, tc.sealed, tc.context)

			require.ErrorContains(t, err, "open sealed plan")
			assert.Nil(t, got)
		})
	}
}

func TestSealRejectsAKeyThatIsNotAES256(t *testing.T) {
	cases := map[string][]byte{
		"empty":   nil,
		"AES-128": bytes.Repeat([]byte{1}, 16),
		"33 byte": bytes.Repeat([]byte{1}, 33),
	}
	for name, k := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := planbundle.Seal(k, planContent, runContext)

			require.ErrorIs(t, err, encryption.ErrInvalidKey)
		})
	}
}

func TestOpenRejectsAKeyThatIsNotAES256(t *testing.T) {
	sealed, err := planbundle.Seal(key(1), planContent, runContext)
	require.NoError(t, err)

	_, err = planbundle.Open(key(1)[:16], sealed, runContext)

	require.ErrorIs(t, err, encryption.ErrInvalidKey)
}

// The path the activities take: pack and seal on the plan executor, open and
// unpack on the apply executor.
func TestPackSealOpenUnpackCarriesThePlanBetweenExecutors(t *testing.T) {
	bundle, err := planbundle.Pack(map[string][]byte{planFile: planContent, lockFile: lockContent})
	require.NoError(t, err)
	sealed, err := planbundle.Seal(key(1), bundle, runContext)
	require.NoError(t, err)
	opened, err := planbundle.Open(key(1), sealed, runContext)
	require.NoError(t, err)

	got, err := planbundle.Unpack(opened)

	require.NoError(t, err)
	assert.Equal(t, map[string][]byte{planFile: planContent, lockFile: lockContent}, got)
}
