package postgres

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Togather-Foundation/server/internal/config"
	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/Togather-Foundation/server/internal/domain/places"
	"github.com/Togather-Foundation/server/tests/testhelpers/clock"

	"github.com/oklog/ulid/v2"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

func createPlaceParams(name, city, region, country string) events.PlaceCreateParams {
	return events.PlaceCreateParams{
		EntityCreateFields: events.EntityCreateFields{
			ULID:            ulid.Make().String(),
			Name:            name,
			AddressLocality: city,
			AddressRegion:   region,
			AddressCountry:  country,
		},
	}
}

func createOrgParams(name, city, region, country string) events.OrganizationCreateParams {
	return events.OrganizationCreateParams{
		EntityCreateFields: events.EntityCreateFields{
			ULID:            ulid.Make().String(),
			Name:            name,
			AddressLocality: city,
			AddressRegion:   region,
			AddressCountry:  country,
		},
	}
}

// TestUpsertPlaceReconciliation tests that places with the same normalized name
// in the same location are reconciled (deduplicated) correctly
func TestUpsertPlaceReconciliation(t *testing.T) {
	ctx := context.Background()
	pool, _ := setupPostgres(t, ctx)

	repo := &EventRepository{pool: pool, logger: zerolog.Nop()}

	t.Run("same name same city deduplicates", func(t *testing.T) {
		place1, err := repo.UpsertPlace(ctx, createPlaceParams("DROM Taberna", "Toronto", "ON", "CA"))
		require.NoError(t, err)

		place2, err := repo.UpsertPlace(ctx, createPlaceParams("Drom Taberna", "Toronto", "ON", "CA"))
		require.NoError(t, err)

		require.Equal(t, place1.ID, place2.ID, "Same place name in same city should reconcile")
		require.Equal(t, place1.ULID, place2.ULID)
		require.Equal(t, "Toronto", place1.AddressLocality)
		require.Equal(t, "ON", place1.AddressRegion)
		require.Equal(t, place1.AddressLocality, place2.AddressLocality)
		require.Equal(t, place1.AddressRegion, place2.AddressRegion)
	})
}

