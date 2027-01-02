package app

import (
	"cmp"
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/vishu42/openplan/internal/domain"
)

// StackOverviewRepository reads the templates and runs of many stacks at once:
// every stack's for attention, and the ones on its page for the list of stacks.
type StackOverviewRepository interface {
	// ListTenantStackTemplates returns every installed template in the
	// tenant that is not destroyed.
	ListTenantStackTemplates(ctx context.Context, tenantID domain.TenantID) ([]domain.StackTemplate, error)
	// ListStackTemplatesOn is ListTenantStackTemplates for the stacks named.
	ListStackTemplatesOn(ctx context.Context, tenantID domain.TenantID, stackIDs []domain.StackID) ([]domain.StackTemplate, error)
	// ListTemplateRunsByStatus returns the tenant's runs in one status, most
	// recent first.
	ListTemplateRunsByStatus(ctx context.Context, tenantID domain.TenantID, status domain.TemplateRunStatus) ([]domain.TemplateRun, error)
	// ListLatestTemplateRuns returns each stack template's newest run in the
	// tenant, one per template that has run at all.
	ListLatestTemplateRuns(ctx context.Context, tenantID domain.TenantID) ([]domain.TemplateRun, error)
	// ListLatestTemplateRunsOn is ListLatestTemplateRuns for the stacks named.
	ListLatestTemplateRunsOn(ctx context.Context, tenantID domain.TenantID, stackIDs []domain.StackID) ([]domain.TemplateRun, error)
	// ListLatestFailedDestroys returns each named stack template's newest
	// destroy that failed, one per template that has one. Not its newest
	// destroy: a template whose destroy failed can be destroyed again (#576),
	// and while that destroy is in flight, or once it is discarded, the
	// failure is still the one before it.
	ListLatestFailedDestroys(ctx context.Context, tenantID domain.TenantID, stackTemplateIDs []domain.StackTemplateID) ([]domain.TemplateRun, error)
}

// AttentionKind is why an installed template needs a person.
type AttentionKind string

const (
	// AttentionWaitingApproval is a plan with changes waiting for someone to
	// approve or discard it.
	AttentionWaitingApproval AttentionKind = "waiting_approval"
	// AttentionDestroyFailed is a destroy that stopped before it finished, so
	// some of the template's resources may still exist.
	AttentionDestroyFailed AttentionKind = "destroy_failed"
	// AttentionRunFailed is a plan or apply that failed and is still the
	// template's latest run. Any newer run, whatever its outcome, clears it.
	// A failed destroy is AttentionDestroyFailed instead.
	AttentionRunFailed AttentionKind = "run_failed"
)

// AttentionItem is one installed template that needs a person.
type AttentionItem struct {
	Kind          AttentionKind
	Stack         domain.Stack
	StackTemplate StackTemplateView
	// Run is the plan waiting for approval, the destroy that failed, or the
	// plan or apply that failed. Nil for a failed template with no destroy run
	// on record.
	Run *domain.TemplateRun
	// At is when the item began to need a person: when the plan finished, or
	// when the destroy, plan or apply stopped. Zero when that is not known.
	At time.Time
	// SharesName says another install in the stack goes by the same name, as
	// two installs of one template do, so a reader tells this one apart by
	// its key, as the stack's own pages do (issue #859).
	SharesName bool
}

// ListAttentionCommand asks for everything that needs a person across the
// stacks the caller can view.
type ListAttentionCommand struct {
	TenantID domain.TenantID
}

// StackSummary is a stack as the stacks index lists it.
type StackSummary struct {
	Stack domain.Stack
	// AppliedTemplateCount counts the stack's installed templates that are
	// applied (domain.StackTemplate.Applied).
	AppliedTemplateCount int
	Activity             domain.StackActivity
	// Capabilities is what the caller may do on the stack.
	Capabilities StackCapabilities
}

