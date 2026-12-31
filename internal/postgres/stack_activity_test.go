package postgres_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/queue"
)

// The database keeps when each stack was last active by itself, with triggers
// (migration 0066), so no Go code says what counts. These tests do, through the
// writes the app makes. Every scenario is about stack-1.

// quiet has stack-1 created an hour ago with nothing since, so what a write
// leaves shows. A second write of one kind within a second is dropped, and the
// writes that arrange a test come that close together.
func (f fixture) quiet() {
	f.t.Helper()
	f.exec(`update stack_activity set last_activity = 'created', last_activity_at = now() - interval '1 hour' where stack_id = 'stack-1'`)
}

// activity is stack-1's last activity, as stored.
func (f fixture) activity() (kind string, at time.Time) {
	f.t.Helper()
	require.NoError(f.t, f.pool.QueryRow(f.t.Context(), `
		select last_activity, last_activity_at from stack_activity where tenant_id = $1 and stack_id = 'stack-1'
	`, tenantA).Scan(&kind, &at))
	return kind, at
}

// clock is the database's, which dates what stacks did.
func (f fixture) clock() time.Time {
	f.t.Helper()
	var now time.Time
	require.NoError(f.t, f.pool.QueryRow(f.t.Context(), `select clock_timestamp()`).Scan(&now))
	return now
}

// leaves is the activity write leaves on a stack that was quiet: "ran" or
// "changed", dated while it was writing, or "nothing".
func (f fixture) leaves(write func() error) string {
	f.t.Helper()
	f.quiet()
	_, quietSince := f.activity()
	started := f.clock()
	require.NoError(f.t, write())
	kind, at := f.activity()
	if kind == "created" && at.Equal(quietSince) {
		return "nothing"
	}
	assert.WithinRange(f.t, at, started, f.clock())
	return kind
}

// stackEntry is an Environment entry of stack-1's.
func stackEntry() domain.Credential {
	return domain.Credential{ID: "cred-1", TenantID: tenantA, StackID: "stack-1", Name: "AWS_REGION", Ciphertext: "sealed", CreatedAt: startedAt}
}

// @openspec ui/stacks#a-stack-where-nothing-has-happened
func TestANewStackIsAsActiveAsItsCreation(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	created := domain.Stack{ID: "stack-1", TenantID: tenantA, Name: "web", Slug: "web", CreatedBy: "user-1", CreatedAt: createdEarlier}

	require.NoError(t, f.store.CreateStack(t.Context(), created))

	kind, at := f.activity()
	assert.Equal(t, "created", kind)
	assert.Equal(t, createdEarlier, at.UTC())
}

// @openspec ui/stacks#several-that-are-running
func TestStartingARunIsActivity(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)

	left := f.leaves(func() error {
		_, err := f.store.CreateTemplateRun(t.Context(), queuedRun("run-new"))
		return err
	})

	assert.Equal(t, "ran", left)
}

// Every status is written where the run is, so a status added later has to
// count too.
// @openspec ui/stacks#several-that-are-running
// @openspec ui/stacks#a-stack-that-ran-last
func TestEveryNewStatusOfARunIsActivity(t *testing.T) {
	t.Parallel()
	for _, status := range domain.AllTemplateRunStatuses {
		t.Run(string(status), func(t *testing.T) {
			t.Parallel()
			before := domain.TemplateRunQueued
			if status == before {
				before = domain.TemplateRunRunning
			}
			f := runIn(t, before)

			left := f.leaves(func() error {
				_, err := f.pool.Exec(t.Context(), `
					update template_runs set status = $2, completed_at = case when $3 then now() end where id = $1
				`, webRun, status, status.Terminal())
				return err
			})

			assert.Equal(t, "ran", left)
		})
	}
}