// TestPlaceReconciliationAfterMerge exercises named ingest and the lookup used
// by both ingest and review preflight after an approved venue merge.
func TestPlaceReconciliationAfterMerge(t *testing.T) {
	ctx := t.Context()
	pool, _ := setupPostgres(t, ctx)
	repo := NewEventRepository(pool, zerolog.Nop())
	alias := insertPlace(t, ctx, pool, "Wavelength @ St. Anne's", "Toronto", "ON")
	primary := insertPlace(t, ctx, pool, "St. Anne's Parish Hall", "Toronto", "ON")
	canonical := insertPlace(t, ctx, pool, "St. Anne's Hall", "Toronto", "ON")

	_, err := repo.MergePlaces(ctx, alias.ID, primary.ID)
	require.NoError(t, err)
	_, err = repo.MergePlaces(ctx, primary.ID, canonical.ID)
	require.NoError(t, err)

	t.Run("ingest follows the merge chain", func(t *testing.T) {
		lookup, err := repo.FindPlaceByNameAndLocality(ctx, "Wavelength @ St. Anne's", "Toronto", "ON")
		require.NoError(t, err)
		require.Equal(t, canonical.ID, lookup.ID)
		require.Equal(t, canonical.ULID, lookup.ULID)

		ingest := events.NewIngestService(repo, "sel.togather.foundation", "America/Toronto", config.ValidationConfig{MaxFutureDays: 365}, zerolog.Nop())
		result, err := ingest.Ingest(ctx, events.EventInput{
			Name: "Wavelength concert", Description: "Live music at St. Anne's Hall.",
			StartDate: clock.FutureTime(1).Format(time.RFC3339),
			Location:  &events.PlaceInput{Name: "Wavelength @ St. Anne's", AddressLocality: "Toronto", AddressRegion: "ON", AddressCountry: "CA"},
			Source:    &events.SourceInput{URL: "https://wavelength.example/events", EventID: "concert-1", Name: "wavelength"},
		})
		require.NoError(t, err)
		require.Equal(t, canonical.ULID, result.PlaceULID)
		require.NotNil(t, result.Event.PrimaryVenueID)
		require.Equal(t, canonical.ID, *result.Event.PrimaryVenueID)
		var occurrenceVenueID string
		require.NoError(t, pool.QueryRow(ctx, `
SELECT COALESCE(o.venue_id, e.primary_venue_id)::text
  FROM event_occurrences o JOIN events e ON e.id = o.event_id
 WHERE e.ulid = $1`, result.Event.ULID).Scan(&occurrenceVenueID))
		require.Equal(t, canonical.ID, occurrenceVenueID)
		var count int
		require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM places").Scan(&count))
		require.Equal(t, 3, count)
	})

	t.Run("lookup returns the geography of the resolved venue", func(t *testing.T) {
		alias := insertPlace(t, ctx, pool, "Legacy studio label", "", "")
		destination := insertPlace(t, ctx, pool, "Storage boundary fixture studio", "Laval", "QC")
		_, err := repo.MergePlaces(ctx, alias.ID, destination.ID)
		require.NoError(t, err)

		resolved, err := repo.FindPlaceByNameAndLocality(ctx, "Legacy studio label", "", "")
		require.NoError(t, err)
		require.Equal(t, destination.ID, resolved.ID)
		require.Equal(t, "Laval", resolved.AddressLocality)
		require.Equal(t, "QC", resolved.AddressRegion)

		ingest := events.NewIngestService(repo, "sel.togather.foundation", "America/Toronto", config.ValidationConfig{MaxFutureDays: 365}, zerolog.Nop()).
			WithGeographicBoundaryConfig(config.GeographicBoundaryConfig{
				Mode: "reject", Localities: []string{"Toronto"}, Regions: []string{"Ontario"},
			})
		_, err = ingest.Ingest(ctx, events.EventInput{
			Name:        "Concert at legacy studio",
			Description: "Music at the studio.",
			StartDate:   clock.FutureTime(1).Format(time.RFC3339),
			Location:    &events.PlaceInput{Name: "Legacy studio label"},
		})
		var outside *events.ErrOutsideGeographicBoundary
		require.ErrorAs(t, err, &outside)
		require.Equal(t, "QC", outside.Value)
	})

	t.Run("an active exact match takes precedence", func(t *testing.T) {
		live := insertPlace(t, ctx, pool, "Wavelength @ St. Anne's", "Toronto", "ON")
		result, err := repo.UpsertPlace(ctx, createPlaceParams("Wavelength @ St. Anne's", "Toronto", "ON", "CA"))
		require.NoError(t, err)
		require.Equal(t, live.ID, result.ID)
	})

	t.Run("ambiguous retired aliases do not redirect", func(t *testing.T) {
		first := insertPlace(t, ctx, pool, "Shared venue label", "Toronto", "ON")
		second := insertPlace(t, ctx, pool, "Shared venue label", "Toronto", "ON")
		one := insertPlace(t, ctx, pool, "Distinct venue one", "Toronto", "ON")
		two := insertPlace(t, ctx, pool, "Distinct venue two", "Toronto", "ON")
		_, err := repo.MergePlaces(ctx, first.ID, one.ID)
		require.NoError(t, err)
		_, err = repo.MergePlaces(ctx, second.ID, two.ID)
		require.NoError(t, err)
		_, err = repo.FindPlaceByNameAndLocality(ctx, "Shared venue label", "Toronto", "ON")
		require.ErrorIs(t, err, events.ErrNotFound)
	})

	t.Run("locality and region remain part of the matching key", func(t *testing.T) {
		_, err := repo.FindPlaceByNameAndLocality(ctx, "St. Anne's Parish Hall", "Ottawa", "ON")
		require.ErrorIs(t, err, events.ErrNotFound)
		_, err = repo.FindPlaceByNameAndLocality(ctx, "St. Anne's Parish Hall", "Toronto", "QC")
		require.ErrorIs(t, err, events.ErrNotFound)
	})

	t.Run("ordinary deleted places are not reused", func(t *testing.T) {
		deleted := insertPlace(t, ctx, pool, "Closed Venue", "Toronto", "ON")
		_, err := pool.Exec(ctx, "UPDATE places SET deleted_at = now() WHERE id = $1", deleted.ID)
		require.NoError(t, err)
		_, err = repo.FindPlaceByNameAndLocality(ctx, "Closed Venue", "Toronto", "ON")
		require.ErrorIs(t, err, events.ErrNotFound)
		result, err := repo.UpsertPlace(ctx, createPlaceParams("Closed Venue", "Toronto", "ON", "CA"))
		require.NoError(t, err)
		require.NotEqual(t, deleted.ID, result.ID)
	})

	t.Run("a retired destination cannot resolve", func(t *testing.T) {
		_, err := pool.Exec(ctx, "UPDATE places SET deleted_at = now() WHERE id = $1", canonical.ID)
		require.NoError(t, err)
		_, err = repo.FindPlaceByNameAndLocality(ctx, "St. Anne's Parish Hall", "Toronto", "ON")
		require.ErrorIs(t, err, events.ErrNotFound)
	})

	t.Run("restored alias resolves to itself", func(t *testing.T) {
		// Phase 2 undo is deferred; simulate restoration of the recorded place row.
		_, err := pool.Exec(ctx, "UPDATE places SET deleted_at = NULL, deletion_reason = NULL, merged_into_id = NULL WHERE id = $1", primary.ID)
		require.NoError(t, err)
		result, err := repo.FindPlaceByNameAndLocality(ctx, "St. Anne's Parish Hall", "Toronto", "ON")
		require.NoError(t, err)
		require.Equal(t, primary.ID, result.ID)
	})

	t.Run("corrupt merge cycle terminates", func(t *testing.T) {
		first := insertPlace(t, ctx, pool, "Cycle A", "Toronto", "ON")
		second := insertPlace(t, ctx, pool, "Cycle B", "Toronto", "ON")
		_, err := pool.Exec(ctx, "UPDATE places SET deleted_at = now(), merged_into_id = $2 WHERE id = $1", first.ID, second.ID)
		require.NoError(t, err)
		_, err = pool.Exec(ctx, "UPDATE places SET deleted_at = now(), merged_into_id = $2 WHERE id = $1", second.ID, first.ID)
		require.NoError(t, err)
		lookupCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		_, err = repo.FindPlaceByNameAndLocality(lookupCtx, "Cycle A", "Toronto", "ON")
		require.ErrorIs(t, err, events.ErrNotFound)
	})
}

