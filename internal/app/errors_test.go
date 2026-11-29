package app_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
)

// TestSentinels_ListsEveryExportedError guards the API's problem-type table:
// the API checks that each of Sentinels() has a problem type, so a sentinel
// missing from the list would reach a client as an unexplained 500. The
// declarations are counted from the package source, so a new Err var that
// isn't added to the list goes red here.
func TestSentinels_ListsEveryExportedError(t *testing.T) {
	declared := exportedErrorVars(t)

	listed := app.Sentinels()

	assert.Len(t, listed, len(declared), "declared: %v", declared)
}

func TestSentinels_EachIsDistinct(t *testing.T) {
	listed := app.Sentinels()

	seen := map[error]bool{}
	for _, sentinel := range listed {
		seen[sentinel] = true
	}
	assert.Len(t, seen, len(listed))
}

// exportedErrorVars names every package-level var of this package's non-test
// source whose name starts with Err.
func exportedErrorVars(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	var names []string
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
		require.NoError(t, err)
		for _, decl := range parsed.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.VAR {
				continue
			}
			for _, spec := range gen.Specs {
				for _, name := range spec.(*ast.ValueSpec).Names {
					if strings.HasPrefix(name.Name, "Err") {
						names = append(names, name.Name)
					}
				}
			}
		}
	}
	return names
}
