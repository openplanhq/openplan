package app

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vishu42/openplan/internal/authentication"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/logging"
	"github.com/vishu42/openplan/internal/queue"
	"github.com/vishu42/openplan/internal/runner"
	"github.com/vishu42/openplan/internal/workloadidentity"
)

var (
	ErrUnauthenticated                    = errors.New("unauthenticated")
	ErrInvalidCommand                     = errors.New("invalid command")
	ErrDuplicateStackSlug                 = errors.New("duplicate stack slug")
	ErrDuplicateStackTemplateKey          = errors.New("duplicate stack template key")
	ErrNotFound                           = errors.New("not found")
	ErrRevisionNotInstallable             = errors.New("template is not installable")
	ErrStackTemplateConfigInvalid         = errors.New("stack template config is invalid")
	ErrStackTemplateRevisionNotChangeable = errors.New("stack template revision can't change")
	ErrStackTemplateNotEditable           = errors.New("stack template config cannot be edited")
	ErrStackTemplateNotRunnable           = errors.New("stack template is not runnable")
	ErrStackTemplatePlanStale             = errors.New("stack template plan does not match desired state")
	ErrTemplateRunInFlight                = errors.New("a run is already in flight for this stack template")
	ErrRunNotApprovable                   = errors.New("run is not approvable")
	ErrRunNotDiscardable                  = errors.New("run has no plan waiting to discard")
	// ErrRunNotEndable refuses ending a run that is not queued or running:
	// a plan waiting for approval is discarded, and a finished run is over.
	ErrRunNotEndable = errors.New("run is not queued or running")
	// ErrRunWorkflowRunning refuses ending a run whose workflow Temporal
	// still runs: that workflow will end the run itself, or an operator
	// terminates it there first.
	ErrRunWorkflowRunning = errors.New("run's workflow is still running")
	// ErrWorkflowsUnavailable is Temporal not answering, so whether a run's
	// workflow is gone cannot be known.
	ErrWorkflowsUnavailable            = errors.New("workflows cannot be reached")
	ErrLastOwner                       = errors.New("cannot remove the last stack owner")
	ErrLastAdmin                       = errors.New("cannot remove the last platform admin")
	ErrCredentialNameInvalid           = errors.New("credential name is invalid")
	ErrDuplicateCredentialName         = errors.New("duplicate credential name")
	ErrCredentialEncryptionUnavailable = errors.New("credential encryption is unavailable")
	// ErrAWSConnectionExists refuses starting a connection where one is
	// connected: a connection is never edited, so disconnect it first.
	ErrAWSConnectionExists = errors.New("aws connection already connected")
	// ErrTemplateInUse refuses deleting a template while a stack has an
	// install of it that isn't destroyed.
	ErrTemplateInUse = errors.New("template is installed in a stack")
	// ErrStackInUse refuses deleting a stack while an install in it isn't
	// destroyed, or has a run unfinished.
	ErrStackInUse = errors.New("stack has installs that are not destroyed")
	// ErrTemplateRunLogLive and ErrTemplateRunLogLost refuse a log body that
	// is not in the object store: one still being written, or one that
	// never will be.
	ErrTemplateRunLogLive = errors.New("template run log is still live")
	ErrTemplateRunLogLost = errors.New("template run log was lost")
)

// ErrForbidden indicates an authenticated actor lacks permission for an operation.
var ErrForbidden = errors.New("forbidden")

// NewestFirstCursor is a position in a list ordered newest first: the
// created_at and id of the last item a page held.
type NewestFirstCursor[ID ~string] struct {
	CreatedAt time.Time `json:"created_at"`
	ID        ID        `json:"id"`
}

func (cursor NewestFirstCursor[ID]) Valid() bool {
	return !cursor.CreatedAt.IsZero() && cursor.ID != ""
}

// ListedStack is a stack as the list of stacks orders it.
type ListedStack struct {
	domain.Stack
	Activity domain.StackActivity
}

// StackPageCursor is a position in the stacks list: those that are running
// come first, and in each part the last active comes first.
type StackPageCursor struct {
	Running        bool           `json:"running"`
	LastActivityAt time.Time      `json:"last_activity_at"`
	ID             domain.StackID `json:"id"`
}

func (cursor StackPageCursor) Valid() bool {
	return !cursor.LastActivityAt.IsZero() && cursor.ID != ""
}

// Before reports whether a stack at cursor is listed before one at other.
func (cursor StackPageCursor) Before(other StackPageCursor) bool {
	if cursor.Running != other.Running {
		return cursor.Running
	}
	if !cursor.LastActivityAt.Equal(other.LastActivityAt) {
		return cursor.LastActivityAt.After(other.LastActivityAt)
	}
	return cursor.ID > other.ID
}

// Position is where in the stacks list the stack is.
func (stack ListedStack) Position() StackPageCursor {
	return StackPageCursor{Running: stack.Activity.Kind == domain.StackRunning, LastActivityAt: stack.Activity.At, ID: stack.ID}
}

type (
	// TemplateRevisionCursor is a position in a template's revisions list.
	TemplateRevisionCursor = NewestFirstCursor[domain.TemplateRevisionID]
	// TemplateCursor is a position in the templates list.
	TemplateCursor = NewestFirstCursor[domain.TemplateID]
)

// TxRepo is the transaction-scoped repository surface handed to a unit of
// work. It is deliberately tiny and grows only when a new dual-write point
// appears; every other repository method keeps opening its own transaction.
type TxRepo interface {
	CreateStack(ctx context.Context, stack domain.Stack) error
	// HoldStack keeps the stack from being deleted until the transaction
	// ends, for a write that adds something to it. It is ErrNotFound when the
	// tenant has no such stack, or it has been deleted.
	HoldStack(ctx context.Context, tenantID domain.TenantID, stackID domain.StackID) error
	// DeleteStack deletes the stack with its Environment entries and AWS
	// connections, its installs' included, and keeps its installs and their
	// runs as history. It is a StackInUseError while an install that was, or
	// may have been, applied isn't destroyed or a run is unfinished, and
	// ErrNotFound when the tenant has no such stack, or it has been deleted
	// already.
	DeleteStack(ctx context.Context, stack domain.StackDelete) error
	// CreateTemplate stores the template unless one of its repository and
	// root path already exists, and returns whichever is stored, so
	// registering a path twice, on any refs, lands on one template.
	CreateTemplate(ctx context.Context, template domain.Template) (domain.Template, error)
	// ChangeTemplateRef points the template at another ref of its
	// repository and returns it as stored. It is ErrNotFound when the tenant
	// has no such template.
	ChangeTemplateRef(ctx context.Context, tenantID domain.TenantID, id domain.TemplateID, sourceRef string) (domain.Template, error)
	AppendAuditEvent(ctx context.Context, event domain.SecurityAuditEvent) error
	// TakePlatformRoleTurn waits until no other transaction that took the turn
	// is open, and keeps the next one waiting until this one ends. A change of
	// platform roles takes it before it reads who holds them.
	TakePlatformRoleTurn(ctx context.Context) error
	// CreateTemplateRun stores the run and returns its number. It is
	// ErrTemplateRunInFlight while another run of the stack template is,
	// ErrNotFound when the tenant has no such stack template, and
	// ErrStackTemplateNotRunnable when its lifecycle doesn't let the run
	// start. The last two are found after the run is written, so a refusal
	// must roll the transaction back.
	CreateTemplateRun(ctx context.Context, run domain.TemplateRun) (int, error)
	CreateTemplateSync(ctx context.Context, templateSync domain.TemplateSync) error
	ApproveTemplateRun(ctx context.Context, approval domain.TemplateRunApproval) error
	// DiscardTemplateRun discards a run waiting for approval, or approved but
	// not yet claimed by its apply, and reports whether it did.
	DiscardTemplateRun(ctx context.Context, discard domain.TemplateRunDiscard) (bool, error)
	// EndTemplateRun ends a queued or running run as failed, by an
	// operator's hand, and reports whether it did. Its live logs end lost,
	// with LogLostRunTerminated.
	EndTemplateRun(ctx context.Context, end domain.TemplateRunEnd) (bool, error)
}

// UnitOfWork commits a domain write and a queued intent atomically. This is
// what makes the queue an outbox rather than a second system to dual-write to.
type UnitOfWork interface {
	InTx(ctx context.Context, fn func(context.Context, TxRepo, queue.Enqueuer) error) error
}

// StackRepository persists and reads tenant-owned stacks.
type StackRepository interface {
	CreateStack(ctx context.Context, stack domain.Stack) error
	GetStack(ctx context.Context, tenantID domain.TenantID, stackID domain.StackID) (domain.Stack, error)
	GetStackWithTemplates(ctx context.Context, tenantID domain.TenantID, stackID domain.StackID) (StackView, error)
	ListStacks(ctx context.Context, tenantID domain.TenantID) ([]domain.Stack, error)
	// ListStacksPage returns up to limit stacks after the cursor, in the order
	// StackPageCursor.Before gives. With words, only stacks that have every one
	// of them, each anywhere in the name, the slug or a tag written key:value,
	// case-insensitively.
	ListStacksPage(ctx context.Context, tenantID domain.TenantID, after *StackPageCursor, limit int, words []string) ([]ListedStack, error)
}

// StackTemplateRepository reads installed template state for use cases.
type StackTemplateRepository interface {
	GetStackTemplate(ctx context.Context, tenantID domain.TenantID, id domain.StackTemplateID) (domain.StackTemplate, error)
	UpdateStackTemplateConfig(ctx context.Context, tenantID domain.TenantID, id domain.StackTemplateID, configJSON json.RawMessage) (domain.StackTemplate, error)
	UpdateStackTemplateDesiredRevision(ctx context.Context, tenantID domain.TenantID, id domain.StackTemplateID, templateRevisionID domain.TemplateRevisionID, configJSON json.RawMessage) (domain.StackTemplate, error)
}

// CredentialRepository persists encrypted, scope-owned Terraform credentials.
type CredentialRepository interface {
	CreateCredential(ctx context.Context, credential domain.Credential) error
	ListCredentials(ctx context.Context, tenantID domain.TenantID, scope domain.CredentialScope, ownerID string) ([]domain.Credential, error)
	DeleteCredential(ctx context.Context, tenantID domain.TenantID, id domain.CredentialID) error
	ListCredentialsForStackTemplate(ctx context.Context, tenantID domain.TenantID, stackTemplateID domain.StackTemplateID) ([]domain.Credential, error)
	// ListStackTemplateCredentials returns the credentials of every install
	// in the stack that is not destroyed, by install, oldest first within one.
	ListStackTemplateCredentials(ctx context.Context, tenantID domain.TenantID, stackID domain.StackID) ([]domain.Credential, error)
}

// AWSConnectionRepository persists AWS connections, one per stack and one per
// install connected on its own. A scope is a CredentialScope and its owner's id.
type AWSConnectionRepository interface {
	PutWaitingAWSConnection(ctx context.Context, connection domain.AWSConnection) (domain.AWSConnection, error)
	ConfirmAWSConnection(ctx context.Context, tenantID domain.TenantID, scope domain.CredentialScope, ownerID string, by domain.UserID, at time.Time) (domain.AWSConnection, error)
	DeleteAWSConnection(ctx context.Context, tenantID domain.TenantID, scope domain.CredentialScope, ownerID string) error
	DeleteWaitingAWSConnection(ctx context.Context, tenantID domain.TenantID, scope domain.CredentialScope, ownerID string) error
	GetAWSConnection(ctx context.Context, tenantID domain.TenantID, scope domain.CredentialScope, ownerID string) (domain.AWSConnection, error)
	AWSAccountHasIdentityProvider(ctx context.Context, tenantID domain.TenantID, accountID string) (bool, error)
	// ListStackTemplateAWSConnections returns the connections, waiting or
	// connected, of the stack's installs that are not destroyed, by install.
	ListStackTemplateAWSConnections(ctx context.Context, tenantID domain.TenantID, stackID domain.StackID) ([]domain.AWSConnection, error)
}

// CredentialCipher protects credential values before persistence, and opens
// the ones that are not sensitive so they can be shown back.
type CredentialCipher interface {
	Encrypt(string) (string, error)
	Decrypt(string) (string, error)
}

// TemplateRunRepository persists TemplateRun records and run decisions.
type TemplateRunRepository interface {
	CreateTemplateRun(ctx context.Context, run domain.TemplateRun) (int, error)
	GetTemplateRun(ctx context.Context, tenantID domain.TenantID, runID domain.TemplateRunID) (domain.TemplateRun, error)
	// ListTemplateRuns returns tenant-owned runs for one stack template, most recent first.
	ListTemplateRuns(ctx context.Context, tenantID domain.TenantID, stackTemplateID domain.StackTemplateID) ([]domain.TemplateRun, error)
	// ListTemplateRunsPage returns up to limit runs numbered below
	// beforeRunNumber, newest first; 0 starts from the newest.
	ListTemplateRunsPage(ctx context.Context, tenantID domain.TenantID, stackTemplateID domain.StackTemplateID, beforeRunNumber, limit int) ([]domain.TemplateRun, error)
	// GetTemplateRunByNumber reads a run by its number within its stack template.
	GetTemplateRunByNumber(ctx context.Context, tenantID domain.TenantID, stackTemplateID domain.StackTemplateID, runNumber int) (domain.TemplateRun, error)
	// ApproveTemplateRun records approval only when the tenant-owned run is waiting for approval.
	ApproveTemplateRun(ctx context.Context, approval domain.TemplateRunApproval) error
	// ListTemplateRunExecutions returns the workflow executions that carried a
	// run, with their steps, in the order they started.
	ListTemplateRunExecutions(ctx context.Context, tenantID domain.TenantID, runID domain.TemplateRunID) ([]domain.TemplateRunWorkflowExecution, error)
}

// TemplateRevisionRepository persists immutable template metadata and inferred variables.
type TemplateRevisionRepository interface {
	// ListTemplateRevisionsByID returns the tenant's revisions among ids, in no
	// particular order, leaving out an id the tenant has no revision for.
	ListTemplateRevisionsByID(ctx context.Context, tenantID domain.TenantID, ids []domain.TemplateRevisionID) ([]domain.TemplateRevision, error)
	GetTemplateRevisionVariables(ctx context.Context, tenantID domain.TenantID, templateRevisionID domain.TemplateRevisionID) ([]domain.TemplateVariable, error)
}

// TemplateRepository reads templates and the revisions their syncs
// recorded, and deletes templates.
type TemplateRepository interface {
	GetTemplate(ctx context.Context, tenantID domain.TenantID, id domain.TemplateID) (domain.Template, error)
	// DeleteTemplate deletes the template with its revisions and syncs.
	// It is ErrTemplateInUse while an install that isn't destroyed names it,
	// and ErrNotFound when the tenant has no such template.
	DeleteTemplate(ctx context.Context, tenantID domain.TenantID, id domain.TemplateID) error
	// ListTemplatesPage returns up to limit templates after the cursor,
	// newest first.
	ListTemplatesPage(ctx context.Context, tenantID domain.TenantID, after *TemplateCursor, limit int) ([]domain.Template, error)
	// ListAllTemplates returns every tenant's templates, one repository's
	// together.
	ListAllTemplates(ctx context.Context) ([]domain.Template, error)
	// ListTemplateRevisionsBySourcePage returns up to limit of one template's
	// revisions after the cursor, newest first; none for an unknown template.
	ListTemplateRevisionsBySourcePage(ctx context.Context, tenantID domain.TenantID, templateID domain.TemplateID, after *TemplateRevisionCursor, limit int) ([]domain.TemplateRevision, error)
}

// TemplateRevisionMetadataRepository reads immutable template metadata.
type TemplateRevisionMetadataRepository interface {
	GetTemplateRevision(ctx context.Context, tenantID domain.TenantID, templateRevisionID domain.TemplateRevisionID) (domain.TemplateRevision, error)
}

// TemplateRunLogReader reads persisted log bodies for tenant-owned TemplateRuns.
type TemplateRunLogReader interface {
	ReadTemplateRunLog(ctx context.Context, log domain.TemplateRunLog) ([]byte, error)
}

// TemplateRunLogRepository reads persisted log metadata for tenant-owned TemplateRuns.
type TemplateRunLogRepository interface {
	GetTemplateRunLog(ctx context.Context, tenantID domain.TenantID, runID domain.TemplateRunID, name string) (domain.TemplateRunLog, error)
	ListTemplateRunLogs(ctx context.Context, tenantID domain.TenantID, runID domain.TemplateRunID) ([]domain.TemplateRunLog, error)
}

// WorkflowDispatcher starts workflows and sends workflow signals.
type WorkflowDispatcher interface {
	StartTemplatePlan(ctx context.Context, input domain.TemplateRunWorkflowInput) error
	StartTemplateSync(ctx context.Context, input domain.TemplateSyncWorkflowInput) error
	// StartTemplateApply starts the workflow that applies an approved run's
	// saved plan.
	StartTemplateApply(ctx context.Context, input domain.TemplateRunWorkflowInput) error
	// DescribeTemplateRunWorkflows reports what Temporal holds for the run's
	// plan and apply workflows. A workflow Temporal does not have is absent,
	// not an error; an error means Temporal could not be asked.
	DescribeTemplateRunWorkflows(ctx context.Context, tenantID domain.TenantID, runID domain.TemplateRunID) ([]domain.TemplateRunWorkflow, error)
}