// TestGetOrCreateSourceReconciliation tests source reconciliation by
// normalized feed URL, including names that change and URL-less legacy callers.
func TestGetOrCreateSourceReconciliation(t *testing.T) {
	ctx := context.Background()
	pool, _ := setupPostgres(t, ctx)

	repo := &EventRepository{pool: pool, logger: zerolog.Nop()}

	t.Run("different labels sharing a feed reuse one source", func(t *testing.T) {
		// All TPL BiblioCommons feeds share gateway.bibliocommons.com; each feed
		// must get its own provenance row.
		source1, err := repo.GetOrCreateSource(ctx, events.SourceLookupParams{
			Name:        "tpl-events",
			SourceType:  "api",
			BaseURL:     "https://gateway.bibliocommons.com",
			LicenseURL:  "https://creativecommons.org/publicdomain/zero/1.0/",
			LicenseType: "CC0",
			TrustLevel:  5,
		})
		require.NoError(t, err)

		source2, err := repo.GetOrCreateSource(ctx, events.SourceLookupParams{
			Name:        "tpl-career-job-search",
			SourceType:  "api",
			BaseURL:     "https://gateway.bibliocommons.com",
			LicenseURL:  "https://creativecommons.org/publicdomain/zero/1.0/",
			LicenseType: "CC0",
			TrustLevel:  5,
		})
		require.NoError(t, err)

		require.Equal(t, source1, source2, "Names label the same feed; they do not create identity")

		var count int
		require.NoError(t, pool.QueryRow(ctx,
			`SELECT count(*) FROM sources WHERE base_url = $1`,
			"https://gateway.bibliocommons.com",
		).Scan(&count), "count rows for base_url")
		require.Equal(t, 1, count, "two names on one feed must produce exactly one row")
	})

	t.Run("same base_url and name deduplicates", func(t *testing.T) {
		params := events.SourceLookupParams{
			Name:        "tpl-events",
			SourceType:  "api",
			BaseURL:     "https://gateway.bibliocommons.com",
			LicenseURL:  "https://creativecommons.org/publicdomain/zero/1.0/",
			LicenseType: "CC0",
			TrustLevel:  5,
		}

		source1, err := repo.GetOrCreateSource(ctx, params)
		require.NoError(t, err)

		source2, err := repo.GetOrCreateSource(ctx, params)
		require.NoError(t, err)

		require.Equal(t, source1, source2, "Same (base_url, name) should return the same source ID")
	})

	t.Run("existing pair keeps its stored metadata", func(t *testing.T) {
		const baseURL = "https://metadata.example.com"
		params := events.SourceLookupParams{
			Name:        "metadata-feed",
			SourceType:  "api",
			BaseURL:     baseURL,
			LicenseURL:  "https://creativecommons.org/publicdomain/zero/1.0/",
			LicenseType: "CC0",
			TrustLevel:  7,
		}

		first, err := repo.GetOrCreateSource(ctx, params)
		require.NoError(t, err)

		// A later lookup with different descriptive fields must not rewrite the row.
		params.SourceType = "scraper"
		params.LicenseURL = "https://creativecommons.org/licenses/by/4.0/"
		params.LicenseType = "CC-BY"
		params.TrustLevel = 2

		second, err := repo.GetOrCreateSource(ctx, params)
		require.NoError(t, err)
		require.Equal(t, first, second)

		var (
			gotName, gotSourceType, gotLicenseURL, gotLicenseType string
			gotTrust                                              int
		)
		require.NoError(t, pool.QueryRow(ctx, `
SELECT name, source_type, license_url, license_type, trust_level
  FROM sources
 WHERE id = $1
`, first).Scan(&gotName, &gotSourceType, &gotLicenseURL, &gotLicenseType, &gotTrust))

		require.Equal(t, "metadata-feed", gotName)
		require.Equal(t, "api", gotSourceType, "source_type must not be rewritten by a repeat lookup")
		require.Equal(t, "https://creativecommons.org/publicdomain/zero/1.0/", gotLicenseURL)
		require.Equal(t, "CC0", gotLicenseType)
		require.Equal(t, 7, gotTrust)
	})

	t.Run("empty base_url deduplicates by name", func(t *testing.T) {
		// Events with no URL should reconcile by base_url (NULL)
		source1, err := repo.GetOrCreateSource(ctx, events.SourceLookupParams{
			Name:        "Toronto Open Data Events",
			SourceType:  "api",
			BaseURL:     "", // Empty base_url
			LicenseURL:  "https://creativecommons.org/publicdomain/zero/1.0/",
			LicenseType: "CC0",
			TrustLevel:  5,
		})
		require.NoError(t, err)

		source2, err := repo.GetOrCreateSource(ctx, events.SourceLookupParams{
			Name:        "Toronto Open Data Events",
			SourceType:  "api",
			BaseURL:     "", // Empty base_url
			LicenseURL:  "https://creativecommons.org/publicdomain/zero/1.0/",
			LicenseType: "CC0",
			TrustLevel:  5,
		})
		require.NoError(t, err)

		require.Equal(t, source1, source2, "Empty base_url should deduplicate correctly")
	})

	t.Run("unnamed URL-based source shares feed identity", func(t *testing.T) {
		const feed = "https://unnamed.example.org/events"
		named, err := repo.GetOrCreateSource(ctx, sourceParams("named", feed, feed))
		require.NoError(t, err)
		neutral, err := repo.GetOrCreateSource(ctx, sourceParams("", feed, feed))
		require.NoError(t, err)
		require.Equal(t, named, neutral)
	})

	t.Run("different base_url creates different sources", func(t *testing.T) {
		source1, err := repo.GetOrCreateSource(ctx, events.SourceLookupParams{
			Name:        "Toronto Events",
			SourceType:  "api",
			BaseURL:     "https://www.toronto.ca",
			LicenseURL:  "https://creativecommons.org/publicdomain/zero/1.0/",
			LicenseType: "CC0",
			TrustLevel:  5,
		})
		require.NoError(t, err)

		source2, err := repo.GetOrCreateSource(ctx, events.SourceLookupParams{
			Name:        "Toronto Events",
			SourceType:  "api",
			BaseURL:     "https://www.rom.on.ca",
			LicenseURL:  "https://creativecommons.org/publicdomain/zero/1.0/",
			LicenseType: "CC0",
			TrustLevel:  5,
		})
		require.NoError(t, err)

		require.NotEqual(t, source1, source2, "Different base_url should create separate sources")
	})
}

