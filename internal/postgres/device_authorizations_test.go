package postgres_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/authentication"
)

// asked is the moment every arranged sign-in was started; each waits ten
// minutes from it, until 09:10.
var asked = time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)

func deviceAuthorization(deviceCodeHash, userCode string) authentication.DeviceAuthorization {
	return authentication.DeviceAuthorization{
		DeviceCodeHash: deviceCodeHash, UserCode: userCode, ClientName: "priya-macbook",
		Status:    authentication.DeviceAuthorizationPending,
		CreatedAt: asked, ExpiresAt: asked.Add(10 * time.Minute),
	}
}

func (f fixture) createDeviceAuthorization(authorization authentication.DeviceAuthorization) {
	f.t.Helper()
	require.NoError(f.t, f.store.CreateDeviceAuthorization(f.t.Context(), authorization))
}

// approve has alice approve the sign-in userCode names, a minute after it was
// asked for.
func (f fixture) approve(userCode string) {
	f.t.Helper()
	require.NoError(f.t, f.store.DecideDeviceAuthorization(f.t.Context(), userCode, authentication.DeviceAuthorization{
		Status: authentication.DeviceAuthorizationApproved, Subject: "alice", Name: "Alice", PreferredUsername: "alice", Email: "alice@example.com",
	}, asked.Add(time.Minute)))
}

func TestAWaitingSignInIsFoundByItsUserCode(t *testing.T) {
	t.Parallel()
	f := sessionStore(t)
	f.createDeviceAuthorization(deviceAuthorization("hash-1", "WDJBMJHT"))

	found, err := f.store.PendingDeviceAuthorization(t.Context(), "WDJBMJHT", asked.Add(time.Minute))
	require.NoError(t, err)

	assert.Equal(t, "priya-macbook", found.ClientName)
	assert.True(t, asked.Equal(found.CreatedAt))
	assert.True(t, asked.Add(10*time.Minute).Equal(found.ExpiresAt))
}

func TestAUserCodeNobodyWasGivenIsNotFound(t *testing.T) {
	t.Parallel()
	f := sessionStore(t)
	f.createDeviceAuthorization(deviceAuthorization("hash-1", "WDJBMJHT"))

	_, err := f.store.PendingDeviceAuthorization(t.Context(), "BCDFGHJK", asked.Add(time.Minute))

	assert.ErrorIs(t, err, authentication.ErrDeviceAuthorizationNotFound)
}

func TestASignInIsNoLongerWaitingAtTheMomentItExpires(t *testing.T) {
	t.Parallel()
	f := sessionStore(t)
	f.createDeviceAuthorization(deviceAuthorization("hash-1", "WDJBMJHT"))

	_, err := f.store.PendingDeviceAuthorization(t.Context(), "WDJBMJHT", asked.Add(10*time.Minute))

	assert.ErrorIs(t, err, authentication.ErrDeviceAuthorizationNotFound)
}

func TestAUserCodeAlreadyWaitingIsRefusedAsTaken(t *testing.T) {
	t.Parallel()
	f := sessionStore(t)
	f.createDeviceAuthorization(deviceAuthorization("hash-1", "WDJBMJHT"))

	err := f.store.CreateDeviceAuthorization(t.Context(), deviceAuthorization("hash-2", "WDJBMJHT"))

	assert.ErrorIs(t, err, authentication.ErrDeviceUserCodeTaken)
}

func TestStartingASignInDropsTheOnesNobodyAnsweredInTime(t *testing.T) {
	t.Parallel()
	f := sessionStore(t)
	f.createDeviceAuthorization(deviceAuthorization("hash-old", "WDJBMJHT"))
	// Started at 09:10, the moment the first one expires.
	later := deviceAuthorization("hash-new", "BCDFGHJK")
	later.CreatedAt = asked.Add(10 * time.Minute)
	later.ExpiresAt = asked.Add(20 * time.Minute)

	f.createDeviceAuthorization(later)

	assert.Equal(t, 0, f.count(`select count(*) from device_authorizations where device_code_hash = 'hash-old'`))
	assert.Equal(t, 1, f.count(`select count(*) from device_authorizations where device_code_hash = 'hash-new'`))
}