// AuditRepository appends security audit events. It exposes no update or
// delete methods, enforcing append-only semantics through the interface.
type AuditRepository interface {
	AppendAuditEvent(ctx context.Context, event domain.SecurityAuditEvent) error
}

// TemplateRunIDGenerator creates TemplateRun identifiers.
type TemplateRunIDGenerator interface {
	NewTemplateRunID() domain.TemplateRunID
}

// TemplateIDGenerator creates Template identifiers.
type TemplateIDGenerator interface {
	NewTemplateID() domain.TemplateID
}

// TemplateSyncIDGenerator creates TemplateSync identifiers.
type TemplateSyncIDGenerator interface {
	NewTemplateSyncID() domain.TemplateSyncID
}

// StackIDGenerator creates Stack identifiers.
type StackIDGenerator interface {
	NewStackID() domain.StackID
}

// StackTemplateInstaller persists installed stack templates.
type StackTemplateInstaller interface {
	CreateStackTemplate(ctx context.Context, stackTemplate domain.StackTemplate) error
}

// StackTemplateIDGenerator creates StackTemplate identifiers.
type StackTemplateIDGenerator interface {
	NewStackTemplateID() domain.StackTemplateID
}

// Clock provides current time for app use cases.
type Clock interface {
	Now() time.Time
}

type ListStackGrantsCommand struct {
	TenantID domain.TenantID
	StackID  domain.StackID
}

type GrantView struct {
	UserSub     string `json:"user_sub"`
	Role        string `json:"role"`
	DisplayName string `json:"display_name"`
	Email       string `json:"email"`
}

type ListStackGrantsResult struct {
	Grants []GrantView
}

type AssignStackRoleCommand struct {
	TenantID domain.TenantID
	StackID  domain.StackID
	UserSub  string
	Role     string
}

// AssignRoleResult is a grant as it stands after an assign, on a stack or
// the platform. Created says whether the person held no role there before,
// which is what separates making a grant from changing one.
type AssignRoleResult struct {
	Grant   GrantView
	Created bool
}

type RevokeStackRoleCommand struct {
	TenantID domain.TenantID
	StackID  domain.StackID
	UserSub  string
}

type ListPlatformGrantsCommand struct {
	TenantID domain.TenantID
}

type ListPlatformGrantsResult struct {
	Grants []GrantView
}

type AssignPlatformRoleCommand struct {
	TenantID domain.TenantID
	UserSub  string
	Role     string
}

type RevokePlatformRoleCommand struct {
	TenantID domain.TenantID
	UserSub  string
}

// Service owns app use cases and the dependencies wired by cmd packages.
type Service struct {
	Authorization            *authorization.Authorization
	Work                     UnitOfWork
	Stacks                   StackRepository
	StackOverview            StackOverviewRepository
	StackTemplates           StackTemplateRepository
	Credentials              CredentialRepository
	AWSConnections           AWSConnectionRepository
	CredentialCipher         CredentialCipher
	TemplateRuns             TemplateRunRepository
	TemplateRevisionMetadata TemplateRevisionMetadataRepository
	TemplateRevisions        TemplateRevisionRepository
	Templates                TemplateRepository
	StackTemplateInstaller   StackTemplateInstaller
	TemplateRunLogs          TemplateRunLogReader
	TemplateRunLogMetadata   TemplateRunLogRepository
	PlanChanges              PlanChangeRepository
	Workflows                WorkflowDispatcher
	StackIDs                 StackIDGenerator
	StackTemplateIDs         StackTemplateIDGenerator
	CredentialIDs            CredentialIDGenerator
	AWSConnectionIDs         AWSConnectionIDGenerator
	RunIDs                   TemplateRunIDGenerator
	SyncIDs                  TemplateSyncIDGenerator
	TemplateIDs              TemplateIDGenerator
	Clock                    Clock
	Audit                    AuditRepository
	Users                    UserRepository
}

// CredentialIDGenerator creates credential identifiers.
type CredentialIDGenerator interface {
	// NewCredentialID returns a fresh identifier for a credential record.
	NewCredentialID() domain.CredentialID
}

// NewService creates a Service from app-owned dependencies.
func NewService(service Service) *Service {
	// TODO: Validate required dependencies here once cmd wires real adapters so startup
	// fails cleanly instead of panicking on first use.
	clock := service.Clock
	if clock == nil {
		clock = systemClock{}
	}
	service.Clock = clock
	if service.RunIDs == nil {
		service.RunIDs = randomIDs{}
	}
	if service.SyncIDs == nil {
		service.SyncIDs = randomIDs{}
	}
	if service.TemplateIDs == nil {
		service.TemplateIDs = randomIDs{}
	}
	if service.StackIDs == nil {
		service.StackIDs = randomIDs{}
	}
	if service.StackTemplateIDs == nil {
		service.StackTemplateIDs = randomIDs{}
	}
	if service.CredentialIDs == nil {
		service.CredentialIDs = randomIDs{}
	}
	if service.AWSConnectionIDs == nil {
		service.AWSConnectionIDs = randomIDs{}
	}

	return &service
}

type requestIDKey struct{}

// WithRequestID returns ctx carrying the id the API gave the request it
// serves. Every audit event recorded under ctx carries it as its correlation
// id, and every line logged with ctx as request_id, so the row and the lines
// can be found from the response.
func WithRequestID(ctx context.Context, id string) context.Context {
	return logging.With(context.WithValue(ctx, requestIDKey{}, id), slog.String("request_id", id))
}

// appendAuditEvent is how the service appends every audit event, inside a
// transaction or out of one, so none is recorded without the id of the
// request that caused it.
func appendAuditEvent(ctx context.Context, repository AuditRepository, event domain.SecurityAuditEvent) error {
	event.CorrelationID, _ = ctx.Value(requestIDKey{}).(string)
	return repository.AppendAuditEvent(ctx, event)
}

// auditWriteTimeout bounds an audit write now that it no longer ends with the
// request.
const auditWriteTimeout = 5 * time.Second

// auditFieldMaxBytes caps a field the caller controls: an ID comes from the URL,
// and nothing else limits how long it is.
const auditFieldMaxBytes = 256

// auditError records a failure outside any transaction, so a rollback can't
// erase it. It's best-effort: a failed write is logged and the caller still gets
// their normal error. It doesn't end with the request's context, or a caller
// could erase the record of a refused attempt by hanging up.
func (service *Service) auditError(ctx context.Context, event domain.SecurityAuditEvent) {
	if service.Audit == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), auditWriteTimeout)
	defer cancel()

	event.StackID = domain.StackID(auditField(string(event.StackID)))
	event.TargetID = auditField(event.TargetID)
	event.TargetUser = auditField(event.TargetUser)
	if err := appendAuditEvent(ctx, service.Audit, event); err != nil {
		slog.ErrorContext(ctx, "security audit write failed",
			"action", event.Action, "actor", event.ActorSubject, "outcome", event.Outcome, "error", err)
	}
}

// auditRejection records someone with permission being stopped by the state of
// things. It's never called inside a transaction, so a rollback can't erase it.
func (service *Service) auditRejection(ctx context.Context, principal authentication.Principal, event domain.SecurityAuditEvent) {
	event.ActorSubject = principal.Subject
	event.Outcome = domain.AuditOutcomeFailure
	service.auditError(ctx, event)
}

// auditField cuts a caller-controlled value to auditFieldMaxBytes, on a rune
// boundary. Its bytes are already ones Postgres text can hold: a tenant route
// answers 404 to a path ID that isn't, before the app sees it.
func auditField(value string) string {
	if len(value) <= auditFieldMaxBytes {
		return value
	}
	cut := auditFieldMaxBytes
	for !utf8.RuneStart(value[cut]) {
		cut--
	}
	return value[:cut]
}

// RegisterTemplateCommand asks the app to register a Terraform template source.
type RegisterTemplateCommand struct {
	TenantID  domain.TenantID
	RepoOwner string
	RepoName  string
	SourceRef string
	RootPath  string
}

// StartTemplateSyncCommand asks the app to sync a registered template again.
type StartTemplateSyncCommand struct {
	TenantID   domain.TenantID
	TemplateID domain.TemplateID
}

// ChangeTemplateRefCommand points a template at another ref of its
// repository.
type ChangeTemplateRefCommand struct {
	TenantID   domain.TenantID
	TemplateID domain.TemplateID
	SourceRef  string
}

// StartedTemplateSync is a template and the sync that registering it, or
// syncing it again, just queued. The sync is the row the sync workflow records its progress into.
type StartedTemplateSync struct {
	Template domain.Template
	Sync     domain.TemplateSync
}

// ListTemplatesCommand asks the app for one page of the tenant's templates.
type ListTemplatesCommand struct {
	TenantID domain.TenantID
	Page     PageRequest
}

// GetTemplateCommand asks the app to read one tenant-owned template.
type GetTemplateCommand struct {
	TenantID   domain.TenantID
	TemplateID domain.TemplateID
}

// DeleteTemplateCommand asks the app to delete one template.
type DeleteTemplateCommand struct {
	TenantID   domain.TenantID
	TemplateID domain.TemplateID
}

// ListTemplateRevisionsForTemplateCommand asks the app for one page of a
// template's revisions.
type ListTemplateRevisionsForTemplateCommand struct {
	TenantID   domain.TenantID
	TemplateID domain.TemplateID
	Page       PageRequest
}

// CreateStackCommand asks the app to create a logical infrastructure stack.
type CreateStackCommand struct {
	TenantID domain.TenantID
	Name     string
	Slug     string
	Tags     map[string]string
}

// StackView returns one stack with its installed templates.
type StackView struct {
	Stack        domain.Stack
	Templates    []StackTemplateView
	Capabilities StackCapabilities
}

// StackTemplateView is one installed template plus what a read finds for it:
// its unfinished run, and its labels. The labels are not stack template state:
// they are properties of the desired revision, looked up per read so they
// cannot drift from the revision in use. They live here rather than on
// domain.StackTemplate so the persisted record has no fields that are only
// ever populated on one path.
type StackTemplateView struct {
	domain.StackTemplate
	// ActiveRun is the template's run that hasn't finished. It has one at
	// most. Only a stack's read looks for it, so nil means there is none only
	// there, and then whatever the last run changed about the template is
	// already in the state beside it. That a run failed or was discarded isn't.
	ActiveRun *domain.TemplateRun
	// DisplayName is the desired revision's name, the name the template has
	// in the catalogue too.
	DisplayName string
	// SourceRef is the desired revision's ref.
	SourceRef string
	// RepoOwner, RepoName and RootPath say where the desired revision's
	// module lives, so a reader can link to the code this stack runs.
	RepoOwner string
	RepoName  string
	RootPath  string
}

// AddTemplateToStackCommand asks the app to install one template into a stack.
type AddTemplateToStackCommand struct {
	TenantID           domain.TenantID
	StackID            domain.StackID
	TemplateRevisionID domain.TemplateRevisionID
	Key                string
	WorkspaceName      string
	ConfigJSON         json.RawMessage
}

// StartTemplateRunCommand asks the app to start one Terraform operation.
type StartTemplateRunCommand struct {
	TenantID        domain.TenantID
	StackTemplateID domain.StackTemplateID
	Operation       domain.OperationType
	// AutoApprove applies straight away, with no approval: the apply phase
	// plans, then applies that plan. Only an apply run takes it. It needs
	// approve access as well as operate
	// access: it is an approval given in advance.
	AutoApprove bool
}

// CreateCredentialCommand asks the app to create one encrypted credential in a scope.
type CreateCredentialCommand struct {
	TenantID        domain.TenantID
	Scope           domain.CredentialScope
	StackID         domain.StackID
	StackTemplateID domain.StackTemplateID
	Name            string
	Value           string
	// Sensitive is a pointer so a caller that says nothing gets the safe
	// side: nil stores the value as sensitive (#497).
	Sensitive *bool
}

// ListCredentialsCommand asks the app for a scope's credentials, with the
// values of the ones that are not sensitive.
type ListCredentialsCommand struct {
	TenantID        domain.TenantID
	Scope           domain.CredentialScope
	StackID         domain.StackID
	StackTemplateID domain.StackTemplateID
}

// DeleteCredentialCommand asks the app to remove one scoped credential.
type DeleteCredentialCommand struct {
	TenantID        domain.TenantID
	CredentialID    domain.CredentialID
	StackID         domain.StackID
	StackTemplateID domain.StackTemplateID
}

