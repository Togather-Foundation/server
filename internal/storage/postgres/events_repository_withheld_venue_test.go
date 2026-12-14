package postgres

import (
	"testing"
	"time"

	"github.com/Togather-Foundation/server/internal/config"
	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/Togather-Foundation/server/internal/domain/federation"
	"github.com/Togather-Foundation/server/tests/testhelpers/clock"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

func TestRegistrationGatedVenueIngestAndPublication(t *testing.T) {
	ctx := t.Context()
	pool, _ := setupPostgres(t, ctx)
	logger := zerolog.Nop()
	repo := NewEventRepository(pool, logger)
	boundary := config.GeographicBoundaryConfig{Localities: []string{"Toronto"}, Regions: []string{"ON"}}
	cfg := config.ValidationConfig{MaxFutureDays: 365}
	ingest := events.NewIngestService(repo, "sel.togather.foundation", "America/Toronto", cfg, logger).WithGeographicBoundaryConfig(boundary)
	reader := events.NewService(repo).WithGeographicBoundaryConfig(boundary)
	start := clock.FutureTime(1)
	const registration = "https://guild.host/registration?event=1#signup"
	input := events.EventInput{
		Name: "Civic meetup", Description: "Community technology meetup.", StartDate: start.Format(time.RFC3339),
		VenueDisclosure: events.VenueDisclosureRegistrationRequired,
		PublicLocality:  &events.PublicLocality{AddressLocality: "Toronto", AddressRegion: "Ontario", AddressCountry: "CA"},
		AttendanceMode:  events.AttendanceModeMixed,
		Offers:          &events.OfferInput{URL: registration},
		Source:          &events.SourceInput{URL: "https://guild.host/calendar.ics", EventID: "occurrence-1", Name: "civic-tech"},
	}

	created, err := ingest.Ingest(ctx, input)
	require.NoError(t, err)
	require.False(t, created.NeedsReview, "%+v", created.Warnings)
	require.Empty(t, created.PlaceULID)
	read, err := reader.GetPublicByULID(ctx, created.Event.ULID)
	require.NoError(t, err)
	require.Equal(t, input.AttendanceMode, read.AttendanceMode)
	require.Equal(t, events.VenueDisclosureRegistrationRequired, read.VenueDisclosure)
	require.Equal(t, events.PublicLocality{AddressLocality: "Toronto", AddressRegion: "ON", AddressCountry: "CA"}, *read.PublicLocality)
	require.Empty(t, read.VirtualURL)
	require.Nil(t, read.PrimaryVenueID)
	require.Len(t, read.Occurrences, 1)
	occ := read.Occurrences[0]
	require.Nil(t, occ.VenueID)
	require.Nil(t, occ.VirtualURL)
	require.Equal(t, registration, occ.TicketURL)
	var count int
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM places").Scan(&count))
	require.Zero(t, count)

	feed := NewChangeFeedRepository(New(pool))
	feedParams := federation.ListEventChangesParams{Limit: 10, PublicStates: events.PublicStates[:]}
	changes, err := feed.ListEventChanges(ctx, feedParams)
	require.NoError(t, err)
	require.Empty(t, changes)

	paging := events.Pagination{Limit: 10}
	list, err := reader.ListPublic(ctx, events.Filters{City: "Toronto", Region: "ON"}, paging)
	require.NoError(t, err)
	require.Len(t, list.Events, 1)
	require.Equal(t, read.ULID, list.Events[0].ULID)
	require.Equal(t, read.VenueDisclosure, list.Events[0].VenueDisclosure)
	require.Equal(t, read.PublicLocality, list.Events[0].PublicLocality)
	require.Equal(t, registration, list.Events[0].Occurrences[0].TicketURL)

	lat, lon, radius := 43.66, -79.4, 10.0
	proximity := events.Filters{Latitude: &lat, Longitude: &lon, RadiusKm: &radius}
	list, err = reader.ListPublic(ctx, proximity, paging)
	require.NoError(t, err)
	require.Empty(t, list.Events)

	input.PublicLocality = nil
	input.VenueDisclosure = ""
	input.AttendanceMode = ""
	input.Offers = nil
	input.Location = &events.PlaceInput{
		Name: "Civic hall", StreetAddress: "1 College Street", AddressLocality: "Toronto",
		AddressRegion: "ON", AddressCountry: "CA", Latitude: lat, Longitude: lon,
	}
	unrelatedStart := input
	unrelatedStart.StartDate = start.Add(24 * time.Hour).Format(time.RFC3339)
	duplicate, err := ingest.Ingest(ctx, unrelatedStart)
	require.NoError(t, err)
	require.True(t, duplicate.IsDuplicate)
	stillGated, err := reader.GetPublicByULID(ctx, read.ULID)
	require.NoError(t, err)
	require.Equal(t, events.VenueDisclosureRegistrationRequired, stillGated.VenueDisclosure)

	updated, err := ingest.Ingest(ctx, input)
	require.NoError(t, err)
	require.True(t, updated.IsDuplicate)
	require.True(t, updated.IsMerged)
	require.Equal(t, read.ULID, updated.Event.ULID)
	require.Empty(t, updated.Event.VenueDisclosure)
	require.NotNil(t, updated.Event.PrimaryVenueID)
	require.Equal(t, events.AttendanceModeMixed, updated.Event.AttendanceMode)
	require.Len(t, updated.Event.Occurrences, 1)
	require.Equal(t, occ.ID, updated.Event.Occurrences[0].ID)
	require.Equal(t, registration, updated.Event.Occurrences[0].TicketURL)
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM events").Scan(&count))
	require.Equal(t, 1, count)
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM places").Scan(&count))
	require.Equal(t, 1, count)
	var sourceVenue string
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT payload->'location'->>'name' FROM event_sources WHERE event_id = $1 AND source_event_id = $2",
		read.ID, input.Source.EventID).Scan(&sourceVenue))
	require.Equal(t, input.Location.Name, sourceVenue)
	changes, err = feed.ListEventChanges(ctx, feedParams)
	require.NoError(t, err)
	require.Len(t, changes, 1)
	require.Equal(t, "update", changes[0].Action)
	require.Equal(t, read.ULID, changes[0].EventUlid)
	require.Equal(t, input.Location.Name, changes[0].VenueName.String)
	list, err = reader.ListPublic(ctx, proximity, paging)
	require.NoError(t, err)
	require.Len(t, list.Events, 1)
	require.Equal(t, read.ULID, list.Events[0].ULID)
	require.NotNil(t, list.Events[0].Occurrences[0].VenueULID)
	list, err = reader.ListPublic(ctx, events.Filters{VenueULID: *list.Events[0].Occurrences[0].VenueULID}, paging)
	require.NoError(t, err)
	require.Len(t, list.Events, 1)
	require.Equal(t, read.ULID, list.Events[0].ULID)
}

