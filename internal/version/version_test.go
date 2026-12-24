package version_test

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/vishu42/openplan/internal/version"
)

func TestRead_IsTheVersionTheImageHolds(t *testing.T) {
	path := givenVersionFile(t, "v0.6.0\n")

	assert.Equal(t, "v0.6.0", version.Read(path))
}

// go run, and a binary copied out of its image.
func TestRead_OutsideAnImageIsDev(t *testing.T) {
	assert.Equal(t, "dev", version.Read(filepath.Join(t.TempDir(), "openplan-version")))
}

// docker compose build passes no version, so the image's file is an empty line.
func TestRead_AnImageBuiltWithoutAVersionIsDev(t *testing.T) {
	path := givenVersionFile(t, "\n")

	assert.Equal(t, "dev", version.Read(path))
}

func givenVersionFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "openplan-version")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

// The version crosses three files that nothing else ties together: a workflow
// passes it to the build, a Dockerfile writes it, and the binary reads it. A
// name or a path that differs in one of them fails no build. The published
// image just says dev.

// Last, so a build with only a new version reuses every layer above it, and in
// the final image, not a stage the final image is copied from.
func TestImagesEndByWritingTheVersionWhereItIsRead(t *testing.T) {
	for _, dockerfile := range []string{"Dockerfile.api", "Dockerfile.executor"} {
		t.Run(dockerfile, func(t *testing.T) {
			raw, err := os.ReadFile("../../" + dockerfile)
			require.NoError(t, err)

			steps := buildSteps.FindAllString(string(raw), -1)
			require.NotEmpty(t, steps)
			assert.Equal(t, []string{
				"ARG OPENPLAN_VERSION",
				`RUN echo "$OPENPLAN_VERSION" > ` + version.ImagePath,
			}, steps[len(steps)-2:])
		})
	}
}

// buildSteps are a Dockerfile's instructions that make its stages and layers.
var buildSteps = regexp.MustCompile(`(?m)^(?:FROM|ARG|RUN|COPY|ADD) .*$`)

func TestWorkflowsPassTheVersionToEveryImageTheyPush(t *testing.T) {
	for workflow, want := range map[string]string{
		"publish.yml":        "OPENPLAN_VERSION=${{ needs.plan.outputs.image_version }}",
		"preview-images.yml": "OPENPLAN_VERSION=sha-${{ github.event.pull_request.head.sha }}",
	} {
		t.Run(workflow, func(t *testing.T) {
			passed := buildArgs(t, "../../.github/workflows/"+workflow)

			assert.Equal(t, want, passed["./Dockerfile.api"])
			assert.Equal(t, want, passed["./Dockerfile.executor"])
		})
	}
}

// buildArgs is the build-args the workflow at path gives each Dockerfile it
// builds.
func buildArgs(t *testing.T, path string) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var workflow struct {
		Jobs map[string]struct {
			Steps []struct {
				With struct {
					File      string `yaml:"file"`
					BuildArgs string `yaml:"build-args"`
				} `yaml:"with"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	require.NoError(t, yaml.Unmarshal(raw, &workflow))
	passed := map[string]string{}
	for _, job := range workflow.Jobs {
		for _, step := range job.Steps {
			if step.With.File != "" {
				passed[step.With.File] = step.With.BuildArgs
			}
		}
	}
	return passed
}
