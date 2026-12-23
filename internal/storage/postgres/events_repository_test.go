package postgres

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Togather-Foundation/server/internal/config"
	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/Togather-Foundation/server/internal/domain/ids"
	"github.com/Togather-Foundation/server/tests/testhelpers/clock"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

func TestFindByDedupHashScopesSyntheticEvents(t *testing.T) {
	ctx := t.Context()
	pool, _ := setupPostgres(t, ctx)
	repo := NewEventRepository(pool, zerolog.Nop())
	venue := insertPlace(t, ctx, pool, "Jazz Hall", "Toronto", "ON")
	hash := events.BuildDedupHash(events.DedupCandidate{Synthetic: true, Name: "Jazz Night"})
	require.Equal(t, hash, events.BuildDedupHash(events.DedupCandidate{Name: "synthetic\x00Jazz Night"}))

	insert := func(synthetic bool) string {
		t.Helper()
		ulid, err := ids.NewULID()
		require.NoError(t, err)
		// PostgreSQL text disallows NUL. Store the shared digest to exercise
		// lookup independently of input handling and event creation.
		_, err = pool.Exec(ctx, `
INSERT INTO events (ulid, name, dedup_hash, synthetic, primary_venue_id)
VALUES ($1, $2, $3, $4, $5)`, ulid, "Jazz Night", hash, synthetic, venue.ID)
		require.NoError(t, err)
		return ulid
	}
	assertMatch := func(synthetic bool, ulid string) {
		t.Helper()
		found, err := repo.FindByDedupHash(ctx, hash, synthetic)
		require.NoError(t, err)
		require.Equal(t, ulid, found.ULID)
		require.Equal(t, synthetic, found.Synthetic)
		require.Equal(t, &venue.ID, found.PrimaryVenueID)
		require.Nil(t, found.OrganizerID)
	}

	syntheticULID := insert(true)
	missing, err := repo.FindByDedupHash(ctx, hash, false)
	require.ErrorIs(t, err, events.ErrNotFound)
	require.Nil(t, missing)
	assertMatch(true, syntheticULID)

	ordinaryULID := insert(false)
	assertMatch(false, ordinaryULID)
	assertMatch(true, syntheticULID)
}

func TestEventRepositoryListFiltersAndPagination(t *testing.T) {
	ctx := context.Background()
	pool, _ := setupPostgres(t, ctx)

	repo := &EventRepository{pool: pool, logger: zerolog.Nop()}

	orgA := insertOrganization(t, ctx, pool, "Toronto Arts Org")
	orgB := insertOrganization(t, ctx, pool, "City Gallery")
	placeA := insertPlace(t, ctx, pool, "Centennial Park", "Toronto", "ON")
	placeB := insertPlace(t, ctx, pool, "Riverside Gallery", "Toronto", "ON")
	placeC := insertPlace(t, ctx, pool, "Ottawa Arena", "Ottawa", "ON")

	startA := clock.FutureTimeAt(10, 19, 0)
	startB := clock.FutureTimeAt(20, 18, 0)
	startC := clock.FutureTimeAt(35, 20, 0)

	ulidA := insertEvent(t, ctx, pool, "Jazz in the Park", "Live jazz", orgA, placeA, "music", "published", []string{"jazz", "summer"}, startA)
	_ = insertEvent(t, ctx, pool, "Summer Arts Expo", "Gallery showcase", orgB, placeB, "arts", "draft", []string{"gallery"}, startB)
	_ = insertEvent(t, ctx, pool, "Ottawa Winter Fest", "Snow fun", orgB, placeC, "culture", "published", []string{"winter"}, startC)

	filters := events.Filters{
		StartDate:      timePtr(clock.FutureTimeAt(5, 0, 0)),
		EndDate:        timePtr(clock.FutureTimeAt(30, 23, 59)),
		LifecycleState: "published",
	}

	page1, err := repo.List(ctx, filters, events.Pagination{Limit: 1})
	require.NoError(t, err)
	require.Len(t, page1.Events, 1)
	require.Equal(t, "Jazz in the Park", page1.Events[0].Name)
	require.Empty(t, page1.NextCursor)

	filters = events.Filters{Query: "Jazz"}
	queryResult, err := repo.List(ctx, filters, events.Pagination{Limit: 10})
	require.NoError(t, err)
	require.Len(t, queryResult.Events, 1)
	require.Equal(t, ulidA, queryResult.Events[0].ULID)

	filters = events.Filters{Keywords: []string{"jazz"}}
	keywordResult, err := repo.List(ctx, filters, events.Pagination{Limit: 10})
	require.NoError(t, err)
	require.Len(t, keywordResult.Events, 1)
	require.Equal(t, ulidA, keywordResult.Events[0].ULID)

	filters = events.Filters{VenueULID: placeA.ULID}
	venueResult, err := repo.List(ctx, filters, events.Pagination{Limit: 10})
	require.NoError(t, err)
	require.Len(t, venueResult.Events, 1)
	require.Equal(t, ulidA, venueResult.Events[0].ULID)

	filters = events.Filters{OrganizerULID: orgA.ULID}
	orgResult, err := repo.List(ctx, filters, events.Pagination{Limit: 10})
	require.NoError(t, err)
	require.Len(t, orgResult.Events, 1)
	require.Equal(t, ulidA, orgResult.Events[0].ULID)

	filters = events.Filters{Domain: "music"}
	domainResult, err := repo.List(ctx, filters, events.Pagination{Limit: 10})
	require.NoError(t, err)
	require.Len(t, domainResult.Events, 1)
	require.Equal(t, ulidA, domainResult.Events[0].ULID)
}

