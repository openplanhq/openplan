package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/url"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/config"
	"github.com/vishu42/openplan/internal/postgres"
	"github.com/vishu42/openplan/internal/postgres/postgrestest"
)

// What openplan-api make-admin prints and what it changes, on a database an
// openplan has started on. Each test runs the words as main does, against a
// real Postgres, unless it is about never reaching one.

const usage = `Usage:
  openplan-api                           start the api
  openplan-api make-admin <id>           make someone who has signed in an admin
  openplan-api make-admin --only <id>    the same, and take the admin role from everyone else
`

// install is a started openplan's database, with its settings.
type install struct {
	t    *testing.T
	env  map[string]string
	pool *pgxpool.Pool
	auth *authorization.Authorization
}

// startedInstall is an install where ada, an admin, and pat, who has no role,
// have signed in.
func startedInstall(t *testing.T) install {
	t.Helper()
	databaseURL := postgrestest.URL(t)
	require.NoError(t, authorization.Migrate(t.Context(), os.Getenv(postgrestest.DSNVariable)))
	pool, err := postgres.NewPool(t.Context(), databaseURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	require.NoError(t, postgres.Migrate(t.Context(), pool))
	// OpenFGA's tables are shared by every test, so each has a store of its own.
	storeName := pool.Config().ConnConfig.RuntimeParams["search_path"]
	storeName, _, _ = strings.Cut(storeName, ",")
	auth, err := authorization.New(t.Context(), pool, storeName)
	require.NoError(t, err)
	t.Cleanup(auth.Close)

	i := install{t: t, pool: pool, auth: auth, env: map[string]string{"POSTGRES_URL": databaseURL, "OPENFGA_STORE_NAME": storeName}}
	i.signedIn("ada", "Ada", "ada@example.com")
	i.signedIn("pat", "Pat", "pat@example.com")
	i.give("ada", authorization.RelationAdmin)
	return i
}

func (i install) signedIn(sub, name, email string) {
	i.t.Helper()
	require.NoError(i.t, postgres.NewStore(i.pool).UpsertUser(i.t.Context(), app.UserProfile{Sub: sub, DisplayName: name, Email: email}, time.Now()))
}

func (i install) give(sub string, role authorization.Relation) {
	i.t.Helper()
	require.NoError(i.t, i.auth.Grant(i.t.Context(), i.grant(sub, role)))
}

func (i install) grant(sub string, role authorization.Relation) authorization.Grant {
	i.t.Helper()
	subject, err := authorization.SubjectFromOIDCSub(sub)
	require.NoError(i.t, err)
	grant, err := authorization.NewGrant(subject, authorization.Platform, role)
	require.NoError(i.t, err)
	return grant
}

// roles are the platform's roles, as "sub=role".
func (i install) roles() []string {
	i.t.Helper()
	grants, err := i.auth.ListGrants(i.t.Context(), authorization.Platform)
	require.NoError(i.t, err)
	held := []string{}
	for _, grant := range grants {
		held = append(held, grant.Subject().ID()+"="+grant.Relation().String())
	}
	return held
}

func (i install) recorded() int {
	i.t.Helper()
	var n int
	require.NoError(i.t, i.pool.QueryRow(i.t.Context(), `select count(*) from security_audit_log`).Scan(&n))
	return n
}

// ran is what a run of the program left on the terminal.
type ran struct {
	code           int
	stdout, stderr string
}

func (i install) run(words ...string) ran {
	i.t.Helper()
	return i.runOver(openAdminsOnPostgres, words...)
}

func (i install) runOver(open openAdmins, words ...string) ran {
	i.t.Helper()
	return runWith(i.t.Context(), i.env, open, words...)
}

func runWith(ctx context.Context, env map[string]string, open openAdmins, words ...string) ran {
	var stdout, stderr bytes.Buffer
	code := runWords(ctx, words, func(name string) string { return env[name] }, &stdout, &stderr, open)
	return ran{code, stdout.String(), stderr.String()}
}

// @openspec backend/auth/first-admin#others-are-admins
func TestMakeAdmin_SaysWhoIsAnAdminNow(t *testing.T) {
	t.Parallel()
	i := startedInstall(t)

	got := i.run("make-admin", "pat")

	assert.Equal(t, ran{code: 0, stdout: `pat "Pat" "pat@example.com" is an admin.
If openplan is open in their browser, they need to reload the page.
`}, got)
	assert.Equal(t, []string{"ada=admin", "pat=admin"}, i.roles())
}

// @openspec backend/auth/first-admin#nobody-is-an-admin-yet
func TestMakeAdmin_MakesTheFirstAdminOfAnInstall(t *testing.T) {
	t.Parallel()
	i := startedInstall(t)
	require.NoError(t, i.auth.Revoke(t.Context(), i.grant("ada", authorization.RelationAdmin)))

	got := i.run("make-admin", "pat")

	assert.Equal(t, 0, got.code)
	assert.Equal(t, []string{"pat=admin"}, i.roles())
}

func TestMakeAdmin_AgainSaysTheSame(t *testing.T) {
	t.Parallel()
	i := startedInstall(t)
	first := i.run("make-admin", "pat")

	again := i.run("make-admin", "pat")

	assert.Equal(t, first, again)
}

func TestMakeAdmin_ShowsNamesThatCouldMisleadATerminalAsCodes(t *testing.T) {
	t.Parallel()
	i := startedInstall(t)
	// A right-to-left override, a line break, a quote and a letter that draws
	// nothing.
	i.signedIn("pat", "Pat\u202e\n\"\u3164", "pat@example.com")

	got := i.run("make-admin", "pat")

	assert.Equal(t, `pat "Pat\u202e\n\"\u3164" "pat@example.com" is an admin.
If openplan is open in their browser, they need to reload the page.
`, got.stdout)
}

func TestMakeAdmin_SaysWhenThereIsNoEmail(t *testing.T) {
	t.Parallel()
	i := startedInstall(t)
	i.signedIn("pat", "Pat", "")

	got := i.run("make-admin", "pat")

	assert.Contains(t, got.stdout, `pat "Pat" no email is an admin.`)
}

func TestMakeAdmin_WarnsAboutAnAccountThatComesWithOpenplan(t *testing.T) {
	t.Parallel()
	const warning = `This account comes with openplan and its password is public, unless you changed it. On a real server, change it in Dex's config or make your own account an admin instead.
`
	for name, sub := range map[string]string{
		"admin@openplan.local":  "CiQ3YzRiMmYwZS0zZDFhLTRlOGItOWY2Yy0yYTVkOGUxYjBjNDcSBWxvY2Fs",
		"member@openplan.local": "CiRlNDIwODE0OC1iOGVlLTRkZWUtOGFmYS02ZDQzMzcyNGQ1YTkSBWxvY2Fs",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			i := startedInstall(t)
			i.signedIn(sub, "openplan", name)

			for _, words := range [][]string{{"make-admin", sub}, {"make-admin", "--only", sub}} {
				got := i.run(words...)

				assert.Equal(t, 0, got.code)
				assert.True(t, strings.HasSuffix(got.stdout, "they need to reload the page.\n"+warning), got.stdout)
			}
		})
	}
}

