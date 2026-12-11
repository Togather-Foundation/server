package postgres

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Togather-Foundation/server/internal/config"
	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/oklog/ulid/v2"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

func TestEventAttributionPersistsThroughMergeAndListing(t *testing.T) {
	ctx := context.Background()
	pool, _ := setupPostgres(t, ctx)
	repo := NewEventRepository(pool, zerolog.Nop())
	toronto := events.LicenseAttribution{
		License: events.LicenseToronto, LicenseURL: "https://open.toronto.ca/open-data-licence/",
		AttributionText: "Contains information licensed under the Open Government Licence – Toronto.",
		AttributionURL:  "https://open.toronto.ca/dataset/festivals-events/",
		SourceURL:       "https://www.toronto.ca/explore-enjoy/festivals-events/festivals-events-calendar/",
	}
	credit := events.LicenseAttribution{
		License: events.LicenseCCBY, LicenseURL: "https://creativecommons.org/licenses/by/4.0/",
		AttributionText: "Theatre programme by Example Arts", AttributionURL: "https://example.org/programme",
		SourceURL: "https://example.org/events",
	}
	create := func(name string, license events.LicenseAttribution) *events.Event {
		event, err := repo.Create(ctx, events.EventCreateParams{
			ULID: ulid.Make().String(), Name: name, LifecycleState: "published", EventDomain: "culture",
			Attributions: []events.LicenseAttribution{license}, VirtualURL: "https://example.org/stream",
		})
		require.NoError(t, err)
		require.Equal(t, "attribution_required", event.LicenseStatus)
		require.Equal(t, license.LicenseURL, event.LicenseURL)
		require.Equal(t, []events.LicenseAttribution{license}, event.Attributions)
		return event
	}
	primary := create("City festival", toronto)
	duplicate := create("Festival programme", credit)
	stream := "https://example.org/stream"
	require.NoError(t, repo.CreateOccurrence(ctx, events.OccurrenceCreateParams{
		EventID: primary.ID, StartTime: time.Now().UTC().Add(time.Hour), Timezone: "America/Toronto",
		VirtualURL: &stream,
	}))
	require.NoError(t, repo.MergeEvents(ctx, duplicate.ULID, primary.ULID))
	require.NoError(t, repo.MergeEvents(ctx, duplicate.ULID, primary.ULID))

	detail, err := repo.GetPublicByULID(ctx, primary.ULID)
	require.NoError(t, err)
	require.Equal(t, "mixed", detail.LicenseStatus)
	require.Empty(t, detail.LicenseURL)
	require.ElementsMatch(t, []events.LicenseAttribution{toronto, credit}, detail.Attributions)

	list, err := repo.List(ctx, events.Filters{}, events.Pagination{Limit: 10})
	require.NoError(t, err)
	require.Len(t, list.Events, 1)
	require.Equal(t, detail.LicenseStatus, list.Events[0].LicenseStatus)
	require.Equal(t, detail.Attributions, list.Events[0].Attributions)
}

