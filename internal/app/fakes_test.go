package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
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

const tenant domain.TenantID = "tenant-1"

// The fixture's names. One stack holds one installed template whose plan,
// run #7, waits for approval.
const (
	stackID         domain.StackID            = "stack-1"
	stackTemplateID domain.StackTemplateID    = "st-1"
	templateID      domain.TemplateID         = "tpl-1"
	revisionID      domain.TemplateRevisionID = "rev-2"
	runID           domain.TemplateRunID      = "run-7"
	runNumber                                 = 7
	credentialID    domain.CredentialID       = "cred-1"
)

var now = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

// errUnused marks a repository method no test reaches. Failing loudly beats a
// zero value a test could mistake for real data.
var errUnused = errors.New("fake: not used by these tests")

// state is everything the service can write, apart from authorization tuples.
// A transaction that fails restores the whole of it, which is what lets a
// test say "nothing was stored" for any write path.
type state struct {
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

func (s state) clone() state {
	return state{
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

// withoutAudit is the state a refused write must leave untouched: the
// refusal's own audit event is the one thing it may add.
func (s state) withoutAudit() state {
	copied := s.clone()
	copied.Audit = nil
	return copied
}

// store is one in-memory tenant behind every repository interface the
// service uses. Revisions, their variables and users are read-only to the
// service, so they live outside state.
type store struct {
	state
	revisions map[domain.TemplateRevisionID]domain.TemplateRevision
	variables map[domain.TemplateRevisionID][]domain.TemplateVariable
	users     map[string]app.UserProfile
	// refuseEnqueue, when set, fails every enqueue, as an outbox insert can
	// fail after the transaction's other writes went in.
	refuseEnqueue error
}

func newStore() *store {
	return &store{
		state: state{
			Stacks:         map[domain.StackID]domain.Stack{},
			StackTemplates: map[domain.StackTemplateID]domain.StackTemplate{},
			Runs:           map[domain.TemplateRunID]domain.TemplateRun{},
			Templates:      map[domain.TemplateID]domain.Template{},
		},
		revisions: map[domain.TemplateRevisionID]domain.TemplateRevision{},
		variables: map[domain.TemplateRevisionID][]domain.TemplateVariable{},
		users:     map[string]app.UserProfile{},
	}
}

// InTx runs fn against the store itself and rolls the store's writes back
// when fn fails, as the Postgres unit of work does. Unlike that unit of work,
// it does not roll back OpenFGA tuple writes (the real one carries the
// transaction to them through authorization.WithTx), so a test can't use it
// to say a grant was undone.
func (s *store) InTx(ctx context.Context, fn func(context.Context, app.TxRepo, queue.Enqueuer) error) error {
	saved := s.clone()
	if err := fn(ctx, s, s); err != nil {
		s.state = saved
		return err
	}
	return nil
}

func (s *store) Enqueue(_ context.Context, requests ...queue.Request) error {
	if s.refuseEnqueue != nil {
		return s.refuseEnqueue
	}
	s.Enqueued = append(s.Enqueued, requests...)
	return nil
}

func (s *store) AppendAuditEvent(_ context.Context, event domain.SecurityAuditEvent) error {
	s.Audit = append(s.Audit, event)
	return nil
}

// Stacks.

func (s *store) CreateStack(_ context.Context, stack domain.Stack) error {
	s.Stacks[stack.ID] = stack
	return nil
}

func (s *store) GetStack(_ context.Context, tenantID domain.TenantID, id domain.StackID) (domain.Stack, error) {
	stack, ok := s.Stacks[id]
	if !ok || stack.TenantID != tenantID {
		return domain.Stack{}, app.ErrNotFound
	}
	return stack, nil
}

func (s *store) GetStackWithTemplates(context.Context, domain.TenantID, domain.StackID) (app.StackView, error) {
	return app.StackView{}, errUnused
}

func (s *store) ListStacks(context.Context, domain.TenantID) ([]domain.Stack, error) {
	return nil, errUnused
}

func (s *store) ListStacksPage(context.Context, domain.TenantID, *app.StackPageCursor, int, string) ([]domain.Stack, error) {
	return nil, errUnused
}

// Stack templates.

func (s *store) CreateStackTemplate(_ context.Context, stackTemplate domain.StackTemplate) error {
	s.StackTemplates[stackTemplate.ID] = stackTemplate
	return nil
}

func (s *store) GetStackTemplate(_ context.Context, tenantID domain.TenantID, id domain.StackTemplateID) (domain.StackTemplate, error) {
	stackTemplate, ok := s.StackTemplates[id]
	if !ok || stackTemplate.TenantID != tenantID {
		return domain.StackTemplate{}, app.ErrNotFound
	}
	return stackTemplate, nil
}

func (s *store) UpdateStackTemplateConfig(ctx context.Context, tenantID domain.TenantID, id domain.StackTemplateID, configJSON json.RawMessage) (domain.StackTemplate, error) {
	stackTemplate, err := s.GetStackTemplate(ctx, tenantID, id)
	if err != nil {
		return domain.StackTemplate{}, err
	}
	stackTemplate.DesiredConfigJSON = configJSON
	s.StackTemplates[id] = stackTemplate
	return stackTemplate, nil
}

func (s *store) UpdateStackTemplateDesiredRevision(ctx context.Context, tenantID domain.TenantID, id domain.StackTemplateID, revision domain.TemplateRevisionID, configJSON json.RawMessage) (domain.StackTemplate, error) {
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

func (s *store) CreateCredential(_ context.Context, credential domain.Credential) error {
	s.Credentials = append(s.Credentials, credential)
	return nil
}

func (s *store) ListCredentials(_ context.Context, tenantID domain.TenantID, scope domain.CredentialScope, ownerID string) ([]domain.Credential, error) {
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

func (s *store) DeleteCredential(_ context.Context, _ domain.TenantID, id domain.CredentialID) error {
	s.Credentials = slices.DeleteFunc(s.Credentials, func(credential domain.Credential) bool { return credential.ID == id })
	return nil
}

func (s *store) ListCredentialsForStackTemplate(context.Context, domain.TenantID, domain.StackTemplateID) ([]domain.Credential, error) {
	return nil, errUnused
}

// Template runs.

func (s *store) CreateTemplateRun(_ context.Context, run domain.TemplateRun) (int, error) {
	run.RunNumber = len(s.Runs) + 1
	s.Runs[run.ID] = run
	return run.RunNumber, nil
}

func (s *store) GetTemplateRun(_ context.Context, tenantID domain.TenantID, id domain.TemplateRunID) (domain.TemplateRun, error) {
	run, ok := s.Runs[id]
	if !ok || run.TenantID != tenantID {
		return domain.TemplateRun{}, app.ErrNotFound
	}
	return run, nil
}

func (s *store) ListTemplateRuns(_ context.Context, tenantID domain.TenantID, id domain.StackTemplateID) ([]domain.TemplateRun, error) {
	var runs []domain.TemplateRun
	for _, run := range s.Runs {
		if run.TenantID == tenantID && run.StackTemplateID == id {
			runs = append(runs, run)
		}
	}
	slices.SortFunc(runs, func(a, b domain.TemplateRun) int { return b.RunNumber - a.RunNumber })
	return runs, nil
}

func (s *store) ListTemplateRunsPage(context.Context, domain.TenantID, domain.StackTemplateID, int, int) ([]domain.TemplateRun, error) {
	return nil, errUnused
}

func (s *store) GetTemplateRunByNumber(context.Context, domain.TenantID, domain.StackTemplateID, int) (domain.TemplateRun, error) {
	return domain.TemplateRun{}, errUnused
}

// ApproveTemplateRun refuses a run that isn't waiting, as the store's
// conditional update does.
func (s *store) ApproveTemplateRun(_ context.Context, approval domain.TemplateRunApproval) error {
	run, ok := s.Runs[approval.RunID]
	if !ok || run.Status != domain.TemplateRunWaitingApproval {
		return app.ErrRunNotApprovable
	}
	run.Status = domain.TemplateRunApproved
	s.Runs[run.ID] = run
	s.Approvals = append(s.Approvals, approval)
	return nil
}

func (s *store) ListTemplateRunExecutions(context.Context, domain.TenantID, domain.TemplateRunID) ([]domain.TemplateRunWorkflowExecution, error) {
	return nil, nil
}

func (s *store) DiscardTemplateRun(_ context.Context, discard domain.TemplateRunDiscard) (bool, error) {
	run, ok := s.Runs[discard.RunID]
	if !ok || (run.Status != domain.TemplateRunWaitingApproval && run.Status != domain.TemplateRunApproved) {
		return false, nil
	}
	run.Status = domain.TemplateRunCanceled
	s.Runs[run.ID] = run
	return true, nil
}

func (s *store) EndTemplateRun(_ context.Context, end domain.TemplateRunEnd) (bool, error) {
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

func (s *store) CreateTemplate(_ context.Context, template domain.Template) (domain.Template, error) {
	s.Templates[template.ID] = template
	return template, nil
}

func (s *store) ChangeTemplateRef(ctx context.Context, tenantID domain.TenantID, id domain.TemplateID, sourceRef string) (domain.Template, error) {
	template, err := s.GetTemplate(ctx, tenantID, id)
	if err != nil {
		return domain.Template{}, err
	}
	template.SourceRef = sourceRef
	s.Templates[id] = template
	return template, nil
}

func (s *store) CreateTemplateSync(_ context.Context, templateSync domain.TemplateSync) error {
	s.Syncs = append(s.Syncs, templateSync)
	return nil
}

func (s *store) GetTemplate(_ context.Context, tenantID domain.TenantID, id domain.TemplateID) (domain.Template, error) {
	template, ok := s.Templates[id]
	if !ok || template.TenantID != tenantID {
		return domain.Template{}, app.ErrNotFound
	}
	return template, nil
}

func (s *store) DeleteTemplate(_ context.Context, _ domain.TenantID, id domain.TemplateID) error {
	delete(s.Templates, id)
	return nil
}

func (s *store) ListTemplatesPage(context.Context, domain.TenantID, *app.TemplateCursor, int) ([]domain.Template, error) {
	return nil, errUnused
}

func (s *store) ListTemplateRevisionsBySourcePage(context.Context, domain.TenantID, domain.TemplateID, *app.TemplateRevisionCursor, int) ([]domain.TemplateRevision, error) {
	return nil, errUnused
}

func (s *store) GetTemplateRevision(_ context.Context, tenantID domain.TenantID, id domain.TemplateRevisionID) (domain.TemplateRevision, error) {
	revision, ok := s.revisions[id]
	if !ok || revision.TenantID != tenantID {
		return domain.TemplateRevision{}, app.ErrNotFound
	}
	return revision, nil
}

func (s *store) ListTemplateRevisions(context.Context, domain.TenantID) ([]domain.TemplateRevision, error) {
	return slices.Collect(maps.Values(s.revisions)), nil
}

func (s *store) GetTemplateRevisionVariables(_ context.Context, _ domain.TenantID, id domain.TemplateRevisionID) ([]domain.TemplateVariable, error) {
	return s.variables[id], nil
}

// Users.

func (s *store) UpsertUser(_ context.Context, profile app.UserProfile, _ time.Time) error {
	s.users[profile.Sub] = profile
	return nil
}

func (s *store) SearchUsers(context.Context, string, *app.UserCursor, int) ([]app.UserProfile, error) {
	return nil, errUnused
}

func (s *store) UsersBySubs(_ context.Context, subs []string) (map[string]app.UserProfile, error) {
	found := map[string]app.UserProfile{}
	for _, sub := range subs {
		if profile, ok := s.users[sub]; ok {
			found[sub] = profile
		}
	}
	return found, nil
}

// fakeCipher seals a value to an opaque token that shares nothing with it,
// so a test can tell ciphertext from plaintext, and opens only tokens it
// sealed, as a real key opens only its own ciphertext.
type fakeCipher struct {
	sealed map[string]string
}

func (cipher *fakeCipher) Encrypt(plaintext string) (string, error) {
	token := fmt.Sprintf("ciphertext-%d", len(cipher.sealed)+1)
	cipher.sealed[token] = plaintext
	return token, nil
}

func (cipher *fakeCipher) Decrypt(ciphertext string) (string, error) {
	plaintext, ok := cipher.sealed[ciphertext]
	if !ok {
		return "", errors.New("fake cipher: not sealed with this key")
	}
	return plaintext, nil
}

// fakeWorkflows is Temporal as EndRun asks it: what it holds for a run's
// workflows, or no answer at all.
type fakeWorkflows struct {
	held        []domain.TemplateRunWorkflow
	unreachable error
}

func (workflows *fakeWorkflows) DescribeTemplateRunWorkflows(context.Context, domain.TenantID, domain.TemplateRunID) ([]domain.TemplateRunWorkflow, error) {
	return workflows.held, workflows.unreachable
}

func (workflows *fakeWorkflows) StartTemplatePlan(context.Context, domain.TemplateRunWorkflowInput) error {
	return errUnused
}

func (workflows *fakeWorkflows) StartTemplateSync(context.Context, domain.TemplateSyncWorkflowInput) error {
	return errUnused
}

func (workflows *fakeWorkflows) StartTemplateApply(context.Context, domain.TemplateRunWorkflowInput) error {
	return errUnused
}

type fixedClock struct{}

func (fixedClock) Now() time.Time { return now }

// sequentialIDs mints "new-<kind>-1", "new-<kind>-2", ... so a test knows the
// id of what a write creates.
type sequentialIDs struct{ minted int }

func (ids *sequentialIDs) next(kind string) string {
	ids.minted++
	return fmt.Sprintf("new-%s-%d", kind, ids.minted)
}

func (ids *sequentialIDs) NewTemplateRunID() domain.TemplateRunID {
	return domain.TemplateRunID(ids.next("run"))
}
func (ids *sequentialIDs) NewTemplateID() domain.TemplateID {
	return domain.TemplateID(ids.next("template"))
}
func (ids *sequentialIDs) NewTemplateSyncID() domain.TemplateSyncID {
	return domain.TemplateSyncID(ids.next("sync"))
}
func (ids *sequentialIDs) NewStackID() domain.StackID { return domain.StackID(ids.next("stack")) }
func (ids *sequentialIDs) NewStackTemplateID() domain.StackTemplateID {
	return domain.StackTemplateID(ids.next("st"))
}
func (ids *sequentialIDs) NewCredentialID() domain.CredentialID {
	return domain.CredentialID(ids.next("cred"))
}

// world is a service wired to one store, one cipher, one Temporal and a real
// authorization engine, with builders that put it in a named state.
type world struct {
	t         *testing.T
	auth      *authorization.Authorization
	store     *store
	cipher    *fakeCipher
	workflows *fakeWorkflows
	service   *app.Service
}

func newWorld(t *testing.T) *world {
	t.Helper()
	auth, err := authorization.NewWithDatastore(context.Background(), memory.New(), "openplan")
	require.NoError(t, err)
	t.Cleanup(auth.Close)

	s := newStore()
	cipher := &fakeCipher{sealed: map[string]string{}}
	workflows := &fakeWorkflows{}
	ids := &sequentialIDs{}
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
		Workflows:                workflows,
		StackIDs:                 ids,
		StackTemplateIDs:         ids,
		CredentialIDs:            ids,
		RunIDs:                   ids,
		SyncIDs:                  ids,
		TemplateIDs:              ids,
		Clock:                    fixedClock{},
		Audit:                    s,
		Users:                    s,
	})
	return &world{t: t, auth: auth, store: s, cipher: cipher, workflows: workflows, service: service}
}

// as is a request context for sub, as the session middleware builds it.
func as(sub string) context.Context {
	return authentication.ContextWithPrincipal(context.Background(), authentication.Principal{Subject: sub})
}

// signedIn projects sub as someone who has signed in, which a role grant
// requires.
func (w *world) signedIn(sub, displayName string) {
	w.store.users[sub] = app.UserProfile{Sub: sub, DisplayName: displayName}
}

func (w *world) grantStack(sub string, relation authorization.Relation) {
	w.t.Helper()
	grant, err := authorization.NewGrant(subjectOf(w.t, sub), stackObject(w.t), relation)
	require.NoError(w.t, err)
	require.NoError(w.t, w.auth.Grant(context.Background(), grant))
}

func (w *world) grantPlatform(sub string, relation authorization.Relation) {
	w.t.Helper()
	grant, err := authorization.NewGrant(subjectOf(w.t, sub), authorization.Platform, relation)
	require.NoError(w.t, err)
	require.NoError(w.t, w.auth.Grant(context.Background(), grant))
}

// stackGrants is who holds which role on the fixture's stack, as
// "sub=role" strings.
func (w *world) stackGrants() []string {
	w.t.Helper()
	return w.grantsOn(stackObject(w.t))
}

func (w *world) platformGrants() []string {
	return w.grantsOn(authorization.Platform)
}

func (w *world) grantsOn(object authorization.Object) []string {
	w.t.Helper()
	grants, err := w.auth.ListGrants(context.Background(), object)
	require.NoError(w.t, err)
	held := []string{}
	for _, grant := range grants {
		held = append(held, grant.Subject().ID()+"="+grant.Relation().String())
	}
	return held
}

func subjectOf(t *testing.T, sub string) authorization.Subject {
	t.Helper()
	subject, err := authorization.SubjectFromOIDCSub(sub)
	require.NoError(t, err)
	return subject
}

func stackObject(t *testing.T) authorization.Object {
	t.Helper()
	object, err := authorization.ObjectFromID(authorization.TypeStack, string(stackID))
	require.NoError(t, err)
	return object
}

// givenStack stores the fixture's stack and links it to the platform, as
// CreateStack does, so platform roles reach it.
func (w *world) givenStack() {
	w.t.Helper()
	w.store.Stacks[stackID] = domain.Stack{ID: stackID, TenantID: tenant, Name: "Payments", Slug: "payments", Status: domain.StackStatusReady}
	parent, err := authorization.NewStructuralRelationship(authorization.PlatformSubject, stackObject(w.t), authorization.RelationParent)
	require.NoError(w.t, err)
	require.NoError(w.t, w.auth.Grant(context.Background(), parent))
}

// givenRevision stores an active revision of the fixture's template with the
// given variables.
func (w *world) givenRevision(id domain.TemplateRevisionID, variables ...domain.TemplateVariable) {
	w.store.revisions[id] = domain.TemplateRevision{
		ID: id, TenantID: tenant, TemplateID: templateID, Name: "network",
		RepoOwner: "acme", RepoName: "infra", SourceRef: "main", ResolvedCommitSHA: "abc123",
		Status: domain.TemplateRevisionActive,
	}
	w.store.variables[id] = variables
}

// sizeVariable is an optional string, the one variable the fixture's
// revision declares.
var sizeVariable = domain.TemplateVariable{Name: "size", TypeExpression: "string"}

// givenIdleStackTemplate is the fixture's installed template with nothing in
// flight: it desires rev-2 with {"size":"m"}, and no plan has completed.
func (w *world) givenIdleStackTemplate() {
	w.givenStack()
	w.givenRevision(revisionID, sizeVariable)
	w.store.Templates[templateID] = domain.Template{ID: templateID, TenantID: tenant, RepoOwner: "acme", RepoName: "infra", SourceRef: "main", RootPath: "."}
	w.store.StackTemplates[stackTemplateID] = domain.StackTemplate{
		ID:                        stackTemplateID,
		TenantID:                  tenant,
		StackID:                   stackID,
		TemplateID:                templateID,
		DesiredTemplateRevisionID: revisionID,
		DesiredConfigJSON:         json.RawMessage(`{"size":"m"}`),
		WorkspaceName:             "payments_st1",
		Lifecycle:                 domain.StackTemplateActive,
	}
}

// givenPlanWaitingApproval is the idle template after run #7 planned it: the
// plan ran against exactly what is desired, rev-2 with {"size":"m"}, and
// waits for someone to approve it.
func (w *world) givenPlanWaitingApproval() {
	w.givenIdleStackTemplate()
	stackTemplate := w.store.StackTemplates[stackTemplateID]
	stackTemplate.PendingPlanRunID = runID
	stackTemplate.PendingPlanTemplateRevisionID = revisionID
	stackTemplate.PendingPlanConfigJSON = json.RawMessage(`{"size":"m"}`)
	stackTemplate.PendingPlanAt = now.Add(-time.Hour)
	w.store.StackTemplates[stackTemplateID] = stackTemplate
	w.store.Runs[runID] = domain.TemplateRun{
		ID:                 runID,
		TenantID:           tenant,
		StackTemplateID:    stackTemplateID,
		TemplateRevisionID: revisionID,
		TemplateID:         templateID,
		Operation:          domain.OperationApply,
		SourceRef:          "main",
		ResolvedCommitSHA:  "abc123",
		WorkspaceName:      "payments_st1",
		ConfigJSON:         json.RawMessage(`{"size":"m"}`),
		Status:             domain.TemplateRunWaitingApproval,
		TriggerActor:       "olly",
		RunNumber:          runNumber,
	}
}

// givenRunStatus moves the fixture's run to status, leaving the rest as is.
func (w *world) givenRunStatus(status domain.TemplateRunStatus) {
	run := w.store.Runs[runID]
	run.Status = status
	w.store.Runs[runID] = run
}

// givenStackCredential stores one credential owned by the fixture's stack,
// sealed with the world's cipher.
func (w *world) givenStackCredential(id domain.CredentialID, name, value string, sensitive bool) {
	w.t.Helper()
	ciphertext, err := w.cipher.Encrypt(value)
	require.NoError(w.t, err)
	w.store.Credentials = append(w.store.Credentials, domain.Credential{
		ID: id, TenantID: tenant, StackID: stackID, Name: name, Ciphertext: ciphertext, Sensitive: sensitive, CreatedAt: now,
	})
}

// givenStackTemplateCredential stores one credential owned by the fixture's
// stack template, sealed with the world's cipher.
func (w *world) givenStackTemplateCredential(id domain.CredentialID, name, value string, sensitive bool) {
	w.t.Helper()
	ciphertext, err := w.cipher.Encrypt(value)
	require.NoError(w.t, err)
	w.store.Credentials = append(w.store.Credentials, domain.Credential{
		ID: id, TenantID: tenant, StackTemplateID: stackTemplateID, Name: name, Ciphertext: ciphertext, Sensitive: sensitive, CreatedAt: now,
	})
}

// givenRevisionStatus moves a stored revision to status: one still being
// validated, or one that failed validation.
func (w *world) givenRevisionStatus(id domain.TemplateRevisionID, status domain.TemplateRevisionStatus) {
	revision := w.store.revisions[id]
	revision.Status = status
	w.store.revisions[id] = revision
}