func TestEventRepositoryListDedupesOccurrences(t *testing.T) {
	ctx := context.Background()
	pool, _ := setupPostgres(t, ctx)

	repo := &EventRepository{pool: pool, logger: zerolog.Nop()}

	org := insertOrganization(t, ctx, pool, "Toronto Arts Org")
	place := insertPlace(t, ctx, pool, "Centennial Park", "Toronto", "ON")
	start := clock.FutureTime(1)
	ulidValue := insertEvent(t, ctx, pool, "Jazz in the Park", "Live jazz", org, place, "music", "published", []string{"jazz"}, start)

	var eventID string
	err := pool.QueryRow(ctx, `SELECT id FROM events WHERE ulid = $1`, ulidValue).Scan(&eventID)
	require.NoError(t, err)

	_, err = pool.Exec(ctx,
		`INSERT INTO event_occurrences (event_id, start_time, end_time, venue_id)
         VALUES ($1, $2, $3, $4)`,
		eventID, start.Add(24*time.Hour), start.Add(26*time.Hour), place.ID,
	)
	require.NoError(t, err)

	result, err := repo.List(ctx, events.Filters{}, events.Pagination{Limit: 10})
	require.NoError(t, err)
	require.Len(t, result.Events, 1)
	require.Equal(t, ulidValue, result.Events[0].ULID)
	require.True(t, result.Events[0].Occurrences[0].StartTime.UTC().Equal(start))
}

func TestEventRepositoryGetByULID(t *testing.T) {
	ctx := context.Background()
	pool, _ := setupPostgres(t, ctx)

	repo := &EventRepository{pool: pool, logger: zerolog.Nop()}

	org := insertOrganization(t, ctx, pool, "Toronto Arts Org")
	place := insertPlace(t, ctx, pool, "Centennial Park", "Toronto", "ON")
	start := clock.FutureTime(1)
	ulidValue := insertEvent(t, ctx, pool, "Jazz in the Park", "Live jazz", org, place, "music", "published", []string{"jazz"}, start)

	result, err := repo.GetByULID(ctx, ulidValue)
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, "Jazz in the Park", result.Name)
	require.Len(t, result.Occurrences, 1)
	require.True(t, result.Occurrences[0].StartTime.UTC().Equal(start))

	missing, err := repo.GetByULID(ctx, "01J0KXMQZ8RPXJPN8J9Q6TK0WP")
	require.ErrorIs(t, err, events.ErrNotFound)
	require.Nil(t, missing)
}

