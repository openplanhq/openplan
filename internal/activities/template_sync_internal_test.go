package activities

// Internal: SyncTemplate clones with git, and the one seam for the clone is
// the git runner's executor, which only this package can set. The fake below
// stands in for the git subprocess alone; everything after it (os.Root, the
// HCL parser, the messages) is the real code.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/log"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"

	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/githubapp"
	"github.com/vishu42/openplan/internal/githubrepo"
	"github.com/vishu42/openplan/internal/logging"
	"github.com/vishu42/openplan/internal/runner"
	"github.com/vishu42/openplan/internal/workflows"
)

// fakeGit is the git subprocess: clone lays out files and links in its
// destination, or fails as git does, naming that destination.
type fakeGit struct {
	files map[string]string // path in the clone -> content
	links map[string]string // path in the clone -> symlink target
	// head is what git log prints for the clone's HEAD: its SHA, a newline,
	// its subject. Empty means headLog.
	head    string
	headErr error
	// cloneErr fails the clone, with cloneOutput printed as git prints it:
	// %s is the clone's destination. Empty means a work tree git could not
	// create.
	cloneErr    error
	cloneOutput string
	clones      int
	// history is what git rev-list prints, or historyErr fails the fetch
	// before it. fetched is the commit each fetch asked for.
	history    string
	historyErr error
	fetched    []string
	// tree is what git ls-tree prints, or treeErr fails it, and listed the
	// folders each was asked for.
	tree    string
	treeErr error
	listed  [][]string
	// cloneTakes is how long a clone runs, and historyHangs makes a fetch
	// run until its context ends.
	cloneTakes   time.Duration
	historyHangs bool
}

const headSHA = "0123456789abcdef0123456789abcdef01234567"

var headLog = headSHA + "\nAdd the VPC module\n"

func (g *fakeGit) Run(ctx context.Context, _ string, _ []string, stdout, stderr io.Writer, _ string, args ...string) error {
	if slices.Contains(args, "fetch") {
		g.fetched = append(g.fetched, args[len(args)-1])
		if g.historyHangs {
			<-ctx.Done()
			return ctx.Err()
		}
		return g.historyErr
	}
	if i := slices.Index(args, "ls-tree"); i >= 0 {
		g.listed = append(g.listed, args[slices.Index(args, "--")+1:])
		if g.treeErr != nil {
			_, _ = fmt.Fprintln(stderr, "fatal: not a tree object")
			return g.treeErr
		}
		_, err := fmt.Fprint(stdout, g.tree)
		return err
	}
	if slices.Contains(args, "rev-list") {
		_, err := fmt.Fprint(stdout, g.history)
		return err
	}
	if args[0] != "clone" {
		// git -C <repo> log -1 --format=%H%n%s
		if g.headErr != nil {
			_, _ = fmt.Fprintln(stderr, "fatal: your current branch 'main' does not have any commits yet")
			return g.headErr
		}
		head := g.head
		if head == "" {
			head = headLog
		}
		_, err := fmt.Fprint(stdout, head)
		return err
	}
	g.clones++
	time.Sleep(g.cloneTakes)
	dest := args[len(args)-1]
	if g.cloneErr != nil {
		output := g.cloneOutput
		if output == "" {
			output = "fatal: could not create work tree dir '%s': Permission denied\n"
		}
		_, _ = fmt.Fprintf(stderr, output, dest)
		return g.cloneErr
	}
	for name, content := range g.files {
		path := filepath.Join(dest, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			return err
		}
	}
	for name, target := range g.links {
		path := filepath.Join(dest, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		if err := os.Symlink(target, path); err != nil {
			return err
		}
	}
	return nil
}

// syncStore records what a sync read and the statuses it went through, or
// fails recording what it read with err.
type syncStore struct {
	revisions []domain.TemplateRevision
	variables [][]domain.TemplateVariable
	statuses  []domain.TemplateSyncStatusActivityInput
	err       error
	// read and fromOtherRefs are what the template holds, and answers what
	// was recorded about them, by the commit whose history it was.
	read          string
	fromOtherRefs []string
	otherRefsErr  error
	answers       map[string]map[string]bool
	answersErr    error
}

func (s *syncStore) RevisionsFromOtherRefs(context.Context, domain.TenantID, domain.TemplateID) (string, []string, error) {
	return s.read, s.fromOtherRefs, s.otherRefsErr
}

func (s *syncStore) RecordInLatestHistory(_ context.Context, _ domain.TenantID, _ domain.TemplateID, read string, answers map[string]bool) error {
	if s.answersErr != nil {
		return s.answersErr
	}
	s.answers = map[string]map[string]bool{read: answers}
	return nil
}

func (s *syncStore) RecordTemplateSyncStatus(_ context.Context, status domain.TemplateSyncStatusActivityInput) error {
	s.statuses = append(s.statuses, status)
	return nil
}

func (*syncStore) RecordTemplateSyncStep(context.Context, domain.TemplateSyncStepActivityInput) error {
	return nil
}

func (s *syncStore) RecordSyncedTemplateRevision(_ context.Context, _ domain.TemplateSyncID, revision domain.TemplateRevision, variables []domain.TemplateVariable) (domain.TemplateRevision, error) {
	if s.err != nil {
		return domain.TemplateRevision{}, s.err
	}
	s.revisions = append(s.revisions, revision)
	s.variables = append(s.variables, variables)
	revision.ID = "revision-1"
	return revision, nil
}

// tokenSource answers every lookup with token, or with err.
type tokenSource struct {
	token string
	err   error
}

func (s tokenSource) Token(context.Context, string, string) (string, error) { return s.token, s.err }

type syncFixture struct {
	git      *fakeGit
	store    *syncStore
	tempRoot string
	tokens   githubrepo.TokenSource
}

func newSyncFixture(t *testing.T, git *fakeGit) *syncFixture {
	t.Helper()
	return &syncFixture{git: git, store: &syncStore{}, tempRoot: t.TempDir()}
}

var syncInput = domain.TemplateSyncActivityInput{
	SyncID: "sync-1", TenantID: "tenant-1", TemplateID: "template-1",
	RepoOwner: "acme", RepoName: "infra", SourceRef: "main", RootPath: "modules/vpc",
}

func (f *syncFixture) activities() *TemplateSyncActivities {
	activities := NewTemplateSyncActivities(f.store, WithTemplateSyncTokenSource(f.tokens))
	activities.git = runner.NewLocalGitRunnerWithExecutor(f.git)
	activities.tempRoot = f.tempRoot
	// Read here, not in a process of its own: what the reader adds is tested
	// with it.
	activities.readTemplate = readTemplate
	return activities
}

func (f *syncFixture) sync(input domain.TemplateSyncActivityInput) (domain.TemplateSyncActivityOutput, error) {
	return f.activities().SyncTemplate(context.Background(), input)
}

// syncThroughWorkflow runs input's sync to its end through the sync
// workflow, on Temporal's test environment with the sync's activities
// registered as the api registers them, so every error the activity returns
// crosses Temporal's failure converter and retry policy as in production.
func (f *syncFixture) syncThroughWorkflow(t *testing.T, input domain.TemplateSyncActivityInput) {
	t.Helper()
	var suite testsuite.WorkflowTestSuite
	suite.SetLogger(log.NewStructuredLogger(slog.New(slog.DiscardHandler)))
	env := suite.NewTestWorkflowEnvironment()
	env.RegisterWorkflowWithOptions(workflows.TemplateSyncWorkflow, workflow.RegisterOptions{Name: domain.TemplateSyncWorkflowName})
	activities := f.activities()
	env.RegisterActivityWithOptions(activities.RecordTemplateSyncStatus, activity.RegisterOptions{Name: domain.RecordTemplateSyncStatusActivityName})
	env.RegisterActivityWithOptions(activities.RecordTemplateSyncStep, activity.RegisterOptions{Name: domain.RecordTemplateSyncStepActivityName})
	env.RegisterActivityWithOptions(activities.SyncTemplate, activity.RegisterOptions{Name: domain.SyncTemplateActivityName})

	env.ExecuteWorkflow(domain.TemplateSyncWorkflowName, domain.TemplateSyncWorkflowInput(input))

	require.True(t, env.IsWorkflowCompleted())
}

// SyncTemplate's failures are read the way Temporal reads them when the
// activity returns: its default failure converter turns the error into the
// failure it records, and only that failure's outermost layer decides whether
// it is retried and what type the workflow sees.

// invalidBecause is why the sync is invalid, failing the test unless err is
// one Temporal never retries and the workflow records as an invalid sync.
func invalidBecause(t *testing.T, err error) string {
	t.Helper()
	require.Error(t, err)
	failure := temporal.GetDefaultFailureConverter().ErrorToFailure(err)
	info := failure.GetApplicationFailureInfo()
	require.Equal(t, domain.InvalidTemplateErrorType, info.GetType(), "not an invalid template: %v", err)
	require.True(t, info.GetNonRetryable(), "an invalid template would be retried")
	return failure.GetMessage()
}

// invalidCode is the code err gives the invalid sync, as the workflow reads
// it once Temporal has recorded the failure; it fails the test unless err is
// an invalid template.
func invalidCode(t *testing.T, err error) domain.TemplateSyncErrorCode {
	t.Helper()
	invalidBecause(t, err)
	converter := temporal.GetDefaultFailureConverter()
	var invalid *temporal.ApplicationError
	require.ErrorAs(t, converter.FailureToError(converter.ErrorToFailure(err)), &invalid)
	var code domain.TemplateSyncErrorCode
	require.NoError(t, invalid.Details(&code))
	return code
}

// requireRetried fails the test unless Temporal would retry err, and the
// workflow, once the retries ran out, record the sync failed.
func requireRetried(t *testing.T, err error) {
	t.Helper()
	require.Error(t, err)
	info := temporal.GetDefaultFailureConverter().ErrorToFailure(err).GetApplicationFailureInfo()
	assert.NotEqual(t, domain.InvalidTemplateErrorType, info.GetType())
	assert.False(t, info.GetNonRetryable())
}

func TestSyncTemplateCompletesWithTheRevisionTheStoreRecorded(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{files: map[string]string{"modules/vpc/main.tf": ``}})

	output, err := f.sync(syncInput)

	require.NoError(t, err)
	assert.Equal(t, domain.TemplateSyncActivityOutput{
		Recorded: true, TemplateRevisionID: "revision-1", ResolvedCommitSHA: headSHA,
	}, output)
}