// An account's id comes from its userID in the config openplan ships, so a
// changed userID there would silence the warning.
func TestShippedAccounts_AreTheOnesInDexsConfig(t *testing.T) {
	raw, err := os.ReadFile("../../deploy/dex/config.yaml")
	require.NoError(t, err)
	var dex struct {
		StaticPasswords []struct {
			UserID string `yaml:"userID"`
		} `yaml:"staticPasswords"`
	}
	require.NoError(t, yaml.Unmarshal(raw, &dex))
	require.Len(t, dex.StaticPasswords, 2)

	for _, account := range dex.StaticPasswords {
		// Dex's id is base64url of a protobuf: field 1 the user's ID, field 2
		// the connector's, "local" for password accounts.
		id := base64.RawURLEncoding.EncodeToString([]byte("\x0a\x24" + account.UserID + "\x12\x05local"))
		assert.Contains(t, shippedAccounts, id)
	}
}

// @openspec backend/auth/first-admin#someone-who-has-never-signed-in
func TestMakeAdmin_SomeoneWhoNeverSignedInChangesNothing(t *testing.T) {
	t.Parallel()
	typed := map[string]struct{ id, shown string }{
		"a typo":                 {"patt", `"patt"`},
		"an email":               {"pat@example.com", `"pat@example.com"`},
		"an id no role can name": {"pat:x", `"pat:x"`},
		"bytes that are no text": {"pat\xff", `"pat\xff"`},
	}
	for name, tc := range typed {
		for _, only := range []bool{false, true} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				i := startedInstall(t)
				words := []string{"make-admin", tc.id}
				if only {
					words = []string{"make-admin", "--only", tc.id}
				}

				got := i.run(words...)

				assert.Equal(t, ran{code: 1, stderr: "Nobody with the id " + tc.shown + ` has signed in to this openplan. Nothing changed.
make-admin takes an id, not an email. Have the person sign in, then open /v1/me on openplan's address in the same browser: their id is the value of "sub".
`}, got)
				assert.Equal(t, []string{"ada=admin"}, i.roles())
				assert.Zero(t, i.recorded())
			})
		}
	}
}