func TestOccurrenceAllDayRoundTrip(t *testing.T) {
	ctx := context.Background()
	pool, _ := setupPostgres(t, ctx)
	repo := &EventRepository{pool: pool, logger: zerolog.Nop()}

	org := insertOrganization(t, ctx, pool, "Toronto Arts Org")
	place := insertPlace(t, ctx, pool, "Centennial Park", "Toronto", "ON")
	start := clock.FutureTimeAt(60, 0, 0)
	ulidValue := insertEvent(t, ctx, pool, "All Day Exhibition", "Full-day gallery", org, place, "arts", "published", []string{"exhibit"}, start)

	var eventID string
	require.NoError(t, pool.QueryRow(ctx, `SELECT id FROM events WHERE ulid = $1`, ulidValue).Scan(&eventID))

	occ, err := repo.InsertOccurrence(ctx, events.OccurrenceCreateParams{
		EventID:   eventID,
		StartTime: start.AddDate(0, 0, 1),
		Timezone:  "America/Toronto",
		IsAllDay:  true,
		VenueID:   &place.ID,
	})
	require.NoError(t, err)
	require.True(t, occ.IsAllDay, "InsertOccurrence must return IsAllDay")

	got, err := repo.GetOccurrenceByID(ctx, eventID, occ.ID)
	require.NoError(t, err)
	require.True(t, got.IsAllDay, "GetOccurrenceByID must preserve IsAllDay")

	ev, err := repo.GetByULID(ctx, ulidValue)
	require.NoError(t, err)
	require.Len(t, ev.Occurrences, 2)
	found := false
	for _, o := range ev.Occurrences {
		if o.ID == occ.ID {
			require.True(t, o.IsAllDay, "GetByULID must preserve IsAllDay")
			found = true
		}
	}
	require.True(t, found, "all-day occurrence must be present in GetByULID")
}

func TestFindSimilarPlacesReturnsAddressFields(t *testing.T) {
	ctx := context.Background()
	pool, _ := setupPostgres(t, ctx)

	repo := &EventRepository{pool: pool, logger: zerolog.Nop()}

	// Insert a place with all optional fields populated.
	placeULID := "01JPLCTEST00000000001"
	_, err := pool.Exec(ctx, `
		INSERT INTO places (ulid, name, address_locality, address_region, street_address, postal_code, url, telephone, email)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
	`, placeULID, "The Rex Jazz Bar", "Toronto", "ON",
		"194 Queen St W", "M5V 1Z1",
		"https://therex.com", "+1-416-598-2475", "info@therex.com",
	)
	require.NoError(t, err)

	candidates, err := repo.FindSimilarPlaces(ctx, "Rex Jazz Bar", "Toronto", "ON", 0.3)
	require.NoError(t, err)
	require.Len(t, candidates, 1)

	c := candidates[0]
	require.Equal(t, placeULID, c.ULID)
	require.Equal(t, "The Rex Jazz Bar", c.Name)

	require.NotNil(t, c.AddressStreet, "AddressStreet should be populated")
	require.Equal(t, "194 Queen St W", *c.AddressStreet)

	require.NotNil(t, c.AddressLocality, "AddressLocality should be populated")
	require.Equal(t, "Toronto", *c.AddressLocality)

	require.NotNil(t, c.AddressRegion, "AddressRegion should be populated")
	require.Equal(t, "ON", *c.AddressRegion)

	require.NotNil(t, c.PostalCode, "PostalCode should be populated")
	require.Equal(t, "M5V 1Z1", *c.PostalCode)

	require.NotNil(t, c.URL, "URL should be populated")
	require.Equal(t, "https://therex.com", *c.URL)

	require.NotNil(t, c.Telephone, "Telephone should be populated")
	require.Equal(t, "+1-416-598-2475", *c.Telephone)

	require.NotNil(t, c.Email, "Email should be populated")
	require.Equal(t, "info@therex.com", *c.Email)
}

func TestFindSimilarPlacesNullableFieldsAreNilWhenAbsent(t *testing.T) {
	ctx := context.Background()
	pool, _ := setupPostgres(t, ctx)

	repo := &EventRepository{pool: pool, logger: zerolog.Nop()}

	// Insert a place with only required fields.
	placeULID := "01JPLCTEST00000000002"
	_, err := pool.Exec(ctx, `
		INSERT INTO places (ulid, name, address_locality, address_region)
		VALUES ($1, $2, $3, $4)
	`, placeULID, "The Rex Jazz Bar", "Toronto", "ON")
	require.NoError(t, err)

	candidates, err := repo.FindSimilarPlaces(ctx, "Rex Jazz Bar", "Toronto", "ON", 0.3)
	require.NoError(t, err)
	require.Len(t, candidates, 1)

	c := candidates[0]
	require.Nil(t, c.AddressStreet)
	require.Nil(t, c.PostalCode)
	require.Nil(t, c.URL)
	require.Nil(t, c.Telephone)
	require.Nil(t, c.Email)
	// locality/region come back non-nil since they were set (used for filtering)
	require.NotNil(t, c.AddressLocality)
	require.NotNil(t, c.AddressRegion)
}

