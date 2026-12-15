package activities_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/activities"
	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/config"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/planbundle"
	"github.com/vishu42/openplan/internal/runseal"
	"github.com/vishu42/openplan/internal/sandbox"
)

const (
	tenant domain.TenantID      = "tenant-1"
	run    domain.TemplateRunID = "run-1"
)

// controlStore is the control plane's database as the control activities see
// it: what it holds is set directly, and what they write is kept for the test
// to read back.
type controlStore struct {
	// CredentialDecryptor opens Ciphertext; tests that seal credentials set it
	// to apptest's cipher.
	activities.CredentialDecryptor
	credentials []domain.Credential
	// stackConnection and templateConnection are what the store's run read
	// returns; the real store returns connected ones only.
	stackConnection, templateConnection *domain.AWSConnection
	// connectionsErr, when set, fails the connections read, as a lost
	// database does.
	connectionsErr error
	planKeys       map[string][]byte
	// finishedPlans holds every plan FinishTemplatePlan recorded, with the
	// changes it was handed.
	finishedPlans []finishedPlan
	// finishErr, when set, fails FinishTemplatePlan and
	// RecordAutoApprovedPlan, as a lost database does.
	finishErr error
	// autoApprovedPlans holds every plan RecordAutoApprovedPlan recorded,
	// with the changes it was handed.
	autoApprovedPlans []recordedAutoApprovedPlan
	logs              []domain.TemplateRunLog
}

type finishedPlan struct {
	input   domain.FinishPlanActivityInput
	changes *domain.PlanChanges
}

type recordedAutoApprovedPlan struct {
	input   domain.RecordAutoApprovedPlanActivityInput
	changes *domain.PlanChanges
}

func newControlStore() *controlStore {
	return &controlStore{planKeys: map[string][]byte{}}
}

// GetStackTemplate is the one install the credentials tests arrange,
// stack-template-1 in stack-1; any other is not found.
func (*controlStore) GetStackTemplate(_ context.Context, tenantID domain.TenantID, id domain.StackTemplateID) (domain.StackTemplate, error) {
	if id != stackTemplate {
		return domain.StackTemplate{}, app.ErrNotFound
	}
	return domain.StackTemplate{ID: id, TenantID: tenantID, StackID: "stack-1"}, nil
}

func (*controlStore) RecordTemplateRunStatus(context.Context, domain.TemplateRunStatusActivityInput) error {
	return nil
}

func (*controlStore) RecordTemplateRunStep(context.Context, domain.TemplateRunStepActivityInput) error {
	return nil
}

func (*controlStore) RecordTemplateRunEvent(context.Context, domain.TemplateRunEventActivityInput) error {
	return nil
}

func (s *controlStore) RecordTemplateRunLog(_ context.Context, log domain.TemplateRunLog) error {
	s.logs = append(s.logs, log)
	return nil
}

func (s *controlStore) ListCredentialsForStackTemplate(context.Context, domain.TenantID, domain.StackTemplateID) ([]domain.Credential, error) {
	return s.credentials, nil
}

func (s *controlStore) ConnectedAWSConnectionsForStackTemplate(context.Context, domain.TenantID, domain.StackTemplateID) (stack, template *domain.AWSConnection, err error) {
	return s.stackConnection, s.templateConnection, s.connectionsErr
}

func (s *controlStore) CreatePlanKey(_ context.Context, tenantID domain.TenantID, runID domain.TemplateRunID) ([]byte, error) {
	id := domain.RunKeyID(tenantID, runID)
	if key, ok := s.planKeys[id]; ok {
		return key, nil
	}
	key, err := planbundle.NewKey()
	if err != nil {
		return nil, err
	}
	s.planKeys[id] = key
	return key, nil
}

func (s *controlStore) PlanKey(_ context.Context, tenantID domain.TenantID, runID domain.TemplateRunID) ([]byte, error) {
	key, ok := s.planKeys[domain.RunKeyID(tenantID, runID)]
	if !ok {
		return nil, errors.New("run has no plan key")
	}
	return key, nil
}

