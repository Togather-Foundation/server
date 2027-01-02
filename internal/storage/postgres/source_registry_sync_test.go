package postgres

import (
	"context"
	"strconv"
	"testing"

	"github.com/Togather-Foundation/server/internal/domain/scraper"
	"github.com/Togather-Foundation/server/tests/testhelpers/clock"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

// Exercise the same operation as `server scrape sync`, including config storage,
// URL-list precedence, registry registration, and rename before the first event.
func TestScraperSourceSync_RenameBeforeAttribution(t *testing.T) {
	ctx := context.Background()
	pool, _ := setupPostgres(t, ctx)
	repo := NewScraperSourceRepository(pool)
	params := scraper.UpsertParams{Name: "original", URL: "ignored-metadata", URLs: []string{"https://sync.example.org/feed.ics?view=1", "https://sync.example.org/other.ics"}, Schedule: "manual", TrustLevel: 8, License: "CC-BY-4.0", AttributionText: "Credit the feed publisher.", AttributionURL: "https://sync.example.org/credits", Enabled: true, MaxPages: 5, SuppressReviewWarnings: []string{"missing_image"}}
	_, err := repo.SyncConfig(ctx, params)
	require.NoError(t, err)
	stored, err := repo.GetByName(ctx, params.Name)
	require.NoError(t, err)
	require.Equal(t, params.AttributionText, stored.AttributionText)
	require.Equal(t, params.AttributionURL, stored.AttributionURL)
	var original string
	require.NoError(t, pool.QueryRow(ctx, `SELECT id::text FROM sources WHERE feed_url='https://sync.example.org/feed.ics'`).Scan(&original))
	params.Name = "renamed"
	params.URLs[0] = "https://sync.example.org/feed.ics/#part"
	_, err = repo.SyncConfig(ctx, params)
	require.NoError(t, err)
	var renamed string
	require.NoError(t, pool.QueryRow(ctx, `SELECT id::text FROM sources WHERE feed_url='https://sync.example.org/feed.ics'`).Scan(&renamed))
	require.Equal(t, original, renamed)
	var label string
	require.NoError(t, pool.QueryRow(ctx, `SELECT name FROM sources WHERE id=$1`, original).Scan(&label))
	require.Equal(t, "renamed", label)
	var n int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM sources`).Scan(&n))
	require.Equal(t, 2, n, "each actual feed has one row across a config rename")
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM event_sources`).Scan(&n))
	require.Zero(t, n, "rename identity must work before any attribution")

	// A conflicting query-view policy must leave the canonical policy and
	// the persisted configuration intact.
	view := params
	view.Name = "query-view"
	view.URLs = []string{"https://sync.example.org/feed.ics?view=2"}
	view.TrustLevel = 3
	view.License = "CC0-1.0"
	view.SuppressReviewWarnings = []string{"missing_description"}
	_, err = repo.SyncConfig(ctx, view)
	require.ErrorContains(t, err, "source policy conflict")
	_, err = repo.GetByName(ctx, view.Name)
	require.ErrorIs(t, err, scraper.ErrNotFound)
	var trust int
	var license string
	require.NoError(t, pool.QueryRow(ctx, `SELECT trust_level,license_type FROM sources WHERE id=$1`, original).Scan(&trust, &license))
	require.Equal(t, 8, trust)
	require.Equal(t, "CC-BY", license)
	require.NoError(t, pool.QueryRow(ctx, `SELECT name FROM sources WHERE id=$1`, original).Scan(&label))
	require.Equal(t, "renamed", label, "a rejected policy must not rename the source")
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM sources`).Scan(&n))
	require.Equal(t, 2, n)
}

func TestScraperSourceSync_RollsBackOnMovedAliasPolicyConflict(t *testing.T) {
	ctx := t.Context()
	pool, _ := setupPostgres(t, ctx)
	repo := NewScraperSourceRepository(pool)
	const (
		origin        = "https://sync.example.org/old-calendar"
		destination   = "https://sync.example.org/calendar"
		firstFeed     = "https://sync.example.org/first"
		existingFeed  = "https://sync.example.org/existing"
		unclaimedFeed = "https://sync.example.org/unclaimed"
	)

	params := scraper.UpsertParams{
		Name: "moving calendar", URL: origin, Schedule: "manual", TrustLevel: 9,
		License: "CC-BY-4.0", Enabled: true, MaxPages: 5,
	}
	_, err := repo.SyncConfig(ctx, params)
	require.NoError(t, err)
	var movingID string
	require.NoError(t, pool.QueryRow(ctx, "SELECT id::text FROM sources WHERE feed_url = $1", origin).Scan(&movingID))
	_, err = MoveSource(ctx, pool, SourceMoveOptions{SourceID: movingID, FromURL: origin, ToURL: destination, Apply: true})
	require.NoError(t, err)

	params.Name, params.URL, params.TrustLevel, params.License = "first source", firstFeed, 5, "CC0-1.0"
	_, err = repo.SyncConfig(ctx, params)
	require.NoError(t, err)
	params.Name, params.URL = "updated config", existingFeed
	before, err := repo.SyncConfig(ctx, params)
	require.NoError(t, err)

	params.URLs = []string{firstFeed, unclaimedFeed, origin}
	params.Enabled = false
	_, err = repo.SyncConfig(ctx, params)
	require.ErrorContains(t, err, "source policy conflict for feed "+strconv.Quote(origin))

	after, err := repo.GetByName(ctx, params.Name)
	require.NoError(t, err)
	require.Equal(t, before, after)
	var label string
	require.NoError(t, pool.QueryRow(ctx, "SELECT name FROM sources WHERE feed_url = $1", firstFeed).Scan(&label))
	require.Equal(t, "first source", label, "the first relabel must be rolled back")
	var created int
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM source_feed_urls WHERE feed_url = $1", unclaimedFeed).Scan(&created))
	require.Zero(t, created, "the new feed registration must be rolled back")
	var canonicalURL string
	require.NoError(t, pool.QueryRow(ctx, "SELECT name, feed_url FROM sources WHERE id = $1", movingID).Scan(&label, &canonicalURL))
	require.Equal(t, "moving calendar", label)
	require.Equal(t, destination, canonicalURL)
}

func TestScraperSourceSync_EnrichmentConfigRoundTrip(t *testing.T) {
	ctx := context.Background()
	pool, _ := setupPostgres(t, ctx)
	repo := NewScraperSourceRepository(pool)
	params := scraper.UpsertParams{
		Name: "enriched-source", URL: "https://enrichment.example.org/events",
		Schedule: "manual", TrustLevel: 5, License: "CC0-1.0", Enabled: true, MaxPages: 5,
		EnrichConfig: []byte(`{"url":"https://calendar.example.org/events.ics","extraction_method":"ics"}`),
	}
	// The previous slot can still run before source sync after the schema upgrade.
	legacy := params
	legacy.EnrichConfig = nil
	legacy.ExtractionMethod = "civic_tech_toronto"
	legacyRow, err := repo.Upsert(ctx, legacy)
	require.NoError(t, err)

	params.ExtractionMethod = "scraper"
	_, err = repo.SyncConfig(ctx, params)
	require.NoError(t, err)
	stored, err := repo.GetByName(ctx, params.Name)
	require.NoError(t, err)
	require.Equal(t, legacyRow.ID, stored.ID)
	require.Equal(t, params.ExtractionMethod, stored.ExtractionMethod)
	require.JSONEq(t, string(params.EnrichConfig), string(stored.EnrichConfig))

	params.EnrichConfig = nil
	_, err = repo.SyncConfig(ctx, params)
	require.NoError(t, err)
	withoutEnrichment, err := repo.GetByName(ctx, params.Name)
	require.NoError(t, err)
	require.Equal(t, stored.ID, withoutEnrichment.ID)
	require.Empty(t, withoutEnrichment.EnrichConfig)
}

func TestScraperSourceSync_ConfiguredPolicyWinsOverOlderGeneric(t *testing.T) {
	ctx := context.Background()
	pool, _ := setupPostgres(t, ctx)
	repo := NewScraperSourceRepository(pool)
	const feed = "https://policy.example.org/feed.ics"
	var generic, configured string
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO sources(name,source_type,base_url,trust_level,license_url,license_type,created_at) VALUES ('generic','api',$1,5,'CC0-1.0','CC0',now()-interval '1 day') RETURNING id::text`, feed).Scan(&generic))
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO sources(name,source_type,base_url,trust_level,license_url,license_type) VALUES ('configured','scraper',$1,9,'https://creativecommons.org/publicdomain/zero/1.0/','CC0') RETURNING id::text`, feed).Scan(&configured))
	params := scraper.UpsertParams{Name: "configured", URL: feed, Schedule: "manual", TrustLevel: 9, License: "CC0-1.0", Enabled: true, MaxPages: 5}
	_, err := repo.SyncConfig(ctx, params)
	require.NoError(t, err, "CC0 URI and alias have the same policy")
	var chosen string
	require.NoError(t, pool.QueryRow(ctx, `SELECT id::text FROM sources WHERE feed_url=$1`, feed).Scan(&chosen))
	require.Equal(t, configured, chosen, "configured trust9 wins over oldest generic trust5")
	require.NotEqual(t, generic, chosen)
	params.TrustLevel = 5
	_, err = repo.SyncConfig(ctx, params)
	require.ErrorContains(t, err, "source policy conflict", "existing canonical policy mismatch must be explicit")
}

func TestScraperSourceSync_ConflictingConfiguredPoliciesRefused(t *testing.T) {
	ctx := context.Background()
	pool, _ := setupPostgres(t, ctx)
	repo := NewScraperSourceRepository(pool)
	const feed = "https://ambiguous.example.org/feed.ics"
	for i, name := range []string{"one", "two"} {
		trust := 5 + i
		_, err := repo.Upsert(ctx, scraper.UpsertParams{Name: name, URL: feed, Schedule: "manual", TrustLevel: trust, License: "CC0-1.0", Enabled: true, MaxPages: 5})
		require.NoError(t, err)
		_, err = pool.Exec(ctx, `INSERT INTO sources(name,source_type,base_url,trust_level,license_url,license_type) VALUES ($1,'scraper',$2,$3,'CC0-1.0','CC0')`, name, feed, trust)
		require.NoError(t, err)
	}
	_, err := repo.SyncConfig(ctx, scraper.UpsertParams{Name: "one", URL: feed, Schedule: "manual", TrustLevel: 5, License: "CC0-1.0", Enabled: true, MaxPages: 5})
	require.ErrorContains(t, err, "source policy conflict")
	var n int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM sources WHERE feed_url IS NOT NULL`).Scan(&n))
	require.Zero(t, n, "ambiguous policies must not claim a row")
}