func TestFindSimilarOrganizationsReturnsAddressFields(t *testing.T) {
	ctx := context.Background()
	pool, _ := setupPostgres(t, ctx)

	repo := &EventRepository{pool: pool, logger: zerolog.Nop()}

	orgULID := "01JORGTEST00000000001"
	_, err := pool.Exec(ctx, `
		INSERT INTO organizations (ulid, name, address_locality, address_region, url, telephone, email)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`, orgULID, "Toronto Jazz Society", "Toronto", "ON",
		"https://torjazz.org", "+1-416-555-0200", "info@torjazz.org",
	)
	require.NoError(t, err)

	candidates, err := repo.FindSimilarOrganizations(ctx, "Tor Jazz Society", "Toronto", "ON", 0.3)
	require.NoError(t, err)
	require.Len(t, candidates, 1)

	c := candidates[0]
	require.Equal(t, orgULID, c.ULID)

	require.NotNil(t, c.AddressLocality, "AddressLocality should be populated")
	require.Equal(t, "Toronto", *c.AddressLocality)

	require.NotNil(t, c.AddressRegion, "AddressRegion should be populated")
	require.Equal(t, "ON", *c.AddressRegion)

	require.NotNil(t, c.URL, "URL should be populated")
	require.Equal(t, "https://torjazz.org", *c.URL)

	require.NotNil(t, c.Telephone, "Telephone should be populated")
	require.Equal(t, "+1-416-555-0200", *c.Telephone)

	require.NotNil(t, c.Email, "Email should be populated")
	require.Equal(t, "info@torjazz.org", *c.Email)
}

func TestFindNearDuplicatesLocalDate(t *testing.T) {
	ctx := t.Context()
	pool, _ := setupPostgres(t, ctx)
	repo := NewEventRepository(pool, zerolog.Nop())
	org := insertOrganization(t, ctx, pool, "Toronto Arts Org")
	place := insertPlace(t, ctx, pool, "The Rex Jazz Bar", "Toronto", "ON")
	loc, err := time.LoadLocation("America/Toronto")
	require.NoError(t, err)

	// fixed-date: The query compares supplied local dates, never the current date.
	start := time.Date(2026, time.January, 9, 23, 30, 0, 0, loc)
	ulid := insertEvent(t, ctx, pool, "Jazz Night", "Live jazz", org, place, "music", "published", nil, start)
	nextDate := start.Add(19 * time.Hour)
	require.Equal(t, start.UTC().Format(time.DateOnly), nextDate.UTC().Format(time.DateOnly))
	candidates, err := repo.FindNearDuplicates(ctx, place.ID, nextDate, "Jazz Night", 0.8, false)
	require.NoError(t, err)
	require.Empty(t, candidates, "consecutive local evenings must not match on their shared UTC date")

	sameDate := start.Add(-5 * time.Hour)
	require.NotEqual(t, start.UTC().Format(time.DateOnly), sameDate.UTC().Format(time.DateOnly))
	candidates, err = repo.FindNearDuplicates(ctx, place.ID, sameDate, "Jazz Night", 0.8, false)
	require.NoError(t, err)
	require.Len(t, candidates, 1)
	require.Equal(t, ulid, candidates[0].ULID)
	require.Equal(t, start.Format(time.RFC3339), candidates[0].StartDate)
	require.Equal(t, start.Add(2*time.Hour).Format(time.RFC3339), candidates[0].EndDate)

	// Emulate host tzdata disagreeing with the database for this named zone.
	wrongOffset := sameDate.In(time.FixedZone("America/Toronto", 2*60*60))
	require.NotEqual(t, sameDate.Format(time.DateOnly), wrongOffset.Format(time.DateOnly))
	candidates, err = repo.FindNearDuplicates(ctx, place.ID, wrongOffset, "Jazz Night", 0.8, false)
	require.NoError(t, err)
	require.Len(t, candidates, 1)
	require.Equal(t, ulid, candidates[0].ULID)

	// A caller with a custom fixed offset still carries its own local date.
	fixedOffset := sameDate.In(time.FixedZone("Custom zone", -5*60*60))
	candidates, err = repo.FindNearDuplicates(ctx, place.ID, fixedOffset, "Jazz Night", 0.8, false)
	require.NoError(t, err)
	require.Len(t, candidates, 1)
	require.Equal(t, ulid, candidates[0].ULID)
}