func TestMakeAdmin_SaysWhenAnIDCannotHoldARole(t *testing.T) {
	// OpenFGA reads the colon as "a type, then an id".
	t.Parallel()
	i := startedInstall(t)
	i.signedIn("pat:x", "Pat", "")

	got := i.run("make-admin", "pat:x")

	assert.Equal(t, 1, got.code)
	assert.Contains(t, got.stderr, "make-admin didn't finish: openplan can't give a role to that id\n")
}

// @openspec backend/auth/first-admin#there-are-other-admins
func TestMakeOnlyAdmin_ListsWhoLostTheRole(t *testing.T) {
	t.Parallel()
	i := startedInstall(t)
	i.give("ghost", authorization.RelationAdmin) // nobody has signed in as them

	got := i.run("make-admin", "--only", "pat")

	assert.Equal(t, ran{code: 0, stdout: `pat "Pat" "pat@example.com" is the only admin now.
No longer an admin:
  ada "Ada" "ada@example.com"
  ghost
Roles on stacks haven't changed. Check each stack's Access page too.
If openplan is open in their browser, they need to reload the page.
`}, got)
	assert.Equal(t, []string{"pat=admin"}, i.roles())
}

func TestMakeOnlyAdmin_LeavesTheListOutWhenNobodyLostTheRole(t *testing.T) {
	t.Parallel()
	i := startedInstall(t)

	got := i.run("make-admin", "--only", "ada")

	assert.Equal(t, ran{code: 0, stdout: `ada "Ada" "ada@example.com" is the only admin now.
Roles on stacks haven't changed. Check each stack's Access page too.
If openplan is open in their browser, they need to reload the page.
`}, got)
}

// usersOnce answers the first lookup, and fails or hangs on the next: the
// database went away once the change was saved.
type usersOnce struct {
	app.UserRepository
	next  func(context.Context) error
	asked bool
}

func (u *usersOnce) UsersBySubs(ctx context.Context, subs []string) (map[string]app.UserProfile, error) {
	if u.asked {
		return nil, u.next(ctx)
	}
	u.asked = true
	return u.UserRepository.UsersBySubs(ctx, subs)
}

func TestMakeOnlyAdmin_ListsIDsWhenTheNamesCannotBeReadAnyMore(t *testing.T) {
	// The roles are saved, and a second run would no longer know who lost
	// theirs, so this one has to say.
	t.Parallel()
	i := startedInstall(t)
	open := func(ctx context.Context, settings config.MakeAdminConfig) (app.UserRepository, openMaker, error) {
		users, maker, err := openAdminsOnPostgres(ctx, settings)
		return &usersOnce{UserRepository: users, next: func(context.Context) error { return errors.New("connection reset") }}, maker, err
	}

	got := i.runOver(open, "make-admin", "--only", "pat")

	assert.Equal(t, 0, got.code)
	assert.Contains(t, got.stdout, "No longer an admin:\n  ada\nRoles on stacks")
}

// theirs is an install in memory, for the tests of the clock.
type theirs struct {
	app.UserRepository
	make func(context.Context) ([]string, error)
}

func (theirs) UsersBySubs(context.Context, []string) (map[string]app.UserProfile, error) {
	return map[string]app.UserProfile{"pat": {Sub: "pat", DisplayName: "Pat"}}, nil
}

func (i theirs) Make(ctx context.Context, _, _ string, _ bool) ([]string, error) { return i.make(ctx) }

var anyDatabase = map[string]string{"POSTGRES_URL": "postgres://openplan@localhost/openplan"}

func TestMakeAdmin_EndsAfter30SecondsWhateverTheDatabaseDoes(t *testing.T) {
	// OpenFGA reads roles without the caller's deadline, so a database that
	// stops answering would otherwise hold the command for good.
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		defer close(release)
		stuck := theirs{make: func(context.Context) ([]string, error) { <-release; return nil, nil }}
		open := func(context.Context, config.MakeAdminConfig) (app.UserRepository, openMaker, error) {
			return stuck, func(context.Context) (adminMaker, error) { return stuck, nil }, nil
		}
		start := time.Now()

		got := runWith(t.Context(), anyDatabase, open, "make-admin", "pat")

		assert.Equal(t, 30*time.Second, time.Since(start))
		assert.Equal(t, ran{code: 1, stderr: `make-admin didn't finish: it took longer than 30 seconds
It is safe to run the same line again. Run it inside the running api container, once the api is up.
`}, got)
	})
}