func TestStartingASignInIsRefusedWhileTenThousandAreWaiting(t *testing.T) {
	t.Parallel()
	f := sessionStore(t)
	_, err := f.pool.Exec(t.Context(), `
		insert into device_authorizations (device_code_hash, user_code, client_name, status, created_at, expires_at)
		select 'hash-' || n, 'code-' || n, 'filler', 'pending', $1, $2 from generate_series(1, 10000) n
	`, asked, asked.Add(10*time.Minute))
	require.NoError(t, err)

	err = f.store.CreateDeviceAuthorization(t.Context(), deviceAuthorization("hash-over", "WDJBMJHT"))

	require.ErrorIs(t, err, authentication.ErrTooManyDeviceAuthorizations)
	assert.Equal(t, 0, f.count(`select count(*) from device_authorizations where device_code_hash = 'hash-over'`))
}

func TestPollingAWaitingSignInReportsItPendingAndLeavesItWaiting(t *testing.T) {
	t.Parallel()
	f := sessionStore(t)
	f.createDeviceAuthorization(deviceAuthorization("hash-1", "WDJBMJHT"))

	polled, err := f.store.PollDeviceAuthorization(t.Context(), "hash-1", asked.Add(5*time.Second))
	require.NoError(t, err)

	assert.Equal(t, authentication.DeviceAuthorizationPending, polled.Status)
	assert.Equal(t, 1, f.count(`select count(*) from device_authorizations where device_code_hash = 'hash-1'`))
}

func TestTheFirstPollOfASignInHasNoEarlierPollToReport(t *testing.T) {
	t.Parallel()
	f := sessionStore(t)
	f.createDeviceAuthorization(deviceAuthorization("hash-1", "WDJBMJHT"))

	polled, err := f.store.PollDeviceAuthorization(t.Context(), "hash-1", asked.Add(5*time.Second))
	require.NoError(t, err)

	assert.True(t, polled.LastPolledAt.IsZero())
}

// The caller compares the poll before with now to tell a client to slow down,
// so a poll must report the one before it, not itself.
func TestAPollReportsWhenTheOneBeforeItWas(t *testing.T) {
	t.Parallel()
	f := sessionStore(t)
	f.createDeviceAuthorization(deviceAuthorization("hash-1", "WDJBMJHT"))
	first := asked.Add(5 * time.Second)
	_, err := f.store.PollDeviceAuthorization(t.Context(), "hash-1", first)
	require.NoError(t, err)

	polled, err := f.store.PollDeviceAuthorization(t.Context(), "hash-1", asked.Add(7*time.Second))
	require.NoError(t, err)

	assert.True(t, first.Equal(polled.LastPolledAt))
}

func TestPollingAnApprovedSignInReturnsWhoApprovedIt(t *testing.T) {
	t.Parallel()
	f := sessionStore(t)
	f.createDeviceAuthorization(deviceAuthorization("hash-1", "WDJBMJHT"))
	f.approve("WDJBMJHT")

	polled, err := f.store.PollDeviceAuthorization(t.Context(), "hash-1", asked.Add(2*time.Minute))
	require.NoError(t, err)

	assert.Equal(t, authentication.DeviceAuthorizationApproved, polled.Status)
	assert.Equal(t, "alice", polled.Subject)
	assert.Equal(t, "Alice", polled.Name)
	assert.Equal(t, "alice", polled.PreferredUsername)
	assert.Equal(t, "alice@example.com", polled.Email)
}

func TestAnApprovedSignInIsHandedOutOnce(t *testing.T) {
	t.Parallel()
	f := sessionStore(t)
	f.createDeviceAuthorization(deviceAuthorization("hash-1", "WDJBMJHT"))
	f.approve("WDJBMJHT")
	_, err := f.store.PollDeviceAuthorization(t.Context(), "hash-1", asked.Add(2*time.Minute))
	require.NoError(t, err)

	_, err = f.store.PollDeviceAuthorization(t.Context(), "hash-1", asked.Add(2*time.Minute))

	assert.ErrorIs(t, err, authentication.ErrDeviceAuthorizationNotFound)
}

func TestPollingADeniedSignInReportsItDeniedAndNamesNobody(t *testing.T) {
	t.Parallel()
	f := sessionStore(t)
	f.createDeviceAuthorization(deviceAuthorization("hash-1", "WDJBMJHT"))
	require.NoError(t, f.store.DecideDeviceAuthorization(t.Context(), "WDJBMJHT",
		authentication.DeviceAuthorization{Status: authentication.DeviceAuthorizationDenied}, asked.Add(time.Minute)))

	polled, err := f.store.PollDeviceAuthorization(t.Context(), "hash-1", asked.Add(2*time.Minute))
	require.NoError(t, err)

	assert.Equal(t, authentication.DeviceAuthorizationDenied, polled.Status)
	assert.Empty(t, polled.Subject)
}

