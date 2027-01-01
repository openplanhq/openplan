package domain_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/domain"
)

func TestValidGitHubName_AcceptsLettersDigitsHyphensUnderscoresAndDots(t *testing.T) {
	cases := []string{"openplan", "OpenPlan", "terraform-aws-vpc", "my_repo", "repo.v2", "a", "0", ".github", "..x"}
	for _, name := range cases {
		t.Run(name, func(t *testing.T) {
			assert.True(t, domain.ValidGitHubName(name))
		})
	}
}

func TestValidGitHubName_RefusesAnythingThatCouldChangeTheFetchedURL(t *testing.T) {
	// The name is spliced into https://github.com/<owner>/<repo>.git, so a
	// separator, a dot segment or URL syntax would point the clone elsewhere.
	cases := map[string]string{
		"empty":          "",
		"current dir":    ".",
		"parent dir":     "..",
		"slash":          "owner/repo",
		"backslash":      `owner\repo`,
		"space":          "my repo",
		"query":          "repo?x=1",
		"fragment":       "repo#x",
		"userinfo":       "user@host",
		"colon":          "host:22",
		"percent escape": "%2e%2e",
		"non-ASCII":      "répo",
		"newline":        "repo\n",
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			assert.False(t, domain.ValidGitHubName(input))
		})
	}
}

func TestCleanTemplateRootPath_ReturnsTrimmedCleanPath(t *testing.T) {
	cases := map[string]struct {
		input string
		want  string
	}{
		"plain":                     {input: "modules/vpc", want: "modules/vpc"},
		"surrounding whitespace":    {input: "  modules/vpc \n", want: "modules/vpc"},
		"trailing slash":            {input: "modules/vpc/", want: "modules/vpc"},
		"dot segments inside":       {input: "./modules/../modules/vpc", want: "modules/vpc"},
		"repository root":           {input: ".", want: "."},
		"up and back to root":       {input: "modules/..", want: "."},
		"directory named like dots": {input: "..modules", want: "..modules"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := domain.CleanTemplateRootPath(tc.input)

			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestCleanTemplateRootPath_RefusesBlankPath(t *testing.T) {
	cases := []string{"", "   ", "\t\n"}
	for _, input := range cases {
		t.Run(input, func(t *testing.T) {
			_, err := domain.CleanTemplateRootPath(input)

			assert.Error(t, err)
		})
	}
}

// Longer than any system's paths, and passed to a command as one argument.
func TestCleanTemplateRootPath_RefusesAPathOver4096Bytes(t *testing.T) {
	longest := strings.Repeat("a", 4096)
	_, err := domain.CleanTemplateRootPath(longest)
	require.NoError(t, err)

	_, err = domain.CleanTemplateRootPath(longest + "a")

	assert.Error(t, err)
}

func TestCleanTemplateRootPath_RefusesPathLeavingTheRepository(t *testing.T) {
	// The path is joined onto the checkout directory, so anything that cleans
	// to an absolute path or climbs above the root reads outside it.
	cases := map[string]string{
		"absolute":                  "/etc",
		"parent":                    "..",
		"under parent":              "../other",
		"climbs out after cleaning": "modules/../../other",
		"absolute with dot dots":    "/modules/../etc",
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := domain.CleanTemplateRootPath(input)

			assert.Error(t, err)
		})
	}
}

// @openspec ui/registered-template#no-name-of-its-own
func TestFallbackTemplateName_IsLastElementOfRootPath(t *testing.T) {
	cases := map[string]struct {
		rootPath string
		want     string
	}{
		"nested":         {rootPath: "modules/vpc", want: "vpc"},
		"trailing slash": {rootPath: "modules/vpc/", want: "vpc"},
		"single element": {rootPath: "network", want: "network"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.want, domain.FallbackTemplateName("terraform-aws", tc.rootPath))
		})
	}
}

// @openspec ui/registered-template#no-name-of-its-own
func TestFallbackTemplateName_IsRepositoryNameAtTheRoot(t *testing.T) {
	cases := []string{".", "", "/", "./"}
	for _, rootPath := range cases {
		t.Run(rootPath, func(t *testing.T) {
			assert.Equal(t, "terraform-aws", domain.FallbackTemplateName("terraform-aws", rootPath))
		})
	}
}

func TestTemplateRevisionStatus_Valid(t *testing.T) {
	cases := map[domain.TemplateRevisionStatus]bool{
		domain.TemplateRevisionPendingValidation: true,
		domain.TemplateRevisionValidating:        true,
		domain.TemplateRevisionActive:            true,
		domain.TemplateRevisionInvalid:           true,
		"":                                       false,
		"pending":                                false,
	}
	for status, want := range cases {
		t.Run(string(status), func(t *testing.T) {
			assert.Equal(t, want, status.Valid())
		})
	}
}

func TestTemplateSyncState_Valid(t *testing.T) {
	cases := map[domain.TemplateSyncState]bool{
		domain.TemplateSyncStatePending:   true,
		domain.TemplateSyncStateRunning:   true,
		domain.TemplateSyncStateCompleted: true,
		domain.TemplateSyncStateInvalid:   true,
		domain.TemplateSyncStateFailed:    true,
		// Stalled is a derived status, never a stored state.
		"stalled": false,
		"":        false,
	}
	for state, want := range cases {
		t.Run(string(state), func(t *testing.T) {
			assert.Equal(t, want, state.Valid())
		})
	}
}

func TestTemplateSyncStep_Valid(t *testing.T) {
	cases := map[domain.TemplateSyncStep]bool{
		domain.TemplateSyncStepSyncing: true,
		// The zero value is a sync that has not started a step: not recordable.
		"":        false,
		"cloning": false,
	}
	for step, want := range cases {
		t.Run(string(step), func(t *testing.T) {
			assert.Equal(t, want, step.Valid())
		})
	}
}

