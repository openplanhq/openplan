package app

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/vishu42/openplan/internal/authentication"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
)

func requirePrincipal(ctx context.Context) (authentication.Principal, error) {
	principal, ok := authentication.PrincipalFromContext(ctx)
	if !ok {
		return authentication.Principal{}, ErrUnauthenticated
	}
	return principal, nil
}

// requirePrincipalAndAuthorizer checks both preconditions of an authorization
// decision and returns the principal the caller will ask about. It decides
// nothing itself.
//
// The order is deliberate: authentication is checked before configuration, so
// an anonymous caller never learns the deployment is misconfigured. A nil
// authorizer is ErrUnavailable rather than ErrForbidden, because "I cannot
// tell" and "you may not" are different answers and only one of them is true.
//
//	authenticated, authorizer wired  → principal, nil
//	no principal, or empty Subject   → ErrUnauthenticated       (even if unwired)
//	authenticated, authorizer nil    → error (never a decision)
func requirePrincipalAndAuthorizer(ctx context.Context, auth *authorization.Authorization) (authentication.Principal, error) {
	principal, err := requirePrincipal(ctx)
	if err != nil {
		return authentication.Principal{}, err
	}
	if auth == nil {
		return authentication.Principal{}, fmt.Errorf("authorization not configured")
	}
	return principal, nil
}

// authorizeObject answers "may the request's principal do relation to object?"
// for an object everyone may know exists: the platform and the template
// catalog. A stack goes through authorizeStack, which doesn't say that it's
// there.
//
// The relation is always a capability (can_create_stack), never a tier. Which
// tier satisfies a capability is the model's business, so re-tiering one is a
// model deploy that never touches this package.
//
//	platform editor, the platform, RelationCanCreateStack  → nil
//	platform viewer, the platform, RelationCanCreateStack  → ErrForbidden
//	stack viewer, the catalog, RelationCanView             → nil
//	OpenFGA unreachable                                    → error (never a decision)
func authorizeObject(ctx context.Context, auth *authorization.Authorization, object authorization.Object, relation authorization.Relation) error {
	allowed, err := checkObject(ctx, auth, object, relation)
	if err != nil {
		return err
	}
	if !allowed {
		return ErrForbidden
	}
	return nil
}

// checkObject is authorizeObject for callers that branch on the answer rather
// than refusing, which is the administrator list bypass below.
func checkObject(ctx context.Context, auth *authorization.Authorization, object authorization.Object, relation authorization.Relation) (bool, error) {
	principal, err := requirePrincipalAndAuthorizer(ctx, auth)
	if err != nil {
		return false, err
	}
	return auth.Can(ctx, principal.Subject, relation, object)
}

// catalogOf is the object that holds the tenant's templates: what reading and
// changing them is asked of. The tenant is the catalog's id, so a role on
// another tenant's stack opens nothing here.
func catalogOf(tenantID domain.TenantID) (authorization.Object, error) {
	catalog, err := authorization.CatalogOf(string(tenantID))
	if err != nil {
		return authorization.Object{}, fmt.Errorf("template catalog: %w", err)
	}
	return catalog, nil
}

// authorizeTemplateRead answers "may the request's principal read the tenant's
// templates?": anyone who holds a role, on the platform or on one of its
// stacks (#968). Being signed in is not enough, since an identity provider such
// as GitHub lets anyone sign in. Nothing about the target is looked up, so a
// refusal says nothing about what exists.
func (service *Service) authorizeTemplateRead(ctx context.Context, tenantID domain.TenantID) error {
	catalog, err := catalogOf(tenantID)
	if err != nil {
		return err
	}
	return authorizeObject(ctx, service.Authorization, catalog, authorization.RelationCanView)
}