// Name falls back to the root's last segment without a template.yaml.
// @openspec ui/registered-template#no-name-of-its-own
// The content hash is the SHA-256 of what git lists, worked out by hand:
// printf 'what git lists' | sha256sum
func TestSyncTemplateRecordsTheRevisionItWasAskedToSync(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{tree: "what git lists", files: map[string]string{"modules/vpc/main.tf": ``}})

	_, err := f.sync(syncInput)

	require.NoError(t, err)
	assert.Equal(t, []domain.TemplateRevision{{
		TenantID: "tenant-1", TemplateID: "template-1", RepoOwner: "acme", RepoName: "infra", SourceRef: "main",
		ResolvedCommitSHA: headSHA, CommitSubject: "Add the VPC module", RootPath: "modules/vpc",
		ContentHash: "1dbd6e6baf36b763b1b0996fc4a2b5bc176eeb34c14410af35868b2739afa366",
		Name:        "vpc", Status: domain.TemplateRevisionActive,
	}}, f.store.revisions)
}

// @openspec backend/templates/catalogue#a-change-in-a-module-it-uses
func TestSyncTemplateHashesTheFoldersTheTemplateIsMadeOf(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{files: map[string]string{
		"modules/vpc/main.tf": module(`"../../shared/net"`),
		"shared/net/main.tf":  ``,
	}})

	_, err := f.sync(syncInput)

	require.NoError(t, err)
	assert.Equal(t, [][]string{{"modules/vpc", "shared/net"}}, f.git.listed)
}

// loggedBy is what log lines run writes, as text.
func loggedBy(t *testing.T, run func()) string {
	t.Helper()
	var lines strings.Builder
	before := slog.Default()
	slog.SetDefault(logging.New(&lines, logging.Options{}))
	t.Cleanup(func() { slog.SetDefault(before) })
	run()
	return lines.String()
}

// @openspec backend/templates/catalogue#a-template-that-reads-files-elsewhere
func TestSyncTemplateHashesTheRepositoryWhenItCannotTellWhatATemplateReads(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{files: map[string]string{"modules/vpc/main.tf": "locals {\n  p = file(\"../p.json\")\n}\n"}})

	logged := loggedBy(t, func() {
		_, err := f.sync(syncInput)
		require.NoError(t, err)
	})

	assert.Equal(t, [][]string{{"."}}, f.git.listed)
	assert.Len(t, f.store.revisions, 1)
	// Whoever wonders why this template still shows every commit as an update
	// finds the line to change.
	assert.Contains(t, logged, "can't tell which files the template reads, so the whole repository counts")
	assert.Contains(t, logged, "template_id=template-1")
	assert.Contains(t, logged, "modules/vpc/main.tf:2")
}

// The name is the template author's, and a clone holds one of any length.
func TestSyncTemplateLogsAReasonOfBoundedLength(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{files: map[string]string{"modules/vpc/main.tf": module(`"./` + strings.Repeat("q", 100_000) + `"`)}})

	logged := loggedBy(t, func() {
		_, err := f.sync(syncInput)
		require.NoError(t, err)
	})

	assert.Less(t, len(logged), 1_000)
}

// @openspec backend/templates/catalogue#a-template-at-the-top-of-its-repository
func TestSyncTemplateAtTheTopOfItsRepositoryHashesAllOfIt(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{files: map[string]string{"main.tf": ``}})
	input := syncInput
	input.RootPath = "."

	logged := loggedBy(t, func() {
		_, err := f.sync(input)
		require.NoError(t, err)
	})

	assert.Equal(t, [][]string{{"."}}, f.git.listed)
	assert.Empty(t, logged, "nothing is wrong with it")
}

func TestSyncTemplateRetriesWhenGitCannotListTheFolders(t *testing.T) {
	// Never the template's fault, so the sync isn't invalid.
	f := newSyncFixture(t, &fakeGit{treeErr: errors.New("exit status 128"), files: map[string]string{"modules/vpc/main.tf": ``}})

	_, err := f.sync(syncInput)

	requireRetried(t, err)
	assert.Empty(t, f.store.revisions)
}

