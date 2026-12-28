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

func TestRegistrationGatedOnlineIngestAndReplay(t *testing.T) {
	ctx := t.Context()
	pool, _ := setupPostgres(t, ctx)
	logger := zerolog.Nop()
	repo := NewEventRepository(pool, logger)
	ingest := events.NewIngestService(repo, "sel.togather.foundation", "America/Toronto", config.ValidationConfig{MaxFutureDays: 365}, logger)
	reader := events.NewService(repo)
	start := clock.FutureTime(1).Format(time.RFC3339)
	const registration = "https://guild.host/registration?event=1#signup"
	input := events.EventInput{
		Name: "Online meetup", Description: "A local meetup held online.", StartDate: start,
		AttendanceMode:            events.AttendanceModeOnline,
		VirtualLocationDisclosure: events.VirtualLocationDisclosureRegistrationRequired,
		Offers:                    &events.OfferInput{URL: registration},
		Source:                    &events.SourceInput{URL: "https://guild.host/calendar.ics", EventID: "online-1", Name: "community"},
		Occurrences:               []events.OccurrenceInput{{StartDate: start}},
	}

	created, err := ingest.IngestWithIdempotency(ctx, input, "registration-gated-1")
	require.NoError(t, err)
	require.False(t, created.NeedsReview, "%+v", created.Warnings)
	require.Empty(t, created.PlaceULID)

	checkEvent := func(event *events.Event) {
		t.Helper()
		require.Equal(t, created.Event.ULID, event.ULID)
		require.Equal(t, events.AttendanceModeOnline, event.AttendanceMode)
		require.Equal(t, events.VirtualLocationDisclosureRegistrationRequired, event.VirtualLocationDisclosure)
		require.Empty(t, event.VirtualURL)
		require.Nil(t, event.PrimaryVenueID)
		require.Len(t, event.Occurrences, 1)
		occ := event.Occurrences[0]
		require.True(t, occ.VirtualLocationWithheld)
		require.Nil(t, occ.VenueID)
		require.Nil(t, occ.VirtualURL)
		require.Equal(t, registration, occ.TicketURL)
	}

	read, err := reader.GetPublicByULID(ctx, created.Event.ULID)
	require.NoError(t, err)
	checkEvent(read)
	list, err := reader.ListPublic(ctx, events.Filters{}, events.Pagination{Limit: 10})
	require.NoError(t, err)
	require.Len(t, list.Events, 1)
	checkEvent(&list.Events[0])

	replay, err := ingest.IngestWithIdempotency(ctx, input, "registration-gated-1")
	require.NoError(t, err)
	require.True(t, replay.IsDuplicate)
	checkEvent(replay.Event)
	input.Name = "Online guild meetup"
	replay, err = ingest.Ingest(ctx, input)
	require.NoError(t, err)
	require.True(t, replay.IsDuplicate)
	require.Equal(t, input.Name, replay.Event.Name)
	checkEvent(replay.Event)
	require.Equal(t, read.Occurrences[0].ID, replay.Event.Occurrences[0].ID)

	var placeCount int
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM places").Scan(&placeCount))
	require.Zero(t, placeCount)
	feed := NewChangeFeedRepository(New(pool))
	changes, err := feed.ListEventChanges(ctx, federation.ListEventChangesParams{Limit: 10, PublicStates: events.PublicStates[:]})
	require.NoError(t, err)
	require.Empty(t, changes)
}
