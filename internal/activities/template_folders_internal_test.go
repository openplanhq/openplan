package activities

// Internal: templateFolders is the rule by which a sync decides what a
// template is made of (#1043), and what it leaves out is an update nobody is
// told of. Its callers only see a hash, so the folders are tested here, on
// real files and links: how a link resolves is the operating system's to say.

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// repositoryOf is a clone holding files, by path, and links, by path and
// target, read as the sync reads one.
func repositoryOf(t *testing.T, files map[string]string, links map[string]string) fs.FS {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		path := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
	for name, target := range links {
		path := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.Symlink(target, path))
	}
	root, err := os.OpenRoot(dir)
	require.NoError(t, err)
	t.Cleanup(func() { _ = root.Close() })
	return root.FS()
}

// module is a module block, in native syntax, whose source is source as it is
// written in the file, quotes included.
func module(source string) string {
	return "module \"net\" {\n  source = " + source + "\n}\n"
}

// @openspec backend/templates/catalogue#a-change-in-a-module-it-uses
func TestTemplateFoldersFollowsModulesByRelativePath(t *testing.T) {
	cases := map[string]struct {
		files map[string]string
		want  []string
	}{
		"no module": {
			files: map[string]string{"apps/a/main.tf": ``},
			want:  []string{"apps/a"},
		},
		"a module beside it": {
			files: map[string]string{"apps/a/main.tf": module(`"../../shared/net"`), "shared/net/main.tf": ``},
			want:  []string{"apps/a", "shared/net"},
		},
		"a module that uses another": {
			files: map[string]string{
				"apps/a/main.tf":      module(`"../../shared/net"`),
				"shared/net/main.tf":  module(`"../base"`),
				"shared/base/main.tf": ``,
			},
			want: []string{"apps/a", "shared/net", "shared/base"},
		},
		"a module inside it": {
			files: map[string]string{"apps/a/main.tf": module(`"./modules/x"`), "apps/a/modules/x/main.tf": ``},
			want:  []string{"apps/a", "apps/a/modules/x"},
		},
		"in JSON": {
			files: map[string]string{
				"apps/a/main.tf.json": `{"module": {"net": {"source": "../../shared/net"}}}`,
				"shared/net/main.tf":  ``,
			},
			want: []string{"apps/a", "shared/net"},
		},
		"with backslashes, as OpenTofu reads them everywhere": {
			files: map[string]string{"apps/a/main.tf": module(`"..\\..\\shared\\net"`), "shared/net/main.tf": ``},
			want:  []string{"apps/a", "shared/net"},
		},
		"two modules that use each other": {
			files: map[string]string{
				"apps/a/main.tf":   module(`"../../shared/x"`),
				"shared/x/main.tf": module(`"../y"`),
				"shared/y/main.tf": module(`"../x"`),
			},
			want: []string{"apps/a", "shared/x", "shared/y"},
		},
		// Only the template's own .tfvars files are loaded.
		"a module with a file of values": {
			files: map[string]string{"apps/a/main.tf": module(`"./m"`), "apps/a/m/main.tf": ``, "apps/a/m/terraform.tfvars": `x = "../x"`},
			want:  []string{"apps/a", "apps/a/m"},
		},
		"a module from a registry": {
			files: map[string]string{"apps/a/main.tf": module(`"terraform-aws-modules/vpc/aws"`)},
			want:  []string{"apps/a"},
		},
		"a module from a git address": {
			files: map[string]string{"apps/a/main.tf": module(`"git::https://github.com/acme/infra.git//net?ref=main"`)},
			want:  []string{"apps/a"},
		},
		// Terraform reads the .tf, OpenTofu the .tofu of the same name.
		"in both forms of a file": {
			files: map[string]string{
				"apps/a/main.tf":   module(`"../../shared/x"`),
				"apps/a/main.tofu": module(`"../../shared/y"`),
				"shared/x/main.tf": ``,
				"shared/y/main.tf": ``,
			},
			want: []string{"apps/a", "shared/x", "shared/y"},
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			folders, err := templateFolders(t.Context(), repositoryOf(t, c.files, nil), "apps/a")

			require.NoError(t, err)
			assert.Equal(t, c.want, folders)
		})
	}
}

