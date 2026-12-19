package activities_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/activities"
	"github.com/vishu42/openplan/internal/artifacts"
	"github.com/vishu42/openplan/internal/config"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/planbundle"
)

// The files a saved plan carries, spelled out rather than taken from
// planbundle, so a renamed one shows up here as a failing test.
const (
	planFile = "tfplan"
	lockFile = ".terraform.lock.hcl"
)

// savedPlanRun is one phase of a run on one executor: the executor, the
// template's root module inside its workspace, and the plan key sealed to it.
type savedPlanRun struct {
	executor      *activities.TemplateRunActivities
	root          string
	sealedPlanKey []byte
}

// newSavedPlanRun prepares runID on an executor of its own and seals the
// run's plan key to it, as the workflow does before UploadPlan (create) and
// DownloadPlan.
func newSavedPlanRun(t *testing.T, control *activities.ControlActivities, store config.ArtifactStoreConfig, runID domain.TemplateRunID, create bool) savedPlanRun {
	t.Helper()
	executor := newExecutor(t, newBodiesSandbox(), store)
	prepared := prepareRun(t, executor, runID)
	root := filepath.Join(prepared.WorkspacePath, "source")
	require.NoError(t, os.MkdirAll(root, 0o700))
	sealed, err := control.SealPlanKey(context.Background(), domain.SealPlanKeyActivityInput{
		TenantID: tenant, RunID: runID, PublicKey: prepared.PublicKey, Create: create,
	})
	require.NoError(t, err)
	return savedPlanRun{executor: executor, root: root, sealedPlanKey: sealed.SealedPlanKey}
}

func (r savedPlanRun) input(runID domain.TemplateRunID) domain.PlanArtifactActivityInput {
	return domain.PlanArtifactActivityInput{TenantID: tenant, RunID: runID, TerraformPath: r.root, SealedPlanKey: r.sealedPlanKey}
}

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600))
}

func readFile(t *testing.T, dir, name string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(dir, name))
	require.NoError(t, err)
	return string(content)
}

// The plan a reviewer approved is the plan that is applied: it travels from
// the executor that made it, through the store, to the one that applies it,
// which may be another process with another run key.
func TestDownloadPlanRestoresThePlanAndLockFileUploadedByThePlanPhase(t *testing.T) {
	ctx := context.Background()
	store := artifactStore(t)
	control := activities.NewControlActivities(newControlStore(), nil, nil)
	plan := newSavedPlanRun(t, control, store, run, true)
	writeFile(t, plan.root, planFile, "the reviewed plan")
	writeFile(t, plan.root, lockFile, "providers it was made with")
	require.NoError(t, plan.executor.UploadPlan(ctx, plan.input(run)))
	apply := newSavedPlanRun(t, control, store, run, false)
	// init on the apply phase may have written a newer lock file; the plan's
	// own must win, or init installs providers the plan was not made with.
	writeFile(t, apply.root, lockFile, "providers released since")

	err := apply.executor.DownloadPlan(ctx, apply.input(run))

	require.NoError(t, err)
	assert.Equal(t, "the reviewed plan", readFile(t, apply.root, planFile))
	assert.Equal(t, "providers it was made with", readFile(t, apply.root, lockFile))
}

// s3Bucket is an S3 bucket in memory, served over HTTP: S3 is a boundary we
// don't own. It keeps what is put, serves it back, and records each request
// as "METHOD path signed-by", the access key id its signature names.
type s3Bucket struct {
	url      string
	mu       sync.Mutex
	objects  map[string][]byte
	requests []string
}

func newS3Bucket(t *testing.T) *s3Bucket {
	t.Helper()
	bucket := &s3Bucket{objects: map[string][]byte{}}
	server := httptest.NewServer(http.HandlerFunc(bucket.serve))
	t.Cleanup(server.Close)
	bucket.url = server.URL
	return bucket
}

