package app_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/openfga/openfga/pkg/storage"
	"github.com/openfga/openfga/pkg/storage/memory"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/app/apptest"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
)

// Every read starts with a guard as well. Reads record no audit event, so
// what they owe is in the answer: the lowest role that may read gets it, one
// rung below is refused, and someone who can't see the stack is told it isn't
// there, the same answer as for one that doesn't exist. As in
// authorization_test.go, the refused caller holds the stack role and the
// platform role one rung short at once, so loosening either by a rung goes
// red.

// The callers. reader holds the row's lowest role, stranger holds nothing,
// and ada administers the platform, which reaches every stack.
const (
	reader   = "rita"
	stranger = "sam"
	admin    = "ada"
)

// none is a rung below the lowest role there is: no role at all.
var none authorization.Relation

type read func(context.Context, *app.Service) error

// stackReads is every read of something a stack owns, which a stack role or
// a platform role reaches.
var stackReads = []struct {
	name string
	// stackRole and platformRole are the lowest roles that may read; either
	// alone is enough.
	stackRole, platformRole authorization.Relation
	// stackShort and platformShort are the roles a rung below them.
	stackShort, platformShort authorization.Relation
	// refusal is what the caller a rung short is told: ErrForbidden when
	// they can still view the stack, ErrNotFound when a rung short of view
	// is no role, so they can't.
	refusal error
	read    read
	// missing is the same read of a target that doesn't exist.
	missing read
}{
	{
		// A read, but it returns the values of credentials that are not
		// sensitive, so it takes the same permission as changing them.
		name: "list stack credentials takes credential management", stackRole: authorization.RelationOwner, platformRole: authorization.RelationAdmin,
		stackShort: authorization.RelationApprover, platformShort: authorization.RelationEditor, refusal: app.ErrForbidden,
		read:    listCredentials(domain.CredentialScopeStack, apptest.StackID, ""),
		missing: listCredentials(domain.CredentialScopeStack, "stack-missing", ""),
	},
	{
		// The template's stack decides.
		name: "list stack template credentials takes credential management", stackRole: authorization.RelationOwner, platformRole: authorization.RelationAdmin,
		stackShort: authorization.RelationApprover, platformShort: authorization.RelationEditor, refusal: app.ErrForbidden,
		read:    listCredentials(domain.CredentialScopeStackTemplate, "", apptest.StackTemplateID),
		missing: listCredentials(domain.CredentialScopeStackTemplate, "", "st-missing"),
	},
	{
		name: "get stack takes view", stackRole: authorization.RelationViewer, platformRole: authorization.RelationViewer,
		stackShort: none, platformShort: none, refusal: app.ErrNotFound,
		read:    getStack(apptest.StackID),
		missing: getStack("stack-missing"),
	},
	{
		// The search is a directory of everyone who has signed in, so a
		// viewer, who can grant nothing, has no use for it.
		name: "search people for a stack takes operate", stackRole: authorization.RelationOperator, platformRole: authorization.RelationAdmin,
		stackShort: authorization.RelationViewer, platformShort: authorization.RelationEditor, refusal: app.ErrForbidden,
		read:    searchUsers(apptest.StackID, "pat"),
		missing: searchUsers("stack-missing", "pat"),
	},
	{
		// The grants carry each person's email.
		name: "list stack grants takes access management", stackRole: authorization.RelationOwner, platformRole: authorization.RelationAdmin,
		stackShort: authorization.RelationApprover, platformShort: authorization.RelationEditor, refusal: app.ErrForbidden,
		read:    listStackGrants(apptest.StackID),
		missing: listStackGrants("stack-missing"),
	},
	{
		name: "get run takes view", stackRole: authorization.RelationViewer, platformRole: authorization.RelationViewer,
		stackShort: none, platformShort: none, refusal: app.ErrNotFound,
		read:    getRun(apptest.RunID),
		missing: getRun("run-missing"),
	},
	{
		name: "list runs takes view", stackRole: authorization.RelationViewer, platformRole: authorization.RelationViewer,
		stackShort: none, platformShort: none, refusal: app.ErrNotFound,
		read:    listRuns(apptest.StackTemplateID),
		missing: listRuns("st-missing"),
	},
	{
		name: "get run by number takes view", stackRole: authorization.RelationViewer, platformRole: authorization.RelationViewer,
		stackShort: none, platformShort: none, refusal: app.ErrNotFound,
		read:    getRunByNumber(apptest.RunNumber),
		missing: getRunByNumber(apptest.RunNumber + 1),
	},
	{
		// The changes name every resource the plan touches, with its values.
		name: "list a run's planned changes takes view", stackRole: authorization.RelationViewer, platformRole: authorization.RelationViewer,
		stackShort: none, platformShort: none, refusal: app.ErrNotFound,
		read:    listChanges(apptest.RunID),
		missing: listChanges("run-missing"),
	},
	{
		// A log is the command's output, redacted, which can still say a
		// great deal about the infrastructure.
		name: "read run log takes view", stackRole: authorization.RelationViewer, platformRole: authorization.RelationViewer,
		stackShort: none, platformShort: none, refusal: app.ErrNotFound,
		read:    readLog(apptest.RunID, "plan-1"),
		missing: readLog(apptest.RunID, "plan-9"),
	},
	{
		name: "read run log metadata takes view", stackRole: authorization.RelationViewer, platformRole: authorization.RelationViewer,
		stackShort: none, platformShort: none, refusal: app.ErrNotFound,
		read:    readLogMetadata(apptest.RunID, "plan-1"),
		missing: readLogMetadata(apptest.RunID, "plan-9"),
	},
	{
		name: "list run logs takes view", stackRole: authorization.RelationViewer, platformRole: authorization.RelationViewer,
		stackShort: none, platformShort: none, refusal: app.ErrNotFound,
		read:    listLogs(apptest.RunID),
		missing: listLogs("run-missing"),
	},
}