func TestPollingWithADeviceCodeNobodyWasGivenIsNotFound(t *testing.T) {
	t.Parallel()
	f := sessionStore(t)
	f.createDeviceAuthorization(deviceAuthorization("hash-1", "WDJBMJHT"))

	_, err := f.store.PollDeviceAuthorization(t.Context(), "hash-other", asked.Add(time.Minute))

	assert.ErrorIs(t, err, authentication.ErrDeviceAuthorizationNotFound)
}

// Approved at 09:01 but never collected: by 09:10 it gives nothing.
func TestAnApprovedSignInNobodyCollectedExpiresLikeAnyOther(t *testing.T) {
	t.Parallel()
	f := sessionStore(t)
	f.createDeviceAuthorization(deviceAuthorization("hash-1", "WDJBMJHT"))
	f.approve("WDJBMJHT")

	_, err := f.store.PollDeviceAuthorization(t.Context(), "hash-1", asked.Add(10*time.Minute))

	assert.ErrorIs(t, err, authentication.ErrDeviceAuthorizationNotFound)
}

func TestASignInIsDecidedOnce(t *testing.T) {
	t.Parallel()
	f := sessionStore(t)
	f.createDeviceAuthorization(deviceAuthorization("hash-1", "WDJBMJHT"))
	f.approve("WDJBMJHT")

	err := f.store.DecideDeviceAuthorization(t.Context(), "WDJBMJHT",
		authentication.DeviceAuthorization{Status: authentication.DeviceAuthorizationDenied}, asked.Add(2*time.Minute))

	require.ErrorIs(t, err, authentication.ErrDeviceAuthorizationNotFound)
	assert.Equal(t, 1, f.count(`select count(*) from device_authorizations where status = 'approved'`))
}

func TestASignInCannotBeApprovedOnceItHasExpired(t *testing.T) {
	t.Parallel()
	f := sessionStore(t)
	f.createDeviceAuthorization(deviceAuthorization("hash-1", "WDJBMJHT"))

	err := f.store.DecideDeviceAuthorization(t.Context(), "WDJBMJHT", authentication.DeviceAuthorization{
		Status: authentication.DeviceAuthorizationApproved, Subject: "alice",
	}, asked.Add(10*time.Minute))

	assert.ErrorIs(t, err, authentication.ErrDeviceAuthorizationNotFound)
}

func TestASessionReadsBackAsTheKindAndLabelItWasCreatedWith(t *testing.T) {
	t.Parallel()
	f := sessionStore(t)
	cli := session("hash-cli", "alice", "")
	cli.Kind = authentication.SessionKindCLI
	cli.Label = "priya-macbook"
	cli.IDToken = ""
	f.createSession(cli)

	read, err := f.store.SessionByHash(t.Context(), "hash-cli")
	require.NoError(t, err)

	assert.Equal(t, authentication.SessionKindCLI, read.Kind)
	assert.Equal(t, "priya-macbook", read.Label)
}

func TestASessionCreatedWithoutAKindIsABrowsers(t *testing.T) {
	t.Parallel()
	f := sessionStore(t)
	f.createSession(session("hash-1", "alice", "sid-1"))

	read, err := f.store.SessionByHash(t.Context(), "hash-1")
	require.NoError(t, err)

	assert.Equal(t, authentication.SessionKindBrowser, read.Kind)
}

// A command line's session has no sid because it was never signed in at the
// provider, not because the provider sent none; the fallback for a sid that
// matched nothing is not about it.
func TestRevokingASubjectsSessionsWithoutASidLeavesTheirCommandLineSignedIn(t *testing.T) {
	t.Parallel()
	f := sessionStore(t)
	cli := session("hash-cli", "alice", "")
	cli.Kind = authentication.SessionKindCLI
	cli.IDToken = ""
	f.createSession(cli)
	f.createSession(session("hash-browser", "alice", ""))

	revoked, err := f.store.RevokeSessionsBySubjectWithoutIDPSession(t.Context(), "alice", signIn)
	require.NoError(t, err)

	assert.Equal(t, 1, revoked)
	assert.Equal(t, 1, f.count(`select count(*) from sessions where id_hash = 'hash-cli' and revoked_at is null`))
}

func TestRevokingASubjectsSessionsEndsTheirCommandLineToo(t *testing.T) {
	t.Parallel()
	f := sessionStore(t)
	cli := session("hash-cli", "alice", "")
	cli.Kind = authentication.SessionKindCLI
	cli.IDToken = ""
	f.createSession(cli)

	revoked, err := f.store.RevokeSessionsBySubject(t.Context(), "alice", signIn)
	require.NoError(t, err)

	assert.Equal(t, 1, revoked)
}
