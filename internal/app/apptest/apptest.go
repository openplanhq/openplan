// Package apptest is the app service wired to in-memory fakes of every
// repository it depends on, for the tests of app and of the packages that
// serve it (internal/api). It is test support: nothing in production imports
// it.
package apptest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/openfga/openfga/pkg/storage/memory"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/authentication"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/queue"
)

// The service depends on consumer-side interfaces declared in service.go. The
// fakes here hold state behind them, so tests assert what was stored, queued
// or audited rather than which methods ran. Authorization is the one real
// collaborator: the package has no interface over it on purpose, and its
// in-memory engine answers from the real model (see
// authorization.NewWithDatastore).

const Tenant domain.TenantID = "tenant-1"

// The fixture's names. One stack holds one installed template whose plan,
// run #7, waits for approval.
const (
	StackID         domain.StackID            = "stack-1"
	StackTemplateID domain.StackTemplateID    = "st-1"
	TemplateID      domain.TemplateID         = "tpl-1"
	RevisionID      domain.TemplateRevisionID = "rev-2"
	RunID           domain.TemplateRunID      = "run-7"
	RunNumber                                 = 7
	CredentialID    domain.CredentialID       = "cred-1"
	// SourceRef is the ref the fixture's template follows.
	SourceRef = "main"
)

var Now = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

// ErrUnused marks a repository method no test reaches. Failing loudly beats a
// zero value a test could mistake for real data.
var ErrUnused = errors.New("fake: not used by these tests")

// State is everything the service can write, apart from authorization tuples.
// A transaction that fails restores the whole of it, which is what lets a
// test say "nothing was stored" for any write path.
type State struct {
	Stacks         map[domain.StackID]domain.Stack
	StackTemplates map[domain.StackTemplateID]domain.StackTemplate
	Runs           map[domain.TemplateRunID]domain.TemplateRun
	Templates      map[domain.TemplateID]domain.Template
	Syncs          []domain.TemplateSync
	Credentials    []domain.Credential
	Enqueued       []queue.Request
	Approvals      []domain.TemplateRunApproval
	Ends           []domain.TemplateRunEnd
	Audit          []domain.SecurityAuditEvent
}

func (s State) Clone() State {
	return State{
		Stacks:         maps.Clone(s.Stacks),
		StackTemplates: maps.Clone(s.StackTemplates),
		Runs:           maps.Clone(s.Runs),
		Templates:      maps.Clone(s.Templates),
		Syncs:          slices.Clone(s.Syncs),
		Credentials:    slices.Clone(s.Credentials),
		Enqueued:       slices.Clone(s.Enqueued),
		Approvals:      slices.Clone(s.Approvals),
		Ends:           slices.Clone(s.Ends),
		Audit:          slices.Clone(s.Audit),
	}
}

// WithoutAudit is the state a refused write must leave untouched: the
// refusal's own audit event is the one thing it may add.
func (s State) WithoutAudit() State {
	copied := s.Clone()
	copied.Audit = nil
	return copied
}

// Store is one in-memory tenant behind every repository interface the
// service uses. Revisions, their variables and users are read-only to the
// service, so they live outside State.
type Store struct {
	State
	Revisions map[domain.TemplateRevisionID]domain.TemplateRevision
	Variables map[domain.TemplateRevisionID][]domain.TemplateVariable
	Users     map[string]app.UserProfile
	// Logs are the runs' log rows, and LogBodies the uploaded logs by object
	// key: the workflow writes both, the service only reads them.
	Logs      []domain.TemplateRunLog
	LogBodies map[string][]byte
	// RefuseEnqueue, when set, fails every enqueue, as an outbox insert can
	// fail after the transaction's other writes went in.
	RefuseEnqueue error
}

func NewStore() *Store {
	return &Store{
		State: State{
			Stacks:         map[domain.StackID]domain.Stack{},
			StackTemplates: map[domain.StackTemplateID]domain.StackTemplate{},
			Runs:           map[domain.TemplateRunID]domain.TemplateRun{},
			Templates:      map[domain.TemplateID]domain.Template{},
		},
		Revisions: map[domain.TemplateRevisionID]domain.TemplateRevision{},
		Variables: map[domain.TemplateRevisionID][]domain.TemplateVariable{},
		Users:     map[string]app.UserProfile{},
		LogBodies: map[string][]byte{},
	}
}