// git is given every folder's name, and a command takes only so much.
func TestTemplateFoldersFailsWhenTheirNamesAreTooLong(t *testing.T) {
	long := strings.Repeat("m", 200)
	files := map[string]string{}
	var main strings.Builder
	for i := range 700 {
		folder := long + strconv.Itoa(i)
		main.WriteString("module \"m" + strconv.Itoa(i) + "\" {\n  source = \"./" + folder + "\"\n}\n")
		files["a/"+folder+"/main.tf"] = ``
	}
	files["a/main.tf"] = main.String()

	folders, err := templateFolders(t.Context(), repositoryOf(t, files, nil), "a")

	assert.Empty(t, folders)
	assert.EqualError(t, err, "its modules' folders have over 128 KiB of names")
}

func TestTemplateFoldersOfTheRepositorysTopIsAllOfIt(t *testing.T) {
	folders, err := templateFolders(t.Context(), repositoryOf(t, map[string]string{"main.tf": module(`"./net"`), "net/main.tf": ``}, nil), ".")

	require.NoError(t, err)
	assert.Equal(t, []string{"."}, folders)
}

// @openspec backend/templates/catalogue#a-template-that-reads-files-elsewhere
func TestTemplateFoldersFailsWhenATemplateMayReadElsewhere(t *testing.T) {
	inLocal := func(value string) map[string]string {
		return map[string]string{"apps/a/main.tf": "locals {\n  x = " + value + "\n}\n"}
	}
	cases := map[string]struct {
		files map[string]string
		place string
	}{
		"a file's path":                    {inLocal(`file("${path.module}/../p.json")`), "apps/a/main.tf:2"},
		"a command's argument":             {inLocal(`"cat ../p.txt"`), "apps/a/main.tf:2"},
		"a command that goes up":           {inLocal(`"cd .. && make"`), "apps/a/main.tf:2"},
		"a path glued to a flag":           {inLocal(`"make -C../lib"`), "apps/a/main.tf:2"},
		"the folder above glued to a flag": {inLocal(`"make -C.. build"`), "apps/a/main.tf:2"},
		"after an escaped tab":             {inLocal(`"cd\t.."`), "apps/a/main.tf:2"},
		"after an escaped newline":         {inLocal(`"set -e\n../lib/build.sh"`), "apps/a/main.tf:2"},
		"a heredoc's line":                 {inLocal("<<EOT\nset -e\ncat ../p.txt\nEOT"), "apps/a/main.tf:4"},
		"a variable's value": {
			map[string]string{"apps/a/main.tf": ``, "apps/a/terraform.tfvars": "\npolicy = \"../p.json\"\n"}, "apps/a/terraform.tfvars:2",
		},
		// A file named just .auto.tfvars is hidden, and loaded.
		"a hidden file of values": {
			map[string]string{"apps/a/main.tf": ``, "apps/a/.auto.tfvars": `policy = "../p.json"`}, "apps/a/.auto.tfvars:1",
		},
		"a file of values in JSON": {
			map[string]string{"apps/a/main.tf": ``, "apps/a/x.auto.tfvars.json": `{"policy": "../p.json"}`}, "apps/a/x.auto.tfvars.json:1",
		},
		"an expression in JSON": {
			map[string]string{"apps/a/main.tf.json": "{\"locals\":\n{\"x\": \"${file(\\\"../p.txt\\\")}\"}}"}, "apps/a/main.tf.json:2",
		},
		"after a number no float holds, in JSON": {
			map[string]string{"apps/a/main.tf.json": `{"locals": {"n": 1e400, "x": "../p.txt"}}`}, "apps/a/main.tf.json:1",
		},
		"a key in JSON": {
			map[string]string{"apps/a/main.tf.json": `{"locals": {"x": {"../p.txt": 1}}}`}, "apps/a/main.tf.json:1",
		},
		"the same path as a module's source, elsewhere": {
			map[string]string{"apps/a/main.tf": module(`"../x"`) + "locals {\n  x = \"../x\"\n}\n", "apps/x/main.tf": ``}, "apps/a/main.tf:5",
		},
		"the same path as a module's source, elsewhere in JSON": {
			map[string]string{
				"apps/a/main.tf.json": "{\"module\": {\"net\": {\"source\": \"../x\"}},\n\"locals\": {\"x\": \"../x\"}}", "apps/x/main.tf": ``,
			}, "apps/a/main.tf.json:2",
		},
		"in a module it uses": {
			map[string]string{"apps/a/main.tf": module(`"../../shared/net"`), "shared/net/main.tf": "locals {\n  x = file(\"../p\")\n}\n"},
			"shared/net/main.tf:2",
		},
		"a module's source from a variable":         {map[string]string{"apps/a/main.tf": module(`var.source`)}, "apps/a/main.tf:2"},
		"a module's source that is null":            {map[string]string{"apps/a/main.tf": module(`true ? null : "x"`)}, "apps/a/main.tf:2"},
		"a module's source that is worked out":      {map[string]string{"apps/a/main.tf": module(`[for s in ["../x"] : s][0]`), "apps/x/main.tf": ``}, "apps/a/main.tf:2"},
		"a module's source from a variable in JSON": {map[string]string{"apps/a/main.tf.json": `{"module": {"net": {"source": "${var.m}"}}}`}, "apps/a/main.tf.json:1"},
		"a module's source that is a number":        {map[string]string{"apps/a/main.tf.json": `{"module": {"net": {"source": 5}}}`}, "apps/a/main.tf.json:1"},
		"a module outside the repository":           {map[string]string{"apps/a/main.tf": module(`"../../../x"`)}, "apps/a/main.tf:2"},
		"a module that is the whole repository":     {map[string]string{"apps/a/main.tf": module(`"../../"`), "main.tf": ``}, "apps/a/main.tf:2"},
		"a module whose folder isn't there":         {map[string]string{"apps/a/main.tf": module(`"../../shared/net"`)}, "shared/net"},
		"a module that doesn't parse": {
			map[string]string{"apps/a/main.tf": module(`"../../shared/net"`), "shared/net/main.tf": `locals {`}, "shared/net/main.tf:1",
		},
		// Each file fits the 10 MiB cap; together they pass it.
		"files that pass the cap together": {
			map[string]string{
				"apps/a/main.tf":     module(`"../../shared/net"`) + "#" + strings.Repeat("a", 6<<20),
				"shared/net/main.tf": "#" + strings.Repeat("a", 6<<20),
			}, "shared/net",
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			folders, err := templateFolders(t.Context(), repositoryOf(t, c.files, nil), "apps/a")

			assert.Empty(t, folders)
			require.Error(t, err)
			assert.Contains(t, err.Error(), c.place)
		})
	}
}

