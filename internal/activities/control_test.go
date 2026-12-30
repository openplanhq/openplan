package activities_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/activities"
	"github.com/vishu42/openplan/internal/app/apptest"
	"github.com/vishu42/openplan/internal/artifacts"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/runseal"
)

// FinishPlan: what a finished plan's changes are recorded as. The changes
// come from the sandbox that ran the template, so anything untrustworthy is
// recorded as unavailable (nil) instead of failing a plan whose log still has
// every change; only an unreachable store is an error, for Temporal to retry.

var finishedWithChanges = domain.FinishPlanActivityInput{TenantID: tenant, RunID: run, HasChanges: true}

// uploadedChanges is the store the executor uploads a plan's changes to,
// holding body for the run, as UploadLog leaves it.
func uploadedChanges(t *testing.T, body string) artifacts.PlanChangesStore {
	t.Helper()
	store := artifacts.NewPlanChangesStore(artifacts.NewFilesystemStore(filepath.Join(t.TempDir(), "artifacts")))
	require.NoError(t, store.PutPlanChanges(context.Background(), tenant, run, []byte(body)))
	return store
}

// @openspec ui/run#the-order-of-the-changes
func TestFinishPlanRecordsUploadedChangesInReadingOrder(t *testing.T) {
	db := newControlStore()
	// Uploaded create first; reading order puts removals before creates.
	changes := uploadedChanges(t, `{"changes":[
		{"address":"aws_s3_bucket.logs","action":"create"},
		{"address":"aws_iam_role.old","action":"destroy"}
	],"total":2}`)
	control := activities.NewControlActivities(db, nil, nil).WithPlanChanges(changes)

	_, err := control.FinishPlan(context.Background(), finishedWithChanges)

	require.NoError(t, err)
	require.Len(t, db.finishedPlans, 1)
	assert.Equal(t, &domain.PlanChanges{Total: 2, Changes: []domain.PlanResourceChange{
		{Address: "aws_iam_role.old", Action: domain.PlanChangeDestroy},
		{Address: "aws_s3_bucket.logs", Action: domain.PlanChangeCreate},
	}}, db.finishedPlans[0].changes)
}

func TestFinishPlanDeletesTheUploadOnceItsChangesAreRecorded(t *testing.T) {
	changes := uploadedChanges(t, `{"changes":[{"address":"aws_s3_bucket.logs","action":"create"}],"total":1}`)
	control := activities.NewControlActivities(newControlStore(), nil, nil).WithPlanChanges(changes)

	_, err := control.FinishPlan(context.Background(), finishedWithChanges)

	require.NoError(t, err)
	_, err = changes.GetPlanChanges(context.Background(), tenant, run)
	assert.ErrorIs(t, err, os.ErrNotExist)
}

// paddedChanges is a valid one-change body padded with JSON whitespace to one
// byte over twice domain.MaxPlanChangesBytes (2 * 768 KiB), so the size check
// alone can refuse it.
func paddedChanges() string {
	body := `{"changes":[{"address":"aws_s3_bucket.logs","action":"create"}],"total":1}`
	return body + strings.Repeat(" ", 2*domain.MaxPlanChangesBytes+1-len(body))
}

func TestFinishPlanRecordsChangesItCannotTrustAsUnavailable(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"total below the changes listed fails validation", `{"changes":[{"address":"aws_s3_bucket.logs","action":"create"}],"total":0}`},
		{"a change without an action fails validation", `{"changes":[{"address":"aws_s3_bucket.logs"}],"total":1}`},
		{"a body that is not JSON", `not json`},
		{"a body over twice the parser's budget", paddedChanges()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := newControlStore()
			control := activities.NewControlActivities(db, nil, nil).WithPlanChanges(uploadedChanges(t, tc.body))

			_, err := control.FinishPlan(context.Background(), finishedWithChanges)

			require.NoError(t, err)
			require.Len(t, db.finishedPlans, 1)
			assert.Nil(t, db.finishedPlans[0].changes)
		})
	}
}

