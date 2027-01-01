package activities

// Internal: the api reads a template in a process of its own, started from its
// own binary. Here that binary is this test's, which TestMain turns into the
// reader when it is started as one, limits and all. So a template that brings
// its reader down shows that it brings down nothing else.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/domain"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == ReadTemplateSubcommand {
		os.Exit(ServeReadTemplate(os.Args[2:], os.Stdout, os.Stderr))
	}
	startKiB, _ = dataKiB()
	os.Exit(m.Run())
}

// startKiB is the memory this test's binary starts with, which a reader made
// from it does too. The race detector has a great deal of its own.
var startKiB uint64

// cloneOf is a folder on disk holding files, by path.
func cloneOf(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		path := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
	return dir
}

// described is a template whose one variable's description is the expression
// value.
func described(value string) map[string]string {
	return map[string]string{"web/main.tf": "variable \"v\" {\n  description = " + value + "\n}\n"}
}

func TestATemplateReadApartIsReadAsItIsHere(t *testing.T) {
	clone := cloneOf(t, map[string]string{
		"web/template.yaml": "name: Web\ndescription: Serves <it>\ntags: [a, b]\n",
		"web/main.tf":       "variable \"size\" {\n  type = object({ n = number })\n  default = { n = 1 }\n}\n" + module(`"../net"`),
		"net/main.tf":       ``,
	})

	apart, err := newTemplateReader().read(t.Context(), clone, "web", "infra")

	require.NoError(t, err)
	assert.Equal(t, templateContents{
		Metadata:  parsedTemplateMetadata{Name: "Web", Description: "Serves <it>", Tags: []string{"a", "b"}},
		Variables: []domain.TemplateVariable{{Name: "size", TypeExpression: "object({ n = number })", HasDefault: true}},
		Folders:   []string{"web", "net"},
	}, apart)
}

func TestATemplateReadApartSaysWhatIsWrongWithIt(t *testing.T) {
	clone := cloneOf(t, map[string]string{"web/main.tf": "variable \"a\" {}\nvariable \"a\" {}\n"})

	_, err := newTemplateReader().read(t.Context(), clone, "web", "infra")

	assert.Equal(t, &invalidSync{code: domain.TemplateSyncModuleInvalid, message: `infer template variables: duplicate variable "a"`}, err)
}

// Each of these asks for more than a reader may take.
func TestATemplateThatStopsItsReaderIsInvalid(t *testing.T) {
	list := "[" + strings.Repeat("1,", 1000) + "]"
	deep := strings.Repeat("(", 200_000)
	cases := map[string]map[string]string{
		"a list of a billion":            described("[for a in " + list + " : [for b in " + list + " : [for c in " + list + " : \"xxxxxxxx\"]]][0]"),
		"an expression nested too deep":  described(deep),
		"blocks nested too deep":         {"web/main.tf": strings.Repeat("a {\n", 200_000)},
		"JSON nested too deep":           {"web/main.tf.json": strings.Repeat("[", 1_000_000)},
		"a type nested too deep in JSON": {"web/main.tf.json": `{"variable": {"v": {"type": "` + strings.Repeat("(", 12_000) + `"}}}`},
		"too deep in a module it uses":   {"web/main.tf": module(`"../net"`), "net/main.tf": "x = " + deep},
	}
	for name, files := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := newTemplateReader().read(t.Context(), cloneOf(t, files), "web", "infra")

			assert.Equal(t, &invalidSync{code: domain.TemplateSyncModuleInvalid, message: "the template's files take too much memory to read"}, err)
		})
	}
}

func TestATemplateThatTakesTooLongToReadIsInvalid(t *testing.T) {
	// A billion steps that keep nothing.
	list := "[" + strings.Repeat("1,", 1000) + "]"
	clone := cloneOf(t, described("[for a in "+list+" : a if [for b in "+list+" : b if [for c in "+list+" : c if false] == 1] == 1] == 1"))
	reader := newTemplateReader()
	reader.timeout = 2 * time.Second

	_, err := reader.read(t.Context(), clone, "web", "infra")

	assert.Equal(t, &invalidSync{code: domain.TemplateSyncModuleInvalid, message: "the template's files take too long to read"}, err)
}

// What the api keeps and serves comes from the reader.
func TestATemplateThatSaysTooMuchIsInvalid(t *testing.T) {
	// The answer is JSON, which writes each of these as six bytes: 9 MiB.
	clone := cloneOf(t, described(`"`+strings.Repeat("<", 3<<19)+`"`))
	reader := newTemplateReader()
	// Under the race detector, reading one string this long takes seconds.
	reader.timeout = time.Minute

	_, err := reader.read(t.Context(), clone, "web", "infra")

	assert.Equal(t, &invalidSync{code: domain.TemplateSyncModuleInvalid, message: "the template's variables and metadata are over 8 MiB"}, err)
}