// requestedAt is a fixed request time; each StatusAt case reads the sync at an
// offset from it, so no test depends on the wall clock.
var requestedAt = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

func TestLatestTemplateSyncStatusAt_UnfinishedSyncInsideItsRetryBudgetIsSyncing(t *testing.T) {
	cases := map[string]domain.LatestTemplateSync{
		"pending just requested":   {Status: domain.TemplateSyncStatePending, RequestedAt: requestedAt},
		"running one second short": {Status: domain.TemplateSyncStateRunning, RequestedAt: requestedAt.Add(-30*time.Minute + time.Second)},
		"pending one second short": {Status: domain.TemplateSyncStatePending, RequestedAt: requestedAt.Add(-30*time.Minute + time.Second)},
	}
	for name, sync := range cases {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, domain.TemplateSyncSyncing, sync.StatusAt(requestedAt))
		})
	}
}

// @openspec ui/templates#a-sync-that-stalled
// @openspec ui/register-template#a-registration-that-stalled
// @openspec ui/registered-template#a-sync-that-stalled
func TestLatestTemplateSyncStatusAt_UnfinishedSyncFromThirtyMinutesOnIsStalled(t *testing.T) {
	// 30 minutes is TemplateSyncStallsAfter; the boundary itself reads stalled.
	cases := map[string]domain.LatestTemplateSync{
		"pending exactly at the limit": {Status: domain.TemplateSyncStatePending, RequestedAt: requestedAt.Add(-30 * time.Minute)},
		"running exactly at the limit": {Status: domain.TemplateSyncStateRunning, RequestedAt: requestedAt.Add(-30 * time.Minute)},
		"running a day later":          {Status: domain.TemplateSyncStateRunning, RequestedAt: requestedAt.Add(-24 * time.Hour)},
	}
	for name, sync := range cases {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, domain.TemplateSyncStalled, sync.StatusAt(requestedAt))
		})
	}
}

func TestLatestTemplateSyncStatusAt_FinishedSyncIgnoresAge(t *testing.T) {
	// Only an unfinished sync can stall; each of these was requested a day ago.
	cases := map[string]struct {
		sync domain.LatestTemplateSync
		want domain.TemplateSyncStatus
	}{
		"completed with a new revision": {
			sync: domain.LatestTemplateSync{Status: domain.TemplateSyncStateCompleted},
			want: domain.TemplateSyncSynced,
		},
		"completed on a known revision": {
			sync: domain.LatestTemplateSync{Status: domain.TemplateSyncStateCompleted, UpToDate: true},
			want: domain.TemplateSyncUpToDate,
		},
		"invalid": {sync: domain.LatestTemplateSync{Status: domain.TemplateSyncStateInvalid}, want: domain.TemplateSyncInvalid},
		"failed":  {sync: domain.LatestTemplateSync{Status: domain.TemplateSyncStateFailed}, want: domain.TemplateSyncFailed},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			tc.sync.RequestedAt = requestedAt.Add(-24 * time.Hour)

			assert.Equal(t, tc.want, tc.sync.StatusAt(requestedAt))
		})
	}
}

func TestLatestTemplateSyncStatusAt_StateOutsideTheConstraintReadsFailed(t *testing.T) {
	// The check constraint admits no other state; were one stored, failed is
	// the reading that asks for another sync rather than one that waits.
	cases := map[string]domain.LatestTemplateSync{
		"unknown":    {Status: "exploded", RequestedAt: requestedAt},
		"zero state": {RequestedAt: requestedAt},
	}
	for name, sync := range cases {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, domain.TemplateSyncFailed, sync.StatusAt(requestedAt))
		})
	}
}

func TestTemplate_SyncDue(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	head := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	older := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	sync := func(state domain.TemplateSyncState, ref, sha string, requested time.Duration) *domain.LatestTemplateSync {
		return &domain.LatestTemplateSync{Status: state, SourceRef: ref, ResolvedCommitSHA: sha, RequestedAt: now.Add(-requested)}
	}
	cases := []struct {
		name   string
		latest string
		sync   *domain.LatestTemplateSync
		want   bool
	}{
		{"never synced", "", nil, true},
		{"a sync is under way", older, sync(domain.TemplateSyncStatePending, "main", "", time.Minute), false},
		// Past TemplateSyncStallsAfter (30 minutes) nothing is coming back.
		{"a sync stalled", older, sync(domain.TemplateSyncStateRunning, "main", head, 31*time.Minute), true},
		{"head is the latest revision", head, sync(domain.TemplateSyncStateCompleted, "feat/x", older, time.Hour), false},
		{"head is synced", older, sync(domain.TemplateSyncStateCompleted, "main", head, time.Hour), false},
		{"head was found invalid", older, sync(domain.TemplateSyncStateInvalid, "main", head, time.Hour), false},
		{"head failed on infrastructure", older, sync(domain.TemplateSyncStateFailed, "main", head, time.Hour), true},
		{"an older commit is synced", older, sync(domain.TemplateSyncStateCompleted, "main", older, time.Hour), true},
		{"head came from another branch", older, sync(domain.TemplateSyncStateInvalid, "feat/x", head, time.Hour), true},
		{"a person's sync failed before resolving", older, sync(domain.TemplateSyncStateInvalid, "main", "", time.Hour), true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			template := domain.Template{SourceRef: "main", LatestCommitSHA: c.latest, LatestSync: c.sync}

			assert.Equal(t, c.want, template.SyncDue(head, now))
		})
	}
}