// templateReads is every read of the template catalog. Any role opens it, on
// the platform or on any stack of the tenant (#968).
var templateReads = []struct {
	name string
	read read
	// elsewhere is the same read of a target that doesn't exist; for the
	// list, of a tenant with nothing in it.
	elsewhere read
}{
	{name: "list templates", read: listTemplates(apptest.Tenant), elsewhere: listTemplates("tenant-empty")},
	{name: "get template", read: getTemplate(apptest.TemplateID), elsewhere: getTemplate("tpl-missing")},
	{name: "list a template's revisions", read: listRevisions(apptest.TemplateID), elsewhere: listRevisions("tpl-missing")},
	{name: "get revision variables", read: getVariables(apptest.RevisionID), elsewhere: getVariables("rev-missing")},
}

// platformReads is every read that takes a platform role. Stack roles don't
// reach the platform, so the refused caller also owns the stack.
var platformReads = []struct {
	name                        string
	platformRole, platformShort authorization.Relation
	read                        read
	// elsewhere is the same read of a target that doesn't exist; for a list
	// or a search, of a tenant with nothing in it, or for no one there is.
	elsewhere read
}{
	{
		// The grants carry each person's email.
		name: "list platform grants takes platform administration", platformRole: authorization.RelationAdmin, platformShort: authorization.RelationEditor,
		read:      listPlatformGrants(apptest.Tenant),
		elsewhere: listPlatformGrants("tenant-empty"),
	},
	{
		name: "search people for the platform takes platform administration", platformRole: authorization.RelationAdmin, platformShort: authorization.RelationEditor,
		read:      searchUsers("", "pat"),
		elsewhere: searchUsers("", "nobody"),
	},
}

func listCredentials(scope domain.CredentialScope, stackID domain.StackID, stackTemplateID domain.StackTemplateID) read {
	return func(ctx context.Context, s *app.Service) error {
		_, err := s.ListCredentials(ctx, app.ListCredentialsCommand{TenantID: apptest.Tenant, Scope: scope, StackID: stackID, StackTemplateID: stackTemplateID})
		return err
	}
}