// authorizeStack answers "may the request's principal do relation to this
// stack?" for reads and writes alike. A caller who can't view the stack is told
// it isn't there, so a refused write never confirms that a stack the caller
// can't see exists; only a caller who can see it learns they may not act.
//
// Both questions go in one BatchCheck rather than two round trips. Asking
// can_view alone when it is the relation keeps reads at one check.
//
// A platform administrator is not special-cased here. The model derives it:
// can_manage_access includes "admin from parent", so the same Check
// that answers for an owner answers for an administrator.
//
//	stack owned by alice, principal alice, RelationCanOperate  → nil
//	stack owned by alice, principal bob, RelationCanOperate    → ErrNotFound
//	bob is a viewer of it, RelationCanOperate                  → ErrForbidden
//	principal holds platform admin, any linked stack           → nil (from the model)
//	stackID = "bad:id"                                         → ErrNotFound
//	OpenFGA unreachable                                        → error (never a decision)
func authorizeStack(ctx context.Context, auth *authorization.Authorization, stackID domain.StackID, relation authorization.Relation) error {
	if _, err := requirePrincipalAndAuthorizer(ctx, auth); err != nil {
		return err
	}
	object, err := authorization.ObjectFromID(authorization.TypeStack, string(stackID))
	if errors.Is(err, authorization.ErrInvalidInput) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	relations := []authorization.Relation{authorization.RelationCanView}
	if relation != authorization.RelationCanView {
		relations = append(relations, relation)
	}
	allowed, err := batchCheckObject(ctx, auth, object, relations)
	if err != nil {
		return err
	}
	if !allowed[0] {
		return ErrNotFound
	}
	if !allowed[len(allowed)-1] {
		return ErrForbidden
	}
	return nil
}

// stacksList names the stacks list's cursors.
const stacksList = "stacks"

// listAccessibleStacksPage is one page of the stacks the caller can view.
// It stops walking the table once the page is full, plus one stack to prove
// a next page exists, so a request costs the BatchChecks its page needs
// rather than one per 50 stacks in the tenant.
func listAccessibleStacksPage(ctx context.Context, auth *authorization.Authorization, repository StackRepository, tenantID domain.TenantID, page PageRequest, words []string) (Page[ListedStack], error) {
	after, err := DecodeCursor[StackPageCursor](stacksList, page.Cursor)
	if err != nil {
		return Page[ListedStack]{}, err
	}
	stacks, err := accessibleStacks(ctx, auth, repository, tenantID, after, words, page.Limit+1)
	if err != nil {
		return Page[ListedStack]{}, err
	}
	return PageFrom(stacks, page.Limit, stacksList, ListedStack.Position), nil
}

// stackBatch is how many stacks are checked at once, whatever the page size, to
// keep each BatchCheck a sane size.
const stackBatch = 50

// stackReader is the request's principal, and whether they administer the
// platform. Unlike authorizeStack, the lists of stacks don't leave that to the
// model: one Check replaces a BatchCheck fan-out over every stack in the tenant,
// all of which the model would answer true anyway.
func stackReader(ctx context.Context, auth *authorization.Authorization) (authentication.Principal, bool, error) {
	principal, err := requirePrincipalAndAuthorizer(ctx, auth)
	if err != nil {
		return authentication.Principal{}, false, err
	}
	administrator, err := checkObject(ctx, auth, authorization.Platform, authorization.RelationAdmin)
	return principal, administrator, err
}

