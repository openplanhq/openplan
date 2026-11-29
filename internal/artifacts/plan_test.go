package artifacts_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/artifacts"
)

// sealedPlan stands in for an encrypted plan bundle: arbitrary bytes, NULs
// included, that must come back unchanged.
var sealedPlan = []byte{0x00, 0x01, 0xfe, 0xff, 'p', 'l', 'a', 'n', 0x00}

func TestGetPlanReturnsExactlyThePlanPut(t *testing.T) {
	store := artifacts.NewPlanStore(artifacts.NewFilesystemStore(t.TempDir()))
	require.NoError(t, store.PutPlan(context.Background(), "tenant-1", "run-1", sealedPlan))

	plan, err := store.GetPlan(context.Background(), "tenant-1", "run-1")

	require.NoError(t, err)
	assert.Equal(t, sealedPlan, plan)
}

func TestPutPlanStoresThePlanBesideTheRunsLogs(t *testing.T) {
	// A saved plan is in flight across deploys and executors: the apply may
	// run on another executor, or a newer build, than the plan.
	root := t.TempDir()
	store := artifacts.NewPlanStore(artifacts.NewFilesystemStore(root))

	err := store.PutPlan(context.Background(), "tenant-1", "run-1", sealedPlan)

	require.NoError(t, err)
	stored, err := os.ReadFile(filepath.Join(root, "tenants", "tenant-1", "runs", "run-1", "plan", "tfplan.bundle.enc"))
	require.NoError(t, err)
	assert.Equal(t, sealedPlan, stored)
}

func TestPutPlanChangesStoresTheChangesBesideThePlan(t *testing.T) {
	// Written by the executor and read by the control plane, possibly from
	// different builds.
	root := t.TempDir()
	store := artifacts.NewPlanChangesStore(artifacts.NewFilesystemStore(root))

	err := store.PutPlanChanges(context.Background(), "tenant-1", "run-1", []byte(`{"changes": []}`))

	require.NoError(t, err)
	stored, err := os.ReadFile(filepath.Join(root, "tenants", "tenant-1", "runs", "run-1", "plan", "changes.json"))
	require.NoError(t, err)
	assert.JSONEq(t, `{"changes": []}`, string(stored))
}

func TestDeletePlanChangesLeavesTheSavedPlan(t *testing.T) {
	// The control plane deletes the changes once recorded; the plan must
	// survive until the apply downloads it.
	objects := artifacts.NewFilesystemStore(t.TempDir())
	plans := artifacts.NewPlanStore(objects)
	changes := artifacts.NewPlanChangesStore(objects)
	require.NoError(t, plans.PutPlan(context.Background(), "tenant-1", "run-1", sealedPlan))
	require.NoError(t, changes.PutPlanChanges(context.Background(), "tenant-1", "run-1", []byte(`{"changes": []}`)))

	err := changes.DeletePlanChanges(context.Background(), "tenant-1", "run-1")

	require.NoError(t, err)
	plan, err := plans.GetPlan(context.Background(), "tenant-1", "run-1")
	require.NoError(t, err)
	assert.Equal(t, sealedPlan, plan)
}

func TestGetPlanChangesForARunWithNoUploadIsNotExist(t *testing.T) {
	// FinishPlan reads "no upload" as no changes list, not as a store failure
	// to retry; it tells the two apart by os.ErrNotExist.
	store := artifacts.NewPlanChangesStore(artifacts.NewFilesystemStore(t.TempDir()))

	_, err := store.GetPlanChanges(context.Background(), "tenant-1", "run-1")

	assert.ErrorIs(t, err, os.ErrNotExist)
}

func TestDeletePlanOfAMissingPlanSucceeds(t *testing.T) {
	// A retried cleanup finds the plan already gone.
	store := artifacts.NewPlanStore(artifacts.NewFilesystemStore(t.TempDir()))

	err := store.DeletePlan(context.Background(), "tenant-1", "run-1")

	assert.NoError(t, err)
}

func TestDeletePlanLeavesAnotherRunsPlan(t *testing.T) {
	store := artifacts.NewPlanStore(artifacts.NewFilesystemStore(t.TempDir()))
	require.NoError(t, store.PutPlan(context.Background(), "tenant-1", "run-1", []byte("run one")))
	require.NoError(t, store.PutPlan(context.Background(), "tenant-1", "run-2", []byte("run two")))

	err := store.DeletePlan(context.Background(), "tenant-1", "run-1")

	require.NoError(t, err)
	plan, err := store.GetPlan(context.Background(), "tenant-1", "run-2")
	require.NoError(t, err)
	assert.Equal(t, "run two", string(plan))
}