// TestCreateSourceUpsertOnReingest verifies that recording the same
// (event, source, url) attribution again refreshes retrieval metadata instead
// of failing on the UNIQUE constraint, while append-only columns stay put.
func TestCreateSourceUpsertOnReingest(t *testing.T) {
	ctx := context.Background()
	pool, _ := setupPostgres(t, ctx)

	repo := &EventRepository{pool: pool, logger: zerolog.Nop()}

	var eventID string
	require.NoError(t, pool.QueryRow(ctx, `
INSERT INTO events (ulid, name, lifecycle_state, virtual_url)
VALUES ($1, 'Provenance Event', 'published', 'https://example.com/provenance-event')
RETURNING id
`, ulid.Make().String()).Scan(&eventID))

	sourceID, err := repo.GetOrCreateSource(ctx, events.SourceLookupParams{
		Name:        "upsert-feed",
		SourceType:  "api",
		BaseURL:     "https://upsert.example.com",
		LicenseURL:  "https://creativecommons.org/publicdomain/zero/1.0/",
		LicenseType: "CC0",
		TrustLevel:  5,
	})
	require.NoError(t, err)

	const sourceURL = "https://upsert.example.com/events/1"
	confidence := 0.4
	first := events.EventSourceCreateParams{
		EventID:       eventID,
		SourceID:      sourceID,
		SourceURL:     sourceURL,
		SourceEventID: "ext-1",
		Payload:       []byte(`{"version":1}`),
		PayloadHash:   "hash-1",
		Confidence:    &confidence,
	}
	require.NoError(t, repo.CreateSource(ctx, first))

	var firstRetrieved time.Time
	require.NoError(t, pool.QueryRow(ctx, `
SELECT retrieved_at
  FROM event_sources
 WHERE event_id = $1 AND source_id = $2 AND source_url = $3
`, eventID, sourceID, sourceURL).Scan(&firstRetrieved))

	secondConfidence := 0.9
	second := first
	second.SourceEventID = "ext-2"
	second.Payload = []byte(`{"version":2}`)
	second.PayloadHash = "hash-2"
	second.Confidence = &secondConfidence
	require.NoError(t, repo.CreateSource(ctx, second), "repeat attribution must be conflict-tolerant")

	var (
		payload       []byte
		payloadHash   string
		sourceEventID *string
		gotConfidence *float64
		retrievedAt   time.Time
	)
	require.NoError(t, pool.QueryRow(ctx, `
SELECT payload, payload_hash, source_event_id, confidence::float8, retrieved_at
  FROM event_sources
 WHERE event_id = $1 AND source_id = $2 AND source_url = $3
`, eventID, sourceID, sourceURL).Scan(&payload, &payloadHash, &sourceEventID, &gotConfidence, &retrievedAt))

	var decoded map[string]int
	require.NoError(t, json.Unmarshal(payload, &decoded))
	require.Equal(t, 2, decoded["version"], "payload must be refreshed on re-ingest")
	require.Equal(t, "hash-2", payloadHash, "payload_hash must be refreshed on re-ingest")
	require.NotNil(t, sourceEventID)
	require.Equal(t, "ext-1", *sourceEventID, "source_event_id must not be rewritten")
	require.NotNil(t, gotConfidence)
	require.InDelta(t, 0.4, *gotConfidence, 1e-9, "confidence must not be rewritten")
	require.False(t, retrievedAt.Before(firstRetrieved), "retrieved_at must be refreshed")

	var count int
	require.NoError(t, pool.QueryRow(ctx, `
SELECT count(*)
  FROM event_sources
 WHERE event_id = $1 AND source_id = $2 AND source_url = $3
`, eventID, sourceID, sourceURL).Scan(&count))
	require.Equal(t, 1, count, "re-ingest must update in place, not duplicate the row")
}