// InTx runs fn against the store itself and rolls the store's writes back
// when fn fails, as the Postgres unit of work does. Unlike that unit of work,
// it does not roll back OpenFGA tuple writes (the real one carries the
// transaction to them through authorization.WithTx), so a test can't use it
// to say a grant was undone.
func (s *Store) InTx(ctx context.Context, fn func(context.Context, app.TxRepo, queue.Enqueuer) error) error {
	saved := s.Clone()
	if err := fn(ctx, s, s); err != nil {
		s.State = saved
		return err
	}
	return nil
}

func (s *Store) Enqueue(_ context.Context, requests ...queue.Request) error {
	if s.RefuseEnqueue != nil {
		return s.RefuseEnqueue
	}
	s.Enqueued = append(s.Enqueued, requests...)
	return nil
}

func (s *Store) AppendAuditEvent(_ context.Context, event domain.SecurityAuditEvent) error {
	s.Audit = append(s.Audit, event)
	return nil
}

// Stacks.

func (s *Store) CreateStack(_ context.Context, stack domain.Stack) error {
	s.Stacks[stack.ID] = stack
	return nil
}

func (s *Store) GetStack(_ context.Context, tenantID domain.TenantID, id domain.StackID) (domain.Stack, error) {
	stack, ok := s.Stacks[id]
	if !ok || stack.TenantID != tenantID {
		return domain.Stack{}, app.ErrNotFound
	}
	return stack, nil
}

func (s *Store) GetStackWithTemplates(context.Context, domain.TenantID, domain.StackID) (app.StackView, error) {
	return app.StackView{}, ErrUnused
}

func (s *Store) ListStacks(context.Context, domain.TenantID) ([]domain.Stack, error) {
	return nil, ErrUnused
}

func (s *Store) ListStacksPage(context.Context, domain.TenantID, *app.StackPageCursor, int, string) ([]domain.Stack, error) {
	return nil, ErrUnused
}

// Stack templates.

func (s *Store) CreateStackTemplate(_ context.Context, stackTemplate domain.StackTemplate) error {
	s.StackTemplates[stackTemplate.ID] = stackTemplate
	return nil
}

func (s *Store) GetStackTemplate(_ context.Context, tenantID domain.TenantID, id domain.StackTemplateID) (domain.StackTemplate, error) {
	stackTemplate, ok := s.StackTemplates[id]
	if !ok || stackTemplate.TenantID != tenantID {
		return domain.StackTemplate{}, app.ErrNotFound
	}
	return stackTemplate, nil
}

func (s *Store) UpdateStackTemplateConfig(ctx context.Context, tenantID domain.TenantID, id domain.StackTemplateID, configJSON json.RawMessage) (domain.StackTemplate, error) {
	stackTemplate, err := s.GetStackTemplate(ctx, tenantID, id)
	if err != nil {
		return domain.StackTemplate{}, err
	}
	stackTemplate.DesiredConfigJSON = configJSON
	s.StackTemplates[id] = stackTemplate
	return stackTemplate, nil
}

func (s *Store) UpdateStackTemplateDesiredRevision(ctx context.Context, tenantID domain.TenantID, id domain.StackTemplateID, revision domain.TemplateRevisionID, configJSON json.RawMessage) (domain.StackTemplate, error) {
	stackTemplate, err := s.GetStackTemplate(ctx, tenantID, id)
	if err != nil {
		return domain.StackTemplate{}, err
	}
	stackTemplate.DesiredTemplateRevisionID = revision
	stackTemplate.DesiredConfigJSON = configJSON
	s.StackTemplates[id] = stackTemplate
	return stackTemplate, nil
}

// Credentials.

func (s *Store) CreateCredential(_ context.Context, credential domain.Credential) error {
	s.Credentials = append(s.Credentials, credential)
	return nil
}