// ListAttention returns the plans waiting for approval, the failed destroys
// and the failed plans and applies on every stack the caller can view: waiting
// plans first, newest first, then every failure, newest first. Viewing is
// enough; approving is checked where it happens.
func (service *Service) ListAttention(ctx context.Context, command ListAttentionCommand) ([]AttentionItem, error) {
	stacks, templates, err := service.visibleStackTemplates(ctx, command.TenantID)
	if err != nil {
		return nil, fmt.Errorf("list attention: %w", err)
	}
	items := []AttentionItem{}
	if len(templates) == 0 {
		return items, nil
	}

	waiting, err := service.StackOverview.ListTemplateRunsByStatus(ctx, command.TenantID, domain.TemplateRunWaitingApproval)
	if err != nil {
		return nil, fmt.Errorf("list attention: list waiting runs: %w", err)
	}
	items = append(items, waitingItems(stacks, templates, waiting)...)

	failed, err := service.failedDestroyItems(ctx, command.TenantID, stacks, templates)
	if err != nil {
		return nil, fmt.Errorf("list attention: %w", err)
	}
	items = append(items, failed...)

	latest, err := service.StackOverview.ListLatestTemplateRuns(ctx, command.TenantID)
	if err != nil {
		return nil, fmt.Errorf("list attention: list latest runs: %w", err)
	}
	items = append(items, runFailedItems(stacks, templates, latest)...)

	views := make([]*StackTemplateView, len(items))
	var runs []*domain.TemplateRun
	for i := range items {
		views[i] = &items[i].StackTemplate
		if items[i].Run != nil {
			runs = append(runs, items[i].Run)
		}
	}
	// The other installs in the items' stacks are labelled in the same
	// lookup, to tell which names are shared.
	itemStacks := map[domain.StackID]bool{}
	for i := range items {
		itemStacks[items[i].StackTemplate.StackID] = true
	}
	installs := []StackTemplateView{}
	for _, stackTemplate := range templates {
		if itemStacks[stackTemplate.StackID] {
			installs = append(installs, StackTemplateView{StackTemplate: stackTemplate})
		}
	}
	if err := service.labelStackTemplates(ctx, command.TenantID, append(views, pointers(installs)...)...); err != nil {
		return nil, fmt.Errorf("list attention: %w", err)
	}
	markSharedNames(items, installs)
	if len(runs) > 0 {
		if err := service.labelRunActors(ctx, runs...); err != nil {
			return nil, fmt.Errorf("list attention: %w", err)
		}
	}

	sort.SliceStable(items, func(i, j int) bool {
		iWaiting, jWaiting := items[i].Kind == AttentionWaitingApproval, items[j].Kind == AttentionWaitingApproval
		if iWaiting != jWaiting {
			return iWaiting
		}
		if !items[i].At.Equal(items[j].At) {
			return items[i].At.After(items[j].At)
		}
		return items[i].StackTemplate.ID < items[j].StackTemplate.ID
	})
	return items, nil
}

// markSharedNames sets SharesName on each item whose install goes by the same
// name as another of installs, its stack's. The name is the one the web app
// labels an install by: its revision's, or its workspace's when the revision
// has none.
func markSharedNames(items []AttentionItem, installs []StackTemplateView) {
	type stackName struct {
		stackID domain.StackID
		name    string
	}
	name := func(view StackTemplateView) stackName {
		return stackName{view.StackID, cmp.Or(view.DisplayName, view.WorkspaceName)}
	}
	counts := map[stackName]int{}
	for _, install := range installs {
		counts[name(install)]++
	}
	for i := range items {
		items[i].SharesName = counts[name(items[i].StackTemplate)] > 1
	}
}

// waitingItems turns the tenant's waiting-approval runs into attention items,
// skipping any run whose stack template is not among the visible ones.
func waitingItems(
	stacks map[domain.StackID]domain.Stack,
	templates map[domain.StackTemplateID]domain.StackTemplate,
	runs []domain.TemplateRun,
) []AttentionItem {
	items := []AttentionItem{}
	for i := range runs {
		run := runs[i]
		stackTemplate, ok := templates[run.StackTemplateID]
		if !ok {
			continue
		}
		// The installed template records when the plan was parked, which is when the
		// person started waiting; the run's own creation is earlier.
		at := run.CreatedAt
		if stackTemplate.PendingPlanRunID == run.ID && !stackTemplate.PendingPlanAt.IsZero() {
			at = stackTemplate.PendingPlanAt
		}
		items = append(items, AttentionItem{
			Kind:          AttentionWaitingApproval,
			Stack:         stacks[stackTemplate.StackID],
			StackTemplate: StackTemplateView{StackTemplate: stackTemplate},
			Run:           &run,
			At:            at,
		})
	}
	return items
}

// runFailedItems turns each visible template's latest run into an item when
// that run is a failed plan or apply. A failed destroy is left out: the
// template's failed lifecycle already lists it as destroy_failed.
func runFailedItems(
	stacks map[domain.StackID]domain.Stack,
	templates map[domain.StackTemplateID]domain.StackTemplate,
	latest []domain.TemplateRun,
) []AttentionItem {
	items := []AttentionItem{}
	for i := range latest {
		run := latest[i]
		if run.Status != domain.TemplateRunFailed || run.Operation == domain.OperationDestroy {
			continue
		}
		stackTemplate, ok := templates[run.StackTemplateID]
		if !ok {
			continue
		}
		// A failed run always has a completion time (migration 0056).
		items = append(items, AttentionItem{
			Kind:          AttentionRunFailed,
			Stack:         stacks[stackTemplate.StackID],
			StackTemplate: StackTemplateView{StackTemplate: stackTemplate},
			Run:           &run,
			At:            run.CompletedAt,
		})
	}
	return items
}