func TestIngestUsesRegisteredTorontoLicense(t *testing.T) {
	ctx := context.Background()
	pool, _ := setupPostgres(t, ctx)
	repo := NewEventRepository(pool, zerolog.Nop())
	feed := "https://www.toronto.ca/explore-enjoy/festivals-events/festivals-events-calendar/"
	sourceID, err := repo.GetOrCreateSource(ctx, events.SourceParamsForFeed("city-of-toronto-events", feed, events.LicenseToronto, 7))
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO scraper_sources (name, url, license, attribution_text, attribution_url)
		VALUES ('city-of-toronto-events', $1, 'OGL-Toronto', $2, $3)`, feed,
		"Contains information licensed under the Open Government Licence – Toronto.", "https://open.toronto.ca/dataset/festivals-events/")
	require.NoError(t, err)

	service := events.NewIngestService(repo, "example.org", "America/Toronto", config.ValidationConfig{}, zerolog.Nop())
	input := events.EventInput{
		Name: "Toronto Festival Feed Sample", StartDate: time.Now().UTC().Add(48 * time.Hour).Format(time.RFC3339),
		VirtualLocation: &events.VirtualLocationInput{URL: "https://www.toronto.ca/events/"},
		Source:          &events.SourceInput{Name: "city-of-toronto-events", URL: feed, EventID: "fixture-1"},
	}
	result, err := service.Ingest(ctx, input)
	require.NoError(t, err)
	require.Equal(t, "attribution_required", result.Event.LicenseStatus)
	require.Equal(t, "https://open.toronto.ca/open-data-licence/", result.Event.LicenseURL)
	require.Len(t, result.Event.Attributions, 1)
	require.Equal(t, "Contains information licensed under the Open Government Licence – Toronto.", result.Event.Attributions[0].AttributionText)
	require.Equal(t, events.NormalizeFeedURL(feed), events.NormalizeFeedURL(result.Event.Attributions[0].SourceURL))

	replay, err := service.Ingest(ctx, input)
	require.NoError(t, err)
	require.True(t, replay.IsDuplicate)
	require.Equal(t, result.Event.Attributions, replay.Event.Attributions)

	input.Source.License = events.LicenseCC0
	_, err = service.Ingest(ctx, input)
	require.ErrorContains(t, err, "conflicts with the registered source licence")

	input.Source.License = events.LicenseToronto
	input.Source.AttributionText = "Credit replaced"
	_, err = service.Ingest(ctx, input)
	require.ErrorContains(t, err, "source.attributionText")
	input.Source.AttributionText = ""
	input.Source.AttributionURL = "https://example.org/replacement"
	_, err = service.Ingest(ctx, input)
	require.ErrorContains(t, err, "source.attributionURL")

	input.Source = nil
	input.Name = "Second Toronto source sample"
	result, err = service.Ingest(ctx, input, events.WithSourceID(sourceID))
	require.NoError(t, err)
	require.Equal(t, "attribution_required", result.Event.LicenseStatus)
	require.Len(t, result.Event.Attributions, 1)
	require.Equal(t, events.NormalizeFeedURL(feed), result.Event.Attributions[0].SourceURL)

	_, err = pool.Exec(ctx, "UPDATE sources SET license_type = 'proprietary', license_url = 'CC-BY-4.0' WHERE id = $1", sourceID)
	require.NoError(t, err)
	_, err = service.Ingest(ctx, input, events.WithSourceID(sourceID))
	require.ErrorContains(t, err, "unsupported licence")
}

func TestLicenseMigrationBackfillsTorontoAndBlankSourceTerms(t *testing.T) {
	ctx := context.Background()
	pool, _ := setupPostgres(t, ctx)
	tx, err := pool.Begin(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = tx.Rollback(ctx) })
	load := func(direction string) string {
		t.Helper()
		path := filepath.Join(projectRoot(), DefaultMigrationsPath, "000066_event_license_attributions."+direction+".sql")
		migration, err := os.ReadFile(path)
		require.NoError(t, err)
		return string(migration)
	}
	down := load("down")
	_, err = tx.Exec(ctx, down)
	require.NoError(t, err)

	seedEvent := func(name string) string {
		t.Helper()
		var id string
		err := tx.QueryRow(ctx, "INSERT INTO events (ulid, name, virtual_url) VALUES ($1, $2, 'https://example.org') RETURNING id", ulid.Make().String(), name).Scan(&id)
		require.NoError(t, err)
		return id
	}
	seedSource := func(eventID, name, feed, licenseURL, licenseType string) {
		t.Helper()
		var sourceID string
		err := tx.QueryRow(ctx, "INSERT INTO sources (name, source_type, base_url, feed_url, license_url, license_type) VALUES ($1, 'api', $2, $2, $3, $4) RETURNING id", name, feed, licenseURL, licenseType).Scan(&sourceID)
		require.NoError(t, err)
		_, err = tx.Exec(ctx, `INSERT INTO event_sources (event_id, source_id, source_url, payload, payload_hash)
			VALUES ($1, $2, $3, '{"source":{"license":""}}', 'fixture')`, eventID, sourceID, feed+"/")
		require.NoError(t, err)
	}

	canonical, duplicate := seedEvent("Canonical"), seedEvent("Toronto historical")
	feed := "https://www.toronto.ca/explore-enjoy/festivals-events/festivals-events-calendar"
	seedSource(duplicate, "city-of-toronto-events", feed, "CC0-1.0", "CC0")
	_, err = tx.Exec(ctx, "UPDATE events SET merged_into_id = $1 WHERE id = $2", canonical, duplicate)
	require.NoError(t, err)

	unresolved := seedEvent("Unresolved credit")
	seedSource(unresolved, "Historical CC BY feed", "https://example.org/licensed", "CC-BY-4.0", "CC-BY")
	contradictory := seedEvent("Conflicting registry URL and type")
	seedSource(contradictory, "Contradictory feed", "https://example.org/contradictory", "CC0-1.0", "CC-BY")
	proprietary := seedEvent("Proprietary registry type and CC BY URL")
	seedSource(proprietary, "Conflicting proprietary feed", "https://example.org/proprietary", "CC-BY-4.0", "proprietary")
	_, err = tx.Exec(ctx, load("up"))
	require.NoError(t, err)

	for id, want := range map[string]string{canonical: "mixed", duplicate: "attribution_required", unresolved: "unknown", contradictory: "unknown", proprietary: "unknown"} {
		var status string
		require.NoError(t, tx.QueryRow(ctx, "SELECT license_status FROM events WHERE id = $1", id).Scan(&status))
		require.Equal(t, want, status)
	}
	var terms []events.LicenseAttribution
	require.NoError(t, tx.QueryRow(ctx, "SELECT license_attributions FROM events WHERE id = $1", canonical).Scan(&terms))
	require.Len(t, terms, 2)
	require.Contains(t, terms, events.LicenseAttribution{
		License: events.LicenseToronto, LicenseURL: "https://open.toronto.ca/open-data-licence/",
		AttributionText: "Contains information licensed under the Open Government Licence – Toronto.",
		AttributionURL:  "https://open.toronto.ca/dataset/festivals-events/", SourceURL: feed + "/",
	})

	_, err = tx.Exec(ctx, down)
	require.ErrorContains(t, err, "Cannot roll back event licensing while attribution obligations are present")
}