func (s *Store) ListCredentials(_ context.Context, tenantID domain.TenantID, scope domain.CredentialScope, ownerID string) ([]domain.Credential, error) {
	var found []domain.Credential
	for _, credential := range s.Credentials {
		owner := string(credential.StackID)
		if scope == domain.CredentialScopeStackTemplate {
			owner = string(credential.StackTemplateID)
		}
		if credential.TenantID == tenantID && owner == ownerID {
			found = append(found, credential)
		}
	}
	return found, nil
}

func (s *Store) DeleteCredential(_ context.Context, _ domain.TenantID, id domain.CredentialID) error {
	s.Credentials = slices.DeleteFunc(s.Credentials, func(credential domain.Credential) bool { return credential.ID == id })
	return nil
}

func (s *Store) ListCredentialsForStackTemplate(context.Context, domain.TenantID, domain.StackTemplateID) ([]domain.Credential, error) {
	return nil, ErrUnused
}

// Template runs.

// CreateTemplateRun refuses a second unfinished run of one stack template, as
// the Postgres store's template_runs_in_flight_idx does.
func (s *Store) CreateTemplateRun(_ context.Context, run domain.TemplateRun) (int, error) {
	for _, other := range s.Runs {
		if other.TenantID == run.TenantID && other.StackTemplateID == run.StackTemplateID && !other.Status.Terminal() {
			return 0, app.ErrTemplateRunInFlight
		}
	}
	run.RunNumber = len(s.Runs) + 1
	s.Runs[run.ID] = run
	return run.RunNumber, nil
}

func (s *Store) GetTemplateRun(_ context.Context, tenantID domain.TenantID, id domain.TemplateRunID) (domain.TemplateRun, error) {
	run, ok := s.Runs[id]
	if !ok || run.TenantID != tenantID {
		return domain.TemplateRun{}, app.ErrNotFound
	}
	return run, nil
}

func (s *Store) ListTemplateRuns(_ context.Context, tenantID domain.TenantID, id domain.StackTemplateID) ([]domain.TemplateRun, error) {
	var runs []domain.TemplateRun
	for _, run := range s.Runs {
		if run.TenantID == tenantID && run.StackTemplateID == id {
			runs = append(runs, run)
		}
	}
	slices.SortFunc(runs, func(a, b domain.TemplateRun) int { return b.RunNumber - a.RunNumber })
	return runs, nil
}

func (s *Store) ListTemplateRunsPage(context.Context, domain.TenantID, domain.StackTemplateID, int, int) ([]domain.TemplateRun, error) {
	return nil, ErrUnused
}

func (s *Store) GetTemplateRunByNumber(context.Context, domain.TenantID, domain.StackTemplateID, int) (domain.TemplateRun, error) {
	return domain.TemplateRun{}, ErrUnused
}

// ApproveTemplateRun refuses a run that isn't waiting, as the store's
// conditional update does.
func (s *Store) ApproveTemplateRun(_ context.Context, approval domain.TemplateRunApproval) error {
	run, ok := s.Runs[approval.RunID]
	if !ok || run.Status != domain.TemplateRunWaitingApproval {
		return app.ErrRunNotApprovable
	}
	run.Status = domain.TemplateRunApproved
	s.Runs[run.ID] = run
	s.Approvals = append(s.Approvals, approval)
	return nil
}

// ListTemplateRunExecutions holds no executions; like the Postgres store, it
// says so with an empty slice, not nil.
func (s *Store) ListTemplateRunExecutions(context.Context, domain.TenantID, domain.TemplateRunID) ([]domain.TemplateRunWorkflowExecution, error) {
	return []domain.TemplateRunWorkflowExecution{}, nil
}

func (s *Store) DiscardTemplateRun(_ context.Context, discard domain.TemplateRunDiscard) (bool, error) {
	run, ok := s.Runs[discard.RunID]
	if !ok || (run.Status != domain.TemplateRunWaitingApproval && run.Status != domain.TemplateRunApproved) {
		return false, nil
	}
	run.Status = domain.TemplateRunCanceled
	s.Runs[run.ID] = run
	return true, nil
}