func TestMakeAdmin_SaysWhenItIsInterrupted(t *testing.T) {
	ctx, interrupt := context.WithCancel(t.Context())
	interrupted := theirs{make: func(ctx context.Context) ([]string, error) { interrupt(); return nil, ctx.Err() }}
	open := func(context.Context, config.MakeAdminConfig) (app.UserRepository, openMaker, error) {
		return interrupted, func(context.Context) (adminMaker, error) { return interrupted, nil }, nil
	}

	got := runWith(ctx, anyDatabase, open, "make-admin", "pat")

	assert.Equal(t, 1, got.code)
	assert.Contains(t, got.stderr, "make-admin didn't finish: it was interrupted\n")
}

func TestMakeOnlyAdmin_WaitsAtMost5SecondsForNames(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		saved := theirs{make: func(context.Context) ([]string, error) { return []string{"ada"}, nil }}
		silent := &usersOnce{UserRepository: saved, next: func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }}
		open := func(context.Context, config.MakeAdminConfig) (app.UserRepository, openMaker, error) {
			return silent, func(context.Context) (adminMaker, error) { return saved, nil }, nil
		}
		start := time.Now()

		got := runWith(t.Context(), anyDatabase, open, "make-admin", "--only", "pat")

		assert.Equal(t, 5*time.Second, time.Since(start))
		assert.Equal(t, 0, got.code)
		assert.Contains(t, got.stdout, "No longer an admin:\n  ada\n")
	})
}

func TestWrongWords_PrintTheUsageWithoutOpeningTheDatabase(t *testing.T) {
	wrong := map[string][]string{
		"help":                     {"help"},
		"an unknown word":          {"serve"},
		"no id":                    {"make-admin"},
		"an empty id":              {"make-admin", ""},
		"two ids":                  {"make-admin", "pat", "ada"},
		"--only with no id":        {"make-admin", "--only"},
		"--only with an empty id":  {"make-admin", "--only", ""},
		"--only after the id":      {"make-admin", "pat", "--only"},
		"--only with two ids":      {"make-admin", "--only", "pat", "ada"},
		"asking for help with one": {"make-admin", "--help"},
	}
	for name, words := range wrong {
		t.Run(name, func(t *testing.T) {
			opened := false
			open := func(context.Context, config.MakeAdminConfig) (app.UserRepository, openMaker, error) {
				opened = true
				return nil, nil, errors.New("opened")
			}

			got := runWith(t.Context(), anyDatabase, open, words...)

			assert.Equal(t, ran{code: 2, stderr: usage}, got)
			assert.False(t, opened)
		})
	}
}

// databaseURL is the test database's address with change made to it.
func databaseURL(t *testing.T, change func(*url.URL)) string {
	t.Helper()
	dsn := os.Getenv(postgrestest.DSNVariable)
	if dsn == "" {
		t.Skipf("needs Postgres: set %s", postgrestest.DSNVariable)
	}
	parsed, err := url.Parse(dsn)
	require.NoError(t, err)
	change(parsed)
	return parsed.String()
}

// onTestDatabase runs statements that reach past one schema.
func onTestDatabase(t *testing.T, statements ...string) {
	t.Helper()
	conn, err := pgx.Connect(context.Background(), databaseURL(t, func(*url.URL) {}))
	require.NoError(t, err)
	defer conn.Close(context.Background())
	for _, statement := range statements {
		_, err := conn.Exec(context.Background(), statement)
		require.NoError(t, err)
	}
}

// emptyDatabase is the address of a database of the test's own that no
// openplan has started on. A schema wouldn't do: OpenFGA's tables are in
// public, which every test shares.
func emptyDatabase(t *testing.T) string {
	t.Helper()
	name := "never_started_" + strings.ToLower(rand.Text())
	onTestDatabase(t, "create database "+name)
	t.Cleanup(func() { onTestDatabase(t, "drop database "+name+" with (force)") })
	return databaseURL(t, func(u *url.URL) { u.Path = "/" + name })
}

// fullRole is the address of the test database for a role that may open no
// connection, which Postgres refuses as it does one connection too many.
func fullRole(t *testing.T, password string) string {
	t.Helper()
	name := "full_" + strings.ToLower(rand.Text())
	onTestDatabase(t, "create role "+name+" login connection limit 0 password '"+password+"'")
	t.Cleanup(func() { onTestDatabase(t, "drop role "+name) })
	return databaseURL(t, func(u *url.URL) { u.User = url.UserPassword(name, password) })
}