// failedDestroyItems returns one item per visible template whose destroy
// failed, each carrying that template's most recent failed destroy when it
// has one. The destroys are read in one go for every failed template.
func (service *Service) failedDestroyItems(
	ctx context.Context,
	tenantID domain.TenantID,
	stacks map[domain.StackID]domain.Stack,
	templates map[domain.StackTemplateID]domain.StackTemplate,
) ([]AttentionItem, error) {
	items := []AttentionItem{}
	var failed []domain.StackTemplateID
	for _, stackTemplate := range templates {
		if stackTemplate.Lifecycle == domain.StackTemplateFailed {
			failed = append(failed, stackTemplate.ID)
		}
	}
	if len(failed) == 0 {
		return items, nil
	}
	destroys, err := service.StackOverview.ListLatestFailedDestroys(ctx, tenantID, failed)
	if err != nil {
		return nil, fmt.Errorf("list failed destroys: %w", err)
	}
	destroyOf := make(map[domain.StackTemplateID]*domain.TemplateRun, len(destroys))
	for i := range destroys {
		destroyOf[destroys[i].StackTemplateID] = &destroys[i]
	}
	for _, id := range failed {
		item := AttentionItem{
			Kind:          AttentionDestroyFailed,
			Stack:         stacks[templates[id].StackID],
			StackTemplate: StackTemplateView{StackTemplate: templates[id]},
		}
		if destroy := destroyOf[id]; destroy != nil {
			item.Run = destroy
			// A failed run always has a completion time (migration 0056).
			item.At = destroy.CompletedAt
		}
		items = append(items, item)
	}
	return items, nil
}

// ListStackSummaries lists the page of stacks ListStacks lists, each with what
// its row says about it and what the caller may do on it.
func (service *Service) ListStackSummaries(ctx context.Context, command ListStacksCommand) (Page[StackSummary], error) {
	stacks, reach, err := service.listStacks(ctx, command)
	if err != nil {
		return Page[StackSummary]{}, err
	}
	page := Page[StackSummary]{Items: make([]StackSummary, 0, len(stacks.Items)), NextCursor: stacks.NextCursor}
	if len(stacks.Items) == 0 {
		return page, nil
	}

	ids := make([]domain.StackID, 0, len(stacks.Items))
	for _, stack := range stacks.Items {
		ids = append(ids, stack.ID)
	}
	templates, err := service.StackOverview.ListStackTemplatesOn(ctx, command.TenantID, ids)
	if err != nil {
		return Page[StackSummary]{}, fmt.Errorf("list stacks: list templates: %w", err)
	}
	runs, err := service.StackOverview.ListLatestTemplateRunsOn(ctx, command.TenantID, ids)
	if err != nil {
		return Page[StackSummary]{}, fmt.Errorf("list stacks: list latest runs: %w", err)
	}
	latest := make(map[domain.StackTemplateID]*domain.TemplateRun, len(runs))
	for i := range runs {
		latest[runs[i].StackTemplateID] = &runs[i]
	}
	applied := make(map[domain.StackID]int, len(ids))
	for _, stackTemplate := range templates {
		if stackTemplate.Applied(latest[stackTemplate.ID]) {
			applied[stackTemplate.StackID]++
		}
	}
	caps, err := reach.capabilities(ctx, service.Authorization, ids)
	if err != nil {
		return Page[StackSummary]{}, fmt.Errorf("list stacks: resolve capabilities: %w", err)
	}
	for _, stack := range stacks.Items {
		page.Items = append(page.Items, StackSummary{
			Stack: stack.Stack, AppliedTemplateCount: applied[stack.ID], Activity: stack.Activity, Capabilities: caps[stack.ID],
		})
	}
	return page, nil
}

// visibleStackTemplates returns the stacks the caller can view, by ID, and
// the installed templates on them, by ID.
func (service *Service) visibleStackTemplates(ctx context.Context, tenantID domain.TenantID) (map[domain.StackID]domain.Stack, map[domain.StackTemplateID]domain.StackTemplate, error) {
	stacks, err := everyAccessibleStack(ctx, service.Authorization, service.Stacks, tenantID)
	if err != nil {
		return nil, nil, fmt.Errorf("list stacks: %w", err)
	}
	visible := make(map[domain.StackID]domain.Stack, len(stacks))
	for _, stack := range stacks {
		visible[stack.ID] = stack
	}
	templates := map[domain.StackTemplateID]domain.StackTemplate{}
	if len(visible) == 0 {
		return visible, templates, nil
	}

	all, err := service.StackOverview.ListTenantStackTemplates(ctx, tenantID)
	if err != nil {
		return nil, nil, fmt.Errorf("list templates: %w", err)
	}
	for _, stackTemplate := range all {
		if _, ok := visible[stackTemplate.StackID]; ok {
			templates[stackTemplate.ID] = stackTemplate
		}
	}
	return visible, templates, nil
}