// An executor that failed to upload its changes still uploaded the log
// (UploadLog's upload of them is best effort), so the plan finishes.
// @openspec ui/run#changes-openplan-cant-list
func TestFinishPlanRecordsMissingChangesAsUnavailable(t *testing.T) {
	db := newControlStore()
	empty := artifacts.NewPlanChangesStore(artifacts.NewFilesystemStore(filepath.Join(t.TempDir(), "artifacts")))
	control := activities.NewControlActivities(db, nil, nil).WithPlanChanges(empty)

	_, err := control.FinishPlan(context.Background(), finishedWithChanges)

	require.NoError(t, err)
	require.Len(t, db.finishedPlans, 1)
	assert.Nil(t, db.finishedPlans[0].changes)
}

func TestFinishPlanRecordsNoChangesForAPlanWithoutChanges(t *testing.T) {
	db := newControlStore()
	changes := uploadedChanges(t, `{"changes":[{"address":"aws_s3_bucket.logs","action":"create"}],"total":1}`)
	control := activities.NewControlActivities(db, nil, nil).WithPlanChanges(changes)

	_, err := control.FinishPlan(context.Background(), domain.FinishPlanActivityInput{TenantID: tenant, RunID: run})

	require.NoError(t, err)
	require.Len(t, db.finishedPlans, 1)
	assert.Nil(t, db.finishedPlans[0].changes)
}

// The upload goes only once Postgres holds the list: deleted before a record
// that then failed, the retry would find none and record the plan's changes
// as unavailable for good.
func TestFinishPlanKeepsTheUploadWhenRecordingThePlanFails(t *testing.T) {
	db := newControlStore()
	db.finishErr = errors.New("connection reset by peer")
	changes := uploadedChanges(t, `{"changes":[{"address":"aws_s3_bucket.logs","action":"create"}],"total":1}`)
	control := activities.NewControlActivities(db, nil, nil).WithPlanChanges(changes)

	_, err := control.FinishPlan(context.Background(), finishedWithChanges)

	require.ErrorContains(t, err, "connection reset by peer")
	body, err := changes.GetPlanChanges(context.Background(), tenant, run)
	require.NoError(t, err)
	assert.JSONEq(t, `{"changes":[{"address":"aws_s3_bucket.logs","action":"create"}],"total":1}`, string(body))
}

// unreachableChanges is a store that cannot be reached.
type unreachableChanges struct{}

func (unreachableChanges) GetPlanChanges(context.Context, domain.TenantID, domain.TemplateRunID) ([]byte, error) {
	return nil, errors.New("dial tcp: connection refused")
}

func (unreachableChanges) DeletePlanChanges(context.Context, domain.TenantID, domain.TemplateRunID) error {
	return errors.New("dial tcp: connection refused")
}

// Recording the plan without its changes would lose them for good, while a
// retry may find the store back.
func TestFinishPlanFailsWithoutRecordingWhenTheChangesStoreIsUnreachable(t *testing.T) {
	db := newControlStore()
	control := activities.NewControlActivities(db, nil, nil).WithPlanChanges(unreachableChanges{})

	_, err := control.FinishPlan(context.Background(), finishedWithChanges)

	require.ErrorContains(t, err, "connection refused")
	assert.Empty(t, db.finishedPlans)
}

// RecordAutoApprovedPlan: an auto-approved apply's plan, recorded between
// the plan and the apply of it, has its changes read as FinishPlan reads a
// plan's.

var autoApprovedPlan = domain.RecordAutoApprovedPlanActivityInput{TenantID: tenant, RunID: run, Summary: domain.PlanSummary{Add: 1, Destroy: 1}}

func TestRecordAutoApprovedPlanRecordsItsCountsAndUploadedChangesInReadingOrder(t *testing.T) {
	db := newControlStore()
	// Uploaded create first; reading order puts removals before creates.
	changes := uploadedChanges(t, `{"changes":[
		{"address":"aws_s3_bucket.logs","action":"create"},
		{"address":"aws_iam_role.old","action":"destroy"}
	],"total":2}`)
	control := activities.NewControlActivities(db, nil, nil).WithPlanChanges(changes)

	err := control.RecordAutoApprovedPlan(context.Background(), autoApprovedPlan)

	require.NoError(t, err)
	require.Len(t, db.autoApprovedPlans, 1)
	assert.Equal(t, autoApprovedPlan, db.autoApprovedPlans[0].input)
	assert.Equal(t, &domain.PlanChanges{Total: 2, Changes: []domain.PlanResourceChange{
		{Address: "aws_iam_role.old", Action: domain.PlanChangeDestroy},
		{Address: "aws_s3_bucket.logs", Action: domain.PlanChangeCreate},
	}}, db.autoApprovedPlans[0].changes)
}

