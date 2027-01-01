package runner_test

// The content hash is what git says of a folder, so these run real git on real
// repositories: what it lists, and how it reads a path, are git's own and a
// fake would only repeat what we believe of them.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/runner"
)

// repository is a git repository on disk.
type repository struct {
	t   *testing.T
	dir string
}

// newRepository has one commit, of two templates, a folder inside one of them,
// a shared module, and a folder named like one of git's patterns.
func newRepository(t *testing.T) repository {
	t.Helper()
	repo := repository{t: t, dir: t.TempDir()}
	repo.git("init", "--quiet", "--initial-branch=main")
	for _, name := range []string{"apps/a/main.tf", "apps/a/mod/main.tf", "apps/b/main.tf", "shared/main.tf", ":(glob)x/main.tf", "README.md"} {
		repo.write(name, "one\n")
	}
	repo.commit()
	return repo
}

func (repo repository) git(args ...string) {
	repo.t.Helper()
	command := exec.Command("git", append([]string{"-C", repo.dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
	output, err := command.CombinedOutput()
	require.NoError(repo.t, err, string(output))
}

func (repo repository) write(name, content string) {
	repo.t.Helper()
	path := filepath.Join(repo.dir, name)
	require.NoError(repo.t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(repo.t, os.WriteFile(path, []byte(content), 0o600))
}

// commit commits the work tree as it is.
func (repo repository) commit() {
	repo.t.Helper()
	repo.git("add", "--all")
	repo.git("commit", "--quiet", "--message=change")
}

// hash is the content hash of folders at the last commit.
func (repo repository) hash(folders ...string) string {
	repo.t.Helper()
	hash, err := runner.NewLocalGitRunner().ContentHash(context.Background(), repo.dir, folders)
	require.NoError(repo.t, err)
	return hash
}

func TestContentHashStaysWhenAnotherFolderChanges(t *testing.T) {
	repo := newRepository(t)
	before := repo.hash("apps/a")

	repo.write("apps/b/main.tf", "two\n")
	repo.commit()

	assert.Equal(t, before, repo.hash("apps/a"))
}

// @openspec backend/templates/catalogue#a-change-in-its-folder
func TestContentHashChangesWithAnythingInTheFolder(t *testing.T) {
	changes := map[string]func(repository){
		"a file's content": func(repo repository) { repo.write("apps/a/main.tf", "two\n") },
		"a new file":       func(repo repository) { repo.write("apps/a/README.md", "one\n") },
		"a file fewer":     func(repo repository) { repo.git("rm", "--quiet", "apps/a/main.tf") },
		"another name":     func(repo repository) { repo.git("mv", "apps/a/main.tf", "apps/a/net.tf") },
		"a file made executable": func(repo repository) {
			require.NoError(repo.t, os.Chmod(filepath.Join(repo.dir, "apps", "a", "main.tf"), 0o700))
		},
		"a file further down": func(repo repository) { repo.write("apps/a/mod/main.tf", "two\n") },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			repo := newRepository(t)
			before := repo.hash("apps/a")

			change(repo)
			repo.commit()

			assert.NotEqual(t, before, repo.hash("apps/a"))
		})
	}
}

func TestContentHashComesBackWhenAChangeIsUndone(t *testing.T) {
	repo := newRepository(t)
	before := repo.hash("apps/a")
	repo.write("apps/a/main.tf", "two\n")
	repo.commit()

	repo.write("apps/a/main.tf", "one\n")
	repo.commit()

	assert.Equal(t, before, repo.hash("apps/a"))
}

func TestContentHashCoversEveryFolderGiven(t *testing.T) {
	cases := map[string]struct {
		folders []string
		changed string
	}{
		"beside each other": {[]string{"apps/a", "shared"}, "shared/main.tf"},
		// git lists the outer folder's entries in place of the folder itself.
		"one inside another": {[]string{"apps/a", "apps/a/mod"}, "apps/a/main.tf"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			repo := newRepository(t)
			before := repo.hash(c.folders...)

			repo.write(c.changed, "two\n")
			repo.commit()

			assert.NotEqual(t, before, repo.hash(c.folders...))
		})
	}
}

func TestContentHashOfTheRootCoversTheRepository(t *testing.T) {
	repo := newRepository(t)
	before := repo.hash(".")

	repo.write("apps/b/main.tf", "two\n")
	repo.commit()

	assert.NotEqual(t, before, repo.hash("."))
}

// The name is the template author's. Read as a pattern, this one would match
// a folder named x, which isn't there, and never change.
func TestContentHashReadsAFolderNamedLikeAPatternAsItself(t *testing.T) {
	repo := newRepository(t)
	before := repo.hash(":(glob)x")

	repo.write(":(glob)x/main.tf", "two\n")
	repo.commit()

	assert.NotEqual(t, before, repo.hash(":(glob)x"))
}

func TestContentHashIgnoresTheOrderOfTheFolders(t *testing.T) {
	repo := newRepository(t)

	assert.Equal(t, repo.hash("apps/a", "shared"), repo.hash("shared", "apps/a"))
}

// A sync clones one commit, so nothing may be asked of the ones before it.
func TestContentHashWorksOnAShallowClone(t *testing.T) {
	repo := newRepository(t)
	repo.write("apps/b/main.tf", "two\n")
	repo.commit()
	shallow := repository{t: t, dir: filepath.Join(t.TempDir(), "clone")}

	output, err := exec.Command("git", "clone", "--quiet", "--depth=1", "file://"+repo.dir, shallow.dir).CombinedOutput()
	require.NoError(t, err, string(output))

	assert.Equal(t, repo.hash("apps/a", "shared"), shallow.hash("apps/a", "shared"))
}

func TestContentHashWithoutARepositoryIsAGitCommandError(t *testing.T) {
	_, err := runner.NewLocalGitRunner().ContentHash(context.Background(), t.TempDir(), []string{"apps/a"})

	var gitErr *runner.GitCommandError
	require.ErrorAs(t, err, &gitErr)
	assert.Equal(t, runner.GitCommandListTree, gitErr.Command)
	assert.Contains(t, gitErr.Output, "not a git repository")
}
