package app_test

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
)

// Create stack shows the slug a name gives before the stack exists, by a copy
// of this rule (slugFromName in web/src/features/stacks/stackWorkflow.ts). Both
// read these cases, so the two can't come to disagree.
func TestTheSlugANameGives(t *testing.T) {
	content, err := os.ReadFile("../../testdata/slug_cases.json")
	require.NoError(t, err)
	var cases []struct{ Name, Slug string }
	require.NoError(t, json.Unmarshal(content, &cases))
	require.NotEmpty(t, cases)

	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			assert.True(t, app.SlugIsDerived(tc.Name, tc.Slug))
		})
	}
}
