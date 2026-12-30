package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/api"
	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/queue"
)

// Paging, through the queue list: its rows come from a queue.Reader (the
// outbox table in production), so the API's own paging is all that runs.
// docs/openapi.yaml, "Lists": ask for up to limit items (1 to 100, default
// 50); while next_cursor is a string, send it back as cursor; on the last
// page it is null. A limit that isn't an integer, or a cursor the list never
// gave out, is 400 invalid-query.

// queueRows is the outbox as ListByActor reads it: newest first, each actor
// seeing only their own rows after the cursor.
type queueRows struct {
	rows map[string][]queue.Status
}

func (q queueRows) ListByActor(_ context.Context, _, actor string, after *queue.Cursor, limit int) ([]queue.Status, error) {
	listed := []queue.Status{}
	for _, row := range q.rows[actor] {
		if after != nil && !queuedBefore(row, *after) {
			continue
		}
		if len(listed) == limit {
			break
		}
		listed = append(listed, row)
	}
	return listed, nil
}

// queuedBefore reports whether row comes after the cursor, newest first.
func queuedBefore(row queue.Status, cursor queue.Cursor) bool {
	return row.CreatedAt.Before(cursor.CreatedAt) || (row.CreatedAt.Equal(cursor.CreatedAt) && row.ID < cursor.ID)
}

var queuedAt = time.Date(2026, 11, 29, 11, 0, 0, 0, time.UTC)

// quinnsQueue holds two of quinn's syncs, the newer one delivered, and one of
// someone else's.
func quinnsQueue() api.ServerOption {
	delivered := queuedAt.Add(2 * time.Minute)
	return api.WithQueueReader(queueRows{rows: map[string][]queue.Status{
		"quinn": {
			{ID: 2, Kind: "template_sync", State: queue.StateDelivered, Summary: "Sync acme/infra@main", CreatedAt: queuedAt.Add(time.Minute), DeliveredAt: &delivered},
			{ID: 1, Kind: "template_sync", State: queue.StatePending, Attempts: 3, LastError: "github: 502", CreatedAt: queuedAt},
		},
		"someone-else": {
			{ID: 3, Kind: "template_sync", State: queue.StatePending, Summary: "Sync acme/secret@main", CreatedAt: queuedAt},
		},
	}})
}

// The two rows as the API shows them. Summary falls back to the kind when a
// row has none.
const (
	newerQueueItem = `{"kind":"template_sync","state":"delivered","summary":"Sync acme/infra@main","attempts":0,"last_error":"",` +
		`"created_at":"2026-11-29T11:01:00Z","delivered_at":"2026-11-29T11:02:00Z"}`
	olderQueueItem = `{"kind":"template_sync","state":"pending","summary":"template_sync","attempts":3,"last_error":"github: 502",` +
		`"created_at":"2026-11-29T11:00:00Z"}`
)

const queuePath = tenantRoot + "/queue"