func TestSyncTemplateAnswersForRevisionsFromOtherRefs(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{files: map[string]string{"modules/vpc/main.tf": ``}, history: headSHA + "\naaa\n"})
	f.store.read, f.store.fromOtherRefs = headSHA, []string{"aaa", "ccc"}

	_, err := f.sync(syncInput)

	require.NoError(t, err)
	assert.Equal(t, map[string]map[string]bool{headSHA: {"aaa": true, "ccc": false}}, f.store.answers)
}

func TestSyncTemplateOfAnotherRefReadsTheLatestsHistory(t *testing.T) {
	// The clone holds feat/x: what matters is what main's latest has.
	f := newSyncFixture(t, &fakeGit{files: map[string]string{"modules/vpc/main.tf": ``}, history: "main-latest\n"})
	f.store.read, f.store.fromOtherRefs = "main-latest", []string{headSHA}
	input := syncInput
	input.SourceRef = "feat/x"

	_, err := f.sync(input)

	require.NoError(t, err)
	assert.Equal(t, []string{"main-latest"}, f.git.fetched)
	assert.Equal(t, map[string]map[string]bool{"main-latest": {headSHA: false}}, f.store.answers)
}

func TestSyncTemplateFetchesNoHistoryItDoesNotNeed(t *testing.T) {
	cases := map[string]syncStore{
		"no revision from another ref": {read: headSHA},
		"no latest yet":                {fromOtherRefs: []string{headSHA}},
	}
	for name, store := range cases {
		t.Run(name, func(t *testing.T) {
			f := newSyncFixture(t, &fakeGit{files: map[string]string{"modules/vpc/main.tf": ``}})
			f.store = &store

			_, err := f.sync(syncInput)

			require.NoError(t, err)
			assert.Empty(t, f.git.fetched)
		})
	}
}

func TestSyncTemplateCompletesWhenTheHistoryCannotBeAnswered(t *testing.T) {
	// The revision is recorded by then. What the latest contains stays not
	// known until the next sync.
	unavailable := errors.New("unavailable")
	cases := map[string]struct {
		git   fakeGit
		store syncStore
	}{
		"the history can't be fetched":  {git: fakeGit{historyErr: unavailable}},
		"the revisions can't be read":   {store: syncStore{otherRefsErr: unavailable}},
		"the answers can't be recorded": {store: syncStore{answersErr: unavailable}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			c.git.files = map[string]string{"modules/vpc/main.tf": ``}
			f := newSyncFixture(t, &c.git)
			c.store.read, c.store.fromOtherRefs = headSHA, []string{"aaa"}
			f.store = &c.store

			output, err := f.sync(syncInput)

			require.NoError(t, err)
			assert.True(t, output.Recorded)
			assert.Nil(t, f.store.answers)
		})
	}
}

func TestSyncTemplateGivesUpOnAHangingHistoryBeforeTheActivityTimesOut(t *testing.T) {
	// Temporal drops the result of an attempt that outlives its five minutes
	// and runs a sync already recorded again.
	cases := map[string]struct{ cloneTakes, want time.Duration }{
		// Two minutes of its own.
		"after a quick clone": {cloneTakes: 0, want: 2 * time.Minute},
		// 5m less the 30 seconds kept back.
		"after a slow clone": {cloneTakes: 4 * time.Minute, want: 4*time.Minute + 30*time.Second},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newSyncFixture(t, &fakeGit{files: map[string]string{"modules/vpc/main.tf": ``}, cloneTakes: c.cloneTakes, historyHangs: true})
				f.store.read, f.store.fromOtherRefs = headSHA, []string{"aaa"}
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
				defer cancel()
				started := time.Now()

				output, err := f.activities().SyncTemplate(ctx, syncInput)

				require.NoError(t, err)
				assert.True(t, output.Recorded)
				assert.Equal(t, c.want, time.Since(started))
			})
		})
	}
}

// The subject is the template author's text: a bidi override (U+202E) would
// reverse how the SHA beside it reads, a NUL or invalid UTF-8 would fail the
// insert, and a newline would break the line it is shown on.
func TestSyncTemplateRecordsTheCommitSubjectAsOneCleanLine(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{
		files: map[string]string{"modules/vpc/main.tf": ``},
		head:  headSHA + "\nAdd \u202ethe\tVPC\x00module \xff\n",
	})

	_, err := f.sync(syncInput)

	require.NoError(t, err)
	require.Len(t, f.store.revisions, 1)
	assert.Equal(t, "Add the VPC module \ufffd", f.store.revisions[0].CommitSubject)
}

func TestSyncTemplateOfACloneWithNoCommitIsInvalid(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{files: map[string]string{"modules/vpc/main.tf": ``}, head: "\nAdd the VPC module\n"})

	_, err := f.sync(syncInput)

	assert.Equal(t, "resolve repository head: empty commit sha", invalidBecause(t, err))
	assert.Empty(t, f.store.revisions)
}

// An empty repository clones, then has no HEAD for git to read.
func TestSyncTemplateOfACloneGitCannotReadTheHeadOfIsInvalid(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{files: map[string]string{"modules/vpc/main.tf": ``}, headErr: errExit128})

	_, err := f.sync(syncInput)

	assert.Equal(t, "resolve repository head: resolve_head: exit status 128: fatal: your current branch 'main' does not have any commits yet", invalidBecause(t, err))
}

func TestSyncTemplateRecordsTheRootsVariablesSortedByName(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{files: map[string]string{
		"modules/vpc/variables.tf": `
variable "name" {
  default   = "vpc"
  sensitive = true
  validation {
    condition     = length(var.name) > 0
    error_message = "name is required"
  }
}
variable "cidr" {
  type        = string
  description = "The VPC's range"
}`,
		// Outside the root: not this template's.
		"modules/other.tf": `variable "unrelated" {}`,
	}})

	_, err := f.sync(syncInput)

	require.NoError(t, err)
	require.Len(t, f.store.variables, 1)
	assert.Equal(t, []domain.TemplateVariable{
		{Name: "cidr", TypeExpression: "string", Description: "The VPC's range", Required: true},
		{Name: "name", HasDefault: true, Sensitive: true, HasValidation: true},
	}, f.store.variables[0])
}

// Every kind of variable a root module can declare in JSON syntax. tofu 1.12
// read the same file as: region, token and untyped required; cidrs,
// zone_count (a null default) and tags optional; token sensitive. A type is
// a string holding a native type expression, so it reads as that text.
func TestSyncTemplateRecordsTheVariablesATfJSONFileDeclares(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{files: map[string]string{
		"modules/vpc/variables.tf.json": `{
  "//": "JSON syntax: every kind of variable",
  "variable": {
    "region": {"type": "string", "description": "Where the VPC lives"},
    "untyped": {},
    "cidrs": {
      "type": "list(object({ name = string, cidr = string }))",
      "default": [{"name": "a", "cidr": "10.0.0.0/24"}]
    },
    "token": {"type": " string ", "sensitive": true},
    "zone_count": {
      "type": "number",
      "default": null,
      "validation": [{"condition": "${var.zone_count == null || var.zone_count > 0}", "error_message": "Must be positive."}]
    },
    "tags": {
      "type": "map(string)",
      "default": {},
      "validation": {"condition": "${length(var.tags) < 10}", "error_message": "Too many tags."}
    }
  },
  "output": {"region": {"value": "${var.region}"}}
}`,
	}})

	_, err := f.sync(syncInput)

	require.NoError(t, err)
	require.Len(t, f.store.variables, 1)
	assert.Equal(t, []domain.TemplateVariable{
		{Name: "cidrs", TypeExpression: "list(object({ name = string, cidr = string }))", HasDefault: true},
		{Name: "region", TypeExpression: "string", Description: "Where the VPC lives", Required: true},
		{Name: "tags", TypeExpression: "map(string)", HasDefault: true, HasValidation: true},
		{Name: "token", TypeExpression: "string", Required: true, Sensitive: true},
		{Name: "untyped", Required: true},
		{Name: "zone_count", TypeExpression: "number", HasDefault: true, HasValidation: true},
	}, f.store.variables[0])
}

