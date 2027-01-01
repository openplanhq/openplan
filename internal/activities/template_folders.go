package activities

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"iter"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
)

// templateFolders is the folders of the clone that the template at rootPath is
// made of: its own, and those of the modules it uses by a relative path, which
// can use others. "." is the whole repository.
//
// It fails, saying where, when the template may read something outside them: a
// path it names, a module it can't follow, a link. Nothing that isn't
// configuration is read, so a script's own paths go unseen.
//
// The template is untrusted, and few files can ask for much work, so every
// step ends with ctx.
func templateFolders(ctx context.Context, clone fs.FS, rootPath string) ([]string, error) {
	folders := []string{rootPath}
	if rootPath == "." {
		return folders, nil
	}
	links := linkCheck{clone: clone, walked: map[string]bool{}}
	budget := maxTemplateSourceBytes
	names := 0
	// Modules can use each other, so a folder is added once; the list grows
	// while it is read.
	for i := 0; i < len(folders); i++ {
		folder := folders[i]
		if names += len(folder); names > maxFolderNames {
			return nil, fmt.Errorf("its modules' folders have over %d KiB of names", maxFolderNames>>10)
		}
		if err := links.check(ctx, folder); err != nil {
			return nil, err
		}
		modules, err := localModules(ctx, clone, folder, folder == rootPath, &budget)
		if err != nil {
			return nil, err
		}
		for _, module := range modules {
			if !slices.Contains(folders, module) {
				folders = append(folders, module)
			}
		}
	}
	return folders, nil
}

// maxFolderNames bounds the folders' names together: git gets them as
// arguments, and a command takes only so much.
const maxFolderNames = 128 << 10

// linkCheck finds the symbolic links that os.Root follows and git doesn't. git
// lists a linked folder as the link, and nothing at all for a folder behind
// one, so what is there could change without a trace.
//
// walked is every folder a walk has entered, none of them behind a link. No
// folder is walked twice: the template is untrusted, and modules nested in
// each other would have each walk everything below it.
type linkCheck struct {
	clone  fs.FS
	walked map[string]bool
}

// check fails when folder is a link, is reached through one, or has one
// anywhere in it that may lead out of it.
func (links linkCheck) check(ctx context.Context, folder string) error {
	for at := folder; at != "." && !links.walked[at]; at = path.Dir(at) {
		info, err := fs.Lstat(links.clone, at)
		if err != nil {
			return err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%s: a symbolic link", at)
		}
	}
	return fs.WalkDir(links.clone, folder, func(name string, entry fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case ctx.Err() != nil:
			return ctx.Err()
		case entry.IsDir() && links.walked[name]:
			return fs.SkipDir
		case entry.IsDir():
			links.walked[name] = true
			return nil
		case entry.Type()&fs.ModeSymlink == 0:
			return nil
		}
		target, err := fs.ReadLink(links.clone, name)
		if err != nil {
			return err
		}
		if path.IsAbs(target) || climbingPath.MatchString(target) {
			return fmt.Errorf("%s: a symbolic link to %s", name, target)
		}
		return nil
	})
}

// climbingPath matches a string with a path in it that goes up a folder: "../"
// with no dot before it, or ".." with nothing beside it that makes it a range,
// a pattern or a longer run of dots. A letter before it doesn't: it can be a
// flag's, as in "make -C..", or an escape's, as in "\t..".
var climbingPath = regexp.MustCompile(`(^|[^.])\.\./|(^|[^\pN_.\\])\.\.($|[^\pL\pN_.])`)

// localModules is the folders of the modules that the configuration directly
// in folder uses by a relative path. It reads every form of a file, since
// Terraform and OpenTofu choose differently among them, and root's .tfvars
// files, which set its variables. It fails when a string in them names a path
// that goes up a folder, other than such a module's source.
func localModules(ctx context.Context, clone fs.FS, folder string, root bool, budget *int) ([]string, error) {
	entries, err := fs.ReadDir(clone, folder)
	if err != nil {
		return nil, err
	}
	var modules []string
	for _, entry := range entries {
		name := entry.Name()
		configuration := configExtension(name) != "" && !strings.HasPrefix(name, ".")
		values := root && (strings.HasSuffix(name, ".tfvars") || strings.HasSuffix(name, ".tfvars.json"))
		if entry.IsDir() || !configuration && !values {
			continue
		}
		name = path.Join(folder, name)
		source, body, err := parseConfig(clone, name, budget)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", folder, err)
		}
		var followed []hcl.Range
		if configuration {
			if modules, followed, err = appendLocalModules(modules, folder, name, body); err != nil {
				return nil, err
			}
		}
		for text, at := range configStrings(name, source) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if climbingPath.MatchString(text) && !slices.ContainsFunc(followed, func(source hcl.Range) bool { return source.ContainsOffset(at) }) {
				return nil, fmt.Errorf("%s:%d: a path with \"..\"", name, 1+bytes.Count(source[:at], []byte("\n")))
			}
		}
	}
	return modules, nil
}