func TestRecordAutoApprovedPlanDeletesTheUploadOnceItsChangesAreRecorded(t *testing.T) {
	changes := uploadedChanges(t, `{"changes":[{"address":"aws_s3_bucket.logs","action":"create"}],"total":1}`)
	control := activities.NewControlActivities(newControlStore(), nil, nil).WithPlanChanges(changes)

	err := control.RecordAutoApprovedPlan(context.Background(), autoApprovedPlan)

	require.NoError(t, err)
	_, err = changes.GetPlanChanges(context.Background(), tenant, run)
	assert.ErrorIs(t, err, os.ErrNotExist)
}

func TestRecordAutoApprovedPlanRecordsMissingChangesAsUnavailable(t *testing.T) {
	db := newControlStore()
	empty := artifacts.NewPlanChangesStore(artifacts.NewFilesystemStore(filepath.Join(t.TempDir(), "artifacts")))
	control := activities.NewControlActivities(db, nil, nil).WithPlanChanges(empty)

	err := control.RecordAutoApprovedPlan(context.Background(), autoApprovedPlan)

	require.NoError(t, err)
	require.Len(t, db.autoApprovedPlans, 1)
	assert.Nil(t, db.autoApprovedPlans[0].changes)
}

func TestRecordAutoApprovedPlanRecordsChangesItCannotTrustAsUnavailable(t *testing.T) {
	db := newControlStore()
	control := activities.NewControlActivities(db, nil, nil).WithPlanChanges(uploadedChanges(t, `not json`))

	err := control.RecordAutoApprovedPlan(context.Background(), autoApprovedPlan)

	require.NoError(t, err)
	require.Len(t, db.autoApprovedPlans, 1)
	assert.Nil(t, db.autoApprovedPlans[0].changes)
}

// As FinishPlan's: deleted before a record that then failed, the retry would
// find no upload and record the changes as unavailable for good.
func TestRecordAutoApprovedPlanKeepsTheUploadWhenRecordingFails(t *testing.T) {
	db := newControlStore()
	db.finishErr = errors.New("connection reset by peer")
	changes := uploadedChanges(t, `{"changes":[{"address":"aws_s3_bucket.logs","action":"create"}],"total":1}`)
	control := activities.NewControlActivities(db, nil, nil).WithPlanChanges(changes)

	err := control.RecordAutoApprovedPlan(context.Background(), autoApprovedPlan)

	require.ErrorContains(t, err, "connection reset by peer")
	body, err := changes.GetPlanChanges(context.Background(), tenant, run)
	require.NoError(t, err)
	assert.JSONEq(t, `{"changes":[{"address":"aws_s3_bucket.logs","action":"create"}],"total":1}`, string(body))
}

func TestRecordAutoApprovedPlanFailsWithoutRecordingWhenTheChangesStoreIsUnreachable(t *testing.T) {
	db := newControlStore()
	control := activities.NewControlActivities(db, nil, nil).WithPlanChanges(unreachableChanges{})

	err := control.RecordAutoApprovedPlan(context.Background(), autoApprovedPlan)

	require.ErrorContains(t, err, "connection refused")
	assert.Empty(t, db.autoApprovedPlans)
}

// SealRunCredentials: the environment a run gets, resolved from the stack's
// credentials and its template's overrides, as the executor opens it.

const stackTemplate domain.StackTemplateID = "stack-template-1"

type credentialsFixture struct {
	t      *testing.T
	cipher *apptest.Cipher
	db     *controlStore
}

func newCredentialsFixture(t *testing.T) *credentialsFixture {
	t.Helper()
	cipher := apptest.NewWorld(t).Cipher
	db := newControlStore()
	db.CredentialDecryptor = cipher
	return &credentialsFixture{t: t, cipher: cipher, db: db}
}

// stack stores a credential the stack owns, inherited by its templates.
func (f *credentialsFixture) stack(name, value string, sensitive bool) {
	f.t.Helper()
	f.add(domain.Credential{StackID: "stack-1", Name: name, Sensitive: sensitive}, value)
}