func (s *Store) EndTemplateRun(_ context.Context, end domain.TemplateRunEnd) (bool, error) {
	run, ok := s.Runs[end.RunID]
	if !ok || (run.Status != domain.TemplateRunQueued && run.Status != domain.TemplateRunRunning) {
		return false, nil
	}
	run.Status = domain.TemplateRunFailed
	s.Runs[run.ID] = run
	s.Ends = append(s.Ends, end)
	return true, nil
}

// Templates and revisions.

func (s *Store) CreateTemplate(_ context.Context, template domain.Template) (domain.Template, error) {
	s.Templates[template.ID] = template
	return template, nil
}

func (s *Store) ChangeTemplateRef(ctx context.Context, tenantID domain.TenantID, id domain.TemplateID, sourceRef string) (domain.Template, error) {
	template, err := s.GetTemplate(ctx, tenantID, id)
	if err != nil {
		return domain.Template{}, err
	}
	template.SourceRef = sourceRef
	s.Templates[id] = template
	return template, nil
}

func (s *Store) CreateTemplateSync(_ context.Context, templateSync domain.TemplateSync) error {
	s.Syncs = append(s.Syncs, templateSync)
	return nil
}

func (s *Store) GetTemplate(_ context.Context, tenantID domain.TenantID, id domain.TemplateID) (domain.Template, error) {
	template, ok := s.Templates[id]
	if !ok || template.TenantID != tenantID {
		return domain.Template{}, app.ErrNotFound
	}
	return template, nil
}

func (s *Store) DeleteTemplate(_ context.Context, _ domain.TenantID, id domain.TemplateID) error {
	delete(s.Templates, id)
	return nil
}

func (s *Store) ListTemplatesPage(context.Context, domain.TenantID, *app.TemplateCursor, int) ([]domain.Template, error) {
	return nil, ErrUnused
}

func (s *Store) ListTemplateRevisionsBySourcePage(context.Context, domain.TenantID, domain.TemplateID, *app.TemplateRevisionCursor, int) ([]domain.TemplateRevision, error) {
	return nil, ErrUnused
}

func (s *Store) GetTemplateRevision(_ context.Context, tenantID domain.TenantID, id domain.TemplateRevisionID) (domain.TemplateRevision, error) {
	revision, ok := s.Revisions[id]
	if !ok || revision.TenantID != tenantID {
		return domain.TemplateRevision{}, app.ErrNotFound
	}
	return revision, nil
}

func (s *Store) ListTemplateRevisions(context.Context, domain.TenantID) ([]domain.TemplateRevision, error) {
	return slices.Collect(maps.Values(s.Revisions)), nil
}

func (s *Store) GetTemplateRevisionVariables(_ context.Context, _ domain.TenantID, id domain.TemplateRevisionID) ([]domain.TemplateVariable, error) {
	return s.Variables[id], nil
}

// Run logs.

func (s *Store) GetTemplateRunLog(_ context.Context, tenantID domain.TenantID, runID domain.TemplateRunID, name string) (domain.TemplateRunLog, error) {
	for _, log := range s.Logs {
		if log.TenantID == tenantID && log.RunID == runID && log.Name == name {
			return log, nil
		}
	}
	return domain.TemplateRunLog{}, app.ErrNotFound
}

func (s *Store) ListTemplateRunLogs(_ context.Context, tenantID domain.TenantID, runID domain.TemplateRunID) ([]domain.TemplateRunLog, error) {
	var logs []domain.TemplateRunLog
	for _, log := range s.Logs {
		if log.TenantID == tenantID && log.RunID == runID {
			logs = append(logs, log)
		}
	}
	return logs, nil
}

// ReadTemplateRunLog answers a body that was never uploaded as the object
// store does, with os.ErrNotExist.
func (s *Store) ReadTemplateRunLog(_ context.Context, log domain.TemplateRunLog) ([]byte, error) {
	body, ok := s.LogBodies[log.ObjectKey]
	if !ok {
		return nil, os.ErrNotExist
	}
	return body, nil
}

// Users.

func (s *Store) UpsertUser(_ context.Context, profile app.UserProfile, _ time.Time) error {
	s.Users[profile.Sub] = profile
	return nil
}