// @openspec backend/auth/roles#someone-with-no-role
// @openspec backend/auth/visibility#what-someone-asked-openplan-to-do
func TestListQueue_OnePageListsOnlyTheCallersItemsWithANullCursor(t *testing.T) {
	h := newHarness(t, quinnsQueue())

	response := h.call("quinn", http.MethodGet, queuePath, "")

	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"items":[`+newerQueueItem+`,`+olderQueueItem+`],"next_cursor":null}`, response.Body.String())
}

func TestListQueue_NothingQueuedIsAnEmptyListNotNull(t *testing.T) {
	h := newHarness(t, quinnsQueue())

	response := h.call("nobody", http.MethodGet, queuePath, "")

	assert.JSONEq(t, `{"items":[],"next_cursor":null}`, response.Body.String())
}

type listPage struct {
	Items      []json.RawMessage `json:"items"`
	NextCursor *string           `json:"next_cursor"`
}

func decodePage(t *testing.T, body []byte) listPage {
	t.Helper()
	var page listPage
	require.NoError(t, json.Unmarshal(body, &page))
	return page
}

func TestListQueue_FullPageHandsOutACursor(t *testing.T) {
	h := newHarness(t, quinnsQueue())

	response := h.call("quinn", http.MethodGet, queuePath+"?limit=1", "")

	page := decodePage(t, response.Body.Bytes())
	require.Len(t, page.Items, 1)
	assert.JSONEq(t, newerQueueItem, string(page.Items[0]))
	assert.NotNil(t, page.NextCursor)
}

func TestListQueue_CursorResumesAfterThePreviousPageAndTheLastPageEndsNull(t *testing.T) {
	h := newHarness(t, quinnsQueue())
	first := decodePage(t, h.call("quinn", http.MethodGet, queuePath+"?limit=1", "").Body.Bytes())
	require.NotNil(t, first.NextCursor)

	response := h.call("quinn", http.MethodGet, queuePath+"?limit=1&cursor="+url.QueryEscape(*first.NextCursor), "")

	assert.JSONEq(t, `{"items":[`+olderQueueItem+`],"next_cursor":null}`, response.Body.String())
}

func TestListQueue_LimitThatIsNotAnIntegerIsInvalidQuery(t *testing.T) {
	h := newHarness(t, quinnsQueue())

	response := h.call("quinn", http.MethodGet, queuePath+"?limit=ten", "")

	assert.Equal(t, http.StatusBadRequest, response.Code)
	assert.JSONEq(t, `{"type":"https://openplan.run/problems/invalid-query","title":"The query string can't be read","status":400,`+
		`"detail":"limit must be an integer","request_id":"req-1",`+
		`"errors":[{"parameter":"limit","issue":"invalid_format","detail":"limit must be an integer"}]}`, response.Body.String())
}

// limitOutOfRangeBody is the documented InvalidPaging problem.
const limitOutOfRangeBody = `{"type":"https://openplan.run/problems/validation-failed","title":"The request has invalid fields","status":422,` +
	`"detail":"limit must be between 1 and 100","request_id":"req-1",` +
	`"errors":[{"parameter":"limit","issue":"out_of_range","detail":"limit must be between 1 and 100"}]}`

func TestListQueue_LimitOfZeroIsOutOfRange(t *testing.T) {
	h := newHarness(t, quinnsQueue())

	response := h.call("quinn", http.MethodGet, queuePath+"?limit=0", "")

	assert.Equal(t, http.StatusUnprocessableEntity, response.Code)
	assert.JSONEq(t, limitOutOfRangeBody, response.Body.String())
}

func TestListQueue_LimitOf101IsOutOfRange(t *testing.T) {
	h := newHarness(t, quinnsQueue())

	response := h.call("quinn", http.MethodGet, queuePath+"?limit=101", "")

	assert.JSONEq(t, limitOutOfRangeBody, response.Body.String())
}

func TestListQueue_LimitOf100IsAccepted(t *testing.T) {
	h := newHarness(t, quinnsQueue())

	response := h.call("quinn", http.MethodGet, queuePath+"?limit=100", "")

	assert.Equal(t, http.StatusOK, response.Code)
}

// unknownCursorBody is the documented InvalidQuery problem for a cursor.
const unknownCursorBody = `{"type":"https://openplan.run/problems/invalid-query","title":"The query string can't be read","status":400,` +
	`"detail":"cursor isn't one this list gave out; start again from the first page","request_id":"req-1",` +
	`"errors":[{"parameter":"cursor","issue":"invalid_format","detail":"cursor isn't one this list gave out; start again from the first page"}]}`

func TestListQueue_CursorThatIsNotOneIsInvalidQuery(t *testing.T) {
	h := newHarness(t, quinnsQueue())

	response := h.call("quinn", http.MethodGet, queuePath+"?cursor=not-a-cursor", "")

	assert.Equal(t, http.StatusBadRequest, response.Code)
	assert.JSONEq(t, unknownCursorBody, response.Body.String())
}

// A cursor belongs to the list that gave it out.
func TestListQueue_AnotherListsCursorIsInvalidQuery(t *testing.T) {
	h := newHarness(t, quinnsQueue())
	templatesCursor := app.EncodeCursor("templates", app.TemplateCursor{CreatedAt: queuedAt, ID: "tpl-1"})

	response := h.call("quinn", http.MethodGet, queuePath+"?cursor="+templatesCursor, "")

	assert.JSONEq(t, unknownCursorBody, response.Body.String())
}

func TestListQueue_WithoutAReaderIsQueueUnavailable(t *testing.T) {
	h := newHarness(t)

	response := h.call("quinn", http.MethodGet, queuePath, "")

	assert.Equal(t, http.StatusServiceUnavailable, response.Code)
	assert.JSONEq(t, `{"type":"https://openplan.run/problems/queue-unavailable","title":"The queue isn't configured","status":503,`+
		`"detail":"The API was started without a queue reader. An operator has to configure one.","request_id":"req-1"}`, response.Body.String())
}

func TestListQueue_WithoutAPrincipalIs401(t *testing.T) {
	h := newHarness(t, quinnsQueue())

	response := h.call(anonymous, http.MethodGet, queuePath, "")

	assert.JSONEq(t, unauthorizedBody, response.Body.String())
}
