// Package release_test keeps the release stack in step with the dev stack.
// docker-compose.release.yaml and this directory's dex.yaml are copies of
// docker-compose.yaml and deploy/dex/config.yaml that a release ships on their
// own, and a copy drifts silently: the release executor once ran without the
// settings its gVisor sandbox needs (#411), and its Dex missed the second user
// the dev one gained.
// These tests compare what must agree, and leave what differs by design (image
// tags, published ports, how the databases are created) alone.
package release_test

import (
	"os"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

const (
	devCompose     = "../../docker-compose.yaml"
	releaseCompose = "../../docker-compose.release.yaml"
)

// The executor must start the same way in both stacks: its capabilities,
// security options, sysctls, cgroup and tmpfs are what its sandbox needs.
// Only where its image comes from differs.
func TestReleaseExecutorRunsAsTheDevOneDoes(t *testing.T) {
	assert.Equal(t, withoutImage(service(t, devCompose, "executor")), withoutImage(service(t, releaseCompose, "executor")))
}

// The services openplan configures get the same settings in both stacks.
func TestReleaseServicesGetTheDevEnvironment(t *testing.T) {
	for _, name := range []string{"api", "executor", "dex", "temporal"} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, environment(t, devCompose, name), environment(t, releaseCompose, name))
		})
	}
}

// Valkey's users, their passwords and what each may run.
func TestReleaseValkeyDefinesTheDevUsers(t *testing.T) {
	assert.Equal(t, service(t, devCompose, "valkey")["command"], service(t, releaseCompose, "valkey")["command"])
}

// The release ships its own copy of Dex's config. Comments aside, it must be
// the dev one: the issuer and redirect URI match the api's settings, and the
// users' IDs fix the subjects openplan grants to.
func TestReleaseDexConfigIsTheDevOne(t *testing.T) {
	assert.Equal(t, parse(t, "../dex/config.yaml"), parse(t, "dex.yaml"))
}

// openplan never comes with an admin: nobody is one until someone runs
// make-admin, or .env names them. Compared on their own, because environment
// drops an empty value, so a file that forgot the setting would pass there.
// @openspec backend/auth/first-admin#the-compose-files-as-they-come
func TestNeitherStackComesWithAnAdmin(t *testing.T) {
	for _, path := range []string{devCompose, releaseCompose} {
		t.Run(path, func(t *testing.T) {
			api := parse(t, path).(map[string]any)["services"].(map[string]any)["api"].(map[string]any)

			assert.Subset(t, api["environment"], map[string]any{"OPENPLAN_FIRST_ADMIN_IDS": "${OPENPLAN_FIRST_ADMIN_IDS:-}"})
			// The api refuses to start with the setting root had.
			assert.NotContains(t, api["environment"], "OPENPLAN_ROOT_SUBJECT")
		})
	}
}

// @openspec backend/auth/first-admin#the-compose-files-as-they-come
func TestTheExampleSettingsNameNoAdmin(t *testing.T) {
	example, err := os.ReadFile("../../.env.example")

	require.NoError(t, err)
	assert.Contains(t, string(example), "\nOPENPLAN_FIRST_ADMIN_IDS=\n")
	assert.NotContains(t, string(example), "\nOPENPLAN_ROOT_SUBJECT=")
}

func parse(t *testing.T, path string) any {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var parsed any
	require.NoError(t, yaml.Unmarshal(raw, &parsed))
	return parsed
}

// service is the named service of a compose file, as Compose reads it with
// nothing set: every ${NAME:-default} is its default. The two files may spell
// a value either way.
func service(t *testing.T, path, name string) map[string]any {
	t.Helper()
	services, ok := parse(t, path).(map[string]any)["services"].(map[string]any)
	require.True(t, ok, "%s has no services", path)
	found, ok := defaults(services[name]).(map[string]any)
	require.True(t, ok, "%s has no service %s", path, name)
	return found
}

// withoutImage is a service without what says where its image comes from,
// which the release pins and the dev stack may build.
func withoutImage(service map[string]any) map[string]any {
	delete(service, "image")
	delete(service, "pull_policy")
	delete(service, "build")
	return service
}

// environment is what the named service is set to. An empty value is a
// setting left unset, as openplan reads it, so the release may leave out an
// optional one the dev stack passes through empty.
func environment(t *testing.T, path, name string) map[string]any {
	t.Helper()
	found, ok := service(t, path, name)["environment"].(map[string]any)
	require.True(t, ok, "%s's %s has no environment map", path, name)
	for key, value := range found {
		if value == "" {
			delete(found, key)
		}
	}
	return found
}

var interpolation = regexp.MustCompile(`\$\{[A-Z0-9_]+:-([^}]*)\}`)

func defaults(node any) any {
	switch node := node.(type) {
	case map[string]any:
		for key, value := range node {
			node[key] = defaults(value)
		}
	case []any:
		for i, value := range node {
			node[i] = defaults(value)
		}
	case string:
		return interpolation.ReplaceAllString(node, "$1")
	}
	return node
}
