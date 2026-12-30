package postgres_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
)

// @openspec backend/auth/sign-in-and-sessions#a-changed-name-or-email
func TestUpsertingAReturningUserKeepsWhenTheyFirstAppearedAndRefreshesTheRest(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	require.NoError(t, f.store.UpsertUser(t.Context(), app.UserProfile{Sub: "alice", DisplayName: "Alice", Email: "a@old.example"}, signIn))
	later := signIn.Add(24 * time.Hour)

	require.NoError(t, f.store.UpsertUser(t.Context(), app.UserProfile{Sub: "alice", DisplayName: "Alice B", Email: "a@new.example"}, later))

	assert.Equal(t, 1, f.count(`select count(*) from users
		where sub = 'alice' and first_seen_at = $1 and last_seen_at = $2
			and display_name = 'Alice B' and email = 'a@new.example'`, signIn, later))
}

// @openspec ui/access#finding-someone
func TestSearchingUsersForAPercentSignMatchesOnlyALiteralOne(t *testing.T) {
	t.Parallel()
	// Unescaped, "%" would be LIKE's wildcard and match everyone.
	f := newFixture(t)
	require.NoError(t, f.store.UpsertUser(t.Context(), app.UserProfile{Sub: "alice", DisplayName: "Alice", Email: "alice@example.com"}, signIn))
	require.NoError(t, f.store.UpsertUser(t.Context(), app.UserProfile{Sub: "ops", DisplayName: "100% ops", Email: "ops@example.com"}, signIn))

	users, err := f.store.SearchUsers(t.Context(), "%", nil, 10)
	require.NoError(t, err)

	assert.Equal(t, []app.UserProfile{{Sub: "ops", DisplayName: "100% ops", Email: "ops@example.com"}}, users)
}

// @openspec backend/auth/visibility#someone-with-no-role-yet
// @openspec ui/access#finding-someone
func TestSearchingUsersFindsPartOfANameOrAnEmailWhateverTheCase(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	alice := app.UserProfile{Sub: "alice", DisplayName: "Alice Reed", Email: "ar@example.com"}
	bob := app.UserProfile{Sub: "bob", DisplayName: "Bob", Email: "robert@reedy.example"}
	require.NoError(t, f.store.UpsertUser(t.Context(), alice, signIn))
	require.NoError(t, f.store.UpsertUser(t.Context(), bob, signIn))
	require.NoError(t, f.store.UpsertUser(t.Context(), app.UserProfile{Sub: "cy", DisplayName: "Cy", Email: "cy@example.com"}, signIn))

	users, err := f.store.SearchUsers(t.Context(), "REED", nil, 10)
	require.NoError(t, err)

	assert.Equal(t, []app.UserProfile{alice, bob}, users)
}

func TestResolvingSubjectsLeavesOutOnesThatNeverSignedIn(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	require.NoError(t, f.store.UpsertUser(t.Context(), app.UserProfile{Sub: "alice", DisplayName: "Alice"}, signIn))

	users, err := f.store.UsersBySubs(t.Context(), []string{"alice", "stranger"})
	require.NoError(t, err)

	assert.Equal(t, map[string]app.UserProfile{"alice": {Sub: "alice", DisplayName: "Alice"}}, users)
}