func getStack(id domain.StackID) read {
	return func(ctx context.Context, s *app.Service) error {
		_, err := s.GetStack(ctx, app.GetStackCommand{TenantID: apptest.Tenant, StackID: id})
		return err
	}
}

func searchUsers(stackID domain.StackID, query string) read {
	return func(ctx context.Context, s *app.Service) error {
		_, err := s.SearchUsers(ctx, app.SearchUsersCommand{TenantID: apptest.Tenant, StackID: stackID, Query: query, Page: firstPage})
		return err
	}
}

func listStackGrants(id domain.StackID) read {
	return func(ctx context.Context, s *app.Service) error {
		_, err := s.ListStackGrants(ctx, app.ListStackGrantsCommand{TenantID: apptest.Tenant, StackID: id})
		return err
	}
}

func getRun(id domain.TemplateRunID) read {
	return func(ctx context.Context, s *app.Service) error {
		_, err := s.GetTemplateRun(ctx, app.GetTemplateRunCommand{TenantID: apptest.Tenant, RunID: id})
		return err
	}
}

func listRuns(id domain.StackTemplateID) read {
	return func(ctx context.Context, s *app.Service) error {
		_, err := s.ListTemplateRuns(ctx, app.ListTemplateRunsCommand{TenantID: apptest.Tenant, StackTemplateID: id, Page: firstPage})
		return err
	}
}

func getRunByNumber(number int) read {
	return func(ctx context.Context, s *app.Service) error {
		_, err := s.GetTemplateRunByNumber(ctx, app.GetTemplateRunByNumberCommand{TenantID: apptest.Tenant, StackTemplateID: apptest.StackTemplateID, RunNumber: number})
		return err
	}
}

func listChanges(runID domain.TemplateRunID) read {
	return func(ctx context.Context, s *app.Service) error {
		_, err := s.ListTemplateRunResourceChanges(ctx, app.ListTemplateRunResourceChangesCommand{TenantID: apptest.Tenant, RunID: runID, Page: firstPage})
		return err
	}
}

func readLog(runID domain.TemplateRunID, name string) read {
	return func(ctx context.Context, s *app.Service) error {
		_, err := s.GetTemplateRunLog(ctx, app.GetTemplateRunLogCommand{TenantID: apptest.Tenant, RunID: runID, Name: name})
		return err
	}
}

func readLogMetadata(runID domain.TemplateRunID, name string) read {
	return func(ctx context.Context, s *app.Service) error {
		_, err := s.GetTemplateRunLogMetadata(ctx, app.GetTemplateRunLogCommand{TenantID: apptest.Tenant, RunID: runID, Name: name})
		return err
	}
}

func listLogs(runID domain.TemplateRunID) read {
	return func(ctx context.Context, s *app.Service) error {
		_, err := s.ListTemplateRunLogs(ctx, app.ListTemplateRunLogsCommand{TenantID: apptest.Tenant, RunID: runID})
		return err
	}
}

func listTemplates(tenantID domain.TenantID) read {
	return func(ctx context.Context, s *app.Service) error {
		_, err := s.ListTemplates(ctx, app.ListTemplatesCommand{TenantID: tenantID, Page: firstPage})
		return err
	}
}

func getTemplate(id domain.TemplateID) read {
	return func(ctx context.Context, s *app.Service) error {
		_, err := s.GetTemplate(ctx, app.GetTemplateCommand{TenantID: apptest.Tenant, TemplateID: id})
		return err
	}
}

func listRevisions(id domain.TemplateID) read {
	return func(ctx context.Context, s *app.Service) error {
		_, err := s.ListTemplateRevisionsForTemplate(ctx, app.ListTemplateRevisionsForTemplateCommand{TenantID: apptest.Tenant, TemplateID: id, Page: firstPage})
		return err
	}
}

