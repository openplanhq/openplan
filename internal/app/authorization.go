package app

import (
	"context"
	"errors"
	"fmt"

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

// listAccessibleStacksPage is one page of the stacks the caller can view, with
// the reach it was read by, which ListStackSummaries decides each row's
// capabilities from rather than ask who the caller is twice. The store reads
// only the stacks the reach names, one more than the page holds to prove a
// next page exists (PageFrom), so a request costs two questions to OpenFGA
// and one to the store whatever the tenant holds.
func listAccessibleStacksPage(ctx context.Context, auth *authorization.Authorization, repository StackRepository, tenantID domain.TenantID, page PageRequest, words []string) (Page[ListedStack], stackReach, error) {
	after, err := DecodeCursor[StackPageCursor](stacksList, page.Cursor)
	if err != nil {
		return Page[ListedStack]{}, stackReach{}, err
	}
	reach, err := stackReader(ctx, auth)
	if err != nil {
		return Page[ListedStack]{}, stackReach{}, err
	}
	stacks, err := repository.ListStacksPage(ctx, tenantID, reach.visible(), after, page.Limit+1, words)
	if err != nil {
		return Page[ListedStack]{}, stackReach{}, err
	}
	return PageFrom(stacks, page.Limit, stacksList, ListedStack.Position), reach, nil
}

// stackReach is how far the request's principal reaches over the stacks, as
// the lists decide it: in one question for every stack rather than one per
// stack (#1070). A platform administrator reaches every stack with every
// capability, which one Check on the platform says; anyone else reaches the
// stacks ListObjects names for can_view, and what they may do on each is
// what it names for the other relations (capabilities).
//
// Unlike authorizeStack, the lists don't leave the administrator to the
// model: it reaches each stack through the platform, so ListObjects would
// find them all one by one only to say yes to each.
type stackReach struct {
	principal     authentication.Principal
	administrator bool
	// viewable is every stack the principal may view, by id, none when the
	// set is empty; nil for an administrator, who may view them all.
	viewable map[string]struct{}
}

// stackReader is the request's principal and how far they reach. A failure
// to find out is an error and never a reach: a list read with a short set
// would leave out stacks the person may see.
//
//	platform administrator         → every stack, no ListObjects
//	viewer of one and two of three → {one, two}
//	no role anywhere               → {} (an empty list, not a refusal)
//	OpenFGA cannot answer          → error (never a decision)
func stackReader(ctx context.Context, auth *authorization.Authorization) (stackReach, error) {
	principal, err := requirePrincipalAndAuthorizer(ctx, auth)
	if err != nil {
		return stackReach{}, err
	}
	administrator, err := checkObject(ctx, auth, authorization.Platform, authorization.RelationAdmin)
	if err != nil {
		return stackReach{}, err
	}
	if administrator {
		return stackReach{principal: principal, administrator: true}, nil
	}
	viewable, err := auth.ListObjects(ctx, principal.Subject, authorization.RelationCanView, authorization.TypeStack)
	if err != nil {
		return stackReach{}, err
	}
	return stackReach{principal: principal, viewable: viewable}, nil
}

// visible is the reach as the store's lists take it (StackRepository): nil
// for every stack, else the ids of those the principal may view, which may
// be none.
func (reach stackReach) visible() []domain.StackID {
	if reach.administrator {
		return nil
	}
	ids := make([]domain.StackID, 0, len(reach.viewable))
	for id := range reach.viewable {
		ids = append(ids, domain.StackID(id))
	}
	return ids
}

// everyAccessibleStack returns all the tenant's stacks the caller can view. It
// reads them in one query rather than a page at a time: what orders the pages
// can change between two of them, and a stack that moved up would be missed.
func everyAccessibleStack(ctx context.Context, auth *authorization.Authorization, repository StackRepository, tenantID domain.TenantID) ([]domain.Stack, error) {
	reach, err := stackReader(ctx, auth)
	if err != nil {
		return nil, err
	}
	return repository.ListStacks(ctx, tenantID, reach.visible())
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

// capabilities is what the reach's principal may do on each of the stacks:
// everything, for an administrator, else whether the set ListObjects names
// for each relation holds the stack. The can_view set is the one the list was
// read by; the others cost one question each, for every stack in the tenant,
// where a BatchCheck cost four per listed stack. Each stack's answers are
// built in stackCapabilityRelations order, so they decode with the function
// the single-stack resolver uses.
func (reach stackReach) capabilities(ctx context.Context, auth *authorization.Authorization, stacks []domain.StackID) (map[domain.StackID]StackCapabilities, error) {
	caps := make(map[domain.StackID]StackCapabilities, len(stacks))
	if len(stacks) == 0 {
		return caps, nil
	}
	if reach.administrator {
		for _, stack := range stacks {
			caps[stack] = StackCapabilities{CanView: true, CanOperate: true, CanApprove: true, CanManageAccess: true}
		}
		return caps, nil
	}
	held := make([]map[string]struct{}, len(stackCapabilityRelations))
	for i, relation := range stackCapabilityRelations {
		if relation == authorization.RelationCanView {
			held[i] = reach.viewable
			continue
		}
		set, err := auth.ListObjects(ctx, reach.principal.Subject, relation, authorization.TypeStack)
		if err != nil {
			return nil, err
		}
		held[i] = set
	}
	for _, stack := range stacks {
		results := make([]bool, len(held))
		for i, set := range held {
			_, results[i] = set[string(stack)]
		}
		caps[stack] = stackCapabilitiesFrom(results)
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