// @openspec ui/stacks#a-stack-whose-plan-waits
// @openspec ui/stacks#a-stack-that-ran-last
func TestAPlanThatStartsToWaitIsActivity(t *testing.T) {
	t.Parallel()
	f := planning(t, domain.OperationApply, desiredRevision, desiredConfig)

	left := f.leaves(func() error {
		_, err := finishPlan(f, domain.OperationApply, true)
		return err
	})

	assert.Equal(t, "ran", left)
}

// The install is gone in a transaction of its own, before the one that ends
// its run.
// @openspec ui/stacks#a-template-that-is-gone
func TestARunThatDestroyedATemplateIsActivity(t *testing.T) {
	t.Parallel()
	f := destroying(t, domain.StackTemplateDestroying)
	require.NoError(t, f.store.RecordTemplateRunEvent(t.Context(), domain.TemplateRunEventActivityInput{
		RunID: webRun, TenantID: tenantA, StackTemplateID: webTemplate, Operation: domain.OperationDestroy, Event: domain.TemplateRunDestroyed,
	}))
	require.Equal(t, "destroyed", lifecycle(f))

	left := f.leaves(func() error {
		return f.store.RecordTemplateRunStatus(t.Context(), domain.TemplateRunStatusActivityInput{
			RunID: webRun, TenantID: tenantA, StackTemplateID: webTemplate, Operation: domain.OperationDestroy,
			Status: domain.TemplateRunCompleted, Phase: domain.RunPhaseApply, WorkflowID: "workflow-apply",
		})
	})

	assert.Equal(t, "ran", left)
}

// @openspec ui/stacks#what-counts-as-a-change
// @openspec ui/stacks#a-stack-that-changed-last
func TestAddingATemplateIsAChange(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)

	left := f.leaves(func() error {
		return f.store.CreateStackTemplate(t.Context(), domain.StackTemplate{
			ID: dbTemplate, TenantID: tenantA, StackID: "stack-1", TemplateID: "tmpl-1", Key: "db", WorkspaceName: "db",
			Lifecycle: domain.StackTemplateActive, DesiredTemplateRevisionID: desiredRevision,
		})
	})

	assert.Equal(t, "changed", left)
}

// @openspec ui/stacks#what-counts-as-a-change
// @openspec ui/stacks#a-stack-that-changed-last
func TestOtherVariablesAreAChange(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)

	left := f.leaves(func() error {
		_, err := f.store.UpdateStackTemplateConfig(t.Context(), tenantA, webTemplate, json.RawMessage(olderConfig))
		return err
	})

	assert.Equal(t, "changed", left)
}

// @openspec ui/stacks#what-counts-as-a-change
// @openspec ui/stacks#a-stack-that-changed-last
func TestAnotherRevisionIsAChange(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)

	left := f.leaves(func() error {
		_, err := f.store.UpdateStackTemplateDesiredRevision(t.Context(), tenantA, webTemplate, olderRevision, json.RawMessage(desiredConfig))
		return err
	})

	assert.Equal(t, "changed", left)
}