// localModuleSource is the schema of a module block's source. Everything else
// in the block is left to PartialContent.
var localModuleSource = &hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: "source"}}}

// appendLocalModules adds to modules the folder of each module that body, parsed
// from the file called name, uses by a relative path, and says where those paths
// are written. A source that isn't written out, and a folder outside the
// repository, fail.
func appendLocalModules(modules []string, folder string, name string, body hcl.Body) ([]string, []hcl.Range, error) {
	content, _, diags := body.PartialContent(&hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{{Type: "module", LabelNames: []string{"name"}}}})
	if diags.HasErrors() {
		return nil, nil, diags
	}
	var followed []hcl.Range
	for _, block := range content.Blocks {
		attributes, _, _ := block.Body.PartialContent(localModuleSource)
		attribute, ok := attributes.Attributes["source"]
		if !ok {
			continue
		}
		place := fmt.Sprintf("%s:%d: module %q", name, attribute.Expr.Range().Start.Line, block.Labels[0])
		source, ok := literalString(attribute.Expr)
		if !ok {
			return nil, nil, fmt.Errorf("%s: its source isn't written out", place)
		}
		// OpenTofu takes a backslash for a slash on every platform.
		source = strings.ReplaceAll(source, `\`, "/")
		if !strings.HasPrefix(source, "./") && !strings.HasPrefix(source, "../") {
			continue
		}
		module := path.Join(folder, source)
		switch {
		case module == ".":
			return nil, nil, fmt.Errorf("%s: its source is the whole repository", place)
		case !fs.ValidPath(module):
			return nil, nil, fmt.Errorf("%s: its source is outside the repository", place)
		}
		modules = append(modules, module)
		followed = append(followed, attribute.Expr.Range())
	}
	return modules, followed, nil
}

// literalString is the text of a string written out in full, and whether expr
// is one. Any other expression is refused, never worked out: what that takes is
// the template's to choose.
func literalString(expr hcl.Expression) (string, bool) {
	if native, ok := expr.(hclsyntax.Expression); ok {
		if template, ok := native.(*hclsyntax.TemplateExpr); !ok || !template.IsStringLiteral() {
			return "", false
		}
	}
	// In JSON, without a context, a string is its own text, "${...}" included.
	value, diags := expr.Value(nil)
	if diags.HasErrors() || value.IsNull() || value.Type() != cty.String {
		return "", false
	}
	text := value.AsString()
	return text, !strings.Contains(text, "${") && !strings.Contains(text, "%{")
}

// configStrings is every string in a configuration file that parsed, with the
// offset of a byte in it. In native syntax a string is as it is written, escapes
// and all, and comes in pieces around its expressions; comments are none. In
// JSON, object keys are strings too.
func configStrings(name string, source []byte) iter.Seq2[string, int] {
	return func(yield func(string, int) bool) {
		if !strings.HasSuffix(name, ".json") {
			tokens, _ := hclsyntax.LexConfig(source, name, hcl.InitialPos)
			for _, token := range tokens {
				literal := token.Type == hclsyntax.TokenQuotedLit || token.Type == hclsyntax.TokenStringLit
				if literal && !yield(string(token.Bytes), token.Range.Start.Byte) {
					return
				}
			}
			return
		}
		decoder := json.NewDecoder(bytes.NewReader(source))
		// HCL reads a number of any size, where a float64 would end the reading.
		decoder.UseNumber()
		for {
			token, err := decoder.Token()
			if err != nil {
				return
			}
			// The offset is where the token ends, past its closing quote.
			if text, ok := token.(string); ok && !yield(text, int(decoder.InputOffset())-1) {
				return
			}
		}
	}
}
