package app_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/app/apptest"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
)

// What each row of the stacks list says the caller may do is the model's
// answer for that stack, row by row. The roles are a ladder on stack-1
// (viewer < operator < approver < owner), each rung holding the one below,
// and everyone is a viewer of stack-2 besides, so a role on one stack shows
// only on its row; a platform role reaches both stacks alike.
func TestListStackSummaries_SaysWhatTheCallerMayDoOnEachStack(t *testing.T) {
	view := app.StackCapabilities{CanView: true}
	operate := app.StackCapabilities{CanView: true, CanOperate: true}
	approve := app.StackCapabilities{CanView: true, CanOperate: true, CanApprove: true}
	everything := app.StackCapabilities{CanView: true, CanOperate: true, CanApprove: true, CanManageAccess: true}
	onStack := func(relation authorization.Relation) func(*apptest.World) {
		return func(w *apptest.World) { w.GrantStack(reader, relation) }
	}
	onPlatform := func(relation authorization.Relation) func(*apptest.World) {
		return func(w *apptest.World) { w.GrantPlatform(reader, relation) }
	}
	cases := map[string]struct {
		given          func(*apptest.World)
		stack1, stack2 app.StackCapabilities
	}{
		"a viewer":          {onStack(authorization.RelationViewer), view, view},
		"an operator":       {onStack(authorization.RelationOperator), operate, view},
		"an approver":       {onStack(authorization.RelationApprover), approve, view},
		"an owner":          {onStack(authorization.RelationOwner), everything, view},
		"a platform viewer": {onPlatform(authorization.RelationViewer), view, view},
		"a platform editor": {onPlatform(authorization.RelationEditor), view, view},
		"a platform admin":  {onPlatform(authorization.RelationAdmin), everything, everything},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			w := apptest.NewWorld(t)
			w.GivenStack()
			w.GivenStackIn(apptest.Tenant, "stack-2", "Billing", apptest.Now.Add(-24*time.Hour))
			w.GrantOn(reader, "stack-2", authorization.RelationViewer)
			tc.given(w)

			page, err := w.Service.ListStackSummaries(apptest.As(reader), app.ListStacksCommand{TenantID: apptest.Tenant, Page: firstPage})

			require.NoError(t, err)
			capabilities := map[domain.StackID]app.StackCapabilities{}
			for _, summary := range page.Items {
				capabilities[summary.Stack.ID] = summary.Capabilities
			}
			assert.Equal(t, map[domain.StackID]app.StackCapabilities{apptest.StackID: tc.stack1, "stack-2": tc.stack2}, capabilities)
		})
	}
}