func (b *s3Bucket) serve(writer http.ResponseWriter, request *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	_, credential, _ := strings.Cut(request.Header.Get("Authorization"), "Credential=")
	keyID, _, _ := strings.Cut(credential, "/")
	b.requests = append(b.requests, request.Method+" "+request.URL.Path+" "+keyID)
	switch request.Method {
	case http.MethodPut:
		body, err := io.ReadAll(request.Body)
		if err != nil {
			writer.WriteHeader(http.StatusInternalServerError)
			return
		}
		b.objects[request.URL.Path] = body
	case http.MethodGet:
		body, ok := b.objects[request.URL.Path]
		if !ok {
			writer.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = writer.Write(body)
	}
}

// A storage sandbox gets the artifact store's config, S3 keys and all, as
// JSON in its request, so the keys must survive that crossing. Both are
// needed: the S3 store refuses to open without either, and every request is
// signed with the configured key id.
func TestDownloadPlanRestoresAPlanUploadedThroughS3(t *testing.T) {
	ctx := context.Background()
	bucket := newS3Bucket(t)
	store := config.ArtifactStoreConfig{Kind: config.ArtifactStoreS3, S3: config.S3Config{
		Bucket: "openplan-artifacts", Region: "eu-west-1", Endpoint: bucket.url, ForcePathStyle: true,
		AccessKeyID: config.NewSecret("AKIAEXAMPLE"), SecretAccessKey: config.NewSecret("secret-example"),
	}}
	control := activities.NewControlActivities(newControlStore(), nil, nil)
	plan := newSavedPlanRun(t, control, store, run, true)
	writeFile(t, plan.root, planFile, "the reviewed plan")
	require.NoError(t, plan.executor.UploadPlan(ctx, plan.input(run)))
	apply := newSavedPlanRun(t, control, store, run, false)

	err := apply.executor.DownloadPlan(ctx, apply.input(run))

	require.NoError(t, err)
	assert.Equal(t, "the reviewed plan", readFile(t, apply.root, planFile))
	// The plan's key in the bucket, as artifacts' own S3 tests spell it.
	assert.Equal(t, []string{
		"PUT /openplan-artifacts/tenants/tenant-1/runs/run-1/plan/tfplan.bundle.enc AKIAEXAMPLE",
		"GET /openplan-artifacts/tenants/tenant-1/runs/run-1/plan/tfplan.bundle.enc AKIAEXAMPLE",
	}, bucket.requests)
}

// The store holds the plan sealed with the run's plan key and bound to
// "tenant-1/run-1" (domain.RunKeyID), and nothing that opens without them.
func TestUploadPlanStoresTheSavedPlanSealedToTheRun(t *testing.T) {
	ctx := context.Background()
	store := artifactStore(t)
	db := newControlStore()
	control := activities.NewControlActivities(db, nil, nil)
	plan := newSavedPlanRun(t, control, store, run, true)
	writeFile(t, plan.root, planFile, "the reviewed plan")

	err := plan.executor.UploadPlan(ctx, plan.input(run))

	require.NoError(t, err)
	stored, err := artifacts.NewPlanStore(artifacts.NewFilesystemStore(store.FilesystemRoot)).GetPlan(ctx, tenant, run)
	require.NoError(t, err)
	_, err = planbundle.Unpack(stored)
	require.Error(t, err, "the stored plan unpacks without its key")
	bundle, err := planbundle.Open(db.planKeys["tenant-1/run-1"], stored, "tenant-1/run-1")
	require.NoError(t, err)
	files, err := planbundle.Unpack(bundle)
	require.NoError(t, err)
	assert.Equal(t, map[string][]byte{planFile: []byte("the reviewed plan")}, files)
}

// The sealed bundle is bound to domain.RunKeyID(tenant, run). Whoever can
// move objects in the store must not be able to make one run apply another's
// plan, even when the key that opens it is the right one.
func TestDownloadPlanRefusesAPlanUploadedForAnotherRun(t *testing.T) {
	ctx := context.Background()
	store := artifactStore(t)
	db := newControlStore()
	control := activities.NewControlActivities(db, nil, nil)
	const other domain.TemplateRunID = "run-2"
	plan := newSavedPlanRun(t, control, store, run, true)
	writeFile(t, plan.root, planFile, "run-1's plan")
	require.NoError(t, plan.executor.UploadPlan(ctx, plan.input(run)))
	plans := artifacts.NewPlanStore(artifacts.NewFilesystemStore(store.FilesystemRoot))
	sealed, err := plans.GetPlan(ctx, tenant, run)
	require.NoError(t, err)
	require.NoError(t, plans.PutPlan(ctx, tenant, other, sealed))
	db.planKeys[domain.RunKeyID(tenant, other)] = db.planKeys[domain.RunKeyID(tenant, run)]
	apply := newSavedPlanRun(t, control, store, other, false)

	err = apply.executor.DownloadPlan(ctx, apply.input(other))

	require.ErrorContains(t, err, "open sealed plan")
	assert.NoFileExists(t, filepath.Join(apply.root, planFile))
}

// The path comes from the workflow, and a download writes where it points.
// The run's own directory, the workspace's parent, and its logs/ beside the
// workspace, which no tofu sandbox mounts, are the nearest places it must not.
func TestDownloadPlanRefusesAPathOutsideTheRunsWorkspace(t *testing.T) {
	cases := []struct {
		name string
		// outside is the path, from the workspace's parent.
		outside func(runDir string) string
	}{
		{"the workspace's parent", func(runDir string) string { return runDir }},
		{"the logs directory beside the workspace", func(runDir string) string { return filepath.Join(runDir, "logs") }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			store := artifactStore(t)
			control := activities.NewControlActivities(newControlStore(), nil, nil)
			plan := newSavedPlanRun(t, control, store, run, true)
			writeFile(t, plan.root, planFile, "the reviewed plan")
			require.NoError(t, plan.executor.UploadPlan(ctx, plan.input(run)))
			apply := newSavedPlanRun(t, control, store, run, false)
			outside := tc.outside(filepath.Dir(filepath.Dir(apply.root)))
			input := apply.input(run)
			input.TerraformPath = outside

			err := apply.executor.DownloadPlan(ctx, input)

			require.ErrorContains(t, err, "outside the run's workspace")
			assert.NoFileExists(t, filepath.Join(outside, planFile))
		})
	}
}