func TestIngestNearDuplicatesLocalDate(t *testing.T) {
	ctx := t.Context()
	pool, _ := setupPostgres(t, ctx)
	repo := NewEventRepository(pool, zerolog.Nop())
	ingest := events.NewIngestService(repo, "https://toronto.togather.foundation", "America/Toronto", config.ValidationConfig{}, zerolog.Nop()).
		WithDedupConfig(config.DedupConfig{NearDuplicateThreshold: 0.8})
	org := insertOrganization(t, ctx, pool, "Toronto Arts Org")
	place := insertPlace(t, ctx, pool, "The Rex Jazz Bar", "Toronto", "ON")
	loc, err := time.LoadLocation("America/Toronto")
	require.NoError(t, err)
	day := clock.FutureTime(40).In(loc)
	start := time.Date(day.Year(), day.Month(), day.Day(), 23, 30, 0, 0, loc)
	const name = "Jazz Night"
	ulid := insertEvent(t, ctx, pool, name, "Live jazz", org, place, "music", "published", nil, start)

	ingestAt := func(at time.Time) []events.ValidationWarning {
		t.Helper()
		result, err := ingest.Ingest(ctx, events.EventInput{
			Name: name, Description: "Live jazz in Toronto.",
			StartDate: at.UTC().Format(time.RFC3339), EndDate: at.Add(time.Hour).UTC().Format(time.RFC3339),
			Location: &events.PlaceInput{Name: "The Rex Jazz Bar", AddressLocality: "Toronto", AddressRegion: "ON"},
		})
		require.NoError(t, err)
		require.False(t, result.IsMerged)
		return result.Warnings
	}
	nextDate := start.AddDate(0, 0, 1).Add(-5 * time.Hour)
	require.Equal(t, start.UTC().Format(time.DateOnly), nextDate.UTC().Format(time.DateOnly))
	warnings := ingestAt(nextDate)
	for _, w := range warnings {
		require.NotEqual(t, "potential_duplicate", w.Code)
	}
	entry, err := repo.GetReviewByEventUlid(ctx, ulid)
	require.NoError(t, err)
	require.Nil(t, entry, "the existing event must not be cross-linked")

	sameDate := start.Add(-5 * time.Hour)
	warnings = ingestAt(sameDate)
	var potentialDuplicate bool
	for _, w := range warnings {
		if w.Code == "potential_duplicate" {
			potentialDuplicate = true
		}
	}
	require.True(t, potentialDuplicate)
	entry, err = repo.GetReviewByEventUlid(ctx, ulid)
	require.NoError(t, err)
	require.NotNil(t, entry, "same local date must cross-link the existing event")
	var codes []events.ValidationWarning
	require.NoError(t, json.Unmarshal(entry.Warnings, &codes))
	var crossLinked bool
	for _, w := range codes {
		if w.Code == "near_duplicate_of_new_event" {
			crossLinked = true
			require.Equal(t, sameDate.Format(time.RFC3339), w.Details["new_event_startDate"])
			require.Equal(t, sameDate.Add(time.Hour).Format(time.RFC3339), w.Details["new_event_endDate"])
		}
	}
	require.True(t, crossLinked)
}

