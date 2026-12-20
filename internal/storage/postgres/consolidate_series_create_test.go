package postgres

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/Togather-Foundation/server/internal/config"
	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/Togather-Foundation/server/tests/testhelpers/clock"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

// Recording the domain lock calls while delegating them to PostgreSQL checks
// both the actual transaction behavior and the ordering before canonical creation.
type recordConsolidateLocks struct {
	events.Repository
	t    *testing.T
	want []string
	got  []string
}

func (r *recordConsolidateLocks) BeginTx(ctx context.Context) (events.Repository, events.TxCommitter, error) {
	repo, tx, err := r.Repository.BeginTx(ctx)
	return &recordConsolidateLocks{Repository: repo, t: r.t, want: r.want}, tx, err
}

func (r *recordConsolidateLocks) LockEventForUpdate(ctx context.Context, id string) error {
	r.got = append(r.got, id)
	return r.Repository.LockEventForUpdate(ctx, id)
}

func (r *recordConsolidateLocks) UpsertPlace(ctx context.Context, p events.PlaceCreateParams) (*events.PlaceRecord, error) {
	require.Equal(r.t, r.want, r.got, "all existing write targets must be locked by UUID before venue upsert")
	return r.Repository.UpsertPlace(ctx, p)
}

func (r *recordConsolidateLocks) Create(ctx context.Context, p events.EventCreateParams) (*events.Event, error) {
	require.Equal(r.t, r.want, r.got, "all existing write targets must be locked by UUID before canonical creation")
	return r.Repository.Create(ctx, p)
}

func checkConsolidatedSeriesWarning(t *testing.T, warnings []events.ValidationWarning, want string) {
	t.Helper()
	var links []string
	for _, w := range warnings {
		if w.Code == "cross_week_series_companion" {
			links = append(links, w.Details["companion_ulid"].(string))
		}
	}
	require.Equal(t, []string{want}, links)
}

func TestConsolidateCreateSeriesCompanion(t *testing.T) {
	ctx := t.Context()
	pool, _ := setupPostgres(t, ctx)
	repo := NewEventRepository(pool, zerolog.Nop())
	venue := insertPlace(t, ctx, pool, "Weekly Library Room", "Toronto", "ON")
	org := insertOrganization(t, ctx, pool, "Weekly Library")
	start := clock.FutureTime(40)
	const name = "Weekly Knitting Circle"
	const baseURL = "https://toronto.togather.foundation"
	seed := func(name string, at time.Time, state string) *events.Event {
		t.Helper()
		ulid := insertEvent(t, ctx, pool, name, "Learn knitting together.", org, venue, "arts", state, nil, at)
		event, err := repo.GetByULID(ctx, ulid)
		require.NoError(t, err)
		return event
	}
	// The earlier candidate will be retired, so discovery must exclude it.
	retired := seed(name, start.AddDate(0, 0, -7), "published")
	companion := seed(name, start.AddDate(0, 0, 7), "published")
	thirdParty := seed("Another Library Workshop", start.AddDate(0, 0, 28), "pending_review")
	unrelated := events.ValidationWarning{Field: "description", Code: "missing_description", Message: "keep this warning"}
	createReview := func(event *events.Event) int {
		t.Helper()
		warnings, err := json.Marshal([]events.ValidationWarning{
			unrelated,
			{Field: "name", Code: "cross_week_series_companion", Message: "old link", Details: map[string]any{"companion_ulid": retired.ULID}},
		})
		require.NoError(t, err)
		entry, err := repo.CreateReviewQueueEntry(ctx, events.ReviewQueueCreateParams{
			EventID: event.ID, OriginalPayload: []byte("{}"), NormalizedPayload: []byte("{}"),
			Warnings: warnings, EventStartTime: event.Occurrences[0].StartTime,
		})
		require.NoError(t, err)
		return entry.ID
	}
	companionReview := createReview(companion)
	_, err := pool.Exec(ctx, "UPDATE event_review_queue SET status = 'approved' WHERE id = $1", companionReview)
	require.NoError(t, err)
	thirdReview := createReview(thirdParty)

	wantLocks := []string{companion.ID, retired.ID, thirdParty.ID}
	slices.Sort(wantLocks)
	recorded := &recordConsolidateLocks{Repository: repo, t: t, want: wantLocks}
	admin := events.NewAdminService(recorded, false, "UTC", config.ValidationConfig{}, baseURL, zerolog.Nop())
	result, err := admin.Consolidate(ctx, events.ConsolidateParams{
		Event: &events.EventInput{
			Name: name, Description: "Learn knitting together at the library.", StartDate: start.Format(time.RFC3339),
			EndDate:  start.Add(time.Hour).Format(time.RFC3339),
			Location: &events.PlaceInput{Name: "Weekly Library Room", AddressLocality: "Toronto", AddressRegion: "ON"},
		},
		Retire: []string{retired.ULID},
	})
	require.NoError(t, err)
	require.NotEmpty(t, result.Event.Occurrences)
	checkConsolidatedSeriesWarning(t, result.Warnings, companion.ULID)
	checkReview := func(ulid string, id int, status, lifecycle, wantCompanion string, keepUnrelated bool) {
		t.Helper()
		entry, err := repo.GetReviewByEventUlid(ctx, ulid)
		require.NoError(t, err)
		if id != 0 {
			require.Equal(t, id, entry.ID)
		}
		require.Equal(t, status, entry.Status)
		var warnings []events.ValidationWarning
		require.NoError(t, json.Unmarshal(entry.Warnings, &warnings))
		checkConsolidatedSeriesWarning(t, warnings, wantCompanion)
		if keepUnrelated {
			require.Contains(t, warnings, unrelated)
		}
		event, err := repo.GetByULID(ctx, ulid)
		require.NoError(t, err)
		require.Equal(t, lifecycle, event.LifecycleState)
	}
	checkReview(result.Event.ULID, 0, "pending", "pending_review", companion.ULID, false)
	checkReview(companion.ULID, companionReview, "approved", "published", result.Event.ULID, true)
	checkReview(thirdParty.ULID, thirdReview, "pending", "pending_review", result.Event.ULID, true)
}

