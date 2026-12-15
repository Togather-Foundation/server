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

func TestRegistrationGatedVenueAdminOccurrenceUpdate(t *testing.T) {
	ctx := t.Context()
	pool, _ := setupPostgres(t, ctx)
	repo := NewEventRepository(pool, zerolog.Nop())
	cfg := config.ValidationConfig{MaxFutureDays: 365}
	admin := events.NewAdminService(repo, false, "America/Toronto", cfg, "https://sel.togather.foundation", zerolog.Nop())
	ingest := events.NewIngestService(repo, "sel.togather.foundation", "America/Toronto", cfg, zerolog.Nop())
	start := clock.FutureTime(1)
	second := clock.FutureTime(2)
	const registration = "https://guild.host/registration"
	const virtual = "https://guild.host/stream?channel=7"
	created, err := ingest.Ingest(ctx, events.EventInput{
		Name: "Civic meetup series", Description: "Community technology meetup.",
		VenueDisclosure: events.VenueDisclosureRegistrationRequired,
		PublicLocality:  &events.PublicLocality{AddressLocality: "Toronto", AddressRegion: "ON"},
		AttendanceMode:  events.AttendanceModeMixed,
		Offers:          &events.OfferInput{URL: registration},
		Occurrences: []events.OccurrenceInput{
			{StartDate: start.Format(time.RFC3339), VirtualURL: virtual},
			{StartDate: second.Format(time.RFC3339)},
		},
	})
	require.NoError(t, err)
	before, err := repo.GetPublicByULID(ctx, created.Event.ULID)
	require.NoError(t, err)
	require.Len(t, before.Occurrences, 2)

	secondDoorTime := second.Add(-time.Hour)
	edited, err := admin.UpdateOccurrenceOnEvent(ctx, before.ULID, before.Occurrences[1].ID, events.OccurrenceUpdateParams{
		DoorTime: &secondDoorTime, DoorTimeSet: true,
	})
	require.NoError(t, err)
	require.True(t, edited.VenueWithheld)
	require.True(t, edited.DoorTime.Equal(secondDoorTime))
	require.Equal(t, registration, edited.TicketURL)
	require.Nil(t, edited.VenueID)
	require.Nil(t, edited.VirtualURL)

	for _, ticketURL := range []*string{
		nil,
		withheldVenueTestString(" "),
		withheldVenueTestString("not a URL"),
		withheldVenueTestString("https://user:password@guild.host/registration"),
		withheldVenueTestString(virtual),
	} {
		_, err := admin.UpdateOccurrenceOnEvent(ctx, before.ULID, before.Occurrences[0].ID, events.OccurrenceUpdateParams{
			TicketURL: ticketURL, TicketURLSet: true,
		})
		var validationErr events.ValidationError
		require.ErrorAs(t, err, &validationErr)
		require.Equal(t, "ticket_url", validationErr.Field)
	}
	_, err = admin.UpdateOccurrenceOnEvent(ctx, before.ULID, before.Occurrences[0].ID, events.OccurrenceUpdateParams{
		VirtualURL: withheldVenueTestString(registration), VirtualURLSet: true,
	})
	require.ErrorContains(t, err, "must differ from the public virtual URL")

	place := insertPlace(t, ctx, pool, "Public hall", "Toronto", "ON")
	first, err := admin.UpdateOccurrenceOnEvent(ctx, before.ULID, before.Occurrences[0].ID, events.OccurrenceUpdateParams{
		VenueID: &place.ID, VenueIDSet: true,
	})
	require.NoError(t, err)
	require.False(t, first.VenueWithheld)
	require.Equal(t, virtual, *first.VirtualURL)
	partial, err := repo.GetPublicByULID(ctx, before.ULID)
	require.NoError(t, err)
	require.NotNil(t, partial.PublicLocality)
	require.Nil(t, partial.PrimaryVenueID)
	require.True(t, partial.Occurrences[1].VenueWithheld)

	secondEdited, err := admin.UpdateOccurrenceOnEvent(ctx, before.ULID, before.Occurrences[1].ID, events.OccurrenceUpdateParams{
		VenueID: &place.ID, VenueIDSet: true, TicketURLSet: true,
	})
	require.NoError(t, err)
	require.False(t, secondEdited.VenueWithheld)
	finished, err := repo.GetPublicByULID(ctx, before.ULID)
	require.NoError(t, err)
	require.Nil(t, finished.PublicLocality)
	require.Empty(t, finished.VenueDisclosure)
	require.Equal(t, place.ID, *finished.PrimaryVenueID)
	require.Equal(t, registration, finished.Occurrences[0].TicketURL)
	require.Empty(t, finished.Occurrences[1].TicketURL)
}