// tofu refuses a type that is not a string in JSON syntax ("Invalid type
// specification"), so the sync does too, rather than record one nothing
// could read.
func TestSyncTemplateRefusesATfJSONVariableWhoseTypeIsNotAString(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{files: map[string]string{
		"modules/vpc/main.tf.json": `{"variable": {"subnets": {"type": ["list", "string"]}}}`,
	}})

	_, err := f.sync(syncInput)

	assert.Equal(t, `infer template variables: main.tf.json variable "subnets": type: must be a string, got tuple`, invalidBecause(t, err))
	assert.Empty(t, f.store.revisions)
}

// The variable tests below each hold a fixture that tofu 1.12.5, from the
// executor image, read with `tofu show -config -json` (or refused, where the
// test says so): the variables each records are the ones tofu read, with the
// same type, description, required and sensitive.

// tofu reads .tofu files in native syntax and .tofu.json in JSON, like .tf
// and .tf.json. It read from_tf, from_tf_json and from_tofu_json as
// required, from_tofu optional, and from_tofu_json sensitive and a string.
func TestSyncTemplateRecordsTheVariablesTofuAndTofuJSONFilesDeclare(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{files: map[string]string{
		"modules/vpc/a.tf":        `variable "from_tf" {}`,
		"modules/vpc/b.tf.json":   `{"variable": {"from_tf_json": {}}}`,
		"modules/vpc/c.tofu":      `variable "from_tofu" { default = 1 }`,
		"modules/vpc/d.tofu.json": `{"variable": {"from_tofu_json": {"type": "string", "sensitive": true}}}`,
	}})

	_, err := f.sync(syncInput)

	require.NoError(t, err)
	require.Len(t, f.store.variables, 1)
	assert.Equal(t, []domain.TemplateVariable{
		{Name: "from_tf", Required: true},
		{Name: "from_tf_json", Required: true},
		{Name: "from_tofu", HasDefault: true},
		{Name: "from_tofu_json", TypeExpression: "string", Required: true, Sensitive: true},
	}, f.store.variables[0])
}

// tofu read main.tofu and vars.tofu.json and never their .tf and .tf.json
// namesakes: region optional, zone required, and nothing else.
func TestSyncTemplateReadsATofuFileInsteadOfItsTfNamesake(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{files: map[string]string{
		"modules/vpc/main.tf":        `variable "only_in_tf" {}` + "\n" + `variable "region" {}`,
		"modules/vpc/main.tofu":      `variable "region" { default = "eu-west-1" }`,
		"modules/vpc/vars.tf.json":   `{"variable": {"only_in_tf_json": {}}}`,
		"modules/vpc/vars.tofu.json": `{"variable": {"zone": {}}}`,
	}})

	_, err := f.sync(syncInput)

	require.NoError(t, err)
	require.Len(t, f.store.variables, 1)
	assert.Equal(t, []domain.TemplateVariable{
		{Name: "region", HasDefault: true},
		{Name: "zone", Required: true},
	}, f.store.variables[0])
}

// Only a file's own .tofu form takes its place: tofu read all four of these,
// each variable required.
func TestSyncTemplateReadsATfFileBesideATofuFileOfTheOtherSyntax(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{files: map[string]string{
		"modules/vpc/x.tf.json":   `{"variable": {"from_x_tf_json": {}}}`,
		"modules/vpc/x.tofu":      `variable "from_x_tofu" {}`,
		"modules/vpc/y.tf":        `variable "from_y_tf" {}`,
		"modules/vpc/y.tofu.json": `{"variable": {"from_y_tofu_json": {}}}`,
	}})

	_, err := f.sync(syncInput)

	require.NoError(t, err)
	require.Len(t, f.store.variables, 1)
	assert.Equal(t, []domain.TemplateVariable{
		{Name: "from_x_tf_json", Required: true},
		{Name: "from_x_tofu", Required: true},
		{Name: "from_y_tf", Required: true},
		{Name: "from_y_tofu_json", Required: true},
	}, f.store.variables[0])
}

// Only a file takes a file's place: beside a directory named main.tofu, tofu
// read main.tf's region as required.
func TestSyncTemplateReadsATfFileBesideADirectoryNamedLikeItsTofuForm(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{files: map[string]string{
		"modules/vpc/main.tf":          `variable "region" {}`,
		"modules/vpc/main.tofu/README": "not configuration\n",
	}})

	_, err := f.sync(syncInput)

	require.NoError(t, err)
	require.Len(t, f.store.variables, 1)
	assert.Equal(t, []domain.TemplateVariable{{Name: "region", Required: true}}, f.store.variables[0])
}

// tofu skips hidden files, whatever their extension: it read visible alone.
func TestSyncTemplateIgnoresHiddenFiles(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{files: map[string]string{
		"modules/vpc/main.tf":      `variable "visible" {}`,
		"modules/vpc/.hidden.tf":   `variable "hidden" {}`,
		"modules/vpc/.x.tofu":      `variable "hidden_tofu" {}`,
		"modules/vpc/.y.tf.json":   `{"variable": {"hidden_json": {}}}`,
		"modules/vpc/.override.tf": `variable "visible" { default = "a" }`,
	}})

	_, err := f.sync(syncInput)

	require.NoError(t, err)
	require.Len(t, f.store.variables, 1)
	assert.Equal(t, []domain.TemplateVariable{{Name: "visible", Required: true}}, f.store.variables[0])
}

// An override file's block replaces each attribute it sets and keeps the
// rest; a default, even null, makes the variable optional. tofu read: name
// keeps its description and turns sensitive; region takes the new
// description and a default; size becomes a string; token is no longer
// sensitive; zone is optional.
func TestSyncTemplateMergesAnOverrideFileIntoTheVariablesItNames(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{files: map[string]string{
		"modules/vpc/main.tf": `
variable "region" {
  type        = string
  description = "Where it lives"
}
variable "token" {
  type      = string
  sensitive = true
}
variable "size" {
  type    = number
  default = 1
}
variable "name" {
  description = "Kept"
}
variable "zone" {}`,
		"modules/vpc/override.tf": `
variable "region" {
  description = "Overridden"
  default     = "eu-west-1"
}
variable "token" {
  sensitive = false
}
variable "size" {
  type = string
}
variable "zone" {
  default = null
}`,
		"modules/vpc/other_override.tf": `variable "name" { sensitive = true }`,
	}})

	_, err := f.sync(syncInput)

	require.NoError(t, err)
	require.Len(t, f.store.variables, 1)
	assert.Equal(t, []domain.TemplateVariable{
		{Name: "name", Description: "Kept", Required: true, Sensitive: true},
		{Name: "region", TypeExpression: "string", Description: "Overridden", HasDefault: true},
		{Name: "size", TypeExpression: "string", HasDefault: true},
		{Name: "token", TypeExpression: "string", Required: true},
		{Name: "zone", HasDefault: true},
	}, f.store.variables[0])
}