// scripted is a reader whose process is the shell script given, which finds
// this test's binary in $READER.
func scripted(t *testing.T, script string) *templateReader {
	t.Helper()
	binary, err := os.Executable()
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "reader")
	require.NoError(t, os.WriteFile(path, []byte("#!/bin/sh\nREADER="+binary+"\n"+script+"\n"), 0o700)) //nolint:gosec // a script has to be executable
	reader := newTemplateReader()
	reader.executable = func() (string, error) { return path, nil }
	return reader
}

// What ends a reader from outside, or keeps it from reading, says nothing of
// the template: the sync is tried again.
func TestAReaderEndedForAnotherReasonIsNotTheTemplatesFault(t *testing.T) {
	cases := map[string]struct{ script, says string }{
		"killed":       {"kill -9 $$", "read the template: signal: killed"},
		"couldn't run": {"echo 'no such clone' >&2; exit 1", "read the template: exit status 1: no such clone"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := scripted(t, c.script).read(t.Context(), t.TempDir(), "web", "infra")

			require.EqualError(t, err, c.says)
			_, invalid := errors.AsType[*invalidSync](err)
			assert.False(t, invalid)
		})
	}
}

// Trying again would end the same way, and the module has nothing to fix.
func TestAReaderThatPanicsIsOpenplansFault(t *testing.T) {
	_, err := scripted(t, "echo 'panic: value is null' >&2; exit 2").read(t.Context(), t.TempDir(), "web", "infra")

	assert.Equal(t, &invalidSync{message: "openplan can't read the template's files"}, err)
}

func TestAReaderEndsWithItsSync(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	reader := scripted(t, "exec sleep 60")
	time.AfterFunc(200*time.Millisecond, cancel)
	start := time.Now()

	_, err := reader.read(ctx, t.TempDir(), "web", "infra")

	require.ErrorIs(t, err, context.Canceled)
	assert.Less(t, time.Since(start), 5*time.Second)
}

// Someone can have limited the api's own processes already.
func TestAReaderKeepsALowerLimitItWasGiven(t *testing.T) {
	// Less than the reader would take, and it can't raise it again.
	reader := scripted(t, fmt.Sprintf(`ulimit -d %d; exec "$READER" "$@"`, startKiB+200_000))

	contents, err := reader.read(t.Context(), cloneOf(t, described(`"x"`)), "web", "infra")

	require.NoError(t, err)
	assert.Equal(t, "x", contents.Variables[0].Description)
}

func TestAReaderThatCannotStartSaysNothingOfTheTemplate(t *testing.T) {
	reader := newTemplateReader()
	reader.executable = func() (string, error) { return filepath.Join(t.TempDir(), "gone"), nil }

	_, err := reader.read(t.Context(), cloneOf(t, described(`"x"`)), "web", "infra")

	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestAReaderReadsOneTemplateAfterAnother(t *testing.T) {
	reader := newTemplateReader()
	clone := cloneOf(t, described(`"x"`))

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()

	for range 2 {
		_, err := reader.read(ctx, clone, "web", "infra")
		require.NoError(t, err)
	}
}

// The api's environment holds its keys and its database's password.
func TestAReaderIsGivenNothingOfTheAPIs(t *testing.T) {
	t.Setenv("POSTGRES_URL", "postgres://openplan:secret@db/openplan")

	_, err := scripted(t, `echo "has [$POSTGRES_URL]" >&2; exit 1`).read(t.Context(), t.TempDir(), "web", "infra")

	assert.EqualError(t, err, "read the template: exit status 1: has []")
}

// What readers take together is what one may.
func TestTemplatesAreReadOneAtATime(t *testing.T) {
	reader := newTemplateReader()
	reader.turn <- struct{}{}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()

	_, err := reader.read(ctx, cloneOf(t, described(`"x"`)), "web", "infra")

	require.ErrorIs(t, err, context.DeadlineExceeded)
}

// @openspec backend/templates/catalogue#a-commit-that-cant-be-read
func TestSyncTemplateThatStopsItsReaderIsInvalid(t *testing.T) {
	f := newSyncFixture(t, &fakeGit{files: map[string]string{"modules/vpc/main.tf": "x = " + strings.Repeat("(", 200_000)}})
	activities := f.activities()
	// As the api has it.
	activities.readTemplate = NewTemplateSyncActivities(f.store).readTemplate

	var err error
	logged := loggedBy(t, func() { _, err = activities.SyncTemplate(t.Context(), syncInput) })

	assert.Equal(t, "the template's files take too much memory to read", invalidBecause(t, err))
	assert.Contains(t, logged, "a template stopped the process reading it")
	assert.Contains(t, logged, "template_id=template-1")
	assert.Equal(t, domain.TemplateSyncModuleInvalid, invalidCode(t, err))
	assert.Empty(t, f.store.revisions)
}
