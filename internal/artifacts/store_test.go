package artifacts_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/artifacts"
	"github.com/vishu42/openplan/internal/domain"
)

// logStoreIn returns a LogStore over a filesystem store rooted at a
// directory inside parent, so a test can see a write that escaped the root.
func logStoreIn(parent string) (artifacts.LogStore, string) {
	root := filepath.Join(parent, "store")
	return artifacts.NewLogStore(artifacts.NewFilesystemStore(root)), root
}

func TestPutTemplateRunLogStoresTheLogUnderItsTenantAndRun(t *testing.T) {
	// Recorded rows carry this key and the control plane re-derives it, so
	// the layout is a contract with every log already stored.
	store, root := logStoreIn(t.TempDir())

	_, err := store.PutTemplateRunLog(context.Background(), "tenant-1", "run-1", "plan-1", strings.NewReader("Plan: 1 to add."))

	require.NoError(t, err)
	content, err := os.ReadFile(filepath.Join(root, "tenants", "tenant-1", "runs", "run-1", "logs", "plan-1.log"))
	require.NoError(t, err)
	assert.Equal(t, "Plan: 1 to add.", string(content))
}

func TestPutTemplateRunLogDescribesWhatItStored(t *testing.T) {
	store, _ := logStoreIn(t.TempDir())

	log, err := store.PutTemplateRunLog(context.Background(), "tenant-1", "run-1", "plan-1", strings.NewReader("Plan: 1 to add."))

	require.NoError(t, err)
	assert.Equal(t, domain.TenantID("tenant-1"), log.TenantID)
	assert.Equal(t, domain.TemplateRunID("run-1"), log.RunID)
	assert.Equal(t, "plan-1", log.Name)
	assert.Equal(t, "tenants/tenant-1/runs/run-1/logs/plan-1.log", log.ObjectKey)
	assert.Equal(t, "text/plain; charset=utf-8", log.ContentType)
	// "Plan: 1 to add." is 15 bytes.
	assert.Equal(t, int64(15), log.SizeBytes)
}

func TestPutTemplateRunLogStampsTheUploadInUTC(t *testing.T) {
	// LogStore reads the real clock with no seam to fix it, so the stamp is
	// checked against the call's own window.
	store, _ := logStoreIn(t.TempDir())
	before := time.Now()

	log, err := store.PutTemplateRunLog(context.Background(), "tenant-1", "run-1", "plan-1", strings.NewReader("output"))

	after := time.Now()
	require.NoError(t, err)
	assert.Equal(t, time.UTC, log.UploadedAt.Location())
	assert.WithinRange(t, log.UploadedAt, before, after)
}

func TestReadTemplateRunLogReturnsWhatWasPut(t *testing.T) {
	store, _ := logStoreIn(t.TempDir())
	log, err := store.PutTemplateRunLog(context.Background(), "tenant-1", "run-1", "apply-1", strings.NewReader("Apply complete!\n"))
	require.NoError(t, err)

	content, err := store.ReadTemplateRunLog(context.Background(), log)

	require.NoError(t, err)
	assert.Equal(t, "Apply complete!\n", string(content))
}

func TestPutTemplateRunLogRetriedOverwritesTheFirstUpload(t *testing.T) {
	// A retried activity uploads again under the same key; the later body
	// replaces the earlier rather than sitting beside it.
	store, _ := logStoreIn(t.TempDir())
	_, err := store.PutTemplateRunLog(context.Background(), "tenant-1", "run-1", "plan-1", strings.NewReader("first attempt, cut short"))
	require.NoError(t, err)
	log, err := store.PutTemplateRunLog(context.Background(), "tenant-1", "run-1", "plan-1", strings.NewReader("retry"))
	require.NoError(t, err)

	content, err := store.ReadTemplateRunLog(context.Background(), log)

	require.NoError(t, err)
	assert.Equal(t, "retry", string(content))
}

func TestReadTemplateRunLogOfAMissingObjectIsNotExist(t *testing.T) {
	// The service maps os.ErrNotExist to its not-found error for the API.
	store, _ := logStoreIn(t.TempDir())

	_, err := store.ReadTemplateRunLog(context.Background(), domain.TemplateRunLog{ObjectKey: "tenants/tenant-1/runs/run-1/logs/plan-1.log"})

	assert.ErrorIs(t, err, os.ErrNotExist)
}

func TestPutTemplateRunLogRefusesComponentsThatWouldLeaveTheirPrefix(t *testing.T) {
	// Tenant, run and name arrive from requests. Each must stay one path
	// segment: ".." as a tenant would file the log at runs/<run>/... with no
	// tenant at all, and a slash would reach into another tenant's prefix.
	cases := []struct {
		name   string
		tenant domain.TenantID
		run    domain.TemplateRunID
		log    string
	}{
		{"a parent-directory tenant is refused", "..", "run-1", "plan-1"},
		{"a tenant reaching into another tenant is refused", "tenant-1/runs/run-9/../../../tenant-2", "run-1", "plan-1"},
		{"an empty tenant is refused", "", "run-1", "plan-1"},
		{"a parent-directory run is refused", "tenant-1", "..", "plan-1"},
		{"a run with a slash is refused", "tenant-1", "run-1/logs", "plan-1"},
		{"a blank run is refused", "tenant-1", " ", "plan-1"},
		{"a parent-directory name is refused", "tenant-1", "run-1", ".."},
		{"a current-directory name is refused", "tenant-1", "run-1", "."},
		{"a name climbing out of the run is refused", "tenant-1", "run-1", "../../run-2/logs/plan-1"},
		{"a name with a backslash is refused", "tenant-1", "run-1", `..\plan-1`},
		{"an empty name is refused", "tenant-1", "run-1", ""},
		{"a blank name is refused", "tenant-1", "run-1", " "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parent := t.TempDir()
			store, _ := logStoreIn(parent)

			_, err := store.PutTemplateRunLog(context.Background(), tc.tenant, tc.run, tc.log, strings.NewReader("output"))

			require.Error(t, err)
			written, readErr := os.ReadDir(parent)
			require.NoError(t, readErr)
			assert.Empty(t, written, "a refused log still wrote to disk")
		})
	}
}

func TestReadTemplateRunLogRefusesAKeyOutsideTheStore(t *testing.T) {
	// The object key is read back from a stored row; a corrupted or forged
	// one must not turn the store into a reader of arbitrary files.
	parent := t.TempDir()
	store, root := logStoreIn(parent)
	require.NoError(t, os.MkdirAll(root, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(parent, "outside.txt"), []byte("not a log"), 0o600))
	cases := []struct {
		name string
		key  string
	}{
		{"a key climbing out of the root is refused", "../outside.txt"},
		{"a key climbing out after a prefix is refused", "tenants/../../outside.txt"},
		{"an absolute key is refused", filepath.Join(parent, "outside.txt")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			content, err := store.ReadTemplateRunLog(context.Background(), domain.TemplateRunLog{ObjectKey: tc.key})

			assert.ErrorContains(t, err, "object key must be a safe object key")
			assert.Nil(t, content)
		})
	}
}