func getVariables(id domain.TemplateRevisionID) read {
	return func(ctx context.Context, s *app.Service) error {
		_, err := s.GetTemplateRevisionVariables(ctx, app.GetTemplateRevisionVariablesCommand{TenantID: apptest.Tenant, TemplateRevisionID: id})
		return err
	}
}

func listPlatformGrants(tenantID domain.TenantID) read {
	return func(ctx context.Context, s *app.Service) error {
		_, err := s.ListPlatformGrants(ctx, app.ListPlatformGrantsCommand{TenantID: tenantID})
		return err
	}
}

var firstPage = app.PageRequest{Limit: app.DefaultPageLimit}

// givenEveryReadTarget is a world in which each read succeeds for someone
// allowed to make it: run #7 with its stored plan-1 log, a credential in each
// scope, and pat, who has signed in, to search for.
func givenEveryReadTarget(w *apptest.World) {
	w.GivenPlanWaitingApproval()
	w.GivenStackCredential(apptest.CredentialID, "AWS_REGION", "eu-west-1", false)
	w.GivenStackTemplateCredential("cred-template", "TOKEN", "t0k3n", true)
	w.Store.Logs = append(w.Store.Logs, plan1Log(apptest.RunID))
	w.Store.LogBodies["logs/run-7/plan-1"] = []byte("Plan: 1 to add.\n")
	w.SignedIn("pat", "Pat")
}

// plan1Log is runID's stored plan log.
func plan1Log(runID domain.TemplateRunID) domain.TemplateRunLog {
	return domain.TemplateRunLog{
		TenantID: apptest.Tenant, RunID: runID, Name: "plan-1", RunPhase: domain.RunPhasePlan, Seq: 1,
		Command: domain.TerraformCommandPlan, State: domain.TemplateRunLogComplete, ObjectKey: "logs/" + string(runID) + "/plan-1",
	}
}

// grantShort gives sub the roles a rung short; none grants nothing.
func grantShort(w *apptest.World, sub string, stackRole, platformRole authorization.Relation) {
	if stackRole != none {
		w.GrantStack(sub, stackRole)
	}
	if platformRole != none {
		w.GrantPlatform(sub, platformRole)
	}
}

func TestStackRead_LowestStackRoleMayRead(t *testing.T) {
	for _, tc := range stackReads {
		t.Run(tc.name, func(t *testing.T) {
			w := apptest.NewWorld(t)
			givenEveryReadTarget(w)
			w.GrantStack(reader, tc.stackRole)

			err := tc.read(apptest.As(reader), w.Service)

			require.NoError(t, err)
		})
	}
}

func TestStackRead_LowestPlatformRoleMayRead(t *testing.T) {
	for _, tc := range stackReads {
		t.Run(tc.name, func(t *testing.T) {
			w := apptest.NewWorld(t)
			givenEveryReadTarget(w)
			w.GrantPlatform(reader, tc.platformRole)

			err := tc.read(apptest.As(reader), w.Service)

			require.NoError(t, err)
		})
	}
}

func TestStackRead_RefusesARoleOneRungShort(t *testing.T) {
	for _, tc := range stackReads {
		t.Run(tc.name, func(t *testing.T) {
			w := apptest.NewWorld(t)
			givenEveryReadTarget(w)
			grantShort(w, refused, tc.stackShort, tc.platformShort)

			err := tc.read(apptest.As(refused), w.Service)

			require.ErrorIs(t, err, tc.refusal)
		})
	}
}

// A read must not confirm that a stack the caller can't see exists.
func TestStackRead_StrangerIsToldItIsNotThere(t *testing.T) {
	for _, tc := range stackReads {
		t.Run(tc.name, func(t *testing.T) {
			w := apptest.NewWorld(t)
			givenEveryReadTarget(w)

			err := tc.read(apptest.As(stranger), w.Service)

			require.ErrorIs(t, err, app.ErrNotFound)
		})
	}
}