// FinishTemplatePlan records the plan. The outcome is the real store's
// decision, from the run's operation and state, so no test reads this one.
func (s *controlStore) FinishTemplatePlan(_ context.Context, input domain.FinishPlanActivityInput, changes *domain.PlanChanges) (domain.PlanOutcome, error) {
	if s.finishErr != nil {
		return "", s.finishErr
	}
	s.finishedPlans = append(s.finishedPlans, finishedPlan{input: input, changes: changes})
	return domain.PlanOutcomeWaiting, nil
}

func (s *controlStore) RecordAutoApprovedPlan(_ context.Context, input domain.RecordAutoApprovedPlanActivityInput, changes *domain.PlanChanges) error {
	if s.finishErr != nil {
		return s.finishErr
	}
	s.autoApprovedPlans = append(s.autoApprovedPlans, recordedAutoApprovedPlan{input: input, changes: changes})
	return nil
}

func (*controlStore) BeginTemplateApply(context.Context, domain.TenantID, domain.TemplateRunID, bool, string) (bool, error) {
	return true, nil
}

// bodiesSandbox runs each job's body in this process, as the executor's
// sandbox runs it in its own: the request and the result cross as JSON, so
// nothing reaches a body that the real boundary would not carry. Terraform,
// when set, stands in for the run-terraform body, which would run tofu: it
// gets the request as that body would decode it.
type bodiesSandbox struct {
	handlers  map[string]sandbox.Handler
	terraform func(request terraformRequest, output io.Writer) (json.RawMessage, error)
}

// terraformRequest is the part of the run-terraform body's request the tests
// read, decoded by field name as the body decodes it.
type terraformRequest struct {
	Environment   map[string]string
	IdentityToken *domain.IdentityToken
}

func newBodiesSandbox() *bodiesSandbox {
	return &bodiesSandbox{handlers: activities.NewBodies().Handlers()}
}

func (s *bodiesSandbox) Run(ctx context.Context, job sandbox.Job, output io.Writer) (json.RawMessage, error) {
	request, err := json.Marshal(job.Request)
	if err != nil {
		return nil, err
	}
	if job.Activity == "run-terraform" && s.terraform != nil {
		var decoded terraformRequest
		if err := json.Unmarshal(request, &decoded); err != nil {
			return nil, err
		}
		return s.terraform(decoded, output)
	}
	handler, ok := s.handlers[job.Activity]
	if !ok {
		return nil, errors.New("no body " + job.Activity)
	}
	result, err := handler(ctx, request, output)
	if err != nil {
		return nil, err
	}
	return json.Marshal(result)
}

// artifactStore is a filesystem artifact store of the test's own.
func artifactStore(t *testing.T) config.ArtifactStoreConfig {
	t.Helper()
	return config.ArtifactStoreConfig{Kind: config.ArtifactStoreFilesystem, FilesystemRoot: filepath.Join(t.TempDir(), "artifacts")}
}

// newExecutor is one executor process: its own run root and key ring,
// sharing store with every other executor and the control plane.
func newExecutor(t *testing.T, runner sandbox.Runner, store config.ArtifactStoreConfig) *activities.TemplateRunActivities {
	t.Helper()
	plans, err := activities.OpenPlanStore(store)
	require.NoError(t, err)
	return activities.NewTemplateRunActivities(runner, sandbox.Workspaces{Root: t.TempDir()}, store, plans, runseal.NewKeyRing())
}

// prepareRun lays out runID's workspace on executor and returns it.
func prepareRun(t *testing.T, executor *activities.TemplateRunActivities, runID domain.TemplateRunID) domain.PrepareWorkspaceActivityOutput {
	t.Helper()
	prepared, err := executor.PrepareWorkspace(context.Background(), domain.PrepareWorkspaceActivityInput{TenantID: tenant, RunID: runID})
	require.NoError(t, err)
	return prepared
}
