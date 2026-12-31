package app_test

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/app/apptest"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
)

// appliedCase is an installed template as it can stand, what about it needs a
// person, and whether it is applied. The web app draws a template's status from
// the first two (appliedCases.test.tsx reads the same file), and the list of
// stacks counts the third here, so the two can't come to disagree.
type appliedCase struct {
	Name      string                        `json:"name"`
	Lifecycle domain.StackTemplateLifecycle `json:"lifecycle"`
	LiveState domain.LiveState              `json:"live_state"`
	LatestRun *struct {
		Operation domain.OperationType     `json:"operation"`
		Status    domain.TemplateRunStatus `json:"status"`
	} `json:"latest_run"`
	Attention app.AttentionKind `json:"attention"`
	Applied   bool              `json:"applied"`
}

func appliedCases(t *testing.T) []appliedCase {
	t.Helper()
	content, err := os.ReadFile("../../testdata/applied_cases.json")
	require.NoError(t, err)
	var cases []appliedCase
	require.NoError(t, json.Unmarshal(content, &cases))
	require.NotEmpty(t, cases)
	return cases
}

// given arranges the case as st-1, the one template of stack-1.
func (tc appliedCase) given(t *testing.T, w *apptest.World) {
	t.Helper()
	w.GivenIdleStackTemplate()
	install := w.Store.StackTemplates[apptest.StackTemplateID]
	install.Lifecycle = tc.Lifecycle
	switch tc.LiveState {
	case domain.LiveNever:
	case domain.LiveMatches:
		install.LastAppliedRunID, install.LastAppliedTemplateRevisionID, install.LastAppliedConfigJSON = "run-1", install.DesiredTemplateRevisionID, install.DesiredConfigJSON
	case domain.LiveDiffers:
		install.LastAppliedRunID, install.LastAppliedTemplateRevisionID, install.LastAppliedConfigJSON = "run-1", install.DesiredTemplateRevisionID, json.RawMessage(`{"size":"s"}`)
	}
	w.Store.StackTemplates[install.ID] = install
	require.Equal(t, tc.LiveState, install.LiveState())
	if tc.LatestRun != nil {
		run := domain.TemplateRun{ID: "run-2", TenantID: apptest.Tenant, StackTemplateID: install.ID, RunNumber: 2, Operation: tc.LatestRun.Operation, Status: tc.LatestRun.Status, CreatedAt: apptest.Now}
		if run.Status.Terminal() {
			run.CompletedAt = apptest.Now
		}
		w.Store.Runs[run.ID] = run
	}
}

// @openspec ui/stacks#how-many-are-applied
func TestListStackSummaries_CountsTheTemplatesTheirOwnPageCallsApplied(t *testing.T) {
	for _, tc := range appliedCases(t) {
		t.Run(tc.Name, func(t *testing.T) {
			w := apptest.NewWorld(t)
			tc.given(t, w)
			w.GrantStack(reader, authorization.RelationViewer)
			want := 0
			if tc.Applied {
				want = 1
			}

			page, err := w.Service.ListStackSummaries(apptest.As(reader), app.ListStacksCommand{TenantID: apptest.Tenant, Page: firstPage})

			require.NoError(t, err)
			require.Len(t, page.Items, 1)
			assert.Equal(t, want, page.Items[0].AppliedTemplateCount)
		})
	}
}

// What the file says needs a person is what the web app is told.
func TestListAttention_IsWhatTheAppliedCasesSay(t *testing.T) {
	for _, tc := range appliedCases(t) {
		t.Run(tc.Name, func(t *testing.T) {
			w := apptest.NewWorld(t)
			tc.given(t, w)
			w.GrantStack(reader, authorization.RelationViewer)
			want := []app.AttentionKind{}
			if tc.Attention != "" {
				want = append(want, tc.Attention)
			}

			items, err := w.Service.ListAttention(apptest.As(reader), app.ListAttentionCommand{TenantID: apptest.Tenant})

			require.NoError(t, err)
			kinds := []app.AttentionKind{}
			for _, item := range items {
				kinds = append(kinds, item.Kind)
			}
			assert.Equal(t, want, kinds)
		})
	}
}