// The stranger's answer above is the one a target that doesn't exist gets,
// even from someone who could read anything that did.
func TestStackRead_TargetThatDoesNotExistIsNotFound(t *testing.T) {
	for _, tc := range stackReads {
		t.Run(tc.name, func(t *testing.T) {
			w := apptest.NewWorld(t)
			givenEveryReadTarget(w)
			w.GrantPlatform(admin, authorization.RelationAdmin)

			err := tc.missing(apptest.As(admin), w.Service)

			require.ErrorIs(t, err, app.ErrNotFound)
		})
	}
}

func TestPlatformRead_LowestPlatformRoleMayRead(t *testing.T) {
	for _, tc := range platformReads {
		t.Run(tc.name, func(t *testing.T) {
			w := apptest.NewWorld(t)
			givenEveryReadTarget(w)
			w.GrantPlatform(reader, tc.platformRole)

			err := tc.read(apptest.As(reader), w.Service)

			require.NoError(t, err)
		})
	}
}

// Owning a stack is no platform role, so it adds nothing here.
func TestPlatformRead_RefusesARoleOneRungShort(t *testing.T) {
	for _, tc := range platformReads {
		t.Run(tc.name, func(t *testing.T) {
			w := apptest.NewWorld(t)
			givenEveryReadTarget(w)
			grantShort(w, refused, authorization.RelationOwner, tc.platformShort)

			err := tc.read(apptest.As(refused), w.Service)

			require.ErrorIs(t, err, app.ErrForbidden)
		})
	}
}

// The refusal is decided before anything is looked up, so it says nothing
// about what exists.
func TestPlatformRead_StrangerIsRefusedWhetherOrNotTheTargetExists(t *testing.T) {
	for _, tc := range platformReads {
		t.Run(tc.name, func(t *testing.T) {
			w := apptest.NewWorld(t)
			givenEveryReadTarget(w)

			there := tc.read(apptest.As(stranger), w.Service)
			notThere := tc.elsewhere(apptest.As(stranger), w.Service)

			require.ErrorIs(t, there, app.ErrForbidden)
			require.ErrorIs(t, notThere, app.ErrForbidden)
		})
	}
}

// tess holds only the roles a test gives her, and olga owns the fixture's
// stack beside her: someone else's role must never count as tess's.
const (
	tess = "tess"
	olga = "olga"
)

// @openspec backend/auth/visibility#a-role-on-one-stack
func TestTemplateRead_AnyStackRoleMayRead(t *testing.T) {
	for _, tc := range templateReads {
		for _, role := range []authorization.Relation{
			authorization.RelationViewer, authorization.RelationOperator, authorization.RelationApprover, authorization.RelationOwner,
		} {
			t.Run(tc.name+" as stack "+role.String(), func(t *testing.T) {
				w := apptest.NewWorld(t)
				givenEveryReadTarget(w)
				w.GrantStack(tess, role)

				err := tc.read(apptest.As(tess), w.Service)

				require.NoError(t, err)
			})
		}
	}
}

func TestTemplateRead_PlatformViewerMayRead(t *testing.T) {
	for _, tc := range templateReads {
		t.Run(tc.name, func(t *testing.T) {
			w := apptest.NewWorld(t)
			givenEveryReadTarget(w)
			w.GrantPlatform(tess, authorization.RelationViewer)

			err := tc.read(apptest.As(tess), w.Service)

			require.NoError(t, err)
		})
	}
}

// Anyone the identity provider lets in can sign in, so a session alone opens
// nothing, and the refusal says nothing about what exists.
// @openspec backend/auth/visibility#no-role
func TestTemplateRead_SomeoneWithNoRoleIsRefusedWhetherOrNotTheTargetExists(t *testing.T) {
	for _, tc := range templateReads {
		t.Run(tc.name, func(t *testing.T) {
			w := apptest.NewWorld(t)
			givenEveryReadTarget(w)
			w.GrantStack(olga, authorization.RelationOwner)

			there := tc.read(apptest.As(tess), w.Service)
			notThere := tc.elsewhere(apptest.As(tess), w.Service)

			require.ErrorIs(t, there, app.ErrForbidden)
			require.ErrorIs(t, notThere, app.ErrForbidden)
		})
	}
}