// @openspec ui/stacks#what-moves-nothing
func TestWhatIsNoActivity(t *testing.T) {
	t.Parallel()
	cases := map[string]func(t *testing.T) (fixture, func() error){
		"the same variables and revision saved again": func(t *testing.T) (fixture, func() error) {
			f := newFixture(t)
			f.stackTemplate(tenantA, webTemplate)
			return f, func() error {
				_, err := f.store.UpdateStackTemplateDesiredRevision(t.Context(), tenantA, webTemplate, desiredRevision, json.RawMessage(desiredConfig))
				return err
			}
		},
		"what an apply put live, recorded on its template": func(t *testing.T) (fixture, func() error) {
			f := applying(t, desiredRevision, desiredConfig)
			return f, func() error { return appliedEvent(f, tenantA, domain.OperationApply) }
		},
		"a sync of a template it has": func(t *testing.T) (fixture, func() error) {
			f := newFixture(t)
			f.stackTemplate(tenantA, webTemplate)
			f.sync("sync-1", "tmpl-1", "main", domain.TemplateSyncStatePending)
			return f, func() error {
				_, err := f.store.RecordSyncedTemplateRevision(t.Context(), "sync-1", revisionAt("main", "ccc"), nil)
				return err
			}
		},
		"an Environment entry added": func(t *testing.T) (fixture, func() error) {
			f := newFixture(t)
			f.stackTemplate(tenantA, webTemplate)
			return f, func() error { return f.store.CreateCredential(t.Context(), stackEntry()) }
		},
		"an Environment entry deleted": func(t *testing.T) (fixture, func() error) {
			f := newFixture(t)
			f.stackTemplate(tenantA, webTemplate)
			require.NoError(t, f.store.CreateCredential(t.Context(), stackEntry()))
			return f, func() error { return f.store.DeleteCredential(t.Context(), tenantA, stackEntry().ID) }
		},
		"AWS connected": func(t *testing.T) (fixture, func() error) {
			f := newFixture(t)
			f.stackTemplate(tenantA, webTemplate)
			return f, func() error {
				if _, err := f.store.PutWaitingAWSConnection(t.Context(), stackConnection("conn-1", "111111111111")); err != nil {
					return err
				}
				_, err := f.store.ConfirmAWSConnection(t.Context(), tenantA, domain.CredentialScopeStack, "stack-1", "user-1", connectedAt)
				return err
			}
		},
		"a role given": func(t *testing.T) (fixture, func() error) {
			a := withAccess(t)
			return a.fixture, func() error {
				_, err := a.serviceOver(a.store).AssignStackRole(as(t.Context(), "olive"), app.AssignStackRoleCommand{
					TenantID: tenantA, StackID: "stack-1", UserSub: "pat", Role: "viewer",
				})
				return err
			}
		},
	}
	for name, arrange := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, write := arrange(t)

			assert.Equal(t, "nothing", f.leaves(write))
		})
	}
}

// Temporal runs a write again when its acknowledgement was lost, which can be
// minutes after the run got there.
// @openspec ui/stacks#a-stack-whose-plan-waits
func TestAWriteRetriedIsNoActivity(t *testing.T) {
	t.Parallel()
	cases := map[string]func(t *testing.T) (fixture, func() error){
		"a plan that waits": func(t *testing.T) (fixture, func() error) {
			f := planning(t, domain.OperationApply, desiredRevision, desiredConfig)
			return f, func() error {
				_, err := finishPlan(f, domain.OperationApply, true)
				return err
			}
		},
		"an apply that began": func(t *testing.T) (fixture, func() error) {
			f := runIn(t, domain.TemplateRunApproved)
			return f, func() error {
				_, err := claim(f)
				return err
			}
		},
	}
	for name, arrange := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, write := arrange(t)
			require.NoError(t, write())

			assert.Equal(t, "nothing", f.leaves(write))
		})
	}
}

// Deleting a template takes its revisions, and the foreign key blanks them on
// the installs that were destroyed long ago.
// @openspec ui/stacks#what-moves-nothing
func TestDeletingATemplateIsNoActivityWhereItsInstallWasDestroyed(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)
	f.exec(`update stack_templates set lifecycle = 'destroyed', template_id = null where id = $1`, webTemplate)

	left := f.leaves(func() error { return f.store.DeleteTemplate(t.Context(), tenantA, "tmpl-1") })

	assert.Equal(t, "nothing", left)
}

func TestAWriteThatIsRolledBackIsNoActivity(t *testing.T) {
	t.Parallel()
	f := runIn(t, domain.TemplateRunWaitingApproval)
	auditFailed := errors.New("audit failed")

	left := f.leaves(func() error {
		err := f.store.InTx(t.Context(), func(ctx context.Context, repo app.TxRepo, _ queue.Enqueuer) error {
			if _, err := repo.DiscardTemplateRun(ctx, domain.TemplateRunDiscard{RunID: webRun, TenantID: tenantA, RequestedBy: "user-2", RequestedAt: deletedAt}); err != nil {
				return err
			}
			return auditFailed
		})
		require.ErrorIs(t, err, auditFailed)
		return nil
	})

	require.Equal(t, "waiting_approval", f.runStatus(webRun))
	assert.Equal(t, "nothing", left)
}