func TestSourceIdentityMigration_PreviousSlotUpsertRemainsUsable(t *testing.T) {
	ctx := context.Background()
	pool, _ := setupPostgres(t, ctx)
	// This is the previous active binary's INSERT conflict target. Migration60
	// runs before traffic switches, so the statement must remain valid afterwards.
	for range 2 {
		_, err := pool.Exec(ctx, `INSERT INTO sources(name,source_type,base_url,trust_level,license_url,license_type) VALUES ('old-slot','api','https://old-slot.example.org',5,'CC0-1.0','CC0') ON CONFLICT (base_url,name) WHERE base_url IS NOT NULL DO UPDATE SET name=EXCLUDED.name RETURNING id`)
		require.NoError(t, err)
	}
}

func TestSourceLicenseKey_PreservesPolicyVersionAndVariant(t *testing.T) {
	require.Equal(t, sourceLicenseKey("CC0-1.0"), sourceLicenseKey("https://creativecommons.org/publicdomain/zero/1.0/"))
	require.Equal(t, sourceLicenseKey("CC-BY-4.0"), sourceLicenseKey("https://creativecommons.org/licenses/by/4.0/"))
	require.Equal(t, sourceLicenseKey("OGL-Toronto"), sourceLicenseKey("https://open.toronto.ca/open-data-licence/"))
	require.NotEqual(t, sourceLicenseKey("CC-BY-3.0"), sourceLicenseKey("CC-BY-4.0"))
	require.NotEqual(t, sourceLicenseKey("CC-BY-SA-4.0"), sourceLicenseKey("CC-BY-4.0"))
}

