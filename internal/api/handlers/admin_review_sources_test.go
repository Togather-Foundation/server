package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Togather-Foundation/server/internal/storage/postgres"
	"github.com/stretchr/testify/require"
)

type reviewSourcesQuerier struct {
	postgres.Querier
	params postgres.ListReviewSourcesParams
	rows   []postgres.ListReviewSourcesRow
}

func (q *reviewSourcesQuerier) ListReviewSources(_ context.Context, params postgres.ListReviewSourcesParams) ([]postgres.ListReviewSourcesRow, error) {
	q.params = params
	return q.rows, nil
}

func TestAdminListReviewSources(t *testing.T) {
	store := &reviewSourcesQuerier{rows: []postgres.ListReviewSourcesRow{{
		ID: "70ef88e7-5b1f-470f-9df4-eafd677a087c", Name: "Library",
		FeedUrl: "https://library.example/calendar", PublishedEventCount: 2,
		LatestEventDate: "2026-12-03", // fixed-date: wire format fixture
	}}}
	handler := &AdminHandler{Queries: store, Env: "test"}
	path := "/api/v1/admin/events/provenance-sources"

	t.Run("defaults", func(t *testing.T) {
		before := time.Now().UTC()
		rec := httptest.NewRecorder()
		handler.ListReviewSources(rec, httptest.NewRequest(http.MethodGet, path, nil))
		after := time.Now().UTC()

		require.Equal(t, http.StatusOK, rec.Code)
		require.JSONEq(t, `[{"id":"70ef88e7-5b1f-470f-9df4-eafd677a087c","name":"Library","feed_url":"https://library.example/calendar","published_event_count":2,"latest_event_date":"2026-12-03"}]`, rec.Body.String()) // fixed-date: wire format fixture
		require.EqualValues(t, 50, store.params.PageLimit)
		require.Zero(t, store.params.PageOffset)
		require.False(t, store.params.IncludeEmpty)
		require.WithinRange(t, store.params.WindowStart.Time, before.AddDate(0, 0, -15), after.AddDate(0, 0, -15))
		require.WithinRange(t, store.params.WindowEnd.Time, before.AddDate(0, 0, 91), after.AddDate(0, 0, 91))
	})

	t.Run("empty page and explicit flags", func(t *testing.T) {
		store.rows = nil
		rec := httptest.NewRecorder()
		handler.ListReviewSources(rec, httptest.NewRequest(http.MethodGet, path+"?days=30&limit=10&offset=20&include_empty=true", nil))
		require.Equal(t, http.StatusOK, rec.Code)
		require.JSONEq(t, "[]", rec.Body.String())
		require.EqualValues(t, 10, store.params.PageLimit)
		require.EqualValues(t, 20, store.params.PageOffset)
		require.True(t, store.params.IncludeEmpty)
		require.Equal(t, store.params.WindowStart.Time.AddDate(0, 0, 46), store.params.WindowEnd.Time)
	})

	t.Run("invalid flags", func(t *testing.T) {
		for _, query := range []string{"days=366", "limit=0", "offset=-1", "include_empty=maybe"} {
			rec := httptest.NewRecorder()
			handler.ListReviewSources(rec, httptest.NewRequest(http.MethodGet, path+"?"+query, nil))
			require.Equal(t, http.StatusBadRequest, rec.Code, query)
			require.Contains(t, rec.Header().Get("Content-Type"), "application/problem+json")
		}
	})
}