func TestFindSeriesCompanionLocalDate(t *testing.T) {
	ctx := t.Context()
	pool, _ := setupPostgres(t, ctx)
	repo := NewEventRepository(pool, zerolog.Nop())
	org := insertOrganization(t, ctx, pool, "Toronto Arts Org")
	place := insertPlace(t, ctx, pool, "The Rex Jazz Bar", "Toronto", "ON")
	loc, err := time.LoadLocation("America/Toronto")
	require.NoError(t, err)

	// Saturday evening shifts across UTC midnight when DST starts the next day.
	// fixed-date: The fixture exercises the 2026 DST transition without comparing to now.
	start := time.Date(2026, time.March, 7, 19, 30, 0, 0, loc)
	nextWeek := start.AddDate(0, 0, 7)
	require.NotEqual(t, start.UTC().Weekday(), nextWeek.UTC().Weekday())
	ulid := insertEvent(t, ctx, pool, "Jazz Jam Session", "Live jazz", org, place, "music", "published", nil, start)

	query := events.SeriesCompanionQuery{
		NormalizedName: "jazz jam session",
		VenueID:        place.ID,
		StartTime:      nextWeek,
	}
	companion, err := repo.FindSeriesCompanion(ctx, query)
	require.NoError(t, err)
	require.NotNil(t, companion)
	require.Equal(t, ulid, companion.ULID)
	// fixed-date: Expected value for the fixed DST transition fixture above.
	require.Equal(t, "2026-03-07", companion.StartDate)
	require.Equal(t, "19:30:00", companion.StartTime)
	// fixed-date: Expected value for the fixed DST transition fixture above.
	require.Equal(t, "2026-03-14", companion.QueryStartDate)
	require.Equal(t, "19:30:00", companion.QueryStartTime)

	// PostgreSQL must resolve the named zone, even if host tzdata places
	// the instant an hour earlier than the database does.
	query.StartTime = nextWeek.In(time.FixedZone("America/Toronto", -5*60*60))
	companion, err = repo.FindSeriesCompanion(ctx, query)
	require.NoError(t, err)
	require.NotNil(t, companion)
	require.Equal(t, ulid, companion.ULID)
	// fixed-date: Expected value for the fixed DST transition fixture above.
	require.Equal(t, "2026-03-14", companion.QueryStartDate)
	require.Equal(t, "19:30:00", companion.QueryStartTime)

	query.StartTime = nextWeek.In(time.FixedZone("Custom zone", -4*60*60))
	companion, err = repo.FindSeriesCompanion(ctx, query)
	require.NoError(t, err)
	require.NotNil(t, companion)
	require.Equal(t, ulid, companion.ULID)

	query.StartTime = nextWeek.AddDate(0, 0, 1)
	companion, err = repo.FindSeriesCompanion(ctx, query)
	require.NoError(t, err)
	require.NotNil(t, companion, "retain matches within the existing 7–21 day window across weekdays")
}

