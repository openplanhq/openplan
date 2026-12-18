package app_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/app/apptest"
	"github.com/vishu42/openplan/internal/domain"
)

// Lists page by an opaque cursor that names the list it belongs to. A page
// never ends with a cursor that leads nowhere, and a cursor from one list is
// refused by another.

func templatesCreatedAt(minutes ...int) []domain.Template {
	templates := make([]domain.Template, 0, len(minutes))
	for _, minute := range minutes {
		templates = append(templates, domain.Template{
			ID:        domain.TemplateID(fmt.Sprintf("tpl-%d", minute)),
			CreatedAt: apptest.Now.Add(-time.Duration(minute) * time.Minute),
		})
	}
	return templates
}

func templateCursor(template domain.Template) app.TemplateCursor {
	return app.TemplateCursor{CreatedAt: template.CreatedAt, ID: template.ID}
}

func TestPageFrom_ExtraRowOnlyProvesANextPage(t *testing.T) {
	// Fetched with limit+1: three rows for a page of two.
	rows := templatesCreatedAt(1, 2, 3)

	page := app.PageFrom(rows, 2, "templates", templateCursor)

	assert.Equal(t, rows[:2], page.Items)
	next, err := app.DecodeCursor[app.TemplateCursor]("templates", page.NextCursor)
	require.NoError(t, err)
	assert.Equal(t, templateCursor(rows[1]), *next, "the next page resumes after the last row this page kept")
}

func TestPageFrom_FullLastPageHasNoNextCursor(t *testing.T) {
	rows := templatesCreatedAt(1, 2)

	page := app.PageFrom(rows, 2, "templates", templateCursor)

	assert.Equal(t, rows, page.Items)
	assert.Empty(t, page.NextCursor)
}

func TestPageFrom_NoRowsIsAnEmptyListNotNil(t *testing.T) {
	// Encodes as [] rather than null for clients.
	page := app.PageFrom[domain.Template](nil, 2, "templates", templateCursor)

	assert.NotNil(t, page.Items)
	assert.Empty(t, page.Items)
}

func TestDecodeCursor_EmptyCursorIsTheFirstPage(t *testing.T) {
	after, err := app.DecodeCursor[app.TemplateCursor]("templates", "")

	require.NoError(t, err)
	assert.Nil(t, after)
}

func TestDecodeCursor_CursorOfAnotherListIsRefused(t *testing.T) {
	stacksCursor := app.EncodeCursor("stacks", app.TemplateCursor{CreatedAt: apptest.Now, ID: "tpl-1"})

	_, err := app.DecodeCursor[app.TemplateCursor]("templates", stacksCursor)

	require.ErrorIs(t, err, app.ErrInvalidQuery)
	problems := app.FieldErrors(err)
	require.Len(t, problems, 1)
	assert.Equal(t, "cursor", problems[0].Parameter)
}

func TestDecodeCursor_TokenThatIsNotACursorIsRefused(t *testing.T) {
	_, err := app.DecodeCursor[app.TemplateCursor]("templates", "not-a-cursor!")

	require.ErrorIs(t, err, app.ErrInvalidQuery)
}

func TestDecodeCursor_CursorNamingNoRowIsRefused(t *testing.T) {
	// It decodes, but a zero time and empty id is no position in any list.
	empty := app.EncodeCursor("templates", app.TemplateCursor{})

	_, err := app.DecodeCursor[app.TemplateCursor]("templates", empty)

	require.ErrorIs(t, err, app.ErrInvalidQuery)
}

func TestPageRequestValidate_LimitOutsideOneToMaxIsRefused(t *testing.T) {
	for _, limit := range []int{0, app.MaxPageLimit + 1} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			err := app.PageRequest{Limit: limit}.Validate()

			require.ErrorIs(t, err, app.ErrInvalidCommand)
		})
	}
}

func TestPageRequestValidate_LimitAtEitherBoundIsAccepted(t *testing.T) {
	for _, limit := range []int{1, app.MaxPageLimit} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			err := app.PageRequest{Limit: limit}.Validate()

			require.NoError(t, err)
		})
	}
}

// A cursor is only ever made from a row, and Postgres can't store a NUL, so a
// key holding one was forged; read as a position, it failed in the store with
// its encoding error, a 500.
func TestDecodeCursor_KeyHoldingANULIsRefused(t *testing.T) {
	forged := app.EncodeCursor("templates", app.TemplateCursor{CreatedAt: apptest.Now, ID: "tpl-\x00"})

	_, err := app.DecodeCursor[app.TemplateCursor]("templates", forged)

	require.ErrorIs(t, err, app.ErrInvalidQuery)
	problems := app.FieldErrors(err)
	require.Len(t, problems, 1)
	assert.Equal(t, "cursor", problems[0].Parameter)
}