// template stores the template's own override.
func (f *credentialsFixture) template(name, value string, sensitive bool) {
	f.t.Helper()
	f.add(domain.Credential{StackTemplateID: stackTemplate, Name: name, Sensitive: sensitive}, value)
}

func (f *credentialsFixture) add(credential domain.Credential, value string) {
	f.t.Helper()
	ciphertext, err := f.cipher.Encrypt(value)
	require.NoError(f.t, err)
	credential.TenantID = tenant
	credential.Ciphertext = ciphertext
	f.db.credentials = append(f.db.credentials, credential)
}

// seal runs SealRunCredentials and opens the result as the run's executor
// would.
func (f *credentialsFixture) seal() (domain.RunCredentials, error) {
	f.t.Helper()
	return f.sealWith(activities.NewControlActivities(f.db, nil, nil), domain.SealRunCredentialsActivityInput{})
}

// sealWith is seal through control, for input: the run, tenant, install and
// key are filled in.
func (f *credentialsFixture) sealWith(control *activities.ControlActivities, input domain.SealRunCredentialsActivityInput) (domain.RunCredentials, error) {
	f.t.Helper()
	ring := runseal.NewKeyRing()
	publicKey, err := ring.Generate(domain.RunKeyID(tenant, run))
	require.NoError(f.t, err)
	input.TenantID, input.StackTemplateID, input.RunID, input.PublicKey = tenant, stackTemplate, run, publicKey
	sealed, err := control.SealRunCredentials(context.Background(), input)
	if err != nil {
		return domain.RunCredentials{}, err
	}
	var credentials domain.RunCredentials
	require.NoError(f.t, ring.Open(domain.RunKeyID(tenant, run), sealed.SealedEnvironment, &credentials))
	return credentials, nil
}

// @openspec backend/environment/handling#from-the-stack
func TestSealRunCredentialsInheritsTheStacksCredentials(t *testing.T) {
	f := newCredentialsFixture(t)
	f.stack("AWS_REGION", "eu-west-1", false)
	f.stack("AWS_SECRET_ACCESS_KEY", "wJalrXUtnFEMI-example", true)

	credentials, err := f.seal()

	require.NoError(t, err)
	assert.Equal(t, domain.RunCredentials{
		Environment: map[string]string{"AWS_REGION": "eu-west-1", "AWS_SECRET_ACCESS_KEY": "wJalrXUtnFEMI-example"},
		Plain:       []string{"AWS_REGION"},
	}, credentials)
}

// @openspec backend/environment/handling#the-same-name-in-both
func TestSealRunCredentialsLetsTheTemplatesOverrideWinWhicheverIsListedFirst(t *testing.T) {
	f := newCredentialsFixture(t)
	f.template("AWS_REGION", "us-east-1", false)
	f.stack("AWS_REGION", "eu-west-1", false)

	credentials, err := f.seal()

	require.NoError(t, err)
	assert.Equal(t, map[string]string{"AWS_REGION": "us-east-1"}, credentials.Environment)
}

// The override changes sensitivity along with the value: a sensitive
// template value under a name the stack keeps plain must still be redacted.
// @openspec backend/environment/handling#the-same-name-in-both
func TestSealRunCredentialsMarksANameSensitiveWhenItsWinningOverrideIs(t *testing.T) {
	f := newCredentialsFixture(t)
	f.stack("TF_VAR_db_password", "placeholder", false)
	f.template("TF_VAR_db_password", "hunter2-example", true)

	credentials, err := f.seal()

	require.NoError(t, err)
	assert.Empty(t, credentials.Plain)
}

// @openspec backend/environment/handling#the-same-name-in-both
func TestSealRunCredentialsMarksANamePlainWhenItsWinningOverrideIs(t *testing.T) {
	f := newCredentialsFixture(t)
	f.stack("TF_VAR_environment", "staging-example", true)
	f.template("TF_VAR_environment", "production", false)

	credentials, err := f.seal()

	require.NoError(t, err)
	assert.Equal(t, []string{"TF_VAR_environment"}, credentials.Plain)
}