// TestUpsertOrganizationReconciliation tests organizations reconciliation
func TestUpsertOrganizationReconciliation(t *testing.T) {
	ctx := context.Background()
	pool, _ := setupPostgres(t, ctx)

	repo := &EventRepository{pool: pool, logger: zerolog.Nop()}

	t.Run("same name same city deduplicates", func(t *testing.T) {
		org1, err := repo.UpsertOrganization(ctx, createOrgParams("City of Toronto", "Toronto", "ON", "CA"))
		require.NoError(t, err)

		org2, err := repo.UpsertOrganization(ctx, createOrgParams("CITY OF TORONTO", "Toronto", "ON", "CA"))
		require.NoError(t, err)

		require.Equal(t, org1.ID, org2.ID, "Same org name in same city should reconcile")
		require.Equal(t, org1.ULID, org2.ULID)
	})

	t.Run("ampersand vs and deduplicates", func(t *testing.T) {
		org1, err := repo.UpsertOrganization(ctx, createOrgParams("Arts & Culture Co", "Toronto", "ON", "CA"))
		require.NoError(t, err)

		org2, err := repo.UpsertOrganization(ctx, createOrgParams("Arts and Culture Co", "Toronto", "ON", "CA"))
		require.NoError(t, err)

		require.Equal(t, org1.ID, org2.ID, "& and 'and' should normalize to same entity")
		require.Equal(t, org1.ULID, org2.ULID)
	})

	t.Run("same name different cities creates separate entities", func(t *testing.T) {
		org1, err := repo.UpsertOrganization(ctx, createOrgParams("Community Centre", "Toronto", "ON", "CA"))
		require.NoError(t, err)

		org2, err := repo.UpsertOrganization(ctx, createOrgParams("Community Centre", "Vancouver", "BC", "CA"))
		require.NoError(t, err)

		require.NotEqual(t, org1.ID, org2.ID, "Same name in different cities should create separate entities")
		require.NotEqual(t, org1.ULID, org2.ULID)
	})

	t.Run("multiple variants reconcile to first entity", func(t *testing.T) {
		firstOrg, err := repo.UpsertOrganization(ctx, createOrgParams("City of Toronto", "Toronto", "ON", "CA"))
		require.NoError(t, err)

		variants := []string{
			"CITY OF TORONTO",
			"City Of Toronto",
			"city of toronto",
			"City  of  Toronto",
		}

		for _, variant := range variants {
			org, err := repo.UpsertOrganization(ctx, createOrgParams(variant, "Toronto", "ON", "CA"))
			require.NoError(t, err)
			require.Equal(t, firstOrg.ID, org.ID, "Variant %q should reconcile to first entity", variant)
			require.Equal(t, firstOrg.ULID, org.ULID)
		}
	})
}