func (s *Store) SearchUsers(context.Context, string, *app.UserCursor, int) ([]app.UserProfile, error) {
	return nil, ErrUnused
}

func (s *Store) UsersBySubs(_ context.Context, subs []string) (map[string]app.UserProfile, error) {
	found := map[string]app.UserProfile{}
	for _, sub := range subs {
		if profile, ok := s.Users[sub]; ok {
			found[sub] = profile
		}
	}
	return found, nil
}

// Cipher seals a value to an opaque token that shares nothing with it,
// so a test can tell ciphertext from plaintext, and opens only tokens it
// sealed, as a real key opens only its own ciphertext.
type Cipher struct {
	sealed map[string]string
}

func (cipher *Cipher) Encrypt(plaintext string) (string, error) {
	token := fmt.Sprintf("ciphertext-%d", len(cipher.sealed)+1)
	cipher.sealed[token] = plaintext
	return token, nil
}

func (cipher *Cipher) Decrypt(ciphertext string) (string, error) {
	plaintext, ok := cipher.sealed[ciphertext]
	if !ok {
		return "", errors.New("fake cipher: not sealed with this key")
	}
	return plaintext, nil
}

// Workflows is Temporal as EndRun asks it: what it holds for a run's
// workflows, or no answer at all.
type Workflows struct {
	Held        []domain.TemplateRunWorkflow
	Unreachable error
}

func (workflows *Workflows) DescribeTemplateRunWorkflows(context.Context, domain.TenantID, domain.TemplateRunID) ([]domain.TemplateRunWorkflow, error) {
	return workflows.Held, workflows.Unreachable
}

func (workflows *Workflows) StartTemplatePlan(context.Context, domain.TemplateRunWorkflowInput) error {
	return ErrUnused
}

func (workflows *Workflows) StartTemplateSync(context.Context, domain.TemplateSyncWorkflowInput) error {
	return ErrUnused
}

func (workflows *Workflows) StartTemplateApply(context.Context, domain.TemplateRunWorkflowInput) error {
	return ErrUnused
}

type Clock struct{}

func (Clock) Now() time.Time { return Now }

// IDs mints "new-<kind>-1", "new-<kind>-2", ... so a test knows the
// id of what a write creates.
type IDs struct{ minted int }

func (ids *IDs) next(kind string) string {
	ids.minted++
	return fmt.Sprintf("new-%s-%d", kind, ids.minted)
}

func (ids *IDs) NewTemplateRunID() domain.TemplateRunID {
	return domain.TemplateRunID(ids.next("run"))
}
func (ids *IDs) NewTemplateID() domain.TemplateID {
	return domain.TemplateID(ids.next("template"))
}
func (ids *IDs) NewTemplateSyncID() domain.TemplateSyncID {
	return domain.TemplateSyncID(ids.next("sync"))
}
func (ids *IDs) NewStackID() domain.StackID { return domain.StackID(ids.next("stack")) }
func (ids *IDs) NewStackTemplateID() domain.StackTemplateID {
	return domain.StackTemplateID(ids.next("st"))
}
func (ids *IDs) NewCredentialID() domain.CredentialID {
	return domain.CredentialID(ids.next("cred"))
}

// World is a service wired to one store, one cipher, one Temporal and a real
// authorization engine, with builders that put it in a named state.
type World struct {
	t         *testing.T
	Auth      *authorization.Authorization
	Store     *Store
	Cipher    *Cipher
	Workflows *Workflows
	Service   *app.Service
}

func NewWorld(t *testing.T) *World {
	t.Helper()
	auth, err := authorization.NewWithDatastore(context.Background(), memory.New(), "openplan")
	require.NoError(t, err)
	t.Cleanup(auth.Close)

	s := NewStore()
	cipher := &Cipher{sealed: map[string]string{}}
	workflows := &Workflows{}
	ids := &IDs{}
	service := app.NewService(app.Service{
		Authorization:            auth,
		Work:                     s,
		Stacks:                   s,
		StackTemplates:           s,
		Credentials:              s,
		CredentialCipher:         cipher,
		TemplateRuns:             s,
		TemplateRevisionMetadata: s,
		TemplateRevisions:        s,
		Templates:                s,
		StackTemplateInstaller:   s,
		TemplateRunLogs:          s,
		TemplateRunLogMetadata:   s,
		Workflows:                workflows,
		StackIDs:                 ids,
		StackTemplateIDs:         ids,
		CredentialIDs:            ids,
		RunIDs:                   ids,
		SyncIDs:                  ids,
		TemplateIDs:              ids,
		Clock:                    Clock{},
		Audit:                    s,
		Users:                    s,
	})
	return &World{t: t, Auth: auth, Store: s, Cipher: cipher, Workflows: workflows, Service: service}
}