func TestScraperSourceSync_LabelSurvivesIngestAndRenameAfterAttribution(t *testing.T) {
	ctx := context.Background()
	pool, _ := setupPostgres(t, ctx)
	repo := NewScraperSourceRepository(pool)
	registry := NewEventRepository(pool, zerolog.Nop())
	const feed = "https://owned.example.org/feed.ics"
	params := scraper.UpsertParams{Name: "configured label", URL: feed, Schedule: "manual", TrustLevel: 9, License: "CC-BY-4.0", Enabled: true, MaxPages: 5}
	_, err := repo.SyncConfig(ctx, params)
	require.NoError(t, err)
	var id string
	require.NoError(t, pool.QueryRow(ctx, `SELECT id::text FROM sources WHERE feed_url=$1`, feed).Scan(&id))
	org := insertOrganization(t, ctx, pool, "Label Org")
	place := insertPlace(t, ctx, pool, "Label Hall", "Toronto", "ON")
	event := insertEvent(t, ctx, pool, "Label Event", "Attribution", org, place, "community", "published", nil, clock.FutureTime(3))
	insertFeedAttribution(t, ctx, pool, event, id, feed, "owned-event")
	for _, rename := range []string{"configured label", "renamed label", "query-view label"} {
		params.Name = rename
		params.URL = feed + "?view=2"
		_, err = repo.SyncConfig(ctx, params)
		require.NoError(t, err)
		for _, incoming := range []string{"", "  ", "unknown", "foreign label"} {
			got, err := registry.GetOrCreateSource(ctx, sourceParams(incoming, feed, feed+"/#part"))
			require.NoError(t, err)
			require.Equal(t, id, got)
			var label, license string
			var trust, refs int
			require.NoError(t, pool.QueryRow(ctx, `SELECT name,trust_level,license_type FROM sources WHERE id=$1`, id).Scan(&label, &trust, &license))
			require.Equal(t, rename, label)
			require.Equal(t, 9, trust)
			require.Equal(t, "CC-BY", license)
			require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM event_sources WHERE source_id=$1`, id).Scan(&refs))
			require.Equal(t, 1, refs)
		}
	}
}

func TestScraperSourceSync_RenamesAdoptedLegacyLabel(t *testing.T) {
	ctx := context.Background()
	pool, _ := setupPostgres(t, ctx)
	const feed = "https://legacy-sync.example.org/feed.ics"
	var id string
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO sources(name,source_type,base_url,trust_level,license_url,license_type,config) VALUES ('legacy label','scraper',$1,9,'https://creativecommons.org/licenses/by/4.0/','CC-BY','{"keep":true}') RETURNING id::text`, feed).Scan(&id))
	repo := NewScraperSourceRepository(pool)
	_, err := repo.SyncConfig(ctx, scraper.UpsertParams{Name: "configured label", URL: feed, Schedule: "manual", TrustLevel: 9, License: "CC-BY-4.0", Enabled: true, MaxPages: 5})
	require.NoError(t, err)
	var actualID, label, license string
	var trust int
	var config []byte
	require.NoError(t, pool.QueryRow(ctx, `SELECT id::text,name,trust_level,license_type,config FROM sources WHERE feed_url=$1`, feed).Scan(&actualID, &label, &trust, &license, &config))
	require.Equal(t, id, actualID)
	require.Equal(t, "configured label", label)
	require.Equal(t, 9, trust)
	require.Equal(t, "CC-BY", license)
	require.JSONEq(t, `{"keep":true}`, string(config))
}

