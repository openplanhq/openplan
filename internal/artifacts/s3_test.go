package artifacts_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/artifacts"
	"github.com/vishu42/openplan/internal/config"
)

// s3Received is what the fake S3 endpoint was sent.
type s3Received struct {
	Method string
	Path   string
	Body   string
}

// s3StoreAnswering returns an S3 store, path-style, whose endpoint answers
// every request with status and body. S3 is a boundary we do not own; this
// covers how the store reads S3's statuses, not its SigV4 signature, which
// would need the store's clock to be injectable.
func s3StoreAnswering(t *testing.T, status int, body string) (*artifacts.S3Store, *[]s3Received) {
	t.Helper()
	var received []s3Received
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		content, err := io.ReadAll(request.Body)
		assert.NoError(t, err)
		received = append(received, s3Received{Method: request.Method, Path: request.URL.Path, Body: string(content)})
		writer.WriteHeader(status)
		_, _ = io.WriteString(writer, body)
	}))
	t.Cleanup(server.Close)
	store, err := artifacts.NewS3Store(config.S3Config{
		Bucket:          "openplan-artifacts",
		Region:          "eu-west-1",
		Endpoint:        server.URL,
		AccessKeyID:     config.NewSecret("AKIAEXAMPLE"),
		SecretAccessKey: config.NewSecret("secret-example"),
		ForcePathStyle:  true,
	})
	require.NoError(t, err)
	return store, &received
}

func TestS3PutPlanSendsThePlanToItsKeyInTheBucket(t *testing.T) {
	store, received := s3StoreAnswering(t, http.StatusOK, "")

	err := artifacts.NewPlanStore(store).PutPlan(context.Background(), "tenant-1", "run-1", []byte("sealed plan"))

	require.NoError(t, err)
	assert.Equal(t, []s3Received{{
		Method: http.MethodPut,
		Path:   "/openplan-artifacts/tenants/tenant-1/runs/run-1/plan/tfplan.bundle.enc",
		Body:   "sealed plan",
	}}, *received)
}

func TestS3PutRefusedByS3IsAnError(t *testing.T) {
	// A refused saved-plan upload must not report success, or the apply
	// finds no plan.
	store, _ := s3StoreAnswering(t, http.StatusForbidden, "<Error><Code>AccessDenied</Code></Error>")

	err := store.PutObject(context.Background(), logObjectKey, "text/plain", strings.NewReader("output"))

	assert.EqualError(t, err, "put s3 object: status 403")
}

func TestS3GetReturnsTheObject(t *testing.T) {
	store, received := s3StoreAnswering(t, http.StatusOK, "Plan: 1 to add.")

	content, err := store.GetObject(context.Background(), logObjectKey)

	require.NoError(t, err)
	assert.Equal(t, "Plan: 1 to add.", string(content))
	assert.Equal(t, "/openplan-artifacts/"+logObjectKey, (*received)[0].Path)
}

func TestS3GetOfAMissingObjectIsNotExist(t *testing.T) {
	// The log reader and FinishPlan both branch on os.ErrNotExist.
	store, _ := s3StoreAnswering(t, http.StatusNotFound, "<Error><Code>NoSuchKey</Code></Error>")

	_, err := store.GetObject(context.Background(), logObjectKey)

	assert.ErrorIs(t, err, os.ErrNotExist)
}

func TestS3DeleteOfAMissingObjectSucceeds(t *testing.T) {
	store, _ := s3StoreAnswering(t, http.StatusNotFound, "")

	err := store.DeleteObject(context.Background(), logObjectKey)

	assert.NoError(t, err)
}