func TestSealRunCredentialsFailsWhenACredentialCannotBeDecrypted(t *testing.T) {
	f := newCredentialsFixture(t)
	f.stack("AWS_REGION", "eu-west-1", false)
	f.db.credentials = append(f.db.credentials, domain.Credential{
		TenantID: tenant, StackID: "stack-1", Name: "AWS_SECRET_ACCESS_KEY", Ciphertext: "sealed-with-another-key", Sensitive: true,
	})

	_, err := f.seal()

	require.ErrorContains(t, err, `decrypt "AWS_SECRET_ACCESS_KEY"`)
}

// RecordTemplateRunLog: the row a phase log is recorded under.

func TestRecordTemplateRunLogDerivesTheObjectKeyFromTheRunNotTheExecutor(t *testing.T) {
	db := newControlStore()
	control := activities.NewControlActivities(db, nil, nil)

	err := control.RecordTemplateRunLog(context.Background(), domain.TemplateRunLog{
		TenantID: tenant, RunID: run, RunPhase: domain.RunPhasePlan, Seq: 1, Command: domain.TerraformCommandPlan,
		State: domain.TemplateRunLogComplete, UploadedAt: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC), ContentType: "text/plain",
		// What an executor running hostile code might report.
		Name: "anything", ObjectKey: "tenants/tenant-2/runs/run-9/logs/plan-1.log",
	})

	require.NoError(t, err)
	require.Len(t, db.logs, 1)
	assert.Equal(t, "plan-1", db.logs[0].Name)
	assert.Equal(t, "tenants/tenant-1/runs/run-1/logs/plan-1.log", db.logs[0].ObjectKey)
}

// downValkey is a Valkey that refuses every write, as one that is down.
type downValkey struct{}

var errValkeyDown = errors.New("valkey: connection refused")

func (downValkey) XAdd(ctx context.Context, _ *redis.XAddArgs) *redis.StringCmd {
	cmd := redis.NewStringCmd(ctx)
	cmd.SetErr(errValkeyDown)
	return cmd
}

func (downValkey) Expire(ctx context.Context, _ string, _ time.Duration) *redis.BoolCmd {
	cmd := redis.NewBoolCmd(ctx)
	cmd.SetErr(errValkeyDown)
	return cmd
}

func (downValkey) ExpireNX(ctx context.Context, _ string, _ time.Duration) *redis.BoolCmd {
	cmd := redis.NewBoolCmd(ctx)
	cmd.SetErr(errValkeyDown)
	return cmd
}

func TestRecordTemplateRunLogWhoseEndEntryFailsKeepsTheRowAndFails(t *testing.T) {
	// The row is written first, so a viewer told the log ended finds it
	// ended; failing has Temporal retry until the end entry lands too, which
	// is what stops the log's live viewers.
	db := newControlStore()
	control := activities.NewControlActivities(db, nil, downValkey{})

	err := control.RecordTemplateRunLog(context.Background(), domain.TemplateRunLog{
		TenantID: tenant, RunID: run, RunPhase: domain.RunPhasePlan, Seq: 1, Command: domain.TerraformCommandPlan,
		State: domain.TemplateRunLogLost, LostReason: domain.LogLostUploadFailed,
	})

	require.ErrorIs(t, err, errValkeyDown)
	require.Len(t, db.logs, 1)
	assert.Equal(t, domain.TemplateRunLogLost, db.logs[0].State)
}

func TestRecordTemplateRunLogRefusesARowThatContradictsItsState(t *testing.T) {
	cases := []struct {
		name string
		log  domain.TemplateRunLog
	}{
		{"a complete log with no upload time", domain.TemplateRunLog{State: domain.TemplateRunLogComplete, ContentType: "text/plain"}},
		{"a complete log with no content type", domain.TemplateRunLog{State: domain.TemplateRunLogComplete, UploadedAt: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)}},
		{"a lost log with no reason", domain.TemplateRunLog{State: domain.TemplateRunLogLost}},
		{"a log in no known state", domain.TemplateRunLog{State: "archived"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := newControlStore()
			log := tc.log
			log.TenantID, log.RunID, log.RunPhase, log.Seq, log.Command = tenant, run, domain.RunPhasePlan, 1, domain.TerraformCommandPlan

			err := activities.NewControlActivities(db, nil, nil).RecordTemplateRunLog(context.Background(), log)

			require.Error(t, err)
			assert.Empty(t, db.logs)
		})
	}
}