// @openspec backend/auth/visibility#their-last-role-goes
func TestTemplateRead_LosingTheLastStackRoleEndsIt(t *testing.T) {
	for _, tc := range templateReads {
		t.Run(tc.name, func(t *testing.T) {
			w := apptest.NewWorld(t)
			givenEveryReadTarget(w)
			w.GrantStack(olga, authorization.RelationOwner)
			w.GrantStack(tess, authorization.RelationOperator)
			require.NoError(t, tc.read(apptest.As(tess), w.Service))
			require.NoError(t, w.Service.RevokeStackRole(apptest.As(olga), app.RevokeStackRoleCommand{TenantID: apptest.Tenant, StackID: apptest.StackID, UserSub: tess}))

			err := tc.read(apptest.As(tess), w.Service)

			require.ErrorIs(t, err, app.ErrForbidden)
		})
	}
}

func TestTemplateRead_DeletingTheOnlyStackHeldEndsIt(t *testing.T) {
	w := apptest.NewWorld(t)
	givenEveryReadTarget(w)
	w.GivenStackIn(apptest.Tenant, "stack-2", "Billing", apptest.Now)
	w.GrantOn(olga, "stack-2", authorization.RelationOwner)
	w.GrantOn(tess, "stack-2", authorization.RelationOperator)
	require.NoError(t, listTemplates(apptest.Tenant)(apptest.As(tess), w.Service))
	require.NoError(t, w.Service.DeleteStack(apptest.As(olga), app.DeleteStackCommand{TenantID: apptest.Tenant, StackID: "stack-2"}))

	err := listTemplates(apptest.Tenant)(apptest.As(tess), w.Service)

	require.ErrorIs(t, err, app.ErrForbidden)
}

// @openspec backend/auth/visibility#one-of-two-roles-goes
func TestTemplateRead_LosingOneOfTwoStackRolesKeepsIt(t *testing.T) {
	w := apptest.NewWorld(t)
	givenEveryReadTarget(w)
	w.GivenStackIn(apptest.Tenant, "stack-2", "Billing", apptest.Now)
	w.GrantStack(olga, authorization.RelationOwner)
	w.GrantStack(tess, authorization.RelationOperator)
	w.GrantOn(tess, "stack-2", authorization.RelationViewer)
	require.NoError(t, w.Service.RevokeStackRole(apptest.As(olga), app.RevokeStackRoleCommand{TenantID: apptest.Tenant, StackID: apptest.StackID, UserSub: tess}))

	err := listTemplates(apptest.Tenant)(apptest.As(tess), w.Service)

	require.NoError(t, err)
}

// A tuple carries no tenant, so the role alone doesn't say whose stack it is
// on (#741).
func TestTemplateRead_RoleOnAnotherTenantsStackIsRefused(t *testing.T) {
	w := apptest.NewWorld(t)
	givenEveryReadTarget(w)
	w.GivenStackIn("tenant-2", "stack-9", "Ledger", apptest.Now)
	w.GrantOn(tess, "stack-9", authorization.RelationOwner)

	err := listTemplates(apptest.Tenant)(apptest.As(tess), w.Service)

	require.ErrorIs(t, err, app.ErrForbidden)
}

func TestTemplateRead_RoleOnAStackThatIsGoneIsRefused(t *testing.T) {
	w := apptest.NewWorld(t)
	givenEveryReadTarget(w)
	w.GrantOn(tess, "stack-gone", authorization.RelationOwner)

	err := listTemplates(apptest.Tenant)(apptest.As(tess), w.Service)

	require.ErrorIs(t, err, app.ErrForbidden)
}

