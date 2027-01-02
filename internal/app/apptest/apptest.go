// Package apptest is the app service wired to in-memory fakes of every
// repository it depends on, for the tests of app and of the packages that
// serve it (internal/api). It is test support: nothing in production imports
// it.
package apptest

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/openfga/openfga/pkg/storage/memory"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/authentication"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/bootstrap"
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
	// CommitSHA and CommitSubject are rev-2's commit, which run #7 resolved.
	CommitSHA     = "abc123"
	CommitSubject = "Add the network"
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
	AWSConnections []domain.AWSConnection
	// IdentityProviders are the AWS accounts known to hold openplan's
	// identity provider, by "<tenant>/<account>".
	IdentityProviders []string
	Enqueued          []queue.Request
	Approvals         []domain.TemplateRunApproval
	Ends              []domain.TemplateRunEnd
	Deletes           []domain.StackDelete
	Audit             []domain.SecurityAuditEvent
}

func (s State) Clone() State {
	return State{
		Stacks:            maps.Clone(s.Stacks),
		StackTemplates:    maps.Clone(s.StackTemplates),
		Runs:              maps.Clone(s.Runs),
		Templates:         maps.Clone(s.Templates),
		Syncs:             slices.Clone(s.Syncs),
		Credentials:       slices.Clone(s.Credentials),
		AWSConnections:    slices.Clone(s.AWSConnections),
		IdentityProviders: slices.Clone(s.IdentityProviders),
		Enqueued:          slices.Clone(s.Enqueued),
		Approvals:         slices.Clone(s.Approvals),
		Ends:              slices.Clone(s.Ends),
		Deletes:           slices.Clone(s.Deletes),
		Audit:             slices.Clone(s.Audit),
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
	// key: the workflow writes both, and the service only reads them but for
	// EndTemplateRun, which loses a run's live logs.
	Logs      []domain.TemplateRunLog
	LogBodies map[string][]byte
	// Changes are each run's plan changes, in position order.
	Changes map[domain.TemplateRunID][]domain.PlanResourceChange
	// Executions are the workflows that carried each run, in the order they
	// started. The workflow writes them, so no use case here adds one.
	Executions map[domain.TemplateRunID][]domain.TemplateRunWorkflowExecution
	// RefuseEnqueue, when set, fails every enqueue, as an outbox insert can
	// fail after the transaction's other writes went in. RefuseAudit does the
	// same to every audit event.
	RefuseEnqueue error
	RefuseAudit   error
}

func NewStore() *Store {
	return &Store{
		State: State{
			Stacks:         map[domain.StackID]domain.Stack{},
			StackTemplates: map[domain.StackTemplateID]domain.StackTemplate{},
			Runs:           map[domain.TemplateRunID]domain.TemplateRun{},
			Templates:      map[domain.TemplateID]domain.Template{},
		},
		Revisions:  map[domain.TemplateRevisionID]domain.TemplateRevision{},
		Variables:  map[domain.TemplateRevisionID][]domain.TemplateVariable{},
		Users:      map[string]app.UserProfile{},
		LogBodies:  map[string][]byte{},
		Changes:    map[domain.TemplateRunID][]domain.PlanResourceChange{},
		Executions: map[domain.TemplateRunID][]domain.TemplateRunWorkflowExecution{},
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
	if s.RefuseAudit != nil {
		return s.RefuseAudit
	}
	s.Audit = append(s.Audit, event)
	return nil
}

// TakePlatformRoleTurn has nothing to wait for: the fake runs one transaction
// at a time. That the turn holds is shown on Postgres.
func (s *Store) TakePlatformRoleTurn(context.Context) error { return nil }

// Stacks.

func (s *Store) CreateStack(_ context.Context, stack domain.Stack) error {
	s.Stacks[stack.ID] = stack
	return nil
}

func (s *Store) HoldStack(ctx context.Context, tenantID domain.TenantID, id domain.StackID) error {
	_, err := s.GetStack(ctx, tenantID, id)
	return err
}

func (s *Store) UpdateStack(ctx context.Context, tenantID domain.TenantID, id domain.StackID, change func(domain.Stack) (domain.Stack, error)) (domain.Stack, error) {
	stack, err := s.GetStack(ctx, tenantID, id)
	if err != nil {
		return domain.Stack{}, err
	}
	if stack, err = change(stack); err != nil {
		return domain.Stack{}, err
	}
	s.Stacks[id] = stack
	return stack, nil
}

// DeleteStack follows the Postgres store: refused by any install that isn't
// destroyed but was applied, and the stack's entries and connections go with it.
// The fake keeps no run's steps, so an install counts as applied from its last
// apply alone.
func (s *Store) DeleteStack(ctx context.Context, stack domain.StackDelete) error {
	if _, err := s.GetStack(ctx, stack.TenantID, stack.StackID); err != nil {
		return err
	}
	var blockers []domain.StackBlocker
	installs := map[domain.StackTemplateID]bool{}
	for _, install := range s.StackTemplates {
		if install.StackID != stack.StackID {
			continue
		}
		installs[install.ID] = true
		blocker := domain.StackBlocker{StackTemplateID: install.ID, Key: install.Key}
		for _, run := range s.Runs {
			if run.StackTemplateID == install.ID && !run.Status.Terminal() {
				blocker.RunNumber, blocker.RunStatus = run.RunNumber, run.Status
			}
		}
		blocker.Reason = domain.DeleteBlockReason(install.Lifecycle, install.LastAppliedRunID != "", blocker.RunNumber != 0)
		if blocker.Reason != "" {
			blockers = append(blockers, blocker)
		}
	}
	if len(blockers) > 0 {
		slices.SortFunc(blockers, func(a, b domain.StackBlocker) int { return cmp.Compare(a.Key, b.Key) })
		return &app.StackInUseError{Blockers: blockers}
	}
	for id := range installs {
		install := s.StackTemplates[id]
		install.Lifecycle, install.TemplateID = domain.StackTemplateDestroyed, ""
		s.StackTemplates[id] = install
	}
	s.Credentials = slices.DeleteFunc(s.Credentials, func(credential domain.Credential) bool {
		return credential.StackID == stack.StackID || installs[credential.StackTemplateID]
	})
	s.AWSConnections = slices.DeleteFunc(s.AWSConnections, func(connection domain.AWSConnection) bool {
		return connection.StackID == stack.StackID || installs[connection.StackTemplateID]
	})
	delete(s.Stacks, stack.StackID)
	s.Deletes = append(s.Deletes, stack)
	return nil
}

func (s *Store) GetStack(_ context.Context, tenantID domain.TenantID, id domain.StackID) (domain.Stack, error) {
	stack, ok := s.Stacks[id]
	if !ok || stack.TenantID != tenantID {
		return domain.Stack{}, app.ErrNotFound
	}
	return stack, nil
}

// GetStackWithTemplates is the stack with its templates that are not
// destroyed, by id, each with its unfinished run, labels left unset, as the
// Postgres store returns it.
func (s *Store) GetStackWithTemplates(ctx context.Context, tenantID domain.TenantID, id domain.StackID) (app.StackView, error) {
	stack, err := s.GetStack(ctx, tenantID, id)
	if err != nil {
		return app.StackView{}, err
	}
	active := map[domain.StackTemplateID]*domain.TemplateRun{}
	for _, run := range s.Runs {
		if run.TenantID == tenantID && !run.Status.Terminal() {
			active[run.StackTemplateID] = &run
		}
	}
	templates := []app.StackTemplateView{}
	for _, stackTemplate := range s.tenantStackTemplates(tenantID) {
		if stackTemplate.StackID == id {
			templates = append(templates, app.StackTemplateView{StackTemplate: stackTemplate, ActiveRun: active[stackTemplate.ID]})
		}
	}
	return app.StackView{Stack: stack, Templates: templates}, nil
}

// ListStacks reads visible as the store does: nil is every stack, and a
// non-nil slice only the stacks it names.
func (s *Store) ListStacks(_ context.Context, tenantID domain.TenantID, visible []domain.StackID) ([]domain.Stack, error) {
	var stacks []domain.Stack
	for _, stack := range s.Stacks {
		if stack.TenantID == tenantID && (visible == nil || slices.Contains(visible, stack.ID)) {
			stacks = append(stacks, stack)
		}
	}
	return sortNewestFirst(stacks, stackKey), nil
}

func (s *Store) ListStacksPage(ctx context.Context, tenantID domain.TenantID, visible []domain.StackID, after *app.StackPageCursor, limit int, words []string) ([]app.ListedStack, error) {
	if limit <= 0 {
		return nil, errors.New("fake: page limit must be positive")
	}
	stacks, err := s.ListStacks(ctx, tenantID, visible)
	if err != nil {
		return nil, err
	}
	page := []app.ListedStack{}
	for _, stack := range stacks {
		listed := app.ListedStack{Stack: stack, Activity: s.stackActivity(stack)}
		if hasWords(stack, words) && (after == nil || after.Before(listed.Position())) {
			page = append(page, listed)
		}
	}
	slices.SortFunc(page, func(a, b app.ListedStack) int {
		if a.Position().Before(b.Position()) {
			return -1
		}
		return 1
	})
	return page[:min(limit, len(page))], nil
}

// stackActivity works out what last happened on a stack from its runs, as
// migration 0066 did for the stacks there were. Nothing here records when a
// template changed, so it never says one did.
func (s *Store) stackActivity(stack domain.Stack) domain.StackActivity {
	activity := domain.StackActivity{Kind: domain.StackCreated, At: stack.CreatedAt}
	running := false
	for _, run := range s.Runs {
		if s.StackTemplates[run.StackTemplateID].StackID != stack.ID || run.TenantID != stack.TenantID {
			continue
		}
		at := run.CompletedAt
		if at.IsZero() {
			at = run.CreatedAt
		}
		if activity.Kind == domain.StackCreated || at.After(activity.At) {
			activity = domain.StackActivity{Kind: domain.StackRan, At: at}
		}
		running = running || run.Status.InProgress()
	}
	if running {
		activity.Kind = domain.StackRunning
	}
	return activity
}

// hasWords is the store's search: every word somewhere in the name, the slug or
// a tag.
func hasWords(stack domain.Stack, words []string) bool {
	texts := []string{stack.Name, stack.Slug}
	for key, value := range stack.Tags {
		texts = append(texts, key+":"+value)
	}
	for _, word := range words {
		if !slices.ContainsFunc(texts, func(text string) bool { return containsFold(text, word) }) {
			return false
		}
	}
	return true
}

func stackKey(stack domain.Stack) (time.Time, domain.StackID) { return stack.CreatedAt, stack.ID }

// sortNewestFirst orders rows as the store's lists do: created_at, then id,
// both descending. An empty list is an empty slice, as pgx collects one.
func sortNewestFirst[T any, ID ~string](rows []T, key func(T) (time.Time, ID)) []T {
	slices.SortFunc(rows, func(a, b T) int {
		aAt, aID := key(a)
		bAt, bID := key(b)
		return cmp.Or(bAt.Compare(aAt), cmp.Compare(bID, aID))
	})
	return append([]T{}, rows...)
}

// newestFirst is one page of sortNewestFirst, strictly after the cursor's
// pair, as the store's keyset queries read it.
func newestFirst[T any, ID ~string](rows []T, key func(T) (time.Time, ID), after *app.NewestFirstCursor[ID], limit int) ([]T, error) {
	if limit <= 0 {
		return nil, errors.New("fake: page limit must be positive")
	}
	page := []T{}
	for _, row := range sortNewestFirst(rows, key) {
		at, id := key(row)
		if after != nil && cmp.Or(at.Compare(after.CreatedAt), cmp.Compare(id, after.ID)) >= 0 {
			continue
		}
		if len(page) == limit {
			break
		}
		page = append(page, row)
	}
	return page, nil
}

// containsFold is ilike '%query%': an empty query matches everything.
func containsFold(value, query string) bool {
	return strings.Contains(strings.ToLower(value), strings.ToLower(query))
}

// Stack overview.

// ListTenantStackTemplates is every installed template of the tenant that is
// not destroyed, by stack then id.
func (s *Store) ListTenantStackTemplates(_ context.Context, tenantID domain.TenantID) ([]domain.StackTemplate, error) {
	return s.tenantStackTemplates(tenantID), nil
}

func (s *Store) ListStackTemplatesOn(_ context.Context, tenantID domain.TenantID, stackIDs []domain.StackID) ([]domain.StackTemplate, error) {
	return slices.DeleteFunc(s.tenantStackTemplates(tenantID), func(stackTemplate domain.StackTemplate) bool {
		return !slices.Contains(stackIDs, stackTemplate.StackID)
	}), nil
}

func (s *Store) tenantStackTemplates(tenantID domain.TenantID) []domain.StackTemplate {
	stackTemplates := []domain.StackTemplate{}
	for _, stackTemplate := range s.StackTemplates {
		if stackTemplate.TenantID == tenantID && stackTemplate.Lifecycle != domain.StackTemplateDestroyed {
			stackTemplates = append(stackTemplates, stackTemplate)
		}
	}
	slices.SortFunc(stackTemplates, func(a, b domain.StackTemplate) int {
		return cmp.Or(cmp.Compare(a.StackID, b.StackID), cmp.Compare(a.ID, b.ID))
	})
	return stackTemplates
}

// ListTemplateRunsByStatus is the tenant's runs in status. The store orders
// them newest first, which the attention list re-sorts; these come in no
// order, so a caller that relied on it would fail here first.
func (s *Store) ListTemplateRunsByStatus(_ context.Context, tenantID domain.TenantID, status domain.TemplateRunStatus) ([]domain.TemplateRun, error) {
	runs := []domain.TemplateRun{}
	for _, run := range s.Runs {
		if run.TenantID == tenantID && run.Status == status {
			runs = append(runs, run)
		}
	}
	return runs, nil
}

// ListLatestTemplateRuns is each stack template's newest run in the tenant,
// by creation then id, as the store's distinct on keeps it. Like the runs by
// status, they come in no order.
func (s *Store) ListLatestTemplateRuns(_ context.Context, tenantID domain.TenantID) ([]domain.TemplateRun, error) {
	latest := map[domain.StackTemplateID]domain.TemplateRun{}
	for _, run := range s.Runs {
		newest, seen := latest[run.StackTemplateID]
		if run.TenantID == tenantID && (!seen || cmp.Or(run.CreatedAt.Compare(newest.CreatedAt), cmp.Compare(run.ID, newest.ID)) > 0) {
			latest[run.StackTemplateID] = run
		}
	}
	return append([]domain.TemplateRun{}, slices.Collect(maps.Values(latest))...), nil
}

func (s *Store) ListLatestTemplateRunsOn(ctx context.Context, tenantID domain.TenantID, stackIDs []domain.StackID) ([]domain.TemplateRun, error) {
	runs, err := s.ListLatestTemplateRuns(ctx, tenantID)
	return slices.DeleteFunc(runs, func(run domain.TemplateRun) bool {
		return !slices.Contains(stackIDs, s.StackTemplates[run.StackTemplateID].StackID)
	}), err
}

// Plan changes.

// ListTemplateRunResourceChangesPage reads a run's changes after a position,
// up to limit. Changes are stored by run in position order. The tenant isn't
// checked: the service reads them only for a run it has just loaded in the
// tenant, so a check here would be code no caller reaches.
func (s *Store) ListTemplateRunResourceChangesPage(_ context.Context, _ domain.TenantID, runID domain.TemplateRunID, afterPosition int, limit int) ([]domain.PlanResourceChange, error) {
	page := []domain.PlanResourceChange{}
	for _, change := range s.Changes[runID] {
		if change.Position > afterPosition && len(page) < limit {
			page = append(page, change)
		}
	}
	return page, nil
}

// Stack templates.

func (s *Store) CreateStackTemplate(_ context.Context, stackTemplate domain.StackTemplate) error {
	s.StackTemplates[stackTemplate.ID] = stackTemplate
	return nil
}

// refusedByPostgres is the error Postgres answers, rather than no row, when a
// query binds text its UTF8 encoding can't hold: a NUL or invalid UTF-8
// (SQLSTATE 22021). The readers a path ID reaches first return it, so a test
// sees what such an ID does in production. It spells the rule out rather than
// call strval.StorableText, the predicate those tests are checking.
func refusedByPostgres(id string) error {
	if utf8.ValidString(id) && !strings.ContainsRune(id, 0) {
		return nil
	}
	return fmt.Errorf(`fake: invalid byte sequence for encoding "UTF8" in %q (SQLSTATE 22021)`, id)
}

func (s *Store) GetStackTemplate(_ context.Context, tenantID domain.TenantID, id domain.StackTemplateID) (domain.StackTemplate, error) {
	if err := refusedByPostgres(string(id)); err != nil {
		return domain.StackTemplate{}, err
	}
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

// ListStackTemplateCredentials orders as the Postgres store does: by install,
// then oldest first.
func (s *Store) ListStackTemplateCredentials(_ context.Context, tenantID domain.TenantID, stackID domain.StackID) ([]domain.Credential, error) {
	found := []domain.Credential{}
	for _, credential := range s.Credentials {
		if credential.TenantID == tenantID && s.listedInstall(tenantID, stackID, credential.StackTemplateID) {
			found = append(found, credential)
		}
	}
	slices.SortStableFunc(found, func(a, b domain.Credential) int {
		return cmp.Or(cmp.Compare(a.StackTemplateID, b.StackTemplateID), a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	return found, nil
}

// listedInstall says whether id is an install of the stack that its page
// still shows: one that is not destroyed.
func (s *Store) listedInstall(tenantID domain.TenantID, stackID domain.StackID, id domain.StackTemplateID) bool {
	stackTemplate, ok := s.StackTemplates[id]
	return id != "" && ok && stackTemplate.TenantID == tenantID && stackTemplate.StackID == stackID &&
		stackTemplate.Lifecycle != domain.StackTemplateDestroyed
}

// AWS connections, with the Postgres store's semantics: one per scope, a
// start replaces a waiting one and is refused beside a connected one, and
// confirming again keeps the first confirmation.

// awsConnectionOwner is the row's owner id in scope, or "" when the row
// belongs to the other scope.
func awsConnectionOwner(connection domain.AWSConnection, scope domain.CredentialScope) string {
	if scope == domain.CredentialScopeStackTemplate {
		return string(connection.StackTemplateID)
	}
	if connection.StackTemplateID != "" {
		return ""
	}
	return string(connection.StackID)
}

func (s *Store) awsConnectionIndex(tenantID domain.TenantID, scope domain.CredentialScope, ownerID string) int {
	return slices.IndexFunc(s.AWSConnections, func(connection domain.AWSConnection) bool {
		return connection.TenantID == tenantID && awsConnectionOwner(connection, scope) == ownerID
	})
}

func awsConnectionScope(connection domain.AWSConnection) (domain.CredentialScope, string) {
	if connection.StackTemplateID != "" {
		return domain.CredentialScopeStackTemplate, string(connection.StackTemplateID)
	}
	return domain.CredentialScopeStack, string(connection.StackID)
}

func (s *Store) PutWaitingAWSConnection(_ context.Context, connection domain.AWSConnection) (domain.AWSConnection, error) {
	// Postgres refuses a row with no owner or two (aws_connections_one_owner).
	if (connection.StackID == "") == (connection.StackTemplateID == "") {
		return domain.AWSConnection{}, fmt.Errorf("aws connection %s: exactly one of stack and stack template", connection.ID)
	}
	connection.Status = domain.AWSConnectionWaiting
	connection.ConnectedBy = ""
	connection.ConnectedAt = time.Time{}
	scope, owner := awsConnectionScope(connection)
	i := s.awsConnectionIndex(connection.TenantID, scope, owner)
	if i < 0 {
		s.AWSConnections = append(s.AWSConnections, connection)
		return connection, nil
	}
	if s.AWSConnections[i].Status == domain.AWSConnectionConnected {
		return domain.AWSConnection{}, app.ErrAWSConnectionExists
	}
	connection.ID = s.AWSConnections[i].ID
	s.AWSConnections[i] = connection
	return connection, nil
}

func (s *Store) ConfirmAWSConnection(_ context.Context, tenantID domain.TenantID, scope domain.CredentialScope, ownerID string, by domain.UserID, at time.Time) (domain.AWSConnection, error) {
	i := s.awsConnectionIndex(tenantID, scope, ownerID)
	if i < 0 {
		return domain.AWSConnection{}, app.ErrNotFound
	}
	if s.AWSConnections[i].Status != domain.AWSConnectionConnected {
		s.AWSConnections[i].Status = domain.AWSConnectionConnected
		s.AWSConnections[i].ConnectedBy = by
		s.AWSConnections[i].ConnectedAt = at
	}
	provider := string(tenantID) + "/" + s.AWSConnections[i].AccountID
	if !slices.Contains(s.IdentityProviders, provider) {
		s.IdentityProviders = append(s.IdentityProviders, provider)
	}
	return s.AWSConnections[i], nil
}

func (s *Store) DeleteAWSConnection(_ context.Context, tenantID domain.TenantID, scope domain.CredentialScope, ownerID string) error {
	i := s.awsConnectionIndex(tenantID, scope, ownerID)
	if i < 0 {
		return app.ErrNotFound
	}
	s.AWSConnections = slices.Delete(s.AWSConnections, i, i+1)
	return nil
}

func (s *Store) DeleteWaitingAWSConnection(_ context.Context, tenantID domain.TenantID, scope domain.CredentialScope, ownerID string) error {
	i := s.awsConnectionIndex(tenantID, scope, ownerID)
	if i < 0 {
		return app.ErrNotFound
	}
	if s.AWSConnections[i].Status == domain.AWSConnectionConnected {
		return app.ErrAWSConnectionExists
	}
	s.AWSConnections = slices.Delete(s.AWSConnections, i, i+1)
	return nil
}

func (s *Store) GetAWSConnection(_ context.Context, tenantID domain.TenantID, scope domain.CredentialScope, ownerID string) (domain.AWSConnection, error) {
	i := s.awsConnectionIndex(tenantID, scope, ownerID)
	if i < 0 {
		return domain.AWSConnection{}, app.ErrNotFound
	}
	return s.AWSConnections[i], nil
}

func (s *Store) ListStackTemplateAWSConnections(_ context.Context, tenantID domain.TenantID, stackID domain.StackID) ([]domain.AWSConnection, error) {
	found := []domain.AWSConnection{}
	for _, connection := range s.AWSConnections {
		if connection.TenantID == tenantID && s.listedInstall(tenantID, stackID, connection.StackTemplateID) {
			found = append(found, connection)
		}
	}
	slices.SortFunc(found, func(a, b domain.AWSConnection) int { return cmp.Compare(a.StackTemplateID, b.StackTemplateID) })
	return found, nil
}

func (s *Store) AWSAccountHasIdentityProvider(_ context.Context, tenantID domain.TenantID, accountID string) (bool, error) {
	return slices.Contains(s.IdentityProviders, string(tenantID)+"/"+accountID), nil
}

// Template runs.

// CreateTemplateRun refuses a second unfinished run of one stack template, as
// the Postgres store's template_runs_in_flight_idx does.
func (s *Store) CreateTemplateRun(ctx context.Context, run domain.TemplateRun) (int, error) {
	if _, err := s.GetTemplateRunInFlight(ctx, run.TenantID, run.StackTemplateID); !errors.Is(err, app.ErrNotFound) {
		return 0, app.ErrTemplateRunInFlight
	}
	run.RunNumber = len(s.Runs) + 1
	s.Runs[run.ID] = run
	return run.RunNumber, nil
}

func (s *Store) GetTemplateRun(_ context.Context, tenantID domain.TenantID, id domain.TemplateRunID) (domain.TemplateRun, error) {
	if err := refusedByPostgres(string(id)); err != nil {
		return domain.TemplateRun{}, err
	}
	run, ok := s.Runs[id]
	if !ok || run.TenantID != tenantID {
		return domain.TemplateRun{}, app.ErrNotFound
	}
	return run, nil
}

// runsOf is one stack template's runs, newest first by run number, the order
// every read of them below goes in.
func (s *Store) runsOf(tenantID domain.TenantID, id domain.StackTemplateID) []domain.TemplateRun {
	var runs []domain.TemplateRun
	for _, run := range s.Runs {
		if run.TenantID == tenantID && run.StackTemplateID == id {
			runs = append(runs, run)
		}
	}
	slices.SortFunc(runs, func(a, b domain.TemplateRun) int { return b.RunNumber - a.RunNumber })
	return runs
}

func (s *Store) GetTemplateRunInFlight(_ context.Context, tenantID domain.TenantID, id domain.StackTemplateID) (domain.TemplateRun, error) {
	for _, run := range s.runsOf(tenantID, id) {
		if !run.Status.Terminal() {
			return run, nil
		}
	}
	return domain.TemplateRun{}, app.ErrNotFound
}

// ListLatestFailedDestroys is each named stack template's newest failed
// destroy, for the templates that have one. The order is the store's
// business, not a promise: callers map the runs by template.
func (s *Store) ListLatestFailedDestroys(_ context.Context, tenantID domain.TenantID, ids []domain.StackTemplateID) ([]domain.TemplateRun, error) {
	destroys := []domain.TemplateRun{}
	for _, id := range ids {
		for _, run := range s.runsOf(tenantID, id) {
			if run.Operation == domain.OperationDestroy && run.Status == domain.TemplateRunFailed {
				destroys = append(destroys, run)
				break
			}
		}
	}
	return destroys, nil
}

// ListTemplateRunsPage is the first page of one stack template's runs,
// newest first.
// No test pages runs, so a cursor is refused rather than guessed at.
func (s *Store) ListTemplateRunsPage(_ context.Context, tenantID domain.TenantID, id domain.StackTemplateID, beforeRunNumber, limit int) ([]domain.TemplateRun, error) {
	if beforeRunNumber != 0 {
		return nil, ErrUnused
	}
	if limit <= 0 {
		return nil, errors.New("fake: page limit must be positive")
	}
	runs := s.runsOf(tenantID, id)
	return append([]domain.TemplateRun{}, runs[:min(limit, len(runs))]...), nil
}

func (s *Store) GetTemplateRunByNumber(_ context.Context, tenantID domain.TenantID, id domain.StackTemplateID, runNumber int) (domain.TemplateRun, error) {
	for _, run := range s.Runs {
		if run.TenantID == tenantID && run.StackTemplateID == id && run.RunNumber == runNumber {
			return run, nil
		}
	}
	return domain.TemplateRun{}, app.ErrNotFound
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

// ListTemplateRunExecutions says a run has none with an empty slice, not nil,
// like the Postgres store.
func (s *Store) ListTemplateRunExecutions(_ context.Context, _ domain.TenantID, runID domain.TemplateRunID) ([]domain.TemplateRunWorkflowExecution, error) {
	return append([]domain.TemplateRunWorkflowExecution{}, s.Executions[runID]...), nil
}

func (s *Store) DiscardTemplateRun(_ context.Context, discard domain.TemplateRunDiscard) (bool, error) {
	run, ok := s.Runs[discard.RunID]
	if !ok || (run.Status != domain.TemplateRunWaitingApproval && run.Status != domain.TemplateRunApproved) {
		return false, nil
	}
	run.DiscardedBy = discard.RequestedBy
	s.Runs[run.ID] = withStatus(run, domain.TemplateRunCanceled)
	return true, nil
}

func (s *Store) EndTemplateRun(_ context.Context, end domain.TemplateRunEnd) (bool, error) {
	run, ok := s.Runs[end.RunID]
	if !ok || (run.Status != domain.TemplateRunQueued && run.Status != domain.TemplateRunRunning) {
		return false, nil
	}
	s.Runs[run.ID] = withStatus(run, domain.TemplateRunFailed)
	s.Ends = append(s.Ends, end)
	for i, log := range s.Logs {
		if log.TenantID == end.TenantID && log.RunID == end.RunID && log.State == domain.TemplateRunLogLive {
			s.Logs[i].State, s.Logs[i].LostReason = domain.TemplateRunLogLost, domain.LogLostRunTerminated
		}
	}
	return true, nil
}

// Templates and revisions.

// CreateTemplate finds the template of the same repository and root path, as
// the store's identity index does, whatever ref it follows.
func (s *Store) CreateTemplate(_ context.Context, template domain.Template) (domain.Template, error) {
	for _, stored := range s.Templates {
		if stored.TenantID == template.TenantID && stored.RepoOwner == template.RepoOwner &&
			stored.RepoName == template.RepoName && stored.RootPath == template.RootPath {
			return stored, nil
		}
	}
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

func (s *Store) ListTemplatesPage(_ context.Context, tenantID domain.TenantID, after *app.TemplateCursor, limit int) ([]domain.Template, error) {
	var templates []domain.Template
	for _, template := range s.Templates {
		if template.TenantID == tenantID {
			templates = append(templates, template)
		}
	}
	return newestFirst(templates, func(template domain.Template) (time.Time, domain.TemplateID) { return template.CreatedAt, template.ID }, after, limit)
}

// ListAllTemplates orders templates as the store does: by repository, then id.
func (s *Store) ListAllTemplates(context.Context) ([]domain.Template, error) {
	templates := slices.Collect(maps.Values(s.Templates))
	slices.SortFunc(templates, func(a, b domain.Template) int {
		return cmp.Or(cmp.Compare(a.RepoOwner, b.RepoOwner), cmp.Compare(a.RepoName, b.RepoName), cmp.Compare(a.ID, b.ID))
	})
	return templates, nil
}

func (s *Store) ListTemplateRevisionsBySourcePage(_ context.Context, tenantID domain.TenantID, id domain.TemplateID, after *app.TemplateRevisionCursor, limit int) ([]domain.TemplateRevision, error) {
	var revisions []domain.TemplateRevision
	for _, revision := range s.Revisions {
		if revision.TenantID == tenantID && revision.TemplateID == id {
			revisions = append(revisions, revision)
		}
	}
	return newestFirst(revisions, revisionKey, after, limit)
}

func revisionKey(revision domain.TemplateRevision) (time.Time, domain.TemplateRevisionID) {
	return revision.CreatedAt, revision.ID
}

func (s *Store) GetTemplateRevision(_ context.Context, tenantID domain.TenantID, id domain.TemplateRevisionID) (domain.TemplateRevision, error) {
	revision, ok := s.Revisions[id]
	if !ok || revision.TenantID != tenantID {
		return domain.TemplateRevision{}, app.ErrNotFound
	}
	return revision, nil
}

func (s *Store) ListTemplateRevisionsByID(_ context.Context, tenantID domain.TenantID, ids []domain.TemplateRevisionID) ([]domain.TemplateRevision, error) {
	var revisions []domain.TemplateRevision
	for _, id := range ids {
		if revision, ok := s.Revisions[id]; ok && revision.TenantID == tenantID {
			revisions = append(revisions, revision)
		}
	}
	return revisions, nil
}

// GetTemplateRevisionVariables answers a revision the tenant doesn't have as
// ErrNotFound, and one that declares none with an empty list.
func (s *Store) GetTemplateRevisionVariables(ctx context.Context, tenantID domain.TenantID, id domain.TemplateRevisionID) ([]domain.TemplateVariable, error) {
	if _, err := s.GetTemplateRevision(ctx, tenantID, id); err != nil {
		return nil, err
	}
	return append([]domain.TemplateVariable{}, s.Variables[id]...), nil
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

// ListTemplateRunLogs lists a run's logs in the order they were stored,
// which the store orders as they ran: the tests store them that way.
func (s *Store) ListTemplateRunLogs(_ context.Context, tenantID domain.TenantID, runID domain.TemplateRunID) ([]domain.TemplateRunLog, error) {
	logs := []domain.TemplateRunLog{}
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

// SearchUsers matches display name or email, case folded, ordered by display
// name then sub. Users are not a tenant's: the store's users table has no
// tenant column. No test pages a search, so a cursor is refused.
func (s *Store) SearchUsers(_ context.Context, query string, after *app.UserCursor, limit int) ([]app.UserProfile, error) {
	if after != nil {
		return nil, ErrUnused
	}
	var matches []app.UserProfile
	for _, user := range s.Users {
		if containsFold(user.DisplayName, query) || containsFold(user.Email, query) {
			matches = append(matches, user)
		}
	}
	order := func(a, b app.UserProfile) int {
		return cmp.Or(cmp.Compare(a.DisplayName, b.DisplayName), cmp.Compare(a.Sub, b.Sub))
	}
	slices.SortFunc(matches, order)
	return append([]app.UserProfile{}, matches[:min(limit, len(matches))]...), nil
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
func (ids *IDs) NewAWSConnectionID() domain.AWSConnectionID {
	return domain.AWSConnectionID(ids.next("conn"))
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
	require.NoError(t, bootstrap.SeedCatalog(context.Background(), auth, Tenant, nil))

	s := NewStore()
	cipher := &Cipher{sealed: map[string]string{}}
	workflows := &Workflows{}
	ids := &IDs{}
	service := app.NewService(app.Service{
		Authorization:            auth,
		Work:                     s,
		Stacks:                   s,
		StackOverview:            s,
		StackTemplates:           s,
		Credentials:              s,
		AWSConnections:           s,
		CredentialCipher:         cipher,
		TemplateRuns:             s,
		TemplateRevisionMetadata: s,
		TemplateRevisions:        s,
		Templates:                s,
		StackTemplateInstaller:   s,
		TemplateRunLogs:          s,
		TemplateRunLogMetadata:   s,
		PlanChanges:              s,
		Workflows:                workflows,
		StackIDs:                 ids,
		StackTemplateIDs:         ids,
		CredentialIDs:            ids,
		AWSConnectionIDs:         ids,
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
	w.GrantOn(sub, StackID, relation)
}

// GrantOn gives sub relation on any stack, the fixture's or another.
func (w *World) GrantOn(sub string, stackID domain.StackID, relation authorization.Relation) {
	w.t.Helper()
	grant, err := authorization.NewGrant(SubjectOf(w.t, sub), StackObjectOf(w.t, stackID), relation)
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
	return StackObjectOf(t, StackID)
}

func StackObjectOf(t *testing.T, id domain.StackID) authorization.Object {
	t.Helper()
	object, err := authorization.ObjectFromID(authorization.TypeStack, string(id))
	require.NoError(t, err)
	return object
}

// GivenStack stores the fixture's stack, created two days before the fixed
// clock's now.
func (w *World) GivenStack() {
	w.t.Helper()
	w.GivenStackIn(Tenant, StackID, "Payments", Now.Add(-48*time.Hour))
}

// GivenStackIn stores a stack of tenantID, its slug its name lowercased, and
// links it to the platform and to its tenant's template catalog, as CreateStack
// does, so platform roles reach it and its people read the templates. There is
// one platform for the whole deployment, so a stack of another tenant is linked
// to the same one.
func (w *World) GivenStackIn(tenantID domain.TenantID, id domain.StackID, name string, createdAt time.Time) {
	w.t.Helper()
	stack := domain.Stack{ID: id, TenantID: tenantID, Name: name, Slug: strings.ToLower(name), Status: domain.StackStatusReady, CreatedAt: createdAt}
	w.Store.Stacks[id] = stack
	parent, err := authorization.NewStructuralRelationship(authorization.PlatformSubject, StackObjectOf(w.t, id), authorization.RelationParent)
	require.NoError(w.t, err)
	require.NoError(w.t, w.Auth.Grant(context.Background(), parent))
	require.NoError(w.t, bootstrap.SeedCatalog(context.Background(), w.Auth, tenantID, []domain.Stack{stack}))
}

// GivenRevision stores an active revision of the fixture's template with the
// given variables, recorded three days before the fixed clock's now, on
// commit abc123 ("Add the network").
func (w *World) GivenRevision(id domain.TemplateRevisionID, variables ...domain.TemplateVariable) {
	w.Store.Revisions[id] = domain.TemplateRevision{
		ID: id, TenantID: Tenant, TemplateID: TemplateID, Name: "network",
		RepoOwner: "acme", RepoName: "infra", SourceRef: SourceRef, ResolvedCommitSHA: CommitSHA, CommitSubject: CommitSubject,
		RootPath: ".", Status: domain.TemplateRevisionActive, CreatedAt: Now.Add(-72 * time.Hour),
	}
	variables = slices.Clone(variables)
	for i := range variables {
		variables[i].TemplateRevisionID = id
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
	// Registered four days before the fixed clock's now, and named by rev-2,
	// its latest revision, a day later, as the store reads it back.
	w.Store.Templates[TemplateID] = domain.Template{
		ID: TemplateID, TenantID: Tenant, RepoOwner: "acme", RepoName: "infra", SourceRef: SourceRef, RootPath: ".",
		Name: "network", LatestTemplateRevisionID: RevisionID, LatestCommitSHA: CommitSHA, LatestCommitSubject: CommitSubject,
		CreatedAt: Now.Add(-96 * time.Hour),
	}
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
		ResolvedCommitSHA:  CommitSHA,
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
	w.Store.Runs[RunID] = withStatus(w.Store.Runs[RunID], status)
}

// withStatus is run in status, keeping the store's rule that a run has a
// completion time exactly while its status is final (migration 0056): one
// that ends here ends now.
func withStatus(run domain.TemplateRun, status domain.TemplateRunStatus) domain.TemplateRun {
	run.Status = status
	run.CompletedAt = time.Time{}
	if status.Terminal() {
		run.CompletedAt = Now
	}
	return run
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