// Override files merge in name order, a_override.tf, override.tf,
// z_override.tf: tofu read the last description and override.tf's type.
func TestSyncTemplateMergesOverrideFilesInNameOrder(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{files: map[string]string{
		"modules/vpc/main.tf":         `variable "region" { description = "base" }`,
		"modules/vpc/z_override.tf":   `variable "region" { description = "from z_override" }`,
		"modules/vpc/override.tf":     `variable "region" {` + "\n" + `description = "from override"` + "\n" + `type = number` + "\n}",
		"modules/vpc/a_override.tf":   `variable "region" { description = "from a_override" }`,
		"modules/vpc/b_override.tofu": `variable "region" { description = "from b_override" }`,
	}})

	_, err := f.sync(syncInput)

	require.NoError(t, err)
	require.Len(t, f.store.variables, 1)
	assert.Equal(t, []domain.TemplateVariable{
		{Name: "region", TypeExpression: "number", Description: "from z_override", Required: true},
	}, f.store.variables[0])
}

// An override file may be in any of the four forms. tofu read region as a
// sensitive, required string and zone as optional.
func TestSyncTemplateMergesOverrideFilesInJSONAndTofuForms(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{files: map[string]string{
		"modules/vpc/main.tf":                 `variable "region" {}` + "\n" + `variable "zone" {}`,
		"modules/vpc/region_override.tf.json": `{"variable": {"region": {"type": "string", "sensitive": true}}}`,
		"modules/vpc/zone_override.tofu.json": `{"variable": {"zone": {"default": "a"}}}`,
	}})

	_, err := f.sync(syncInput)

	require.NoError(t, err)
	require.Len(t, f.store.variables, 1)
	assert.Equal(t, []domain.TemplateVariable{
		{Name: "region", TypeExpression: "string", Required: true, Sensitive: true},
		{Name: "zone", HasDefault: true},
	}, f.store.variables[0])
}

// override.tofu takes override.tf's place as a .tofu file takes its .tf
// namesake's: tofu read region with the base description and a default.
func TestSyncTemplateReadsAnOverrideTofuFileInsteadOfItsTfNamesake(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{files: map[string]string{
		"modules/vpc/main.tf":       `variable "region" { description = "base" }`,
		"modules/vpc/override.tf":   `variable "region" { description = "from override.tf" }`,
		"modules/vpc/override.tofu": `variable "region" { default = "eu-west-1" }`,
	}})

	_, err := f.sync(syncInput)

	require.NoError(t, err)
	require.Len(t, f.store.variables, 1)
	assert.Equal(t, []domain.TemplateVariable{
		{Name: "region", Description: "base", HasDefault: true},
	}, f.store.variables[0])
}

// tofu refuses it: "Missing base variable declaration to override".
func TestSyncTemplateRefusesAnOverrideOfAVariableNoPrimaryFileDeclares(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{files: map[string]string{
		"modules/vpc/main.tf":     `variable "region" {}`,
		"modules/vpc/override.tf": `variable "zone" { default = "a" }`,
	}})

	_, err := f.sync(syncInput)

	assert.Equal(t, `infer template variables: override.tf variable "zone": no primary file declares it, so there is nothing to override`, invalidBecause(t, err))
	assert.Empty(t, f.store.revisions)
}

// tofu refuses it: "Can't override validation blocks".
func TestSyncTemplateRefusesAValidationBlockInAnOverrideFile(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{files: map[string]string{
		"modules/vpc/main.tf": `variable "name" {}`,
		"modules/vpc/override.tf": `
variable "name" {
  validation {
    condition     = length(var.name) > 0
    error_message = "name is required"
  }
}`,
	}})

	_, err := f.sync(syncInput)

	assert.Equal(t, `infer template variables: override.tf variable "name": override files cannot override "validation" blocks`, invalidBecause(t, err))
	assert.Empty(t, f.store.revisions)
}

// @openspec ui/registered-template#what-it-is-called
// @openspec ui/registered-template#what-it-is-for
func TestSyncTemplateReadsNameDescriptionAndTagsFromTemplateYAML(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{files: map[string]string{
		"modules/vpc/main.tf": ``,
		"modules/vpc/template.yaml": "name: '  Network  '\ndescription: ' A VPC. '\n" +
			"tags: [' net', aws, net, '']\n",
	}})

	_, err := f.sync(syncInput)

	require.NoError(t, err)
	require.Len(t, f.store.revisions, 1)
	revision := f.store.revisions[0]
	assert.Equal(t, "Network", revision.Name)
	assert.Equal(t, "A VPC.", revision.Description)
	assert.Equal(t, []string{"net", "aws"}, revision.Tags)
}

// The template is untrusted: a root committed as a symlink is refused rather
// than followed, even to a directory inside the clone.
func TestSyncTemplateRefusesARootCommittedAsASymlink(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{
		files: map[string]string{"real/main.tf": `variable "x" {}`},
		links: map[string]string{"modules/vpc": "../real"},
	})

	_, err := f.sync(syncInput)

	assert.Equal(t, `root path "modules/vpc": is a symbolic link`, invalidBecause(t, err))
	assert.Empty(t, f.store.revisions)
}

// A .tf file linked to a file on the api host must fail to read, or the host
// file's contents would reach the sync's error summary or its variables.
func TestSyncTemplateCannotReadAFileLinkedOutsideTheClone(t *testing.T) {
	host := filepath.Join(t.TempDir(), "host.tf")
	require.NoError(t, os.WriteFile(host, []byte(`variable "from_the_host" {}`), 0o600))
	f := newSyncFixture(t, &fakeGit{links: map[string]string{"modules/vpc/main.tf": host}})

	_, err := f.sync(syncInput)

	assert.NotContains(t, invalidBecause(t, err), "from_the_host")
	assert.Empty(t, f.store.revisions)
}

// The same for template.yaml, whose name and description are shown to users.
func TestSyncTemplateCannotReadATemplateYAMLLinkedOutsideTheClone(t *testing.T) {
	host := filepath.Join(t.TempDir(), "template.yaml")
	require.NoError(t, os.WriteFile(host, []byte("name: from_the_host\n"), 0o600))
	f := newSyncFixture(t, &fakeGit{
		files: map[string]string{"modules/vpc/main.tf": ``},
		links: map[string]string{"modules/vpc/template.yaml": host},
	})

	_, err := f.sync(syncInput)

	assert.NotContains(t, invalidBecause(t, err), "from_the_host")
	assert.Empty(t, f.store.revisions)
}

// The api reads a template's files into its own memory, and git packs a file
// of one repeated byte to almost nothing at any size, so a repository can
// check out more than the api has: each read is capped.
func TestSyncTemplateRefusesATemplateYAMLOverOneMiB(t *testing.T) {
	// A YAML comment one byte past 1 MiB (1048576 bytes).
	f := newSyncFixture(t, &fakeGit{files: map[string]string{
		"modules/vpc/main.tf":       ``,
		"modules/vpc/template.yaml": "#" + strings.Repeat("x", 1<<20),
	}})

	_, err := f.sync(syncInput)

	assert.Equal(t, "read template metadata: template.yaml is over 1 MiB", invalidBecause(t, err))
	assert.Empty(t, f.store.revisions)
}