// os.Root follows a link that stays in the clone, and git doesn't: it lists
// the link, or nothing at all, so the files behind it could change unseen.
//
// @openspec backend/templates/catalogue#a-template-that-reads-files-elsewhere
func TestTemplateFoldersFailsOnALinkGitWouldNotFollow(t *testing.T) {
	cases := map[string]struct {
		files map[string]string
		links map[string]string
		root  string
		place string
	}{
		"a module's folder is one": {
			files: map[string]string{"apps/a/main.tf": module(`"../../shared/latest"`), "shared/v3/main.tf": ``},
			links: map[string]string{"shared/latest": "v3"}, root: "apps/a", place: "shared/latest",
		},
		"a module is reached through one": {
			files: map[string]string{"apps/a/main.tf": module(`"../../current/net"`), "v2/net/main.tf": ``},
			links: map[string]string{"current": "v2"}, root: "apps/a", place: "current",
		},
		"the template is reached through one": {
			files: map[string]string{"real/a/main.tf": ``},
			links: map[string]string{"apps": "real"}, root: "apps/a", place: "apps",
		},
		"one deep in its folder leads out of it": {
			files: map[string]string{"apps/a/main.tf": ``, "shared/policies/p.json": ``},
			links: map[string]string{"apps/a/files/iam/policies": "../../../../shared/policies"}, root: "apps/a", place: "apps/a/files/iam/policies",
		},
		"one goes up after going down": {
			files: map[string]string{"apps/a/main.tf": ``, "apps/y/p.json": ``},
			links: map[string]string{"apps/a/l": "x/../../y"}, root: "apps/a", place: "apps/a/l",
		},
		"one leads to an absolute path": {
			files: map[string]string{"apps/a/main.tf": ``},
			links: map[string]string{"apps/a/hosts": "/etc/hosts"}, root: "apps/a", place: "apps/a/hosts",
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			folders, err := templateFolders(t.Context(), repositoryOf(t, c.files, c.links), c.root)

			assert.Empty(t, folders)
			require.Error(t, err)
			assert.Contains(t, err.Error(), c.place)
		})
	}
}