func TestMakeAdmin_SaysWhyItDidNotFinishAndNeverThePassword(t *testing.T) {
	const secret = "s3cret"
	cases := map[string]struct {
		url    func(t *testing.T) string
		reason string
	}{
		"no database set": {
			func(*testing.T) string { return "" },
			"invalid config: POSTGRES_URL is required",
		},
		"a url that isn't one": {
			func(*testing.T) string { return secret },
			"POSTGRES_URL isn't a valid Postgres URL, or names a file that isn't here",
		},
		"a certificate that isn't there": {
			func(*testing.T) string {
				return "postgres://openplan:" + secret + "@127.0.0.1:1/openplan?sslmode=verify-full&sslrootcert=/no/such/ca.crt"
			},
			"POSTGRES_URL isn't a valid Postgres URL, or names a file that isn't here",
		},
		"nothing listening": {
			func(*testing.T) string { return "postgres://openplan:" + secret + "@127.0.0.1:1/openplan" },
			"Postgres can't be reached at the address in POSTGRES_URL",
		},
		"an @ in the password that isn't escaped": {
			func(*testing.T) string { return "postgres://openplan:pa@" + secret + "@127.0.0.1:1/openplan" },
			"Postgres can't be reached at the address in POSTGRES_URL",
		},
		"the wrong password": {
			func(t *testing.T) string {
				return databaseURL(t, func(u *url.URL) { u.User = url.UserPassword(u.User.Username(), secret) })
			},
			"Postgres refused the user or password in POSTGRES_URL",
		},
		"a database that isn't there": {
			func(t *testing.T) string { return databaseURL(t, func(u *url.URL) { u.Path = "/no_such_database" }) },
			"the database in POSTGRES_URL doesn't exist",
		},
		"no connection left": {
			func(t *testing.T) string { return fullRole(t, secret) },
			"Postgres refused the connection (SQLSTATE 53300)", // too_many_connections
		},
		"a database openplan never started on": {
			emptyDatabase,
			"openplan has never started on this database",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			env := map[string]string{"POSTGRES_URL": tc.url(t)}

			got := runWith(t.Context(), env, openAdminsOnPostgres, "make-admin", "pat")

			assert.Equal(t, ran{code: 1, stderr: "make-admin didn't finish: " + tc.reason + `
It is safe to run the same line again. Run it inside the running api container, once the api is up.
`}, got)
			assert.NotContains(t, got.stderr, secret)
		})
	}
}

func TestMakeAdmin_FailsWhenThePermissionStoreIsNotTheApis(t *testing.T) {
	// Another name would be an empty store of its own: the role would be
	// given there, and the api would never see it.
	t.Parallel()
	i := startedInstall(t)
	mistyped := i.env["OPENFGA_STORE_NAME"] + "-typo"
	i.env["OPENFGA_STORE_NAME"] = mistyped

	got := i.run("make-admin", "pat")

	assert.Equal(t, 1, got.code)
	assert.Contains(t, got.stderr, "make-admin didn't finish: there is no permission store called "+mistyped+": check OPENFGA_STORE_NAME\n")
	var stores int
	require.NoError(t, i.pool.QueryRow(t.Context(), `select count(*) from public.store where name = $1`, mistyped).Scan(&stores))
	assert.Zero(t, stores)
}

func TestMakeAdmin_SaysWhenTheApiHasNotUpgradedTheDatabaseYet(t *testing.T) {
	// The api asks Dex before it migrates, so an upgrade with Dex down leaves
	// a new image on the old schema.
	t.Parallel()
	i := startedInstall(t)
	_, err := i.pool.Exec(t.Context(), `drop table platform_role_turn`)
	require.NoError(t, err)

	got := i.run("make-admin", "pat")

	assert.Equal(t, 1, got.code)
	assert.Contains(t, got.stderr, "make-admin didn't finish: this openplan-api is another version than the one that started on this database\n")
}

func TestMakeAdmin_FailsWhenItCannotBeRecorded(t *testing.T) {
	t.Parallel()
	i := startedInstall(t)
	_, err := i.pool.Exec(t.Context(), `alter table security_audit_log add constraint full_disk check (false) not valid`)
	require.NoError(t, err)

	got := i.run("make-admin", "pat")

	assert.Equal(t, 1, got.code)
	assert.Contains(t, got.stderr, "make-admin didn't finish: ")
	assert.Contains(t, got.stderr, "full_disk")
	assert.Equal(t, []string{"ada=admin"}, i.roles())
}