// As is a request context for sub, as the session middleware builds it.
func As(sub string) context.Context {
	return authentication.ContextWithPrincipal(context.Background(), authentication.Principal{Subject: sub})
}

// SignedIn projects sub as someone who has signed in, which a role grant
// requires.
func (w *World) SignedIn(sub, displayName string) {
	w.Store.Users[sub] = app.UserProfile{Sub: sub, DisplayName: displayName}
}

func (w *World) GrantStack(sub string, relation authorization.Relation) {
	w.t.Helper()
	grant, err := authorization.NewGrant(SubjectOf(w.t, sub), StackObject(w.t), relation)
	require.NoError(w.t, err)
	require.NoError(w.t, w.Auth.Grant(context.Background(), grant))
}

func (w *World) GrantPlatform(sub string, relation authorization.Relation) {
	w.t.Helper()
	grant, err := authorization.NewGrant(SubjectOf(w.t, sub), authorization.Platform, relation)
	require.NoError(w.t, err)
	require.NoError(w.t, w.Auth.Grant(context.Background(), grant))
}

// StackGrants is who holds which role on the fixture's stack, as
// "sub=role" strings.
func (w *World) StackGrants() []string {
	w.t.Helper()
	return w.GrantsOn(StackObject(w.t))
}

func (w *World) PlatformGrants() []string {
	return w.GrantsOn(authorization.Platform)
}

func (w *World) GrantsOn(object authorization.Object) []string {
	w.t.Helper()
	grants, err := w.Auth.ListGrants(context.Background(), object)
	require.NoError(w.t, err)
	held := []string{}
	for _, grant := range grants {
		held = append(held, grant.Subject().ID()+"="+grant.Relation().String())
	}
	return held
}

func SubjectOf(t *testing.T, sub string) authorization.Subject {
	t.Helper()
	subject, err := authorization.SubjectFromOIDCSub(sub)
	require.NoError(t, err)
	return subject
}

func StackObject(t *testing.T) authorization.Object {
	t.Helper()
	object, err := authorization.ObjectFromID(authorization.TypeStack, string(StackID))
	require.NoError(t, err)
	return object
}

// GivenStack stores the fixture's stack and links it to the platform, as
// CreateStack does, so platform roles reach it.
func (w *World) GivenStack() {
	w.t.Helper()
	w.Store.Stacks[StackID] = domain.Stack{ID: StackID, TenantID: Tenant, Name: "Payments", Slug: "payments", Status: domain.StackStatusReady}
	parent, err := authorization.NewStructuralRelationship(authorization.PlatformSubject, StackObject(w.t), authorization.RelationParent)
	require.NoError(w.t, err)
	require.NoError(w.t, w.Auth.Grant(context.Background(), parent))
}

// GivenRevision stores an active revision of the fixture's template with the
// given variables.
func (w *World) GivenRevision(id domain.TemplateRevisionID, variables ...domain.TemplateVariable) {
	w.Store.Revisions[id] = domain.TemplateRevision{
		ID: id, TenantID: Tenant, TemplateID: TemplateID, Name: "network",
		RepoOwner: "acme", RepoName: "infra", SourceRef: SourceRef, ResolvedCommitSHA: "abc123",
		Status: domain.TemplateRevisionActive,
	}
	w.Store.Variables[id] = variables
}

// SizeVariable is an optional string, the one variable the fixture's
// revision declares.
var SizeVariable = domain.TemplateVariable{Name: "size", TypeExpression: "string"}

