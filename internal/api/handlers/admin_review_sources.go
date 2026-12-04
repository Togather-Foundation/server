package handlers

import (
	"fmt"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/Togather-Foundation/server/internal/api/problem"
	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/Togather-Foundation/server/internal/storage/postgres"
	"github.com/jackc/pgx/v5/pgtype"
)

// ListReviewSources lists provenance sources for source-scoped event review.
func (h *AdminHandler) ListReviewSources(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	invalid := func(err error) {
		problem.Write(w, r, http.StatusBadRequest, "https://sel.events/problems/validation-error", "Invalid request", err, h.Env)
	}

	days, err := parseBoundedQueryInt(query, "days", events.DefaultSeriesCandidateDays, seriesCandidatesMinDays, seriesCandidatesMaxDays)
	if err != nil {
		invalid(err)
		return
	}
	limit, err := parseBoundedQueryInt(query, "limit", events.DefaultReviewSourceLimit, 1, 200)
	if err != nil {
		invalid(err)
		return
	}
	offset, err := parseBoundedQueryInt(query, "offset", 0, 0, math.MaxInt32)
	if err != nil {
		invalid(err)
		return
	}
	var includeEmpty bool
	if raw := query.Get("include_empty"); raw != "" {
		includeEmpty, err = strconv.ParseBool(raw)
		if err != nil {
			invalid(FilterError{Field: "include_empty", Message: "must be a boolean"})
			return
		}
	}

	// Match the default series lookback and the one-day allowance for the
	// difference between UTC request dates and venue-local occurrence dates.
	now := time.Now().UTC()
	rows, err := h.Queries.ListReviewSources(r.Context(), postgres.ListReviewSourcesParams{
		WindowStart:  pgtype.Date{Time: now.AddDate(0, 0, -events.DefaultSeriesCandidateLookbackDays-1), Valid: true},
		WindowEnd:    pgtype.Date{Time: now.AddDate(0, 0, days+1), Valid: true},
		IncludeEmpty: includeEmpty,
		PageLimit:    int32(limit),
		PageOffset:   int32(offset),
	})
	if err != nil {
		problem.Write(w, r, http.StatusInternalServerError, "https://sel.events/problems/server-error", "Server error", fmt.Errorf("list review sources: %w", err), h.Env)
		return
	}

	sources := make([]events.ReviewSource, 0, len(rows))
	for _, row := range rows {
		sources = append(sources, events.ReviewSource{
			ID:                  row.ID,
			Name:                row.Name,
			FeedURL:             row.FeedUrl,
			PublishedEventCount: row.PublishedEventCount,
			LatestEventDate:     row.LatestEventDate,
		})
	}
	writeJSON(w, http.StatusOK, sources, "application/json")
}