// The roles that don't count are skipped, whichever comes first.
func TestTemplateRead_RoleHereCountsBesideOneInAnotherTenant(t *testing.T) {
	w := apptest.NewWorld(t)
	givenEveryReadTarget(w)
	w.GivenStackIn("tenant-2", "stack-9", "Ledger", apptest.Now)
	w.GrantOn(tess, "stack-9", authorization.RelationOwner)
	w.GrantStack(tess, authorization.RelationViewer)

	err := listTemplates(apptest.Tenant)(apptest.As(tess), w.Service)

	require.NoError(t, err)
}

// @openspec backend/auth/visibility#a-role-on-one-stack
func TestTemplateRead_CreatingAStackLetsItsPeopleRead(t *testing.T) {
	w := apptest.NewWorld(t)
	givenEveryReadTarget(w)
	w.GrantPlatform(olga, authorization.RelationEditor)
	stack, err := w.Service.CreateStack(apptest.As(olga), app.CreateStackCommand{TenantID: apptest.Tenant, Name: "Billing"})
	require.NoError(t, err)
	w.GrantOn(tess, stack.ID, authorization.RelationViewer)

	err = listTemplates(apptest.Tenant)(apptest.As(tess), w.Service)

	require.NoError(t, err)
}

// catalogUnreadable is an engine that can't read what is stored on a template
// catalog. It answers everything else, so a failure it causes is about
// templates.
type catalogUnreadable struct{ storage.OpenFGADatastore }

func (store catalogUnreadable) Read(ctx context.Context, storeID string, filter storage.ReadFilter, options storage.ReadOptions) (storage.TupleIterator, error) {
	if strings.HasPrefix(filter.Object, "catalog:") {
		return nil, errors.New("connection reset")
	}
	return store.OpenFGADatastore.Read(ctx, storeID, filter, options)
}

func (store catalogUnreadable) ReadUsersetTuples(ctx context.Context, storeID string, filter storage.ReadUsersetTuplesFilter, options storage.ReadUsersetTuplesOptions) (storage.TupleIterator, error) {
	if strings.HasPrefix(filter.Object, "catalog:") {
		return nil, errors.New("connection reset")
	}
	return store.OpenFGADatastore.ReadUsersetTuples(ctx, storeID, filter, options)
}

func givenCatalogUnreadable(t *testing.T, w *apptest.World) {
	t.Helper()
	auth, err := authorization.NewWithDatastore(t.Context(), catalogUnreadable{memory.New()}, "openplan")
	require.NoError(t, err)
	t.Cleanup(auth.Close)
	w.Service.Authorization = auth
}

// An outage says nothing about who the caller is, so it is never a refusal.
func TestTemplateRead_ACatalogThatCannotBeReadIsNotARefusal(t *testing.T) {
	w := apptest.NewWorld(t)
	givenEveryReadTarget(w)
	givenCatalogUnreadable(t, w)

	err := listTemplates(apptest.Tenant)(apptest.As(tess), w.Service)

	require.Error(t, err)
	require.NotErrorIs(t, err, app.ErrForbidden)
}

// Answering "no" instead would take the Templates link away during an outage.
func TestResolvePlatformCapabilities_ACatalogThatCannotBeReadIsAnError(t *testing.T) {
	w := apptest.NewWorld(t)
	givenCatalogUnreadable(t, w)

	_, err := w.Service.ResolvePlatformCapabilities(apptest.As(tess), apptest.Tenant)

	require.Error(t, err)
}

// everyRead is each read of the three tables, by name.
func everyRead() map[string]read {
	reads := map[string]read{}
	for _, tc := range stackReads {
		reads[tc.name] = tc.read
	}
	for _, tc := range templateReads {
		reads[tc.name] = tc.read
	}
	for _, tc := range platformReads {
		reads[tc.name] = tc.read
	}
	return reads
}

func TestRead_UnauthenticatedCallerIsRefused(t *testing.T) {
	for name, read := range everyRead() {
		t.Run(name, func(t *testing.T) {
			w := apptest.NewWorld(t)
			givenEveryReadTarget(w)

			err := read(context.Background(), w.Service)

			require.ErrorIs(t, err, app.ErrUnauthenticated)
		})
	}
}
