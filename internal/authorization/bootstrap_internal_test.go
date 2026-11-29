package authorization

// Internal: eachPage is an unexported helper with logic of its own, and its
// repeated-token guard cannot be reached through a well-behaved OpenFGA, which
// is the only kind the public API can run against.

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEachPageFollowsTokensUntilNoneIsReturned(t *testing.T) {
	next := map[string]string{"": "page-2", "page-2": "page-3", "page-3": ""}
	var asked []string

	err := eachPage(errors.New("repeated"), func(token string) (string, error) {
		asked = append(asked, token)
		return next[token], nil
	})

	require.NoError(t, err)
	assert.Equal(t, []string{"", "page-2", "page-3"}, asked)
}

func TestEachPageStopsWithTheRepeatedErrorWhenATokenComesBack(t *testing.T) {
	// A provider stuck on one token would otherwise loop forever.
	repeated := errors.New("repeated")
	next := map[string]string{"": "page-2", "page-2": "page-3", "page-3": "page-2"}
	var asked []string

	err := eachPage(repeated, func(token string) (string, error) {
		asked = append(asked, token)
		return next[token], nil
	})

	require.ErrorIs(t, err, repeated)
	assert.Equal(t, []string{"", "page-2", "page-3"}, asked)
}

func TestEachPageReturnsThePagesErrorAndReadsNoFurther(t *testing.T) {
	failure := errors.New("list stores: unavailable")
	calls := 0

	err := eachPage(errors.New("repeated"), func(string) (string, error) {
		calls++
		return "page-2", failure
	})

	require.ErrorIs(t, err, failure)
	assert.Equal(t, 1, calls)
}