func TestFindSeriesCompanion(t *testing.T) {
	ctx := context.Background()
	pool, _ := setupPostgres(t, ctx)

	repo := &EventRepository{pool: pool, logger: zerolog.Nop()}

	org := insertOrganization(t, ctx, pool, "Toronto Arts Org")
	place := insertPlace(t, ctx, pool, "The Rex Jazz Bar", "Toronto", "ON")

	loc, err := time.LoadLocation("America/Toronto")
	require.NoError(t, err)
	// Week 1: a published companion event at 19:00 Toronto time, 40 days from now.
	day := clock.FutureTime(40).In(loc)
	week1Start := time.Date(day.Year(), day.Month(), day.Day(), 19, 0, 0, 0, loc)
	week1ULID := insertEvent(t, ctx, pool, "Jazz Jam Session", "Live jazz", org, place, "music", "published", nil, week1Start)

	// Week 2: the incoming event 7 days later at the same time.
	week2Start := week1Start.AddDate(0, 0, 7)
	week2ULID := insertEvent(t, ctx, pool, "Jazz Jam Session", "Live jazz", org, place, "music", "published", nil, week2Start)

	t.Run("finds companion from previous week", func(t *testing.T) {
		result, err := repo.FindSeriesCompanion(ctx, events.SeriesCompanionQuery{
			NormalizedName: "jazz jam session",
			VenueID:        place.ID,
			StartTime:      week2Start,
			ExcludeULID:    week2ULID,
		})
		require.NoError(t, err)
		require.NotNil(t, result, "expected companion from week 1 to be found")
		require.Equal(t, week1ULID, result.ULID)
		require.Equal(t, "Jazz Jam Session", result.Name)
		// StartDate must be formatted as "YYYY-MM-DD" — not an RFC3339 timestamp.
		require.Equal(t, week1Start.Format(time.DateOnly), result.StartDate)
		// StartTime must be formatted as "HH:MM:SS".
		require.Equal(t, "19:00:00", result.StartTime)
		require.Equal(t, "The Rex Jazz Bar", result.VenueName)
	})

	t.Run("returns nil when no companion exists (no matching event in window)", func(t *testing.T) {
		// Look for a companion 7–21 days before a date far in the future — nothing there.
		farFuture := week2Start.AddDate(0, 0, 300)
		result, err := repo.FindSeriesCompanion(ctx, events.SeriesCompanionQuery{
			NormalizedName: "jazz jam session",
			VenueID:        place.ID,
			StartTime:      farFuture,
			ExcludeULID:    "",
		})
		require.NoError(t, err)
		require.Nil(t, result, "expected nil when no companion exists in the window")
	})

	t.Run("returns nil when companion ULID is excluded", func(t *testing.T) {
		// Exclude the week-1 event — should return nil even though it matches.
		result, err := repo.FindSeriesCompanion(ctx, events.SeriesCompanionQuery{
			NormalizedName: "jazz jam session",
			VenueID:        place.ID,
			StartTime:      week2Start,
			ExcludeULID:    week1ULID,
		})
		require.NoError(t, err)
		require.Nil(t, result, "expected nil when the only match is excluded")
	})

	t.Run("does not match events at a different venue", func(t *testing.T) {
		otherPlace := insertPlace(t, ctx, pool, "Another Venue", "Toronto", "ON")
		result, err := repo.FindSeriesCompanion(ctx, events.SeriesCompanionQuery{
			NormalizedName: "jazz jam session",
			VenueID:        otherPlace.ID,
			StartTime:      week2Start,
			ExcludeULID:    week2ULID,
		})
		require.NoError(t, err)
		require.Nil(t, result, "expected nil when venue does not match")
	})

	t.Run("does not match events with dissimilar names", func(t *testing.T) {
		result, err := repo.FindSeriesCompanion(ctx, events.SeriesCompanionQuery{
			NormalizedName: "totally different event",
			VenueID:        place.ID,
			StartTime:      week2Start,
			ExcludeULID:    week2ULID,
		})
		require.NoError(t, err)
		require.Nil(t, result, "expected nil when name similarity is too low")
	})

	t.Run("does not match soft-deleted events", func(t *testing.T) {
		// Soft-delete the week-1 event, then search — should return nil.
		_, err := pool.Exec(ctx, `UPDATE events SET deleted_at = NOW() WHERE ulid = $1`, week1ULID)
		require.NoError(t, err)
		t.Cleanup(func() {
			_, _ = pool.Exec(ctx, `UPDATE events SET deleted_at = NULL WHERE ulid = $1`, week1ULID)
		})

		result, err := repo.FindSeriesCompanion(ctx, events.SeriesCompanionQuery{
			NormalizedName: "jazz jam session",
			VenueID:        place.ID,
			StartTime:      week2Start,
			ExcludeULID:    week2ULID,
		})
		require.NoError(t, err)
		require.Nil(t, result, "expected nil when companion is soft-deleted")
	})

	t.Run("returns nil when companion is outside 7–21 day window (too close)", func(t *testing.T) {
		// 3 days before — inside the 7-day exclusion zone.
		tooClose := week1Start.AddDate(0, 0, 3)
		result, err := repo.FindSeriesCompanion(ctx, events.SeriesCompanionQuery{
			NormalizedName: "jazz jam session",
			VenueID:        place.ID,
			StartTime:      tooClose,
			ExcludeULID:    "",
		})
		require.NoError(t, err)
		require.Nil(t, result, "expected nil when candidate is too close (< 7 days)")
	})

	t.Run("returns nil when companion is outside 7–21 day window (too far)", func(t *testing.T) {
		// 30 days after week-2 — both fixtures are now more than 21 days in the past.
		tooFar := week2Start.AddDate(0, 0, 30)
		result, err := repo.FindSeriesCompanion(ctx, events.SeriesCompanionQuery{
			NormalizedName: "jazz jam session",
			VenueID:        place.ID,
			StartTime:      tooFar,
			ExcludeULID:    "",
		})
		require.NoError(t, err)
		require.Nil(t, result, "expected nil when both fixtures are more than 21 days in the past")
	})
}

func TestFindSimilarOrganizationsNullableFieldsAreNilWhenAbsent(t *testing.T) {
	ctx := context.Background()
	pool, _ := setupPostgres(t, ctx)

	repo := &EventRepository{pool: pool, logger: zerolog.Nop()}

	orgULID := "01JORGTEST00000000002"
	_, err := pool.Exec(ctx, `
		INSERT INTO organizations (ulid, name, address_locality, address_region)
		VALUES ($1, $2, $3, $4)
	`, orgULID, "Toronto Jazz Society", "Toronto", "ON")
	require.NoError(t, err)

	candidates, err := repo.FindSimilarOrganizations(ctx, "Tor Jazz Society", "Toronto", "ON", 0.3)
	require.NoError(t, err)
	require.Len(t, candidates, 1)

	c := candidates[0]
	require.Nil(t, c.URL)
	require.Nil(t, c.Telephone)
	require.Nil(t, c.Email)
	require.NotNil(t, c.AddressLocality)
	require.NotNil(t, c.AddressRegion)
}