// CredentialMetadata is the safe API representation of a credential.
type CredentialMetadata struct {
	ID              domain.CredentialID    `json:"id"`
	Name            string                 `json:"name"`
	Scope           domain.CredentialScope `json:"scope"`
	StackID         domain.StackID         `json:"stack_id,omitempty"`
	StackTemplateID domain.StackTemplateID `json:"stack_template_id,omitempty"`
	Sensitive       bool                   `json:"sensitive"`
	// Value is set only when Sensitive is false. Create refuses an empty
	// value, so omitempty drops the key for sensitive credentials alone.
	Value     string    `json:"value,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// UpdateStackTemplateConfigCommand asks the app to edit desired config before a run.
type UpdateStackTemplateConfigCommand struct {
	TenantID        domain.TenantID
	StackTemplateID domain.StackTemplateID
	ConfigJSON      json.RawMessage
}

// ChangeStackTemplateRevisionCommand asks the app to point one install at another revision.
type ChangeStackTemplateRevisionCommand struct {
	TenantID                 domain.TenantID
	StackTemplateID          domain.StackTemplateID
	TargetTemplateRevisionID domain.TemplateRevisionID
	ConfigJSON               json.RawMessage
}

// ApproveRunCommand asks the app to approve a waiting run.
type ApproveRunCommand struct {
	TenantID domain.TenantID
	RunID    domain.TemplateRunID
}

// DiscardRunCommand asks the app to discard a plan waiting for approval.
type DiscardRunCommand struct {
	TenantID domain.TenantID
	RunID    domain.TemplateRunID
	Reason   string
}

// EndRunCommand asks the app to end a queued or running run whose workflow
// is gone, with the reason the operator gave, if any.
type EndRunCommand struct {
	TenantID domain.TenantID
	RunID    domain.TemplateRunID
	Reason   string
}

// GetStackCommand asks the app to read one stack and its installed templates.
type GetStackCommand struct {
	TenantID domain.TenantID
	StackID  domain.StackID
}

// SearchUsersCommand asks the app to search the local identity projection.
type SearchUsersCommand struct {
	TenantID domain.TenantID
	// StackID is the stack the search is for, such as the one whose access
	// form is open. It is what lets a non-administrator search: they may if
	// they can operate it. Empty means a platform-wide search.
	StackID domain.StackID
	Query   string
	Page    PageRequest
}

// ListStacksCommand asks the app to list tenant-owned stacks.
type ListStacksCommand struct {
	TenantID domain.TenantID
	Page     PageRequest
	// Query narrows the list to stacks whose name or slug contains it.
	Query string
}

// GetTemplateRunCommand asks the app to read one tenant-owned run.
type GetTemplateRunCommand struct {
	TenantID domain.TenantID
	RunID    domain.TemplateRunID
}

// ListTemplateRunsCommand asks the app to list tenant-owned runs for one stack template.
type ListTemplateRunsCommand struct {
	TenantID        domain.TenantID
	StackTemplateID domain.StackTemplateID
	Page            PageRequest
}

// GetTemplateRunByNumberCommand asks for one run by the number people see,
// which is how a run's page is addressed.
type GetTemplateRunByNumberCommand struct {
	TenantID        domain.TenantID
	StackTemplateID domain.StackTemplateID
	RunNumber       int
}

// templateRunCursor is a position in a stack template's runs, newest first.
type templateRunCursor struct {
	RunNumber int `json:"run_number"`
}

func (cursor templateRunCursor) Valid() bool { return cursor.RunNumber > 0 }

// templateRunsList names the runs list's cursors.
const templateRunsList = "template-runs"

// GetTemplateRunLogCommand asks the app to read one tenant-owned run log.
type GetTemplateRunLogCommand struct {
	TenantID domain.TenantID
	RunID    domain.TemplateRunID
	// Name is the log's name within its run, such as "plan-1": a run phase
	// writes several logs, so it can't name one.
	Name string
}

// ListTemplateRunLogsCommand asks the app to list tenant-owned run log metadata.
type ListTemplateRunLogsCommand struct {
	TenantID domain.TenantID
	RunID    domain.TemplateRunID
}

// GetTemplateRevisionVariablesCommand asks the app to read inferred variables for one tenant-owned template revision.
type GetTemplateRevisionVariablesCommand struct {
	TenantID           domain.TenantID
	TemplateRevisionID domain.TemplateRevisionID
}

// RegisterTemplate stores the template a source names, or finds the one
// already stored for its repository and root path, and queues a sync of the
// ref it names. A new template gets a minted id, not one derived from its
// source: a template's ref can change, so the path is what the store matches
// on. Registering a stored template on another ref syncs that ref into it as
// revisions, never its latest, and leaves the ref it follows alone (#747).
// Every register syncs, so registering a source again retries a sync that
// failed (owner decision, 2026-10-21). The template, its sync and the sync's intent commit together:
// a sync never runs for a template that was not stored.
func (service *Service) RegisterTemplate(ctx context.Context, command RegisterTemplateCommand) (StartedTemplateSync, error) {
	principal, err := service.guardCatalogWrite(ctx, writeAttempt{Operation: domain.AuditOperationRegisterTemplate, TenantID: command.TenantID})
	if err != nil {
		return StartedTemplateSync{}, err
	}
	actor := domain.UserID(principal.Subject)
	if err := validateRegisterTemplateCommand(command); err != nil {
		return StartedTemplateSync{}, err
	}

	source := domain.Template{
		TenantID:  command.TenantID,
		RepoOwner: strings.TrimSpace(command.RepoOwner),
		RepoName:  strings.TrimSpace(command.RepoName),
		SourceRef: strings.TrimSpace(command.SourceRef),
		RootPath:  filepath.Clean(strings.TrimSpace(command.RootPath)),
		CreatedAt: service.Clock.Now(),
	}
	source.ID = service.TemplateIDs.NewTemplateID()

	var started StartedTemplateSync
	if err := service.Work.InTx(ctx, func(ctx context.Context, repository TxRepo, enqueuer queue.Enqueuer) error {
		template, err := repository.CreateTemplate(ctx, source)
		if err != nil {
			return err
		}
		started, err = service.queueTemplateSync(ctx, repository, enqueuer, template, source.SourceRef, actor, "", 0)
		return err
	}); err != nil {
		return StartedTemplateSync{}, fmt.Errorf("register template: %w", err)
	}
	return started, nil
}

// StartTemplateSync queues a sync of a registered template, to pick up a new
// commit on its ref or retry a sync that failed.
func (service *Service) StartTemplateSync(ctx context.Context, command StartTemplateSyncCommand) (StartedTemplateSync, error) {
	principal, err := service.guardCatalogWrite(ctx, writeAttempt{Operation: domain.AuditOperationStartTemplateSync, TenantID: command.TenantID, TargetID: string(command.TemplateID)})
	if err != nil {
		return StartedTemplateSync{}, err
	}
	actor := domain.UserID(principal.Subject)
	if err := validateTemplateID(command.TemplateID); err != nil {
		return StartedTemplateSync{}, err
	}

	template, err := service.Templates.GetTemplate(ctx, command.TenantID, command.TemplateID)
	if err != nil {
		return StartedTemplateSync{}, fmt.Errorf("get template: %w", err)
	}
	var started StartedTemplateSync
	if err := service.Work.InTx(ctx, func(ctx context.Context, repository TxRepo, enqueuer queue.Enqueuer) error {
		started, err = service.queueTemplateSync(ctx, repository, enqueuer, template, template.SourceRef, actor, "", 0)
		return err
	}); err != nil {
		return StartedTemplateSync{}, fmt.Errorf("start template sync: %w", err)
	}
	return started, nil
}

// ChangeTemplateRef points a template at another ref of its repository, a
// branch a feature merged into or a newer tag, and queues a sync from there.
// The template keeps its id, its revisions and every stack that installed
// it; a stack moves to a commit on the new ref with ChangeStackTemplateRevision.
// A sync still running on the old ref records its revision as history but
// never becomes the template's latest. The change and its sync commit
// together.
func (service *Service) ChangeTemplateRef(ctx context.Context, command ChangeTemplateRefCommand) (StartedTemplateSync, error) {
	principal, err := service.guardCatalogWrite(ctx, writeAttempt{Operation: domain.AuditOperationChangeTemplateRef, TenantID: command.TenantID, TargetID: string(command.TemplateID)})
	if err != nil {
		return StartedTemplateSync{}, err
	}
	actor := domain.UserID(principal.Subject)
	if err := validateTemplateID(command.TemplateID); err != nil {
		return StartedTemplateSync{}, err
	}
	sourceRef := strings.TrimSpace(command.SourceRef)
	if sourceRef == "" {
		return StartedTemplateSync{}, fieldError(ErrInvalidCommand, IssueRequired, "source_ref is required", "source_ref")
	}

	var started StartedTemplateSync
	if err := service.Work.InTx(ctx, func(ctx context.Context, repository TxRepo, enqueuer queue.Enqueuer) error {
		template, err := repository.ChangeTemplateRef(ctx, command.TenantID, command.TemplateID, sourceRef)
		if err != nil {
			return err
		}
		started, err = service.queueTemplateSync(ctx, repository, enqueuer, template, template.SourceRef, actor, "", 0)
		return err
	}); err != nil {
		return StartedTemplateSync{}, fmt.Errorf("change template ref: %w", err)
	}
	return started, nil
}

// queueTemplateSync records a pending sync of ref into the template and
// queues the workflow that runs it, inside the caller's transaction. The sync
// takes its repository and path from the stored template, not the request, so
// it clones exactly what the template names; ref is the template's own except
// when a register names another ref of its path (#747). The template comes
// back with this sync as its latest, which a read after the commit would also
// find, so the answer never shows the sync it replaced. commit is the one the
// template poll saw on ref, empty when a person asked: stored as the sync's
// resolved commit from the start, it tells the next poll this one was tried.
// delay holds the sync's start back, which only the poll does.
func (service *Service) queueTemplateSync(ctx context.Context, repository TxRepo, enqueuer queue.Enqueuer, template domain.Template, ref string, actor domain.UserID, commit string, delay time.Duration) (StartedTemplateSync, error) {
	templateSync := domain.TemplateSync{
		ID:                service.SyncIDs.NewTemplateSyncID(),
		TenantID:          template.TenantID,
		TemplateID:        template.ID,
		RepoOwner:         template.RepoOwner,
		RepoName:          template.RepoName,
		SourceRef:         ref,
		RootPath:          template.RootPath,
		Status:            domain.TemplateSyncStatePending,
		ResolvedCommitSHA: commit,
		RequestedBy:       actor,
		RequestedAt:       service.Clock.Now(),
	}
	request, err := startWorkflowRequest(KindStartTemplateSync, StartTemplateSyncPayload(domain.TemplateSyncWorkflowInput{
		SyncID:     templateSync.ID,
		TenantID:   templateSync.TenantID,
		TemplateID: templateSync.TemplateID,
		RepoOwner:  templateSync.RepoOwner,
		RepoName:   templateSync.RepoName,
		SourceRef:  templateSync.SourceRef,
		RootPath:   templateSync.RootPath,
	}), actor, templateSync.TenantID)
	if err != nil {
		return StartedTemplateSync{}, err
	}
	request.Delay = delay
	if err := repository.CreateTemplateSync(ctx, templateSync); err != nil {
		return StartedTemplateSync{}, err
	}
	if err := enqueuer.Enqueue(ctx, request); err != nil {
		return StartedTemplateSync{}, err
	}
	template.LatestSync = &domain.LatestTemplateSync{Status: templateSync.Status, SourceRef: ref, RequestedAt: templateSync.RequestedAt}
	return StartedTemplateSync{Template: template, Sync: templateSync}, nil
}

// CreateStack creates a tenant-owned infrastructure stack.
func (service *Service) CreateStack(ctx context.Context, command CreateStackCommand) (domain.Stack, error) {
	principal, err := service.guardObjectWrite(ctx, writeAttempt{Operation: domain.AuditOperationCreateStack, TenantID: command.TenantID}, authorization.Platform, authorization.RelationCanCreateStack)
	if err != nil {
		return domain.Stack{}, err
	}
	actor := domain.UserID(principal.Subject)
	if err := validateCreateStackCommand(command); err != nil {
		return domain.Stack{}, err
	}
	if service.Work == nil {
		return domain.Stack{}, fmt.Errorf("unit of work not configured")
	}
	// Validate the identity now so a malformed subject fails the request rather
	// than the handler, where it would retry forever.
	if _, err := authorization.SubjectFromOIDCSub(principal.Subject); err != nil {
		return domain.Stack{}, fmt.Errorf("create owner subject: %w", err)
	}

	slug := strings.TrimSpace(command.Slug)
	if slug == "" {
		slug = slugFromName(command.Name)
	}

	stack := domain.Stack{
		ID:       service.StackIDs.NewStackID(),
		TenantID: command.TenantID,
		Name:     strings.TrimSpace(command.Name),
		Slug:     slug,
		// The owner tuple is written in the same transaction as this row, so a
		// stack that exists is always one its creator can reach.
		Status:    domain.StackStatusReady,
		Tags:      cloneStringMap(command.Tags),
		CreatedBy: actor,
		CreatedAt: service.Clock.Now(),
	}
	object, err := authorization.ObjectFromID(authorization.TypeStack, string(stack.ID))
	if errors.Is(err, authorization.ErrInvalidInput) {
		return domain.Stack{}, fmt.Errorf("generated stack ID is invalid")
	} else if err != nil {
		return domain.Stack{}, fmt.Errorf("create owner stack: %w", err)
	}

	subject, err := authorization.SubjectFromOIDCSub(principal.Subject)
	if err != nil {
		return domain.Stack{}, fmt.Errorf("create owner subject: %w", err)
	}
	owner, err := authorization.NewGrant(subject, object, authorization.RelationOwner)
	if err != nil {
		return domain.Stack{}, fmt.Errorf("build owner grant: %w", err)
	}
	// The parent edge rides in the same mutation as the owner grant, because a
	// stack with one and not the other is broken either way: without owner its
	// creator cannot reach it, and without parent no platform administrator can.
	parent, err := authorization.NewStructuralRelationship(
		authorization.PlatformSubject, object, authorization.RelationParent)
	if err != nil {
		return domain.Stack{}, fmt.Errorf("build stack parent edge: %w", err)
	}
	// And its place in the template catalog: without it, whoever is given a role
	// on the stack can't read the templates installing one takes.
	catalog, err := catalogOf(command.TenantID)
	if err != nil {
		return domain.Stack{}, err
	}
	catalogGrant, err := authorization.NewCatalogGrant(object, catalog)
	if err != nil {
		return domain.Stack{}, fmt.Errorf("build stack catalog grant: %w", err)
	}

	auditEvent := domain.SecurityAuditEvent{
		ActorSubject: string(actor),
		Action:       domain.AuditActionGrant,
		TargetUser:   string(actor),
		TenantID:     command.TenantID,
		StackID:      stack.ID,
		NewRole:      authorization.RelationOwner.String(),
		Outcome:      domain.AuditOutcomeSuccess,
	}

	// One transaction: the stack row, the audit event, and the grants that make
	// the stack reachable. A failure in any of them leaves no trace of the
	// others, which is why the stack is usable the moment it is returned.
	if err := service.Work.InTx(ctx, func(ctx context.Context, repository TxRepo, _ queue.Enqueuer) error {
		if err := repository.CreateStack(ctx, stack); err != nil {
			return err
		}
		if err := appendAuditEvent(ctx, repository, auditEvent); err != nil {
			return err
		}
		return service.Authorization.Grant(ctx, owner, parent, catalogGrant)
	}); err != nil {
		// The store knows only that the slug clashed. Which field made the
		// slug is known here: when none was sent it came from the name, so
		// the reason goes there, with both ways out.
		if errors.Is(err, ErrDuplicateStackSlug) {
			if strings.TrimSpace(command.Slug) == "" {
				return domain.Stack{}, fieldError(ErrDuplicateStackSlug, IssueDuplicate,
					fmt.Sprintf("Another stack already uses the slug %q, made from this name. Choose another name, or give a slug.", slug), "name")
			}
			return domain.Stack{}, fieldError(ErrDuplicateStackSlug, IssueDuplicate, "Another stack already uses this slug.", "slug")
		}
		return domain.Stack{}, fmt.Errorf("create stack: %w", err)
	}

	return stack, nil
}

// AddTemplateToStack validates one template install and persists the tenant-owned stack template.
func (service *Service) AddTemplateToStack(ctx context.Context, command AddTemplateToStackCommand) (StackTemplateView, error) {
	principal, stack, err := service.guardStackWrite(ctx, writeAttempt{Operation: domain.AuditOperationAddTemplateToStack, TenantID: command.TenantID}, command.StackID, authorization.RelationCanOperate)
	if err != nil {
		return StackTemplateView{}, err
	}
	actor := domain.UserID(principal.Subject)
	if err := validateAddTemplateToStackCommand(command); err != nil {
		return StackTemplateView{}, err
	}

	templateRevision, err := service.TemplateRevisionMetadata.GetTemplateRevision(ctx, command.TenantID, command.TemplateRevisionID)
	if err != nil {
		return StackTemplateView{}, fmt.Errorf("get template revision: %w", err)
	}
	if templateRevision.Status != domain.TemplateRevisionActive {
		return StackTemplateView{}, fmt.Errorf("%w: status is %q", ErrRevisionNotInstallable, templateRevision.Status)
	}

	variables, err := service.TemplateRevisions.GetTemplateRevisionVariables(ctx, command.TenantID, command.TemplateRevisionID)
	if err != nil {
		return StackTemplateView{}, fmt.Errorf("get template revision variables: %w", err)
	}
	configJSON, err := validateTemplateConfig(command.ConfigJSON, variables)
	if err != nil {
		return StackTemplateView{}, err
	}

	id := service.StackTemplateIDs.NewStackTemplateID()
	stackTemplate := domain.StackTemplate{
		ID:                        id,
		TenantID:                  command.TenantID,
		StackID:                   command.StackID,
		Key:                       stackTemplateKey(command.Key, id),
		TemplateID:                templateRevision.TemplateID,
		DesiredTemplateRevisionID: command.TemplateRevisionID,
		WorkspaceName:             workspaceName(stack.Slug, id),
		InstalledConfigJSON:       configJSON,
		DesiredConfigJSON:         configJSON,
		CreatedBy:                 actor,
		Lifecycle:                 domain.StackTemplateActive,
	}

	if err := service.StackTemplateInstaller.CreateStackTemplate(ctx, stackTemplate); err != nil {
		return StackTemplateView{}, fmt.Errorf("create stack template: %w", err)
	}
	return stackTemplateView(stackTemplate, templateRevision), nil
}

// StartTemplateRun creates a queued run. The repository persists its workflow
// dispatch intent atomically for an asynchronous dispatcher to process.
//
// A run starts in the plan workflow, except an auto-approved apply run, which
// has no plan to approve and starts in the apply workflow, which plans it. Its approval is given here, so
// its audit record is written here too.
func (service *Service) StartTemplateRun(ctx context.Context, command StartTemplateRunCommand) (domain.TemplateRun, error) {
	attempt := writeAttempt{Operation: domain.AuditOperationStartTemplateRun, TenantID: command.TenantID, TargetID: string(command.StackTemplateID)}
	principal, stackTemplate, err := service.guardStackTemplateWrite(ctx, attempt, command.StackTemplateID, authorization.RelationCanOperate)
	if err != nil {
		return domain.TemplateRun{}, err
	}
	actor := domain.UserID(principal.Subject)
	// Auto-approve is an approval given in advance, so it takes the same
	// access as approving a plan: operate alone is not enough.
	if command.AutoApprove {
		if _, _, err := service.guardStackWrite(ctx, attempt, stackTemplate.StackID, authorization.RelationCanApprove); err != nil {
			return domain.TemplateRun{}, fmt.Errorf("auto-approve: %w", err)
		}
	}
	if err := validateStartTemplateRunCommand(command); err != nil {
		return domain.TemplateRun{}, err
	}

	// Refused here before anything is looked up for the run; the store
	// checks again as it stores the run, since a destroy can end between.
	if !stackTemplate.Lifecycle.CanRun(command.Operation) {
		return domain.TemplateRun{}, fmt.Errorf("%w: lifecycle is %q", ErrStackTemplateNotRunnable, stackTemplate.Lifecycle)
	}
	// TODO: Reject active StackTemplate records with a missing WorkspaceName,
	// or enforce that invariant with a Postgres CHECK constraint.
	desiredTemplateRevisionID := stackTemplate.DesiredTemplateRevisionID
	if desiredTemplateRevisionID == "" {
		return domain.TemplateRun{}, fmt.Errorf("%w: desired template revision is required", ErrStackTemplateNotRunnable)
	}
	desiredConfigJSON := stackTemplate.DesiredConfig()

	templateRevision, err := service.TemplateRevisionMetadata.GetTemplateRevision(ctx, command.TenantID, desiredTemplateRevisionID)
	if err != nil {
		return domain.TemplateRun{}, fmt.Errorf("get template revision metadata: %w", err)
	}
	templateID := stackTemplate.TemplateID
	if templateID == "" {
		templateID = templateRevision.TemplateID
	}

	run := domain.TemplateRun{
		ID:                 service.RunIDs.NewTemplateRunID(),
		TenantID:           command.TenantID,
		StackTemplateID:    command.StackTemplateID,
		TemplateRevisionID: desiredTemplateRevisionID,
		TemplateID:         templateID,
		Operation:          command.Operation,
		// The ref comes from the revision being run, not from the installed template:
		// the installed template's install-time ref does not change when the desired
		// revision does, so it would misreport what this run is against.
		SourceRef:         templateRevision.SourceRef,
		ResolvedCommitSHA: templateRevision.ResolvedCommitSHA,
		WorkspaceName:     stackTemplate.WorkspaceName,
		ConfigJSON:        desiredConfigJSON,
		Status:            domain.TemplateRunQueued,
		TriggerActor:      actor,
		CreatedAt:         service.Clock.Now(),
		AutoApprove:       command.AutoApprove,
	}

	// Labelled before the run is created, so a failed lookup starts nothing
	// rather than reporting an error for a run that did start.
	if err := service.labelRunActors(ctx, &run); err != nil {
		return domain.TemplateRun{}, fmt.Errorf("start template run: %w", err)
	}

	input := templateRunWorkflowInput(run, templateRevision)
	request, err := startWorkflowRequest(KindStartTemplatePlan, StartTemplatePlanPayload(input), actor, run.TenantID)
	if command.AutoApprove {
		request, err = startWorkflowRequest(KindStartTemplateApply, StartTemplateApplyPayload(input), actor, run.TenantID)
	}
	if err != nil {
		return domain.TemplateRun{}, err
	}
	if err := service.Work.InTx(ctx, func(ctx context.Context, repository TxRepo, enqueuer queue.Enqueuer) error {
		runNumber, err := repository.CreateTemplateRun(ctx, run)
		if err != nil {
			return err
		}
		run.RunNumber = runNumber
		if command.AutoApprove {
			if err := appendAuditEvent(ctx, repository, runAuditEvent(domain.AuditActionApprovalGranted, actor, stackTemplate.StackID, run)); err != nil {
				return err
			}
		}
		return enqueuer.Enqueue(ctx, request)
	}); err != nil {
		// The store's index refuses the insert without saying which run won.
		// Looking it up lets the caller be told which run to wait for; if it
		// has already finished, the bare refusal still stands.
		if errors.Is(err, ErrTemplateRunInFlight) {
			if blocker := service.requireNoRunInFlight(ctx, command.TenantID, command.StackTemplateID); errors.Is(blocker, ErrTemplateRunInFlight) {
				return domain.TemplateRun{}, fmt.Errorf("create template run: %w", blocker)
			}
		}
		return domain.TemplateRun{}, fmt.Errorf("create template run: %w", err)
	}

	return run, nil
}

// CreateCredential creates one encrypted environment variable in a Stack or StackTemplate scope.
func (service *Service) CreateCredential(ctx context.Context, command CreateCredentialCommand) (CredentialMetadata, error) {
	if _, err := requirePrincipal(ctx); err != nil {
		return CredentialMetadata{}, err
	}
	attempt := writeAttempt{Operation: domain.AuditOperationCreateCredential, TenantID: command.TenantID}
	var stackID domain.StackID
	var templateID domain.StackTemplateID
	switch command.Scope {
	case domain.CredentialScopeStack:
		stackID = command.StackID
		if _, _, err := service.guardStackWrite(ctx, attempt, stackID, authorization.RelationCanManageCredentials); err != nil {
			return CredentialMetadata{}, err
		}
	case domain.CredentialScopeStackTemplate:
		// The template's stack authorizes the write but doesn't own the row:
		// the store allows exactly one owner, so stackID stays empty here.
		templateID = command.StackTemplateID
		// A create has no target of its own, but where the template is missing
		// this is the only thing the refusal can name.
		attempt.TargetID = string(templateID)
		if _, _, err := service.guardStackTemplateWrite(ctx, attempt, templateID, authorization.RelationCanManageCredentials); err != nil {
			return CredentialMetadata{}, err
		}
	default:
		return CredentialMetadata{}, fmt.Errorf("%w: credential scope is invalid", ErrInvalidCommand)
	}
	if service.Credentials == nil || service.CredentialCipher == nil {
		return CredentialMetadata{}, ErrCredentialEncryptionUnavailable
	}
	if err := validateCreateCredentialCommand(command); err != nil {
		return CredentialMetadata{}, err
	}
	ciphertext, err := service.CredentialCipher.Encrypt(command.Value)
	if err != nil {
		return CredentialMetadata{}, fmt.Errorf("encrypt credential: %w", err)
	}
	credential := domain.Credential{
		ID:              service.CredentialIDs.NewCredentialID(),
		TenantID:        command.TenantID,
		StackID:         stackID,
		StackTemplateID: templateID,
		Name:            strings.TrimSpace(command.Name),
		Ciphertext:      ciphertext,
		Sensitive:       command.Sensitive == nil || *command.Sensitive,
		CreatedAt:       service.Clock.Now(),
	}
	if err := service.Credentials.CreateCredential(ctx, credential); err != nil {
		return CredentialMetadata{}, err
	}
	// The plaintext is in hand, so the answer never reopens the row it just
	// stored: a failure there would leave a row behind a 500.
	return credentialMetadata(credential, command.Value), nil
}

// ListStackTemplateCredentials returns the credential metadata of every
// install in the stack, with the value of each one that is not sensitive, to
// whoever manages the stack's credentials, as ListCredentials returns one
// install's: a stack's page reads them all at once, so it asks once rather
// than once an install (#854). Each carries its install's id.
func (service *Service) ListStackTemplateCredentials(ctx context.Context, tenantID domain.TenantID, stackID domain.StackID) ([]CredentialMetadata, error) {
	if _, err := requirePrincipal(ctx); err != nil {
		return nil, err
	}
	if service.Credentials == nil {
		return nil, ErrCredentialEncryptionUnavailable
	}
	if _, err := service.authorizeTenantStack(ctx, tenantID, stackID, authorization.RelationCanManageCredentials); err != nil {
		return nil, err
	}
	credentials, err := service.Credentials.ListStackTemplateCredentials(ctx, tenantID, stackID)
	if err != nil {
		return nil, err
	}
	return service.credentialsMetadata(credentials)
}

// credentialsMetadata is each credential's metadata, with the value of each
// one that is not sensitive.
func (service *Service) credentialsMetadata(credentials []domain.Credential) ([]CredentialMetadata, error) {
	metadata := make([]CredentialMetadata, 0, len(credentials))
	for _, credential := range credentials {
		value, err := service.openCredentialValue(credential)
		if err != nil {
			return nil, err
		}
		metadata = append(metadata, credentialMetadata(credential, value))
	}
	return metadata, nil
}

// ListCredentials returns a scope's credential metadata, with the value of
// each one that is not sensitive.
func (service *Service) ListCredentials(ctx context.Context, command ListCredentialsCommand) ([]CredentialMetadata, error) {
	if _, err := requirePrincipal(ctx); err != nil {
		return nil, err
	}
	if service.Credentials == nil {
		return nil, ErrCredentialEncryptionUnavailable
	}
	if err := validateCredentialOwner(command.Scope, command.StackID, command.StackTemplateID); err != nil {
		return nil, err
	}
	ownerID := string(command.StackID)
	if command.Scope == domain.CredentialScopeStackTemplate {
		ownerID = string(command.StackTemplateID)
		stackTemplate, err := service.StackTemplates.GetStackTemplate(ctx, command.TenantID, command.StackTemplateID)
		if err != nil {
			return nil, err
		}
		if err := authorizeStack(ctx, service.Authorization, stackTemplate.StackID, authorization.RelationCanManageCredentials); err != nil {
			return nil, err
		}
	} else if _, err := service.authorizeTenantStack(ctx, command.TenantID, command.StackID, authorization.RelationCanManageCredentials); err != nil {
		return nil, err
	}
	credentials, err := service.Credentials.ListCredentials(ctx, command.TenantID, command.Scope, ownerID)
	if err != nil {
		return nil, err
	}
	return service.credentialsMetadata(credentials)
}

// DeleteCredential deletes a scoped credential. Rotation is delete-and-recreate.
func (service *Service) DeleteCredential(ctx context.Context, command DeleteCredentialCommand) error {
	if _, err := requirePrincipal(ctx); err != nil {
		return err
	}
	attempt := writeAttempt{Operation: domain.AuditOperationDeleteCredential, TenantID: command.TenantID, TargetID: string(command.CredentialID)}
	// The scope searched is chosen in the same branch as the guard, so the
	// object authorized is always the one acted on, whichever fields are set.
	var scope domain.CredentialScope
	var ownerID string
	switch {
	case command.StackID != "":
		if _, _, err := service.guardStackWrite(ctx, attempt, command.StackID, authorization.RelationCanManageCredentials); err != nil {
			return err
		}
		scope, ownerID = domain.CredentialScopeStack, string(command.StackID)
	case command.StackTemplateID != "":
		if _, _, err := service.guardStackTemplateWrite(ctx, attempt, command.StackTemplateID, authorization.RelationCanManageCredentials); err != nil {
			return err
		}
		scope, ownerID = domain.CredentialScopeStackTemplate, string(command.StackTemplateID)
	default:
		return fmt.Errorf("%w: credential scope is required", ErrInvalidCommand)
	}
	if service.Credentials == nil {
		return ErrCredentialEncryptionUnavailable
	}
	if command.CredentialID == "" {
		return fmt.Errorf("%w: credential id is required", ErrInvalidCommand)
	}
	credentials, err := service.Credentials.ListCredentials(ctx, command.TenantID, scope, ownerID)
	if err != nil {
		return err
	}
	found := false
	for _, credential := range credentials {
		if credential.ID == command.CredentialID {
			found = true
			break
		}
	}
	if !found {
		return ErrNotFound
	}
	return service.Credentials.DeleteCredential(ctx, command.TenantID, command.CredentialID)
}

// openCredentialValue decrypts the value of a credential that is not
// sensitive, and returns "" for one that is: a sensitive value is never opened
// for a read. A value that won't open means a wrong or missing key, an
// operator fault, so the caller fails the whole read rather than hide the row.
func (service *Service) openCredentialValue(credential domain.Credential) (string, error) {
	if credential.Sensitive {
		return "", nil
	}
	if service.CredentialCipher == nil {
		return "", ErrCredentialEncryptionUnavailable
	}
	value, err := service.CredentialCipher.Decrypt(credential.Ciphertext)
	if err != nil {
		return "", fmt.Errorf("decrypt credential %s: %w", credential.ID, err)
	}
	return value, nil
}

// credentialMetadata strips the ciphertext and carries the plaintext value
// only for a credential that is not sensitive.
func credentialMetadata(credential domain.Credential, value string) CredentialMetadata {
	metadata := CredentialMetadata{ID: credential.ID, Name: credential.Name, Scope: credentialScope(credential), StackID: credential.StackID, StackTemplateID: credential.StackTemplateID, Sensitive: credential.Sensitive, CreatedAt: credential.CreatedAt}
	if !credential.Sensitive {
		metadata.Value = value
	}
	return metadata
}

// credentialScope derives the public scope from the populated owner column.
func credentialScope(credential domain.Credential) domain.CredentialScope {
	if credential.StackTemplateID != "" {
		return domain.CredentialScopeStackTemplate
	}
	return domain.CredentialScopeStack
}

// UpdateStackTemplateConfig validates and saves desired config for an installed template.
func (service *Service) UpdateStackTemplateConfig(ctx context.Context, command UpdateStackTemplateConfigCommand) (StackTemplateView, error) {
	_, stackTemplate, err := service.guardStackTemplateWrite(ctx, writeAttempt{Operation: domain.AuditOperationUpdateStackTemplateConfig, TenantID: command.TenantID, TargetID: string(command.StackTemplateID)}, command.StackTemplateID, authorization.RelationCanOperate)
	if err != nil {
		return StackTemplateView{}, err
	}
	if err := validateUpdateStackTemplateConfigCommand(command); err != nil {
		return StackTemplateView{}, err
	}

	if stackTemplate.Lifecycle != domain.StackTemplateActive {
		return StackTemplateView{}, fmt.Errorf("%w: lifecycle is %q", ErrStackTemplateNotEditable, stackTemplate.Lifecycle)
	}
	if err := service.requireNoRunInFlight(ctx, command.TenantID, command.StackTemplateID); err != nil {
		return StackTemplateView{}, err
	}

	// Nothing the caller sends can fix a template with no desired revision,
	// so it is a state conflict, not invalid config.
	desiredTemplateRevisionID := stackTemplate.DesiredTemplateRevisionID
	if desiredTemplateRevisionID == "" {
		return StackTemplateView{}, fmt.Errorf("%w: no desired template revision", ErrStackTemplateNotEditable)
	}
	// Read before the write so the response can be labelled like a read, and
	// so a failed lookup stops the edit rather than failing after it landed.
	desiredRevision, err := service.TemplateRevisionMetadata.GetTemplateRevision(ctx, command.TenantID, desiredTemplateRevisionID)
	if err != nil {
		return StackTemplateView{}, fmt.Errorf("get template revision: %w", err)
	}
	variables, err := service.TemplateRevisions.GetTemplateRevisionVariables(ctx, command.TenantID, desiredTemplateRevisionID)
	if err != nil {
		return StackTemplateView{}, fmt.Errorf("get template revision variables: %w", err)
	}
	configJSON, err := validateTemplateConfig(command.ConfigJSON, variables)
	if err != nil {
		return StackTemplateView{}, err
	}

	updated, err := service.StackTemplates.UpdateStackTemplateConfig(ctx, command.TenantID, command.StackTemplateID, configJSON)
	if err != nil {
		return StackTemplateView{}, fmt.Errorf("update stack template config: %w", err)
	}
	return stackTemplateView(updated, desiredRevision), nil
}

// ChangeStackTemplateRevision changes desired revision for an existing installed template.
func (service *Service) ChangeStackTemplateRevision(ctx context.Context, command ChangeStackTemplateRevisionCommand) (StackTemplateView, error) {
	_, stackTemplate, err := service.guardStackTemplateWrite(ctx, writeAttempt{Operation: domain.AuditOperationChangeStackTemplateRevision, TenantID: command.TenantID, TargetID: string(command.StackTemplateID)}, command.StackTemplateID, authorization.RelationCanOperate)
	if err != nil {
		return StackTemplateView{}, err
	}
	if err := validateChangeStackTemplateRevisionCommand(command); err != nil {
		return StackTemplateView{}, err
	}

	if stackTemplate.Lifecycle != domain.StackTemplateActive {
		return StackTemplateView{}, fmt.Errorf("%w: lifecycle is %q", ErrStackTemplateRevisionNotChangeable, stackTemplate.Lifecycle)
	}
	if err := service.requireNoRunInFlight(ctx, command.TenantID, command.StackTemplateID); err != nil {
		return StackTemplateView{}, err
	}

	targetRevision, err := service.TemplateRevisionMetadata.GetTemplateRevision(ctx, command.TenantID, command.TargetTemplateRevisionID)
	if err != nil {
		return StackTemplateView{}, fmt.Errorf("get target template revision: %w", err)
	}
	if targetRevision.Status != domain.TemplateRevisionActive {
		return StackTemplateView{}, fmt.Errorf("%w: status is %q", ErrRevisionNotInstallable, targetRevision.Status)
	}
	if stackTemplate.TemplateID != "" && targetRevision.TemplateID != "" && stackTemplate.TemplateID != targetRevision.TemplateID {
		return StackTemplateView{}, fieldError(ErrStackTemplateRevisionNotChangeable, IssueDifferentTemplate,
			"target_template_revision_id is a revision of a different template", "target_template_revision_id")
	}

	variables, err := service.TemplateRevisions.GetTemplateRevisionVariables(ctx, command.TenantID, command.TargetTemplateRevisionID)
	if err != nil {
		return StackTemplateView{}, fmt.Errorf("get target template revision variables: %w", err)
	}
	configJSON := command.ConfigJSON
	if len(configJSON) == 0 {
		configJSON, err = carryForwardConfig(stackTemplate.DesiredConfig(), variables)
		if err != nil {
			return StackTemplateView{}, err
		}
	}
	configJSON, err = validateTemplateConfig(configJSON, variables)
	if err != nil {
		return StackTemplateView{}, err
	}

	updated, err := service.StackTemplates.UpdateStackTemplateDesiredRevision(ctx, command.TenantID, command.StackTemplateID, targetRevision.ID, configJSON)
	if err != nil {
		return StackTemplateView{}, fmt.Errorf("update stack template desired revision: %w", err)
	}
	return stackTemplateView(updated, targetRevision), nil
}

// GetStack returns one tenant-owned stack with installed templates.
func (service *Service) GetStack(ctx context.Context, command GetStackCommand) (StackView, error) {
	if err := validateGetStackCommand(command); err != nil {
		return StackView{}, err
	}
	// The stack is read in the tenant before the check, as authorizeTenantStack
	// does, so another tenant's stack costs what a missing one does (#741).
	if _, err := requirePrincipalAndAuthorizer(ctx, service.Authorization); err != nil {
		return StackView{}, err
	}
	view, err := service.Stacks.GetStackWithTemplates(ctx, command.TenantID, command.StackID)
	if err != nil {
		return StackView{}, fmt.Errorf("get stack: %w", err)
	}
	if err := authorizeStack(ctx, service.Authorization, command.StackID, authorization.RelationCanView); err != nil {
		return StackView{}, err
	}
	if view.Templates == nil {
		view.Templates = []StackTemplateView{}
	}

	if err := service.labelStackTemplates(ctx, command.TenantID, pointers(view.Templates)...); err != nil {
		return StackView{}, err
	}
	var active []*domain.TemplateRun
	for _, stackTemplate := range view.Templates {
		if stackTemplate.ActiveRun != nil {
			active = append(active, stackTemplate.ActiveRun)
		}
	}
	if len(active) > 0 {
		if err := service.labelRunActors(ctx, active...); err != nil {
			return StackView{}, fmt.Errorf("get stack: %w", err)
		}
	}

	caps, err := ResolveStackCapabilities(ctx, service.Authorization, command.StackID)
	if err != nil {
		return StackView{}, fmt.Errorf("resolve stack capabilities: %w", err)
	}
	view.Capabilities = caps
	return view, nil
}

// labelStackTemplates fills each view's labels (name, ref, repository) from
// its desired revision. A view whose revision is not found keeps them empty
// rather than guessing. One lookup covers every view, and reads only the
// revisions they want, not every revision the tenant has recorded.
func (service *Service) labelStackTemplates(ctx context.Context, tenantID domain.TenantID, views ...*StackTemplateView) error {
	if len(views) == 0 {
		return nil
	}
	ids := make([]domain.TemplateRevisionID, 0, len(views))
	for _, view := range views {
		ids = append(ids, view.DesiredTemplateRevisionID)
	}
	revisions, err := service.TemplateRevisions.ListTemplateRevisionsByID(ctx, tenantID, ids)
	if err != nil {
		return fmt.Errorf("list template revisions: %w", err)
	}
	byID := make(map[domain.TemplateRevisionID]domain.TemplateRevision, len(revisions))
	for _, rev := range revisions {
		byID[rev.ID] = rev
	}
	for _, view := range views {
		if rev, ok := byID[view.DesiredTemplateRevisionID]; ok {
			view.label(rev)
		}
	}
	return nil
}

// pointers points at each element of items in place, so the labellers, which
// take pointers to serve single values too, write into the caller's slice.
func pointers[T any](items []T) []*T {
	pointed := make([]*T, len(items))
	for i := range items {
		pointed[i] = &items[i]
	}
	return pointed
}

// stackTemplateView labels a stack template from its desired revision. Writes
// call it with the revision they already hold, so they answer with the same
// fields a read does without a second lookup.
func stackTemplateView(stackTemplate domain.StackTemplate, revision domain.TemplateRevision) StackTemplateView {
	view := StackTemplateView{StackTemplate: stackTemplate}
	view.label(revision)
	return view
}

// label sets the view's labels from revision, its desired one, and leaves the
// rest of the view as it is.
func (view *StackTemplateView) label(revision domain.TemplateRevision) {
	view.DisplayName = revision.Name
	view.SourceRef = revision.SourceRef
	view.RepoOwner = revision.RepoOwner
	view.RepoName = revision.RepoName
	view.RootPath = revision.RootPath
}

// ListStacks returns one page of the stacks the caller can view: those that are
// running first, then the last active first.
func (service *Service) ListStacks(ctx context.Context, command ListStacksCommand) (Page[ListedStack], error) {
	command.Query = strings.TrimSpace(command.Query)
	if err := validateListStacksCommand(command); err != nil {
		return Page[ListedStack]{}, err
	}

	page, err := listAccessibleStacksPage(ctx, service.Authorization, service.Stacks, command.TenantID, command.Page, strings.Fields(command.Query))
	if err != nil {
		return Page[ListedStack]{}, fmt.Errorf("list stacks: %w", err)
	}
	return page, nil
}

// templatesList and templateRevisionsOfTemplateList name the cursors of the
// templates list and of one template's revisions list.
const (
	templatesList                   = "templates"
	templateRevisionsOfTemplateList = "template-revisions-of-template"
)

// ListTemplates returns one page of the tenant's templates, newest first.
func (service *Service) ListTemplates(ctx context.Context, command ListTemplatesCommand) (Page[domain.Template], error) {
	if err := command.Page.Validate(); err != nil {
		return Page[domain.Template]{}, err
	}
	after, err := DecodeCursor[TemplateCursor](templatesList, command.Page.Cursor)
	if err != nil {
		return Page[domain.Template]{}, err
	}
	if err := service.authorizeTemplateRead(ctx, command.TenantID); err != nil {
		return Page[domain.Template]{}, err
	}

	templates, err := service.Templates.ListTemplatesPage(ctx, command.TenantID, after, command.Page.Limit+1)
	if err != nil {
		return Page[domain.Template]{}, fmt.Errorf("list templates: %w", err)
	}
	return PageFrom(templates, command.Page.Limit, templatesList, func(template domain.Template) cursorKey {
		return TemplateCursor{CreatedAt: template.CreatedAt, ID: template.ID}
	}), nil
}

// GetTemplate returns one tenant-owned template.
func (service *Service) GetTemplate(ctx context.Context, command GetTemplateCommand) (domain.Template, error) {
	if err := validateTemplateID(command.TemplateID); err != nil {
		return domain.Template{}, err
	}
	if err := service.authorizeTemplateRead(ctx, command.TenantID); err != nil {
		return domain.Template{}, err
	}

	template, err := service.Templates.GetTemplate(ctx, command.TenantID, command.TemplateID)
	if err != nil {
		return domain.Template{}, fmt.Errorf("get template: %w", err)
	}
	return template, nil
}

// DeleteTemplate deletes a template no stack has installed. The refusal is
// the store's, made in the delete itself, so an install racing the delete
// can't slip between a check and the delete. A sync running across the
// delete finds its template gone and ends.
func (service *Service) DeleteTemplate(ctx context.Context, command DeleteTemplateCommand) error {
	if _, err := service.guardCatalogWrite(ctx, writeAttempt{Operation: domain.AuditOperationDeleteTemplate, TenantID: command.TenantID, TargetID: string(command.TemplateID)}); err != nil {
		return err
	}
	if err := validateTemplateID(command.TemplateID); err != nil {
		return err
	}

	if err := service.Templates.DeleteTemplate(ctx, command.TenantID, command.TemplateID); err != nil {
		return fmt.Errorf("delete template: %w", err)
	}
	return nil
}

// ListTemplateRevisionsForTemplate returns one page of a template's
// revisions, newest first. An unknown template is ErrNotFound, not an empty
// page, so a caller can tell a template with no revision yet from a wrong id.
func (service *Service) ListTemplateRevisionsForTemplate(ctx context.Context, command ListTemplateRevisionsForTemplateCommand) (Page[domain.TemplateRevision], error) {
	if err := validateTemplateID(command.TemplateID); err != nil {
		return Page[domain.TemplateRevision]{}, err
	}
	if err := command.Page.Validate(); err != nil {
		return Page[domain.TemplateRevision]{}, err
	}
	after, err := DecodeCursor[TemplateRevisionCursor](templateRevisionsOfTemplateList, command.Page.Cursor)
	if err != nil {
		return Page[domain.TemplateRevision]{}, err
	}
	if err := service.authorizeTemplateRead(ctx, command.TenantID); err != nil {
		return Page[domain.TemplateRevision]{}, err
	}

	if _, err := service.Templates.GetTemplate(ctx, command.TenantID, command.TemplateID); err != nil {
		return Page[domain.TemplateRevision]{}, fmt.Errorf("get template: %w", err)
	}
	revisions, err := service.Templates.ListTemplateRevisionsBySourcePage(ctx, command.TenantID, command.TemplateID, after, command.Page.Limit+1)
	if err != nil {
		return Page[domain.TemplateRevision]{}, fmt.Errorf("list template revisions: %w", err)
	}
	return PageFrom(revisions, command.Page.Limit, templateRevisionsOfTemplateList, func(revision domain.TemplateRevision) cursorKey {
		return TemplateRevisionCursor{CreatedAt: revision.CreatedAt, ID: revision.ID}
	}), nil
}

// RecordSignIn projects the identity a just-verified token asserted.
//
// It runs no authorization check, by design: the caller is the OIDC callback,
// which invokes this at the instant authentication succeeded and before any
// principal is in the context. There is nothing to authorize — the token is the
// authority for what it says about its own subject, and this writes nothing
// else.
func (service *Service) RecordSignIn(ctx context.Context, profile UserProfile) error {
	if profile.Sub == "" {
		return fmt.Errorf("%w: subject is required", ErrInvalidCommand)
	}
	if err := service.requireUserRepository(); err != nil {
		return err
	}
	return service.Users.UpsertUser(ctx, profile, service.Clock.Now())
}

// SearchUsers matches projected users against the given criteria.
func (service *Service) SearchUsers(ctx context.Context, command SearchUsersCommand) (Page[UserProfile], error) {
	if _, err := requirePrincipal(ctx); err != nil {
		return Page[UserProfile]{}, err
	}
	command.Query = strings.TrimSpace(command.Query)
	// Checked before authorization, as the other commands are: the query
	// says nothing about anyone, and a bad one is the caller's to fix.
	if err := validateSearchUsersCommand(command); err != nil {
		return Page[UserProfile]{}, err
	}
	// The cursor is only a position in the order, so one kept across a
	// changed q still reads: it resumes after that name in the new matches.
	after, err := DecodeCursor[UserCursor](usersList, command.Page.Cursor)
	if err != nil {
		return Page[UserProfile]{}, err
	}
	if err := service.authorizeUserSearch(ctx, command.TenantID, command.StackID); err != nil {
		return Page[UserProfile]{}, err
	}
	if err := service.requireUserRepository(); err != nil {
		return Page[UserProfile]{}, err
	}
	users, err := service.Users.SearchUsers(ctx, command.Query, after, command.Page.Limit+1)
	if err != nil {
		return Page[UserProfile]{}, err
	}
	return PageFrom(users, command.Page.Limit, usersList, func(user UserProfile) cursorKey {
		return UserCursor{DisplayName: user.DisplayName, Sub: user.Sub}
	}), nil
}

// authorizeUserSearch decides who may list the people who have signed in.
// The list is a directory, so a viewer, who can change nothing, has no use for
// it: searching takes operator access or higher on the stack it is for, or
// platform administration for a search not tied to a stack. The stack check
// goes through authorizeTenantStack, so a stack the caller can't see, or one
// in another tenant, is ErrNotFound as everywhere else.
func (service *Service) authorizeUserSearch(ctx context.Context, tenantID domain.TenantID, stackID domain.StackID) error {
	if stackID == "" {
		return authorizeObject(ctx, service.Authorization, authorization.Platform, authorization.RelationCanManagePlatformAccess)
	}
	_, err := service.authorizeTenantStack(ctx, tenantID, stackID, authorization.RelationCanOperate)
	return err
}

// maxSearchQueryLength bounds q, in characters, which goes into LIKE patterns.
const maxSearchQueryLength = 200

// validateSearchUsersCommand checks the query parameters; the handler only
// parses them, so this is the one place their rules live.
func validateSearchUsersCommand(command SearchUsersCommand) error {
	var problems []error
	switch query := strings.TrimSpace(command.Query); {
	case query == "":
		problems = append(problems, parameterError(ErrInvalidCommand, IssueRequired, "q is required", "q"))
	case utf8.RuneCountInString(query) > maxSearchQueryLength:
		problems = append(problems, parameterError(ErrInvalidCommand, IssueTooLong,
			fmt.Sprintf("q must be at most %d characters", maxSearchQueryLength), "q"))
	}
	if err := command.Page.Validate(); err != nil {
		problems = append(problems, err)
	}
	return errors.Join(problems...)
}

// GetTemplateRevisionVariables returns inferred variables for one tenant-owned template revision.
func (service *Service) GetTemplateRevisionVariables(ctx context.Context, command GetTemplateRevisionVariablesCommand) ([]domain.TemplateVariable, error) {
	if err := validateGetTemplateRevisionVariablesCommand(command); err != nil {
		return nil, err
	}
	if err := service.authorizeTemplateRead(ctx, command.TenantID); err != nil {
		return nil, err
	}

	variables, err := service.TemplateRevisions.GetTemplateRevisionVariables(ctx, command.TenantID, command.TemplateRevisionID)
	if err != nil {
		return nil, fmt.Errorf("get template revision variables: %w", err)
	}
	if variables == nil {
		return []domain.TemplateVariable{}, nil
	}

	return variables, nil
}

func (service *Service) ListStackGrants(ctx context.Context, command ListStackGrantsCommand) (ListStackGrantsResult, error) {
	if _, err := requirePrincipalAndAuthorizer(ctx, service.Authorization); err != nil {
		return ListStackGrantsResult{}, err
	}
	if _, err := service.authorizeTenantStack(ctx, command.TenantID, command.StackID, authorization.RelationCanManageAccess); err != nil {
		return ListStackGrantsResult{}, err
	}
	if err := service.requireUserRepository(); err != nil {
		return ListStackGrantsResult{}, err
	}
	object, err := authorization.ObjectFromID(authorization.TypeStack, string(command.StackID))
	if err != nil {
		return ListStackGrantsResult{}, fmt.Errorf("list grants stack: %w", err)
	}
	grants, err := service.Authorization.ListGrants(ctx, object)
	if err != nil {
		return ListStackGrantsResult{}, err
	}

	views, err := service.grantViews(ctx, grants)
	if err != nil {
		return ListStackGrantsResult{}, err
	}
	return ListStackGrantsResult{Grants: views}, nil
}

// grantViews resolves each grant's person from the identity projection, for
// display. One lookup serves every grant, rather than one per grant: this read
// used to be an N+1 of IdP admin API calls, which put the customer's IdP on
// the critical path for rendering a list.
func (service *Service) grantViews(ctx context.Context, grants []authorization.Grant) ([]GrantView, error) {
	subs := make([]string, 0, len(grants))
	for _, grant := range grants {
		subs = append(subs, grant.Subject().ID())
	}
	profiles, err := service.Users.UsersBySubs(ctx, subs)
	if err != nil {
		return nil, err
	}

	views := make([]GrantView, 0, len(grants))
	for _, grant := range grants {
		userSub := grant.Subject().ID()
		profile := profiles[userSub]
		views = append(views, GrantView{UserSub: userSub, Role: grant.Relation().String(), DisplayName: profile.nameOr(userSub), Email: profile.Email})
	}
	return views, nil
}

// convergeGrant leaves subject holding exactly desired on object, or nothing
// when desired is the zero Relation, and runs inside the caller's
// transaction. Converging rather than delete-then-write
// means stale roles go and desired is written only when it isn't already
// held, so the subject is never left with no role in between, and a repeated
// request writes nothing: OpenFGA refuses a write of a tuple that exists.
//
// guard, when set, sees object's grants and the ones the subject holds before
// anything changes; an error from it leaves both as they were. The grants the
// subject held before are returned.
//
// Only object's grants are read or changed, so a person's platform role and
// their stack roles never touch each other.
func convergeGrant(ctx context.Context, auth *authorization.Authorization, object authorization.Object, subject authorization.Subject, desired authorization.Relation, guard func(grants, held []authorization.Grant) error) ([]authorization.Grant, error) {
	grants, err := auth.ListGrants(ctx, object)
	if err != nil {
		return nil, err
	}

	held := heldBy(grants, subject)
	if guard != nil {
		if err := guard(grants, held); err != nil {
			return nil, err
		}
	}

	var stale []authorization.Grant
	alreadyHeld := false
	for _, grant := range held {
		if grant.Relation() == desired {
			alreadyHeld = true
			continue
		}
		stale = append(stale, grant)
	}
	if len(stale) > 0 {
		if err := auth.Revoke(ctx, stale...); err != nil {
			return nil, err
		}
	}
	if !alreadyHeld && desired != (authorization.Relation{}) {
		grant, err := authorization.NewGrant(subject, object, desired)
		if err != nil {
			return nil, err
		}
		if err := auth.Grant(ctx, grant); err != nil {
			return nil, err
		}
	}
	return held, nil
}

// heldBy is the grants, among grants, that subject holds.
func heldBy(grants []authorization.Grant, subject authorization.Subject) []authorization.Grant {
	var held []authorization.Grant
	for _, grant := range grants {
		if grant.Subject().String() == subject.String() {
			held = append(held, grant)
		}
	}
	return held
}

// highestRole is the highest rung of ladder, lowest first, among held, and ""
// when held holds none. A person holds one role until a race (#422) leaves
// them two, and the audit records the access a change took away, not
// whichever role ListGrants, sorted by name, happened to put first.
func highestRole(held []authorization.Grant, ladder []authorization.Relation) string {
	highest := -1
	for _, grant := range held {
		highest = max(highest, slices.Index(ladder, grant.Relation()))
	}
	if highest < 0 {
		return ""
	}
	return ladder[highest].String()
}

// soleHolder reports whether held, one person's grants on an object, include
// top while grants, everyone's on it, hold no other: taking top from that
// person would leave the object with nobody who has it. It looks at every role
// the person holds, not one of them, since a race (#422) can leave a person
// with two.
func soleHolder(grants, held []authorization.Grant, top authorization.Relation) bool {
	isTop := func(grant authorization.Grant) bool { return grant.Relation() == top }
	holders := 0
	for _, grant := range grants {
		if isTop(grant) {
			holders++
		}
	}
	return holders == 1 && slices.ContainsFunc(held, isTop)
}

//nolint:gocognit // Authorization logic; split it only as a reviewed refactor.
func (service *Service) AssignStackRole(ctx context.Context, command AssignStackRoleCommand) (AssignRoleResult, error) {
	principal, _, err := service.guardStackWrite(ctx, writeAttempt{Operation: domain.AuditOperationAssignStackRole, TenantID: command.TenantID, TargetID: command.UserSub}, command.StackID, authorization.RelationCanManageAccess)
	if err != nil {
		return AssignRoleResult{}, err
	}

	// Reject an unknown role here rather than letting the handler retry it
	// forever against a payload it can never parse. The sub's shape is checked
	// with it, before the lookup, so one response reports both.
	desired, roleErr := authorization.GrantRelation(command.Role)
	subject, subErr := authorization.SubjectFromOIDCSub(command.UserSub)
	var problems []error
	if roleErr != nil || !slices.Contains(stackRoles, desired) {
		problems = append(problems, fieldError(ErrInvalidCommand, IssueUnsupported, "role must be one a stack can grant", "role"))
	}
	if subErr != nil {
		problems = append(problems, fieldError(ErrInvalidCommand, IssueInvalidFormat, "user_sub is not a valid subject", "user_sub"))
	}
	if len(problems) > 0 {
		return AssignRoleResult{}, errors.Join(problems...)
	}

	if service.Work == nil {
		return AssignRoleResult{}, fmt.Errorf("unit of work not configured")
	}
	if err := service.requireUserRepository(); err != nil {
		return AssignRoleResult{}, err
	}

	// The projection is the only place openplan knows a person exists, so this
	// check is where the accepted limitation is actually enforced: a subject
	// that has never signed in cannot be granted a role. It is unconditional —
	// previously it was skipped whenever no directory was configured, which
	// made "can this user be granted?" depend on deployment wiring.
	profiles, err := service.Users.UsersBySubs(ctx, []string{command.UserSub})
	if err != nil {
		return AssignRoleResult{}, err
	}
	target, known := profiles[command.UserSub]
	if !known {
		return AssignRoleResult{}, fieldError(ErrUserNotProvisioned, IssueNotSignedIn,
			"that person hasn't signed in to openplan yet; they need to sign in once before a role can be granted", "user_sub")
	}

	object, err := authorization.ObjectFromID(authorization.TypeStack, string(command.StackID))
	if err != nil {
		return AssignRoleResult{}, fmt.Errorf("assign role stack: %w", err)
	}

	// Everything below runs inside the transaction, including the read the
	// last-owner guard depends on, so the guard and the write see one state.
	// The stack is held first: a role granted as it is deleted would outlive
	// it, and open what is left of it to whoever got the role.
	// #422: under READ COMMITTED that read takes no lock, so two demotions of
	// different owners can still both pass it.
	var before []authorization.Grant
	if err := service.Work.InTx(ctx, func(ctx context.Context, repository TxRepo, _ queue.Enqueuer) error {
		if err := repository.HoldStack(ctx, command.TenantID, command.StackID); err != nil {
			return err
		}
		var err error
		before, err = convergeGrant(ctx, service.Authorization, object, subject, desired, func(grants, held []authorization.Grant) error {
			if desired != authorization.RelationOwner && soleHolder(grants, held, authorization.RelationOwner) {
				return fmt.Errorf("%w: assign another owner before changing this role", ErrLastOwner)
			}
			return nil
		})
		if err != nil {
			return err
		}

		return appendAuditEvent(ctx, repository, domain.SecurityAuditEvent{
			ActorSubject: principal.Subject,
			Action:       domain.AuditActionGrant,
			TargetUser:   command.UserSub,
			TenantID:     command.TenantID,
			StackID:      command.StackID,
			OldRole:      highestRole(before, stackRoles),
			NewRole:      command.Role,
			Outcome:      domain.AuditOutcomeSuccess,
		})
	}); err != nil {
		if errors.Is(err, ErrLastOwner) {
			service.auditRejection(ctx, principal, domain.SecurityAuditEvent{
				Action:     domain.AuditActionGrant,
				TargetUser: command.UserSub,
				TenantID:   command.TenantID,
				StackID:    command.StackID,
				OldRole:    authorization.RelationOwner.String(),
				NewRole:    command.Role,
				Operation:  domain.AuditOperationAssignStackRole,
				Reason:     domain.AuditReasonLastOwner,
				TargetID:   command.UserSub,
			})
			return AssignRoleResult{}, err
		}
		return AssignRoleResult{}, fmt.Errorf("assign stack role: %w", err)
	}

	// The display fields come from the lookup already done above, so the
	// caller can render the new row without re-reading the grants list.
	return AssignRoleResult{
		Grant: GrantView{
			UserSub:     command.UserSub,
			Role:        command.Role,
			DisplayName: cmp.Or(target.DisplayName, command.UserSub),
			Email:       target.Email,
		},
		// From the same in-transaction read the last-owner guard uses, not a
		// second look after the write.
		Created: len(before) == 0,
	}, nil
}

func (service *Service) RevokeStackRole(ctx context.Context, command RevokeStackRoleCommand) error {
	principal, _, err := service.guardStackWrite(ctx, writeAttempt{Operation: domain.AuditOperationRevokeStackRole, TenantID: command.TenantID, TargetID: command.UserSub}, command.StackID, authorization.RelationCanManageAccess)
	if err != nil {
		return err
	}

	object, err := authorization.ObjectFromID(authorization.TypeStack, string(command.StackID))
	if err != nil {
		return fmt.Errorf("revoke role stack: %w", err)
	}
	if service.Work == nil {
		return fmt.Errorf("unit of work not configured")
	}
	subject, err := authorization.SubjectFromOIDCSub(command.UserSub)
	if err != nil {
		return fmt.Errorf("%w: invalid user sub", ErrInvalidCommand)
	}

	// The read, the last-owner guard and the revoke run in one transaction, as
	// AssignStackRole's do, with the same gap: two revokes of different owners
	// at once can both pass the guard (#244).
	if err := service.Work.InTx(ctx, func(ctx context.Context, repository TxRepo, _ queue.Enqueuer) error {
		if err := repository.HoldStack(ctx, command.TenantID, command.StackID); err != nil {
			return err
		}
		// Revoking what is not held is not an error: the caller asked for the
		// subject to have no access, and they already have none.
		held, err := convergeGrant(ctx, service.Authorization, object, subject, authorization.Relation{}, func(grants, held []authorization.Grant) error {
			if soleHolder(grants, held, authorization.RelationOwner) {
				return fmt.Errorf("%w: cannot remove the last owner; assign another owner first", ErrLastOwner)
			}
			return nil
		})
		if err != nil {
			return err
		}

		return appendAuditEvent(ctx, repository, domain.SecurityAuditEvent{
			ActorSubject: principal.Subject,
			Action:       domain.AuditActionRevoke,
			TargetUser:   command.UserSub,
			TenantID:     command.TenantID,
			StackID:      command.StackID,
			OldRole:      highestRole(held, stackRoles),
			Outcome:      domain.AuditOutcomeSuccess,
		})
	}); err != nil {
		if errors.Is(err, ErrLastOwner) {
			service.auditRejection(ctx, principal, domain.SecurityAuditEvent{
				Action:     domain.AuditActionRevoke,
				TargetUser: command.UserSub,
				TenantID:   command.TenantID,
				StackID:    command.StackID,
				OldRole:    authorization.RelationOwner.String(),
				Operation:  domain.AuditOperationRevokeStackRole,
				Reason:     domain.AuditReasonLastOwner,
				TargetID:   command.UserSub,
			})
			return err
		}
		return fmt.Errorf("revoke stack role: %w", err)
	}

	return nil
}

// stackRoles and platformRoles are the roles a stack and the platform grant,
// each lowest first, the order the model's ladder ranks them in.
// GrantRelation admits both sets for either, and OpenFGA would refuse an owner
// on the platform, or an admin on a stack, only at the write, as a server
// error; checking here makes it the caller's 422.
var stackRoles = []authorization.Relation{
	authorization.RelationViewer,
	authorization.RelationOperator,
	authorization.RelationApprover,
	authorization.RelationOwner,
}

var platformRoles = []authorization.Relation{
	authorization.RelationViewer,
	authorization.RelationEditor,
	authorization.RelationAdmin,
}

// ListPlatformGrants lists who holds a platform role.
func (service *Service) ListPlatformGrants(ctx context.Context, command ListPlatformGrantsCommand) (ListPlatformGrantsResult, error) {
	if err := authorizeObject(ctx, service.Authorization, authorization.Platform, authorization.RelationCanManagePlatformAccess); err != nil {
		return ListPlatformGrantsResult{}, err
	}
	if err := service.requireUserRepository(); err != nil {
		return ListPlatformGrantsResult{}, err
	}
	grants, err := service.Authorization.ListGrants(ctx, authorization.Platform)
	if err != nil {
		return ListPlatformGrantsResult{}, err
	}
	views, err := service.grantViews(ctx, grants)
	if err != nil {
		return ListPlatformGrantsResult{}, err
	}
	return ListPlatformGrantsResult{Grants: views}, nil
}

// AssignPlatformRole sets one person's platform role, as AssignStackRole does
// for a stack. The last admin can't be demoted: see setPlatformRole.
func (service *Service) AssignPlatformRole(ctx context.Context, command AssignPlatformRoleCommand) (AssignRoleResult, error) {
	principal, err := service.guardObjectWrite(ctx, writeAttempt{Operation: domain.AuditOperationAssignPlatformRole, TenantID: command.TenantID, TargetID: command.UserSub}, authorization.Platform, authorization.RelationCanManagePlatformAccess)
	if err != nil {
		return AssignRoleResult{}, err
	}

	// Role and sub are checked together, so one response reports both.
	desired, roleErr := authorization.GrantRelation(command.Role)
	subject, subErr := authorization.SubjectFromOIDCSub(command.UserSub)
	var problems []error
	if roleErr != nil || !slices.Contains(platformRoles, desired) {
		problems = append(problems, fieldError(ErrInvalidCommand, IssueUnsupported, "role must be one the platform can grant", "role"))
	}
	if subErr != nil {
		problems = append(problems, fieldError(ErrInvalidCommand, IssueInvalidFormat, "user_sub is not a valid subject", "user_sub"))
	}
	if len(problems) > 0 {
		return AssignRoleResult{}, errors.Join(problems...)
	}

	if service.Work == nil {
		return AssignRoleResult{}, fmt.Errorf("unit of work not configured")
	}
	if err := service.requireUserRepository(); err != nil {
		return AssignRoleResult{}, err
	}
	// Someone who has never signed in has no projected row, and can't be
	// granted anything, here as on a stack.
	profiles, err := service.Users.UsersBySubs(ctx, []string{command.UserSub})
	if err != nil {
		return AssignRoleResult{}, err
	}
	target, known := profiles[command.UserSub]
	if !known {
		return AssignRoleResult{}, fieldError(ErrUserNotProvisioned, IssueNotSignedIn,
			"that person hasn't signed in to openplan yet; they need to sign in once before a role can be granted", "user_sub")
	}

	before, err := service.setPlatformRole(ctx, principal, domain.AuditOperationAssignPlatformRole, platformRoleChange{
		TenantID: command.TenantID, Subject: subject, Desired: desired,
	})
	if err != nil {
		return AssignRoleResult{}, fmt.Errorf("assign platform role: %w", err)
	}

	return AssignRoleResult{
		Grant: GrantView{
			UserSub:     command.UserSub,
			Role:        command.Role,
			DisplayName: cmp.Or(target.DisplayName, command.UserSub),
			Email:       target.Email,
		},
		Created: len(before) == 0,
	}, nil
}

// RevokePlatformRole removes every platform role the person holds. Revoking
// what isn't held is not an error: they already have no platform role, which
// is what the caller asked for. The last admin can't be removed: see
// setPlatformRole.
func (service *Service) RevokePlatformRole(ctx context.Context, command RevokePlatformRoleCommand) error {
	principal, err := service.guardObjectWrite(ctx, writeAttempt{Operation: domain.AuditOperationRevokePlatformRole, TenantID: command.TenantID, TargetID: command.UserSub}, authorization.Platform, authorization.RelationCanManagePlatformAccess)
	if err != nil {
		return err
	}
	if service.Work == nil {
		return fmt.Errorf("unit of work not configured")
	}
	subject, err := authorization.SubjectFromOIDCSub(command.UserSub)
	if err != nil {
		return fmt.Errorf("%w: invalid user sub", ErrInvalidCommand)
	}

	if _, err := service.setPlatformRole(ctx, principal, domain.AuditOperationRevokePlatformRole, platformRoleChange{
		TenantID: command.TenantID, Subject: subject,
	}); err != nil {
		return fmt.Errorf("revoke platform role: %w", err)
	}
	return nil
}

// ApproveRun approves a plan waiting for approval and starts the workflow that
// applies it. Approval, its audit record and the start intent commit together.
// It returns the run as a read of it would, now approved, so the client can
// follow the apply without reading it again.
//
// The plan has to still describe desired state. Config and revision cannot
// change while a run is in flight, so this only refuses when something got
// past that rule; it is the backstop, not the gate.
func (service *Service) ApproveRun(ctx context.Context, command ApproveRunCommand) (domain.TemplateRun, error) {
	principal, run, stackTemplate, err := service.guardRunWrite(ctx, writeAttempt{Operation: domain.AuditOperationApproveRun, TenantID: command.TenantID, TargetID: string(command.RunID)}, command.RunID, authorization.RelationCanApprove)
	if err != nil {
		return domain.TemplateRun{}, err
	}
	actor := domain.UserID(principal.Subject)

	if run.Status != domain.TemplateRunWaitingApproval {
		service.auditApprovalRejection(ctx, principal, command, stackTemplate.StackID, domain.AuditReasonRunNotApprovable)
		return domain.TemplateRun{}, fmt.Errorf("approve template run: %w", ErrRunNotApprovable)
	}
	if stackTemplate.PendingPlanRunID != run.ID || stackTemplate.PlanState() != domain.PlanMatches {
		service.auditApprovalRejection(ctx, principal, command, stackTemplate.StackID, domain.AuditReasonPlanStale)
		return domain.TemplateRun{}, &PlanStaleError{RunNumber: run.RunNumber, PlanState: stackTemplate.PlanState()}
	}
	templateRevision, err := service.TemplateRevisionMetadata.GetTemplateRevision(ctx, command.TenantID, run.TemplateRevisionID)
	if err != nil {
		return domain.TemplateRun{}, fmt.Errorf("get template revision metadata: %w", err)
	}
	// Described before the approval commits, as StartTemplateRun labels its
	// run before creating it: a lookup failing after the commit would answer
	// 500 for an approval whose apply is already queued, and a retry would
	// then be refused as not approvable.
	if err := service.describeTemplateRun(ctx, &run); err != nil {
		return domain.TemplateRun{}, fmt.Errorf("approve template run: %w", err)
	}

	approval := domain.TemplateRunApproval{
		RunID:      command.RunID,
		TenantID:   command.TenantID,
		ApprovedBy: actor,
		ApprovedAt: service.Clock.Now(),
	}
	request, err := startWorkflowRequest(KindStartTemplateApply, StartTemplateApplyPayload(templateRunWorkflowInput(run, templateRevision)), actor, command.TenantID)
	if err != nil {
		return domain.TemplateRun{}, err
	}
	if err := service.Work.InTx(ctx, func(ctx context.Context, repository TxRepo, enqueuer queue.Enqueuer) error {
		if err := repository.ApproveTemplateRun(ctx, approval); err != nil {
			return err
		}
		if err := appendAuditEvent(ctx, repository, runAuditEvent(domain.AuditActionApprovalGranted, actor, stackTemplate.StackID, run)); err != nil {
			return err
		}
		return enqueuer.Enqueue(ctx, request)
	}); err != nil {
		// The store lets one of two racing approvals through and fails the other.
		if errors.Is(err, ErrRunNotApprovable) {
			service.auditApprovalRejection(ctx, principal, command, stackTemplate.StackID, domain.AuditReasonRunNotApprovable)
		}
		return domain.TemplateRun{}, fmt.Errorf("approve template run: %w", err)
	}

	// Status is the only field of the run the approval writes. Who approved it
	// shows up later, as the actor of the apply execution, which has not
	// started yet.
	run.Status = domain.TemplateRunApproved
	return run, nil
}

// runAuditEvent is the audit event for what someone did about a run's plan:
// approved it, by hand or by starting the run with auto-approve, or discarded
// it. It names the run and its stack, so the log says what they acted on.
func runAuditEvent(action domain.AuditAction, actor domain.UserID, stackID domain.StackID, run domain.TemplateRun) domain.SecurityAuditEvent {
	return domain.SecurityAuditEvent{
		ActorSubject: string(actor),
		Action:       action,
		TenantID:     run.TenantID,
		StackID:      stackID,
		Outcome:      domain.AuditOutcomeSuccess,
		TargetID:     string(run.ID),
	}
}

// auditApprovalRejection records an approval the run's state stopped, from someone
// allowed to approve it. A double-clicked approve writes one too, which is accurate:
// the second click was stopped.
func (service *Service) auditApprovalRejection(ctx context.Context, principal authentication.Principal, command ApproveRunCommand, stackID domain.StackID, reason domain.AuditReason) {
	service.auditRejection(ctx, principal, domain.SecurityAuditEvent{
		Action:    domain.AuditActionApprovalRejected,
		TenantID:  command.TenantID,
		StackID:   stackID,
		Operation: domain.AuditOperationApproveRun,
		Reason:    reason,
		TargetID:  string(command.RunID),
	})
}

// requireNoRunInFlight refuses to change a stack template's desired state while
// one of its runs is unfinished. A run snapshots desired state when it starts,
// and a plan waiting for approval is a promise about that snapshot: letting
// desired move underneath it would leave the person approving it reviewing
// one thing while the template says another. Discard or finish the run first.
func (service *Service) requireNoRunInFlight(ctx context.Context, tenantID domain.TenantID, stackTemplateID domain.StackTemplateID) error {
	runs, err := service.TemplateRuns.ListTemplateRuns(ctx, tenantID, stackTemplateID)
	if err != nil {
		return fmt.Errorf("list template runs: %w", err)
	}
	for _, run := range runs {
		if !run.Status.Terminal() {
			return &RunInFlightError{RunNumber: run.RunNumber, Status: run.Status}
		}
	}
	return nil
}

// templateRunWorkflowInput is what both of a run's workflows start from: the
// run's own snapshot, and where its source lives. The apply workflow takes the
// same input as the plan workflow, because it fetches the same commit again
// and applies the plan saved under the same run.
func templateRunWorkflowInput(run domain.TemplateRun, templateRevision domain.TemplateRevision) domain.TemplateRunWorkflowInput {
	return domain.TemplateRunWorkflowInput{
		RunID:             run.ID,
		TenantID:          run.TenantID,
		StackTemplateID:   run.StackTemplateID,
		Operation:         run.Operation,
		SourceRef:         run.SourceRef,
		ResolvedCommitSHA: run.ResolvedCommitSHA,
		WorkspaceName:     run.WorkspaceName,
		RepoOwner:         templateRevision.RepoOwner,
		RepoName:          templateRevision.RepoName,
		RootPath:          templateRevision.RootPath,
		ConfigJSON:        run.ConfigJSON,
		AutoApprove:       run.AutoApprove,
	}
}

// DiscardRun throws away a plan waiting for approval, or approved but not yet
// claimed by its apply. Neither has a workflow running: the plan workflow ended
// with the plan, and the apply workflow has not begun. So discarding is one
// write, which also drops the saved plan's key; a run past that point has
// nothing left to discard and is refused. Any operator may discard a plan
// someone else started or approved, so the discard commits only with the audit
// event that says who did.
func (service *Service) DiscardRun(ctx context.Context, command DiscardRunCommand) error {
	principal, run, stackTemplate, err := service.guardRunWrite(ctx, writeAttempt{Operation: domain.AuditOperationDiscardRun, TenantID: command.TenantID, TargetID: string(command.RunID)}, command.RunID, authorization.RelationCanOperate)
	if err != nil {
		return err
	}
	actor := domain.UserID(principal.Subject)

	discard := domain.TemplateRunDiscard{
		RunID:       command.RunID,
		TenantID:    command.TenantID,
		RequestedBy: actor,
		Reason:      command.Reason,
		RequestedAt: service.Clock.Now(),
	}
	if err := service.Work.InTx(ctx, func(ctx context.Context, repository TxRepo, _ queue.Enqueuer) error {
		discarded, err := repository.DiscardTemplateRun(ctx, discard)
		if err != nil {
			return err
		}
		if !discarded {
			return ErrRunNotDiscardable
		}
		return appendAuditEvent(ctx, repository, runAuditEvent(domain.AuditActionRunDiscarded, actor, stackTemplate.StackID, run))
	}); err != nil {
		return fmt.Errorf("discard template run: %w", err)
	}

	return nil
}

// EndRun ends a queued or running run whose workflow is gone, by an
// operator's hand. A run is carried by its workflow, and only that workflow
// ends it; when Temporal has lost the workflow, or has it closed without this
// database ever hearing (a restore, a crash that took Temporal's store), the
// run would stay in flight forever and block its stack template. Ending it
// marks it failed, with a summary of what Temporal said, so the next plan
// shows what is real.
//
// Temporal is asked first, and the answer decides: a workflow still running
// will end the run itself, so the end is refused rather than racing it; no
// answer at all refuses too, since a gone workflow and an unreachable Temporal
// look the same from here and only one of them is safe to act on. The check
// and the write are not one transaction. The one writer that could appear
// between them is a start intent still queued for a queued run, and a
// workflow that starts against an ended run fails cleanly: its running write
// is refused, and its failed write finds the run already failed.
func (service *Service) EndRun(ctx context.Context, command EndRunCommand) error {
	principal, run, _, err := service.guardRunWrite(ctx, writeAttempt{Operation: domain.AuditOperationEndRun, TenantID: command.TenantID, TargetID: string(command.RunID)}, command.RunID, authorization.RelationCanOperate)
	if err != nil {
		return err
	}
	actor := domain.UserID(principal.Subject)
	if run.Status != domain.TemplateRunQueued && run.Status != domain.TemplateRunRunning {
		return fmt.Errorf("end template run: %w", ErrRunNotEndable)
	}
	workflows, err := service.Workflows.DescribeTemplateRunWorkflows(ctx, command.TenantID, command.RunID)
	if err != nil {
		return fmt.Errorf("end template run: %w: %w", ErrWorkflowsUnavailable, err)
	}
	for _, workflow := range workflows {
		if workflow.State == domain.TemplateRunWorkflowRunning {
			return fmt.Errorf("end template run: %w", &RunWorkflowRunningError{RunNumber: run.RunNumber})
		}
	}

	executions, err := service.TemplateRuns.ListTemplateRunExecutions(ctx, command.TenantID, command.RunID)
	if err != nil {
		return fmt.Errorf("end template run: list template run executions: %w", err)
	}
	carrier := carrierWorkflow(run, executions, workflows)
	end := domain.TemplateRunEnd{
		RunID:      command.RunID,
		TenantID:   command.TenantID,
		EndedBy:    actor,
		Reason:     command.Reason,
		EndedAt:    service.Clock.Now(),
		Summary:    endedRunSummary(run, carrier),
		WorkflowID: carrier.WorkflowID,
	}
	if err := service.Work.InTx(ctx, func(ctx context.Context, repository TxRepo, _ queue.Enqueuer) error {
		ended, err := repository.EndTemplateRun(ctx, end)
		if err != nil {
			return err
		}
		if !ended {
			return ErrRunNotEndable
		}
		return nil
	}); err != nil {
		return fmt.Errorf("end template run: %w", err)
	}
	return nil
}

// carrierWorkflow is the workflow that carries the run: the one whose
// execution is running, or, for a run no workflow has claimed, the one that
// would claim it, which is the plan workflow unless the run is auto-approved.
// Its answer from Temporal is what the ended run reports, and a queued run's
// failed execution is recorded under its id.
func carrierWorkflow(run domain.TemplateRun, executions []domain.TemplateRunWorkflowExecution, workflows []domain.TemplateRunWorkflow) domain.TemplateRunWorkflow {
	phase := domain.RunPhasePlan
	if run.AutoApprove {
		phase = domain.RunPhaseApply
	}
	for _, execution := range executions {
		if execution.Status == domain.TemplateRunExecutionRunning {
			phase = execution.Phase
		}
	}
	for _, workflow := range workflows {
		if workflow.Phase == phase {
			return workflow
		}
	}
	return domain.TemplateRunWorkflow{}
}

// endedRunSummary is what an ended run says about itself: that an operator
// ended it, what Temporal held of the workflow that carried it, and, for a
// run that can change infrastructure, that the next step is a plan.
func endedRunSummary(run domain.TemplateRun, carrier domain.TemplateRunWorkflow) string {
	summary := "Ended by an operator: its workflow was not found in Temporal, so nothing could finish it."
	if carrier.State == domain.TemplateRunWorkflowClosed {
		summary = fmt.Sprintf("Ended by an operator: its workflow had already ended in Temporal (%s), but the run never recorded that.", carrier.CloseStatus)
	}
	if run.Operation != domain.OperationPlan {
		summary += " If its apply had started, the infrastructure may have changed: plan again before relying on this stack."
	}
	return summary
}

// GetTemplateRun returns one tenant-owned run, with the workflow executions
// that carried it. Only this read loads them: every other run endpoint reads
// the run for authorization alone.
func (service *Service) GetTemplateRun(ctx context.Context, command GetTemplateRunCommand) (domain.TemplateRun, error) {
	if err := validateRunID(command.RunID); err != nil {
		return domain.TemplateRun{}, err
	}

	run, err := service.authorizedTemplateRun(ctx, command.TenantID, command.RunID, authorization.RelationCanView)
	if err != nil {
		return domain.TemplateRun{}, fmt.Errorf("get template run: %w", err)
	}
	if err := service.describeTemplateRun(ctx, &run); err != nil {
		return domain.TemplateRun{}, fmt.Errorf("get template run: %w", err)
	}

	return run, nil
}

// describeTemplateRun fills in what a read of one run shows beyond its row:
// its workflow executions, and display names for everyone on it. Approval
// answers with the same shape, so both go through here.
func (service *Service) describeTemplateRun(ctx context.Context, run *domain.TemplateRun) error {
	executions, err := service.TemplateRuns.ListTemplateRunExecutions(ctx, run.TenantID, run.ID)
	if err != nil {
		return fmt.Errorf("list template run executions: %w", err)
	}
	run.Executions = executions
	return service.labelRunActors(ctx, run)
}

// ListTemplateRuns returns tenant-owned runs for one stack template, most recent first,
// visible to anyone who can view the owning stack.
func (service *Service) ListTemplateRuns(ctx context.Context, command ListTemplateRunsCommand) (Page[domain.TemplateRun], error) {
	if err := validateListTemplateRunsCommand(command); err != nil {
		return Page[domain.TemplateRun]{}, err
	}
	before, err := DecodeCursor[templateRunCursor](templateRunsList, command.Page.Cursor)
	if err != nil {
		return Page[domain.TemplateRun]{}, err
	}

	if _, err := service.authorizeStackTemplate(ctx, command.TenantID, command.StackTemplateID, authorization.RelationCanView); err != nil {
		return Page[domain.TemplateRun]{}, fmt.Errorf("list template runs: %w", err)
	}

	beforeRunNumber := 0
	if before != nil {
		beforeRunNumber = before.RunNumber
	}
	runs, err := service.TemplateRuns.ListTemplateRunsPage(ctx, command.TenantID, command.StackTemplateID, beforeRunNumber, command.Page.Limit+1)
	if err != nil {
		return Page[domain.TemplateRun]{}, fmt.Errorf("list template runs: %w", err)
	}
	page := PageFrom(runs, command.Page.Limit, templateRunsList, func(run domain.TemplateRun) cursorKey {
		return templateRunCursor{RunNumber: run.RunNumber}
	})
	if len(page.Items) == 0 {
		return page, nil
	}
	if err := service.labelRunActors(ctx, pointers(page.Items)...); err != nil {
		return Page[domain.TemplateRun]{}, fmt.Errorf("list template runs: %w", err)
	}

	return page, nil
}

// GetTemplateRunByNumber returns one run of a stack template by its number,
// with its workflow executions, as GetTemplateRun does by ID. Anyone who can
// view the owning stack can read it; a number with no run is not found.
func (service *Service) GetTemplateRunByNumber(ctx context.Context, command GetTemplateRunByNumberCommand) (domain.TemplateRun, error) {
	switch {
	case command.StackTemplateID == "":
		return domain.TemplateRun{}, fmt.Errorf("%w: stack template id is required", ErrInvalidCommand)
	case command.RunNumber < 1:
		// Run numbers start at 1, so this one names no run.
		return domain.TemplateRun{}, ErrNotFound
	}
	if _, err := service.authorizeStackTemplate(ctx, command.TenantID, command.StackTemplateID, authorization.RelationCanView); err != nil {
		return domain.TemplateRun{}, fmt.Errorf("get template run by number: %w", err)
	}
	run, err := service.TemplateRuns.GetTemplateRunByNumber(ctx, command.TenantID, command.StackTemplateID, command.RunNumber)
	if err != nil {
		return domain.TemplateRun{}, fmt.Errorf("get template run by number: %w", err)
	}
	if err := service.describeTemplateRun(ctx, &run); err != nil {
		return domain.TemplateRun{}, fmt.Errorf("get template run by number: %w", err)
	}
	return run, nil
}

// labelRunActors fills the display name of everyone on each run: who started
// it, who discarded it (empty when nobody did), and the actor of each of its
// executions. A name is the users projection's for the subject, or the subject
// itself when it has no row, as a grants list labels one. One lookup covers
// every run.
func (service *Service) labelRunActors(ctx context.Context, runs ...*domain.TemplateRun) error {
	if err := service.requireUserRepository(); err != nil {
		return err
	}
	subs := make([]string, 0, len(runs))
	for _, run := range runs {
		subs = append(subs, string(run.TriggerActor), string(run.DiscardedBy))
		for _, execution := range run.Executions {
			subs = append(subs, string(execution.Actor))
		}
	}
	profiles, err := service.Users.UsersBySubs(ctx, subs)
	if err != nil {
		return fmt.Errorf("look up run actors: %w", err)
	}
	label := func(sub domain.UserID) string {
		return profiles[string(sub)].nameOr(string(sub))
	}
	for _, run := range runs {
		run.TriggerActorDisplayName = label(run.TriggerActor)
		run.DiscardedByDisplayName = label(run.DiscardedBy)
		for i := range run.Executions {
			run.Executions[i].ActorDisplayName = label(run.Executions[i].Actor)
		}
	}
	return nil
}

// GetTemplateRunLog returns one log after checking that the run belongs to the tenant.
// Only a complete log has a body: a live or lost one is refused before the
// object store is asked for something it doesn't hold.
func (service *Service) GetTemplateRunLog(ctx context.Context, command GetTemplateRunLogCommand) ([]byte, error) {
	log, err := service.GetTemplateRunLogMetadata(ctx, command)
	if err != nil {
		return nil, err
	}
	switch log.State {
	case domain.TemplateRunLogLive:
		return nil, ErrTemplateRunLogLive
	case domain.TemplateRunLogLost:
		return nil, ErrTemplateRunLogLost
	case domain.TemplateRunLogComplete:
		// The one state with a body: read on.
	}

	content, err := service.TemplateRunLogs.ReadTemplateRunLog(ctx, log)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("read template run log: %w", ErrNotFound)
		}
		return nil, fmt.Errorf("read template run log: %w", err)
	}

	return content, nil
}

// GetTemplateRunLogMetadata is an authorized read of one log's row, with the
// state derived: a live row of a finished run is lost.
func (service *Service) GetTemplateRunLogMetadata(ctx context.Context, command GetTemplateRunLogCommand) (domain.TemplateRunLog, error) {
	if err := validateGetTemplateRunLogCommand(command); err != nil {
		return domain.TemplateRunLog{}, err
	}

	run, err := service.authorizedTemplateRun(ctx, command.TenantID, command.RunID, authorization.RelationCanView)
	if err != nil {
		return domain.TemplateRunLog{}, err
	}
	log, err := service.TemplateRunLogMetadata.GetTemplateRunLog(ctx, command.TenantID, command.RunID, command.Name)
	if err != nil {
		return domain.TemplateRunLog{}, fmt.Errorf("get template run log metadata: %w", err)
	}
	return deriveTemplateRunLogState(log, run.Status), nil
}

// deriveTemplateRunLogState reports a live log of a finished run as lost. Only
// the workflow moves a row out of live, or EndRun for a run whose workflow is
// gone, so a run canceled mid-command, or whose final record never landed,
// leaves its row live forever; the run's status is what says nobody will
// finish it, and which of the two it was: a canceled run was cut off, while a
// completed or failed run ran its commands to the end and reached the record,
// which then failed. A run whose workflow was terminated in Temporal keeps
// its status, so its rows read live until an operator ends it. It also fills
// in the command line, which the row stores only as the command.
func deriveTemplateRunLogState(log domain.TemplateRunLog, status domain.TemplateRunStatus) domain.TemplateRunLog {
	log.CommandLine = log.Command.CommandLine()
	if log.State != domain.TemplateRunLogLive || !status.Terminal() {
		return log
	}
	log.State = domain.TemplateRunLogLost
	if status == domain.TemplateRunCanceled {
		log.LostReason = domain.LogLostRunTerminated
	} else {
		log.LostReason = domain.LogLostRecordFailed
	}
	return log
}

// ListTemplateRunLogs returns persisted log metadata after checking that the run belongs to the tenant.
func (service *Service) ListTemplateRunLogs(ctx context.Context, command ListTemplateRunLogsCommand) ([]domain.TemplateRunLog, error) {
	if err := validateRunID(command.RunID); err != nil {
		return nil, err
	}

	run, err := service.authorizedTemplateRun(ctx, command.TenantID, command.RunID, authorization.RelationCanView)
	if err != nil {
		return nil, err
	}

	logs, err := service.TemplateRunLogMetadata.ListTemplateRunLogs(ctx, command.TenantID, command.RunID)
	if err != nil {
		return nil, fmt.Errorf("list template run logs: %w", err)
	}
	if logs == nil {
		return []domain.TemplateRunLog{}, nil
	}
	for i := range logs {
		logs[i] = deriveTemplateRunLogState(logs[i], run.Status)
	}

	return logs, nil
}

// Validators check path IDs first and return on the first, since a client
// can't fix those from a form. Body fields are then checked together and
// joined, so one response reports everything wrong with the body.
func validateCreateStackCommand(command CreateStackCommand) error {
	var problems []error
	nameBlank := strings.TrimSpace(command.Name) == ""
	if nameBlank {
		problems = append(problems, fieldError(ErrInvalidCommand, IssueRequired, "name is required", "name"))
	}
	switch {
	case strings.TrimSpace(command.Slug) != "" && !stackSlug.MatchString(strings.TrimSpace(command.Slug)):
		problems = append(problems, fieldError(ErrInvalidCommand, IssueInvalidFormat,
			"slug may contain only lowercase letters, digits and hyphens", "slug"))
	// A slug derived from a blank name is already reported as the name.
	case strings.TrimSpace(command.Slug) == "" && !nameBlank && slugFromName(command.Name) == "":
		problems = append(problems, fieldError(ErrInvalidCommand, IssueInvalidFormat,
			"slug can't be derived from this name; give one", "slug"))
	}
	return errors.Join(append(problems, stackTagProblems(command.Tags)...)...)
}

// validateCreateCredentialCommand checks required IDs, scope, variable name, and value before encryption.
func validateCreateCredentialCommand(command CreateCredentialCommand) error {
	if err := validateCredentialOwner(command.Scope, command.StackID, command.StackTemplateID); err != nil {
		return err
	}
	var problems []error
	switch name := strings.TrimSpace(command.Name); {
	case !validCredentialName(name):
		problems = append(problems, fieldError(ErrCredentialNameInvalid, IssueInvalidFormat,
			"name must be an environment variable name: letters, digits and underscores, not starting with a digit", "name"))
	case reservedCredentialName(name):
		problems = append(problems, fieldError(ErrCredentialNameInvalid, IssueInvalid,
			name+" is reserved: a credential can't turn on Terraform's log, add arguments to the commands openplan runs (TF_CLI_ARGS_init excepted) or replace a variable openplan sets itself", "name"))
	}
	if command.Value == "" {
		problems = append(problems, fieldError(ErrInvalidCommand, IssueRequired, "value is required", "value"))
	}
	return errors.Join(problems...)
}

// validateCredentialOwner checks a credential command names a known scope and
// the id of that scope's owner.
func validateCredentialOwner(scope domain.CredentialScope, stackID domain.StackID, stackTemplateID domain.StackTemplateID) error {
	switch {
	case scope == domain.CredentialScopeStack && stackID == "":
		return fmt.Errorf("%w: stack id is required", ErrInvalidCommand)
	case scope == domain.CredentialScopeStackTemplate && stackTemplateID == "":
		return fmt.Errorf("%w: stack template id is required", ErrInvalidCommand)
	case scope != domain.CredentialScopeStack && scope != domain.CredentialScopeStackTemplate:
		return fmt.Errorf("%w: credential scope is invalid", ErrInvalidCommand)
	}
	return nil
}

func validateGetStackCommand(command GetStackCommand) error {
	if command.StackID == "" {
		return fmt.Errorf("%w: stack id is required", ErrInvalidCommand)
	}
	return nil
}

func validateListStacksCommand(command ListStacksCommand) error {
	var problems []error
	if err := command.Page.Validate(); err != nil {
		problems = append(problems, err)
	}
	if utf8.RuneCountInString(command.Query) > maxSearchQueryLength {
		problems = append(problems, parameterError(ErrInvalidCommand, IssueTooLong,
			fmt.Sprintf("q must be at most %d characters", maxSearchQueryLength), "q"))
	}
	return errors.Join(problems...)
}

func validateAddTemplateToStackCommand(command AddTemplateToStackCommand) error {
	switch {
	case command.StackID == "":
		return fmt.Errorf("%w: stack id is required", ErrInvalidCommand)
	case command.TemplateRevisionID == "":
		return fieldError(ErrInvalidCommand, IssueRequired, "template_revision_id is required", "template_revision_id")
	default:
		return nil
	}
}

func validateStartTemplateRunCommand(command StartTemplateRunCommand) error {
	switch {
	case command.StackTemplateID == "":
		return fmt.Errorf("%w: stack template id is required", ErrInvalidCommand)
	// Whether auto_approve fits depends on the operation, so an unsupported
	// operation is the only problem worth reporting.
	case !command.Operation.Valid():
		return fieldError(ErrInvalidCommand, IssueUnsupported, "operation must be plan, apply or destroy", "operation")
	case command.AutoApprove && command.Operation != domain.OperationApply:
		return fieldError(ErrInvalidCommand, IssueApplyOnly, "only an apply run can be auto-approved", "auto_approve")
	default:
		return nil
	}
}

func validateUpdateStackTemplateConfigCommand(command UpdateStackTemplateConfigCommand) error {
	switch {
	case command.StackTemplateID == "":
		return fmt.Errorf("%w: stack template id is required", ErrInvalidCommand)
	case len(command.ConfigJSON) == 0:
		return fieldError(ErrInvalidCommand, IssueRequired, "config is required", "config")
	default:
		return nil
	}
}

func validateChangeStackTemplateRevisionCommand(command ChangeStackTemplateRevisionCommand) error {
	switch {
	case command.StackTemplateID == "":
		return fmt.Errorf("%w: stack template id is required", ErrInvalidCommand)
	case command.TargetTemplateRevisionID == "":
		return fieldError(ErrInvalidCommand, IssueRequired, "target_template_revision_id is required", "target_template_revision_id")
	default:
		return nil
	}
}

func validateRegisterTemplateCommand(command RegisterTemplateCommand) error {
	var problems []error
	for _, component := range []struct{ field, value string }{
		{"repo_owner", command.RepoOwner},
		{"repo_name", command.RepoName},
	} {
		switch {
		case strings.TrimSpace(component.value) == "":
			problems = append(problems, fieldError(ErrInvalidCommand, IssueRequired, component.field+" is required", component.field))
		case !domain.ValidGitHubName(strings.TrimSpace(component.value)):
			problems = append(problems, fieldError(ErrInvalidCommand, IssueInvalidFormat,
				component.field+" may contain only letters, digits, hyphens, underscores and dots, and can't be . or ..", component.field))
		}
	}
	if strings.TrimSpace(command.SourceRef) == "" {
		problems = append(problems, fieldError(ErrInvalidCommand, IssueRequired, "source_ref is required", "source_ref"))
	}
	if _, err := domain.CleanTemplateRootPath(command.RootPath); err != nil {
		problems = append(problems, fieldError(ErrInvalidCommand, IssueInvalidFormat,
			"root_path must be a relative path inside the repository, of at most 4096 bytes", "root_path"))
	}
	return errors.Join(problems...)
}

// validateTemplateID checks the id every command on one template names.
func validateTemplateID(templateID domain.TemplateID) error {
	if templateID == "" {
		return fmt.Errorf("%w: template id is required", ErrInvalidCommand)
	}
	return nil
}

func validateGetTemplateRevisionVariablesCommand(command GetTemplateRevisionVariablesCommand) error {
	if command.TemplateRevisionID == "" {
		return fmt.Errorf("%w: template revision id is required", ErrInvalidCommand)
	}
	return nil
}

// validateRunID checks the id every command on one run names.
func validateRunID(runID domain.TemplateRunID) error {
	if runID == "" {
		return fmt.Errorf("%w: run id is required", ErrInvalidCommand)
	}
	return nil
}

func validateListTemplateRunsCommand(command ListTemplateRunsCommand) error {
	if command.StackTemplateID == "" {
		return fmt.Errorf("%w: stack template id is required", ErrInvalidCommand)
	}
	return command.Page.Validate()
}

func validateGetTemplateRunLogCommand(command GetTemplateRunLogCommand) error {
	if err := validateRunID(command.RunID); err != nil {
		return err
	}
	// Only the name's shape is checked: which logs a run has is the
	// workflow's business, and an unknown name is simply not found. A name of
	// the wrong shape is not found either: it names a log that can't exist.
	if !domain.ValidLogName(command.Name) {
		return fmt.Errorf("%w: log name is unsupported", ErrNotFound)
	}
	return nil
}

// validateTemplateConfig reports every variable that is wrong, not just the
// first, so a form can mark all of them at once. The order is stable: each
// sent value's problem (unknown, sensitive, null, invalid) by name, then
// missing required ones in declared order.
func validateTemplateConfig(raw json.RawMessage, variables []domain.TemplateVariable) (json.RawMessage, error) {
	raw = domain.ConfigOrEmpty(raw)

	var config map[string]json.RawMessage
	if err := json.Unmarshal(raw, &config); err != nil || config == nil {
		return nil, fieldError(ErrStackTemplateConfigInvalid, IssueNotObject, "config must be a JSON object", "config")
	}
	// Decoded again for the checks that read values rather than type them,
	// keeping numbers as written so one past float64's range still decodes.
	var values map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	_ = decoder.Decode(&values) // raw has just decoded as an object
	// Refused alone, before any value is type-checked: that is the cost it bounds.
	if countValues(values) > maxConfigValues {
		return nil, fieldError(ErrStackTemplateConfigInvalid, IssueTooLong,
			fmt.Sprintf("config can hold at most %d values, counting every element of its lists and maps", maxConfigValues), "config")
	}

	known := make(map[string]domain.TemplateVariable, len(variables))
	for _, variable := range variables {
		known[variable.Name] = variable
	}

	var problems []error
	for _, name := range slices.Sorted(maps.Keys(config)) {
		variable, ok := known[name]
		switch {
		case !ok:
			problems = append(problems, fieldError(ErrStackTemplateConfigInvalid, IssueUnknown,
				name+" is not a variable of this template", "config", name))
		// Config is stored in the clear and returned to everyone who can view
		// the stack, so it never holds a sensitive value, not even a null. The
		// value comes from an Environment secret, which is encrypted,
		// write-only and blanked in run logs.
		case variable.Sensitive:
			problems = append(problems, fieldError(ErrStackTemplateConfigInvalid, IssueSensitive,
				name+" is sensitive: set it as the secret TF_VAR_"+name+" in Environment", "config", name))
		case string(config[name]) == "null":
			// A required variable's null is reported below, as missing.
			if !variable.Required {
				problems = append(problems, fieldError(ErrStackTemplateConfigInvalid, IssueNull,
					name+" must not be null; leave it out to use its default", "config", name))
			}
		// jsonb can't store a NUL, so the store would refuse the whole config
		// as a server error rather than say which value holds one.
		case domain.HoldsNUL(values[name]):
			problems = append(problems, fieldError(ErrStackTemplateConfigInvalid, IssueInvalid,
				name+" can't hold a NUL character", "config", name))
		default:
			if err := checkVariableValue(variable, config[name]); err != nil {
				problems = append(problems, fieldError(ErrStackTemplateConfigInvalid, IssueInvalid, err.Error(), "config", name))
			}
		}
	}
	for _, variable := range variables {
		// A sensitive variable can't come through config, so its absence here
		// says nothing; tofu names it at plan if no secret sets it.
		if variable.Required && !variable.Sensitive {
			value, ok := config[variable.Name]
			if !ok || string(value) == "null" {
				problems = append(problems, fieldError(ErrStackTemplateConfigInvalid, IssueRequired,
					variable.Name+" is required", "config", variable.Name))
			}
		}
	}
	if len(problems) > 0 {
		return nil, errors.Join(problems...)
	}

	normalized, err := json.Marshal(config)
	if err != nil {
		return nil, fmt.Errorf("marshal stack template config: %w", err)
	}
	return normalized, nil
}

// carryForwardConfig keeps the values of variables the target revision still
// declares. It reads desired config only: the install-time config used to be a
// fallback here, but desired_config_json cannot be empty on a persisted row, so
// that branch was unreachable and only made it look as though install-time
// config were a second source of desired state.
func carryForwardConfig(desiredConfigJSON json.RawMessage, variables []domain.TemplateVariable) (json.RawMessage, error) {
	raw := domain.ConfigOrEmpty(desiredConfigJSON)

	// The stored config was validated on its way in, so one that won't parse
	// is a corrupt row: a server fault, not something the caller sent.
	var current map[string]json.RawMessage
	if err := json.Unmarshal(raw, &current); err != nil {
		return nil, fmt.Errorf("stored config is not a JSON object: %w", err)
	}
	if current == nil {
		current = map[string]json.RawMessage{}
	}

	carried := make(map[string]json.RawMessage)
	for _, variable := range variables {
		// A variable the target revision made sensitive loses its old
		// plaintext value: config may not hold it, and keeping it would leave
		// the secret readable.
		if variable.Sensitive {
			continue
		}
		value, ok := current[variable.Name]
		if ok {
			carried[variable.Name] = value
		}
	}

	normalized, err := json.Marshal(carried)
	if err != nil {
		return nil, fmt.Errorf("marshal carried stack template config: %w", err)
	}
	return normalized, nil
}

func stackTemplateKey(value string, stackTemplateID domain.StackTemplateID) string {
	return cmp.Or(strings.TrimSpace(value), string(stackTemplateID))
}

func workspaceName(stackSlug string, stackTemplateID domain.StackTemplateID) string {
	normalizedSlug := cmp.Or(slugify(stackSlug, '_'), "stack")

	id := string(stackTemplateID)
	shortID := id
	if len(shortID) > 8 {
		shortID = shortID[len(shortID)-8:]
	}

	const prefix = "meg_"
	const separator = "_"
	const maxLength = 90
	maxSlugLength := max(maxLength-len(prefix)-len(separator)-len(shortID), 1)
	if len(normalizedSlug) > maxSlugLength {
		normalizedSlug = cmp.Or(strings.Trim(normalizedSlug[:maxSlugLength], "_"), "stack")
	}
	return prefix + normalizedSlug + separator + shortID
}

// SlugIsDerived reports whether a stack's slug is the one its name gives,
// which is what a stack created without a slug carries. A slug typed to the
// same value counts as derived too: it adds nothing the name doesn't say, so
// a screen can leave it out.
func SlugIsDerived(name, slug string) bool {
	return slug == slugFromName(name)
}

func slugFromName(name string) string { return slugify(name, '-') }

// slugify lowercases value to [a-z0-9] runs joined by separator, collapsing
// every run of other characters into one separator and trimming it from the
// ends.
func slugify(value string, separator byte) string {
	var builder strings.Builder
	lastSeparator := false
	for _, r := range strings.ToLower(strings.TrimSpace(value)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			builder.WriteRune(r)
			lastSeparator = false
		default:
			if !lastSeparator && builder.Len() > 0 {
				builder.WriteByte(separator)
				lastSeparator = true
			}
		}
	}
	return strings.Trim(builder.String(), string(separator))
}

var (
	stackSlug = regexp.MustCompile(`^[a-z0-9-]+$`)
	tagKey    = regexp.MustCompile(`^[A-Za-z0-9_./:-]+$`)
)

// stackTagProblems names each tag at fault by its key, in the order of the
// keys: a map has none, and the answer should be the same each time.
func stackTagProblems(tags map[string]string) []error {
	var problems []error
	for _, key := range slices.Sorted(maps.Keys(tags)) {
		switch trimmed := strings.TrimSpace(key); {
		case trimmed == "":
			problems = append(problems, fieldError(ErrInvalidCommand, IssueRequired, "a tag needs a key", "tags", key))
		case !tagKey.MatchString(trimmed):
			problems = append(problems, fieldError(ErrInvalidCommand, IssueInvalidFormat,
				"a key may contain only letters, digits and - _ . / :", "tags", key))
		}
		if strings.ContainsFunc(strings.TrimSpace(tags[key]), func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			problems = append(problems, fieldError(ErrInvalidCommand, IssueInvalidFormat,
				"a value can't hold a tab or another control character", "tags", key))
		}
	}
	return problems
}

func cloneStringMap(input map[string]string) map[string]string {
	if len(input) == 0 {
		return map[string]string{}
	}
	cloned := make(map[string]string, len(input))
	maps.Copy(cloned, input)
	return cloned
}

// validCredentialName accepts Terraform/provider-style environment variable names.
func validCredentialName(name string) bool {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 256 {
		return false
	}
	for index, char := range name {
		if (char >= 'A' && char <= 'Z') || (char >= 'a' && char <= 'z') || (index > 0 && char >= '0' && char <= '9') || char == '_' {
			continue
		}
		return false
	}
	return true
}

// openplanVariables are the variables openplan sets in a run's environment
// itself: the sandbox's base environment and the egress settings it forwards
// (sandbox.baseEnvironment), and the role, session and token file workload
// identity points the AWS SDKs at. TF_WORKSPACE is one too: openplan selects
// the run's workspace, and tofu refuses to select one while it is set.
var openplanVariables = append([]string{
	"PATH", "HOME", "TMPDIR", "TF_IN_AUTOMATION", "TF_WORKSPACE",
	workloadidentity.AWSRoleVariable, workloadidentity.AWSSessionNameVariable, workloadidentity.AWSTokenFileVariable,
}, runner.EgressVariables...)

// reservedCredentialName reports whether a credential named name would do
// more than supply a credential. Credentials go last in a run's environment,
// where they win, so these are refused: openplanVariables; TF_LOG and
// TF_LOG_*, whose debug log writes values redaction can't catch, such as STS
// tokens and request signatures; and TF_CLI_ARGS and TF_CLI_ARGS_<command>,
// which add arguments to the commands openplan runs. TF_CLI_ARGS_init stays
// allowed, as the way a stack passes its state backend's -backend-config
// (docs/workload-identity.md), and so does TF_VAR_*, the only way a sensitive
// variable gets its value.
func reservedCredentialName(name string) bool {
	switch {
	case name == "TF_LOG" || strings.HasPrefix(name, "TF_LOG_"):
		return true
	case name == "TF_CLI_ARGS_init":
		return false
	case name == "TF_CLI_ARGS" || strings.HasPrefix(name, "TF_CLI_ARGS_"):
		return true
	}
	return slices.Contains(openplanVariables, name)
}

type systemClock struct{}

func (systemClock) Now() time.Time {
	return time.Now().UTC()
}

// randomIDs mints every kind of id Service needs: each method is
// domain.RandomID with its kind's prefix, one per single-method interface.
type randomIDs struct{}

func (randomIDs) NewTemplateRunID() domain.TemplateRunID {
	return domain.RandomID[domain.TemplateRunID]("run")
}

func (randomIDs) NewTemplateID() domain.TemplateID {
	return domain.RandomID[domain.TemplateID]("template")
}

func (randomIDs) NewTemplateSyncID() domain.TemplateSyncID {
	return domain.RandomID[domain.TemplateSyncID]("template_sync")
}

func (randomIDs) NewStackID() domain.StackID {
	return domain.RandomID[domain.StackID]("stack")
}

func (randomIDs) NewStackTemplateID() domain.StackTemplateID {
	return domain.RandomID[domain.StackTemplateID]("stack_template")
}

func (randomIDs) NewCredentialID() domain.CredentialID {
	return domain.RandomID[domain.CredentialID]("credential")
}

func (randomIDs) NewAWSConnectionID() domain.AWSConnectionID {
	return domain.RandomID[domain.AWSConnectionID]("aws_connection")
}
