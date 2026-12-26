package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/config"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/postgres"
	"github.com/vishu42/openplan/internal/strval"
)

// openplan-api make-admin <id> makes the first admin of an install, and gets
// people back in when no admin can. It asks nobody for permission: whoever can
// run a program beside the api already has its database.

const (
	usageText = `Usage:
  openplan-api                           start the api
  openplan-api make-admin <id>           make someone who has signed in an admin
  openplan-api make-admin --only <id>    the same, and take the admin role from everyone else
`
	nobodyText = `Nobody with the id %s has signed in to this openplan. Nothing changed.
make-admin takes an id, not an email. Have the person sign in, then open /v1/me on openplan's address in the same browser: their id is the value of "sub".
`
	didNotFinishText = `make-admin didn't finish: %s
It is safe to run the same line again. Run it inside the running api container, once the api is up.
`
	publicPasswordText = `This account comes with openplan and its password is public, unless you changed it. On a real server, change it in Dex's config or make your own account an admin instead.
`
)

const (
	makeAdminLimit = 30 * time.Second
	// namesLimit is how long the names of those who lost the role may take,
	// once it is taken from them.
	namesLimit = 5 * time.Second
)

// shippedAccounts are the ids of the accounts in the Dex configs openplan
// ships, admin@openplan.local and member@openplan.local. Dex makes an id from
// the account's userID there, so changing the password doesn't change it.
var shippedAccounts = map[string]bool{
	"CiQ3YzRiMmYwZS0zZDFhLTRlOGItOWY2Yy0yYTVkOGUxYjBjNDcSBWxvY2Fs": true,
	"CiRlNDIwODE0OC1iOGVlLTRkZWUtOGFmYS02ZDQzMzcyNGQ1YTkSBWxvY2Fs": true,
}

// Why make-admin stops, beyond what the database and the permission store say.
var (
	errNeverSignedIn = errors.New("nobody with that id has signed in")
	errNotAURL       = errors.New("POSTGRES_URL isn't a valid Postgres URL, or names a file that isn't here")
	errCannotHold    = errors.New("openplan can't give a role to that id")
)

// adminMaker is app.PlatformAdmins, which the tests of the clock replace.
type adminMaker interface {
	Make(ctx context.Context, actor, sub string, only bool) (removed []string, err error)
}

// openMaker opens the permission store. It is a step of its own because it can
// change what is stored, which has to wait until the id is known.
type openMaker func(context.Context) (adminMaker, error)

// openAdmins opens what make-admin works on, until ctx ends.
type openAdmins func(context.Context, config.MakeAdminConfig) (app.UserRepository, openMaker, error)

func openAdminsOnPostgres(ctx context.Context, settings config.MakeAdminConfig) (app.UserRepository, openMaker, error) {
	pool, err := postgres.NewPool(ctx, settings.PostgresURL)
	if err != nil {
		// Not err: the parser's text can repeat the password.
		return nil, nil, errNotAURL
	}
	// Closing waits for a query that hangs, so nobody waits for it.
	context.AfterFunc(ctx, pool.Close)
	store := postgres.NewStore(pool)
	return store, func(ctx context.Context) (adminMaker, error) {
		auth, err := authorization.Open(ctx, pool, settings.OpenFGAStoreName)
		if err != nil {
			return nil, err
		}
		context.AfterFunc(ctx, auth.Close)
		return app.PlatformAdmins{Work: store, Authorization: auth, TenantID: settings.TenantID}, nil
	}, nil
}

// runWords runs the words after openplan-api and returns the exit code.
func runWords(ctx context.Context, words []string, getenv func(string) string, stdout, stderr io.Writer, open openAdmins) int {
	id, only, ok := makeAdminWords(words)
	if !ok {
		_, _ = io.WriteString(stderr, usageText)
		return 2
	}
	ctx, cancel := context.WithTimeout(ctx, makeAdminLimit)
	defer cancel()

	made, err := makeAdminWithin(ctx, getenv, id, only, open)
	switch {
	case errors.Is(err, errNeverSignedIn):
		_, _ = fmt.Fprintf(stderr, nobodyText, quoted(id))
		return 1
	case err != nil:
		_, _ = fmt.Fprintf(stderr, didNotFinishText, whyNotFinished(ctx, err))
		return 1
	}
	_, _ = io.WriteString(stdout, made.text(ctx, only))
	return 0
}

// makeAdminWords reads "make-admin <id>" and "make-admin --only <id>". An id
// never starts with a dash, so an option in the wrong place isn't one.
func makeAdminWords(words []string) (id string, only, ok bool) {
	if len(words) == 3 && words[1] == "--only" {
		only, words = true, []string{words[0], words[2]}
	}
	if len(words) != 2 || words[0] != "make-admin" || words[1] == "" || strings.HasPrefix(words[1], "-") {
		return "", false, false
	}
	return words[1], only, true
}

// madeAdmin is what a run that finished did.
type madeAdmin struct {
	person  app.UserProfile
	removed []string // the ids of those who lost the role
	users   app.UserRepository
}

// makeAdminWithin is makeSignedInAdmin, given up when ctx ends: OpenFGA reads
// roles without the caller's deadline, so a database that stops answering would
// hold the command for good.
func makeAdminWithin(ctx context.Context, getenv func(string) string, id string, only bool, open openAdmins) (madeAdmin, error) {
	type outcome struct {
		made madeAdmin
		err  error
	}
	finished := make(chan outcome, 1)
	go func() {
		made, err := makeSignedInAdmin(ctx, getenv, id, only, open)
		finished <- outcome{made, err}
	}()
	select {
	case o := <-finished:
		return o.made, o.err
	case <-ctx.Done():
		return madeAdmin{}, ctx.Err()
	}
}