func TestRegistrationGatedVenuePublicationBoundary(t *testing.T) {
	for _, tc := range []struct {
		name, initialCity, initialRegion string
		approveOriginal                  bool
	}{
		{"public event", "Toronto", "ON", false},
		{"pending event", "Vancouver", "BC", false},
		{"previously approved event", "Vancouver", "BC", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			pool, _ := setupPostgres(t, ctx)
			logger := zerolog.Nop()
			repo := NewEventRepository(pool, logger)
			cfg := config.ValidationConfig{MaxFutureDays: 365}
			boundary := config.GeographicBoundaryConfig{Localities: []string{"Toronto"}, Regions: []string{"ON"}, Mode: "review"}
			admin := events.NewAdminService(repo, false, "America/Toronto", cfg, "https://sel.togather.foundation", logger)
			ingest := events.NewIngestService(repo, "sel.togather.foundation", "America/Toronto", cfg, logger).WithGeographicBoundaryConfig(boundary)
			input := events.EventInput{
				Name: "Civic meetup", Description: "Community technology meetup.", StartDate: clock.FutureTime(1).Format(time.RFC3339),
				VenueDisclosure: events.VenueDisclosureRegistrationRequired,
				PublicLocality:  &events.PublicLocality{AddressLocality: tc.initialCity, AddressRegion: tc.initialRegion},
				Offers:          &events.OfferInput{URL: "https://guild.host/registration"},
				Source:          &events.SourceInput{URL: "https://guild.host/calendar.ics", EventID: "civic-meetup-1", Name: "civic-tech"},
			}
			created, err := ingest.Ingest(ctx, input)
			require.NoError(t, err)
			if tc.approveOriginal {
				initialReview, err := repo.GetReviewByEventUlid(ctx, created.Event.ULID)
				require.NoError(t, err)
				_, err = admin.ApproveEventWithReview(ctx, created.Event.ULID, initialReview.ID, "reviewer", nil)
				require.NoError(t, err)
			}

			initial, err := repo.GetByULID(ctx, created.Event.ULID)
			require.NoError(t, err)
			require.Len(t, initial.Occurrences, 1)
			input.VenueDisclosure = ""
			input.PublicLocality = nil
			input.Location = &events.PlaceInput{Name: "Vancouver hall", AddressLocality: "Vancouver", AddressRegion: "BC"}

			boundary.Mode = "reject"
			ingest.WithGeographicBoundaryConfig(boundary)
			_, err = ingest.Ingest(ctx, input)
			var outside *events.ErrOutsideGeographicBoundary
			require.ErrorAs(t, err, &outside)
			stillGated, err := repo.GetByULID(ctx, initial.ULID)
			require.NoError(t, err)
			require.Equal(t, initial.LifecycleState, stillGated.LifecycleState)
			require.True(t, stillGated.Occurrences[0].VenueWithheld)
			require.Nil(t, stillGated.PrimaryVenueID)

			boundary.Mode = "review"
			ingest.WithGeographicBoundaryConfig(boundary)
			updated, err := ingest.Ingest(ctx, input)
			require.NoError(t, err)
			require.True(t, updated.IsDuplicate)
			require.True(t, updated.IsMerged)
			require.True(t, updated.NeedsReview)
			require.Contains(t, updated.Warnings, events.ValidationWarning{
				Field: "location", Message: outside.Error(), Code: "outside_geo_boundary", Details: map[string]any{"mode": "review"},
			})
			require.Equal(t, initial.ULID, updated.Event.ULID)
			require.Equal(t, "pending_review", updated.Event.LifecycleState)
			require.Equal(t, initial.Occurrences[0].ID, updated.Event.Occurrences[0].ID)
			require.False(t, updated.Event.Occurrences[0].VenueWithheld)
			require.NotNil(t, updated.Event.PrimaryVenueID)
			_, err = repo.GetPublicByULID(ctx, initial.ULID)
			require.ErrorIs(t, err, events.ErrNotFound)

			review, err := repo.GetReviewByEventUlid(ctx, initial.ULID)
			require.NoError(t, err)
			require.Equal(t, "pending", review.Status)
			require.Nil(t, review.ReviewedBy)
			require.Contains(t, string(review.Warnings), "outside_geo_boundary")
			require.Contains(t, string(review.NormalizedPayload), "Vancouver hall")

			_, err = admin.ApproveEventWithReview(ctx, initial.ULID, review.ID, "reviewer", nil)
			require.NoError(t, err)
			public, err := repo.GetPublicByULID(ctx, initial.ULID)
			require.NoError(t, err)
			require.Equal(t, updated.Event.PrimaryVenueID, public.PrimaryVenueID)
			require.Empty(t, public.VenueDisclosure)

			var count int
			require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM events").Scan(&count))
			require.Equal(t, 1, count)
		})
	}
}

func withheldVenueTestString(value string) *string {
	return &value
}