// everyAccessibleStack returns all the tenant's stacks the caller can view. It
// reads them in one query rather than a page at a time: what orders the pages
// can change between two of them, and a stack that moved up would be missed.
func everyAccessibleStack(ctx context.Context, auth *authorization.Authorization, repository StackRepository, tenantID domain.TenantID) ([]domain.Stack, error) {
	principal, administrator, err := stackReader(ctx, auth)
	if err != nil {
		return nil, err
	}
	stacks, err := repository.ListStacks(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	var accessible []domain.Stack
	for batch := range slices.Chunk(stacks, stackBatch) {
		allowed, err := checkStacks(ctx, auth, principal.Subject, administrator, batch, []authorization.Relation{authorization.RelationCanView})
		if err != nil {
			return nil, err
		}
		for i, visible := range allowed {
			if visible {
				accessible = append(accessible, batch[i])
			}
		}
	}
	return accessible, nil
}

// accessibleStacks walks the tenant's stacks in the list's order from after,
// keeping those the caller can view, until it holds want of them or the list
// ends. words, when there are any, narrow the walk to the stacks that have them.
//
// The order moves while the walk goes on: a stack that stops running goes from
// the first part of the list to the head of the second, where the walk can meet
// it again. It is kept once.
//
//nolint:gocognit // Authorization logic; split it only as a reviewed refactor.
func accessibleStacks(
	ctx context.Context,
	auth *authorization.Authorization,
	repository StackRepository,
	tenantID domain.TenantID,
	after *StackPageCursor,
	words []string,
	want int,
) ([]ListedStack, error) {
	principal, administrator, err := stackReader(ctx, auth)
	if err != nil {
		return nil, err
	}
	if administrator {
		return repository.ListStacksPage(ctx, tenantID, after, want, words)
	}
	cursor := after
	var accessible []ListedStack
	listed := map[domain.StackID]bool{}
	for {
		candidates, err := repository.ListStacksPage(ctx, tenantID, cursor, stackBatch, words)
		if err != nil {
			return nil, fmt.Errorf("list stack candidates: %w", err)
		}
		if len(candidates) == 0 {
			return accessible, nil
		}
		if len(candidates) > stackBatch {
			return nil, fmt.Errorf("stack candidate page exceeds limit")
		}
		if cursor != nil && !cursor.Before(candidates[0].Position()) {
			return nil, fmt.Errorf("stack candidate page did not advance")
		}
		for i := 1; i < len(candidates); i++ {
			if !candidates[i-1].Position().Before(candidates[i].Position()) {
				return nil, fmt.Errorf("stack candidate page is not strictly ordered")
			}
		}

		stacks := make([]domain.Stack, 0, len(candidates))
		for _, candidate := range candidates {
			stacks = append(stacks, candidate.Stack)
		}
		allowed, err := checkStacks(ctx, auth, principal.Subject, false, stacks, []authorization.Relation{authorization.RelationCanView})
		if err != nil {
			return nil, err
		}
		for i, visible := range allowed {
			if visible && !listed[candidates[i].ID] {
				listed[candidates[i].ID] = true
				accessible = append(accessible, candidates[i])
			}
		}
		// Stopping mid-batch is safe: the next page resumes after the last
		// stack returned, so the unreturned candidates are read again.
		if len(accessible) >= want {
			return accessible[:want], nil
		}
		if len(candidates) < stackBatch {
			return accessible, nil
		}
		last := candidates[len(candidates)-1].Position()
		cursor = &last
	}
}

// authorizeStackTemplate loads a stack template and authorizes relation on the
// stack that owns it. A template that doesn't exist is ErrNotFound, the same
// answer as one the caller can't view, so the two can't be told apart.
func (service *Service) authorizeStackTemplate(ctx context.Context, tenantID domain.TenantID, stackTemplateID domain.StackTemplateID, relation authorization.Relation) (domain.StackTemplate, error) {
	// Fails an unauthenticated or unconfigured request before the repository
	// read; authorizeStack below re-derives the principal for the Check.
	if _, err := requirePrincipalAndAuthorizer(ctx, service.Authorization); err != nil {
		return domain.StackTemplate{}, err
	}
	stackTemplate, err := service.StackTemplates.GetStackTemplate(ctx, tenantID, stackTemplateID)
	if err != nil {
		return domain.StackTemplate{}, err
	}
	if err := authorizeOwningStack(ctx, service.Authorization, stackTemplate, relation); err != nil {
		return domain.StackTemplate{}, err
	}
	return stackTemplate, nil
}

// authorizeOwningStack authorizes relation on the stack a loaded stack template
// belongs to. A stored stack ID that isn't valid is corrupt data rather than a
// refusal, so it doesn't get authorizeStack's ErrNotFound.
func authorizeOwningStack(ctx context.Context, auth *authorization.Authorization, stackTemplate domain.StackTemplate, relation authorization.Relation) error {
	if _, err := authorization.ObjectFromID(authorization.TypeStack, string(stackTemplate.StackID)); errors.Is(err, authorization.ErrInvalidInput) {
		return fmt.Errorf("stack template has invalid owning stack ID")
	} else if err != nil {
		return err
	}
	return authorizeStack(ctx, auth, stackTemplate.StackID, relation)
}

// writeAttempt names a write for the event its refusal records.
type writeAttempt struct {
	Operation domain.AuditOperation
	TenantID  domain.TenantID
	TargetID  string // empty for a create, which has no target yet
}

// The guard*Write functions are how every write starts: who's asking, and may
// they, with a refusal recorded whatever the client is told. Each returns what
// it had to load so the write doesn't read it again. Reads don't use them,
// because reads write no audit event. A body is validated after the guard, so a
// caller with no access can't avoid the record by sending a bad one.

func (service *Service) guardObjectWrite(ctx context.Context, attempt writeAttempt, object authorization.Object, relation authorization.Relation) (authentication.Principal, error) {
	principal, err := requirePrincipalAndAuthorizer(ctx, service.Authorization)
	if err != nil {
		return authentication.Principal{}, err
	}
	if err := authorizeObject(ctx, service.Authorization, object, relation); err != nil {
		service.auditRefusal(ctx, principal, attempt, "", err)
		return authentication.Principal{}, err
	}
	return principal, nil
}

// guardCatalogWrite guards every change to a template of the attempt's tenant.
func (service *Service) guardCatalogWrite(ctx context.Context, attempt writeAttempt) (authentication.Principal, error) {
	catalog, err := catalogOf(attempt.TenantID)
	if err != nil {
		return authentication.Principal{}, err
	}
	return service.guardObjectWrite(ctx, attempt, catalog, authorization.RelationCanManage)
}

func (service *Service) guardStackWrite(ctx context.Context, attempt writeAttempt, stackID domain.StackID, relation authorization.Relation) (authentication.Principal, domain.Stack, error) {
	principal, err := requirePrincipalAndAuthorizer(ctx, service.Authorization)
	if err != nil {
		return authentication.Principal{}, domain.Stack{}, err
	}
	stack, err := service.authorizeTenantStack(ctx, attempt.TenantID, stackID, relation)
	if err != nil {
		service.auditRefusal(ctx, principal, attempt, stackID, err)
		return authentication.Principal{}, domain.Stack{}, err
	}
	return principal, stack, nil
}

// authorizeTenantStack authorizes relation on a stack the caller named by ID.
// OpenFGA's tuples carry no tenant, and a platform role reaches every stack
// through the parent link, so the stack is first looked up in the request's
// tenant: one that isn't there is ErrNotFound before any check is made. The
// order matters: checking first would answer ErrForbidden for another
// tenant's stack the caller can view, telling them it exists (#741).
func (service *Service) authorizeTenantStack(ctx context.Context, tenantID domain.TenantID, stackID domain.StackID, relation authorization.Relation) (domain.Stack, error) {
	if _, err := requirePrincipalAndAuthorizer(ctx, service.Authorization); err != nil {
		return domain.Stack{}, err
	}
	stack, err := service.Stacks.GetStack(ctx, tenantID, stackID)
	if err != nil {
		return domain.Stack{}, err
	}
	if err := authorizeStack(ctx, service.Authorization, stackID, relation); err != nil {
		return domain.Stack{}, err
	}
	return stack, nil
}

func (service *Service) guardStackTemplateWrite(ctx context.Context, attempt writeAttempt, stackTemplateID domain.StackTemplateID, relation authorization.Relation) (authentication.Principal, domain.StackTemplate, error) {
	principal, err := requirePrincipalAndAuthorizer(ctx, service.Authorization)
	if err != nil {
		return authentication.Principal{}, domain.StackTemplate{}, err
	}
	stackTemplate, err := service.guardLoadedStackTemplate(ctx, principal, attempt, stackTemplateID, relation)
	if err != nil {
		return authentication.Principal{}, domain.StackTemplate{}, err
	}
	return principal, stackTemplate, nil
}

func (service *Service) guardRunWrite(ctx context.Context, attempt writeAttempt, runID domain.TemplateRunID, relation authorization.Relation) (authentication.Principal, domain.TemplateRun, domain.StackTemplate, error) {
	principal, err := requirePrincipalAndAuthorizer(ctx, service.Authorization)
	if err != nil {
		return authentication.Principal{}, domain.TemplateRun{}, domain.StackTemplate{}, err
	}
	run, err := service.TemplateRuns.GetTemplateRun(ctx, attempt.TenantID, runID)
	if err != nil {
		service.auditRefusal(ctx, principal, attempt, "", err)
		return authentication.Principal{}, domain.TemplateRun{}, domain.StackTemplate{}, err
	}
	stackTemplate, err := service.guardLoadedStackTemplate(ctx, principal, attempt, run.StackTemplateID, relation)
	if err != nil {
		return authentication.Principal{}, domain.TemplateRun{}, domain.StackTemplate{}, err
	}
	return principal, run, stackTemplate, nil
}

// guardLoadedStackTemplate loads the row first so a refusal can name its stack.
// The event isn't shown to the caller, so naming a stack they can't see is safe.
func (service *Service) guardLoadedStackTemplate(ctx context.Context, principal authentication.Principal, attempt writeAttempt, stackTemplateID domain.StackTemplateID, relation authorization.Relation) (domain.StackTemplate, error) {
	stackTemplate, err := service.StackTemplates.GetStackTemplate(ctx, attempt.TenantID, stackTemplateID)
	if err != nil {
		service.auditRefusal(ctx, principal, attempt, "", err)
		return domain.StackTemplate{}, err
	}
	if err := authorizeOwningStack(ctx, service.Authorization, stackTemplate, relation); err != nil {
		service.auditRefusal(ctx, principal, attempt, stackTemplate.StackID, err)
		return domain.StackTemplate{}, err
	}
	return stackTemplate, nil
}

// auditRefusal records err if it's a permission decision. Any other error is an
// outage or corrupt data, which says nothing about the caller, so recording it
// as a failed attempt would accuse someone who did nothing wrong.
func (service *Service) auditRefusal(ctx context.Context, principal authentication.Principal, attempt writeAttempt, stackID domain.StackID, err error) {
	var reason domain.AuditReason
	switch {
	case errors.Is(err, ErrForbidden):
		reason = domain.AuditReasonForbidden
	case errors.Is(err, ErrNotFound):
		reason = domain.AuditReasonNotFound
	default:
		return
	}
	service.auditError(ctx, domain.SecurityAuditEvent{
		ActorSubject: principal.Subject,
		Action:       domain.AuditActionFailedAccessAttempt,
		TenantID:     attempt.TenantID,
		StackID:      stackID,
		Outcome:      domain.AuditOutcomeFailure,
		Operation:    attempt.Operation,
		Reason:       reason,
		TargetID:     attempt.TargetID,
	})
}

// PlatformCapabilities is the global half of what GET /v1/me projects. The
// field names keep the wire contract the web client already reads; what
// changed is where the answers come from.
type PlatformCapabilities struct {
	CanCreateStack          bool
	CanManageTemplates      bool
	CanReadTemplates        bool
	CanManagePlatformAccess bool
}

// platformCapabilityRelations and catalogCapabilityRelations are the order each
// BatchCheck is built in, and ResolvePlatformCapabilities decodes their
// results. They are positional and must agree, so they are kept adjacent
// rather than written out separately at the point of use.
var (
	platformCapabilityRelations = []authorization.Relation{
		authorization.RelationCanCreateStack,
		authorization.RelationCanManagePlatformAccess,
	}
	catalogCapabilityRelations = []authorization.Relation{
		authorization.RelationCanManage,
		authorization.RelationCanView,
	}
)

// ResolvePlatformCapabilities answers every global question: the global half of
// GET /v1/me. An unauthenticated caller or a missing authorizer is an error, as
// for every check. A principal that holds nothing is not: /v1/me is reachable
// before any tuple exists, so all-false is a legitimate answer rather than a
// failure.
func (service *Service) ResolvePlatformCapabilities(ctx context.Context, tenantID domain.TenantID) (PlatformCapabilities, error) {
	platform, err := batchCheckObject(ctx, service.Authorization, authorization.Platform, platformCapabilityRelations)
	if err != nil {
		return PlatformCapabilities{}, err
	}
	catalog, err := catalogOf(tenantID)
	if err != nil {
		return PlatformCapabilities{}, err
	}
	templates, err := batchCheckObject(ctx, service.Authorization, catalog, catalogCapabilityRelations)
	if err != nil {
		return PlatformCapabilities{}, err
	}
	return PlatformCapabilities{
		CanCreateStack:          platform[0],
		CanManagePlatformAccess: platform[1],
		CanManageTemplates:      templates[0],
		CanReadTemplates:        templates[1],
	}, nil
}

type StackCapabilities struct {
	CanView         bool
	CanOperate      bool
	CanApprove      bool
	CanManageAccess bool
}

// stackCapabilityRelations and stackCapabilitiesFrom are the request order and
// the result decoding for a stack BatchCheck. Both resolvers below share them,
// so a reordering cannot reach one caller and miss the other -- which, while
// each resolver spelled the order out for itself, would have silently returned
// the wrong permissions rather than failing.
var stackCapabilityRelations = []authorization.Relation{
	authorization.RelationCanView,
	authorization.RelationCanOperate,
	authorization.RelationCanApprove,
	authorization.RelationCanManageAccess,
}

func stackCapabilitiesFrom(results []bool) StackCapabilities {
	return StackCapabilities{
		CanView:         results[0],
		CanOperate:      results[1],
		CanApprove:      results[2],
		CanManageAccess: results[3],
	}
}

// batchCheckObject asks every relation about one object in one round trip and
// returns the answers in request order. A response of the wrong length fails
// the call: the callers decode it positionally, so a short or long result would
// otherwise be read as the wrong permission rather than as a failure.
func batchCheckObject(
	ctx context.Context,
	auth *authorization.Authorization,
	object authorization.Object,
	relations []authorization.Relation,
) ([]bool, error) {
	principal, err := requirePrincipalAndAuthorizer(ctx, auth)
	if err != nil {
		return nil, err
	}
	checks := make([]authorization.Check, len(relations))
	for i, relation := range relations {
		checks[i] = authorization.Check{Relation: relation, Object: object}
	}
	return canAll(ctx, auth, principal.Subject, checks)
}

// canAll is auth.CanAll with the answer's length checked. Every caller decodes
// the answers positionally, so a short or long result would otherwise be read
// as the wrong permission rather than as a failure.
func canAll(ctx context.Context, auth *authorization.Authorization, subject string, checks []authorization.Check) ([]bool, error) {
	results, err := auth.CanAll(ctx, subject, checks)
	if err != nil {
		return nil, err
	}
	if len(results) != len(checks) {
		return nil, fmt.Errorf("batch result count does not match checks")
	}
	return results, nil
}

// checkStacks asks every relation about every stack in one BatchCheck. The
// answers come one stack at a time, each stack's in relations order. An
// administrator holds every relation on every stack, so is answered without a
// BatchCheck: the callers' stacks come from walking the whole tenant, which
// would otherwise cost a check per relation per stack only for the model to
// say yes to each.
func checkStacks(
	ctx context.Context,
	auth *authorization.Authorization,
	subject string,
	administrator bool,
	stacks []domain.Stack,
	relations []authorization.Relation,
) ([]bool, error) {
	if administrator {
		allowed := make([]bool, len(stacks)*len(relations))
		for i := range allowed {
			allowed[i] = true
		}
		return allowed, nil
	}
	checks := make([]authorization.Check, 0, len(stacks)*len(relations))
	for _, stack := range stacks {
		object, err := authorization.ObjectFromID(authorization.TypeStack, string(stack.ID))
		if err != nil {
			return nil, err
		}
		for _, relation := range relations {
			checks = append(checks, authorization.Check{Relation: relation, Object: object})
		}
	}
	return canAll(ctx, auth, subject, checks)
}

func ResolveStackCapabilities(ctx context.Context, auth *authorization.Authorization, stackID domain.StackID) (StackCapabilities, error) {
	// Checked before the stack ID is parsed, so an anonymous caller still gets
	// ErrUnauthenticated rather than a complaint about the ID. batchCheckObject
	// repeats this; it is a pure read of the context.
	if _, err := requirePrincipalAndAuthorizer(ctx, auth); err != nil {
		return StackCapabilities{}, err
	}
	object, err := authorization.ObjectFromID(authorization.TypeStack, string(stackID))
	if err != nil {
		return StackCapabilities{}, err
	}
	results, err := batchCheckObject(ctx, auth, object, stackCapabilityRelations)
	if err != nil {
		return StackCapabilities{}, err
	}
	return stackCapabilitiesFrom(results), nil
}

func ResolveStacksCapabilities(ctx context.Context, auth *authorization.Authorization, stacks []domain.Stack) (map[domain.StackID]StackCapabilities, error) {
	if len(stacks) == 0 {
		return map[domain.StackID]StackCapabilities{}, nil
	}
	principal, err := requirePrincipalAndAuthorizer(ctx, auth)
	if err != nil {
		return nil, err
	}
	administrator, err := checkObject(ctx, auth, authorization.Platform, authorization.RelationAdmin)
	if err != nil {
		return nil, err
	}
	results, err := checkStacks(ctx, auth, principal.Subject, administrator, stacks, stackCapabilityRelations)
	if err != nil {
		return nil, err
	}
	// Each stack's answers are one contiguous run in stackCapabilityRelations
	// order, so each decodes with the function the single-stack resolver uses.
	caps := make(map[domain.StackID]StackCapabilities, len(stacks))
	for i, s := range stacks {
		base := i * len(stackCapabilityRelations)
		caps[s.ID] = stackCapabilitiesFrom(results[base : base+len(stackCapabilityRelations)])
	}
	return caps, nil
}

// authorizedTemplateRun is authorizeStackTemplate for a run: a missing run is
// ErrNotFound, and the run's stack template decides the rest.
func (service *Service) authorizedTemplateRun(ctx context.Context, tenantID domain.TenantID, runID domain.TemplateRunID, relation authorization.Relation) (domain.TemplateRun, error) {
	if _, err := requirePrincipalAndAuthorizer(ctx, service.Authorization); err != nil {
		return domain.TemplateRun{}, err
	}
	run, err := service.TemplateRuns.GetTemplateRun(ctx, tenantID, runID)
	if err != nil {
		return domain.TemplateRun{}, err
	}
	if _, err := service.authorizeStackTemplate(ctx, tenantID, run.StackTemplateID, relation); err != nil {
		return domain.TemplateRun{}, err
	}
	return run, nil
}