func TestSyncTemplateReadsATemplateYAMLOfExactlyOneMiB(t *testing.T) {
	// 14 bytes of name, then a comment that fills it to 1048576.
	f := newSyncFixture(t, &fakeGit{files: map[string]string{
		"modules/vpc/main.tf":       ``,
		"modules/vpc/template.yaml": "name: Network\n#" + strings.Repeat("x", 1<<20-15),
	}})

	_, err := f.sync(syncInput)

	require.NoError(t, err)
	require.Len(t, f.store.revisions, 1)
	assert.Equal(t, "Network", f.store.revisions[0].Name)
}

// Every file tofu reads counts, an override file's too: without any one of
// these four the rest come to under 8 MiB.
func TestSyncTemplateRefusesTheFilesTofuReadsOverTenMiBTogether(t *testing.T) {
	// Two HCL comments of 2.5 MiB and a byte, and two JSON comments of
	// 2.5 MiB and the 9 bytes of {"//":""}: 20 bytes past 10 MiB.
	filler := strings.Repeat("x", 5<<19)
	f := newSyncFixture(t, &fakeGit{files: map[string]string{
		"modules/vpc/a.tf":               "#" + filler,
		"modules/vpc/b.tf.json":          `{"//":"` + filler + `"}`,
		"modules/vpc/c.tofu":             "#" + filler,
		"modules/vpc/override.tofu.json": `{"//":"` + filler + `"}`,
	}})

	_, err := f.sync(syncInput)

	assert.Equal(t, "infer template variables: the .tf, .tf.json, .tofu and .tofu.json files are over 10 MiB together", invalidBecause(t, err))
	assert.Empty(t, f.store.revisions)
}

// tofu refuses these too.
func TestSyncTemplateRefusesANullWhereAValueIsNeeded(t *testing.T) {
	for attribute, value := range map[string]string{"description": `true ? null : "x"`, "sensitive": `true ? null : false`} {
		t.Run(attribute, func(t *testing.T) {
			f := newSyncFixture(t, &fakeGit{files: map[string]string{"modules/vpc/main.tf": "variable \"v\" {\n  " + attribute + " = " + value + "\n}\n"}})

			_, err := f.sync(syncInput)

			assert.Equal(t, `infer template variables: main.tf variable "v": `+attribute+`: must not be null`, invalidBecause(t, err))
		})
	}
}

// Postgres stores no NUL, and no name this long where it has to find it. A
// sync that couldn't be recorded would be tried again at every look.
//
// @openspec backend/templates/catalogue#a-commit-that-cant-be-used
func TestSyncTemplateRefusesWhatCannotBeStored(t *testing.T) {
	long := strings.Repeat("a", 1025)
	cases := map[string]struct {
		files map[string]string
		want  string
	}{
		"a NUL in a variable's name": {
			map[string]string{"modules/vpc/main.tf.json": `{"variable": {"v\u0000": {}}}`}, "variable \"v\\x00\": its name isn't valid",
		},
		"a NUL in a type": {
			map[string]string{"modules/vpc/main.tf.json": `{"variable": {"v": {"type": "string\u0000"}}}`}, `variable "v": its type holds a NUL character`,
		},
		"a name too long": {
			map[string]string{"modules/vpc/main.tf": `variable "` + long + `" {}`}, `variable "` + long + `": its name isn't valid`,
		},
		"a NUL in the template's name":        {map[string]string{"modules/vpc/template.yaml": `name: "a\0b"`}, "read template metadata: template.yaml holds a NUL character"},
		"a NUL in the template's description": {map[string]string{"modules/vpc/template.yaml": `description: "a\0b"`}, "read template metadata: template.yaml holds a NUL character"},
		"a NUL in a tag":                      {map[string]string{"modules/vpc/template.yaml": `tags: ["a\0b"]`}, "read template metadata: template.yaml holds a NUL character"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := newSyncFixture(t, &fakeGit{files: c.files})

			_, err := f.sync(syncInput)

			assert.Equal(t, c.want, invalidBecause(t, err))
		})
	}
}

// HCL allows one there, and nothing depends on it.
func TestSyncTemplateLeavesANULOutOfADescription(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{files: map[string]string{"modules/vpc/main.tf": "variable \"v\" {\n  description = \"a\\u0000b\"\n}\n"}})

	_, err := f.sync(syncInput)

	require.NoError(t, err)
	assert.Equal(t, "ab", f.store.variables[0][0].Description)
}

// yaml quotes the value it can't use in its error.
func TestSyncTemplatesReasonCanAlwaysBeStored(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{files: map[string]string{"modules/vpc/template.yaml": `tags: "a\0b"`}})

	_, err := f.sync(syncInput)

	reason := invalidBecause(t, err)
	assert.Contains(t, reason, "cannot unmarshal")
	assert.NotContains(t, reason, "\x00")
}

// 99 Japanese characters and an extension are a name macOS allows and Linux
// doesn't: no retry can check it out. Each libc has words of its own for it.
//
// @openspec backend/templates/catalogue#a-commit-that-cant-be-used
func TestSyncTemplateOfAFileNameTooLongIsInvalid(t *testing.T) {
	for _, words := range []string{"Filename too long", "File name too long"} {
		t.Run(words, func(t *testing.T) {
			f := newSyncFixture(t, &fakeGit{cloneErr: errors.New("exit status 128"), cloneOutput: "Cloning into '%s'...\nerror: unable to create file docs/x.md: " + words + "\nfatal: unable to checkout working tree\n"})

			_, err := f.sync(syncInput)

			assert.Contains(t, invalidBecause(t, err), words)
			assert.Empty(t, invalidCode(t, err))
		})
	}
}

// Temporal carries the reason, and ends a workflow given more than it takes:
// the sync would say nothing, and be started again at every look.
func TestSyncTemplateGivesAReasonOfBoundedLength(t *testing.T) {
	name := strings.Repeat("<", 400_000)
	f := newSyncFixture(t, &fakeGit{files: map[string]string{"modules/vpc/main.tf": `variable "` + name + `" {}` + "\n" + `variable "` + name + `" {}`}})

	_, err := f.sync(syncInput)

	reason := invalidBecause(t, err)
	assert.Contains(t, reason, "duplicate variable")
	assert.LessOrEqual(t, len(reason), 4_000)
}

// The api parses a variable's type again whenever someone saves values.
func TestSyncTemplateRefusesATypeOver64KiB(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{files: map[string]string{
		"modules/vpc/main.tf": "variable \"v\" {\n  type = object({" + strings.Repeat("a = string,", 6_000) + "})\n}\n",
	}})

	_, err := f.sync(syncInput)

	assert.Equal(t, `variable "v": its type is over 64 KiB`, invalidBecause(t, err))
	assert.Equal(t, domain.TemplateSyncModuleInvalid, invalidCode(t, err))
}

// @openspec ui/registered-template#a-commit-that-cant-be-read
func TestSyncTemplateRefusesAVariableDeclaredTwice(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{files: map[string]string{
		"modules/vpc/a.tf": `variable "region" {}`,
		"modules/vpc/b.tf": `variable "region" {}`,
	}})

	_, err := f.sync(syncInput)

	assert.Equal(t, `infer template variables: duplicate variable "region"`, invalidBecause(t, err))
	assert.Empty(t, f.store.revisions)
}

