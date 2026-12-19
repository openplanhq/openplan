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
	"github.com/vishu42/openplan/internal/config"
)

func TestNewObjectStoreForFilesystemStoresUnderTheConfiguredRoot(t *testing.T) {
	root := t.TempDir()
	store, err := artifacts.NewObjectStore(config.ArtifactStoreConfig{Kind: config.ArtifactStoreFilesystem, FilesystemRoot: root})
	require.NoError(t, err)

	err = store.PutObject(context.Background(), "tenants/tenant-1/object.txt", "text/plain", strings.NewReader("stored"))

	require.NoError(t, err)
	content, err := os.ReadFile(filepath.Join(root, "tenants", "tenant-1", "object.txt"))
	require.NoError(t, err)
	assert.Equal(t, "stored", string(content))
}

// These check only that the S3 configuration reaches the S3 store; s3_test.go
// covers how that store talks to S3.
func TestNewObjectStoreForS3ReturnsAnS3Store(t *testing.T) {
	store, err := artifacts.NewObjectStore(config.ArtifactStoreConfig{Kind: config.ArtifactStoreS3, S3: config.S3Config{
		Bucket:          "openplan-artifacts",
		Region:          "eu-west-1",
		AccessKeyID:     config.NewSecret("AKIAEXAMPLE"),
		SecretAccessKey: config.NewSecret("secret-example"),
	}})

	require.NoError(t, err)
	assert.IsType(t, &artifacts.S3Store{}, store)
}

func TestNewObjectStoreForS3ReturnsTheS3StoresRefusal(t *testing.T) {
	// Only the secret key is missing: an empty configuration would fail on
	// the bucket instead, so this refusal shows the configuration given is
	// the one checked, and that the check is not swallowed.
	_, err := artifacts.NewObjectStore(config.ArtifactStoreConfig{Kind: config.ArtifactStoreS3, S3: config.S3Config{
		Bucket:      "openplan-artifacts",
		Region:      "eu-west-1",
		AccessKeyID: config.NewSecret("AKIAEXAMPLE"),
	}})

	assert.EqualError(t, err, "s3 access key id and secret access key are required")
}

func TestNewObjectStoreRefusesAnUnknownKind(t *testing.T) {
	store, err := artifacts.NewObjectStore(config.ArtifactStoreConfig{Kind: "gcs", FilesystemRoot: t.TempDir()})

	assert.EqualError(t, err, `unsupported artifact store kind "gcs"`)
	assert.Nil(t, store)
}