func makeSignedInAdmin(ctx context.Context, getenv func(string) string, id string, only bool, open openAdmins) (madeAdmin, error) {
	settings, err := config.LoadMakeAdminConfig(getenv)
	if err != nil {
		return madeAdmin{}, err
	}
	users, openMaker, err := open(ctx, settings)
	if err != nil {
		return madeAdmin{}, err
	}
	person, err := whoSignedIn(ctx, users, id)
	if err != nil {
		return madeAdmin{}, err
	}
	if _, err := authorization.SubjectFromOIDCSub(id); err != nil {
		return madeAdmin{}, errCannotHold
	}
	maker, err := openMaker(ctx)
	if err != nil {
		return madeAdmin{}, err
	}
	removed, err := maker.Make(ctx, domain.AuditActorMakeAdmin, id, only)
	return madeAdmin{person: person, removed: removed, users: users}, err
}

func whoSignedIn(ctx context.Context, users app.UserRepository, id string) (app.UserProfile, error) {
	if !strval.StorableText(id) {
		return app.UserProfile{}, errNeverSignedIn
	}
	people, err := users.UsersBySubs(ctx, []string{id})
	if err != nil {
		if hasSQLState(err, "42P01") { // there is no users table
			return app.UserProfile{}, authorization.ErrNeverStarted
		}
		return app.UserProfile{}, err
	}
	person, ok := people[id]
	if !ok {
		return app.UserProfile{}, errNeverSignedIn
	}
	return person, nil
}

func (made madeAdmin) text(ctx context.Context, only bool) string {
	var text strings.Builder
	if only {
		text.WriteString(shown(made.person) + " is the only admin now.\n")
		if len(made.removed) > 0 {
			text.WriteString("No longer an admin:\n")
			for _, person := range made.removedPeople(ctx) {
				text.WriteString("  " + person + "\n")
			}
		}
		text.WriteString("Roles on stacks haven't changed. Check each stack's Access page too.\n")
	} else {
		text.WriteString(shown(made.person) + " is an admin.\n")
	}
	text.WriteString("If openplan is open in their browser, they need to reload the page.\n")
	if shippedAccounts[made.person.Sub] {
		text.WriteString(publicPasswordText)
	}
	return text.String()
}

// removedPeople are those who lost the role, by name where one can be read.
// Their roles are gone by now and a second run wouldn't know whose they were,
// so without names it lists the ids.
func (made madeAdmin) removedPeople(ctx context.Context) []string {
	ctx, cancel := context.WithTimeout(ctx, namesLimit)
	defer cancel()
	people, err := made.users.UsersBySubs(ctx, made.removed)
	if err != nil {
		people = nil
	}
	lines := make([]string, 0, len(made.removed))
	for _, id := range made.removed {
		if person, ok := people[id]; ok {
			lines = append(lines, shown(person))
		} else {
			lines = append(lines, id)
		}
	}
	return lines
}

// shown is a person on the terminal. The quotes keep an account without an
// email apart from one whose email reads "no email".
//
//	{pat, Pat, pat@example.com}  → pat "Pat" "pat@example.com"
//	{pat, Pat, }                 → pat "Pat" no email
func shown(person app.UserProfile) string {
	email := "no email"
	if person.Email != "" {
		email = quoted(person.Email)
	}
	return person.Sub + " " + quoted(person.DisplayName) + " " + email
}

// quoted is value in double quotes, with every character that a terminal
// wouldn't show, or that changes how the rest reads, as a code. strconv leaves
// some: Go calls a Hangul filler (U+3164) printable, and it draws nothing.
func quoted(value string) string {
	var text strings.Builder
	for _, char := range strconv.Quote(value) {
		if unicode.In(char, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector) {
			text.WriteString(strings.Trim(strconv.QuoteToASCII(string(char)), `"`))
		} else {
			text.WriteRune(char)
		}
	}
	return text.String()
}

// whyNotFinished is err in words for whoever ran the command. A connect error's
// own text is never shown: where the password has an @ that isn't escaped, pgx
// takes what follows for the host, and names it.
func whyNotFinished(ctx context.Context, err error) string {
	var connecting *pgconn.ConnectError
	var refused *pgconn.PgError
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return "it took longer than 30 seconds"
	case ctx.Err() != nil:
		return "it was interrupted"
	case hasSQLState(err, "28P01"), hasSQLState(err, "28000"):
		return "Postgres refused the user or password in POSTGRES_URL"
	case hasSQLState(err, "3D000"):
		return "the database in POSTGRES_URL doesn't exist"
	case errors.As(err, &connecting) && errors.As(err, &refused):
		return "Postgres refused the connection (SQLSTATE " + refused.Code + ")"
	case errors.As(err, &connecting):
		return "Postgres can't be reached at the address in POSTGRES_URL"
	case errors.Is(err, authorization.ErrNeverStarted):
		return authorization.ErrNeverStarted.Error()
	case hasSQLState(err, "42P01"): // a table this version adds isn't there yet
		return authorization.ErrOtherVersion.Error()
	default:
		return err.Error()
	}
}

func hasSQLState(err error, code string) bool {
	var refused *pgconn.PgError
	return errors.As(err, &refused) && refused.Code == code
}
