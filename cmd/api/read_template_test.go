package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/activities"
)

// The api starts its own binary to read a template. Here that is this test's,
// which then runs the api's main.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == activities.ReadTemplateSubcommand {
		main()
		return
	}
	os.Exit(m.Run())
}

func TestTheAPIsBinaryReadsATemplate(t *testing.T) {
	clone := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(clone, "main.tf"), []byte(`variable "size" {}`), 0o600))
	binary, err := os.Executable()
	require.NoError(t, err)

	output, err := exec.Command(binary, activities.ReadTemplateSubcommand, clone, ".", "infra").Output()

	require.NoError(t, err)
	assert.Contains(t, string(output), `"size"`)
}