// A path seen where there is none costs the template its own answer: every
// commit of the repository would count as an update to it.
func TestTemplateFoldersLeavesAloneWhatIsNoPath(t *testing.T) {
	local := func(value string) map[string]string {
		return map[string]string{"apps/a/main.tf": "locals {\n  x = " + value + "\n}\n"}
	}
	cases := map[string]struct {
		files map[string]string
		links map[string]string
	}{
		"a comment":                       {files: map[string]string{"apps/a/main.tf": "# see ../../shared\n"}},
		"an expanded list":                {files: local(`max([1, 2]...)`)},
		"a range":                         {files: local(`"1..2"`)},
		"a range in braces":               {files: local(`"{1..5}"`)},
		"a pattern of digits":             {files: local(`"code=~\"5..\""`)},
		"three dots":                      {files: local(`".../x"`)},
		"a range of letters":              {files: local(`"a..z"`)},
		"a module without a source":       {files: map[string]string{"apps/a/main.tf": "module \"net\" {}\n"}},
		"a folder named like a file":      {files: map[string]string{"apps/a/main.tf": ``, "apps/a/m.tf/p.txt": `../x`}},
		"a pattern with a dot":            {files: local(`"^\\..*$"`)},
		"a link to a file beside it":      {files: map[string]string{"apps/a/main.tf": ``}, links: map[string]string{"apps/a/also.tf": "main.tf"}},
		"a hidden file nobody else reads": {files: map[string]string{"apps/a/main.tf": ``, "apps/a/.draft.tf": module(`"../x"`)}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			folders, err := templateFolders(t.Context(), repositoryOf(t, c.files, c.links), "apps/a")

			require.NoError(t, err)
			assert.Equal(t, []string{"apps/a"}, folders)
		})
	}
}

// cloneFS is what os.Root's file system can do that the walk uses.
type cloneFS interface {
	fs.ReadDirFS
	fs.ReadLinkFS
}

// countingFS counts how often each folder is listed.
type countingFS struct {
	cloneFS
	listed map[string]int
}

func (c countingFS) ReadDir(name string) ([]fs.DirEntry, error) {
	c.listed[name]++
	return c.cloneFS.ReadDir(name)
}

// The template is untrusted: nested modules, each walked with everything
// below it, would keep the api busy for minutes on a few kilobytes of files.
func TestTemplateFoldersWalksNoFolderTwice(t *testing.T) {
	files := map[string]string{}
	dir := "a"
	for range 40 {
		files[dir+"/main.tf"] = module(`"./m"`)
		dir += "/m"
	}
	files[dir+"/main.tf"] = ``
	for i := range 20 {
		files[dir+"/files/"+strconv.Itoa(i)] = ``
	}
	clone, ok := repositoryOf(t, files, nil).(cloneFS)
	require.True(t, ok)
	counted := countingFS{clone, map[string]int{}}

	folders, err := templateFolders(t.Context(), counted, "a")

	require.NoError(t, err)
	assert.Len(t, folders, 41)
	for name, times := range counted.listed {
		// Once for its configuration, once for its links.
		assert.LessOrEqual(t, times, 2, name)
	}
}

// A template made to take long can't hold on to the api once the sync has
// given it up.
func TestTemplateFoldersStopsWhenItsTimeIsUp(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	folders, err := templateFolders(ctx, repositoryOf(t, map[string]string{"apps/a/main.tf": ``}, nil), "apps/a")

	require.ErrorIs(t, err, context.Canceled)
	assert.Empty(t, folders)
}