func TestRegistrationGatedVenueBoundary(t *testing.T) {
	ctx := t.Context()
	pool, _ := setupPostgres(t, ctx)
	logger := zerolog.Nop()
	repo := NewEventRepository(pool, logger)
	boundary := config.GeographicBoundaryConfig{Localities: []string{"Toronto"}, Regions: []string{"ON"}}
	cfg := config.ValidationConfig{MaxFutureDays: 365}
	ingest := events.NewIngestService(repo, "sel.togather.foundation", "America/Toronto", cfg, logger).WithGeographicBoundaryConfig(boundary)
	input := events.EventInput{
		Name: "Civic meetup", Description: "Community technology meetup.", StartDate: clock.FutureTime(1).Format(time.RFC3339),
		VenueDisclosure: events.VenueDisclosureRegistrationRequired,
		PublicLocality:  &events.PublicLocality{AddressLocality: "Vancouver", AddressRegion: "BC"},
		Offers:          &events.OfferInput{URL: "https://guild.host/registration"},
	}
	_, err := ingest.Ingest(ctx, input)
	var outside *events.ErrOutsideGeographicBoundary
	require.ErrorAs(t, err, &outside)
	require.Equal(t, "region", outside.Field)
	boundary.Mode = "review"
	ingest.WithGeographicBoundaryConfig(boundary)
	gated, err := ingest.Ingest(ctx, input)
	require.NoError(t, err)
	require.True(t, gated.NeedsReview)
	require.Contains(t, gated.Warnings, events.ValidationWarning{
		Field: "location", Message: outside.Error(), Code: "outside_geo_boundary", Details: map[string]any{"mode": "review"},
	})
	require.Equal(t, events.AttendanceModeOffline, gated.Event.AttendanceMode)
	_, err = repo.GetPublicByULID(ctx, gated.Event.ULID)
	require.ErrorIs(t, err, events.ErrNotFound)
}

