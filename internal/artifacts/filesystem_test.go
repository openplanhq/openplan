package artifacts_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/artifacts"
)

const logObjectKey = "tenants/tenant-1/runs/run-1/logs/plan-1.log"

func TestFilesystemStoreRefusesKeysThatAreNotPlainSegments(t *testing.T) {
	// ".." as a whole key resolves to the root's parent, and a blank segment
	// is no name at all; each segment of a key must be a real one. Deleting
	// ".." would remove the directory holding the store.
	cases := []struct {
		name string
		op   func(artifacts.FilesystemStore, string) error
		key  string
	}{
		{"getting the parent directory is refused", getObject, ".."},
		{"deleting the parent directory is refused", deleteObject, ".."},
		{"getting a key with a blank segment is refused", getObject, "a/ /b"},
		{"deleting a key with a blank segment is refused", deleteObject, "a/ /b"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parent := t.TempDir()
			store := artifacts.NewFilesystemStore(filepath.Join(parent, "store"))

			err := tc.op(store, tc.key)

			assert.EqualError(t, err, "object key must be a safe object key")
			assert.DirExists(t, parent)
		})
	}
}

func getObject(store artifacts.FilesystemStore, key string) error {
	_, err := store.GetObject(context.Background(), key)
	return err
}

func deleteObject(store artifacts.FilesystemStore, key string) error {
	return store.DeleteObject(context.Background(), key)
}

func TestFilesystemStoreWithNoRootRefusesToResolveKeys(t *testing.T) {
	// An unset root would otherwise resolve keys against the process's
	// working directory.
	store := artifacts.NewFilesystemStore("  ")

	_, err := store.GetObject(context.Background(), logObjectKey)

	assert.EqualError(t, err, "artifact store root is required")
}

func TestFilesystemStoreWritesObjectsGroupReadWritable(t *testing.T) {
	// The api and the executor run as different users and reach each other's
	// objects only through the shared group. This checks the modes the store
	// sets; that a second uid can then use them needs a two-user guard test.
	root := filepath.Join(t.TempDir(), "store")
	store := artifacts.NewFilesystemStore(root)

	err := store.PutObject(context.Background(), logObjectKey, "text/plain", strings.NewReader("output"))

	require.NoError(t, err)
	info, err := os.Stat(filepath.Join(root, "tenants", "tenant-1", "runs", "run-1", "logs", "plan-1.log"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o660), info.Mode())
}

func TestFilesystemStoreCreatesSetgidGroupWritableDirectories(t *testing.T) {
	// setgid makes files created inside inherit the shared group, and group
	// write lets the other service add beside them; the umask would strip it.
	cases := []struct {
		name string
		dir  string
	}{
		{"the root is shared", "."},
		{"the tenants directory is shared", "tenants"},
		{"a tenant's directory is shared", "tenants/tenant-1"},
		{"a tenant's runs directory is shared", "tenants/tenant-1/runs"},
		{"a run's directory is shared", "tenants/tenant-1/runs/run-1"},
		{"a run's logs directory is shared", "tenants/tenant-1/runs/run-1/logs"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "store")
			store := artifacts.NewFilesystemStore(root)

			err := store.PutObject(context.Background(), logObjectKey, "text/plain", strings.NewReader("output"))

			require.NoError(t, err)
			info, err := os.Stat(filepath.Join(root, filepath.FromSlash(tc.dir)))
			require.NoError(t, err)
			assert.Equal(t, os.ModeDir|os.ModeSetgid|0o770, info.Mode())
		})
	}
}