// GivenIdleStackTemplate is the fixture's installed template with nothing in
// flight: it desires rev-2 with {"size":"m"}, and no plan has completed.
func (w *World) GivenIdleStackTemplate() {
	w.GivenStack()
	w.GivenRevision(RevisionID, SizeVariable)
	w.Store.Templates[TemplateID] = domain.Template{ID: TemplateID, TenantID: Tenant, RepoOwner: "acme", RepoName: "infra", SourceRef: SourceRef, RootPath: "."}
	w.Store.StackTemplates[StackTemplateID] = domain.StackTemplate{
		ID:                        StackTemplateID,
		TenantID:                  Tenant,
		StackID:                   StackID,
		TemplateID:                TemplateID,
		DesiredTemplateRevisionID: RevisionID,
		DesiredConfigJSON:         json.RawMessage(`{"size":"m"}`),
		WorkspaceName:             "payments_st1",
		Lifecycle:                 domain.StackTemplateActive,
	}
}

// GivenPlanWaitingApproval is the idle template after run #7 planned it: the
// plan ran against exactly what is desired, rev-2 with {"size":"m"}, and
// waits for someone to approve it.
func (w *World) GivenPlanWaitingApproval() {
	w.GivenIdleStackTemplate()
	stackTemplate := w.Store.StackTemplates[StackTemplateID]
	stackTemplate.PendingPlanRunID = RunID
	stackTemplate.PendingPlanTemplateRevisionID = RevisionID
	stackTemplate.PendingPlanConfigJSON = json.RawMessage(`{"size":"m"}`)
	stackTemplate.PendingPlanAt = Now.Add(-time.Hour)
	w.Store.StackTemplates[StackTemplateID] = stackTemplate
	w.Store.Runs[RunID] = domain.TemplateRun{
		ID:                 RunID,
		TenantID:           Tenant,
		StackTemplateID:    StackTemplateID,
		TemplateRevisionID: RevisionID,
		TemplateID:         TemplateID,
		Operation:          domain.OperationApply,
		SourceRef:          SourceRef,
		ResolvedCommitSHA:  "abc123",
		WorkspaceName:      "payments_st1",
		ConfigJSON:         json.RawMessage(`{"size":"m"}`),
		Status:             domain.TemplateRunWaitingApproval,
		TriggerActor:       "olly",
		RunNumber:          RunNumber,
		// Planned two hours before the fixed clock's now.
		CreatedAt: time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC),
	}
}

// GivenRunStatus moves the fixture's run to status, leaving the rest as is.
func (w *World) GivenRunStatus(status domain.TemplateRunStatus) {
	run := w.Store.Runs[RunID]
	run.Status = status
	w.Store.Runs[RunID] = run
}

// GivenStackCredential stores one credential owned by the fixture's stack,
// sealed with the world's cipher.
func (w *World) GivenStackCredential(id domain.CredentialID, name, value string, sensitive bool) {
	w.t.Helper()
	ciphertext, err := w.Cipher.Encrypt(value)
	require.NoError(w.t, err)
	w.Store.Credentials = append(w.Store.Credentials, domain.Credential{
		ID: id, TenantID: Tenant, StackID: StackID, Name: name, Ciphertext: ciphertext, Sensitive: sensitive, CreatedAt: Now,
	})
}

// GivenStackTemplateCredential stores one credential owned by the fixture's
// stack template, sealed with the world's cipher.
func (w *World) GivenStackTemplateCredential(id domain.CredentialID, name, value string, sensitive bool) {
	w.t.Helper()
	ciphertext, err := w.Cipher.Encrypt(value)
	require.NoError(w.t, err)
	w.Store.Credentials = append(w.Store.Credentials, domain.Credential{
		ID: id, TenantID: Tenant, StackTemplateID: StackTemplateID, Name: name, Ciphertext: ciphertext, Sensitive: sensitive, CreatedAt: Now,
	})
}

// GivenRevisionStatus moves a stored revision to status: one still being
// validated, or one that failed validation.
func (w *World) GivenRevisionStatus(id domain.TemplateRevisionID, status domain.TemplateRevisionStatus) {
	revision := w.Store.Revisions[id]
	revision.Status = status
	w.Store.Revisions[id] = revision
}