func TestSyncTemplateWithoutATemplateIsInvalidAndClonesNothing(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{})
	input := syncInput
	input.TemplateID = ""

	_, err := f.sync(input)

	assert.Equal(t, "sync names no template to write into", invalidBecause(t, err))
	assert.Zero(t, f.git.clones)
}

func TestSyncTemplateOfARootOutsideTheRepositoryIsInvalidAndClonesNothing(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{})
	input := syncInput
	input.RootPath = "../other"

	_, err := f.sync(input)

	assert.Equal(t, `root path "../other" must stay within the repository`, invalidBecause(t, err))
	assert.Zero(t, f.git.clones)
}

func TestSyncTemplateOfARepositoryNameGitHubWouldRefuseIsInvalidAndClonesNothing(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{})
	input := syncInput
	input.RepoName = "infra/other"

	_, err := f.sync(input)

	assert.Equal(t, `repository name "infra/other" is not a valid GitHub name`, invalidBecause(t, err))
	assert.Zero(t, f.git.clones)
}

// The api's own disk is no fault of the template's: a retry may find room.
func TestSyncTemplateRetriesWhenItCannotMakeItsWorkspace(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{})
	f.tempRoot = filepath.Join(t.TempDir(), "missing")

	_, err := f.sync(syncInput)

	requireRetried(t, err)
}

// The api host's paths are no business of the person reading why the sync
// failed: ENOENT's words alone, not the temp directory it could not make.
func TestSyncTemplateThatCannotMakeItsWorkspaceNamesNoServerPath(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{})
	f.tempRoot = filepath.Join(t.TempDir(), "missing")

	_, err := f.sync(syncInput)

	assert.EqualError(t, err, "create template sync workspace: no such file or directory")
}

// git reported a clone it did not leave behind: the api's fault, not the
// template's.
func TestSyncTemplateRetriesWhenItCannotOpenTheClone(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{})

	_, err := f.sync(syncInput)

	requireRetried(t, err)
}

func TestSyncTemplateRetriesWhenTheStoreFails(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{files: map[string]string{"modules/vpc/main.tf": ``}})
	f.store.err = errors.New("connection refused")

	_, err := f.sync(syncInput)

	requireRetried(t, err)
}

// Retrying can only fail the same way, so a deleted template is an outcome.
func TestSyncTemplateOfADeletedTemplateIsInvalid(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{files: map[string]string{"modules/vpc/main.tf": ``}})
	f.store.err = fmt.Errorf("template-1: %w", os.ErrNotExist)

	_, err := f.sync(syncInput)

	assert.Equal(t, "template was deleted", invalidBecause(t, err))
}

// Why a sync failed is shown to the user; the server's temp directory is no
// business of theirs.
func TestSyncTemplateMessagesNeverCarryTheServersTempPath(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{cloneErr: errExit128})

	_, err := f.sync(syncInput)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "could not create work tree dir '.'")
	assert.NotContains(t, err.Error(), f.tempRoot)
}

// A clone that failed while the token lookup was failing too is
// infrastructure: it spends one of Temporal's retries instead of ending the
// sync.
func TestSyncTemplateRetriesACloneThatFailedDuringATokenOutage(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{cloneErr: errExit128})
	f.tokens = tokenSource{err: errors.New("github: 503 Service Unavailable")}

	_, err := f.sync(syncInput)

	requireRetried(t, err)
	assert.ErrorContains(t, err, "likely transient, retry")
	assert.NotContains(t, err.Error(), f.tempRoot)
}

// The activity's message reads relative to the repository, but the error it
// rewrote stays beneath it as its cause, so Temporal can still find
// context.Canceled there; the person reading why the sync failed gets the
// message alone, never the cause naming the api's temporary clone (#889).
func TestASyncThatFailsAfterItsRetriesRecordsTheActivitysMessageAlone(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{cloneErr: errExit128})
	f.tokens = tokenSource{err: errors.New("github: 503 Service Unavailable")}

	f.syncThroughWorkflow(t, syncInput)

	require.NotEmpty(t, f.store.statuses)
	assert.Equal(t, domain.TemplateSyncStatusActivityInput{
		SyncID: "sync-1", TenantID: "tenant-1", Status: domain.TemplateSyncStateFailed,
		ErrorSummary: `clone repository acme/infra at "main": clone: exit status 128: ` +
			`fatal: could not create work tree dir '.': Permission denied; ` +
			`could not resolve a GitHub App token for acme/infra (github: 503 Service Unavailable), ` +
			`so this fetch was unauthenticated -- if the repository is private this is likely transient, retry`,
	}, f.store.statuses[len(f.store.statuses)-1])
}

// An uninstalled App is a standing condition no retry changes, so the sync
// ends, telling the user who can fix it.
func TestSyncTemplateIsInvalidWhenTheCloneFailsWithoutTheAppInstalled(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{cloneErr: errExit128, cloneOutput: gitRepoNotFoundUnauthenticated})
	f.tokens = tokenSource{err: githubapp.ErrAppNotInstalled}

	_, err := f.sync(syncInput)

	assert.Contains(t, invalidBecause(t, err), "ask an organization admin to install the App")
}

// What git 2.47.3 prints when a clone fails, captured from the api image's
// git (Alpine 3.21), run with the environment gitEnvironment sets; the
// golang image's git (Debian) printed the same. The clone's destination is
// %s, and the repository is renamed acme/infra.
const (
	// git clone --depth 1 --branch mian, of a repository with no branch or
	// tag mian: alike from GitHub and from a local bare repository.
	gitRefNotFound = "Cloning into '%s'...\n" +
		"warning: Could not find remote branch mian to clone.\n" +
		"fatal: Remote branch mian not found in upstream origin\n"
	// From GitHub without a credential, of a repository that does not
	// exist; GitHub answers a private one alike.
	gitRepoNotFoundUnauthenticated = "Cloning into '%s'...\n" +
		"remote: Repository not found.\n" +
		"fatal: Authentication failed for 'https://github.com/acme/infra.git/'\n"
	// From a server answering 404, as GitHub answers a token that cannot see
	// the repository.
	gitRepoNotFound = "Cloning into '%s'...\n" +
		"fatal: repository 'https://github.com/acme/infra.git/' not found\n"
	// From GitHub, sent a token it does not accept.
	gitTokenRefused = "Cloning into '%s'...\n" +
		"remote: Invalid username or token. Password authentication is not supported for Git operations.\n" +
		"fatal: Authentication failed for 'https://github.com/acme/infra.git/'\n"
	// With github.com pointed at a port nothing listens on, as in an outage.
	gitConnectionRefused = "Cloning into '%s'...\n" +
		"fatal: unable to access 'https://github.com/acme/infra.git/': Failed to connect to github.com port 443 after 0 ms: Could not connect to server\n"
)

var errExit128 = errors.New("exit status 128")

// syncOfMian is syncInput at a ref its repository lacks.
var syncOfMian = func() domain.TemplateSyncActivityInput {
	input := syncInput
	input.SourceRef = "mian"
	return input
}()

// The failures a person commonly causes, and can fix, carry a code a client
// words as a headline and a next step (#455). A clone's is read from what git
// printed.

// @openspec ui/register-template#no-such-branch-or-tag
// @openspec ui/registered-template#no-such-branch-or-tag
func TestSyncTemplateOfARefTheRepositoryLacksIsRefNotFound(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{cloneErr: errExit128, cloneOutput: gitRefNotFound})

	_, err := f.sync(syncOfMian)

	assert.Equal(t, domain.TemplateSyncRefNotFound, invalidCode(t, err))
}