func TestScraperSourceSync_ClaimsInitiallyUnknownLabel(t *testing.T) {
	ctx := context.Background()
	pool, _ := setupPostgres(t, ctx)
	const feed = "https://unknown-sync.example.org/feed.ics"
	registry := NewEventRepository(pool, zerolog.Nop())
	id, err := registry.GetOrCreateSource(ctx, sourceParams("", feed, feed))
	require.NoError(t, err)
	repo := NewScraperSourceRepository(pool)
	_, err = repo.SyncConfig(ctx, scraper.UpsertParams{Name: "configured label", URL: feed, Schedule: "manual", TrustLevel: 5, License: "CC0-1.0", Enabled: true, MaxPages: 5})
	require.NoError(t, err)
	var got, label string
	require.NoError(t, pool.QueryRow(ctx, `SELECT id::text,name FROM sources WHERE feed_url=$1`, feed).Scan(&got, &label))
	require.Equal(t, id, got)
	require.Equal(t, "configured label", label)
}

func TestScraperSourceSync_HorizonDays(t *testing.T) {
	ctx := context.Background()
	pool, _ := setupPostgres(t, ctx)
	repo := NewScraperSourceRepository(pool)
	params := scraper.UpsertParams{
		Name: "horizon-feed", URL: "https://horizon.example.org/feed.ics",
		ExtractionMethod: "ics", Schedule: "manual", TrustLevel: 5,
		License: "CC0-1.0", Enabled: true, MaxPages: 5,
	}

	disabled, override := int32(0), int32(180)
	for _, days := range []*int32{nil, &override, &disabled, nil} {
		params.HorizonDays = days
		_, err := repo.SyncConfig(ctx, params)
		require.NoError(t, err)
		stored, err := repo.GetByName(ctx, params.Name)
		require.NoError(t, err)
		require.Equal(t, days, stored.HorizonDays)
	}
}

func TestScraperSourceSync_EventFeedConfigRoundTrip(t *testing.T) {
	ctx := context.Background()
	pool, _ := setupPostgres(t, ctx)
	repo := NewScraperSourceRepository(pool)
	params := scraper.UpsertParams{
		Name: "library-feed", URL: "https://library.example.org/events",
		Schedule: "daily", TrustLevel: 5, License: "CC0-1.0", Enabled: true, MaxPages: 5,
		ExtractionMethod: "bibliocommons_rss",
	}
	legacy, err := repo.Upsert(ctx, params)
	require.NoError(t, err)

	params.ExtractionMethod = "event_feed"
	params.FeedConfig = []byte(`{"profile":"bibliocommons"}`)
	_, err = repo.SyncConfig(ctx, params)
	require.NoError(t, err)
	stored, err := repo.GetByName(ctx, params.Name)
	require.NoError(t, err)
	require.Equal(t, legacy.ID, stored.ID)
	require.Equal(t, params.ExtractionMethod, stored.ExtractionMethod)
	require.JSONEq(t, string(params.FeedConfig), string(stored.FeedConfig))
}