// The gate that keeps hundreds of runs at once from writing one row hundreds of
// times: under a second after the last write of its kind, a write is dropped.
// Both writes are one transaction, so as little as can be comes between them.
func TestARunWithinASecondOfTheLastIsNotWrittenAgain(t *testing.T) {
	t.Parallel()
	f := runIn(t, domain.TemplateRunQueued)
	tx := f.begin()
	f.execIn(tx, `update stack_activity set last_activity = 'ran', last_activity_at = clock_timestamp() where stack_id = 'stack-1'`)
	f.execIn(tx, `update template_runs set status = 'running' where id = $1`, webRun)
	var written time.Time
	require.NoError(t, tx.QueryRow(t.Context(), `select last_activity_at from stack_activity where stack_id = 'stack-1'`).Scan(&written))

	require.NoError(t, tx.Commit(t.Context()))

	kind, at := f.activity()
	assert.Equal(t, "ran", kind)
	assert.Equal(t, written, at)
}

// @openspec ui/stacks#several-that-are-running
func TestARunASecondAfterTheLastMovesTheStackAgain(t *testing.T) {
	t.Parallel()
	f := runIn(t, domain.TemplateRunQueued)
	f.exec(`update stack_activity set last_activity = 'ran', last_activity_at = now() - interval '2 seconds' where stack_id = 'stack-1'`)
	started := f.clock()

	f.exec(`update template_runs set status = 'running' where id = $1`, webRun)

	kind, at := f.activity()
	assert.Equal(t, "ran", kind)
	assert.WithinRange(t, at, started, f.clock())
}

// A transaction does more than write a run's status or a template's variables.
// The row is every such write's of that stack, so it is locked only as the
// transaction commits. Locked before that, saving a template's variables and
// running it could each hold what the other waits for.
func TestAStacksActivityIsNotLockedBeforeAWriteCommits(t *testing.T) {
	t.Parallel()
	f := runIn(t, domain.TemplateRunQueued)
	f.quiet()
	tx := f.begin()
	f.execIn(tx, `update template_runs set status = 'running' where id = $1`, webRun)
	f.execIn(tx, `update stack_templates set desired_config_json = '{"size": "l"}' where id = $1`, webTemplate)

	_, err := f.pool.Exec(t.Context(), `select 1 from stack_activity where stack_id = 'stack-1' for update nowait`)

	assert.NoError(t, err)
}

func TestAChangeWithinASecondOfARunCounts(t *testing.T) {
	t.Parallel()
	f := runIn(t, domain.TemplateRunCompleted)
	f.exec(`update stack_activity set last_activity = 'ran', last_activity_at = clock_timestamp() where stack_id = 'stack-1'`)

	_, err := f.store.UpdateStackTemplateConfig(t.Context(), tenantA, webTemplate, json.RawMessage(olderConfig))

	require.NoError(t, err)
	kind, _ := f.activity()
	assert.Equal(t, "changed", kind)
}

// A database's clock can be set back, by a failover for one. A stack that ran
// before that would otherwise ignore its runs until the clock caught up.
func TestARunIsWrittenOverATimeAheadOfTheClock(t *testing.T) {
	t.Parallel()
	f := runIn(t, domain.TemplateRunQueued)
	f.exec(`update stack_activity set last_activity = 'ran', last_activity_at = now() + interval '1 hour' where stack_id = 'stack-1'`)

	f.exec(`update template_runs set status = 'running' where id = $1`, webRun)

	_, at := f.activity()
	assert.False(t, at.After(f.clock()))
}

func TestDeletingAStackRemovesItsActivity(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)

	require.NoError(t, f.deleteStack())

	assert.Equal(t, 0, f.count(`select count(*) from stack_activity`))
}