// The cause comes from the step that failed: a branch missing from a public
// repository is no reason to send anyone to install the App (#455).
func TestSyncTemplateOfAMissingRefSaysWhatGitSaidAndNothingOfTheApp(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{cloneErr: errExit128, cloneOutput: gitRefNotFound})
	f.tokens = tokenSource{err: githubapp.ErrAppNotInstalled}

	_, err := f.sync(syncOfMian)

	assert.Equal(t, `clone repository acme/infra at "mian": clone: exit status 128: Cloning into '.'...`+"\n"+
		"warning: Could not find remote branch mian to clone.\n"+
		"fatal: Remote branch mian not found in upstream origin", invalidBecause(t, err))
}

// The repository answered, so a token lookup failing at the same time is
// beside the point: no retry brings the ref into being.
func TestSyncTemplateOfAMissingRefIsRefNotFoundEvenDuringATokenOutage(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{cloneErr: errExit128, cloneOutput: gitRefNotFound})
	f.tokens = tokenSource{err: errors.New("github: 503 Service Unavailable")}

	_, err := f.sync(syncOfMian)

	assert.Equal(t, domain.TemplateSyncRefNotFound, invalidCode(t, err))
}

// @openspec ui/register-template#a-repository-github-wont-show
// @openspec ui/registered-template#a-repository-github-wont-show
func TestSyncTemplateOfARepositoryGitHubWontShowWithoutACredentialIsRepoNotFound(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{cloneErr: errExit128, cloneOutput: gitRepoNotFoundUnauthenticated})

	_, err := f.sync(syncInput)

	assert.Equal(t, domain.TemplateSyncRepoNotFound, invalidCode(t, err))
}

// @openspec ui/register-template#a-repository-github-wont-show
// @openspec ui/registered-template#a-repository-github-wont-show
func TestSyncTemplateOfARepositoryTheAppsTokenCannotSeeIsRepoNotFound(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{cloneErr: errExit128, cloneOutput: gitRepoNotFound})
	f.tokens = tokenSource{token: "ghs_installationtoken"}

	_, err := f.sync(syncInput)

	assert.Equal(t, domain.TemplateSyncRepoNotFound, invalidCode(t, err))
}

// Sent with a token, an authentication failure is the token's, which says
// nothing about the repository: the next attempt asks for a new token.
func TestSyncTemplateRetriesACloneWhoseTokenGitHubRefused(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{cloneErr: errExit128, cloneOutput: gitTokenRefused})
	f.tokens = tokenSource{token: "ghs_installationtoken"}

	_, err := f.sync(syncInput)

	requireRetried(t, err)
}

// A clone failing for a cause the sync does not know, such as GitHub out of
// reach, says nothing about the template and may clear by itself (#916).
// @openspec backend/templates/catalogue#a-sync-that-failed-on-the-way
func TestSyncTemplateRetriesACloneThatCouldNotReachGitHub(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{cloneErr: errExit128, cloneOutput: gitConnectionRefused})

	_, err := f.sync(syncInput)

	requireRetried(t, err)
}

// The App is named only where it can be the cause: a repository GitHub would
// not show.
func TestSyncTemplateWithoutTheAppInstalledLeavesItOutOfACloneThatFailedForAnotherReason(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{cloneErr: errExit128})
	f.tokens = tokenSource{err: githubapp.ErrAppNotInstalled}

	_, err := f.sync(syncInput)

	require.Error(t, err)
	assert.NotContains(t, err.Error(), "GitHub App")
}

// @openspec ui/register-template#no-such-folder
// @openspec ui/registered-template#no-such-folder
func TestSyncTemplateOfARootPathTheCommitLacksIsRootPathNotFound(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{files: map[string]string{"modules/network/main.tf": ``}})

	_, err := f.sync(syncInput)

	assert.Equal(t, domain.TemplateSyncRootPathNotFound, invalidCode(t, err))
}

// A file is no directory to read a module from either.
func TestSyncTemplateOfARootPathNamingAFileIsRootPathNotFound(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{files: map[string]string{"modules/vpc": `variable "x" {}`}})

	_, err := f.sync(syncInput)

	assert.Equal(t, domain.TemplateSyncRootPathNotFound, invalidCode(t, err))
}

// @openspec ui/register-template#an-error-in-the-module
// @openspec ui/registered-template#an-error-in-the-module
func TestSyncTemplateOfAModuleThatDoesNotParseIsModuleInvalid(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{files: map[string]string{"modules/vpc/main.tf": `variable "region" {`}})

	_, err := f.sync(syncInput)

	assert.Equal(t, domain.TemplateSyncModuleInvalid, invalidCode(t, err))
}

// A commit no template can be read from gives nothing to install, and the sync
// is recorded invalid with what is wrong.
// @openspec backend/templates/catalogue#a-commit-that-cant-be-read
func TestAnInvalidSyncRecordsItsReasonAndNoRevision(t *testing.T) {
	repositories := map[string]struct {
		files  map[string]string
		reason string
	}{
		"no such folder":      {map[string]string{"modules/network/main.tf": ``}, `root path "modules/vpc": directory does not exist`},
		"an error in a file":  {map[string]string{"modules/vpc/main.tf": `variable "region" {`}, "infer template variables: main.tf: "},
		"a bad template.yaml": {map[string]string{"modules/vpc/main.tf": ``, "modules/vpc/template.yaml": "name: ["}, "read template metadata: "},
	}
	for name, repository := range repositories {
		t.Run(name, func(t *testing.T) {
			f := newSyncFixture(t, &fakeGit{files: repository.files})

			f.syncThroughWorkflow(t, syncInput)

			assert.Empty(t, f.store.revisions)
			require.NotEmpty(t, f.store.statuses)
			last := f.store.statuses[len(f.store.statuses)-1]
			assert.Equal(t, domain.TemplateSyncStateInvalid, last.Status)
			assert.Contains(t, last.ErrorSummary, repository.reason)
		})
	}
}

// template.yaml is openplan's, not the module's, and not among the common
// failures: the reason alone says what is wrong with it.
func TestSyncTemplateOfATemplateYAMLThatDoesNotParseHasNoCode(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{files: map[string]string{
		"modules/vpc/main.tf":       ``,
		"modules/vpc/template.yaml": "name: [",
	}})

	_, err := f.sync(syncInput)

	assert.Equal(t, domain.TemplateSyncErrorCode(""), invalidCode(t, err))
}

// The code crosses Temporal with the invalid template's error, and the
// workflow records it beside the reason.
func TestAnInvalidSyncRecordsItsCodeWithItsReason(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{cloneErr: errExit128, cloneOutput: gitRefNotFound})

	f.syncThroughWorkflow(t, syncOfMian)

	require.NotEmpty(t, f.store.statuses)
	assert.Equal(t, domain.TemplateSyncStatusActivityInput{
		SyncID: "sync-1", TenantID: "tenant-1", Status: domain.TemplateSyncStateInvalid,
		ErrorSummary: `clone repository acme/infra at "mian": clone: exit status 128: Cloning into '.'...` + "\n" +
			"warning: Could not find remote branch mian to clone.\n" +
			"fatal: Remote branch mian not found in upstream origin",
		ErrorCode: domain.TemplateSyncRefNotFound,
	}, f.store.statuses[len(f.store.statuses)-1])
}