func TestPublishedVenueCannotAcquireOutsideAddress(t *testing.T) {
	ctx := t.Context()
	pool, _ := setupPostgres(t, ctx)
	repo := NewEventRepository(pool, zerolog.Nop())
	boundary := config.GeographicBoundaryConfig{Localities: []string{"Toronto"}, Regions: []string{"Ontario"}, Mode: "reject"}
	ingest := events.NewIngestService(repo, "sel.togather.foundation", "America/Toronto", config.ValidationConfig{MaxFutureDays: 365}, zerolog.Nop()).
		WithGeographicBoundaryConfig(boundary)
	result, err := ingest.Ingest(ctx, events.EventInput{
		Name:        "Evening concert at Boundary Studio",
		Description: "Live community music at the studio.",
		StartDate:   clock.FutureTime(1).Format(time.RFC3339),
		Location:    &events.PlaceInput{Name: "Boundary Studio"},
	})
	require.NoError(t, err)
	require.Equal(t, "published", result.Event.LifecycleState)
	require.NotEmpty(t, result.PlaceULID)

	placeService := places.NewService(&PlaceRepository{pool: pool}).WithGeographicBoundaryConfig(boundary)
	city, region := "Laval", "QC"
	_, err = placeService.Update(ctx, result.PlaceULID, places.UpdatePlaceParams{City: &city, Region: &region})
	var outside *events.ErrOutsideGeographicBoundary
	require.ErrorAs(t, err, &outside)
	published, err := events.NewService(repo).GetPublicByULID(ctx, result.Event.ULID)
	require.NoError(t, err)
	require.NotNil(t, published.PrimaryVenueULID)
	place, err := placeService.GetByULID(ctx, *published.PrimaryVenueULID)
	require.NoError(t, err)
	require.Empty(t, place.City)
	require.Empty(t, place.Region)
}