func TestRegistrationGatedVenuePublishesOnlyMatchingOccurrence(t *testing.T) {
	ctx := t.Context()
	pool, _ := setupPostgres(t, ctx)
	logger := zerolog.Nop()
	repo := NewEventRepository(pool, logger)
	ingest := events.NewIngestService(repo, "sel.togather.foundation", "America/Toronto", config.ValidationConfig{MaxFutureDays: 365}, logger)
	start := clock.FutureTime(1)
	second := clock.FutureTime(2)
	const virtual = "https://guild.host/stream?channel=7"
	input := events.EventInput{
		Name: "Civic meetup series", Description: "Community technology meetup.",
		VenueDisclosure: events.VenueDisclosureRegistrationRequired,
		PublicLocality:  &events.PublicLocality{AddressLocality: "Toronto", AddressRegion: "ON"},
		AttendanceMode:  events.AttendanceModeMixed,
		Offers:          &events.OfferInput{URL: "https://guild.host/registration"},
		Source:          &events.SourceInput{URL: "https://guild.host/events.ics", EventID: "series-1", Name: "civic-tech"},
		Occurrences: []events.OccurrenceInput{
			{StartDate: start.Format(time.RFC3339), VirtualURL: virtual},
			{StartDate: second.Format(time.RFC3339)},
		},
	}
	created, err := ingest.Ingest(ctx, input)
	require.NoError(t, err)
	before, err := repo.GetPublicByULID(ctx, created.Event.ULID)
	require.NoError(t, err)
	require.Len(t, before.Occurrences, 2)
	require.Equal(t, virtual, *before.Occurrences[0].VirtualURL)

	input.Occurrences = nil
	input.StartDate = start.Format(time.RFC3339)
	input.VenueDisclosure = ""
	input.PublicLocality = nil
	input.Location = &events.PlaceInput{Name: "Civic hall", AddressLocality: "Toronto", AddressRegion: "ON"}
	updated, err := ingest.Ingest(ctx, input)
	require.NoError(t, err)
	require.True(t, updated.IsMerged)
	require.Equal(t, before.ULID, updated.Event.ULID)
	require.Nil(t, updated.Event.PrimaryVenueID)
	require.Len(t, updated.Event.Occurrences, 2)
	published := updated.Event.Occurrences[0]
	require.Equal(t, before.Occurrences[0].ID, published.ID)
	require.NotNil(t, published.VenueID)
	require.Equal(t, virtual, *published.VirtualURL)
	require.False(t, published.VenueWithheld)
	gated := updated.Event.Occurrences[1]
	require.Equal(t, before.Occurrences[1].ID, gated.ID)
	require.Nil(t, gated.VenueID)
	require.True(t, gated.VenueWithheld)

	afterFirst := start.Add(time.Hour)
	list, err := repo.List(ctx, events.Filters{StartDate: &afterFirst, PublicOnly: true}, events.Pagination{Limit: 10})
	require.NoError(t, err)
	require.Len(t, list.Events, 1)
	require.Equal(t, events.VenueDisclosureRegistrationRequired, list.Events[0].VenueDisclosure)
	require.Equal(t, "Toronto", list.Events[0].PublicLocality.AddressLocality)
	require.Nil(t, list.Events[0].Occurrences[0].VenueID)
}