// Simulate a companion becoming discoverable after the initial discovery,
// while leaving the entire create/retire transaction on real PostgreSQL.
type lateConsolidateCompanion struct {
	events.Repository
	firstLookup bool
}

func (r *lateConsolidateCompanion) BeginTx(ctx context.Context) (events.Repository, events.TxCommitter, error) {
	repo, tx, err := r.Repository.BeginTx(ctx)
	return &lateConsolidateCompanion{Repository: repo, firstLookup: true}, tx, err
}

func (r *lateConsolidateCompanion) FindSeriesCompanion(ctx context.Context, query events.SeriesCompanionQuery) (*events.CrossWeekCompanion, error) {
	if r.firstLookup {
		r.firstLookup = false
		return nil, nil
	}
	return r.Repository.FindSeriesCompanion(ctx, query)
}

func TestConsolidateCreateSeriesCompanionAppearsAfterPreflight(t *testing.T) {
	ctx := t.Context()
	pool, _ := setupPostgres(t, ctx)
	repo := NewEventRepository(pool, zerolog.Nop())
	venue := insertPlace(t, ctx, pool, "Series Room", "Toronto", "ON")
	org := insertOrganization(t, ctx, pool, "Series Library")
	start := clock.FutureTime(40)
	const name = "Weekly Craft Workshop"
	companion := insertEvent(t, ctx, pool, name, "Learn crafts.", org, venue, "arts", "published", nil, start.AddDate(0, 0, 7))
	retired := insertEvent(t, ctx, pool, "Old Workshop", "Learn crafts.", org, venue, "arts", "published", nil, start)
	admin := events.NewAdminService(&lateConsolidateCompanion{Repository: repo}, false, "UTC", config.ValidationConfig{}, "https://toronto.togather.foundation", zerolog.Nop())
	result, err := admin.Consolidate(ctx, events.ConsolidateParams{
		Event: &events.EventInput{
			Name: name, Description: "Learn to make crafts together.", StartDate: start.Format(time.RFC3339),
			EndDate:  start.Add(time.Hour).Format(time.RFC3339),
			Location: &events.PlaceInput{Name: "Series Room", AddressLocality: "Toronto", AddressRegion: "ON"},
		},
		Retire: []string{retired},
	})
	require.ErrorIs(t, err, events.ErrRetryable)
	require.Nil(t, result)
	for _, ulid := range []string{companion, retired} {
		stored, err := repo.GetByULID(ctx, ulid)
		require.NoError(t, err)
		require.Equal(t, "published", stored.LifecycleState)
		entry, err := repo.GetReviewByEventUlid(ctx, ulid)
		require.NoError(t, err)
		require.Nil(t, entry)
	}
	var count int
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM events").Scan(&count))
	require.Equal(t, 2, count, "the new canonical must be rolled back")
}
