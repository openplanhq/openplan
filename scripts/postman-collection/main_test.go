package main

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The collection is a copy of the spec, so a spec that changed without it
// fails here.
func TestTheCommittedCollectionIsTheSpecs(t *testing.T) {
	spec, err := os.ReadFile("../../docs/openapi.yaml")
	require.NoError(t, err)
	want, err := generate(spec)
	require.NoError(t, err)

	const committed = "../../postman"
	got := map[string][]byte{}
	for _, owned := range ownedPaths {
		require.NoError(t, filepath.WalkDir(filepath.Join(committed, owned), func(path string, entry os.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			name, err := filepath.Rel(committed, path)
			if err != nil {
				return err
			}
			got[name], err = os.ReadFile(path)
			return err
		}))
	}

	either := maps.Clone(got)
	maps.Copy(either, want)
	for name := range either {
		assert.True(t, bytes.Equal(got[name], want[name]), "%s isn't what the spec gives: run make postman-collection", name)
	}
}
