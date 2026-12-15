package scraper

import (
	"fmt"
	"testing"
	"time"

	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCivicTechTorontoYAMLUsesPublicAndRegistrationGatedVenues(t *testing.T) {
	t.Parallel()
	const (
		feed      = "https://civictech.ca/events/"
		guildICS  = "https://guild.host/civic-tech-toronto/calendar"
		publicURL = "https://guild.host/events/public-meetup"
		gatedURL  = "https://guild.host/events/gated-meetup"
		onlineURL = "https://guild.host/events/online-meetup"
		streamURL = "https://stream.example.org/watch/574"
	)
	loc, err := time.LoadLocation("America/Toronto")
	require.NoError(t, err)
	future := time.Now().In(loc).AddDate(0, 0, 7)
	dateLabel := future.Format("January 2, 2006")
	start := time.Date(future.Year(), future.Month(), future.Day(), 19, 0, 0, 0, loc)
	detail := func(name, registration, venue string) string {
		return fmt.Sprintf(`<article class="mobilenegativemargin"><header><h1>%s</h1></header>
			<aside><p><a role="button" href="%s">Registration</a></p><p>Date: %s</p>%s</aside>
			<div><p>Narrative intentionally outside configured selectors.</p></div></article>`, name, registration, dateLabel, venue)
	}
	card := func(id int, title string) string {
		return fmt.Sprintf(`<article class="card"><small>%s – Meetup #%d</small>
			<a href="/events/%d/"><strong>%s</strong></a></article>`, dateLabel, id, id, title)
	}
	guildPage := func(page, mode, stream, markers string) string {
		return fmt.Sprintf(`<script type="application/ld+json">{"@type":"Event","url":%q,
			"eventAttendanceMode":%q,"location":{"@type":"VirtualLocation","url":%q}}</script>%s`, page, mode, stream, markers)
	}
	dtstart := func(hours int) string {
		return start.Add(time.Duration(hours) * time.Hour).UTC().Format("20060102T150405Z")
	}
	rows, err := NewScraper(NewIngestClient("https://toronto.example.net", ""), nil, zerolog.Nop()).ScrapeSource(t.Context(), "", ScrapeOptions{
		SourceFile: "../../configs/sources/civic-tech-toronto.yaml", DryRun: true, RateLimitMs: 1,
		Transport: linkedDetailFixture{
			feed: `<h2>Upcoming Meetups</h2><div id="meetupsGrid">` + card(573, "Public meetup") + card(574, "Gated meetup") + card(575, "Online meetup") +
				`</div><h2>Past Meetups</h2><section>` + card(572, "Past meetup") + `</section>`,
			feed + "573/": detail("Public meetup", publicURL, `<p>Location: <a href="/venues/University%20Centre/">University Centre</a></p>`),
			feed + "574/": detail("Gated meetup", gatedURL, ""),
			feed + "575/": detail("Online meetup", onlineURL, ""),
			"https://civictech.ca/venues/University%20Centre/": `<article><h1>University Centre</h1><div class="venue-details">
			<p><strong>Address:</strong> 55 St George St, Toronto, ON M5S 0C9</p></div></article>`,
			guildICS: "BEGIN:VCALENDAR\r\nVERSION:2.0\r\n" +
				enrichCalendarEvent("primary", publicURL, dtstart(0)) +
				enrichCalendarEvent("gated", gatedURL, dtstart(1)) +
				enrichCalendarEvent("online", onlineURL, dtstart(2)) + "END:VCALENDAR\r\n",
			publicURL: guildPage(publicURL, events.AttendanceModeMixed, "https://private.example.org/stream",
				`<p>Address available to attendees</p><p>Link available to attendees</p>`),
			gatedURL: guildPage(gatedURL, events.AttendanceModeMixed, gatedURL,
				`<p>Address available to attendees</p><p>Link available to attendees</p>`),
			onlineURL: guildPage(onlineURL, events.AttendanceModeOnline, streamURL, ""),
		},
	})
	require.NoError(t, err)
	require.NoError(t, rows.Error)
	require.Len(t, rows.DryRunEvents, 3)
	physical, gated, online := rows.DryRunEvents[0], rows.DryRunEvents[1], rows.DryRunEvents[2]
	for _, input := range rows.DryRunEvents {
		assert.Equal(t, feed, input.Source.URL)
		assert.Equal(t, feed+input.Source.EventID+"/", input.URL)
		require.NotNil(t, input.Organizer)
		require.NotNil(t, input.Offers)
		assert.Equal(t, "Civic Tech Toronto", input.Organizer.Name)
		assert.Equal(t, "https://civictech.ca/", input.Organizer.URL)
		assert.Empty(t, input.Description)
		assert.Empty(t, input.Image)
		assert.False(t, input.AllDay)
		_, validationErr := events.ValidateEventInput(input, "toronto.example.net")
		require.NoError(t, validationErr)
	}
	assert.Equal(t, "573", physical.Source.EventID)
	assert.Equal(t, publicURL, physical.Offers.URL)
	assert.Equal(t, start.Format(time.RFC3339), physical.StartDate)
	assert.Equal(t, start.Add(2*time.Hour).Format(time.RFC3339), physical.EndDate)
	assert.Equal(t, events.AttendanceModeMixed, physical.AttendanceMode)
	assert.Nil(t, physical.VirtualLocation)
	assert.Empty(t, physical.VenueDisclosure)
	assert.Equal(t, &events.PlaceInput{
		Name: "University Centre", StreetAddress: "55 St George St", AddressLocality: "Toronto",
		AddressRegion: "ON", PostalCode: "M5S 0C9", AddressCountry: "CA",
	}, physical.Location)
	assert.Equal(t, "574", gated.Source.EventID)
	assert.Equal(t, gatedURL, gated.Offers.URL)
	assert.Equal(t, events.VenueDisclosureRegistrationRequired, gated.VenueDisclosure)
	assert.Equal(t, &events.PublicLocality{AddressLocality: "Toronto", AddressRegion: "ON", AddressCountry: "CA"}, gated.PublicLocality)
	assert.Nil(t, gated.Location)
	assert.Nil(t, gated.VirtualLocation)
	assert.Equal(t, "575", online.Source.EventID)
	assert.Equal(t, onlineURL, online.Offers.URL)
	assert.Equal(t, events.AttendanceModeOnline, online.AttendanceMode)
	require.NotNil(t, online.VirtualLocation)
	assert.Equal(t, streamURL, online.VirtualLocation.URL)
	assert.Nil(t, online.Location)
}
